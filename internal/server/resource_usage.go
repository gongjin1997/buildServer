package server

import (
	"fmt"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Include indirect ingress selections imported from older namespace profiles.
func (s *Server) resourceUsage(q *Request, db store.Queryer, id int64) (store.Row, error) {
	ctx := q.Context()
	idPattern := fmt.Sprintf("%%%d%%", id)
	items := []store.Row{}
	count := 0
	add := func(kind string, r store.Row, visible bool) {
		count++
		if visible {
			items = append(items, store.Row{"kind": kind, "id": r["id"], "name": r["name"]})
		}
	}
	services, e := store.Query(ctx, db, "SELECT s.id,s.name,s.project_id,s.namespace_id FROM services s JOIN service_resource_bindings b ON b.service_id=s.id WHERE b.resource_id=$1 AND s.deleted_at IS NULL ORDER BY s.id", id)
	if e != nil {
		return nil, e
	}
	for _, r := range services {
		add("服务绑定", r, s.serviceAllowed(q, r, "view"))
	}
	deps, e := store.Query(ctx, db, `SELECT r.id,r.name,r.scope_type,r.scope_id FROM resources r WHERE r.deleted_at IS NULL AND (r.parent_id=$1 OR EXISTS(SELECT 1 FROM resource_dependencies dep WHERE dep.resource_id=r.id AND dep.dependency_id=$1)) ORDER BY r.id`, id)
	if e != nil {
		return nil, e
	}
	for _, r := range deps {
		add("资源依赖", r, s.resourceAllowed(q, r, false))
	}
	envs, e := store.Query(ctx, db, `SELECT env.id,env.name,env.ingress,CASE WHEN EXISTS(SELECT 1 FROM environment_selections sel WHERE sel.environment_id=env.id AND sel.target_type NOT IN ('cluster','namespace') AND sel.target_id=$1) THEN 1 ELSE 0 END AS used FROM environments env WHERE env.deleted_at IS NULL`, id)
	if e != nil {
		return nil, e
	}
	for _, r := range envs {
		if store.Bool(r["used"]) || ingressUses(store.Object(r["ingress"]), id) {
			add("环境引用", r, s.envVisible(ctx, q.User, store.Int(r["id"])))
		}
	}
	profiles, e := store.Query(ctx, db, "SELECT n.id,n.name,p.ingress FROM environment_profiles p JOIN namespaces n ON n.id=p.namespace_id AND n.deleted_at IS NULL WHERE p.ingress LIKE $1", idPattern)
	if e != nil {
		return nil, e
	}
	for _, r := range profiles {
		if ingressUses(store.Object(r["ingress"]), id) {
			add("命名空间入口", r, q.User.In("namespace", store.Int(r["id"]), "namespace.view"))
		}
	}
	tasks, e := store.Query(ctx, db, "SELECT id,namespace_name AS name,namespace_id FROM environment_preparations WHERE registry_id=$1 AND status IN ('queued','running')", id)
	if e != nil {
		return nil, e
	}
	for _, r := range tasks {
		add("进行中的拉取准备", r, q.User.Can("environment.config") || q.User.In("namespace", store.Int(r["namespace_id"]), "namespace.view"))
	}
	catalog, err := store.Query(ctx, db, "SELECT c.environment_id AS id,c.key_name AS name,c.bindings FROM environment_catalog c JOIN environments env ON env.id=c.environment_id AND env.deleted_at IS NULL WHERE c.deleted_at IS NULL AND c.bindings<>'[]' AND c.bindings LIKE $1", idPattern)
	if err != nil {
		return nil, err
	}
	for _, r := range catalog {
		for _, raw := range store.Array(r["bindings"]) {
			pin := store.Object(raw)
			if _, known := delivery.ResourceTypes[store.String(pin["type"])]; !known {
				continue
			}
			used := store.Int(pin["id"]) == id
			for _, parent := range store.Array(pin["chain"]) {
				used = used || store.Int(store.Object(parent)["resource_id"]) == id
			}
			if used {
				add("环境配置目录", r, s.envVisible(ctx, q.User, store.Int(r["id"])))
				break
			}
		}
	}
	return store.Row{"total": count, "items": items}, nil
}
func ingressUses(ingress store.Row, id int64) bool {
	if store.Int(ingress["elb"]) == id {
		return true
	}
	for _, v := range store.Array(ingress["certificates"]) {
		if store.Int(v) == id {
			return true
		}
	}
	return false
}
