package server

import (
	"context"
	"database/sql"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Common values live in the SQL seed library. Environment rows provide stable IDs for
// versions, locks, unit overrides and old links. A user-edited value stays local.
func seedCommonRenderReferences(ctx context.Context, tx *sql.Tx, env int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO environment_catalog(environment_id,category,key_name,level,definition,enabled,usage_scoped,inherit_common)
 SELECT $1,k.category,k.key_name,k.level,'{"category":"runtime","kind":"' || CASE WHEN k.sensitive THEN 'secret_env' ELSE 'env' END || '","secret":' || CASE WHEN k.sensitive THEN 'true' ELSE 'false' END || ',"groups":["' || k.seed_group || '"],"key":"' || k.key_name || '","level":"' || k.level || '"}',TRUE,TRUE,TRUE
 FROM common_render_keys k WHERE k.category='runtime' AND NOT EXISTS (SELECT 1 FROM environment_catalog c WHERE c.environment_id=$1 AND c.category=k.category AND c.key_name=k.key_name AND c.project_id=0 AND c.app_id=0)`, env)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE environment_catalog SET value_text=NULL,inherit_common=TRUE
 WHERE environment_id=$1 AND category IN ('structure','deployment') AND app_id=0 AND project_id=0 AND deleted_at IS NULL
 AND version=1 AND NOT locked AND NOT enabled AND NOT inherit_common AND ciphertext IS NULL AND bindings='[]'
 AND EXISTS (SELECT 1 FROM common_render_keys k WHERE k.key_name=environment_catalog.key_name AND k.category=environment_catalog.category AND k.level=environment_catalog.level
 AND (k.initial_value=environment_catalog.value_text OR k.initial_value IS NULL AND environment_catalog.value_text IS NULL))`, env)
	return err
}

func (s *Server) environmentRenderKeys(q *Request) (any, error) {
	if !s.envVisible(q.Context(), q.User, q.ID()) {
		return nil, missing()
	}
	rows, err := s.DB.Query(q.Context(), `SELECT k.key_name,k.category,k.value_type,k.label,k.default_value,k.preset_value,k.output_file,k.target_path,k.version,k.sensitive,c.id AS field_id,
 c.locked,c.enabled,c.inherit_common,c.value_text AS environment_value
 FROM common_render_keys k LEFT JOIN environment_catalog c ON c.environment_id=$1 AND c.app_id=0 AND c.project_id=0 AND c.level=k.level
 AND c.category=k.category AND c.key_name=k.key_name AND c.deleted_at IS NULL ORDER BY k.output_file,k.key_name`, q.ID())
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		r["inherited"] = store.Bool(r["inherit_common"]) && r["environment_value"] == nil
		delete(r, "environment_value")
	}
	return store.Row{"items": rows, "total": len(rows)}, nil
}

// commonRenderKeys is the platform library of 公共默认值 (配置模板 › 公共默认值): each key once, with its default and
// the visible environments that set their own value instead.
func (s *Server) commonRenderKeys(q *Request) (any, error) {
	rows, err := s.DB.Query(q.Context(), `SELECT key_name,category,level,value_type,label,default_value,preset_value,output_file,target_path,version,sensitive
 FROM common_render_keys ORDER BY output_file,key_name`)
	if err != nil {
		return nil, err
	}
	local, err := s.DB.Query(q.Context(), `SELECT c.key_name,c.category,c.level,c.environment_id,e.name AS environment_name,e.tier,c.value_text
 FROM environment_catalog c JOIN environments e ON e.id=c.environment_id AND e.deleted_at IS NULL
 WHERE c.app_id=0 AND c.project_id=0 AND c.deleted_at IS NULL AND NOT (c.inherit_common AND c.value_text IS NULL)
 AND EXISTS (SELECT 1 FROM common_render_keys k WHERE k.key_name=c.key_name AND k.category=c.category AND k.level=c.level)
 ORDER BY e.name,c.environment_id`)
	if err != nil {
		return nil, err
	}
	overrides, visible := map[string][]store.Row{}, map[int64]bool{}
	for _, r := range local {
		env := store.Int(r["environment_id"])
		seen, known := visible[env]
		if !known {
			seen = q.User.SeesProduction("environment", env) && s.envVisible(q.Context(), q.User, env)
			visible[env] = seen
		}
		if !seen {
			continue
		}
		id := store.String(r["category"]) + "/" + store.String(r["level"]) + "/" + store.String(r["key_name"])
		overrides[id] = append(overrides[id], store.Row{"environment_id": env, "environment_name": r["environment_name"], "value": r["value_text"]})
	}
	for _, r := range rows {
		r["field_id"], r["inherited"] = nil, false
		if o := overrides[store.String(r["category"])+"/"+store.String(r["level"])+"/"+store.String(r["key_name"])]; len(o) > 0 && !store.Bool(r["sensitive"]) {
			r["overrides"] = o
		}
	}
	return store.Row{"items": rows, "total": len(rows)}, nil
}

func (s *Server) saveCommonRenderKey(q *Request) (any, error) {
	if !q.User.Can("config.manage") {
		return nil, forbidden()
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	value, ok := m["value"].(string)
	if !ok || len(value) > 65536 {
		return nil, invalid("公共配置值无效")
	}
	key := q.R.PathValue("key")
	err = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		r, err := store.One(q.Context(), tx, "SELECT key_name,category,value_type,version,sensitive FROM common_render_keys WHERE key_name=$1 FOR UPDATE", key)
		if err != nil {
			return err
		}
		// A shared default would put a credential in plain text into every environment.
		if store.Bool(r["sensitive"]) {
			return invalid("敏感配置键不能设置公共默认值，请在各环境的敏感配置中填写")
		}
		if store.Int(r["version"]) != store.Int(m["base_version"]) {
			return conflict("公共配置已变更，请刷新后重试")
		}
		switch r["category"] {
		case "structure":
			if _, err := delivery.StructuralFields[key].Parse(value); err != nil {
				return invalid(err.Error())
			}
		case "deployment":
			for _, parameter := range delivery.Parameters {
				if parameter["key"] == key {
					if _, err := deploymentValue(parameter, value); err != nil {
						return err
					}
					break
				}
			}
		default:
			if r["value_type"] == "boolean" && value != "true" && value != "false" {
				return invalid("布尔配置须为 true 或 false")
			}
		}
		_, err = tx.ExecContext(q.Context(), "UPDATE common_render_keys SET default_value=$1,version=version+1 WHERE key_name=$2", value, key)
		return err
	})
	if err != nil {
		return nil, err
	}
	q.Audit("config.common.update", nil)
	return store.Row{"key": key}, nil
}
