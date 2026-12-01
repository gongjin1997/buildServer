package server

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/store"
)

// The slots record the environment's minimum inventory without inventing connected instances.
func seedResourceSlots(ctx context.Context, tx *sql.Tx, env int64) error {
	r, err := store.One(ctx, tx, "SELECT code,platform,required_resources,preset_id FROM environments WHERE id=$1 FOR UPDATE", env)
	if err != nil {
		return err
	}
	existing, err := store.Query(ctx, tx, "SELECT requirement,source FROM environment_resource_slots WHERE environment_id=$1", env)
	if err != nil {
		return err
	}
	have := map[string]string{}
	for _, row := range existing {
		have[store.String(row["requirement"])] = store.String(row["source"])
	}
	sources := map[string]string{}
	for _, raw := range store.Array(r["required_resources"]) {
		key := resourceRequirementKey(resourceDeclaration(raw))
		if store.Bool(store.Object(raw)["environment_local"]) {
			sources[key] = "环境自定义"
		} else if sources[key] == "" {
			sources[key] = "环境预置"
		}
	}
	for _, req := range requirements(r["required_resources"], store.String(r["platform"])) {
		source := sources[req.Key]
		if source == "" {
			source = "平台预置"
		}
		if prev, ok := have[req.Key]; ok {
			if prev != source {
				if _, err = tx.ExecContext(ctx, "UPDATE environment_resource_slots SET source=$3 WHERE environment_id=$1 AND requirement=$2", env, req.Key, source); err != nil {
					return err
				}
			}
			continue
		}
		name := req.Name
		if name == "" {
			name = store.String(r["code"]) + "-" + strings.ReplaceAll(req.Type, "_", "-")
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO environment_resource_slots(environment_id,requirement,name,source) VALUES($1,$2,$3,$4)", env, req.Key, name, source); err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) ensureResourceSlots(ctx context.Context) error {
	rows, e := s.DB.Query(ctx, "SELECT id FROM environments WHERE deleted_at IS NULL ORDER BY id")
	if e != nil {
		return e
	}
	for _, r := range rows {
		if err := s.DB.Tx(ctx, func(tx *sql.Tx) error { return seedResourceSlots(ctx, tx, store.Int(r["id"])) }); err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) resourceSlots(q *Request) (any, error) {
	if !(q.User.Any("resource.view") || q.User.Any("resource.manage") || q.User.Any("environment.config") || q.User.Any("namespace.view")) {
		return nil, forbidden()
	}
	rows, err := s.environmentSlotRows(q)
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, r := range rows {
		if matchSearch(q, r, "name", "label", "key", "type") && (q.R.URL.Query().Get("status") == "" || q.R.URL.Query().Get("status") == r["status"]) {
			out = append(out, r)
		}
	}
	return page(q, out), nil
}

func (s *Server) environmentSlotRows(q *Request) ([]store.Row, error) {
	state, e := s.requestState(q)
	if e != nil {
		return nil, e
	}
	namespaces, e := s.visibleOverviewNamespaces(q)
	if e != nil {
		return nil, e
	}
	slots, e := s.DB.Query(q.Context(), "SELECT id,requirement,name,source FROM environment_resource_slots WHERE environment_id=$1 ORDER BY id", q.ID())
	if e != nil {
		return nil, e
	}
	byKey := map[string]store.Row{}
	for _, s := range slots {
		byKey[store.String(s["requirement"])] = s
	}
	out := []store.Row{}
	for _, raw := range store.Array(state["items"]) {
		r := store.Object(raw)
		slot := byKey[store.String(r["key"])]
		if slot == nil {
			continue
		}
		r["id"] = slot["id"]
		r["name"] = slot["name"]
		r["source"] = slot["source"]
		r["candidates"] = r["options"]
		delete(r, "options")
		status := "pending"
		if r["status"] == "configured" {
			status = "linked"
			if r["check_status"] == "success" || r["type"] == "image_secret" && r["target"] != nil {
				status = "ready"
			}
		}
		r["readiness"] = overviewRequirement(r, len(namespaces))
		r["status"] = status
		out = append(out, r)
	}
	return out, nil
}
func workspaceFilters(q *Request, r store.Row) bool {
	params := q.R.URL.Query()
	for filter, field := range map[string]string{"flow": "flows", "group": "groups", "description": "description", "key": "key"} {
		val := strings.TrimSpace(params.Get(filter))
		if val != "" && !strings.Contains(strings.ToLower(fmt.Sprint(r[field])), strings.ToLower(val)) {
			return false
		}
	}
	if kind := params.Get("kind"); kind != "" && kind != store.String(r["kind"]) {
		return false
	}
	if value := strings.ToLower(strings.TrimSpace(params.Get("value"))); value != "" {
		kind := store.String(r["kind"])
		if params.Get("view") == "sensitive" || store.Bool(r["secret"]) || strings.HasPrefix(kind, "secret_") ||
			!store.Bool(r["has_value"]) || !strings.Contains(strings.ToLower(store.String(r["value"])), value) {
			return false
		}
	}
	switch params.Get("state") {
	case "locked":
		return store.Bool(r["locked"])
	case "enabled":
		return store.Bool(r["enabled"])
	case "disabled":
		return !store.Bool(r["enabled"])
	case "required":
		return store.Bool(r["required"])
	case "pending":
		return !store.Bool(r["has_value"])
	case "overridden":
		return store.Bool(r["overridden"])
	}
	return true
}
func (s *Server) saveFieldBatch(q *Request) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	items := store.Array(m["items"])
	if len(items) < 1 || len(items) > 250 {
		return nil, invalid("每次可保存 1 至 250 行")
	}
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		ctx := store.ReadTransaction(q.Context(), tx)
		scoped := *q
		scoped.R = q.R.WithContext(ctx)
		if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		units := map[int64]store.Row{}
		seen := map[string]bool{}
		for index, raw := range items {
			m := store.Object(raw)
			sid, id := store.Int(m["unit_id"]), store.Int(m["id"])
			u := units[sid]
			if sid > 0 && u == nil {
				if _, err := store.One(ctx, tx, "SELECT id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", sid); err != nil {
					return err
				}
				var err error
				u, err = s.workspaceUnit(&scoped, sid, true)
				if err != nil {
					return err
				}
				units[sid] = u
			} else if sid == 0 && !q.User.In("environment", q.ID(), "environment.config") {
				return forbidden()
			}
			var field store.Row
			var err error
			if id == 0 {
				field, err = newWorkspaceField(&scoped, tx, u, "runtime", m)
			} else {
				field, err = store.One(ctx, tx, fieldQuery+" AND c.id=$4", q.ID(), store.Int(u["app_id"]), sid, id)
				if err == nil && store.String(m["base_version"]) != store.String(fieldVersion(field, u)) {
					return conflict(fmt.Sprintf("第 %d 行已更新，请刷新", index+1))
				}
			}
			if err != nil {
				return err
			}
			key := fmt.Sprintf("%d/%s/%s", sid, field["level"], field["key_name"])
			if seen[key] {
				return invalid("同一行不可重复保存")
			}
			seen[key] = true
			if err = s.writeWorkspaceField(&scoped, tx, u, field, m, true); err != nil {
				return err
			}
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	q.Audit("environment.fields.batch", q.ID())
	return store.Row{"saved": len(items)}, nil
}
func (s *Server) certificateMounts(q *Request, certs []store.Row, env int64) error {
	byID := map[int64][]store.Row{}
	units, e := s.DB.Query(q.Context(), "SELECT s.id,s.name,s.app_id,s.project_id,s.namespace_id,s.own_certificate_refs,s.environment_bound,p.name AS project_name,a.name AS app_name FROM services s JOIN namespaces n ON n.id=s.namespace_id JOIN projects p ON p.id=s.project_id JOIN apps a ON a.id=s.app_id WHERE n.environment_id=$1 AND s.deleted_at IS NULL AND n.deleted_at IS NULL ORDER BY p.name,a.name,s.name", env)
	if e != nil {
		return e
	}
	rows, e := s.DB.Query(q.Context(), "SELECT u.service_id AS unit_id,u.certificate_id,u.mount_path,v.number AS version FROM unit_certificates u JOIN certificate_versions v ON v.id=u.version_id JOIN certificates c ON c.id=u.certificate_id WHERE c.environment_id=$1", env)
	if e != nil {
		return e
	}
	direct := map[int64][]store.Row{}
	for _, v := range rows {
		sid := store.Int(v["unit_id"])
		direct[sid] = append(direct[sid], v)
	}
	rows, e = s.DB.Query(q.Context(), "SELECT t.app_id,t.certificate_id,t.mount_path,v.number AS version,p.id AS project_id,p.name AS project_name,a.name AS app_name FROM app_template_certificates t JOIN certificate_versions v ON v.id=t.version_id JOIN apps a ON a.id=t.app_id JOIN projects p ON p.id=a.project_id WHERE t.environment_id=$1", env)
	if e != nil {
		return e
	}
	apps := map[int64][]store.Row{}
	for _, v := range rows {
		aid := store.Int(v["app_id"])
		apps[aid] = append(apps[aid], v)
		if q.User.In("project", store.Int(v["project_id"]), "app.view") {
			v["source"] = "应用模板"
			cid := store.Int(v["certificate_id"])
			byID[cid] = append(byID[cid], v)
		}
	}
	common, err := s.commonCertificatePins(q.Context(), env)
	if err != nil {
		return err
	}
	for _, u := range units {
		if !s.serviceAllowed(q, u, "view") {
			continue
		}
		pins := direct[store.Int(u["id"])]
		if store.Bool(u["environment_bound"]) && !store.Bool(u["own_certificate_refs"]) {
			pins = apps[store.Int(u["app_id"])]
		}
		for _, p := range mergeCommonCertificates(pins, common) {
			cid := store.Int(p["certificate_id"])
			byID[cid] = append(byID[cid], store.Row{"unit_id": u["id"], "unit_name": u["name"], "app_name": u["app_name"], "project_name": u["project_name"], "mount_path": p["mount_path"], "version": p["version"]})
		}
	}
	for _, c := range certs {
		pins := byID[store.Int(c["id"])]
		if pins == nil {
			pins = []store.Row{}
		}
		c["mounts"] = pins
	}
	return nil
}
