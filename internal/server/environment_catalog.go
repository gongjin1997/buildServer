package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func catalogPreview(env store.Row) store.Row {
	counts := store.Row{"total": len(delivery.EnvironmentCatalog), "generated": 0, "pending": 0, "binding": 0, "version": delivery.CatalogVersion}
	for _, d := range delivery.EnvironmentCatalog {
		k := "pending"
		if delivery.CatalogInitial(d, env) != nil {
			k = "generated"
		} else if d["resource"] != nil && d["resource"] != "" {
			k = "binding"
		}
		counts[k] = store.Int(counts[k]) + 1
	}
	return counts
}
func seedCatalog(ctx context.Context, tx *sql.Tx, env store.Row) error {
	if from := store.Int(env["catalog_version"]); env["catalog_version"] != nil && from < 4 {
		if err := retireCatalogSeeds(ctx, tx, store.Int(env["id"]), from); err != nil {
			return err
		}
	}
	rows, err := store.Query(ctx, tx, "SELECT category,key_name,level FROM environment_catalog WHERE environment_id=$1 AND app_id=0", env["id"])
	if err != nil {
		return err
	}
	index := map[string]bool{}
	for _, r := range rows {
		index[fmt.Sprint(r["category"], "/", r["key_name"], "/", r["level"])] = true
	}
	args := []any{}
	values := []string{}
	flush := func() error {
		if len(args) == 0 {
			return nil
		}
		_, e := tx.ExecContext(ctx, "INSERT INTO environment_catalog(environment_id,category,key_name,level,definition,value_text) VALUES "+strings.Join(values, ","), args...)
		args = nil
		values = nil
		return e
	}
	for _, d := range delivery.EnvironmentCatalog {
		if index[fmt.Sprint(d["category"], "/", d["key"], "/", d["level"])] {
			continue
		}
		n := len(args)
		values = append(values, fmt.Sprintf("($%d,$%d,$%d,$%d,$%d,$%d)", n+1, n+2, n+3, n+4, n+5, n+6))
		args = append(args, env["id"], d["category"], d["key"], d["level"], store.JSON(d), delivery.CatalogInitial(d, env))
		if len(values) == 100 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if err := seedWorkspaceSpecs(ctx, tx, store.Int(env["id"])); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE environments SET catalog_version=$1 WHERE id=$2", delivery.CatalogVersion, env["id"])
	return err
}
func publicCatalog(r store.Row) store.Row {
	d := store.Object(r["definition"])
	out := store.Clone(d)
	for _, k := range []string{"id", "environment_id", "category", "level", "app_id", "version", "enabled", "app_name"} {
		out[k] = r[k]
	}
	out["bindings"] = store.Array(r["bindings"])
	out["can_recycle"] = !protectedRecycleField(r)
	out["has_value"] = r["value_text"] != nil || r["ciphertext"] != nil || len(store.Array(r["bindings"])) > 0
	if !store.Bool(d["secret"]) {
		out["value"] = r["value_text"]
	}
	if f, ok := delivery.StructuralFields[store.String(d["key"])]; ok {
		out["type"] = f.Type
	}
	return out
}
func (s *Server) catalogRows(q *Request, all bool) (store.Row, error) {
	env := q.ID()
	if !s.envVisible(q.Context(), q.User, env) {
		return nil, missing()
	}
	where := " FROM environment_catalog c JOIN environments env ON env.id=c.environment_id AND env.deleted_at IS NULL LEFT JOIN common_render_keys k ON k.key_name=c.key_name AND k.level=c.level AND k.category=c.category AND c.project_id=0 AND c.app_id=0 LEFT JOIN apps a ON a.id=c.app_id WHERE c.environment_id=$1 AND c.deleted_at IS NULL AND (c.app_id=0 OR a.deleted_at IS NULL AND a.id IS NOT NULL) AND c.category<>'deployment' AND c.level NOT LIKE 'unit-%'"
	args := []any{env}
	add := func(expr string, v any) { args = append(args, v); where += fmt.Sprintf(expr, len(args)) }
	if app := q.Int("binding_app_id"); app > 0 {
		// Show the selected application's architecture plus each still unassigned definition.
		owner, err := s.DB.One(q.Context(), "SELECT project_id FROM apps WHERE id=$1 AND deleted_at IS NULL", app)
		if err != nil || !q.User.In("project", store.Int(owner["project_id"]), "app.view") {
			return nil, missing()
		}
		args = append(args, app)
		if project := q.Int("binding_project_id"); project > 0 && project != store.Int(owner["project_id"]) {
			return nil, missing()
		}
		where += fmt.Sprintf(" AND c.category='architecture' AND (c.key_name LIKE 'infrastructure::%%' OR c.key_name LIKE 'application::%%') AND (c.app_id=$%[1]d OR (c.app_id=0 AND c.project_id=0 AND NOT EXISTS(SELECT 1 FROM environment_catalog scoped WHERE scoped.environment_id=c.environment_id AND scoped.category=c.category AND scoped.key_name=c.key_name AND scoped.app_id=$%[1]d AND scoped.deleted_at IS NULL)))", len(args))
	}
	if !q.User.Can("app.view") {
		projects := []string{}
		for pid := range q.User.Projects {
			if q.User.In("project", pid, "app.view") {
				args = append(args, pid)
				projects = append(projects, fmt.Sprintf("$%d", len(args)))
			}
		}
		if len(projects) == 0 {
			where += " AND c.app_id=0"
		} else {
			where += " AND (c.app_id=0 OR a.project_id IN (" + strings.Join(projects, ",") + "))"
		}
	}
	if category := q.R.URL.Query().Get("category"); category != "" {
		add(" AND c.category=$%d", category)
	}
	if q.Int("app_id") > 0 {
		add(" AND (c.app_id=0 OR c.app_id=$%d)", q.Int("app_id"))
	}
	if q.R.URL.Query().Get("state") == "pending" {
		where += " AND c.value_text IS NULL AND (NOT c.inherit_common OR k.default_value IS NULL) AND c.ciphertext IS NULL AND c.bindings='[]'"
	}
	if q.R.URL.Query().Get("state") == "enabled" {
		where += " AND c.enabled=TRUE"
	}
	if word := strings.TrimSpace(q.R.URL.Query().Get("q")); word != "" {
		add(" AND (c.key_name ILIKE $%[1]d OR c.definition ILIKE $%[1]d)", "%"+word+"%")
	}
	total, e := s.DB.One(q.Context(), "SELECT COUNT(*) AS total"+where, args...)
	if e != nil {
		return nil, e
	}
	order := " ORDER BY c.category,c.key_name,c.level,c.app_id"
	if !all {
		limit, offset := pagination(q)
		order += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset)
	}
	rows, e := s.DB.Query(q.Context(), "SELECT c.*,CASE WHEN c.inherit_common THEN COALESCE(c.value_text,k.default_value) ELSE c.value_text END AS value_text,a.name AS app_name"+where+order, args...)
	if e != nil {
		return nil, e
	}
	out := []store.Row{}
	for _, r := range rows {
		out = append(out, publicCatalog(r))
	}
	return store.Row{"total": total["total"], "items": out, "catalog_version": delivery.CatalogVersion}, nil
}

var architectureTypes = map[string]string{"cce_cluster": "cluster", "ingress_elb": "elb", "redis_cluster": "redis", "iam": "iam_endpoint"}

// A catalog entry bound to a resource or certificate names the object, as in XAC: there is no version to choose.
// The entry's value is derived from the object as it is now and re-derived whenever the object changes
// (refreshCatalogReferences), so an update reaches the configuration through 配置生效 like a binding's does.
func (s *Server) catalogBindings(q *Request, tx *sql.Tx, env int64, d store.Row, raw any) ([]any, any, any, error) {
	out := []any{}
	var value, cipher any
	want := store.String(d["resource"])
	if mapped := architectureTypes[want]; mapped != "" {
		want = mapped
	}
	seen := map[string]bool{}
	for _, b := range store.Array(raw) {
		ref := store.Object(b)
		id := store.Int(ref["id"])
		typ := store.String(ref["type"])
		field := store.String(ref["field"])
		identity := fmt.Sprintf("%s/%d", typ, id)
		if seen[identity] {
			return nil, nil, nil, invalid("资源被重复选择")
		}
		seen[identity] = true
		if want != "" && typ != want {
			return nil, nil, nil, invalid("资源类型与架构项不符")
		}
		if len(out) > 0 && d["category"] != "architecture" {
			return nil, nil, nil, invalid("该配置项只能绑定一个值")
		}
		var r store.Row
		var err error
		switch typ {
		case "namespace":
			r, err = store.One(q.Context(), tx, "SELECT id,name FROM namespaces WHERE id=$1 AND environment_id=$2 AND deleted_at IS NULL FOR UPDATE", id, env)
		case "cluster":
			if !q.User.In("environment", q.ID(), "cluster.manage") {
				return nil, nil, nil, forbidden()
			}
			r, err = store.One(q.Context(), tx, "SELECT id,name FROM clusters WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
		case "certificate":
			if !q.User.Can("certificate.view") || !store.Bool(d["secret"]) {
				return nil, nil, nil, forbidden()
			}
			r, err = store.One(q.Context(), tx, "SELECT c.id,c.name,v.ciphertext FROM certificates c JOIN certificate_versions v ON v.id=c.current_version_id WHERE c.id=$1 AND c.deleted_at IS NULL AND (c.environment_id IS NULL OR c.environment_id=$2) FOR UPDATE OF c", id, env)
		default:
			r, err = store.One(q.Context(), tx, `SELECT r.*,v.attributes FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.type=$2 AND r.deleted_at IS NULL AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$3) OR (r.scope_type='namespace' AND EXISTS(SELECT 1 FROM namespaces n WHERE n.id=r.scope_id AND n.environment_id=$3 AND n.deleted_at IS NULL))) FOR UPDATE OF r`, id, typ, env)
			if err == nil && !s.resourceAllowed(q, r, false) {
				return nil, nil, nil, forbidden()
			}
		}
		if err != nil {
			return nil, nil, nil, err
		}
		pin := store.Row{"type": typ, "id": r["id"], "name": r["name"], "field": field}
		if _, known := delivery.ResourceTypes[typ]; known {
			// The parent chain must stay inside the environment; it is read live, never stored.
			if _, e := catalogChain(q.Context(), tx, r, env); e != nil {
				return nil, nil, nil, e
			}
			pin["scope_type"], pin["scope_id"] = r["scope_type"], r["scope_id"]
			pin["alias"] = catalogAlias(typ, id)
		}
		if value == nil && cipher == nil {
			if value, cipher, err = catalogReferenceValue(d, pin, r); err != nil {
				return nil, nil, nil, err
			}
		}
		out = append(out, pin)
	}
	if value != nil && store.Bool(d["secret"]) {
		encrypted, e := s.Box.Encrypt(store.String(value))
		return out, nil, encrypted, e
	}
	return out, value, cipher, nil
}

// catalogReferenceValue is what one bound object gives a catalog entry: a certificate its file, a resource attribute
// its value (a secret attribute only to a sensitive entry), anything else its name.
func catalogReferenceValue(d, pin, r store.Row) (value, cipher any, err error) {
	typ, field := store.String(pin["type"]), store.String(pin["field"])
	switch {
	case typ == "certificate":
		return nil, r["ciphertext"], nil
	case field != "" && typ != "namespace" && typ != "cluster":
		v, ok := store.Object(r["attributes"])[field]
		if !ok {
			return nil, nil, invalid("资源没有该属性：" + field)
		}
		def := store.Object(store.Object(delivery.ResourceTypes[typ]["attributes"])[field])
		if store.Bool(def["secret"]) {
			if !store.Bool(d["secret"]) {
				return nil, nil, invalid("敏感属性仅可绑定到敏感项")
			}
			return nil, v, nil
		}
		return store.String(v), nil, nil
	}
	return store.String(r["name"]), nil, nil
}

// refreshCatalogReferences re-derives every catalog entry that names the changed resource or certificate: its value,
// the object's name in the binding, and the entry version, so 配置生效 sees the change. An attribute the object no
// longer has leaves the entry as it was; the entry's own page shows the binding to fix.
func (s *Server) refreshCatalogReferences(ctx context.Context, tx *sql.Tx, typ string, id int64) error {
	rows, err := store.Query(ctx, tx, "SELECT id,definition,bindings,value_text,ciphertext,version FROM environment_catalog WHERE deleted_at IS NULL AND bindings<>'[]'")
	if err != nil {
		return err
	}
	for _, row := range rows {
		pins := store.Array(row["bindings"])
		hit := false
		for _, raw := range pins {
			p := store.Object(raw)
			hit = hit || store.String(p["type"]) == typ && store.Int(p["id"]) == id
		}
		if !hit {
			continue
		}
		d := store.Object(row["definition"])
		value, cipher, derived := row["value_text"], row["ciphertext"], false
		next := make([]any, 0, len(pins))
		for i, raw := range pins {
			p := store.Clone(store.Object(raw))
			var r store.Row
			switch kind := store.String(p["type"]); kind {
			case "namespace":
				r, err = store.One(ctx, tx, "SELECT id,name FROM namespaces WHERE id=$1 AND deleted_at IS NULL", p["id"])
			case "cluster":
				r, err = store.One(ctx, tx, "SELECT id,name FROM clusters WHERE id=$1 AND deleted_at IS NULL", p["id"])
			case "certificate":
				r, err = store.One(ctx, tx, "SELECT c.id,c.name,v.ciphertext FROM certificates c JOIN certificate_versions v ON v.id=c.current_version_id WHERE c.id=$1 AND c.deleted_at IS NULL", p["id"])
			default:
				r, err = store.One(ctx, tx, "SELECT r.id,r.name,v.attributes FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.deleted_at IS NULL", p["id"])
			}
			if errors.Is(err, sql.ErrNoRows) {
				next = append(next, p) // A removed object is reported by the entry's checks, not silently dropped.
				continue
			}
			if err != nil {
				return err
			}
			p["name"] = r["name"]
			delete(p, "version")
			delete(p, "chain")
			if i == 0 {
				if v, c, e := catalogReferenceValue(d, p, r); e == nil {
					value, cipher, derived = v, c, true
				}
			}
			next = append(next, p)
		}
		if derived && value != nil && store.Bool(d["secret"]) {
			if cipher, err = s.Box.Encrypt(store.String(value)); err != nil {
				return err
			}
			value = nil
		}
		if _, err = tx.ExecContext(ctx, "UPDATE environment_catalog SET value_text=$1,ciphertext=$2,bindings=$3,version=version+1,updated_at=$4 WHERE id=$5",
			value, cipher, store.JSON(next), now(), row["id"]); err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) environmentCatalogRoutes() {
	s.Handle("GET", "/api/environments/{id}/catalog/options", "authenticated", false, false, func(q *Request) (any, error) {
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		if _, e := s.get(q.Context(), "environments", q.ID()); e != nil {
			return nil, e
		}
		candidates, e := s.requirementCandidates(q, q.ID())
		if e != nil {
			return nil, e
		}
		all := []store.Row{}
		for kind, rows := range candidates {
			for _, r := range rows {
				if kind == "namespace" && store.Int(r["environment_id"]) != q.ID() {
					continue
				}
				r["type"] = kind
				all = append(all, r)
			}
		}
		if q.User.Can("certificate.view") {
			certs, err := s.DB.Query(q.Context(), "SELECT c.id,c.name,v.number AS version FROM certificates c JOIN certificate_versions v ON v.id=c.current_version_id WHERE c.deleted_at IS NULL AND (c.environment_id IS NULL OR c.environment_id=$1) ORDER BY c.name", q.ID())
			if err != nil {
				return nil, err
			}
			for _, r := range certs {
				r["type"] = "certificate"
				all = append(all, r)
			}
		}
		apps, e := s.DB.Query(q.Context(), "SELECT a.id,a.name,a.project_id FROM apps a WHERE a.deleted_at IS NULL AND EXISTS(SELECT 1 FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE n.environment_id=$1 AND pn.project_id=a.project_id AND n.deleted_at IS NULL) ORDER BY a.name", q.ID())
		if e != nil {
			return nil, e
		}
		visible := []store.Row{}
		for _, a := range apps {
			if q.User.In("project", store.Int(a["project_id"]), "app.view") {
				visible = append(visible, a)
			}
		}
		sort.SliceStable(all, func(i, j int) bool {
			return fmt.Sprint(all[i]["type"], all[i]["name"], all[i]["id"]) < fmt.Sprint(all[j]["type"], all[j]["name"], all[j]["id"])
		})
		return store.Row{"targets": all, "apps": visible, "types": delivery.ResourceTypes}, nil
	})
	s.Handle("GET", "/api/environments/{id}/catalog", "authenticated", false, false, func(q *Request) (any, error) { return s.catalogRows(q, false) })
	s.Handle("PUT", "/api/environments/{id}/catalog/{item}", "environment.config", false, false, s.editCatalog)
}
func editCustomRequestFields(q *Request, tx *sql.Tx, r, d, input store.Row) error {
	if r["category"] != "request" || store.Int(r["app_id"]) != 0 || !slices.Contains(store.Strings(d["groups"]), "自定义") {
		return invalid("只可修改自定义申请参数的名称、说明和敏感性")
	}
	ctx := q.Context()
	oldKey := store.String(r["key_name"])
	key := oldKey
	if raw, exists := input["key"]; exists {
		value, ok := raw.(string)
		key = strings.TrimSpace(value)
		if !ok || !requestKey.MatchString(key) {
			return invalid("申请参数名称无效")
		}
	}
	if raw, exists := input["description"]; exists {
		value, ok := raw.(string)
		if !ok || len(value) > 512 {
			return invalid("申请参数说明不能超过 512 字节")
		}
		d["description"] = value
	}
	wasSecret := store.Bool(d["secret"])
	secret := wasSecret
	if raw, exists := input["secret"]; exists {
		flag, ok := raw.(bool)
		if !ok {
			return invalid("敏感性必须为布尔值")
		}
		secret = flag
	}
	if secret != wasSecret && !q.User.In("environment", q.ID(), "secret.manage") {
		return forbidden()
	}
	if !secret && (sensitiveCatalogKeys[key] || wasSecret && key == oldKey) {
		return invalid("该申请参数属于敏感配置")
	}
	if key != oldKey {
		row, err := store.One(ctx, tx, "SELECT EXISTS (SELECT 1 FROM environment_catalog WHERE environment_id=$1 AND category='request' AND key_name=$2 AND app_id=0 AND deleted_at IS NULL) AS taken", q.ID(), key)
		if err != nil {
			return err
		}
		if store.Bool(row["taken"]) {
			return conflict("申请参数名称已存在")
		}
	}
	if key != oldKey || secret != wasSecret {
		kind := "env"
		if secret {
			kind = "secret_env"
		}
		sets, err := store.Query(ctx, tx, "SELECT v.entries FROM config_sets c JOIN config_set_versions v ON v.id=c.current_version_id WHERE c.scope_type='environment' AND c.scope_id=$1 AND c.level IN ('default','global') AND c.kind=$2 AND c.deleted_at IS NULL", q.ID(), kind)
		if err != nil {
			return err
		}
		for _, set := range sets {
			for _, entry := range store.Array(set["entries"]) {
				if store.Object(entry)["key"] == key {
					return conflict("申请参数与环境运行配置重名：" + key)
				}
			}
		}
		d["kind"] = kind
	}
	if secret != wasSecret {
		// A scope-preserving rename keeps the existing value. A classification change needs a fresh value.
		r["value_text"], r["ciphertext"], r["bindings"] = nil, nil, "[]"
	}
	d["key"], d["secret"] = key, secret
	r["key_name"], r["definition"] = key, store.JSON(d)
	return nil
}

func (s *Server) editCatalog(q *Request) (any, error) {
	if !s.scopeAllowed(q.Context(), q.User, "environment", q.ID(), true) {
		return nil, forbidden()
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	var result store.Row
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if _, err := store.One(q.Context(), tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		r, err := store.One(q.Context(), tx, "SELECT c.* FROM environment_catalog c JOIN environments e ON e.id=c.environment_id AND e.deleted_at IS NULL WHERE c.id=$1 AND c.environment_id=$2 AND c.deleted_at IS NULL FOR UPDATE OF c", q.R.PathValue("item"), q.ID())
		if err != nil {
			return err
		}
		d := store.Object(r["definition"])
		if store.Int(d["owner_unit"]) > 0 {
			return missing()
		}
		if store.Bool(d["secret"]) && !q.User.In("environment", q.ID(), "secret.manage") {
			return forbidden()
		}
		app := store.Int(m["app_id"])
		project := store.Int(m["project_id"])
		if (app != 0 || project != 0) && r["category"] == "request" {
			return invalid("资源申请参数归属于环境")
		}
		if app > 0 && project > 0 {
			if _, err := store.One(q.Context(), tx, "SELECT id FROM apps WHERE id=$1 AND project_id=$2 AND deleted_at IS NULL", app, project); err != nil {
				return missing()
			}
		}
		if project != 0 && app == 0 && project != store.Int(r["project_id"]) {
			if store.Int(r["project_id"]) != 0 || store.Int(r["app_id"]) != 0 {
				return invalid("不能移动其他项目或应用的配置")
			}
			if _, err := store.One(q.Context(), tx, "SELECT p.id FROM projects p WHERE p.id=$1 AND p.deleted_at IS NULL AND EXISTS(SELECT 1 FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE pn.project_id=p.id AND n.environment_id=$2 AND n.deleted_at IS NULL)", project, q.ID()); err != nil {
				return missing()
			}
			if !q.User.In("project", project, "app.view") && !q.User.In("project", project, "project.view") {
				return forbidden()
			}
			if store.Int(m["base_version"]) != 0 {
				return conflict("创建项目组覆盖请使用版本零")
			}
			newID, err := store.Insert(q.Context(), tx, "environment_catalog", store.Row{"environment_id": q.ID(), "category": r["category"], "key_name": r["key_name"], "level": "project", "project_id": project, "app_id": 0, "definition": r["definition"], "version": 0})
			if err != nil {
				return conflict("项目组配置已存在，请刷新")
			}
			r["id"] = newID
			r["project_id"] = project
			r["app_id"] = 0
			r["level"] = "project"
			r["version"] = 0
			r["value_text"] = nil
			r["ciphertext"] = nil
			r["bindings"] = "[]"
		}
		if app != 0 && app != store.Int(r["app_id"]) {
			if store.Int(r["app_id"]) != 0 {
				return invalid("不能移动其他应用的配置")
			}
			a, err := store.One(q.Context(), tx, "SELECT a.project_id FROM apps a WHERE a.id=$1 AND a.deleted_at IS NULL AND EXISTS(SELECT 1 FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE pn.project_id=a.project_id AND n.environment_id=$2 AND n.deleted_at IS NULL)", app, q.ID())
			if err != nil {
				return missing()
			}
			if !q.User.In("project", store.Int(a["project_id"]), "app.view") {
				return forbidden()
			}
			if store.Int(m["base_version"]) != 0 {
				return conflict("创建应用覆盖请使用版本零")
			}
			newID, err := store.Insert(q.Context(), tx, "environment_catalog", store.Row{"environment_id": q.ID(), "category": r["category"], "key_name": r["key_name"], "level": "application", "app_id": app, "definition": r["definition"], "version": 0})
			if err != nil {
				return conflict("应用配置已存在，请刷新")
			}
			r["id"] = newID
			r["app_id"] = app
			r["level"] = "application"
			r["version"] = 0
			r["value_text"] = nil
			r["ciphertext"] = nil
			r["bindings"] = "[]"
		}
		if store.Int(r["version"]) != store.Int(m["base_version"]) {
			return conflict("配置版本已变化，请刷新")
		}
		previousKey := store.String(r["key_name"])
		_, rename := m["key"]
		_, explain := m["description"]
		_, classify := m["secret"]
		if rename || explain || classify {
			if err := editCustomRequestFields(q, tx, r, d, m); err != nil {
				return err
			}
		}
		// A partial update keeps what it does not mention (OLD-ENV-04): enabled and locked default to their stored values.
		enabled := store.Bool(r["enabled"])
		if v, ok := m["enabled"]; ok {
			b, isBool := v.(bool)
			if !isBool {
				return invalid("enabled 须为布尔值")
			}
			enabled = b
		}
		if r["level"] == "application" && store.Int(r["app_id"]) == 0 && enabled {
			return invalid("请选择环境内的具体应用")
		}
		value, cipher, bindings := r["value_text"], r["ciphertext"], r["bindings"]
		if raw, ok := m["bindings"]; ok {
			pins, v, c, err := s.catalogBindings(q, tx, q.ID(), d, raw)
			if err != nil {
				return err
			}
			value, cipher, bindings = v, c, store.JSON(pins)
		}
		if v, ok := m["value"]; ok {
			value = nil
			cipher = nil
			bindings = "[]"
			if v != nil {
				str, ok := v.(string)
				if !ok || len(str) > 20480 {
					return invalid("配置值无效")
				}
				if store.String(d["resource"]) != "" {
					return invalid("请选择资源")
				}
				if store.Bool(d["secret"]) {
					if str == "" || strings.Trim(str, "*") == "" {
						return invalid("请提供实际敏感值")
					}
					cipher, err = s.Box.Encrypt(str)
					if err != nil {
						return err
					}
				} else {
					value = str
				}
			}
		}
		if enabled && value == nil && cipher == nil && len(store.Array(bindings)) == 0 {
			return invalid("启用前请填写值或绑定资源")
		}
		if f, ok := delivery.StructuralFields[store.String(r["key_name"])]; ok && value != nil {
			if _, err = f.Parse(store.String(value)); err != nil {
				return invalid(err.Error())
			}
		}
		locked := store.Bool(r["locked"])
		if v, hasLocked := m["locked"]; hasLocked {
			locked = store.Bool(v)
			if locked && r["category"] == "request" {
				return invalid("申请参数不能锁定")
			}
		}
		changes := store.Row{"value_text": value, "ciphertext": cipher, "bindings": bindings, "enabled": enabled, "usage_scoped": r["usage_scoped"], "locked": enabled && locked, "version": store.Int(r["version"]) + 1, "updated_at": now()}
		if rename || explain || classify {
			changes["key_name"], changes["definition"] = r["key_name"], r["definition"]
		}
		changes["inherit_common"] = false
		err = store.Update(q.Context(), tx, "environment_catalog", store.Int(r["id"]), changes)
		if err != nil {
			return err
		}
		r["value_text"] = value
		r["ciphertext"] = cipher
		r["bindings"] = bindings
		r["enabled"] = enabled
		r["version"] = store.Int(r["version"]) + 1
		if r["category"] == "request" && store.Int(r["app_id"]) == 0 {
			if err := updateRequestFromCatalog(q.Context(), tx, q.ID(), q.User.ID(), r, previousKey); err != nil {
				return err
			}
		}
		result = publicCatalog(r)
		return nil
	})
	if e != nil {
		return nil, e
	}
	q.Audit("environment.catalog.update", result["id"])
	return result, nil
}
