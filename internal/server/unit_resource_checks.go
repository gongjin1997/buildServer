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
	keep := func(key string, c store.Row) {
		if prev := latest[key]; prev == nil || store.Int(prev["id"]) < store.Int(c["id"]) {
			latest[key] = c
		}
	}
	for _, c := range rows {
		kind, _, _ := strings.Cut(store.String(c["requirement"]), "/")
		if kind == "unit" {
			kind = store.String(c["requirement"])
		}
		version := store.String(c["target_id"]) + "/" + store.String(c["target_version"])
		keep(kind+"/"+version, c)
		// As in XAC a resource has one status: the newest check of this version from any unit, or from the
		// environment's own selection of it (cluster and namespace selections number other objects).
		if _, resourceType := delivery.ResourceTypes[kind]; resourceType || strings.HasPrefix(kind, "unit/") {
			keep("any/"+version, c)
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
		if found == nil {
			found = latest["any/"+id+"/"+version]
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
	// A recorded binding of an image-only unit can be checked before takeover, like it can be maintained.
	svc, e := s.workspaceUnit(q, sid, false)
	if e != nil {
		return nil, e
	}
	if !s.serviceAllowed(q, svc, "service.config") {
		return nil, forbidden()
	}
	if e = s.allowEndpointCheck(q); e != nil {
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
			// A pinned binding changed its pin; a following binding saw the resource updated since the page loaded.
			if store.Bool(p["pinned"]) {
				return nil, conflict("资源绑定的固定版本已变化，请刷新后再检测")
			}
			return nil, conflict("资源已更新，请刷新后再检测")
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
		status, msg, checkKind := s.verifyRegisteredResource(q.Context(), r, v, store.Object(fixed["attributes"]), store.Array(p["chain"]), func(x store.Row) bool { return s.resourceAllowed(q, x, false) })
		_, _ = s.DB.Exec(q.Context(), "UPDATE resources SET check_status=$1 WHERE id=$2 AND deleted_at IS NULL", status, rid)
		stamp := now()
		_, e = store.Insert(q.Context(), s.DB.SQL, "environment_checks", store.Row{"environment_id": q.ID(), "requirement": "unit/" + fmt.Sprint(svc["id"]), "target_id": rid, "target_version": fmt.Sprint(v), "status": status, "message": msg, "checked_by": q.User.ID(), "checked_at": stamp})
		if e != nil {
			return nil, e
		}
		s.pruneEnvironmentChecks(q.Context(), q.ID(), "unit/"+fmt.Sprint(svc["id"]))
		q.Audit("environment.unit.binding.check", rid)
		return store.Row{"status": status, "message": msg, "check_kind": checkKind, "checked_at": stamp}, nil
	}
	return nil, missing()
}
