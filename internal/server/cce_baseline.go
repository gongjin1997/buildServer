package server

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/ccebaseline"
	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Baselines are administrative, explicit imports. They never contact a cluster,
// create a release, reserve a live workload, or manufacture a Secret value.
func (s *Server) cceBaselineRoutes() {
	const base = "/api/environments/{id}/cce-baseline"
	s.Handle("GET", base, "platform.admin", false, false, func(q *Request) (any, error) {
		if !q.User.Can("platform.admin") {
			return nil, forbidden()
		}
		if _, err := s.get(q.Context(), "environments", q.ID()); err != nil {
			return nil, err
		}
		row, err := s.DB.One(q.Context(), "SELECT id,source_digest,plan_json,result_json,created_at FROM environment_baselines WHERE environment_id=$1 ORDER BY id DESC LIMIT 1", q.ID())
		if errors.Is(err, sql.ErrNoRows) {
			return store.Row{"baseline": nil}, nil
		}
		if err != nil {
			return nil, err
		}
		row["plan"], row["result"] = store.Object(row["plan_json"]), store.Object(row["result_json"])
		result := store.Object(row["result"])
		result["id"], result["already_applied"] = row["id"], true
		delete(row, "plan_json")
		delete(row, "result_json")
		q.W.Header().Set("Cache-Control", "no-store")
		return store.Row{"baseline": row}, nil
	})
	for _, action := range []string{"preview", "apply"} {
		s.Handle("POST", base+"/"+action, "platform.admin", false, false, func(q *Request) (any, error) {
			return s.cceBaseline(q, strings.HasSuffix(q.R.URL.Path, "/apply"))
		})
	}
}

func (s *Server) cceBaseline(q *Request, apply bool) (any, error) {
	if !q.User.Can("platform.admin") {
		return nil, forbidden()
	}
	var m store.Row
	decoder := json.NewDecoder(http.MaxBytesReader(q.W, q.R.Body, 5<<20))
	decoder.UseNumber()
	if err := decoder.Decode(&m); err != nil || m == nil {
		return nil, invalid("铺底请求必须为不超过 5 MiB 的 JSON 对象")
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return nil, invalid("铺底请求包含多余内容")
	}
	raw, err := json.Marshal(m["snapshot"])
	if err != nil {
		return nil, invalid("快照 JSON 无效")
	}
	options := ccebaseline.Options{}
	optionJSON, err := json.Marshal(store.Row{"repository_aliases": m["repository_aliases"], "project_names": m["project_names"]})
	if err != nil || json.Unmarshal(optionJSON, &options) != nil {
		return nil, invalid("仓库别名或项目名称必须是字符串映射")
	}
	plan, err := ccebaseline.Analyze(raw, store.String(m["display_names"]), options)
	if err != nil {
		return nil, invalid(err.Error())
	}
	load := func(db store.Queryer) (store.Row, error) { return loadCCEBaselineState(q.Context(), db, q.ID()) }
	state, err := load(s.DB.SQL)
	if err != nil {
		return nil, err
	}
	if store.String(store.Object(state["environment"])["tier"]) != plan.Tier {
		return nil, invalid("快照环境级别与当前环境不一致")
	}
	// Site-owned sensitivity definitions are authoritative over heuristics from
	// the snapshot. Never persist a value that this environment classifies secret.
	secretKeys := map[string]bool{}
	for _, field := range baselineRows(state, "fields") {
		if store.Bool(store.Object(field["definition"])["secret"]) {
			secretKeys[store.String(field["key_name"])] = true
		}
	}
	for i := range plan.Fields {
		f := &plan.Fields[i]
		if secretKeys[f.Key] {
			f.Value = nil
			f.Secret = true
			f.Pending = true
			f.Kind = "secret_env"
			f.Reason = "现有环境目录将此键定义为敏感，只保留键和来源"
		}
	}
	// Names, aliases and sensitivity are part of the reviewed input, not only its hash.
	inputHash := store.Digest([]any{plan, store.Int(m["cluster_id"])})
	identity := fmt.Sprintf("cce-baseline/%d/%d/%s/", q.User.ID(), q.ID(), inputHash)
	stamp := func(current store.Row) string { return identity + store.Digest(current) }
	previous := func(db store.Queryer) (store.Row, error) {
		r, e := store.One(q.Context(), db, "SELECT id,result_json FROM environment_baselines WHERE environment_id=$1 AND source_digest=$2", q.ID(), inputHash)
		if e != nil {
			return nil, e
		}
		result := store.Object(r["result_json"])
		result["id"], result["already_applied"] = r["id"], true
		return result, nil
	}
	if !apply {
		if old, e := previous(s.DB.SQL); e == nil {
			return store.Row{"plan": plan, "counts": old["counts"], "actions": []store.Row{}, "already_applied": true, "preview_token": ""}, nil
		} else if !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
		result, err := s.materializeCCEBaseline(q, nil, plan, state, store.Int(m["cluster_id"]))
		if err != nil {
			return nil, err
		}
		token, err := s.Box.Encrypt(stamp(state))
		if err != nil {
			return nil, err
		}
		result["plan"], result["preview_token"], result["already_applied"] = plan, token, false
		q.W.Header().Set("Cache-Control", "no-store")
		return result, nil
	}
	if store.String(m["preview_token"]) == "" {
		return nil, fail(409, "CCE_BASELINE_PREVIEW_REQUIRED", "请先预览本次铺底")
	}
	confirmed, err := s.Box.Decrypt(store.String(m["preview_token"]))
	if err != nil {
		return nil, fail(409, "CCE_BASELINE_PLAN_CHANGED", "铺底预览无效，请重新预览")
	}
	if !strings.HasPrefix(confirmed, identity) {
		return nil, fail(409, "CCE_BASELINE_PLAN_CHANGED", "铺底输入或操作者已变化，请重新预览")
	}
	var result store.Row
	err = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if _, e := store.One(q.Context(), tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); e != nil {
			return e
		}
		// All data used to make a preserve/create decision remains stable until commit. Other writers never
		// take an advisory lock, so only table locks keep concurrent edits out of this rare, short apply.
		if _, e := tx.ExecContext(q.Context(), "LOCK TABLE projects,apps,clusters,namespaces,resources,resource_versions,environment_catalog,environment_selections,environment_app_templates,project_namespaces,project_registry_orgs,app_config_artifact_drafts,services,workload_targets IN SHARE ROW EXCLUSIVE MODE"); e != nil {
			return e
		}
		if old, e := previous(tx); e == nil {
			result = old
			return nil
		} else if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		fresh, e := load(tx)
		if e != nil {
			return e
		}
		if !hmac.Equal([]byte(confirmed), []byte(stamp(fresh))) {
			return fail(409, "CCE_BASELINE_PLAN_CHANGED", "环境或配置已变化，请重新预览铺底")
		}
		result, e = s.materializeCCEBaseline(q, tx, plan, fresh, store.Int(m["cluster_id"]))
		if e != nil {
			return e
		}
		delete(result, "actions")
		id, e := store.Insert(q.Context(), tx, "environment_baselines", store.Row{"environment_id": q.ID(), "source_digest": inputHash, "plan_json": store.JSON(plan), "result_json": store.JSON(result), "created_by": q.User.ID()})
		if e != nil {
			return e
		}
		result["id"], result["already_applied"] = id, false
		return insertAudit(q.Context(), tx, q.User, "environment.cce_baseline.apply", store.String(q.ID()), q.R.RemoteAddr, store.Row{"baseline_id": id, "source_digest": plan.SourceDigest, "counts": result["counts"]})
	})
	return result, err
}

func loadCCEBaselineState(ctx context.Context, db store.Queryer, env int64) (store.Row, error) {
	e, err := store.One(ctx, db, "SELECT id,name,tier,version FROM environments WHERE id=$1 AND deleted_at IS NULL", env)
	if err != nil {
		return nil, err
	}
	state := store.Row{"environment": e}
	queries := []struct {
		key, sql string
		args     []any
	}{
		{"projects", "SELECT id,name,slug,deleted_at FROM projects ORDER BY id", nil},
		{"apps", "SELECT id,name,project_id,data,build_profile,updated_at,deleted_at FROM apps ORDER BY id", nil},
		{"clusters", "SELECT id,name,tiers,version,deleted_at FROM clusters ORDER BY id", nil},
		{"namespaces", "SELECT id,name,cluster_id,environment_id,tier,deleted_at FROM namespaces ORDER BY id", nil},
		{"resources", "SELECT r.id,r.name,r.type,r.scope_type,r.scope_id,r.deleted_at,v.number,v.attributes FROM resources r LEFT JOIN resource_versions v ON v.id=r.current_version_id ORDER BY r.id", nil},
		{"fields", "SELECT id,category,key_name,level,app_id,definition,value_text,ciphertext,enabled,locked,version,deleted_at FROM environment_catalog WHERE environment_id=$1 ORDER BY id", []any{env}},
		{"selections", "SELECT requirement,target_type,target_id,target_organization FROM environment_selections WHERE environment_id=$1 ORDER BY requirement", []any{env}},
		{"templates", "SELECT app_id,version,spec FROM environment_app_templates WHERE environment_id=$1 ORDER BY app_id", []any{env}},
		{"project_namespaces", "SELECT project_id,namespace_id FROM project_namespaces ORDER BY project_id,namespace_id", nil},
		{"artifact_drafts", "SELECT app_id,version FROM app_config_artifact_drafts ORDER BY app_id", nil},
		{"units", `SELECT s.id,s.name,s.namespace_id,t.kind AS target_kind,t.name AS target_name FROM services s
			JOIN namespaces n ON n.id=s.namespace_id LEFT JOIN workload_targets t ON t.service_id=s.id
			WHERE n.environment_id=$1 AND s.deleted_at IS NULL ORDER BY s.id`, []any{env}},
	}
	for _, x := range queries {
		rows, e := store.Query(ctx, db, x.sql, x.args...)
		if e != nil {
			return nil, e
		}
		state[x.key] = rows
	}
	return state, nil
}

var baselineProjectKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func baselineRows(state store.Row, name string) []store.Row {
	rows, _ := state[name].([]store.Row)
	return rows
}

// tx=nil performs exactly the same decisions with temporary negative IDs.
func (s *Server) materializeCCEBaseline(q *Request, tx *sql.Tx, plan *ccebaseline.Plan, state store.Row, clusterID int64) (store.Row, error) {
	ctx := q.Context()
	apply := tx != nil
	counts := store.Row{"create": 0, "update": 0, "keep": 0, "pending": 0}
	actions := []store.Row{}
	add := func(typ, key, name, action, reason string) {
		counts[action] = store.Int(counts[action]) + 1
		counts[typ+"_"+action] = store.Int(counts[typ+"_"+action]) + 1
		actions = append(actions, store.Row{"type": typ, "key": key, "name": name, "action": action, "reason": reason})
	}
	find := func(rows []store.Row, match func(store.Row) bool) store.Row {
		for _, r := range rows {
			if match(r) {
				return r
			}
		}
		return nil
	}
	active := func(r store.Row) bool { return r != nil && r["deleted_at"] == nil }
	explicitCluster := clusterID > 0
	for _, sel := range baselineRows(state, "selections") {
		if sel["requirement"] == "cluster" {
			id := store.Int(sel["target_id"])
			if clusterID > 0 && clusterID != id {
				return nil, invalid("所选集群与环境已有绑定不一致")
			}
			clusterID = id
		}
	}
	if clusterID == 0 {
		for _, c := range baselineRows(state, "clusters") {
			if active(c) && c["name"] == plan.ClusterName {
				if clusterID != 0 {
					return nil, invalid("集群名称不唯一，请明确指定集群")
				}
				clusterID = store.Int(c["id"])
			}
		}
	}
	cluster := find(baselineRows(state, "clusters"), func(r store.Row) bool { return store.Int(r["id"]) == clusterID })
	if !active(cluster) || !usableInTier(cluster["tiers"], plan.Tier) {
		return nil, invalid("请先登记与快照对应的集群连接，或指定匹配的 cluster_id")
	}
	if !explicitCluster && cluster["name"] != plan.ClusterName {
		return nil, invalid("环境所选集群与快照名称不同，请明确指定 cluster_id 后再预览")
	}
	projects := map[string]int64{}
	apps := map[string]int64{}
	namespaces := map[string]int64{}
	resources := map[string]int64{}
	nextID := int64(-1)
	temporary := func() int64 { nextID--; return nextID }
	for _, p := range plan.Projects {
		if !baselineProjectKey.MatchString(p.Key) || len([]rune(p.Name)) > 128 {
			return nil, invalid("快照项目标识或名称无效")
		}
		r := find(baselineRows(state, "projects"), func(r store.Row) bool { return r["slug"] == p.Key })
		if r == nil {
			// Existing application ownership is authoritative even if its project's
			// local slug differs from the deployment's external project identifier.
			var owner int64
			for _, a := range plan.Applications {
				if a.ProjectKey != p.Key {
					continue
				}
				for _, known := range baselineRows(state, "apps") {
					if !active(known) || known["name"] != a.Name {
						continue
					}
					id := store.Int(known["project_id"])
					if owner != 0 && owner != id {
						return nil, conflict("同一快照项目对应多个已有项目，请先核对应用归属")
					}
					owner = id
				}
			}
			if owner != 0 {
				r = find(baselineRows(state, "projects"), func(r store.Row) bool { return store.Int(r["id"]) == owner })
			}
		}
		if r != nil && !active(r) {
			return nil, conflict("快照项目已在回收站，请先恢复项目")
		}
		if r == nil {
			id := temporary()
			if apply {
				var err error
				id, err = store.Insert(ctx, tx, "projects", store.Row{"slug": p.Key, "name": p.Name, "created_at": now(), "updated_at": now()})
				if err != nil {
					return nil, err
				}
			}
			projects[p.Key] = id
			add("project", p.Key, p.Name, "create", "按快照项目标识登记")
		} else {
			projects[p.Key] = store.Int(r["id"])
			add("project", p.Key, store.String(r["name"]), "keep", "保留已有项目名称")
		}
	}
	for _, a := range plan.Applications {
		pid := projects[a.ProjectKey]
		if pid == 0 {
			return nil, invalid("应用缺少项目映射")
		}
		r := find(baselineRows(state, "apps"), func(r store.Row) bool { return store.Int(r["project_id"]) == pid && r["name"] == a.Name })
		if r != nil && !active(r) {
			return nil, conflict("快照应用已在回收站，请先恢复应用")
		}
		data := store.Object(r["data"])
		if r == nil {
			data = store.Row{"repository": a.Repository, "organization": a.Organization, "display_name": a.DisplayName}
			if err := normalizeERPApp(data); err != nil {
				return nil, err
			}
		}
		before := store.JSON(data)
		if store.String(data["display_name"]) == "" {
			data["display_name"] = a.DisplayName
		}
		for key, value := range map[string]string{"tier_organizations": a.Organization, "tier_repositories": a.Repository} {
			values := store.Object(data[key])
			if values == nil {
				values = store.Row{}
			}
			if store.String(values[plan.Tier]) == "" {
				values[plan.Tier] = value
			}
			data[key] = map[string]any(values)
		}
		if err := normalizeAppTargetFields(data); err != nil {
			return nil, err
		}
		if r == nil {
			id := temporary()
			if apply {
				var err error
				id, err = store.Insert(ctx, tx, "apps", store.Row{"project_id": pid, "name": a.Name, "display_name": store.String(data["display_name"]), "data": store.JSON(data), "build_profile": "erp", "created_at": now(), "updated_at": now()})
				if err != nil {
					return nil, err
				}
			}
			apps[a.Key] = id
			add("application", a.Key, a.Name, "create", "登记中文名称与本环境镜像位置")
		} else {
			apps[a.Key] = store.Int(r["id"])
			action := "keep"
			if before != store.JSON(data) {
				action = "update"
				if apply {
					if err := store.Update(ctx, tx, "apps", apps[a.Key], store.Row{"display_name": store.String(data["display_name"]), "data": store.JSON(data), "updated_at": now()}); err != nil {
						return nil, err
					}
				}
			}
			add("application", a.Key, a.Name, action, "仅补充缺失名称和镜像位置，保留已配置值")
		}
	}
	for _, name := range plan.Namespaces {
		if len(name) > 63 || !dnsName.MatchString(name) {
			return nil, invalid("快照命名空间名称无效")
		}
		r := find(baselineRows(state, "namespaces"), func(r store.Row) bool { return r["name"] == name && store.Int(r["cluster_id"]) == clusterID })
		if r != nil && (!active(r) || store.Int(r["environment_id"]) != q.ID()) {
			return nil, conflict("命名空间已被其他环境使用或在回收站：" + name)
		}
		if r == nil {
			id := temporary()
			if apply {
				var err error
				defaultPolicy := store.JSON(store.Row{
					"service_types":           []string{"ClusterIP", "NodePort"},
					"hpa_enabled":             true,
					"max_replicas":            20,
					"require_readiness_probe": true,
					"ingress":                 store.Row{"enabled": true},
				})
				id, err = store.Insert(ctx, tx, "namespaces", store.Row{"name": name, "cluster_id": clusterID, "environment_id": q.ID(), "tier": plan.Tier, "policy_json": defaultPolicy, "created_at": now(), "updated_at": now()})
				if err != nil {
					return nil, err
				}
			}
			namespaces[name] = id
			add("namespace", name, name, "create", "只登记平台归属并初始化可用命名空间策略；集群就绪仍需在线检查")
		} else {
			namespaces[name] = store.Int(r["id"])
			add("namespace", name, name, "keep", "保留已有命名空间")
		}
	}
	assigned := map[string]bool{}
	for _, r := range baselineRows(state, "project_namespaces") {
		assigned[fmt.Sprint(r["project_id"], "/", r["namespace_id"])] = true
	}
	existingUnits := baselineRows(state, "units")
	for _, u := range plan.Units {
		pid, nid := projects[u.ProjectKey], namespaces[u.Namespace]
		key := fmt.Sprint(pid, "/", nid)
		if !assigned[key] {
			if apply {
				if _, e := tx.ExecContext(ctx, "INSERT INTO project_namespaces(project_id,namespace_id,created_at) VALUES($1,$2,CURRENT_TIMESTAMP)", pid, nid); e != nil {
					return nil, e
				}
			}
			assigned[key] = true
			add("namespace_assignment", u.ProjectKey+"/"+u.Namespace, u.Namespace, "create", "按快照归属分配命名空间")
		}
		// Every observed workload becomes a unit of the environment, pending an online check.
		w := snapshotWorkload{Namespace: u.Namespace, Kind: u.Kind, Name: u.Name, Container: u.Container, UID: u.UID, Image: u.Image,
			NamespaceID: nid, ProjectID: pid, AppID: apps[u.AppKey]}
		action, reason := unitDraftDecision(w, assigned, existingUnits)
		if action == "create" {
			// A workload with several containers yields one unit; the first container that maps to an application wins.
			id := temporary()
			if apply {
				var e error
				if id, e = s.insertDraftUnit(ctx, tx, q.User.ID(), q.ID(), w); e != nil {
					return nil, e
				}
			}
			existingUnits = append(existingUnits, store.Row{"id": id, "name": w.Name, "namespace_id": nid, "target_kind": w.Kind, "target_name": w.Name})
		}
		add("unit", u.Key, u.Name, action, reason)
	}
	existingELBIDs := map[string]bool{}
	for _, x := range baselineRows(state, "resources") {
		if active(x) && x["type"] == "elb" && x["scope_type"] == "environment" && store.Int(x["scope_id"]) == q.ID() {
			if eid := store.String(store.Object(x["attributes"])["instance_id"]); eid != "" {
				existingELBIDs[eid] = true
			}
		}
	}
	elbConflicts := []string{}
	for _, r := range plan.Resources {
		if r.Type != "elb" && r.Type != "elb_certificate" {
			return nil, invalid("快照资源类型不支持")
		}
		attrs, err := s.resourceAttributes(r.Type, store.Row(r.Attributes), nil)
		if err != nil {
			return nil, err
		}
		if r.Type == "elb" && len(existingELBIDs) > 0 {
			snapID := store.String(attrs["instance_id"])
			if snapID != "" && !existingELBIDs[snapID] {
				elbConflicts = append(elbConflicts, fmt.Sprintf("快照 ELB 实例 %s 与环境已有 ELB 实例不一致，请确认流量入口后再绑定", snapID))
			}
		}
		old := find(baselineRows(state, "resources"), func(x store.Row) bool {
			return x["type"] == r.Type && x["scope_type"] == "environment" && store.Int(x["scope_id"]) == q.ID() && (x["name"] == r.Name || store.Object(x["attributes"])["instance_id"] == attrs["instance_id"])
		})
		if old != nil && !active(old) {
			return nil, conflict("快照资源已在回收站，请先恢复：" + r.Name)
		}
		if old == nil {
			if err := validateResourceName(r.Type, r.Name); err != nil {
				return nil, err
			}
			id := temporary()
			if apply {
				id, err = s.saveResourceRecord(q, tx, 0, store.Row{"name": r.Name, "type": r.Type, "scope_type": "environment", "scope_id": q.ID(), "description": "CCE 快照铺底"}, attrs)
				if err != nil {
					return nil, err
				}
			}
			resources[r.Key] = id
			add("resource", r.Key, r.Name, "create", "按实例标识登记，连接检查状态不冒充成功")
		} else {
			resources[r.Key] = store.Int(old["id"])
			add("resource", r.Key, store.String(old["name"]), "keep", "保留已有资源属性")
		}
	}
	selected := map[string]bool{}
	for _, r := range baselineRows(state, "selections") {
		selected[store.String(r["requirement"])] = true
	}
	setSlot := func(key, typ string, id int64) error {
		if selected[key] {
			return nil
		}
		if apply {
			if _, e := tx.ExecContext(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id) VALUES($1,$2,$3,$4)", q.ID(), key, typ, id); e != nil {
				return e
			}
		}
		selected[key] = true
		add("resource_slot", key, key, "create", "补齐空资源槽位，保留已有选择")
		return nil
	}
	if err := setSlot("cluster", "cluster", clusterID); err != nil {
		return nil, err
	}
	elbCount := 0
	for _, resource := range plan.Resources {
		if resource.Type == "elb" {
			elbCount++
		}
	}
	for _, r := range plan.Resources {
		if r.Type == "elb_certificate" {
			add("resource_binding", r.Key, r.Name, "pending", "证书只登记库存，按各部署单元实际 Ingress 引用确认绑定")
			continue
		}
		key := r.Type
		if selected[key] || elbCount != 1 {
			add("resource_binding", r.Key, r.Name, "pending", "保留已有槽位或多监听差异，按部署单元确认资源绑定")
			continue
		}
		if err := setSlot(key, r.Type, resources[r.Key]); err != nil {
			return nil, err
		}
	}
	for _, app := range plan.Applications {
		aid := apps[app.Key]
		old := find(baselineRows(state, "templates"), func(r store.Row) bool { return store.Int(r["app_id"]) == aid })
		if old != nil {
			add("application_template", app.Key, app.Name, "keep", "保留已有应用模板声明")
			continue
		}
		observations := []store.Row{}
		kind := ""
		secretKeys := []string{}
		seenSecret := map[string]bool{}
		for _, u := range plan.Units {
			if u.AppKey != app.Key {
				continue
			}
			if kind == "" {
				kind = u.Kind
			} else if kind != u.Kind {
				kind = "mixed"
			}
			observations = append(observations, store.Row{"unit_key": u.Key, "namespace": u.Namespace, "name": u.Name, "uid": u.UID, "container": u.Container, "image": u.Image, "secret_refs": u.SecretRefs, "certificate_refs": u.CertificateRefs})
		}
		for _, f := range plan.Fields {
			if f.AppKey == app.Key && f.Secret && !seenSecret[f.Key] {
				secretKeys = append(secretKeys, f.Key)
				seenSecret[f.Key] = true
			}
		}
		slices.Sort(secretKeys)
		validSecretRefs := []string{}
		for _, sk := range secretKeys {
			if requestKey.MatchString(sk) {
				validSecretRefs = append(validSecretRefs, sk)
			}
		}
		if kind != "Deployment" && kind != "DaemonSet" {
			add("application_template", app.Key, app.Name, "pending", "工作负载类型需逐单元确认")
			continue
		}
		spec := store.Row{"workload_kind": kind, "required_params": []string{}, "secret_refs": validSecretRefs, "required_resources": []string{}, "snapshot_observations": store.Row{"source_digest": plan.SourceDigest, "collected_at": plan.CollectedAt, "units": observations, "secret_keys": secretKeys, "status": "pending_live_verification"}}
		if apply {
			if _, err := tx.ExecContext(ctx, "INSERT INTO environment_app_templates(environment_id,app_id,version,spec) VALUES($1,$2,1,$3)", q.ID(), aid, store.JSON(spec)); err != nil {
				return nil, err
			}
		}
		add("application_template", app.Key, app.Name, "create", "铺入工作负载类型、敏感键引用及外部依赖观察记录，配置声明待接入后确认")
	}
	// REC-49: Route per-application application-custom.properties into app_config_artifact_drafts
	// instead of flooding environment_catalog with thousands of per-app property rows.
	existingDrafts := map[int64]bool{}
	for _, d := range baselineRows(state, "artifact_drafts") {
		existingDrafts[store.Int(d["app_id"])] = true
	}
	routedCustomApp := map[string]bool{}
	for _, app := range plan.Applications {
		props := plan.CustomPropertyFiles[app.Key]
		if len(props) == 0 {
			continue
		}
		aid := apps[app.Key]
		if aid == 0 {
			continue
		}
		if existingDrafts[aid] {
			// The draft belongs to the application, not to this environment: leave it alone and keep this
			// environment's custom values in the catalog, as before drafts were seeded, instead of dropping them.
			add("artifact_draft", app.Key, app.Name, "keep", "保留已有应用配置制品草稿，本环境的 custom 属性登记为应用预置")
			continue
		}
		routedCustomApp[app.Key] = true
		if apply {
			var propBuf strings.Builder
			propKeys := make([]string, 0, len(props))
			for k := range props {
				propKeys = append(propKeys, k)
			}
			slices.Sort(propKeys)
			for _, k := range propKeys {
				v := strings.ReplaceAll(strings.ReplaceAll(props[k], "\\", "\\\\"), "\n", "\\n")
				propBuf.WriteString(k)
				propBuf.WriteByte('=')
				propBuf.WriteString(v)
				propBuf.WriteByte('\n')
			}
			pack, packErr := configartifact.FromFiles(map[string][]byte{"config_global": []byte(propBuf.String())}, "baseline-1")
			if packErr != nil {
				return nil, invalid("生成应用配置制品草稿失败：" + packErr.Error())
			}
			cipher, encErr := s.Box.Encrypt(store.JSON(pack))
			if encErr != nil {
				return nil, encErr
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO app_config_artifact_drafts(app_id,version,template_version,content_encrypted) VALUES($1,1,1,$2)", aid, cipher); err != nil {
				return nil, err
			}
		}
		add("artifact_draft", app.Key, app.Name, "create", fmt.Sprintf("将 %d 项 application-custom.properties 铺入应用配置制品草稿，避免膨胀环境目录", len(props)))
	}
	for _, f := range plan.Fields {
		if f.Scope == "unit" {
			add("field", f.Unit+"/"+f.Key, f.Key, "pending", "单元作用域待在线接入；"+f.Reason)
			continue
		}
		// Skip per-app custom.properties already routed to app_config_artifact_drafts (REC-49).
		if f.Category == "runtime" && f.Scope == "application" && !f.Pending && !f.Secret && f.Value != nil && ccebaseline.IsCustomPropertySource(f.Source) && routedCustomApp[f.AppKey] {
			if _, ok := plan.CustomPropertyFiles[f.AppKey][f.Key]; ok {
				continue
			}
		}
		if !requestKey.MatchString(f.Key) {
			add("field", f.Scope+"/"+f.Key, f.Key, "pending", "配置键包含未展开的模板或不支持的字符，保留来源待确认")
			continue
		}
		appID := int64(0)
		level := "default"
		if f.Scope == "application" {
			appID = apps[f.AppKey]
			level = "application"
			if appID == 0 {
				return nil, invalid("配置缺少应用映射")
			}
		}
		key, category, definition, err := baselineFieldDefinition(f)
		if err != nil {
			return nil, err
		}
		old := find(baselineRows(state, "fields"), func(r store.Row) bool {
			return r["key_name"] == key && r["category"] == category && store.Int(r["app_id"]) == appID && r["level"] == level
		})
		if old != nil && !active(old) {
			add("field", f.Scope+"/"+key, key, "keep", "保留已回收配置状态")
			continue
		}
		pending := f.Pending || f.Secret || f.Value == nil
		// A Java property is not automatically a Kubernetes environment variable.
		// Retain complete public values as inactive lookup definitions until an
		// application configuration artifact declares how to materialize the file.
		fileProperty := f.Category == "runtime" && strings.Contains(f.Source, ".properties")
		var value any
		if !pending {
			value = *f.Value
		}
		definition["baseline_source"], definition["baseline_namespace"] = f.Source, f.Namespace
		if fileProperty {
			definition["snapshot_file_property"] = true
		}
		if old == nil {
			if apply {
				if _, err := store.Insert(ctx, tx, "environment_catalog", store.Row{"environment_id": q.ID(), "category": category, "key_name": key, "level": level, "app_id": appID, "definition": store.JSON(definition), "value_text": value, "enabled": !pending && !fileProperty, "usage_scoped": true}); err != nil {
					return nil, err
				}
			}
			reason := "按快照补齐配置"
			if pending {
				reason = "只补定义，值仍待配置：" + f.Reason
			} else if fileProperty {
				reason = "保留文件属性值与来源，待配置制品引用，不作为环境变量启用"
			}
			add("field", f.Scope+"/"+f.AppKey+"/"+key, key, "create", reason)
		} else if !pending && baselineUntouchedDefault(old) && category != "runtime" {
			if apply {
				if _, err := tx.ExecContext(ctx, "UPDATE environment_catalog SET value_text=$1,enabled=TRUE,definition=$2,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$3", value, store.JSON(definition), old["id"]); err != nil {
					return nil, err
				}
			}
			add("field", f.Scope+"/"+key, key, "update", "替换未编辑、未启用的系统初始值")
		} else {
			add("field", f.Scope+"/"+key, key, "keep", "保留已存在的配置和值")
		}
	}
	return store.Row{
		"counts":                  counts,
		"actions":                 actions,
		"ids":                     store.Row{"projects": projects, "applications": apps, "namespaces": namespaces, "resources": resources, "cluster": clusterID},
		"health_issues":           plan.HealthIssues,
		"discovered_middleware":   plan.DiscoveredMiddleware,
		"suggested_registry_orgs": plan.SuggestedRegistryOrgs,
		"elb_conflicts":           elbConflicts,
	}, nil
}

func baselineUntouchedDefault(r store.Row) bool {
	if store.Int(r["app_id"]) != 0 || store.Int(r["version"]) != 1 || store.Bool(r["enabled"]) || store.Bool(r["locked"]) || store.String(r["ciphertext"]) != "" || store.Object(r["definition"])["baseline_source"] != nil {
		return false
	}
	key := store.String(r["key_name"])
	for _, p := range delivery.Parameters {
		if p["key"] == key {
			return store.String(r["value_text"]) == store.String(p["default"])
		}
	}
	if field, ok := delivery.StructuralFields[key]; ok {
		return store.String(r["value_text"]) == field.Default
	}
	return false
}

func baselineFieldDefinition(f ccebaseline.Field) (string, string, store.Row, error) {
	if !requestKey.MatchString(f.Key) {
		return "", "", nil, invalid("快照配置键格式无效：" + f.Key)
	}
	if f.Category == "deployment" {
		for _, p := range delivery.Parameters {
			if p["key"] == f.Key {
				def := store.Clone(p)
				key, category := f.Key, "deployment"
				structuralKeys := make([]string, 0, len(delivery.StructuralFields))
				for sk := range delivery.StructuralFields {
					structuralKeys = append(structuralKeys, sk)
				}
				slices.Sort(structuralKeys)
				for _, sk := range structuralKeys {
					sf := delivery.StructuralFields[sk]
					if strings.HasPrefix(sk, "k8s.daemonSet.") {
						continue
					}
					if slices.Contains(store.Strings(p["targets"]), "spec:"+sf.Path) {
						for _, d := range delivery.EnvironmentCatalog {
							if d["key"] == sk {
								def = store.Clone(d)
								key, category = sk, "structure"
								break
							}
						}
					}
				}
				def["category"], def["groups"], def["secret"] = category, []string{"CCE / XAC 铺底"}, false
				if f.Value != nil && !f.Pending {
					if _, err := deploymentValue(p, *f.Value); err != nil {
						return "", "", nil, err
					}
				}
				return key, category, def, nil
			}
		}
		return "", "", nil, invalid("不支持的快照结构参数：" + f.Key)
	}
	kind := "env"
	if f.Secret {
		kind = "secret_env"
	}
	return f.Key, "runtime", store.Row{"key": f.Key, "category": "runtime", "kind": kind, "secret": f.Secret, "groups": []string{"CCE / XAC 铺底"}, "description": "快照来源：" + f.Source}, nil
}
