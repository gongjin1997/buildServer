package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var configKey = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,253}$`)

func publicConfig(r store.Row) store.Row {
	out := store.Clone(r)
	entries := []any{}
	for _, v := range store.Array(out["entries"]) {
		entries = append(entries, delivery.PublicEntry(store.Object(v)))
	}
	out["entries"] = entries
	delete(out, "deleted_at")
	return out
}
func (s *Server) normalizeEntries(kind string, raw []any, previous []any, preset bool) ([]any, error) {
	if kind != "env" && kind != "secret_env" && kind != "files" && kind != "secret_files" {
		return nil, invalid("配置类型无效")
	}
	if len(raw) > 500 {
		return nil, invalid("配置条目不能超过 500 项")
	}
	old := map[string]store.Row{}
	for _, v := range previous {
		e := store.Object(v)
		old[store.String(e["key"])] = e
	}
	secret := strings.HasPrefix(kind, "secret")
	seen := map[string]bool{}
	out := []any{}
	size := 0
	for _, v := range raw {
		entry := store.Object(v)
		key := store.String(entry["key"])
		if !configKey.MatchString(key) || seen[key] {
			return nil, invalid("配置键无效或重复: " + key)
		}
		seen[key] = true
		if store.Bool(entry["locked"]) {
			return nil, invalid("应用配置使用全局/服务/默认级别，旧锁定项需明确映射后保存")
		}
		e := store.Row{"key": key, "description": store.String(entry["description"])}
		if kind == "files" || kind == "secret_files" {
			e["format"] = store.String(entry["format"])
			if e["format"] == "" {
				e["format"] = "text"
			}
		}
		if secret {
			switch {
			case preset || store.Bool(entry["placeholder"]):
				e["placeholder"] = true
			case store.Bool(entry["keep"]):
				if old[key] == nil {
					return nil, invalid("条目没有可保留的旧内容")
				}
				e = store.Clone(old[key])
				delete(e, "locked")
			case store.Int(entry["certificate_id"]) > 0:
				e["certificate_id"] = store.Int(entry["certificate_id"])
				e["certificate_version"] = store.Int(entry["certificate_version"])
				if store.Int(e["certificate_version"]) < 1 {
					return nil, invalid("必须固定证书版本")
				}
			default:
				value, ok := entry["value"].(string)
				if !ok {
					return nil, invalid("敏感项必须选择保留、替换、空值或证书引用")
				}
				encoding := store.String(entry["encoding"])
				if encoding != "" && encoding != "text" && encoding != "base64" {
					return nil, invalid("敏感内容编码无效")
				}
				n := len(value)
				if encoding == "base64" {
					b, err := base64.StdEncoding.DecodeString(value)
					if err != nil {
						return nil, invalid("敏感文件 Base64 格式错误")
					}
					n = len(b)
				}
				cipher, err := s.Box.Encrypt(value)
				if err != nil {
					return nil, err
				}
				e["ciphertext"] = cipher
				e["encoding"] = encoding
				e["size"] = n
				size += n
			}
		} else {
			value, ok := entry["value"].(string)
			if !ok {
				return nil, invalid("普通配置必须提供字符串 value")
			}
			e["value"] = value
			size += len(value)
		}
		size += len(key)
		if size > 1000*1024 {
			return nil, invalid("单个配置集不能超过 1000 KiB")
		}
		out = append(out, e)
	}
	return out, nil
}
func (s *Server) saveConfigTx(ctx context.Context, tx *sql.Tx, id, base, actor int64, fields store.Row, entries []any) (int64, error) {
	if err := lockRecycleScope(ctx, tx, store.String(fields["scope_type"]), store.Int(fields["scope_id"])); err != nil {
		return 0, err
	}
	if fields["kind"] == "env" {
		for _, raw := range entries {
			key := store.String(store.Object(raw)["key"])
			if sensitiveCatalogKeys[key] {
				return 0, invalid("配置 " + key + " 应存入敏感变量")
			}
		}
	}
	if fields["scope_type"] == "environment" && (fields["kind"] == "env" || fields["kind"] == "secret_env") {
		env := store.Int(fields["scope_id"])
		if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env); err != nil {
			return 0, err
		}
		rows, err := store.Query(ctx, tx, "SELECT entries FROM environment_requests WHERE environment_id=$1", env)
		if err != nil {
			return 0, err
		}
		if len(rows) > 0 {
			keys := map[string]bool{}
			for _, v := range store.Array(rows[0]["entries"]) {
				r := store.Object(v)
				if store.Bool(r["secret"]) == (fields["kind"] == "secret_env") {
					keys[store.String(r["key"])] = true
				}
			}
			for _, v := range entries {
				k := store.String(store.Object(v)["key"])
				if keys[k] {
					return 0, conflict("环境运行配置与申请参数重名：" + k)
				}
			}
		}
	}
	number := int64(1)
	if id > 0 {
		r, e := store.One(ctx, tx, "SELECT c.*,v.number AS version FROM config_sets c LEFT JOIN config_set_versions v ON v.id=c.current_version_id WHERE c.id=$1 AND c.deleted_at IS NULL FOR UPDATE OF c", id)
		if e != nil {
			return 0, e
		}
		if store.Int(r["version"]) != base {
			return 0, conflict("配置已更新，请加载新版本后重试")
		}
		number = base + 1
		if e = store.Update(ctx, tx, "config_sets", id, store.Row{"description": fields["description"], "level": fields["level"], "updated_at": now()}); e != nil {
			return 0, e
		}
	} else {
		fields = store.Clone(fields)
		fields["created_at"] = now()
		fields["updated_at"] = now()
		fields["created_by"] = actor
		var e error
		id, e = store.Insert(ctx, tx, "config_sets", fields)
		if e != nil {
			return 0, e
		}
	}
	for _, v := range entries {
		e := store.Object(v)
		if cert := store.Int(e["certificate_id"]); cert > 0 {
			r, err := store.One(ctx, tx, "SELECT v.id,v.size FROM certificate_versions v JOIN certificates c ON c.id=v.certificate_id WHERE c.id=$1 AND v.number=$2 AND c.deleted_at IS NULL AND (c.environment_id IS NULL OR (c.environment_id=$3 AND $4='environment') OR ($4='namespace' AND c.environment_id IN(SELECT environment_id FROM namespaces WHERE id=$3)) OR ($4='service' AND c.environment_id IN(SELECT n.environment_id FROM services s JOIN namespaces n ON n.id=s.namespace_id WHERE s.id=$3))) FOR UPDATE OF c", cert, e["certificate_version"], store.Int(fields["scope_id"]), store.String(fields["scope_type"]))
			if err != nil {
				return 0, invalid("引用的证书版本不存在")
			}
			e["certificate_version_id"] = r["id"]
			e["size"] = r["size"]
		}
	}
	versionID, e := store.Insert(ctx, tx, "config_set_versions", store.Row{"config_set_id": id, "number": number, "entries": store.JSON(entries), "checksum": store.Digest(entries), "note": "", "created_by": actor, "created_at": now()})
	if e != nil {
		return 0, e
	}
	for _, v := range entries {
		entry := store.Object(v)
		if store.Int(entry["certificate_id"]) > 0 {
			if _, e = tx.ExecContext(ctx, "INSERT INTO config_certificate_refs(config_set_version_id,certificate_id,certificate_version_id,entry_key) VALUES($1,$2,$3,$4)", versionID, entry["certificate_id"], entry["certificate_version_id"], entry["key"]); e != nil {
				return 0, e
			}
		}
	}
	if e = store.Update(ctx, tx, "config_sets", id, store.Row{"current_version_id": versionID, "updated_at": now()}); e != nil {
		return 0, e
	}
	return id, nil
}
func (s *Server) configSet(ctx context.Context, id int64) (store.Row, error) {
	return s.DB.One(ctx, "SELECT c.*,v.entries,v.number AS version,v.checksum FROM config_sets c LEFT JOIN config_set_versions v ON c.current_version_id=v.id WHERE c.id=$1 AND c.deleted_at IS NULL", id)
}

// configSetEnvironmentScope limits old config sets (joined as c, with namespaces n and services se) to those that apply
// to environment $1; platform and project sets only count until the environment has its own isolated configuration.
const configSetEnvironmentScope = " AND (c.scope_type='platform' OR (c.scope_type='environment' AND c.scope_id=$1) OR (c.scope_type='namespace' AND n.environment_id=$1 AND n.deleted_at IS NULL) OR (c.scope_type='service' AND EXISTS (SELECT 1 FROM namespaces ns WHERE ns.id=se.namespace_id AND ns.environment_id=$1 AND ns.deleted_at IS NULL AND se.deleted_at IS NULL)) OR (c.scope_type='project' AND EXISTS (SELECT 1 FROM project_namespaces pn JOIN namespaces ns ON ns.id=pn.namespace_id WHERE pn.project_id=c.scope_id AND ns.environment_id=$1 AND ns.deleted_at IS NULL)))" +
	" AND (c.scope_type NOT IN ('platform','project') OR EXISTS(SELECT 1 FROM environments x WHERE x.id=$1 AND x.isolation_status<>'ready'))"

func (s *Server) configurationRoutes() {
	s.Handle("GET", "/api/config-sets", "authenticated", false, false, func(q *Request) (any, error) {
		query := "SELECT c.*,v.entries,v.number AS version,COALESCE(p.name,e.name,n.name,se.name,'平台共享') AS scope_name FROM config_sets c LEFT JOIN config_set_versions v ON c.current_version_id=v.id LEFT JOIN projects p ON c.scope_type='project' AND p.id=c.scope_id LEFT JOIN environments e ON c.scope_type='environment' AND e.id=c.scope_id LEFT JOIN namespaces n ON c.scope_type='namespace' AND n.id=c.scope_id LEFT JOIN services se ON c.scope_type='service' AND se.id=c.scope_id WHERE c.deleted_at IS NULL"
		args := []any{}
		if env := q.Int("environment_id"); env > 0 {
			if !s.envVisible(q.Context(), q.User, env) {
				return nil, missing()
			}
			query += configSetEnvironmentScope
			args = append(args, env)
		}
		rows, e := s.DB.Query(q.Context(), query+" ORDER BY c.id DESC", args...)
		if e != nil {
			return nil, e
		}
		out := []store.Row{}
		for _, r := range rows {
			scope := store.String(r["scope_type"])
			if !s.scopeAllowed(q.Context(), q.User, scope, store.Int(r["scope_id"]), false) {
				continue
			}
			if f := q.R.URL.Query().Get("scope_type"); f != "" && (f != scope || q.Int("scope_id") > 0 && q.Int("scope_id") != store.Int(r["scope_id"])) {
				continue
			}
			if level := q.R.URL.Query().Get("level"); level != "" && store.String(r["level"]) != level {
				continue
			}
			if q.R.URL.Query().Get("sensitive") == "true" && !strings.HasPrefix(store.String(r["kind"]), "secret") {
				continue
			}
			out = append(out, publicConfig(r))
		}
		return page(q, out), nil
	})
	s.Handle("GET", "/api/config-sets/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.configSet(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.ownedConfig(q.Context(), q.Int("environment_id"), r) || !s.scopeAllowed(q.Context(), q.User, store.String(r["scope_type"]), store.Int(r["scope_id"]), false) {
			return nil, missing()
		}
		return publicConfig(r), nil
	})
	for _, method := range []string{"POST", "PUT"} {
		method := method
		path := "/api/config-sets"
		if method == "PUT" {
			path += "/{id}"
		}
		s.Handle(method, path, "authenticated", false, false, func(q *Request) (any, error) {
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			scope := store.String(m["scope_type"])
			sid := store.Int(m["scope_id"])
			kind := store.String(m["kind"])
			previous := []any{}
			name := store.String(m["name"])
			if method == "PUT" {
				old, e := s.configSet(q.Context(), q.ID())
				if e != nil {
					return nil, e
				}
				scope = store.String(old["scope_type"])
				sid = store.Int(old["scope_id"])
				kind = store.String(old["kind"])
				name = store.String(old["name"])
				previous = store.Array(old["entries"])
			}
			if !s.scopeAllowed(q.Context(), q.User, scope, sid, true) {
				return nil, forbidden()
			}
			if e := s.legacyTrackFrozen(q.Context(), scope, sid); e != nil {
				return nil, e
			}
			if name == "" {
				name = kind
			}
			if !dnsName.MatchString(name) {
				return nil, invalid("配置名称必须为 DNS 名称")
			}
			level := store.String(m["level"])
			if level == "" {
				level = "default"
				if scope == "service" {
					level = "service"
				} else if scope == "environment" {
					level = "global"
				}
			}
			if level != "default" && level != "global" && level != "service" {
				return nil, invalid("配置级别无效")
			}
			if level == "global" && scope != "environment" || level == "service" && scope != "service" || scope == "service" && level != "service" {
				return nil, invalid("全局级别只用于环境，服务级别只用于服务")
			}
			entries, e := s.normalizeEntries(kind, store.Array(m["entries"]), previous, false)
			if e != nil {
				return nil, e
			}
			if !s.ownedConfig(q.Context(), store.Int(m["environment_id"]), store.Row{"scope_type": scope, "scope_id": sid}) {
				return nil, missing()
			}
			fields := store.Row{"scope_type": scope, "scope_id": sid, "kind": kind, "name": name, "level": level, "description": store.String(m["description"])}
			id := q.ID()
			base := store.Int(m["base_version"])
			e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
				var e error
				id, e = s.saveConfigTx(q.Context(), tx, id, base, q.User.ID(), fields, entries)
				return e
			})
			if e != nil {
				return nil, e
			}
			q.Audit("config.save", id)
			r, e := s.configSet(q.Context(), id)
			return publicConfig(r), e
		})
	}
	s.Handle("DELETE", "/api/config-sets/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.configSet(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.ownedConfig(q.Context(), q.Int("environment_id"), r) || !s.scopeAllowed(q.Context(), q.User, store.String(r["scope_type"]), store.Int(r["scope_id"]), true) {
			return nil, forbidden()
		}
		return s.deleteBusinessObject(q, "config_set", q.ID())
	})
	s.Handle("GET", "/api/config-sets/{id}/versions", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.configSet(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.ownedConfig(q.Context(), q.Int("environment_id"), r) || !s.scopeAllowed(q.Context(), q.User, store.String(r["scope_type"]), store.Int(r["scope_id"]), false) {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM config_set_versions WHERE config_set_id=$1 ORDER BY number DESC", q.ID())
		if e != nil {
			return nil, e
		}
		for i, r := range rows {
			rows[i] = publicConfig(r)
		}
		return page(q, rows), nil
	})
	s.Handle("POST", "/api/config-sets/{id}/reveal", "secret.view", false, false, func(q *Request) (any, error) {
		r, e := s.configSet(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		scope := store.String(r["scope_type"])
		sid := store.Int(r["scope_id"])
		if !s.scopeAllowed(q.Context(), q.User, scope, sid, false) || !s.secretAllowed(q, scope, sid) {
			return nil, missing()
		}
		entries := []any{}
		for _, v := range store.Array(r["entries"]) {
			entry := store.Object(v)
			value, e := s.secretValue(q.Context(), entry)
			if e != nil {
				return nil, e
			}
			entries = append(entries, store.Row{"key": entry["key"], "value": value, "encoding": entry["encoding"]})
		}
		q.Audit("config.reveal", q.ID())
		return store.Row{"entries": entries}, nil
	})
	s.Handle("GET", "/api/namespaces/{id}/effective-config", "namespace.view", false, false, func(q *Request) (any, error) {
		if !q.User.In("namespace", q.ID(), "namespace.view") {
			return nil, missing()
		}
		pid, sid := q.Int("project_id"), q.Int("service_id")
		if sid > 0 {
			svc, err := s.service(q.Context(), sid)
			if err != nil || store.Int(svc["namespace_id"]) != q.ID() || !s.serviceAllowed(q, svc, "view") {
				return nil, missing()
			}
			pid = store.Int(svc["project_id"])
		} else if pid > 0 && !q.User.In("project", pid, "project.view") {
			return nil, missing()
		}
		r, e := s.effective(q.Context(), q.ID(), pid, sid, false)
		if e != nil {
			return nil, e
		}
		return delivery.PublicEffective(r), nil
	})
	s.parameterRoutes()
}
func (s *Server) secretAllowed(q *Request, scope string, id int64) bool {
	if scope != "service" {
		return q.User.In(scope, id, "secret.view")
	}
	if scope == "service" {
		r, e := s.get(q.Context(), "services", id)
		return e == nil && q.User.In("namespace", store.Int(r["namespace_id"]), "secret.view")
	}
	return false
}
func (s *Server) secretValue(ctx context.Context, e store.Row) (string, error) {
	if recipe := store.Object(e["artifact_recipe"]); len(recipe) > 0 {
		return s.materializeArtifact(ctx, recipe, store.String(e["property"]))
	}
	if ref := store.Object(e["binding_ref"]); len(ref) > 0 {
		value, err := s.Box.Decrypt(store.String(ref["ciphertext"]))
		if err != nil {
			return "", err
		}
		return s.referenceString(value, store.Object(ref["index"]), true)
	}

	if ref := store.Object(e["resource_ref"]); len(ref) > 0 {
		attrs := store.Clone(store.Object(ref["attributes"]))
		for _, key := range store.Strings(ref["secret_keys"]) {
			value, err := s.Box.Decrypt(store.String(attrs[key]))
			if err != nil {
				return "", err
			}
			attrs[key] = value
		}
		return templateValue(attrs, store.String(ref["template"])), nil
	}
	if store.Bool(e["placeholder"]) {
		return "", invalid("敏感配置尚未补充: " + store.String(e["key"]))
	}
	if id := store.Int(e["certificate_version_id"]); id > 0 {
		r, err := s.DB.One(ctx, "SELECT ciphertext FROM certificate_versions WHERE id=$1", id)
		if err != nil {
			return "", err
		}
		return s.Box.Decrypt(store.String(r["ciphertext"]))
	}
	return s.Box.Decrypt(store.String(e["ciphertext"]))
}
func (s *Server) effective(ctx context.Context, nid, pid, sid int64, legacy bool) (store.Row, error) {
	sets, e := s.scopedSets(ctx, nid, pid, sid)
	if e != nil {
		return nil, e
	}
	if sid > 0 || ctx.Value(unitTargetKey{}) != nil {
		layers, err := s.resourceLayers(ctx, sid, nil)
		if err != nil {
			return nil, err
		}
		sets = append(sets, layers...)
	}
	r, e := delivery.Resolve(sets, legacy)
	if e != nil {
		return nil, invalid(e.Error())
	}
	if sid > 0 || ctx.Value(unitTargetKey{}) != nil {
		if e = s.resolveReferences(ctx, sid, nil, r); e != nil {
			return nil, e
		}
	}
	return r, nil
}

func (s *Server) boundResourceInputs(ctx context.Context, sid int64) ([]delivery.BoundResourceInput, error) {
	pins, err := s.serviceBindingPins(ctx, sid)
	if err != nil || len(pins) == 0 {
		return nil, err
	}
	out := make([]delivery.BoundResourceInput, 0, len(pins))
	for idx, pin := range pins {
		versions := map[int64]int64{store.Int(pin["resource_id"]): store.Int(pin["version"])}
		for _, raw := range store.Array(pin["chain"]) {
			c := store.Object(raw)
			versions[store.Int(c["resource_id"])] = store.Int(c["version"])
		}
		seen := map[int64]bool{}
		merged := store.Row{}
		queue := []int64{store.Int(pin["resource_id"])}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			query := "SELECT r.*,v.attributes FROM resources r JOIN resource_versions v ON v.resource_id=r.id WHERE r.id=$1"
			args := []any{id}
			if versions[id] > 0 {
				query += " AND v.number=$2"
				args = append(args, versions[id])
			} else {
				query += " AND v.id=r.current_version_id"
			}
			r, err := s.DB.One(ctx, query, args...)
			if errors.Is(err, sql.ErrNoRows) {
				continue // A removed ancestor contributes nothing; its absence is reported by the binding checks.
			}
			if err != nil {
				return nil, err
			}
			kind := store.String(r["type"])
			defs := store.Object(delivery.ResourceTypes[kind]["attributes"])
			for key, value := range store.Object(r["attributes"]) {
				if kind == "gauss_cluster" && (key == "user" || key == "password" || key == "dba_user" || key == "dba_password") {
					continue
				}
				if _, ok := merged[key]; !ok {
					merged[key] = store.Row{"value": value, "secret": store.Bool(store.Object(defs[key])["secret"])}
				}
			}
			if pid := store.Int(r["parent_id"]); pid > 0 && !seen[pid] {
				queue = append(queue, pid)
			}
			if deps, depErr := s.DB.Query(ctx, "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1 ORDER BY dependency_id", id); depErr == nil {
				for _, dep := range deps {
					if did := store.Int(dep["dependency_id"]); did > 0 && !seen[did] {
						queue = append(queue, did)
					}
				}
			}
		}
		ancestors := []int64{}
		for id := range seen {
			if id != store.Int(pin["resource_id"]) {
				ancestors = append(ancestors, id)
			}
		}
		// A database user's password may live in the sensitive configuration as gauss_password_<user>, as on the
		// reference platform, instead of on the user resource.
		if user := strings.TrimSpace(store.String(store.Object(merged["user"])["value"])); user != "" && sid > 0 && store.String(store.Object(merged["password"])["value"]) == "" &&
			strings.HasPrefix(store.String(pin["type"]), "gauss_") {
			cipher, err := s.gaussPasswordCipher(ctx, sid, user)
			if err != nil {
				return nil, err
			}
			if cipher != "" {
				merged["password"] = store.Row{"value": cipher, "secret": true}
			}
		}
		out = append(out, delivery.BoundResourceInput{
			ID:        store.Int(pin["resource_id"]),
			Type:      store.String(pin["type"]),
			Name:      store.String(pin["name"]),
			Alias:     store.String(pin["alias"]),
			Order:     idx,
			Attrs:     merged,
			Ancestors: ancestors,
		})
	}
	return out, nil
}

// gaussPasswordCipher reads the encrypted value of the sensitive configuration gauss_password_<user> that applies to a
// unit: the unit's own value, else its application's, its project's, then the environment's.
func (s *Server) gaussPasswordCipher(ctx context.Context, sid int64, user string) (string, error) {
	rows, err := s.DB.Query(ctx, `SELECT c.ciphertext,c.project_id,c.app_id,u.ciphertext AS unit_cipher FROM services s
 JOIN namespaces n ON n.id=s.namespace_id JOIN environment_catalog c ON c.environment_id=n.environment_id
 LEFT JOIN unit_config_values u ON u.field_id=c.id AND u.service_id=s.id
 WHERE s.id=$1 AND c.key_name=$2 AND c.deleted_at IS NULL AND (c.project_id=0 OR c.project_id=s.project_id) AND (c.app_id=0 OR c.app_id=s.app_id)`, sid, "gauss_password_"+user)
	if err != nil {
		return "", err
	}
	best, rank := "", -1
	for _, r := range rows {
		cipher, level := store.String(r["unit_cipher"]), 3
		if cipher == "" {
			cipher, level = store.String(r["ciphertext"]), 0
			if store.Int(r["app_id"]) > 0 {
				level = 2
			} else if store.Int(r["project_id"]) > 0 {
				level = 1
			}
		}
		if cipher != "" && level > rank {
			best, rank = cipher, level
		}
	}
	return best, nil
}

func (s *Server) migrationReport(ctx context.Context, id int64) (store.Row, error) {
	services, e := s.DB.Query(ctx, "SELECT se.* FROM services se JOIN namespaces n ON se.namespace_id=n.id WHERE n.environment_id=$1 AND se.deleted_at IS NULL AND n.deleted_at IS NULL", id)
	if e != nil {
		return nil, e
	}
	changes := []any{}
	locks := []any{}
	pins := []any{}
	for _, svc := range services {
		sets, e := s.scopedSets(ctx, store.Int(svc["namespace_id"]), store.Int(svc["project_id"]), store.Int(svc["id"]))
		if e != nil {
			return nil, e
		}
		for _, set := range sets {
			pins = append(pins, store.Row{"id": set["id"], "version": set["version"]})
			for _, v := range store.Array(set["entries"]) {
				entry := store.Object(v)
				if store.Bool(entry["locked"]) {
					locks = append(locks, store.Row{"config_set_id": set["id"], "key": entry["key"], "scope_type": set["scope_type"]})
				}
			}
		}
		before, e := delivery.Resolve(sets, true)
		if e != nil {
			return nil, invalid(e.Error())
		}
		after, e := delivery.Resolve(sets, false)
		if e != nil {
			return nil, invalid(e.Error())
		}
		if store.Digest(before) != store.Digest(after) {
			changes = append(changes, store.Row{"service_id": svc["id"], "service_name": svc["name"], "before": migrationOrigins(before), "after": migrationOrigins(after)})
		}
	}
	body := store.Row{"environment_id": id, "changes": changes, "unresolved_locks": locks, "versions": pins}
	body["checksum"] = store.Digest(body)
	return body, nil
}
func migrationOrigins(r store.Row) store.Row {
	out := store.Row{}
	for _, kind := range []string{"env", "secret_env", "files"} {
		a := []any{}
		for _, raw := range store.Array(r[kind]) {
			e := store.Object(raw)
			a = append(a, store.Row{"key": e["key"], "name": e["name"], "origin": e["origin"]})
		}
		out[kind] = a
	}
	return out
}
func (s *Server) migrationRoutes() {
	s.Handle("GET", "/api/environments/{id}/migration-review", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		return s.migrationReport(q.Context(), q.ID())
	})
	s.Handle("POST", "/api/environments/{id}/migration-review/confirm", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		r, e := s.migrationReport(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if store.String(m["checksum"]) != store.String(r["checksum"]) {
			return nil, conflict("迁移分析已过期，请重新分析")
		}
		if len(store.Array(r["unresolved_locks"])) > 0 {
			return nil, conflict("请先明确映射旧锁定配置，不能自动扩大其作用域")
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if _, e := store.Insert(q.Context(), tx, "migration_reviews", store.Row{"environment_id": q.ID(), "report": store.JSON(r), "checksum": r["checksum"], "confirmed_by": q.User.ID(), "confirmed_at": now(), "created_at": now()}); e != nil {
				return e
			}
			return store.Update(q.Context(), tx, "environments", q.ID(), store.Row{"config_policy": delivery.ConfigPolicy, "updated_at": now()})
		})
		if e != nil {
			return nil, e
		}
		q.Audit("migration.confirm", q.ID())
		return store.Row{"ok": true}, nil
	})
}

func (s *Server) parameterRoutes() {
	s.Handle("GET", "/api/parameters/catalog", "authenticated", false, false, func(q *Request) (any, error) { return store.Row{"items": delivery.Parameters, "version": 1}, nil })
	s.Handle("GET", "/api/parameters", "authenticated", false, false, func(q *Request) (any, error) {
		scope := q.R.URL.Query().Get("scope_type")
		sid := q.Int("scope_id")
		if !s.scopeAllowed(q.Context(), q.User, scope, sid, false) {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM parameter_sets WHERE scope_type=$1 AND scope_id=$2 AND deleted_at IS NULL", scope, sid)
		if e != nil {
			return nil, e
		}
		if len(rows) == 0 {
			return store.Row{"scope_type": scope, "scope_id": sid, "version": 0, "entries": []any{}, "inherit_enabled": false}, nil
		}
		r := rows[0]
		r["entries"] = store.Array(r["entries"])
		return r, nil
	})
	s.Handle("PUT", "/api/parameters", "authenticated", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		scope := store.String(m["scope_type"])
		sid := store.Int(m["scope_id"])
		if !s.scopeAllowed(q.Context(), q.User, scope, sid, true) {
			return nil, forbidden()
		}
		if e := s.legacyTrackFrozen(q.Context(), scope, sid); e != nil {
			return nil, e
		}
		entries := store.Array(m["entries"])
		index := map[string]store.Row{}
		for _, p := range delivery.Parameters {
			index[store.String(p["key"])] = p
		}
		seen := map[string]bool{}
		for _, v := range entries {
			entry := store.Object(v)
			key := store.String(entry["key"])
			field, ok := index[key]
			if !ok || seen[key] {
				return nil, invalid("未知或重复的结构参数: " + key)
			}
			seen[key] = true
			// Parameters have no lock (2026-12-03): a lower scope can always override.
			delete(entry, "locked")
			kind := store.String(field["type"])
			value := entry["value"]
			if kind == "boolean" {
				if _, ok := value.(bool); !ok {
					return nil, invalid(key + " 必须是布尔值")
				}
			}
			if kind == "integer" {
				// Only a whole JSON number is an integer; "abc" or 1.5 must not be coerced by store.Int.
				n, whole := jsonInteger(value)
				if !whole {
					return nil, invalid(key + " 必须是整数")
				}
				entry["value"] = n
				limits := store.Object(field["constraints"])
				if limits["min"] != nil && n < store.Int(limits["min"]) || limits["max"] != nil && n > store.Int(limits["max"]) {
					return nil, invalid(key + " 超出范围")
				}
			}
			limits := store.Object(field["constraints"])
			if choices := store.Strings(limits["choices"]); len(choices) > 0 {
				if !slices.Contains(choices, store.String(value)) {
					return nil, invalid(key + " 不在允许的取值范围内")
				}
			}
			if maxLen := store.Int(limits["max_length"]); maxLen > 0 && int64(len(store.String(value))) > maxLen {
				return nil, invalid(key + " 超过最大长度限制")
			}
		}
		var result store.Row
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if err := lockRecycleScope(q.Context(), tx, scope, sid); err != nil {
				return err
			}
			if _, e := tx.ExecContext(q.Context(), "LOCK TABLE parameter_sets IN EXCLUSIVE MODE"); e != nil {
				return e
			}
			rows, e := store.Query(q.Context(), tx, "SELECT * FROM parameter_sets WHERE scope_type=$1 AND scope_id=$2 AND deleted_at IS NULL", scope, sid)
			if e != nil {
				return e
			}
			id, version := int64(0), int64(0)
			if len(rows) > 0 {
				id = store.Int(rows[0]["id"])
				version = store.Int(rows[0]["version"])
			}
			if store.Int(m["base_version"]) != version {
				return conflict("参数版本已变化")
			}
			fields := store.Row{"scope_type": scope, "scope_id": sid, "entries": store.JSON(entries), "version": version + 1, "inherit_enabled": store.Bool(m["inherit_enabled"]), "updated_by": q.User.ID(), "updated_at": now(), "deleted_at": nil}
			if id == 0 {
				id, e = store.Insert(q.Context(), tx, "parameter_sets", fields)
			} else {
				e = store.Update(q.Context(), tx, "parameter_sets", id, fields)
			}
			if e != nil {
				return e
			}
			_, e = store.Insert(q.Context(), tx, "parameter_versions", store.Row{"set_id": id, "number": version + 1, "entries": fields["entries"], "inherit_enabled": fields["inherit_enabled"], "created_by": q.User.ID(), "created_at": now()})
			result = store.Row{"id": id, "version": version + 1}
			return e
		})
		if e != nil {
			return nil, e
		}
		q.Audit("parameters.save", scope+fmt.Sprint(sid))
		return result, nil
	})
	s.Handle("DELETE", "/api/parameters/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		return s.deleteBusinessObject(q, "parameters", q.ID())
	})
}

// legacyTrackFrozen refuses legacy config-set and structural-parameter writes aimed at an environment unit: units
// take their configuration from the environment catalog only (D-07), so such a write would have no effect. Wider
// scopes stay writable for presets and for services not yet converted to units.
func (s *Server) legacyTrackFrozen(ctx context.Context, scope string, id int64) error {
	if scope != "service" {
		return nil
	}
	r, err := s.DB.One(ctx, "SELECT environment_bound FROM services WHERE id=$1", id)
	if err == nil && store.Bool(r["environment_bound"]) {
		return conflict("部署单元的配置在环境配置中维护（单元配置），旧配置集与结构参数对部署单元不生效")
	}
	return nil
}

// jsonInteger reports a JSON value that is a whole number (json.Number or float64 without a fraction).
func jsonInteger(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case float64:
		if n == float64(int64(n)) {
			return int64(n), true
		}
	case int:
		return int64(n), true
	case int64:
		return n, true
	}
	return 0, false
}
