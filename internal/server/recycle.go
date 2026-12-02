package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

type recyclePlan struct {
	view     contracts.RecyclePreview
	objects  map[contracts.RecycleTarget]recycleObject
	selected []contracts.RecycleTarget
	locks    []contracts.RecycleTarget
}

func (s *Server) recycleRoutes() {
	s.Handle("GET", "/api/recycle", "authenticated", false, false, s.recycleList)
	s.Handle("POST", "/api/recycle/preview", "authenticated", false, false, func(q *Request) (any, error) {
		var input contracts.RecycleRequest
		if err := readRecycleRequest(q, &input); err != nil {
			return nil, err
		}
		if !q.User.Can("platform.admin") && input.Target.Type != "project" && input.Target.Type != "service" {
			return nil, forbidden()
		}
		var view contracts.RecyclePreview
		err := s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			plan, err := planRecycle(q.Context(), tx, q.User, input)
			view = plan.view
			return err
		})
		return view, err
	})
	s.Handle("POST", "/api/recycle/apply", "authenticated", false, false, func(q *Request) (any, error) {
		var input contracts.RecycleRequest
		if err := readRecycleRequest(q, &input); err != nil {
			return nil, err
		}
		if !q.User.Can("platform.admin") && input.Target.Type != "project" && input.Target.Type != "service" {
			return nil, forbidden()
		}
		key, err := recycleRequestKey(q)
		if err != nil {
			return nil, err
		}
		if input.PreviewToken == "" {
			return nil, invalid("请预览回收影响后再确认")
		}
		return s.applyRecycle(q, input, key)
	})
	s.Handle("POST", "/api/recycle/restore/preview", "authenticated", false, false, s.restoreRecyclePreview)
	s.Handle("POST", "/api/recycle/restore", "authenticated", false, false, s.restoreRecycle)
}

func readRecycleRequest(q *Request, input any) error {
	row, err := q.Body()
	if err != nil {
		return err
	}
	dec := json.NewDecoder(strings.NewReader(store.JSON(row)))
	dec.DisallowUnknownFields()
	if err = dec.Decode(input); err != nil {
		return invalid("回收请求格式无效")
	}
	return nil
}

func recycleRequestKey(q *Request) (string, error) {
	key := q.R.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 {
		return "", invalid("请提供有效的回收请求标识")
	}
	return key, nil
}

func planRecycle(ctx context.Context, tx *sql.Tx, principal *access.Principal, input contracts.RecycleRequest) (recyclePlan, error) {
	root, err := recycleRead(ctx, tx, input.Target, false)
	if err != nil {
		return recyclePlan{}, err
	}
	if root.row["deleted_at"] != nil {
		return recyclePlan{}, missing()
	}
	allowed, err := recycleAllowed(ctx, tx, principal, root)
	if err != nil {
		return recyclePlan{}, err
	}
	if !allowed {
		return recyclePlan{}, forbidden()
	}
	plan := recyclePlan{
		view:    contracts.RecyclePreview{Target: root.RecycleObject, Candidates: []contracts.RecycleCandidate{}, Blockers: []contracts.RecycleBlocker{}},
		objects: map[contracts.RecycleTarget]recycleObject{input.Target: root},
	}
	edges := map[contracts.RecycleTarget][]recycleEdge{}
	candidates := map[contracts.RecycleTarget]contracts.RecycleCandidate{}
	hidden := map[contracts.RecycleTarget]bool{}
	queue := []contracts.RecycleTarget{input.Target}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		children, err := recycleChildren(ctx, tx, plan.objects[parent])
		if err != nil {
			return recyclePlan{}, err
		}
		edges[parent] = children
		for _, edge := range children {
			target := edge.target
			if target == input.Target {
				continue
			}
			object, known := plan.objects[target]
			if !known {
				object, err = recycleRead(ctx, tx, target, false)
				if err != nil {
					return recyclePlan{}, err
				}
				if object.row["deleted_at"] != nil {
					continue
				}
				visible, err := recycleAllowed(ctx, tx, principal, object)
				if err != nil {
					return recyclePlan{}, err
				}
				if !visible {
					hidden[target] = true
					continue
				}
				plan.objects[target] = object
				queue = append(queue, target)
			}
			candidate := candidates[target]
			candidate.Object = object.RecycleObject
			candidate.Required = candidate.Required || edge.required
			candidate.Parents = append(candidate.Parents, parent)
			candidates[target] = candidate
		}
	}
	selected := map[contracts.RecycleTarget]bool{input.Target: true}
	for _, ref := range input.Selected {
		if _, ok := candidates[ref]; !ok || selected[ref] {
			return recyclePlan{}, invalid("所选对象不在当前回收范围内或已重复选择")
		}
		selected[ref] = true
	}
	plan.selected = slices.Collect(maps.Keys(selected))
	sortRecycleTargets(plan.selected)
	for _, ref := range slices.SortedFunc(maps.Keys(candidates), compareRecycleTargets) {
		candidate := candidates[ref]
		sortRecycleTargets(candidate.Parents)
		plan.view.Candidates = append(plan.view.Candidates, candidate)
	}
	for _, target := range plan.selected {
		if target != input.Target && !slices.ContainsFunc(candidates[target].Parents, func(parent contracts.RecycleTarget) bool { return selected[parent] }) {
			plan.block(target, "请先选择此对象的上级")
		}
		for _, edge := range edges[target] {
			if edge.required && !selected[edge.target] {
				message := "请选择回收依赖对象，或先解除关联"
				if hidden[edge.target] {
					message = "仍有关联对象需要其他管理员处理"
				}
				plan.block(target, message)
			}
		}
		object := plan.objects[target]
		if msg := recycleProtected(object); msg != "" {
			plan.block(target, msg)
		}
		if target.Type == "user" {
			if target.ID == principal.ID() {
				plan.block(target, "不能回收自己的账号")
			}
			admin, err := accountHasAdminGrant(ctx, tx, target.ID)
			if err != nil {
				return recyclePlan{}, err
			}
			if admin {
				plan.block(target, "请先撤销管理员身份")
			} else if within, err := accountWithinActor(ctx, tx, principal, target.ID); err != nil {
				return recyclePlan{}, err
			} else if !within {
				plan.block(target, "账号的权限超出你的管理范围，请联系平台管理员")
			}
		}
		refs, err := recycleReferences(ctx, tx, object, selected)
		if err != nil {
			return recyclePlan{}, err
		}
		for _, msg := range refs {
			plan.block(target, msg)
		}
	}
	plan.view.CanApply = len(plan.view.Blockers) == 0
	plan.locks = slices.Collect(maps.Keys(plan.objects))
	sortRecycleTargets(plan.locks)
	state := []string{}
	for _, ref := range plan.locks {
		state = append(state, recycleReferenceState(plan.objects[ref]))
	}
	plan.view.Token = store.Digest([]any{principal.ID(), root.RecycleObject, plan.view.Candidates, plan.view.Blockers, plan.selected, state})
	return plan, nil
}

func (p *recyclePlan) block(target contracts.RecycleTarget, message string) {
	blocker := contracts.RecycleBlocker{Target: target, Message: message}
	if !slices.Contains(p.view.Blockers, blocker) {
		p.view.Blockers = append(p.view.Blockers, blocker)
	}
}

func lockRecycleTransactions(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "LOCK TABLE recycle_batches IN SHARE ROW EXCLUSIVE MODE")
	return err
}

func recyclePrincipal(ctx context.Context, tx *sql.Tx, actor int64) (*access.Principal, error) {
	row, err := store.One(ctx, tx, "SELECT * FROM users WHERE id=$1 AND enabled=TRUE AND deleted_at IS NULL", actor)
	if err != nil {
		return nil, err
	}
	return access.LoadFrom(ctx, tx, row)
}

func (s *Server) applyRecycle(q *Request, input contracts.RecycleRequest, key string) (contracts.RecycleResult, error) {
	var result contracts.RecycleResult
	ctx := q.Context()
	input.Selected = slices.Clone(input.Selected)
	sortRecycleTargets(input.Selected)
	hash := store.Digest(input)
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := lockRecycleTransactions(ctx, tx); err != nil {
			return err
		}
		prior, err := store.Query(ctx, tx, "SELECT id,request_hash FROM recycle_batches WHERE actor_id=$1 AND request_key=$2", q.User.ID(), key)
		if err != nil {
			return err
		}
		if len(prior) > 0 {
			if prior[0]["request_hash"] != hash {
				return conflict("请求标识已用于其他回收")
			}
			result = contracts.RecycleResult{BatchID: store.Int(prior[0]["id"]), Items: append([]contracts.RecycleTarget{input.Target}, input.Selected...)}
			sortRecycleTargets(result.Items)
			return nil
		}
		actor, err := recyclePrincipal(ctx, tx, q.User.ID())
		if err != nil {
			return err
		}
		plan, err := planRecycle(ctx, tx, actor, input)
		if err != nil {
			return err
		}
		for _, target := range plan.locks {
			if _, err = recycleRead(ctx, tx, target, true); err != nil {
				return err
			}
		}
		actor, err = recyclePrincipal(ctx, tx, q.User.ID())
		if err != nil {
			return err
		}
		plan, err = planRecycle(ctx, tx, actor, input)
		if err != nil {
			return err
		}
		if q.R.Method == "DELETE" && input.Target.Type == "namespace" && q.R.URL.Query().Has("environment_id") {
			env := q.Int("environment_id")
			if env <= 0 {
				return invalid("环境编号无效")
			}
			if store.Int(plan.objects[input.Target].row["environment_id"]) != env {
				return missing()
			}
		}
		if input.PreviewToken != "" && plan.view.Token != input.PreviewToken {
			return conflict("回收影响已变化，请重新预览")
		}
		if !plan.view.CanApply {
			return conflict(plan.view.Blockers[0].Message)
		}
		batch, err := store.Insert(ctx, tx, "recycle_batches", store.Row{"actor_id": actor.ID(), "request_key": key, "request_hash": hash})
		if err != nil {
			return err
		}
		for _, target := range slices.Backward(plan.selected) {
			object := plan.objects[target]
			if err = recycleMark(ctx, tx, actor.ID(), object, batch); err != nil {
				return err
			}
			if err = recycleAudit(q, tx, object, batch, false); err != nil {
				return err
			}
		}
		result = contracts.RecycleResult{BatchID: batch, Items: plan.selected}
		return nil
	})
	return result, err
}

func (s *Server) deleteBusinessObject(q *Request, kind string, id int64) (any, error) {
	// The DELETE shortcut recycles an object without children; an Idempotency-Key makes a retry replay the
	// first result instead of answering 404 (OLD-SEC-19). Cascading removals go through preview/apply.
	key := strings.TrimSpace(q.R.Header.Get("Idempotency-Key"))
	if key == "" {
		key = security.Random(24)
	} else if len(key) < 8 || len(key) > 128 {
		return nil, invalid("Idempotency-Key 长度必须为 8–128 个字符")
	}
	_, err := s.applyRecycle(q, contracts.RecycleRequest{Target: contracts.RecycleTarget{Type: kind, ID: id}}, key)
	return nil, err
}

func recycleMark(ctx context.Context, tx *sql.Tx, actor int64, object recycleObject, batch int64) error {
	changes := "deleted_at=CURRENT_TIMESTAMP"
	if _, ok := object.row["updated_at"]; ok {
		changes += ",updated_at=CURRENT_TIMESTAMP"
	}
	if object.Type == "user" {
		changes += ",enabled=FALSE"
	}
	result, err := tx.ExecContext(ctx, "UPDATE "+recycleTypes[object.Type].table+" SET "+changes+" WHERE id=$1 AND deleted_at IS NULL", object.ID)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return conflict("回收对象状态已变化")
	}
	switch object.Type {
	case "user":
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=$1", object.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM api_tokens WHERE user_id=$1", object.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE subject_type='user' AND subject_id=$1 AND revoked_at IS NULL", object.ID)
	case "role":
		_, err = tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE custom_role_id=$1 AND revoked_at IS NULL", object.ID)
	case "project", "environment", "namespace":
		_, err = tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE scope_type=$1 AND scope_id=$2 AND revoked_at IS NULL", object.Type, object.ID)
	case "config_field":
		if object.row["category"] == "request" && store.Int(object.row["app_id"]) == 0 {
			row := store.Clone(object.row)
			row["enabled"] = false
			err = updateRequestFromCatalog(ctx, tx, object.ScopeID, actor, row, "")
		}
	}
	if err != nil {
		return err
	}
	relation, err := recycleRelation(ctx, tx, object)
	if err != nil {
		return err
	}
	_, err = store.Insert(ctx, tx, "recycle_items", store.Row{"batch_id": batch, "object_type": object.Type, "object_id": object.ID,
		"object_name": object.Name, "scope_type": object.ScopeType, "scope_id": object.ScopeID, "relation_data": store.JSON(relation)})
	return err
}

func recycleRelation(ctx context.Context, db store.Queryer, object recycleObject) (store.Row, error) {
	if object.Type == "service" {
		return store.One(ctx, db, "SELECT id AS namespace_id,cluster_id,environment_id,name AS namespace_name FROM namespaces WHERE id=$1", object.ScopeID)
	}
	return store.Row{}, nil
}

func recycleAudit(q *Request, tx *sql.Tx, object recycleObject, batch int64, restored bool) error {
	kind := map[string]string{"config_set": "config", "config_field": "environment.field", "workload_template": "workload.template"}[object.Type]
	if kind == "" {
		kind = object.Type
	}
	action := kind + ".delete"
	if restored {
		action = kind + ".restore"
	}
	fields := auditContext(store.Row{"actor_id": q.User.ID(), "object_name": object.Name, "scope_type": object.ScopeType, "scope_id": object.ScopeID, "recycle_batch_id": batch})
	_, err := tx.ExecContext(q.Context(), "INSERT INTO audit_logs(created_at,username,action,target,detail,ip) VALUES(CURRENT_TIMESTAMP,$1,$2,$3,$4,$5)",
		q.User.User["username"], action, store.String(object.ID), store.JSON(fields), q.ClientIP())
	return err
}

// recycleListLimit bounds how many removed objects of one type the recycle bin reads per request.
const recycleListLimit = 2000

func (s *Server) recycleList(q *Request) (any, error) {
	if !slices.ContainsFunc([]string{"project.manage", "cluster.manage", "settings.manage", "certificate.manage", "user.manage", "role.manage",
		"app.manage", "service.delete", "resource.manage", "config.manage", "environment.config", "service.config"}, q.User.Any) {
		return nil, forbidden()
	}
	ctx := q.Context()
	params := q.R.URL.Query()
	kind, view, batchFilter := params.Get("type"), params.Get("view"), q.Int("batch_id")
	if kind != "" && recycleTypes[kind].table == "" {
		return nil, invalid("回收对象类型无效")
	}
	if view != "" && view != "batches" {
		return nil, invalid("回收站视图无效")
	}
	metadata, err := s.DB.Query(ctx, `SELECT i.object_type,i.object_id,i.batch_id,u.username FROM recycle_items i
		JOIN recycle_batches b ON b.id=i.batch_id JOIN users u ON u.id=b.actor_id WHERE i.restored_at IS NULL`)
	if err != nil {
		return nil, err
	}
	index := map[contracts.RecycleTarget]store.Row{}
	for _, row := range metadata {
		index[contracts.RecycleTarget{Type: store.String(row["object_type"]), ID: store.Int(row["object_id"])}] = row
	}
	// Permission checks for service-owned configuration repeat the same service lookups; resolve each once.
	type serviceScope struct {
		namespace int64
		found     bool
	}
	services := map[int64]serviceScope{}
	namespaceOf := func(id int64) (int64, bool, error) {
		if known, ok := services[id]; ok {
			return known.namespace, known.found, nil
		}
		namespace, found, err := serviceNamespace(ctx, s.DB.SQL, id)
		if err == nil {
			services[id] = serviceScope{namespace, found}
		}
		return namespace, found, err
	}
	records := []contracts.RecycleRecord{}
	objects := map[contracts.RecycleTarget]recycleObject{}
	for _, name := range recycleOrder {
		// Batch grouping needs every type to find each batch's root object.
		if kind != "" && kind != name && view == "" {
			continue
		}
		table := recycleTypes[name]
		// The list shows the most recent removals of each type; older tombstones stay restorable by batch (OLD-SEC-12).
		rows, err := s.DB.Query(ctx, "SELECT "+recycleColumns(name)+" FROM "+table.table+" WHERE deleted_at IS NOT NULL"+table.predicate+" ORDER BY deleted_at DESC,id DESC LIMIT "+strconv.Itoa(recycleListLimit))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			ref := contracts.RecycleTarget{Type: name, ID: store.Int(row["id"])}
			object := recycleObjectFrom(ref, row)
			allowed, err := recycleAllowedWith(q.User, object, namespaceOf)
			if err != nil {
				return nil, err
			}
			if !allowed {
				continue
			}
			meta := index[ref]
			batch := store.Int(meta["batch_id"])
			if batchFilter > 0 && batch != batchFilter {
				continue
			}
			objects[ref] = object
			records = append(records, contracts.RecycleRecord{RecycleObject: object.RecycleObject, BatchID: batch,
				DeletedAt: store.String(row["deleted_at"]), DeletedBy: store.String(meta["username"]), CanRestore: true})
		}
	}
	matches := func(record contracts.RecycleRecord) bool {
		return (kind == "" || record.Type == kind) &&
			matchSearch(q, store.Row{"name": record.Name, "id": record.ID, "code": objects[record.RecycleTarget].row["code"]}, "name", "id", "code")
	}
	items := []contracts.RecycleRecord{}
	if view == "batches" {
		items = groupRecycleBatches(records, objects, matches)
	} else {
		for _, record := range records {
			if matches(record) {
				items = append(items, record)
			}
		}
	}
	slices.SortFunc(items, func(a, b contracts.RecycleRecord) int {
		if compared := strings.Compare(b.DeletedAt, a.DeletedAt); compared != 0 {
			return compared
		}
		return compareRecycleTargets(a.RecycleTarget, b.RecycleTarget)
	})
	limit, offset := pagination(q)
	total := len(items)
	offset = min(offset, total)
	return contracts.RecyclePage{Items: items[offset:min(offset+limit, total)], Total: total}, nil
}

// groupRecycleBatches returns one record per recycle batch: the object the batch was started from, with the
// number and kinds of objects removed with it. Records from before batches existed stand alone.
func groupRecycleBatches(records []contracts.RecycleRecord, objects map[contracts.RecycleTarget]recycleObject, matches func(contracts.RecycleRecord) bool) []contracts.RecycleRecord {
	members := map[int64][]contracts.RecycleRecord{}
	var out []contracts.RecycleRecord
	for _, record := range records {
		if record.BatchID > 0 {
			members[record.BatchID] = append(members[record.BatchID], record)
		} else if matches(record) {
			record.BatchSize = 1
			out = append(out, record)
		}
	}
	for _, batch := range members {
		inBatch := map[contracts.RecycleTarget]bool{}
		for _, record := range batch {
			inBatch[record.RecycleTarget] = true
		}
		root := -1
		for i, record := range batch {
			object := objects[record.RecycleTarget]
			parents := recycleParents(object)
			if record.Type == "resource" {
				if parent := store.Int(object.row["parent_id"]); parent > 0 {
					parents = append(parents, contracts.RecycleTarget{Type: "resource", ID: parent})
				}
			}
			if !slices.ContainsFunc(parents, func(parent contracts.RecycleTarget) bool { return inBatch[parent] }) &&
				(root < 0 || compareRecycleTargets(record.RecycleTarget, batch[root].RecycleTarget) < 0) {
				root = i
			}
		}
		if root < 0 {
			root = 0
		}
		if !slices.ContainsFunc(batch, matches) {
			continue
		}
		head := batch[root]
		head.BatchSize = len(batch)
		counts := map[string]int{}
		for i, record := range batch {
			if i != root {
				counts[record.Type]++
			}
		}
		for _, name := range recycleOrder {
			if counts[name] > 0 {
				head.BatchTypes = append(head.BatchTypes, contracts.RecycleTypeCount{Type: name, Count: counts[name]})
			}
		}
		out = append(out, head)
	}
	return out
}
