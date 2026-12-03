package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func restoreInput(q *Request) (contracts.RestoreRequest, map[contracts.RecycleTarget]bool, error) {
	var input contracts.RestoreRequest
	if err := readRecycleRequest(q, &input); err != nil {
		return input, nil, err
	}
	if len(input.Items) == 0 || input.BatchID < 0 || input.BatchID == 0 && len(input.Items) != 1 {
		return input, nil, invalid("请选择同一回收批次中的对象，旧记录须单独恢复")
	}
	sortRecycleTargets(input.Items)
	selected := map[contracts.RecycleTarget]bool{}
	for _, ref := range input.Items {
		if selected[ref] || recycleTypes[ref.Type].table == "" || ref.ID <= 0 {
			return input, nil, invalid("恢复对象无效或重复")
		}
		selected[ref] = true
	}
	return input, selected, nil
}

func (s *Server) restoreRecyclePreview(q *Request) (any, error) {
	input, selected, err := restoreInput(q)
	if err != nil {
		return nil, err
	}
	var view contracts.RestorePreview
	ctx := q.Context()
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		actor, err := recyclePrincipal(ctx, tx, q.User.ID())
		if err != nil {
			return err
		}
		view, err = s.planRecycleRestore(ctx, tx, actor, input, selected, false, nil)
		return err
	})
	return view, err
}

func (s *Server) restoreRecycle(q *Request) (any, error) {
	key, err := recycleRequestKey(q)
	if err != nil {
		return nil, err
	}
	input, selected, err := restoreInput(q)
	if err != nil {
		return nil, err
	}
	if input.PreviewToken == "" {
		return nil, invalid("请预览恢复影响后再确认")
	}
	hash := store.Digest(input)
	result := contracts.RecycleResult{BatchID: input.BatchID, Items: input.Items}
	ctx := q.Context()
	// Cluster reads happen before the recycle lock is taken; the locked plan compares database state only and
	// folds the same evidence into its token (OLD-SEC-11).
	online := s.restoreOnlineChecks(ctx, input)
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := lockRecycleTransactions(ctx, tx); err != nil {
			return err
		}
		prior, err := store.Query(ctx, tx, "SELECT request_hash,result FROM recycle_restorations WHERE actor_id=$1 AND request_key=$2", q.User.ID(), key)
		if err != nil {
			return err
		}
		if len(prior) != 0 {
			if prior[0]["request_hash"] != hash {
				return conflict("请求标识已用于其他恢复")
			}
			return json.Unmarshal([]byte(store.String(prior[0]["result"])), &result)
		}
		actor, err := recyclePrincipal(ctx, tx, q.User.ID())
		if err != nil {
			return err
		}
		preview, err := s.planRecycleRestore(ctx, tx, actor, input, selected, true, online)
		if err != nil {
			return err
		}
		if preview.Token != input.PreviewToken {
			return conflict("恢复影响已变化，请重新预览")
		}
		if !preview.CanApply {
			return conflict(preview.Blockers[0].Message)
		}
		for _, ref := range input.Items {
			object, err := recycleRead(ctx, tx, ref, false)
			if err != nil {
				return err
			}
			if err := restoreRecycleObject(ctx, tx, actor.ID(), object, input.BatchID); err != nil {
				return err
			}
			if err := recycleAudit(q, tx, object, input.BatchID, true); err != nil {
				return err
			}
		}
		_, err = store.Insert(ctx, tx, "recycle_restorations", store.Row{"actor_id": actor.ID(), "request_key": key, "request_hash": hash, "result": store.JSON(result)})
		return err
	})
	return result, err
}

func (s *Server) planRecycleRestore(ctx context.Context, tx *sql.Tx, actor *access.Principal, input contracts.RestoreRequest, selected map[contracts.RecycleTarget]bool, lock bool, online map[contracts.RecycleTarget]restoreOnline) (contracts.RestorePreview, error) {
	view := contracts.RestorePreview{Items: []contracts.RecycleObject{}, Blockers: []contracts.RecycleBlocker{}, OnlineChecks: []contracts.RestoreTargetCheck{}}
	objects := make(map[contracts.RecycleTarget]recycleObject, len(input.Items))
	locks := maps.Clone(selected)
	for _, ref := range input.Items {
		object, err := recycleRead(ctx, tx, ref, false)
		if err != nil {
			return view, err
		}
		allowed, err := recycleAllowed(ctx, tx, actor, object)
		if err != nil {
			return view, err
		}
		if !allowed {
			return view, forbidden()
		}
		objects[ref] = object
		for _, parent := range recycleParents(object) {
			locks[parent] = true
		}
	}
	if lock {
		lockOrder := slices.Collect(maps.Keys(locks))
		sortRecycleTargets(lockOrder)
		for _, ref := range lockOrder {
			_, err := recycleRead(ctx, tx, ref, true)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return view, err
			}
		}
		current, err := recyclePrincipal(ctx, tx, actor.ID())
		if err != nil {
			return view, err
		}
		actor = current
	}
	var state []string
	for _, ref := range input.Items {
		object := objects[ref]
		if lock {
			current, err := recycleRead(ctx, tx, ref, false)
			if err != nil {
				return view, err
			}
			allowed, err := recycleAllowed(ctx, tx, actor, current)
			if err != nil {
				return view, err
			}
			if !allowed {
				return view, forbidden()
			}
			if recycleReferenceState(object) != recycleReferenceState(current) {
				return view, conflict("恢复对象已变化，请重新预览")
			}
			object = current
		}
		view.Items = append(view.Items, object.RecycleObject)
		state = append(state, recycleReferenceState(object))
		meta, err := store.Query(ctx, tx, "SELECT batch_id,relation_data FROM recycle_items WHERE object_type=$1 AND object_id=$2 AND restored_at IS NULL", ref.Type, ref.ID)
		if err != nil {
			return view, err
		}
		if object.row["deleted_at"] == nil || len(meta) == 0 && input.BatchID != 0 || len(meta) > 0 && store.Int(meta[0]["batch_id"]) != input.BatchID {
			view.Blockers = append(view.Blockers, contracts.RecycleBlocker{Target: ref, Message: "该对象已恢复或属于其他回收批次"})
			continue
		}
		if len(meta) > 0 && len(store.Object(meta[0]["relation_data"])) > 0 {
			current, err := recycleRelation(ctx, tx, object)
			if err != nil {
				return view, err
			}
			if store.Digest(current) != store.Digest(store.Object(meta[0]["relation_data"])) {
				view.Blockers = append(view.Blockers, contracts.RecycleBlocker{Target: ref, Message: "原命名空间、环境或集群归属已变化"})
				continue
			}
		}
		if err = checkRecycleRestore(ctx, tx, object, selected, input.BatchID == 0); err != nil {
			var detail *APIError
			if !errors.As(err, &detail) {
				return view, err
			}
			view.Blockers = append(view.Blockers, contracts.RecycleBlocker{Target: ref, Message: detail.Detail})
			continue
		}
		if object.Type == "service" {
			prefetched, ok := online[ref]
			check, evidence, err := prefetched.check, prefetched.evidence, error(nil)
			if !ok {
				check, evidence, err = s.checkRestoreWorkload(ctx, tx, object)
			}
			if err != nil {
				return view, err
			}
			view.OnlineChecks = append(view.OnlineChecks, check)
			state = append(state, evidence)
			if check.State != "verified" && check.State != "unpublished" {
				view.Blockers = append(view.Blockers, contracts.RecycleBlocker{Target: ref, Message: check.Message})
			}
		}
	}
	view.CanApply = len(view.Blockers) == 0
	view.Token = store.Digest([]any{actor.ID(), input.BatchID, input.Items, view.Blockers, view.OnlineChecks, state})
	return view, nil
}

var recycleIdentities = map[string]string{
	"project":           "(lower(a.slug)=lower(d.slug) OR lower(a.name)=lower(d.name))",
	"app":               "a.name=d.name",
	"environment":       "lower(a.code)=lower(d.code)",
	"namespace":         "a.cluster_id=d.cluster_id AND a.name=d.name",
	"service":           "a.namespace_id=d.namespace_id AND a.name=d.name",
	"cluster":           "lower(a.name)=lower(d.name)",
	"registry":          "a.scope_type=d.scope_type AND a.scope_id=d.scope_id AND a.name=d.name",
	"resource":          "a.scope_type=d.scope_type AND a.scope_id=d.scope_id AND a.name=d.name",
	"certificate":       "COALESCE(a.environment_id,0)=COALESCE(d.environment_id,0) AND (a.name=d.name OR a.common_key=d.common_key)",
	"config_set":        "a.scope_type=d.scope_type AND a.scope_id=d.scope_id AND a.level=d.level AND a.name=d.name",
	"parameters":        "a.scope_type=d.scope_type AND a.scope_id=d.scope_id",
	"config_field":      "a.environment_id=d.environment_id AND a.key_name=d.key_name AND a.app_id=d.app_id AND (a.level=d.level OR (a.category='request' AND d.category='request')) AND (a.category=d.category OR (a.category IN ('runtime','structure','deployment') AND d.category IN ('runtime','structure','deployment')))",
	"preset":            "a.name=d.name",
	"workload_template": "a.builtin=FALSE AND COALESCE(a.environment_id,0)=COALESCE(d.environment_id,0) AND a.name=d.name",
	"user":              "lower(a.username)=lower(d.username)",
	"role":              "a.code=d.code",
}

func recycleHasCollision(ctx context.Context, db store.Queryer, object recycleObject) (bool, error) {
	table := recycleTypes[object.Type].table
	rows, err := store.Query(ctx, db, "SELECT a.id FROM "+table+" a JOIN "+table+" d ON d.id=$1 WHERE a.deleted_at IS NULL AND a.id<>d.id AND "+recycleIdentities[object.Type]+" LIMIT 1", object.ID)
	return len(rows) > 0, err
}

func checkRecycleRestore(ctx context.Context, tx *sql.Tx, object recycleObject, selected map[contracts.RecycleTarget]bool, legacy bool) error {
	if protection := recycleProtected(object); protection != "" {
		return conflict(protection)
	}
	if taken, err := recycleHasCollision(ctx, tx, object); err != nil {
		return err
	} else if taken {
		return conflict("已有同名活动对象或相同作用域配置，原记录仍在回收站")
	}
	for _, ref := range recycleParents(object) {
		if err := restoreRequires(ctx, tx, selected, ref); err != nil {
			return err
		}
	}
	switch object.Type {
	case "service":
		pid, nid, aid := object.row["project_id"], object.row["namespace_id"], object.row["app_id"]
		link, err := store.Query(ctx, tx, `SELECT p.project_id FROM project_namespaces p
			JOIN apps a ON a.project_id=p.project_id AND a.id=$3 WHERE p.project_id=$1 AND p.namespace_id=$2`, pid, nid, aid)
		if err != nil {
			return err
		}
		if len(link) == 0 {
			return conflict("请先恢复原项目与命名空间的分配关系")
		}
		target, err := store.Query(ctx, tx, "SELECT * FROM workload_targets WHERE service_id=$1", object.ID)
		if err != nil {
			return err
		}
		if len(target) == 0 && (store.Int(object.row["deployed_revision_id"]) > 0 || legacy) {
			return conflict("原工作负载登记无法核验，请先补齐目标记录")
		}
		if len(target) > 0 {
			other, err := store.Query(ctx, tx, `SELECT w.service_id FROM workload_targets w JOIN services s ON s.id=w.service_id AND s.deleted_at IS NULL
				JOIN namespaces n ON n.id=w.namespace_id JOIN namespaces original ON original.id=$1 AND n.cluster_id=original.cluster_id AND n.name=original.name
				WHERE w.kind=$2 AND w.name=$3 AND w.service_id<>$4 AND (w.ownership='managed' OR $5='managed' OR w.container=$6)`,
				nid, target[0]["kind"], target[0]["name"], object.ID, target[0]["ownership"], target[0]["container"])
			if err != nil {
				return err
			}
			if len(other) > 0 {
				return conflict("原工作负载已分配给其他服务")
			}
		}
		if err := checkRestoredServiceReferences(ctx, tx, object.ID, selected); err != nil {
			return err
		}
	case "resource", "registry":
		return checkRestoredResource(ctx, tx, object, selected, legacy)
	case "config_set":
		values, err := store.Query(ctx, tx, "SELECT certificate_id AS id FROM config_certificate_refs WHERE config_set_version_id=$1", object.row["current_version_id"])
		if err != nil {
			return err
		}
		for _, row := range values {
			if err = restoreRequires(ctx, tx, selected, contracts.RecycleTarget{Type: "certificate", ID: store.Int(row["id"])}); err != nil {
				return err
			}
		}
	case "config_field":
		return checkRestoredField(ctx, tx, object, selected)
	case "environment":
		rows, err := store.Query(ctx, tx, "SELECT target_type,target_id FROM environment_selections WHERE environment_id=$1", object.ID)
		if err != nil {
			return err
		}
		rows = append(rows, store.Row{"target_type": "swr", "target_id": object.row["erp_base_registry_id"]})
		for _, row := range rows {
			if err = restoreEnvironmentTarget(ctx, tx, selected, row); err != nil {
				return err
			}
		}
		if id := store.Int(object.row["workload_template_version_id"]); id > 0 {
			if err = restoreWorkloadReference(ctx, tx, selected, id); err != nil {
				return err
			}
		}
	}
	return checkDormantScope(ctx, tx, object, selected)
}

func restoreRequires(ctx context.Context, tx *sql.Tx, selected map[contracts.RecycleTarget]bool, ref contracts.RecycleTarget) error {
	if selected[ref] {
		return nil
	}
	object, err := recycleRead(ctx, tx, ref, false)
	if errors.Is(err, sql.ErrNoRows) || err == nil && object.row["deleted_at"] != nil {
		return conflict("原所属范围或依赖对象不可用，请先恢复关联对象")
	}
	if err != nil {
		return err
	}
	for _, parent := range recycleParents(object) {
		if err := restoreRequires(ctx, tx, selected, parent); err != nil {
			return err
		}
	}
	return nil
}

func restoreWorkloadReference(ctx context.Context, tx *sql.Tx, selected map[contracts.RecycleTarget]bool, id int64) error {
	row, err := store.One(ctx, tx, "SELECT template_id FROM workload_template_versions WHERE id=$1", id)
	if errors.Is(err, sql.ErrNoRows) {
		return conflict("原模板版本不可用")
	}
	if err != nil {
		return err
	}
	return restoreRequires(ctx, tx, selected, contracts.RecycleTarget{Type: "workload_template", ID: store.Int(row["template_id"])})
}

func restoreEnvironmentTarget(ctx context.Context, tx *sql.Tx, selected map[contracts.RecycleTarget]bool, row store.Row) error {
	id := store.Int(row["target_id"])
	if id <= 0 {
		return nil
	}
	kind := store.String(row["target_type"])
	if kind == "namespace" || kind == "cluster" || kind == "certificate" {
		return restoreRequires(ctx, tx, selected, contracts.RecycleTarget{Type: kind, ID: id})
	}
	if delivery.ResourceTypes[kind] != nil {
		return restoreResourceRequires(ctx, tx, selected, id)
	}
	return nil
}

func restoreResourceRequires(ctx context.Context, tx *sql.Tx, selected map[contracts.RecycleTarget]bool, id int64) error {
	if selected[contracts.RecycleTarget{Type: "resource", ID: id}] || selected[contracts.RecycleTarget{Type: "registry", ID: id}] {
		return nil
	}
	rows, err := store.Query(ctx, tx, "SELECT scope_type,scope_id FROM resources WHERE id=$1 AND deleted_at IS NULL", id)
	if err == nil && len(rows) == 0 {
		return conflict("原资源版本的登记对象不可用，请先恢复资源")
	}
	if err != nil || store.Int(rows[0]["scope_id"]) == 0 {
		return err
	}
	return restoreRequires(ctx, tx, selected, contracts.RecycleTarget{Type: store.String(rows[0]["scope_type"]), ID: store.Int(rows[0]["scope_id"])})
}

func checkDormantScope(ctx context.Context, tx *sql.Tx, object recycleObject, selected map[contracts.RecycleTarget]bool) error {
	switch object.Type {
	case "environment", "project", "namespace", "service":
		rows, err := store.Query(ctx, tx, `SELECT DISTINCT b.certificate_id FROM config_sets c JOIN config_certificate_refs b ON b.config_set_version_id=c.current_version_id
			WHERE c.deleted_at IS NULL AND c.scope_type=$1 AND c.scope_id=$2`, object.Type, object.ID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err = restoreRequires(ctx, tx, selected, contracts.RecycleTarget{Type: "certificate", ID: store.Int(row["certificate_id"])}); err != nil {
				return err
			}
		}
	}
	if object.Type == "environment" || object.Type == "app" {
		column := "t.environment_id"
		if object.Type == "app" {
			column = "t.app_id"
		}
		rows, err := store.Query(ctx, tx, `SELECT t.app_id,t.environment_id,t.spec,c.certificate_id FROM environment_app_templates t
			JOIN environments e ON e.id=t.environment_id JOIN apps a ON a.id=t.app_id
			LEFT JOIN app_template_certificates c ON c.environment_id=t.environment_id AND c.app_id=t.app_id WHERE `+column+"=$1", object.ID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			other := contracts.RecycleTarget{Type: "app", ID: store.Int(row["app_id"])}
			if object.Type == "app" {
				other = contracts.RecycleTarget{Type: "environment", ID: store.Int(row["environment_id"])}
			}
			if err = restoreRequires(ctx, tx, selected, other); err != nil {
				var unavailable *APIError
				if errors.As(err, &unavailable) {
					continue
				}
				return err
			}
			if cert := store.Int(row["certificate_id"]); cert > 0 {
				if err = restoreRequires(ctx, tx, selected, contracts.RecycleTarget{Type: "certificate", ID: cert}); err != nil {
					return err
				}
			}
			if version := store.Int(store.Object(row["spec"])["workload_template_version_id"]); version > 0 {
				if err = restoreWorkloadReference(ctx, tx, selected, version); err != nil {
					return err
				}
			}
		}
	}
	if object.Type == "environment" || object.Type == "namespace" {
		rows, err := store.Query(ctx, tx, "SELECT id FROM resources WHERE scope_type=$1 AND scope_id=$2 AND deleted_at IS NULL", object.Type, object.ID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			resource, err := recycleRead(ctx, tx, contracts.RecycleTarget{Type: "resource", ID: store.Int(row["id"])}, false)
			if err != nil {
				return err
			}
			if err = checkRestoredResource(ctx, tx, resource, selected, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkRestoredResource(ctx context.Context, tx *sql.Tx, object recycleObject, selected map[contracts.RecycleTarget]bool, legacy bool) error {
	parent := store.Int(object.row["parent_id"])
	if parent > 0 {
		if err := restoreResourceRequires(ctx, tx, selected, parent); err != nil {
			return err
		}
	}
	deps, err := store.Query(ctx, tx, "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1", object.ID)
	if err != nil {
		return err
	}
	def := delivery.ResourceTypes[store.String(object.row["type"])]
	if def == nil {
		return conflict("原资源类型已不可用")
	}
	if legacy && parent == 0 && (def["parent"] != nil || len(store.Array(def["dependencies"])) != 0) && len(deps) == 0 {
		return conflict("旧记录的原资源依赖无法核验，请先补齐依赖")
	}
	for _, dep := range deps {
		if err = restoreResourceRequires(ctx, tx, selected, store.Int(dep["dependency_id"])); err != nil {
			return err
		}
	}
	return nil
}

func checkRestoredServiceReferences(ctx context.Context, tx *sql.Tx, id int64, selected map[contracts.RecycleTarget]bool) error {
	rows, err := store.Query(ctx, tx, "SELECT resource_id,pinned_chain FROM service_resource_bindings WHERE service_id=$1", id)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err = restoreResourceRequires(ctx, tx, selected, store.Int(row["resource_id"])); err != nil {
			return err
		}
		for _, entry := range store.Array(row["pinned_chain"]) {
			if resource := store.Int(store.Object(entry)["resource_id"]); resource > 0 {
				if err = restoreResourceRequires(ctx, tx, selected, resource); err != nil {
					return err
				}
			}
		}
	}
	certs, err := store.Query(ctx, tx, "SELECT certificate_id FROM unit_certificates WHERE service_id=$1", id)
	if err != nil {
		return err
	}
	for _, row := range certs {
		if err = restoreRequires(ctx, tx, selected, contracts.RecycleTarget{Type: "certificate", ID: store.Int(row["certificate_id"])}); err != nil {
			return err
		}
	}
	return nil
}

func checkRestoredField(ctx context.Context, tx *sql.Tx, object recycleObject, selected map[contracts.RecycleTarget]bool) error {
	for _, pin := range store.Array(object.row["bindings"]) {
		row := store.Object(pin)
		if err := restoreEnvironmentTarget(ctx, tx, selected, store.Row{"target_type": row["type"], "target_id": row["id"]}); err != nil {
			return err
		}
	}
	if object.row["category"] == "request" && store.Int(object.row["app_id"]) == 0 {
		rows, err := store.Query(ctx, tx, "SELECT entries FROM environment_requests WHERE environment_id=$1", object.ScopeID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			for _, entry := range store.Array(row["entries"]) {
				if store.Object(entry)["key"] == object.row["key_name"] {
					return conflict("当前环境已配置同名申请参数")
				}
			}
		}
	}
	return nil
}

func restoreRecycleObject(ctx context.Context, tx *sql.Tx, actor int64, object recycleObject, batch int64) error {
	changes := "deleted_at=NULL"
	if _, ok := object.row["updated_at"]; ok {
		changes += ",updated_at=CURRENT_TIMESTAMP"
	}
	if object.Type == "user" {
		// 恢复的账号一律保持停用，须重新启用并授权（DESIGN 7.2）。旧墓碑没有经过移入时的停用与会话清理（SEC-02）。
		changes += ",enabled=FALSE"
	}
	result, err := tx.ExecContext(ctx, "UPDATE "+recycleTypes[object.Type].table+" SET "+changes+" WHERE id=$1 AND deleted_at IS NOT NULL", object.ID)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return conflict("恢复对象状态已变化")
	}
	if object.Type == "user" {
		for _, statement := range []string{"DELETE FROM sessions WHERE user_id=$1", "DELETE FROM api_tokens WHERE user_id=$1"} {
			if _, err = tx.ExecContext(ctx, statement, object.ID); err != nil {
				return err
			}
		}
	}
	if object.Type == "service" {
		// A restored unit that follows its application uses the application's artifact as it is now.
		if err = followAppArtifact(ctx, tx, object.ID); err != nil {
			return err
		}
	}
	if object.Type == "config_field" && object.row["category"] == "request" && store.Int(object.row["app_id"]) == 0 {
		if err = updateRequestFromCatalog(ctx, tx, object.ScopeID, actor, object.row, ""); err != nil {
			return err
		}
	}
	if batch == 0 {
		// Legacy tombstones may still hold grants that would become effective if left in place.
		switch object.Type {
		case "project", "environment", "namespace":
			_, err = tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE scope_type=$1 AND scope_id=$2 AND revoked_at IS NULL", object.Type, object.ID)
		case "role":
			_, err = tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE custom_role_id=$1 AND revoked_at IS NULL", object.ID)
		case "user":
			_, err = tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE subject_type='user' AND subject_id=$1 AND revoked_at IS NULL", object.ID)
		}
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE recycle_items SET restored_at=CURRENT_TIMESTAMP,restored_by=$1 WHERE batch_id=$2 AND object_type=$3 AND object_id=$4 AND restored_at IS NULL", actor, batch, object.Type, object.ID)
	return err
}

type restoreOnline struct {
	check    contracts.RestoreTargetCheck
	evidence string
}

// restoreOnlineChecks reads the live workload of every service in a restore request without holding locks.
func (s *Server) restoreOnlineChecks(ctx context.Context, input contracts.RestoreRequest) map[contracts.RecycleTarget]restoreOnline {
	online := map[contracts.RecycleTarget]restoreOnline{}
	for _, ref := range input.Items {
		if ref.Type != "service" {
			continue
		}
		// Anything that cannot be read here is left to the locked plan, which reports it the usual way.
		object, err := recycleRead(ctx, s.DB.SQL, ref, false)
		if err != nil {
			continue
		}
		if check, evidence, err := s.checkRestoreWorkload(ctx, s.DB.SQL, object); err == nil {
			online[ref] = restoreOnline{check, evidence}
		}
	}
	return online
}
