package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/ccebaseline"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var fileKey = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$")

func routeID(q *Request, name string) int64 { return store.Int(q.R.PathValue(name)) }
func (s *Server) workspaceEnv(q *Request) (store.Row, error) {
	if !s.envVisible(q.Context(), q.User, q.ID()) {
		return nil, missing()
	}
	return s.get(q.Context(), "environments", q.ID())
}
func (s *Server) workspaceUnit(q *Request, id int64, edit bool) (store.Row, error) {
	r, e := s.service(q.Context(), id)
	if e != nil {
		return nil, e
	}
	if store.Int(r["environment_id"]) != q.ID() || !s.serviceAllowed(q, r, "view") {
		return nil, missing()
	}
	if edit && !s.serviceAllowed(q, r, "service.config") {
		return nil, forbidden()
	}
	if edit && store.Object(r["spec"])["mode"] == "image_only" {
		return nil, conflict("请先完成整套工作负载接管")
	}
	return r, nil
}
func fieldVersion(r store.Row, unit store.Row) any {
	var version any = r["version"]
	if store.Bool(r["uses_common"]) && store.Int(r["common_version"]) > 1 {
		version = fmt.Sprintf("%v/c%v", version, r["common_version"])
	}
	if unit == nil {
		return version
	}
	return fmt.Sprintf("%v:%v", version, unit["unit_version"])
}

// The description an administrator reads: the environment's own text, else the one seeded with the
// common key. The list, its search, and the Excel exchange all use it.
func fieldDescription(r, d store.Row) string {
	if text := strings.TrimSpace(store.String(d["description"])); text != "" {
		return text
	}
	if label := store.String(r["common_label"]); label != store.String(r["key_name"]) {
		return label
	}
	return ""
}

func fieldPublic(r, unit store.Row, t unitTarget) store.Row {
	// Keep the stored presence visible to users selecting a reference, including when it is currently unused.
	has := r["value_text"] != nil || r["ciphertext"] != nil || r["unit_value"] != nil || r["unit_cipher"] != nil
	r = projectField(r, t)
	d := store.Object(r["definition"])
	out := store.Row{"id": r["id"], "key": r["key_name"], "kind": fieldKind(d), "category": r["category"], "secret": store.Bool(d["secret"]), "support": d["support"], "groups": store.Strings(d["groups"]), "description": fieldDescription(r, d), "has_value": has, "filename": d["filename"], "mount_path": d["mount_path"], "source": r["source"], "version": r["version"], "base_version": fieldVersion(r, unit), "enabled": r["enabled"], "locked": r["locked"], "overridden": r["overridden"], "referenced": r["referenced"], "app_id": r["app_id"], "required": requiredKeys(t.Profile, t.App, "required_params")[store.String(r["key_name"])] || requiredKeys(t.Profile, t.App, "secret_refs")[store.String(r["key_name"])]}
	if !store.Bool(d["secret"]) {
		out["value"] = r["value_text"]
		// The preset value is a suggestion for an empty key. It never takes part in rendering.
		if r["common_preset"] != nil {
			out["preset_value"] = r["common_preset"]
		}
	}
	// A value taken from the cluster snapshot stays disabled until an administrator confirms it.
	out["observed"] = d["baseline_source"] != nil && !store.Bool(r["enabled"]) && has
	out["has_common"] = r["common_key"] != nil
	out["inherits_common"] = store.Bool(r["uses_common"]) && !store.Bool(r["overridden"])
	out["output_file"], out["target_path"] = r["output_file"], r["target_path"]
	if r["output_file"] == nil && d["output_file"] != nil {
		out["output_file"], out["target_path"] = d["output_file"], r["key_name"]
	}
	if r["common_type"] != nil {
		out["type"], out["label"] = r["common_type"], r["common_label"]
	}
	out["flows"] = store.Strings(d["flows"])
	if f, ok := delivery.StructuralFields[store.String(r["key_name"])]; ok {
		out["type"] = f.Type
	}
	if r["category"] == "deployment" {
		out["category"] = "structure"
		out["label"] = d["label"]
		out["type"] = d["type"]
		out["choices"] = store.Strings(store.Object(d["constraints"])["choices"])
	}
	return out
}
func (s *Server) revealSystemField(q *Request) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	fieldID := routeID(q, "field")
	sid := q.Int("unit_id")
	if sid == 0 && q.R.Body != nil {
		if m, bodyErr := q.Body(); bodyErr == nil {
			sid = store.Int(m["unit_id"])
		}
	}
	var unit store.Row
	if sid > 0 {
		var err error
		unit, err = s.workspaceUnit(q, sid, false)
		if err != nil {
			return nil, err
		}
	}
	allowed := q.User.In("environment", q.ID(), "secret.view") || (sid > 0 && unit != nil && q.User.In("namespace", store.Int(unit["namespace_id"]), "secret.view"))
	if !allowed {
		return nil, forbidden()
	}
	t, err := s.fieldTarget(q.Context(), q.ID(), sid)
	if err != nil {
		return nil, err
	}
	r, err := s.DB.One(q.Context(), fieldQuery+" AND c.id=$4", q.ID(), t.App, sid, fieldID)
	if err != nil {
		return nil, err
	}
	d := store.Object(r["definition"])
	if !store.Bool(d["secret"]) {
		return nil, invalid("仅支持查看敏感配置项明文")
	}
	if !q.User.In("environment", q.ID(), "secret.view") && !unitConsumesField(r, t, sid) {
		return nil, forbidden()
	}
	rawCipher := store.String(r["ciphertext"])
	if sid > 0 && store.String(r["unit_cipher"]) != "" {
		rawCipher = store.String(r["unit_cipher"])
	}
	if rawCipher == "" {
		return store.Row{"value": "", "has_value": false}, nil
	}
	clear, err := s.Box.Decrypt(rawCipher)
	if err != nil {
		return nil, err
	}
	q.AuditContext("environment.system_config.reveal", fieldID, store.Row{"object_name": r["key_name"], "environment_id": q.ID(), "service_id": sid})
	return store.Row{"value": clear, "has_value": true}, nil
}

// unitConsumesField 判断敏感项是否为本单元实际使用的值：本单元自有覆盖值，或按单元投影后仍启用的环境值。
// 命名空间级 secret.view 只能查看这些值，不能借任意单元读取同环境其他应用专用的口令（CFG-01）。
func unitConsumesField(r store.Row, t unitTarget, sid int64) bool {
	d := store.Object(r["definition"])
	if owner := store.Int(d["owner_unit"]); sid == 0 || owner > 0 && owner != sid {
		return false
	}
	if r["override_id"] != nil && store.String(r["unit_cipher"]) != "" {
		return true
	}
	projected := projectField(store.Clone(r), t)
	return store.Bool(projected["enabled"]) && d["support"] != "inventory"
}

// The unit list contains this unit's definitions and its explicit overrides.
// Effective configuration for rendering still includes inherited environment values.
func configRowInView(row store.Row, view string, unitID int64) bool {
	definition := store.Object(row["definition"])
	owner := store.Int(definition["owner_unit"])
	if owner != 0 && owner != unitID {
		return false
	}
	switch view {
	case "unit":
		return unitID > 0 && (owner == unitID || row["override_id"] != nil)
	case "global", "control":
		source := store.String(definition["baseline_source"])
		if row["category"] == "runtime" && source != "" && (ccebaseline.WorkloadConfigKey(store.String(row["key_name"]))) {
			return false
		}
		return owner == 0 && store.Int(row["app_id"]) == 0
	default:
		return true
	}
}

// Explicit unit configuration supersedes snapshot observations for the same key.
func appendConfigSources(rows, sources []store.Row) []store.Row {
	keys := map[string]bool{}
	for _, row := range rows {
		key := store.String(row["key"])
		if key == "" {
			key = store.String(row["key_name"])
		}
		keys[key] = true
	}
	for _, row := range sources {
		key := store.String(row["key"])
		if row["source"] == "集群快照" && keys[key] {
			continue
		}
		rows = append(rows, row)
		keys[key] = true
	}
	return rows
}

func (s *Server) systemFields(q *Request) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	view := q.R.URL.Query().Get("view")
	if view == "" {
		view = "global"
	}
	if view != "global" && view != "control" && view != "unit" && view != "sensitive" {
		return nil, invalid("配置视图无效")
	}
	sid := int64(0)
	if view == "unit" || view == "sensitive" {
		sid = q.Int("unit_id")
	}
	var unit store.Row
	var err error
	if sid != 0 {
		unit, err = s.workspaceUnit(q, sid, false)
		if err != nil {
			return nil, err
		}
	}
	if view == "unit" && sid == 0 {
		return store.Row{"items": []any{}, "total": 0}, nil
	}
	t, err := s.fieldTarget(q.Context(), q.ID(), sid)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(q.Context(), fieldQuery+" ORDER BY c.key_name,c.app_id,c.id", q.ID(), t.App, sid)
	if err != nil {
		return nil, err
	}
	out := []store.Row{}
	category := q.R.URL.Query().Get("category")
	needle := strings.ToLower(strings.TrimSpace(q.R.URL.Query().Get("q")))
	for _, r := range rows {
		d := store.Object(r["definition"])
		if !configRowInView(r, view, sid) {
			continue
		}
		if category != "" && category != r["category"] && !(category == "structure" && r["category"] == "deployment") {
			continue
		}
		if category != "request" && (r["category"] == "request" || r["category"] == "architecture") {
			continue
		}
		if category != "request" && store.Bool(d["secret"]) != (view == "sensitive") {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(store.String(r["key_name"])+" "+fieldDescription(r, d)+" "+strings.Join(store.Strings(d["groups"]), " ")), needle) {
			continue
		}
		protected := protectedRecycleField(r)
		item := fieldPublic(r, unit, t)
		if !store.Bool(item["required"]) && !protected {
			owner := store.Int(d["owner_unit"])
			// A unit's list only deletes the unit's own items; environment-wide items are deleted from the environment's list.
			allowed := owner == 0 && unit == nil && q.User.In("environment", q.ID(), "environment.config") && (!store.Bool(d["secret"]) || q.User.In("environment", q.ID(), "secret.manage"))
			if owner > 0 && unit != nil && owner == sid {
				nid := store.Int(unit["namespace_id"])
				allowed = q.User.In("namespace", nid, "service.config") && (!store.Bool(d["secret"]) || q.User.In("namespace", nid, "secret.manage"))
			}
			item["can_recycle"] = allowed
		}
		out = append(out, item)
	}
	if category == "" || category == "runtime" {
		extras, err := s.configSourceFields(q, t, unit, needle, view == "sensitive")
		if err != nil {
			return nil, err
		}
		out = appendConfigSources(out, extras)
	}
	// One key, one place (2026-12-03): a unit's list shows the unit's own values, not the live snapshot of its files
	// (集群快照, read-only, offered with snapshot=1 or when a link asks for one key); the global list shows each key
	// once, with the values projects set in this environment, and leaves keys nobody filled in out unless asked for.
	params := q.R.URL.Query()
	showSnapshot := params.Get("snapshot") == "1" || params.Get("key") != ""
	// Any search or narrowing condition (a keyword, a state, or one a link brings: key, description, group, …) looks for
	// particular keys, so it finds placeholders too.
	showUnset := params.Get("unset") == "1"
	for _, filter := range []string{"q", "state", "key", "description", "group", "flow", "kind", "category"} {
		showUnset = showUnset || strings.TrimSpace(params.Get(filter)) != ""
	}
	var projectValues map[string][]store.Row
	if sid == 0 && view != "sensitive" {
		if projectValues, err = s.projectConfigValues(q.Context(), q.ID()); err != nil {
			return nil, err
		}
	}
	snapshotCount, unsetCount := 0, 0
	filtered := out[:0]
	for _, r := range out {
		if params.Get("scope_view") == "local" && store.Bool(r["inherits_common"]) {
			continue
		}
		if values := projectValues[store.String(r["key"])]; len(values) > 0 && r["category"] == "runtime" && !store.Bool(r["read_only_source"]) {
			r["project_values"] = values
		}
		if !workspaceFilters(q, r) {
			continue
		}
		if r["source"] == "集群快照" && !showSnapshot {
			snapshotCount++
			continue
		}
		if projectValues != nil && configUnset(r) && !showUnset {
			unsetCount++
			continue
		}
		filtered = append(filtered, r)
	}
	out = filtered
	// Rows that carry a value lead: values in effect, then snapshot values awaiting confirmation,
	// then enabled keys still to be filled in. Keys stay alphabetical within each group.
	rank := func(r store.Row) int {
		switch {
		case store.Bool(r["overridden"]) || store.Bool(r["enabled"]) && store.Bool(r["has_value"]):
			return 0
		case store.Bool(r["observed"]):
			return 1
		case store.Bool(r["enabled"]):
			return 2
		}
		return 3
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	result := page(q, out)
	result["snapshot_count"], result["unset_count"] = snapshotCount, unsetCount
	return result, nil
}

// configUnset reports a global row nobody has filled in: no value of its own or from 公共默认值, no project value, not
// required, referenced, bound to a resource or read from elsewhere, and either not enabled or enabled only because it
// inherits an empty 公共默认值 (a placeholder the seed library adds to every environment). The global list leaves such
// keys out unless asked for (a search, a state or any narrowing filter, or unset=1).
func configUnset(r store.Row) bool {
	if store.Bool(r["has_value"]) || store.Bool(r["read_only_source"]) || store.Bool(r["referenced"]) || store.Bool(r["required"]) ||
		r["project_values"] != nil || len(store.Array(r["bindings"])) > 0 {
		return false
	}
	return !store.Bool(r["enabled"]) || store.Bool(r["inherits_common"])
}

// projectConfigValues lists, per key, the values projects set in an environment (项目值, e.g. a namespace's shared
// file that differs from the others); sensitive values are not exposed.
func (s *Server) projectConfigValues(ctx context.Context, env int64) (map[string][]store.Row, error) {
	rows, err := s.DB.Query(ctx, `SELECT c.key_name,c.project_id,p.name AS project_name,c.value_text,c.ciphertext,c.enabled,c.definition
		FROM environment_catalog c JOIN projects p ON p.id=c.project_id AND p.deleted_at IS NULL
		WHERE c.environment_id=$1 AND c.project_id>0 AND c.app_id=0 AND c.deleted_at IS NULL AND c.category='runtime' ORDER BY p.name,c.project_id`, env)
	if err != nil {
		return nil, err
	}
	out := map[string][]store.Row{}
	for _, r := range rows {
		secret := store.Bool(store.Object(r["definition"])["secret"])
		value := store.Row{"project_id": r["project_id"], "project_name": r["project_name"], "enabled": store.Bool(r["enabled"]),
			"has_value": r["value_text"] != nil || store.String(r["ciphertext"]) != "", "secret": secret}
		if !secret && r["value_text"] != nil {
			value["value"] = r["value_text"]
		}
		key := store.String(r["key_name"])
		out[key] = append(out[key], value)
	}
	return out, nil
}
func (s *Server) saveSystemField(q *Request) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	sid := store.Int(m["unit_id"])
	var unit store.Row
	if sid > 0 {
		unit, e = s.workspaceUnit(q, sid, true)
		if e != nil {
			return nil, e
		}
	} else if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	create := q.R.Method == http.MethodPost
	field := routeID(q, "field")
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		ctx := q.Context()
		if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		if sid > 0 {
			r, err := store.One(ctx, tx, "SELECT unit_version FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", sid)
			if err != nil {
				return err
			}
			unit["unit_version"] = r["unit_version"]
		}
		var err error
		var r store.Row
		if create {
			r, err = newInteractiveField(q, tx, unit, m)
			if err == nil && sid > 0 && store.Int(r["id"]) > 0 {
				// Adding an inherited key creates an explicit unit override. Shared metadata still belongs to the environment.
				delete(m, "description")
				delete(m, "groups")
				delete(m, "flows")
			}
		} else {
			r, err = store.One(ctx, tx, fieldQuery+" AND c.id=$4", q.ID(), store.Int(unit["app_id"]), sid, field)
		}
		if err != nil {
			return err
		}
		if !create && store.String(m["base_version"]) != store.String(fieldVersion(r, unit)) {
			return conflict("配置已变化，请刷新后重试")
		}
		if err = s.writeWorkspaceField(q, tx, unit, r, m, true); err != nil {
			return err
		}
		field = store.Int(r["id"])
		return nil
	})
	if e != nil {
		return nil, e
	}
	q.Audit("environment.field.save", field)
	return store.Row{"id": field}, nil
}

// Resolve a shared key explicitly requested in the unit's add form.
func newInteractiveField(q *Request, tx *sql.Tx, unit, m store.Row) (store.Row, error) {
	ctx, sid, key := q.Context(), store.Int(unit["id"]), strings.TrimSpace(store.String(m["key"]))
	if sid > 0 {
		// Prefer the application's matching definition over the environment default.
		candidates, err := store.Query(ctx, tx, fieldQuery+" AND c.key_name=$4 AND c.category IN ('runtime','structure','deployment') ORDER BY c.app_id DESC,c.id", q.ID(), store.Int(unit["app_id"]), sid, key)
		if err != nil {
			return nil, err
		}
		var shared store.Row
		for _, candidate := range candidates {
			def := store.Object(candidate["definition"])
			owner := store.Int(def["owner_unit"])
			if owner == sid || candidate["override_id"] != nil && owner == 0 {
				return nil, conflict("该部署单元已配置此键")
			}
			if owner != 0 || def["support"] == "inventory" || fieldKind(def) != store.String(m["kind"]) {
				continue
			}
			if shared == nil {
				shared = candidate
			}
		}
		if shared != nil {
			return shared, nil
		}
	}
	return newWorkspaceField(q, tx, unit, "runtime", m)
}

// A private unit definition and its value are created together after the same checks as an ordinary edit.
func newWorkspaceField(q *Request, tx *sql.Tx, unit store.Row, category string, m store.Row) (store.Row, error) {
	ctx := q.Context()
	sid := store.Int(unit["id"])
	k := strings.TrimSpace(store.String(m["key"]))
	kind := store.String(m["kind"])
	secret := kind == "secret_env" || kind == "secret_file"
	if !requestKey.MatchString(k) {
		return nil, invalid("配置键格式无效")
	}
	if kind != "env" && kind != "file" && !secret {
		return nil, invalid("配置类型无效")
	}
	if !secret && sensitiveCatalogKeys[k] {
		return nil, invalid("该键属于敏感配置")
	}
	if len(store.String(m["description"])) > 512 {
		return nil, invalid("描述不能超过 512 字节")
	}
	d := store.Row{"key": k, "category": category, "kind": kind, "secret": secret, "description": store.String(m["description"]), "groups": []string{"自定义"}}
	level := "default"
	categories := "('runtime','structure','deployment')"
	if category == "request" {
		categories = "('request')"
		level = "global"
		if kind != "env" && kind != "secret_env" {
			return nil, invalid("资源申请只支持文本参数")
		}
	}
	if sid > 0 {
		d["owner_unit"] = sid
		level = fmt.Sprintf("unit-%d", sid)
	}
	if kind == "file" || kind == "secret_file" {
		if !fileKey.MatchString(store.String(m["filename"])) || !validMount(store.String(m["mount_path"])) {
			return nil, invalid("请填写有效的文件名和绝对挂载路径")
		}
		d["filename"], d["mount_path"] = m["filename"], m["mount_path"]
	}
	rows, err := store.Query(ctx, tx, "SELECT definition FROM environment_catalog WHERE environment_id=$1 AND deleted_at IS NULL AND key_name=$2 AND category IN "+categories, q.ID(), k)
	if err != nil {
		return nil, err
	}

	for _, other := range rows {
		definition := store.Object(other["definition"])
		if category == "runtime" && definition["category"] == "runtime" && definition["support"] == "inventory" {
			continue
		}
		owner := store.Int(definition["owner_unit"])
		if owner == 0 || sid == 0 || owner == sid {
			return nil, conflict("该配置键已存在，请修改现有配置")
		}
	}
	return store.Row{"environment_id": q.ID(), "category": category, "key_name": k, "level": level, "definition": store.JSON(d), "usage_scoped": true}, nil
}

// writeWorkspaceField validates both file and interactive edits. Preview never creates a row or reserves an ID.
func (s *Server) writeWorkspaceField(q *Request, tx *sql.Tx, unit, r, m store.Row, apply bool) error {
	ctx := q.Context()
	sid := store.Int(unit["id"])
	field := store.Int(r["id"])
	fresh := field == 0
	var err error
	ensureField := func() error {
		if !fresh {
			return nil
		}
		insert := store.Row{}
		for _, k := range []string{"environment_id", "category", "key_name", "level", "definition", "usage_scoped"} {
			insert[k] = r[k]
		}
		field, err = store.Insert(ctx, tx, "environment_catalog", insert)
		if err == nil {
			r["id"] = field
		}
		return err
	}
	d := store.Object(r["definition"])
	secret := store.Bool(d["secret"])
	if owner := store.Int(d["owner_unit"]); owner > 0 && owner != sid {
		return missing()
	}
	newDescription, hasDescription := m["description"].(string)
	if hasDescription && len(newDescription) > 512 {
		return invalid("描述不能超过 512 字节")
	}
	if hasDescription && sid > 0 && store.Int(d["owner_unit"]) != sid {
		return invalid("共享定义的描述由环境维护")
	}
	if hasDescription {
		d["description"] = newDescription
		r["definition"] = store.JSON(d)
	}
	if r["category"] == "architecture" || (r["category"] == "request" && sid != 0) {
		return invalid("请在资源管理中维护资源关系")
	}
	if sid == 0 && store.Bool(m["inherit_common"]) {
		if r["common_key"] == nil || !q.User.In("environment", q.ID(), "environment.config") {
			return invalid("此项没有可恢复的公共默认值")
		}
		if apply {
			_, err = tx.ExecContext(ctx, "UPDATE environment_catalog SET inherit_common=TRUE,value_text=NULL,ciphertext=NULL,enabled=(category='runtime'),locked=FALSE,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$1", field)
		}
		return err
	}
	if sid > 0 && store.Bool(m["inherit"]) {
		if secret && r["unit_cipher"] != nil && !q.User.In("namespace", store.Int(unit["namespace_id"]), "secret.manage") {
			return forbidden()
		}
		if !apply {
			return nil
		}
		if secret && store.Bool(m["referenced"]) {
			// Keep (or create) the inheriting row that records the unit's reference to the sensitive value.
			if _, err = tx.ExecContext(ctx, "DELETE FROM unit_config_values WHERE service_id=$1 AND field_id=$2", sid, field); err == nil {
				_, err = tx.ExecContext(ctx, "INSERT INTO unit_config_values(service_id,field_id,value_text,ciphertext,enabled,referenced) VALUES($1,$2,NULL,NULL,TRUE,TRUE)", sid, field)
			}
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM unit_config_values WHERE service_id=$1 AND field_id=$2", sid, field)
		}
		if err != nil {
			return err
		}
		return bumpUnit(ctx, tx, sid)
	}
	if secret && (sid == 0 || m["value"] != nil || fresh) && !(q.User.In("environment", q.ID(), "secret.manage") || sid > 0 && q.User.In("namespace", store.Int(unit["namespace_id"]), "secret.manage")) {
		return forbidden()
	}
	value, cipher, enabled, ref := r["value_text"], r["ciphertext"], store.Bool(r["enabled"]), false
	if sid > 0 {
		value, cipher = r["unit_value"], r["unit_cipher"]
		enabled = true
		if r["override_id"] != nil {
			enabled = store.Bool(r["unit_enabled"])
		}
		ref = store.Bool(r["referenced"])
	}
	if v, ok := m["enabled"]; ok {
		enabled = store.Bool(v)
	} else if fresh || m["value"] != nil {
		enabled = true
	}
	if v, ok := m["referenced"]; ok {
		if !store.Bool(v) && sid > 0 {
			target, er := s.fieldTarget(store.ReadTransaction(ctx, tx), q.ID(), sid)
			if er != nil {
				return er
			}
			k := store.String(r["key_name"])
			if requiredKeys(target.Profile, target.App, "secret_refs")[k] || requiredKeys(target.Profile, target.App, "required_params")[k] {
				return conflict("应用模板要求此敏感配置")
			}
		}

		if !secret || sid == 0 {
			return invalid("只可在部署单元引用敏感项")
		}
		ref = store.Bool(v)
	}
	if v, ok := m["value"]; ok {
		str, valid := v.(string)
		if r["common_type"] == "boolean" && str != "true" && str != "false" {
			return invalid("布尔配置须为 true 或 false")
		}
		if r["category"] == "request" && len(str) > 20480 {
			return invalid("申请参数值不能超过 20 KiB")
		}
		if !valid || len(str) > 65536 {
			return invalid("配置值需要为文本且不超过 64 KiB")
		}
		if secret {
			if str == "" {
				if cipher == nil && enabled {
					return invalid("请输入实际敏感值")
				}
			} else {
				if strings.Trim(str, "*") == "" {
					return invalid("请输入实际敏感值")
				}
				cipher, err = s.Box.Encrypt(str)
				if err != nil {
					return err
				}
				if sid > 0 {
					ref = true
				}
			}
		} else {
			value = str
		}
		if r["category"] == "deployment" {
			if _, err = deploymentValue(d, str); err != nil {
				return err
			}
		}
		if f, ok := delivery.StructuralFields[store.String(r["key_name"])]; ok {
			if _, err = f.Parse(str); err != nil {
				return invalid(err.Error())
			}
		}
	}
	if r["category"] == "structure" && sid > 0 && value == nil && enabled {
		return invalid("请填写部署单元值或恢复继承")
	}
	if enabled && value == nil && cipher == nil && !(sid > 0 && secret) {
		return invalid("请先填写配置值")
	}
	if sid == 0 {
		defUpdated := false
		if v, ok := m["description"]; ok {
			if desc, ok := v.(string); ok {
				d["description"] = strings.TrimSpace(desc)
				defUpdated = true
			}
		}
		if v, ok := m["groups"]; ok {
			d["groups"] = store.Strings(v)
			defUpdated = true
		}
		if v, ok := m["flows"]; ok {
			d["flows"] = store.Strings(v)
			defUpdated = true
		}
		if defUpdated {
			r["definition"] = store.JSON(d)
		}
		if d["support"] == "inventory" && enabled {
			return invalid("该字段仅供登记")
		}
		if !apply {
			return nil
		}
		if err = ensureField(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE environment_catalog SET inherit_common=FALSE,value_text=$1,ciphertext=$2,enabled=$3,locked=FALSE,usage_scoped=TRUE,version=version+1,updated_at=CURRENT_TIMESTAMP,definition=$5 WHERE id=$4", value, cipher, enabled, field, r["definition"])
		if err == nil && r["category"] == "request" {
			r["value_text"] = value
			r["ciphertext"] = cipher
			r["enabled"] = enabled
			err = updateRequestFromCatalog(ctx, tx, q.ID(), q.User.ID(), r, store.String(r["key_name"]))
		}
		return err
	}
	if !apply {
		return nil
	}
	if err = ensureField(); err != nil {
		return err
	}
	if hasDescription && !fresh {
		if _, err = tx.ExecContext(ctx, "UPDATE environment_catalog SET definition=$1,version=version+1 WHERE id=$2", r["definition"], field); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM unit_config_values WHERE service_id=$1 AND field_id=$2", sid, field); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO unit_config_values(service_id,field_id,value_text,ciphertext,enabled,referenced) VALUES($1,$2,$3,$4,$5,$6)", sid, field, value, cipher, enabled, ref); err != nil {
		return err
	}
	return bumpUnit(ctx, tx, sid)
}
func bumpUnit(ctx context.Context, tx *sql.Tx, sid int64) error {
	_, e := tx.ExecContext(ctx, "UPDATE services SET unit_version=unit_version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$1", sid)
	return e
}
