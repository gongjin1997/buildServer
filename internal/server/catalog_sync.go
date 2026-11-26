package server

import (
	"context"
	"database/sql"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var sensitiveCatalogKeys = func() map[string]bool {
	// Legacy exports and imports still need each historical key's sensitivity.
	result := map[string]bool{}
	for _, catalog := range [][]store.Row{delivery.EnvironmentCatalog, delivery.RetiredEnvironmentCatalog, delivery.RetiredAnalyticsCatalog, delivery.APSeedCatalog} {
		for _, d := range catalog {
			if store.Bool(d["secret"]) {
				result[store.String(d["key"])] = true
			}
		}
	}
	return result
}()

func syncRequestDirectory(ctx context.Context, tx *sql.Tx, eid int64, entries []any, old map[string]store.Row) error {
	rows, err := store.Query(ctx, tx, "SELECT id,key_name,enabled,value_text,ciphertext,definition FROM environment_catalog WHERE environment_id=$1 AND category='request' AND app_id=0 AND deleted_at IS NULL", eid)
	if err != nil {
		return err
	}
	active := map[string]store.Row{}
	for _, v := range entries {
		r := store.Object(v)
		active[store.String(r["key"])] = r
	}
	indexed := map[string]bool{}
	for _, item := range rows {
		key := store.String(item["key_name"])
		indexed[key] = true
		r := active[key]
		if r == nil && old[key] == nil {
			continue
		}
		if r == nil {
			_, err = tx.ExecContext(ctx, "UPDATE environment_catalog SET enabled=FALSE,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$1", item["id"])
		} else {
			d := store.Object(item["definition"])
			if store.Bool(d["secret"]) && !store.Bool(r["secret"]) {
				return invalid("该申请参数属于敏感配置")
			}
			metadataChanged := store.Bool(d["secret"]) != store.Bool(r["secret"]) || store.String(d["description"]) != store.String(r["description"])
			if store.Bool(item["enabled"]) && item["value_text"] == r["value"] && item["ciphertext"] == r["ciphertext"] && !metadataChanged {
				continue
			}
			d["secret"] = store.Bool(r["secret"])
			d["description"] = store.String(r["description"])
			if store.Bool(r["secret"]) {
				d["kind"] = "secret_env"
			}
			_, err = tx.ExecContext(ctx, "UPDATE environment_catalog SET value_text=$1,ciphertext=$2,bindings='[]',enabled=TRUE,version=version+1,updated_at=CURRENT_TIMESTAMP,definition=$4 WHERE id=$3", r["value"], r["ciphertext"], item["id"], store.JSON(d))
		}
		if err != nil {
			return err
		}
	}
	for key, r := range active {
		if indexed[key] {
			continue
		}
		if err = insertRequestDefinition(ctx, tx, eid, key, r); err != nil {
			return err
		}
	}
	return nil
}
func insertRequestDefinition(ctx context.Context, tx *sql.Tx, eid int64, key string, r store.Row) error {
	d := store.Row{"category": "request", "key": key, "secret": store.Bool(r["secret"]), "description": r["description"], "groups": []string{"自定义"}}
	_, err := store.Insert(ctx, tx, "environment_catalog", store.Row{"environment_id": eid, "category": "request", "level": "global", "key_name": key, "definition": store.JSON(d), "enabled": true, "value_text": r["value"], "ciphertext": r["ciphertext"]})
	return err
}

// Older request forms wrote custom parameters only to environment_requests.
func (s *Server) completeRequestDirectory(ctx context.Context) error {
	envs, err := s.DB.Query(ctx, "SELECT r.environment_id FROM environment_requests r JOIN environments e ON e.id=r.environment_id AND e.deleted_at IS NULL WHERE r.entries<>'[]'")
	if err != nil {
		return err
	}
	for _, env := range envs {
		eid := store.Int(env["environment_id"])
		err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			if _, e := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 FOR UPDATE", eid); e != nil {
				return e
			}
			row, e := store.One(ctx, tx, "SELECT entries FROM environment_requests WHERE environment_id=$1", eid)
			if e != nil {
				return e
			}
			fields, e := store.Query(ctx, tx, "SELECT id,key_name,definition FROM environment_catalog WHERE environment_id=$1 AND category='request' AND app_id=0 AND deleted_at IS NULL", eid)
			if e != nil {
				return e
			}
			existing := map[string]store.Row{}
			for _, field := range fields {
				existing[store.String(field["key_name"])] = field
			}
			for _, raw := range store.Array(row["entries"]) {
				entry := store.Object(raw)
				key := store.String(entry["key"])
				f := existing[key]
				if f == nil {
					if e = insertRequestDefinition(ctx, tx, eid, key, entry); e != nil {
						return e
					}
					continue
				}
				d := store.Object(f["definition"])
				if store.Bool(entry["secret"]) && !store.Bool(d["secret"]) {
					d["secret"], d["kind"] = true, "secret_env"
					if _, e = tx.ExecContext(ctx, "UPDATE environment_catalog SET definition=$1,value_text=NULL,ciphertext=$2,version=version+1 WHERE id=$3", store.JSON(d), entry["ciphertext"], f["id"]); e != nil {
						return e
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
func updateRequestFromCatalog(ctx context.Context, tx *sql.Tx, env, actor int64, row store.Row, previousKey string) error {
	source, err := store.Query(ctx, tx, "SELECT entries FROM environment_requests WHERE environment_id=$1", env)
	if err != nil {
		return err
	}
	entries := []any{}
	var previous store.Row
	if len(source) > 0 {
		for _, raw := range store.Array(source[0]["entries"]) {
			r := store.Object(raw)
			if r["key"] == previousKey || r["key"] == row["key_name"] {
				previous = r
			} else {
				entries = append(entries, r)
			}
		}
	}
	if !store.Bool(row["enabled"]) && previous == nil {
		return nil
	}
	if store.Bool(row["enabled"]) {
		r := store.Row{"key": row["key_name"], "secret": store.Bool(store.Object(row["definition"])["secret"]), "description": store.String(store.Object(row["definition"])["description"])}
		if previous != nil && store.Object(row["definition"])["description"] == nil {
			r["description"] = previous["description"]
		}
		if store.Bool(r["secret"]) {
			r["ciphertext"] = row["ciphertext"]
		} else {
			r["value"] = row["value_text"]
		}
		entries = append(entries, r)
	}
	if len(source) == 0 {
		_, err = tx.ExecContext(ctx, "INSERT INTO environment_requests(environment_id,entries,version,updated_by,updated_at) VALUES($1,$2,1,$3,CURRENT_TIMESTAMP)", env, store.JSON(entries), actor)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE environment_requests SET entries=$1,version=version+1,updated_by=$2,updated_at=CURRENT_TIMESTAMP WHERE environment_id=$3", store.JSON(entries), actor, env)
	}
	return err
}
func (s *Server) ownedConfig(ctx context.Context, env int64, r store.Row) bool {
	if env == 0 {
		return true
	}
	switch r["scope_type"] {
	case "environment":
		return store.Int(r["scope_id"]) == env
	case "namespace":
		_, e := s.DB.One(ctx, "SELECT id FROM namespaces WHERE id=$1 AND environment_id=$2 AND deleted_at IS NULL", r["scope_id"], env)
		return e == nil
	case "service":
		_, e := s.DB.One(ctx, "SELECT s.id FROM services s JOIN namespaces n ON n.id=s.namespace_id AND n.deleted_at IS NULL WHERE s.id=$1 AND n.environment_id=$2 AND s.deleted_at IS NULL", r["scope_id"], env)
		return e == nil
	}
	return false
}
