package server

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"regexp"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) deploymentWorkspaceRoutes() {
	const root = "/api/environments/{id}"
	s.Handle("GET", root+"/app-bindings/{app}/template", "authenticated", false, false, s.applicationTemplate)
	s.Handle("PUT", root+"/app-bindings/{app}/template", "environment.config", false, false, s.applicationTemplate)
	s.Handle("GET", root+"/app-bindings", "authenticated", false, false, s.bindingWorkspace)
	// The resources a unit of this environment may bind, without the full unit workspace.
	s.Handle("GET", root+"/binding-resources", "authenticated", false, false, func(q *Request) (any, error) {
		if _, e := s.workspaceEnv(q); e != nil {
			return nil, e
		}
		rows, e := s.bindingResources(q)
		return store.Row{"items": rows}, e
	})
	s.Handle("POST", root+"/app-bindings/preview", "service.create", false, false, s.bindApplication)
	s.Handle("POST", root+"/app-bindings", "service.create", false, false, s.bindApplication)
	s.Handle("GET", root+"/units/{unit}", "authenticated", false, false, s.unitDetail)
	s.Handle("PUT", root+"/units/{unit}", "service.config", false, false, s.editUnit)
	s.Handle("POST", root+"/units/{unit}/architecture/copy", "service.config", false, false, s.copyUnitArchitecture)
	s.Handle("POST", root+"/units/{unit}/bindings/{resource}/check", "service.config", false, false, s.checkUnitBinding)
	s.Handle("PUT", root+"/units/{unit}/certificates", "service.config", false, false, s.editUnit)
	s.Handle("GET", root+"/system-config", "authenticated", false, false, s.systemFields)
	s.Handle("PUT", root+"/system-config/{field}", "authenticated", false, false, s.saveSystemField)
	s.Handle("POST", root+"/system-config/{field}/reveal", "authenticated", false, false, s.revealSystemField)
	s.Handle("DELETE", root+"/system-config/{field}", "authenticated", false, false, func(q *Request) (any, error) {
		if _, err := s.workspaceEnv(q); err != nil {
			return nil, err
		}
		field := routeID(q, "field")
		if _, err := s.DB.One(q.Context(), "SELECT id FROM environment_catalog WHERE id=$1 AND environment_id=$2 AND deleted_at IS NULL", field, q.ID()); err != nil {
			return nil, err
		}
		return s.deleteBusinessObject(q, "config_field", field)
	})
	s.Handle("POST", root+"/system-config", "authenticated", false, false, s.saveSystemField)
	s.Handle("GET", root+"/resources", "resource.view", false, false, func(q *Request) (any, error) {
		if _, e := s.workspaceEnv(q); e != nil {
			return nil, e
		}
		scoped := *q
		scoped.R = q.R.Clone(q.Context())
		params := scoped.R.URL.Query()
		params.Set("environment_id", store.String(q.ID()))
		scoped.R.URL.RawQuery = params.Encode()
		rows, err := s.visibleResources(&scoped)
		if err != nil {
			return nil, err
		}
		linked, err := s.environmentSelection(q.Context(), q.ID())
		if err != nil {
			return nil, err
		}
		selected := map[int64]bool{}
		for key, v := range linked {
			kind, _, _ := strings.Cut(key, "/")
			if delivery.ResourceTypes[kind] != nil {
				selected[store.Int(v)] = true
			}
		}
		out := []store.Row{}
		for _, r := range rows {
			if r["scope_type"] == "platform" && !selected[store.Int(r["id"])] && len(store.Array(r["bound_services"])) == 0 && len(store.Array(r["bound_apps"])) == 0 {
				continue
			}
			out = append(out, r)
		}
		if params.Get("include_requirements") == "1" && q.Int("service_id") == 0 && q.Int("app_id") == 0 && q.Int("project_id") == 0 {
			// Match by the selected instance, never by the first instance of the same type.
			// Infrastructure connections such as the cluster have their own ID space.
			slots, err := s.environmentSlotRows(q)
			if err != nil {
				return nil, err
			}
			byID := map[int64]store.Row{}
			for _, row := range out {
				byID[store.Int(row["id"])] = row
			}
			for _, slot := range slots {
				typ, key := store.String(slot["type"]), store.String(slot["key"])
				if filter := params.Get("type"); filter != "" && filter != typ {
					continue
				}
				target := store.Object(slot["target"])
				if row := byID[store.Int(target["id"])]; row != nil && row["type"] == typ {
					keys, _ := row["requirement_keys"].([]string)
					row["requirement_keys"] = append(keys, key)
					continue
				}
				name := store.String(target["name"])
				if name == "" {
					name = store.String(slot["label"])
				}
				if !matchSearch(q, slot, "name", "label", "key", "type") && !matchSearch(q, target, "name") {
					continue
				}
				out = append(out, store.Row{"id": "slot-" + key, "slot_key": key, "type": typ, "name": name,
					"type_label": slot["label"], "scope_name": "环境", "readiness": slot["readiness"], "selected_id": slot["selected_id"],
					"requirement_keys": []string{key}})
			}
		}
		return page(q, out), nil
	})
}
func (s *Server) bindingResources(q *Request) ([]store.Row, error) {
	rows, e := s.DB.Query(q.Context(), `SELECT r.id,r.name,r.type,r.scope_id,r.scope_type,r.parent_id,r.check_status,v.number AS version
 FROM resources r JOIN resource_versions v ON v.id=r.current_version_id LEFT JOIN namespaces n ON n.id=r.scope_id AND r.scope_type='namespace' AND n.deleted_at IS NULL
 WHERE r.deleted_at IS NULL AND ((r.scope_type='environment' AND r.scope_id=$1) OR n.environment_id=$1 OR
 (r.scope_type='platform' AND EXISTS(SELECT 1 FROM environment_selections es WHERE es.environment_id=$1 AND es.target_type=r.type AND es.target_id=r.id))) ORDER BY r.name,r.id`, q.ID())
	if e != nil {
		return nil, e
	}
	out := []store.Row{}
	for _, r := range rows {
		if s.resourceAllowed(q, r, false) {
			out = append(out, r)
		}
	}
	return out, nil
}
func (s *Server) environmentDefaultPins(ctx context.Context, db store.Queryer, env, nid int64) ([]store.Row, error) {
	rows, e := store.Query(ctx, db, `SELECT r.id AS resource_id,r.name,r.type,r.scope_type,r.scope_id,es.requirement,v.number AS version FROM environment_selections es JOIN resources r ON es.target_id=r.id AND es.target_type=r.type JOIN resource_versions v ON v.id=r.current_version_id WHERE es.environment_id=$1 AND r.deleted_at IS NULL AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$1) OR (r.scope_type='namespace' AND r.scope_id=$2)) ORDER BY es.requirement`, env, nid)
	if e != nil {
		return nil, e
	}
	seen := map[int64]bool{}
	out := []store.Row{}
	for _, r := range rows {
		id := store.Int(r["resource_id"])
		if !seen[id] {
			r["alias"] = ""
			out = append(out, r)
			seen[id] = true
		}
	}
	return out, nil
}
func (s *Server) bindingWorkspace(q *Request) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	ctx := q.Context()
	tree, e := s.productTree(q)
	if e != nil {
		return nil, e
	}
	projects, apps := []store.Row{}, []store.Row{}
	for _, p := range store.Object(tree)["items"].([]store.Row) {
		children := p["apps"].([]store.Row)
		delete(p, "apps")
		projects = append(projects, p)
		for _, app := range children {
			if q.Int("project_id") == 0 || q.Int("project_id") == store.Int(p["id"]) {
				apps = append(apps, app)
			}
		}
	}
	ns, e := s.DB.Query(ctx, "SELECT n.id,n.name,n.cluster_id,c.name AS cluster_name FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL WHERE n.environment_id=$1 AND n.deleted_at IS NULL ORDER BY n.name,n.id", q.ID())
	if e != nil {
		return nil, e
	}
	resources, e := s.bindingResources(q)
	if e != nil {
		return nil, e
	}
	visible := map[int64]bool{}
	for _, r := range resources {
		visible[store.Int(r["id"])] = true
	}
	namespaces, defaults := []store.Row{}, []store.Row{}
	allowed := map[int64]bool{}
	for _, n := range ns {
		id := store.Int(n["id"])
		can := q.User.In("namespace", id, "service.create")
		if !q.User.In("namespace", id, "namespace.view") && !can && !q.User.In("environment", q.ID(), "environment.config") {
			continue
		}
		allowed[id] = true
		n["permissions"] = store.Row{"service.create": can}
		namespaces = append(namespaces, n)
		pins, err := s.environmentDefaultPins(ctx, s.DB.SQL, q.ID(), id)
		if err != nil {
			return nil, err
		}
		choices := []store.Row{}
		for _, r := range pins {
			if visible[store.Int(r["resource_id"])] {
				choices = append(choices, r)
			}
		}
		defaults = append(defaults, store.Row{"namespace_id": id, "bindings": choices})
	}
	links, e := s.DB.Query(ctx, "SELECT pn.project_id,pn.namespace_id FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE n.environment_id=$1 AND n.deleted_at IS NULL ORDER BY pn.project_id,pn.namespace_id", q.ID())
	if e != nil {
		return nil, e
	}
	assignments := []store.Row{}
	for _, x := range links {
		if allowed[store.Int(x["namespace_id"])] && (q.User.In("project", store.Int(x["project_id"]), "app.view") || q.User.In("project", store.Int(x["project_id"]), "project.view")) {
			assignments = append(assignments, x)
		}
	}
	rows, e := s.DB.Query(ctx, serviceSelect+" WHERE n.environment_id=$1 AND s.deleted_at IS NULL AND n.deleted_at IS NULL ORDER BY p.name,a.name,s.name,s.id", q.ID())
	if e != nil {
		return nil, e
	}
	units := []store.Row{}
	for _, r := range rows {
		if !s.serviceAllowed(q, r, "view") || !matchContext(q, r, "project_id", "app_id") {
			continue
		}
		r["spec"] = store.Object(r["spec_json"])
		v := s.serviceView(q, r)
		out := store.Row{"service_id": r["id"]}
		for _, k := range []string{"id", "name", "project_id", "app_id", "app_name", "namespace_id", "namespace_name", "project_name", "permissions", "mode",
			"lifecycle_mode", "cluster_name", "revision", "deployed_revision", "latest_deployment_id", "deployment_status", "latest_image", "active_deployment_id"} {
			out[k] = v[k]
		}
		spec := store.Object(r["spec"])
		out["workload_kind"] = delivery.WorkloadKind(spec)
		if target := store.Object(spec["target"]); len(target) > 0 {
			out["workload_name"], out["container"], out["observed_image"] = target["name"], target["container"], target["image"]
		}
		if v["mode"] != "image_only" && store.Bool(r["environment_bound"]) {
			preview, err := s.unitPreview(ctx, r)
			if err != nil {
				return nil, err
			}
			out["ready"] = preview["ready"]
			out["missing"] = preview["missing"]
		}
		units = append(units, out)
	}
	return store.Row{"projects": projects, "apps": apps, "namespaces": namespaces, "project_namespaces": assignments, "units": units, "resources": resources, "defaults": defaults}, nil
}
func (s *Server) validatedPins(q *Request, db store.Queryer, nid int64, raw []any) ([]store.Row, error) {
	if len(raw) > 100 {
		return nil, invalid("每个部署单元最多绑定 100 个资源")
	}
	out := []store.Row{}
	seen := map[int64]bool{}
	aliases := map[string]bool{}
	for _, v := range raw {
		p := store.Object(v)
		id := store.Int(p["resource_id"])
		// A binding names the resource itself: rendering always reads its current attributes and parents.
		// Older clients may still send a version; it carries no meaning and is ignored.
		alias := strings.ToUpper(strings.TrimSpace(store.String(p["alias"])))
		if id <= 0 || seen[id] {
			return nil, invalid("请检查资源选择是否重复")
		}
		seen[id] = true
		if alias != "" {
			if !upperAlias.MatchString(alias) || len(alias) > 63 || aliases[alias] {
				return nil, invalid("资源别名须为唯一的大写字母、数字或下划线组合")
			}
			aliases[alias] = true
		}
		r, e := store.One(q.Context(), db, `SELECT r.*,v.number AS version FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.deleted_at IS NULL AND
 ((r.scope_type='environment' AND r.scope_id=$2) OR (r.scope_type='namespace' AND r.scope_id=$3) OR (r.scope_type='platform' AND EXISTS(SELECT 1 FROM environment_selections es WHERE es.environment_id=$2 AND es.target_id=r.id AND es.target_type=r.type)))`, id, q.ID(), nid)
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, r, false) {
			return nil, forbidden()
		}
		// The parent chain must stay inside the environment; it is read live, never stored.
		if _, e = catalogChain(q.Context(), db, r, q.ID()); e != nil {
			return nil, e
		}
		order := int64(len(out))
		if p["resource_order"] != nil {
			order = store.Int(p["resource_order"])
		}
		// version is the resource's current revision: it only keys check results, which a resource update resets.
		out = append(out, store.Row{"resource_id": id, "name": r["name"], "type": r["type"], "alias": alias, "version": r["version"], "resource_order": order})
	}
	return out, nil
}
func saveUnitPins(ctx context.Context, tx *sql.Tx, id, actor int64, pins []store.Row) error {
	if _, e := tx.ExecContext(ctx, "DELETE FROM service_resource_bindings WHERE service_id=$1", id); e != nil {
		return e
	}
	typeOrder := map[string]int{}
	for _, p := range pins {
		typ := store.String(p["type"])
		ord := typeOrder[typ]
		typeOrder[typ] = ord + 1
		if _, e := tx.ExecContext(ctx, "INSERT INTO service_resource_bindings(service_id,resource_id,alias,created_by,created_at,resource_order,resource_type) VALUES($1,$2,$3,$4,CURRENT_TIMESTAMP,$5,$6)", id, p["resource_id"], p["alias"], actor, ord, typ); e != nil {
			return e
		}
	}
	return nil
}
func (s *Server) targetApp(ctx context.Context, db store.Queryer, env, pid, aid, nid int64) (store.Row, error) {
	return store.One(ctx, db, `SELECT a.id,a.name,a.data FROM apps a JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL JOIN project_namespaces pn ON pn.project_id=p.id JOIN namespaces n ON n.id=pn.namespace_id JOIN environments e ON e.id=n.environment_id AND e.deleted_at IS NULL
 WHERE a.id=$1 AND p.id=$2 AND n.id=$3 AND e.id=$4 AND n.deleted_at IS NULL AND a.deleted_at IS NULL`, aid, pid, nid, env)
}
func (s *Server) unitPreview(ctx context.Context, svc store.Row) (store.Row, error) {
	t, _ := ctx.Value(unitTargetKey{}).(unitTarget)
	objects, inputs, e := s.render(ctx, svc, "registry.invalid/preview/app:preview", 0)
	gaps := []string{}
	if e != nil {
		var problem *APIError
		if !errors.As(e, &problem) || problem.Status != 400 {
			return nil, e
		}
		gaps = store.Strings(inputs["missing"])
		if len(gaps) == 0 {
			gaps = []string{problem.Detail}
		}
	}
	for _, o := range objects {
		if delivery.IsWorkload(o["kind"]) {
			delivery.NormalizeDownwardOrder(o)
		}
	}
	checksum := store.Digest([]any{t.Environment, svc["project_id"], svc["app_id"], svc["namespace_id"], svc["name"], svc["spec"], t.Pins, inputs, gaps, objects})
	return store.Row{"name": svc["name"], "workload_kind": delivery.WorkloadKind(store.Object(svc["spec"])), "ready": len(gaps) == 0, "missing": gaps, "objects": redactObjects(objects), "preview_token": checksum}, nil
}
func (s *Server) bindApplication(q *Request) (any, error) {
	env, e := s.workspaceEnv(q)
	if e != nil {
		return nil, e
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	if !q.User.Can("platform.admin") {
		if err := only(m, "project_id", "app_id", "namespace_id", "name", "preview_token"); err != nil {
			return nil, forbidden()
		}
	}
	ctx := q.Context()
	pid, aid, nid := store.Int(m["project_id"]), store.Int(m["app_id"]), store.Int(m["namespace_id"])
	if !q.User.In("namespace", nid, "service.create") || !q.User.In("project", pid, "app.view") {
		return nil, forbidden()
	}
	previewOnly := strings.HasSuffix(q.R.URL.Path, "/preview")
	key := q.R.Header.Get("Idempotency-Key")
	hash := store.Digest(m)
	replay := func(db store.Queryer) (int64, error) {
		r, e := store.One(ctx, db, "SELECT request_hash,service_id FROM application_binding_requests WHERE environment_id=$1 AND actor_id=$2 AND request_key=$3", q.ID(), q.User.ID(), key)
		if errors.Is(e, sql.ErrNoRows) {
			return 0, nil
		}
		if e != nil {
			return 0, e
		}
		if r["request_hash"] != hash {
			return 0, conflict("请求标识已用于其他绑定")
		}
		return store.Int(r["service_id"]), nil
	}
	if !previewOnly {
		if len(key) < 8 || len(key) > 128 {
			return nil, invalid("请提供绑定请求的幂等标识")
		}
		id, err := replay(s.DB.SQL)
		if err != nil {
			return nil, err
		}
		if id > 0 {
			return s.unitRecord(q, id)
		}
	}
	app, e := s.targetApp(ctx, s.DB.SQL, q.ID(), pid, aid, nid)
	if e != nil {
		return nil, e
	}
	name := strings.TrimSpace(store.String(m["name"]))
	if name == "" {
		name = path.Base(store.String(store.Object(app["data"])["repository"]))
		if name == "." {
			name = store.String(app["name"])
		}
	}
	if len(name) > 63 || !dnsName.MatchString(name) {
		return nil, invalid("请填写 1–63 位小写 DNS 服务名")
	}
	prof, e := s.profileForUnit(ctx, nid)
	if e != nil {
		return nil, e
	}
	spec, e := s.managedBindingSpec(ctx, q.ID(), aid, prof, store.String(m["workload_kind"]))
	if e != nil {
		return nil, e
	}
	raw := store.Array(m["bindings"])
	pins, e := s.validatedPins(q, s.DB.SQL, nid, raw)
	if e != nil {
		return nil, e
	}
	svc := store.Row{"name": name, "project_id": pid, "app_id": aid, "namespace_id": nid, "spec": spec, "environment_bound": true}
	// A new unit follows its application's configuration artifact.
	appArtifact, err := s.DB.One(ctx, "SELECT config_artifact_id FROM apps WHERE id=$1", aid)
	if err != nil {
		return nil, err
	}
	svc["config_artifact_version_id"] = appArtifact["config_artifact_id"]
	t := unitTarget{Environment: q.ID(), App: aid, Namespace: nid, Bound: true, Name: name, Pins: pins}
	result, e := s.unitPreview(context.WithValue(ctx, unitTargetKey{}, t), svc)
	if e != nil {
		return nil, e
	}
	result["bindings"] = pins
	if previewOnly {
		if !q.User.Can("platform.admin") {
			return selectFields(result, "name", "workload_kind", "ready", "preview_token"), nil
		}
		return result, nil
	}
	if store.String(m["preview_token"]) == "" || m["preview_token"] != result["preview_token"] {
		return nil, conflict("绑定预览已变化，请重新预览")
	}
	var id int64
	e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env["id"]); err != nil {
			return err
		}
		var err error
		id, err = replay(tx)
		if err != nil || id > 0 {
			return err
		}
		if err = lockServiceParents(ctx, tx, pid, aid, nid); err != nil {
			return err
		}
		if _, err = s.targetApp(ctx, tx, q.ID(), pid, aid, nid); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "LOCK TABLE environment_profiles IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "LOCK TABLE resources, environment_selections, config_sets, parameter_sets, project_namespaces IN SHARE MODE"); err != nil {
			return err
		}
		actual, err := s.validatedPins(q, tx, nid, raw)
		if err != nil {
			return err
		}
		if store.Digest(actual) != store.Digest(pins) {
			return conflict("资源已变化，请重新预览")
		}
		activeArtifact, err := store.One(ctx, tx, "SELECT config_artifact_id FROM apps WHERE id=$1", aid)
		if err != nil {
			return err
		}
		if store.Int(activeArtifact["config_artifact_id"]) != store.Int(svc["config_artifact_version_id"]) {
			return conflict("应用配置制品已变化，请重新预览")
		}
		fresh, err := s.unitPreview(context.WithValue(store.ReadTransaction(ctx, tx), unitTargetKey{}, t), svc)
		if err != nil {
			return err
		}
		if fresh["preview_token"] != result["preview_token"] {
			return conflict("环境配置已变化，请重新预览")
		}
		id, err = s.insertBoundUnit(q, tx, svc, prof, pins, store.Row{})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO application_binding_requests(environment_id,actor_id,request_key,request_hash,service_id) VALUES($1,$2,$3,$4,$5)", q.ID(), q.User.ID(), key, hash, id)
		return err
	})
	if e != nil {
		return nil, e
	}
	q.Audit("environment.application.bind", id)
	return s.unitRecord(q, id)
}
func (s *Server) unitDetail(q *Request) (any, error) { return s.unitRecord(q, routeID(q, "unit")) }
func (s *Server) unitRecord(q *Request, id int64) (store.Row, error) {
	svc, e := s.workspaceUnit(q, id, false)
	if e != nil {
		return nil, e
	}
	if !q.User.Can("platform.admin") {
		out := s.serviceView(q, svc)
		out["service_id"], out["version"] = id, svc["unit_version"]
		out["ready"] = true
		if out["mode"] != "image_only" {
			preview, err := s.unitPreview(q.Context(), svc)
			if err != nil {
				return nil, err
			}
			out["ready"] = preview["ready"]
		}
		return out, nil
	}
	mode := store.Object(svc["spec"])["mode"]
	originDU, realDU := serviceDUIdentity(svc)
	out := store.Row{
		"id": id, "service_id": id, "mode": mode, "name": svc["name"],
		"app_id": svc["app_id"], "project_id": svc["project_id"], "namespace_id": svc["namespace_id"],
		// Where the unit runs: the reference platform's cce_cluster and namespace rows of the 部署架构.
		"namespace_name": svc["namespace_name"], "cluster_name": svc["cluster_name"],
		"workload_kind": delivery.WorkloadKind(store.Object(svc["spec"])), "version": svc["unit_version"],
		"attributes": store.Object(svc["unit_attributes"]), "permissions": s.serviceView(q, svc)["permissions"],
		"origin_du": originDU, "real_du_name": realDU, "lifecycle_mode": serviceLifecycleMode(svc),
		"config_delivery_profile": store.String(svc["config_delivery_profile"]),
		"ready":                   true, "missing": []string{},
		// Stored overrides next to the resolved values, so the unit page can show what it inherits.
		"own_origin_du": store.String(svc["origin_du"]), "own_real_du_name": store.String(svc["real_du_name"]),
		"env_config_delivery_profile": store.String(svc["env_config_delivery_profile"]),
	}
	pins, e := s.serviceBindingPins(q.Context(), id)
	if e != nil {
		return nil, e
	}
	if e = s.bindingCheckState(q, svc, pins); e != nil {
		return nil, e
	}
	out["bindings"] = pins
	out["unit_resource_requirements"] = store.Strings(svc["unit_resource_requirements"])
	target, e := s.fieldTarget(q.Context(), q.ID(), id)
	if e != nil {
		return nil, e
	}
	pullSecret := store.String(target.Profile["image_pull_secret"])
	if pullSecret == "" {
		pullSecret = store.String(delivery.Defaults.Profile["image_pull_secret"])
	}
	out["image_pull_secret"] = pullSecret
	needs, e := s.unitResourceNeeds(q.Context(), svc, store.Row{"id": svc["namespace_id"], "environment_id": q.ID()}, target.Profile, pins)
	if e != nil {
		return nil, e
	}
	out["resource_needs"] = needs
	attrs, err := s.deploymentAttributes(q.Context(), unitTarget{Environment: q.ID(), App: store.Int(svc["app_id"]), Service: id})
	if err != nil {
		return nil, err
	}
	out["attributes"] = attrs
	out["own_attributes"] = store.Object(svc["unit_attributes"])
	certs, e := s.effectiveCerts(q.Context(), unitTarget{Environment: q.ID(), Service: id, App: store.Int(svc["app_id"]), Bound: store.Bool(svc["environment_bound"])})
	if e != nil {
		return nil, e
	}
	out["certificates"] = certs
	out["own_certificate_refs"] = svc["own_certificate_refs"]
	if mode != "image_only" {
		preview, err := s.unitPreview(q.Context(), svc)
		if err != nil {
			return nil, err
		}
		out["missing"] = preview["missing"]
		out["ready"] = preview["ready"]
	}
	return out, nil
}
func (s *Server) editUnit(q *Request) (any, error) {
	id := routeID(q, "unit")
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	// The 部署架构 (recorded dependencies, resource bindings and the reference platform's identity attributes) can be maintained
	// before an image-only workload is taken over; it renders once the unit is managed.
	bindingsOnly := false
	if !strings.HasSuffix(q.R.URL.Path, "/certificates") {
		_, pins := m["bindings"]
		_, needs := m["unit_resource_requirements"]
		_, attrs := m["attributes"]
		bindingsOnly = pins || needs || attrs
		for k := range m {
			if k != "bindings" && k != "unit_resource_requirements" && k != "attributes" && k != "base_version" {
				bindingsOnly = false
			}
		}
	}
	svc, e := s.workspaceUnit(q, id, !bindingsOnly)
	if e != nil {
		return nil, e
	}
	if bindingsOnly && !s.serviceAllowed(q, svc, "service.config") {
		return nil, forbidden()
	}
	ctx := q.Context()
	certOnly := strings.HasSuffix(q.R.URL.Path, "/certificates")
	e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		r, err := store.One(ctx, tx, "SELECT unit_version FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
		if err != nil {
			return err
		}
		if store.Int(r["unit_version"]) != store.Int(m["base_version"]) {
			return conflict("部署单元已更新，请刷新")
		}
		if certOnly {
			if !q.User.Any("certificate.view") {
				return forbidden()
			}
			if _, err = tx.ExecContext(ctx, "UPDATE services SET own_certificate_refs=$1 WHERE id=$2", !store.Bool(m["inherit"]), id); err != nil {
				return err
			}
			if store.Bool(m["inherit"]) {
				m["certificates"] = []any{}
			}
			if err = s.saveUnitCertificates(q, tx, id, store.Array(m["certificates"])); err != nil {
				return err
			}
		} else {
			if raw, ok := m["bindings"]; ok {
				p, err := s.validatedPins(q, tx, store.Int(svc["namespace_id"]), store.Array(raw))
				if err != nil {
					return err
				}
				if err = saveUnitPins(ctx, tx, id, q.User.ID(), p); err != nil {
					return err
				}
			}
			if raw, ok := m["attributes"]; ok {
				attrs := store.Object(raw)
				for k, v := range attrs {
					val := store.String(v)
					if k == "templateRenterScope" {
						// 模板租户 left the 部署架构 in 2026-12; older clients and sheets may still send it.
						delete(attrs, k)
						continue
					}
					if (k != "opAccount" && k != "appId" && k != "serviceCode" && k != "containerType") || len(val) > 128 {
						return invalid("部署单元属性无效")
					}
					if k == "containerType" {
						if _, err := cceContainerType(val); err != nil {
							return err
						}
						attrs[k] = "cce"
					}
				}
				if _, err = tx.ExecContext(ctx, "UPDATE services SET unit_attributes=$1 WHERE id=$2", store.JSON(attrs), id); err != nil {
					return err
				}
			}
			duPatch := store.Row{}
			if raw, exists := m["unit_resource_requirements"]; exists {
				needs, err := unitRequirementInput(raw)
				if err != nil {
					return err
				}
				duPatch["unit_resource_requirements"] = store.JSON(needs)
			}
			originDU, realDU, err := duIdentityInput(m)
			if err != nil {
				return err
			}
			if _, ok := m["origin_du"]; ok {
				duPatch["origin_du"] = originDU
			}
			if _, ok := m["real_du_name"]; ok {
				duPatch["real_du_name"] = realDU
			}
			if v, ok := m["lifecycle_mode"]; ok {
				// Older editors send managed explicitly. Online verification controls draft promotion.
				if strings.TrimSpace(store.String(v)) != "managed" && strings.TrimSpace(store.String(v)) != "" {
					return invalid("部署单元运行平台仅支持 CCE")
				}
				if serviceLifecycleMode(svc) == lifecycleDraft {
					return conflict("待核验部署单元请先在线核验")
				}
			}
			if v, ok := m["config_delivery_profile"]; ok {
				prof, err := deliveryProfileInput(v)
				if err != nil {
					return err
				}
				duPatch["config_delivery_profile"] = prof
			}
			if len(duPatch) > 0 {
				if err = store.Update(ctx, tx, "services", id, duPatch); err != nil {
					return err
				}
			}
		}
		return bumpUnit(ctx, tx, id)
	})
	if e != nil {
		return nil, e
	}
	q.Audit("environment.unit.update", id)
	return s.unitRecord(q, id)
}
func (s *Server) saveUnitCertificates(q *Request, tx *sql.Tx, id int64, rows []any) error {
	return s.saveScopedCertificates(q, tx, id, 0, rows)
}
func (s *Server) saveTemplateCertificates(q *Request, tx *sql.Tx, app int64, rows []any) error {
	return s.saveScopedCertificates(q, tx, 0, app, rows)
}
func (s *Server) saveScopedCertificates(q *Request, tx *sql.Tx, id, app int64, rows []any) error {
	if len(rows) > 40 {
		return invalid("每个目标最多挂载 40 个证书")
	}
	ctx := q.Context()
	var err error
	if id != 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM unit_certificates WHERE service_id=$1", id)
	} else {
		_, err = tx.ExecContext(ctx, "DELETE FROM app_template_certificates WHERE environment_id=$1 AND app_id=$2", q.ID(), app)
	}
	if err != nil {
		return err
	}
	for _, raw := range rows {
		r := store.Object(raw)
		if !validMount(store.String(r["mount_path"])) {
			return invalid("请填写证书文件的绝对挂载路径")
		}
		// A mount names the certificate; older clients may still send a version, which is ignored. The stored
		// version_id only satisfies the column: mounts are read with the certificate's current file.
		v, e := store.One(ctx, tx, "SELECT c.current_version_id AS id FROM certificates c WHERE c.environment_id=$1 AND c.id=$2 AND c.deleted_at IS NULL AND c.current_version_id IS NOT NULL FOR UPDATE OF c", q.ID(), r["certificate_id"])
		if e != nil {
			return e
		}
		if id != 0 {
			_, e = tx.ExecContext(ctx, "INSERT INTO unit_certificates(service_id,certificate_id,version_id,mount_path) VALUES($1,$2,$3,$4)", id, r["certificate_id"], v["id"], r["mount_path"])
		} else {
			_, e = tx.ExecContext(ctx, "INSERT INTO app_template_certificates(environment_id,app_id,certificate_id,version_id,mount_path) VALUES($1,$2,$3,$4,$5)", q.ID(), app, r["certificate_id"], v["id"], r["mount_path"])
		}
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Server) managedBindingSpec(ctx context.Context, eid, aid int64, prof store.Row, kind string) (store.Row, error) {
	if kind == "" {
		profile, err := s.targetProfile(ctx, store.Object(prof["profile"]), eid, aid)
		if err != nil {
			return nil, err
		}
		kind = store.String(store.Object(store.Object(profile["applications"])[store.String(aid)])["workload_kind"])
		if kind == "" {
			kind = store.String(profile["workload_kind"])
		}
	}
	if kind == "" {
		kind = "Deployment"
	}
	if kind != "Deployment" && kind != "DaemonSet" {
		return nil, invalid("工作负载类型无效")
	}
	specInput := store.Row{"mode": "managed", "workload": store.Row{"kind": kind}}
	if kind == "DaemonSet" {
		specInput["hpa"] = store.Row{"enabled": false}
	}
	// A unit created from now on follows the standard 1.6.4 k8s packages (delivery.LayoutStandard).
	spec, e := delivery.NormalizeSpec(delivery.StandardSpec(specInput))
	if e != nil {
		return nil, invalid(e.Error())
	}
	return spec, nil
}
func (s *Server) insertBoundUnit(q *Request, tx *sql.Tx, svc, prof store.Row, pins []store.Row, attrs store.Row) (int64, error) {
	ctx := q.Context()
	nid := store.Int(svc["namespace_id"])
	name := store.String(svc["name"])
	spec := store.Object(svc["spec"])
	if store.Int(prof["version"]) == 0 {
		_, err := tx.ExecContext(ctx, "INSERT INTO environment_profiles(namespace_id,profile,version,updated_by,updated_at) SELECT $1,$2,1,$3,CURRENT_TIMESTAMP WHERE NOT EXISTS(SELECT 1 FROM environment_profiles WHERE namespace_id=$1)", nid, store.JSON(prof["profile"]), q.User.ID())
		if err != nil {
			return 0, err
		}
	}
	if _, err := cceContainerType(store.String(attrs["containerType"])); err != nil {
		return 0, err
	}
	originDU, realDU, err := duIdentityInput(svc)
	if err != nil {
		return 0, err
	}
	deliveryProfile, err := deliveryProfileInput(svc["config_delivery_profile"])
	if err != nil {
		return 0, err
	}
	id, err := store.Insert(ctx, tx, "services", store.Row{
		"name": name, "project_id": svc["project_id"], "app_id": svc["app_id"], "namespace_id": nid,
		"environment_id": nullable(q.ID()), "environment_bound": true, "unit_attributes": store.JSON(attrs),
		"origin_du": originDU, "real_du_name": realDU, "lifecycle_mode": "managed",
		"config_delivery_profile":    deliveryProfile,
		"config_artifact_version_id": svc["config_artifact_version_id"], "created_at": now(), "updated_at": now(),
	})
	if err != nil {
		return 0, err
	}
	if err = s.reserveSpecTarget(ctx, tx, id, nid, name, spec); err != nil {
		return 0, err
	}
	edition, err := s.defaultWorkloadVersion(store.ReadTransaction(ctx, tx), q.ID(), store.Int(svc["app_id"]))
	if err != nil {
		return 0, err
	}
	rev, err := store.Insert(ctx, tx, "service_revisions", store.Row{"service_id": id, "number": 1, "spec_json": store.JSON(spec), "workload_template_version_id": edition, "created_by": q.User.ID(), "created_at": now()})
	if err != nil {
		return 0, err
	}
	if err = store.Update(ctx, tx, "services", id, store.Row{"current_revision_id": rev}); err != nil {
		return 0, err
	}
	return id, saveUnitPins(ctx, tx, id, q.User.ID(), pins)
}

var duIdentityName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// duIdentityInput validates the optional DU identity; empty values are resolved when rendering.
func duIdentityInput(m store.Row) (string, string, error) {
	origin := strings.TrimSpace(store.String(m["origin_du"]))
	real := strings.TrimSpace(store.String(m["real_du_name"]))
	for _, v := range []string{origin, real} {
		if v != "" && !duIdentityName.MatchString(v) {
			return "", "", invalid("部署单元标识须为 1–128 位字母、数字、点、下划线或连字符")
		}
	}
	return origin, real, nil
}

func deliveryProfileInput(raw any) (string, error) {
	profile := strings.TrimSpace(store.String(raw))
	if !delivery.ValidConfigDeliveryProfile(profile) {
		return "", invalid("配置交付使用 CCE 共享配置包")
	}
	return delivery.ConfigProfileCNNCShared, nil
}

// Accept Kubernetes spellings from earlier CCE workbooks.
func cceContainerType(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "cce", "k8s", "kubernetes":
		return "cce", nil
	default:
		return "", invalid("容器运行平台仅支持 CCE")
	}
}

func serviceLifecycleMode(svc store.Row) string {
	if mode := store.String(svc["lifecycle_mode"]); mode == lifecycleDraft || mode == "inventory" {
		return lifecycleDraft
	}
	if store.Object(svc["spec"])["mode"] == "image_only" {
		return "image_only"
	}
	return "managed"
}
