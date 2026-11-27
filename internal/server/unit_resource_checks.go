package server

import (
	"fmt"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) bindingCheckState(q *Request, svc store.Row, pins []store.Row) error {
	if len(pins) == 0 {
		return nil
	}
	ids := []string{}
	args := []any{q.ID()}
	for _, p := range pins {
		args = append(args, p["resource_id"])
		ids = append(ids, fmt.Sprintf("$%d", len(args)))
	}
	// Only the newest result for a pinned target/version is needed for the inspector.
	query := "SELECT DISTINCT ON (requirement,target_id,target_version) requirement,target_id,target_version,status,message,checked_at,id FROM environment_checks WHERE environment_id=$1 AND target_id IN (" + strings.Join(ids, ",") + ") ORDER BY requirement,target_id,target_version,id DESC"
	rows, e := s.DB.Query(q.Context(), query, args...)
	if e != nil {
		return e
	}
	latest := map[string]store.Row{}
	for _, c := range rows {
		kind, _, _ := strings.Cut(store.String(c["requirement"]), "/")
		if kind == "unit" {
			kind = store.String(c["requirement"])
		}
		key := kind + "/" + store.String(c["target_id"]) + "/" + store.String(c["target_version"])
		if prev := latest[key]; prev == nil || store.Int(prev["id"]) < store.Int(c["id"]) {
			latest[key] = c
		}
	}
	index := map[int64]store.Row{}
	for i := range ids {
		ids[i] = fmt.Sprintf("$%d", i+1)
	}
	resources, e := s.DB.Query(q.Context(), "SELECT id,name,scope_type,scope_id,type FROM resources WHERE deleted_at IS NULL AND id IN ("+strings.Join(ids, ",")+")", args[1:]...)
	if e != nil {
		return e
	}
	for _, r := range resources {
		index[store.Int(r["id"])] = r
	}
	for _, p := range pins {
		r := index[store.Int(p["resource_id"])]
		if r == nil {
			p["check_status"] = "failed"
			p["check_message"] = "绑定的资源已移除"
			continue
		}
		p["has_check_permission"] = s.serviceAllowed(q, svc, "service.config") && s.resourceAllowed(q, r, false)
		p["check_status"] = "untested"
		p["name"] = r["name"]
		p["type"] = r["type"]
		if !s.resourceAllowed(q, r, false) {
			continue
		}
		id, version := store.String(p["resource_id"]), store.String(p["version"])
		found := latest["unit/"+store.String(svc["id"])+"/"+id+"/"+version]
		if found == nil {
			found = latest[store.String(r["type"])+"/"+id+"/"+version]
		}
		if found != nil {
			p["check_status"] = found["status"]
			p["check_message"] = found["message"]
			p["checked_at"] = found["checked_at"]
		}
	}
	return nil
}
func (s *Server) checkUnitBinding(q *Request) (any, error) {
	sid := routeID(q, "unit")
	svc, e := s.workspaceUnit(q, sid, true)
	if e != nil {
		return nil, e
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	rid := routeID(q, "resource")
	pins, e := s.serviceBindingPins(q.Context(), sid)
	if e != nil {
		return nil, e
	}
	for _, p := range pins {
		if store.Int(p["resource_id"]) != rid {
			continue
		}
		v := store.Int(p["version"])
		if v <= 0 || v != store.Int(m["version"]) {
			return nil, conflict("资源绑定的固定版本已变化")
		}
		r, e := s.resource(q.Context(), rid)
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, r, false) {
			return nil, missing()
		}
		fixed, e := s.DB.One(q.Context(), "SELECT attributes FROM resource_versions WHERE resource_id=$1 AND number=$2", rid, v)
		if e != nil {
			return nil, e
		}
		status, msg := "success", "类型、作用域及固定版本已核对"
		if typ := store.String(r["type"]); delivery.HasEndpointCheck(typ) {
			if err := delivery.CheckEndpoint(q.Context(), typ, store.Object(fixed["attributes"])); err != nil {
				status, msg = "failed", err.Error()
			} else {
				msg = "已连通固定版本登记的服务端点"
			}
		} else {
			// Traverse parent / dependencies (e.g. gauss_schema/gauss_user -> gauss_db/gauss_cluster, kafka_app -> kafka)
			// so child application resources verify underlying infrastructure reachability matching XAC.
			seen := map[int64]bool{rid: true}
			queue := []int64{}
			if pid := store.Int(r["parent_id"]); pid > 0 {
				queue = append(queue, pid)
			}
			if deps, depErr := s.DB.Query(q.Context(), "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1", rid); depErr == nil {
				for _, dep := range deps {
					if did := store.Int(dep["dependency_id"]); did > 0 {
						queue = append(queue, did)
					}
				}
			}
			for len(queue) > 0 {
				cid := queue[0]
				queue = queue[1:]
				if seen[cid] {
					continue
				}
				seen[cid] = true
				parent, perr := s.resource(q.Context(), cid)
				if perr != nil {
					continue
				}
				ptyp := store.String(parent["type"])
				if delivery.HasEndpointCheck(ptyp) {
					if err := delivery.CheckEndpoint(q.Context(), ptyp, store.Object(parent["attributes"])); err != nil {
						status, msg = "failed", fmt.Sprintf("关联基础设施 %s（%s）未连通：%s", parent["name"], ptyp, err.Error())
					} else {
						msg = fmt.Sprintf("类型、作用域、固定版本及关联基础设施 %s 已核对连通", parent["name"])
					}
					break
				}
				if ppid := store.Int(parent["parent_id"]); ppid > 0 && !seen[ppid] {
					queue = append(queue, ppid)
				}
				if pdeps, depErr := s.DB.Query(q.Context(), "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1", cid); depErr == nil {
					for _, dep := range pdeps {
						if did := store.Int(dep["dependency_id"]); did > 0 && !seen[did] {
							queue = append(queue, did)
						}
					}
				}
			}
		}
		stamp := now()
		_, e = store.Insert(q.Context(), s.DB.SQL, "environment_checks", store.Row{"environment_id": q.ID(), "requirement": "unit/" + fmt.Sprint(svc["id"]), "target_id": rid, "target_version": fmt.Sprint(v), "status": status, "message": msg, "checked_by": q.User.ID(), "checked_at": stamp})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.unit.binding.check", rid)
		return store.Row{"status": status, "message": msg, "checked_at": stamp}, nil
	}
	return nil, missing()
}
