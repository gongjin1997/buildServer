package server

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"swr.local/swr-builder/internal/store"
)

func (s *Server) configGovernanceRoutes() {
	const root = "/api/environments/{id}"
	s.Handle("GET", root+"/config-deprecations", "authenticated", false, false, func(q *Request) (any, error) {
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		rows, err := s.DB.Query(q.Context(), "SELECT * FROM config_deprecations WHERE environment_id=$1 ORDER BY status,ddl_time NULLS LAST,key_name", q.ID())
		if err != nil {
			return nil, err
		}
		return page(q, rows), nil
	})
	s.Handle("POST", root+"/config-deprecations", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		if _, err := s.workspaceEnv(q); err != nil {
			return nil, err
		}
		m, err := q.Body()
		if err != nil {
			return nil, err
		}
		keyName := strings.TrimSpace(store.String(m["key_name"]))
		if !requestKey.MatchString(keyName) {
			return nil, invalid("配置键格式无效")
		}
		prompt := strings.TrimSpace(store.String(m["prompt"]))
		if len([]rune(prompt)) > 500 {
			return nil, invalid("提示信息不能超过 500 字")
		}
		status := strings.TrimSpace(store.String(m["status"]))
		if status == "" {
			status = "active"
		}
		if status != "active" && status != "resolved" && status != "disabled" {
			return nil, invalid("废弃状态仅支持 active、resolved 或 disabled")
		}
		var ddlTime any
		if raw := strings.TrimSpace(store.String(m["ddl_time"])); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return nil, invalid("截止时间须为 RFC3339 格式")
			}
			ddlTime = parsed.UTC()
		}
		var saved store.Row
		err = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			existing, err := store.Query(q.Context(), tx, "SELECT id FROM config_deprecations WHERE environment_id=$1 AND key_name=$2 FOR UPDATE", q.ID(), keyName)
			if err != nil {
				return err
			}
			var id int64
			if len(existing) > 0 {
				id = store.Int(existing[0]["id"])
				if err := store.Update(q.Context(), tx, "config_deprecations", id, store.Row{"ddl_time": ddlTime, "prompt": prompt, "status": status, "updated_at": now()}); err != nil {
					return err
				}
			} else {
				id, err = store.Insert(q.Context(), tx, "config_deprecations", store.Row{"environment_id": q.ID(), "key_name": keyName, "ddl_time": ddlTime, "prompt": prompt, "status": status, "created_by": q.User.ID(), "created_at": now(), "updated_at": now()})
				if err != nil {
					return err
				}
			}
			saved, err = store.One(q.Context(), tx, "SELECT * FROM config_deprecations WHERE id=$1", id)
			return err
		})
		if err != nil {
			return nil, err
		}
		q.Audit("environment.config_deprecation.save", saved["id"])
		return saved, nil
	})
	s.Handle("DELETE", root+"/config-deprecations/{dep}", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		if _, err := s.workspaceEnv(q); err != nil {
			return nil, err
		}
		depID := routeID(q, "dep")
		res, err := s.DB.Exec(q.Context(), "DELETE FROM config_deprecations WHERE id=$1 AND environment_id=$2", depID, q.ID())
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, missing()
		}
		q.Audit("environment.config_deprecation.delete", depID)
		return store.Row{"ok": true}, nil
	})
	s.Handle("GET", root+"/config-references", "authenticated", false, false, s.configKeyReferences)
}

func (s *Server) configKeyReferences(q *Request) (any, error) {
	if !s.envVisible(q.Context(), q.User, q.ID()) {
		return nil, missing()
	}
	key := strings.TrimSpace(q.R.URL.Query().Get("key"))
	if !requestKey.MatchString(key) {
		return nil, invalid("请提供格式有效的配置键")
	}
	ctx := q.Context()
	refs := []store.Row{}
	// LIKE only narrows the rows; a placeholder counts when ${key}, ${key:default} or $(key) names this exact key.
	escaped := escapeWorkspaceSearch.Replace(key)
	curly, paren := "%${"+escaped+"%", "%$("+escaped+")%"
	mentions := func(text string) bool {
		for _, m := range catalogReference.FindAllStringSubmatch(text, -1) {
			if m[1] == key || strings.TrimPrefix(m[1], "secret.") == key || m[2] == key {
				return true
			}
		}
		return false
	}
	// 1. Environment catalog & unit overrides (direct definition or placeholder reference)
	catRows, err := s.DB.Query(ctx, `SELECT c.id,c.key_name,c.category,c.level,c.project_id,c.app_id,c.enabled,c.value_text,a.name AS app_name
		FROM environment_catalog c LEFT JOIN apps a ON a.id=c.app_id
		WHERE c.environment_id=$1 AND c.deleted_at IS NULL AND (c.key_name=$2 OR c.value_text LIKE $3 ESCAPE '!' OR c.value_text LIKE $4 ESCAPE '!')
		ORDER BY c.id LIMIT 200`, q.ID(), key, curly, paren)
	if err != nil {
		return nil, err
	}
	for _, r := range catRows {
		kind := "definition"
		if store.String(r["key_name"]) != key {
			if !mentions(store.String(r["value_text"])) {
				continue
			}
			kind = "placeholder_ref"
		}
		refs = append(refs, store.Row{
			"source_type": "environment_catalog",
			"ref_kind":    kind,
			"id":          r["id"],
			"key_name":    r["key_name"],
			"category":    r["category"],
			"level":       r["level"],
			"project_id":  r["project_id"],
			"app_id":      r["app_id"],
			"app_name":    r["app_name"],
			"enabled":     r["enabled"],
		})
	}
	// 2. Unit overrides
	unitRows, err := s.DB.Query(ctx, `SELECT u.service_id,s.name AS unit_name,c.key_name,u.enabled,u.value_text
		FROM unit_config_values u JOIN environment_catalog c ON c.id=u.field_id JOIN services s ON s.id=u.service_id
		WHERE c.environment_id=$1 AND c.deleted_at IS NULL AND s.deleted_at IS NULL AND (c.key_name=$2 OR u.value_text LIKE $3 ESCAPE '!' OR u.value_text LIKE $4 ESCAPE '!')
		ORDER BY s.name LIMIT 200`, q.ID(), key, curly, paren)
	if err != nil {
		return nil, err
	}
	for _, r := range unitRows {
		if store.String(r["key_name"]) != key && !mentions(store.String(r["value_text"])) {
			continue
		}
		refs = append(refs, store.Row{
			"source_type": "unit_override",
			"ref_kind":    "override",
			"service_id":  r["service_id"],
			"unit_name":   r["unit_name"],
			"key_name":    r["key_name"],
			"enabled":     r["enabled"],
		})
	}
	// 3. Config artifacts attached to services in this environment
	artRows, err := s.DB.Query(ctx, `SELECT DISTINCT s.id AS service_id,s.name AS unit_name,a.id AS app_id,a.name AS app_name,ac.id AS artifact_id,ac.version,ac.manifest
		FROM services s JOIN namespaces n ON n.id=s.namespace_id JOIN apps a ON a.id=s.app_id JOIN app_config_artifacts ac ON ac.id=s.config_artifact_version_id
		WHERE n.environment_id=$1 AND s.deleted_at IS NULL AND n.deleted_at IS NULL`, q.ID())
	if err != nil {
		return nil, err
	}
	for _, r := range artRows {
		m := store.Object(r["manifest"])
		found := false
		for _, k := range append(store.Strings(m["ordinary_refs"]), store.Strings(m["sensitive_refs"])...) {
			if k == key {
				found = true
				break
			}
		}
		if found {
			refs = append(refs, store.Row{
				"source_type": "config_artifact",
				"ref_kind":    "artifact_ref",
				"service_id":  r["service_id"],
				"unit_name":   r["unit_name"],
				"app_id":      r["app_id"],
				"app_name":    r["app_name"],
				"artifact_id": r["artifact_id"],
				"version":     r["version"],
			})
		}
	}
	// 4. Workload templates referencing this parameter
	tplRows, err := s.DB.Query(ctx, `SELECT t.id,t.name,v.id AS version_id,v.number,v.definition
		FROM workload_templates t JOIN workload_template_versions v ON v.template_id=t.id AND v.number=t.version
		WHERE t.deleted_at IS NULL AND (t.environment_id IS NULL OR t.environment_id=$1) AND (v.definition LIKE $2 ESCAPE '!' OR v.definition LIKE $3 ESCAPE '!' OR v.definition LIKE $4 ESCAPE '!')`, q.ID(), curly, paren, "%${secret."+escaped+"%")
	if err != nil {
		return nil, err
	}
	for _, r := range tplRows {
		if !mentions(store.String(r["definition"])) {
			continue
		}
		refs = append(refs, store.Row{
			"source_type": "workload_template",
			"ref_kind":    "template_ref",
			"template_id": r["id"],
			"name":        r["name"],
			"version_id":  r["version_id"],
			"version":     r["number"],
		})
	}
	return store.Row{"key": key, "total": len(refs), "items": refs}, nil
}

// checkConfigDeprecations checks active deprecation rules against effective config keys.
// Expired rules (ddl_time <= now) return an error blocking deployment; future rules return warnings.
func (s *Server) checkConfigDeprecations(ctx context.Context, envID int64, config store.Row) ([]string, error) {
	if envID <= 0 {
		return nil, nil
	}
	rules, err := s.DB.Query(ctx, "SELECT key_name,ddl_time,prompt FROM config_deprecations WHERE environment_id=$1 AND status='active' ORDER BY key_name", envID)
	if err != nil || len(rules) == 0 {
		return nil, err
	}
	used := map[string]bool{}
	for _, kind := range []string{"env", "secret_env"} {
		for _, raw := range store.Array(config[kind]) {
			if k := store.String(store.Object(raw)["key"]); k != "" {
				used[k] = true
			}
		}
	}
	warnings := []string{}
	blocked := []string{}
	current := time.Now().UTC()
	for _, rule := range rules {
		key := store.String(rule["key_name"])
		if !used[key] {
			continue
		}
		prompt := strings.TrimSpace(store.String(rule["prompt"]))
		ddlStr := strings.TrimSpace(store.String(rule["ddl_time"]))
		if ddlStr != "" {
			if ddl, parseErr := time.Parse(time.RFC3339, ddlStr); parseErr == nil && !current.Before(ddl) {
				msg := fmt.Sprintf("配置项 %s 已于 %s 废弃截止", key, ddl.Format("2006-01-02"))
				if prompt != "" {
					msg += "：" + prompt
				}
				blocked = append(blocked, msg)
				continue
			}
		}
		warn := fmt.Sprintf("配置项 %s 已标记即将废弃", key)
		if ddlStr != "" {
			warn += "（截止 " + ddlStr + "）"
		}
		if prompt != "" {
			warn += "：" + prompt
		}
		warnings = append(warnings, warn)
	}
	if len(blocked) > 0 {
		return warnings, conflict(strings.Join(blocked, "；"))
	}
	return warnings, nil
}
