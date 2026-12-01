package server

import (
	"context"
	"database/sql"
	"swr.local/swr-builder/internal/store"
)

func presetSetKey(raw store.Row) (string, string, string) {
	level := store.String(raw["level"])
	if level == "" {
		level = "default"
	}
	name := store.String(raw["name"])
	if name == "" {
		name = store.String(raw["kind"])
	}
	return level, name, level + "/" + name
}
func entriesByKey(raw []any) map[string]store.Row {
	out := map[string]store.Row{}
	for _, v := range raw {
		r := store.Object(v)
		out[store.String(r["key"])] = r
	}
	return out
}

// Only update a value when the environment still matches its previously applied template.
// Removed template fields and local overrides stay with the environment.
func (s *Server) presetUpgrade(ctx context.Context, tx *sql.Tx, env, id, version, actor int64, checksum string) (store.Row, error) {
	er, e := store.One(ctx, tx, "SELECT id,preset_id,preset_version,required_resources FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env)
	if e != nil {
		return nil, e
	}
	p, e := store.One(ctx, tx, "SELECT * FROM environment_presets WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
	if e != nil {
		return nil, e
	}
	if store.Int(p["version"]) != version {
		return nil, conflict("预置已更新，请重新预览")
	}
	old := map[string]map[string]store.Row{}
	if store.Int(er["preset_id"]) == id && store.Int(er["preset_version"]) > 0 {
		previous, e := store.Query(ctx, tx, "SELECT snapshot FROM preset_versions WHERE preset_id=$1 AND number=$2", id, er["preset_version"])
		if e != nil {
			return nil, e
		}
		if len(previous) > 0 {
			for _, v := range store.Array(store.Object(previous[0]["snapshot"])["default_config_sets"]) {
				d := store.Object(v)
				_, _, key := presetSetKey(d)
				es, err := s.normalizeEntries(store.String(d["kind"]), store.Array(d["entries"]), nil, true)
				if err != nil {
					return nil, err
				}
				old[key] = entriesByKey(es)
			}
		}
	}
	type change struct {
		ID, Version int64
		Fields      store.Row
		Entries     []any
	}
	var writes []change
	changes := []store.Row{}
	versions := store.Row{}
	for _, raw := range store.Array(p["default_config_sets"]) {
		d := store.Object(raw)
		level, name, key := presetSetKey(d)
		kind := store.String(d["kind"])
		if level != "default" && level != "global" {
			return nil, invalid("预置配置级别无效")
		}
		next, err := s.normalizeEntries(kind, store.Array(d["entries"]), nil, true)
		if err != nil {
			return nil, err
		}
		rows, e := store.Query(ctx, tx, configLayersSQL+" AND c.scope_type='environment' AND c.scope_id=$1 AND c.level=$2 AND c.name=$3 FOR UPDATE OF c", env, level, name)
		if e != nil {
			return nil, e
		}
		w := change{Fields: store.Row{"scope_type": "environment", "scope_id": env, "level": level, "kind": kind, "name": name, "description": store.String(d["description"])}}
		if len(rows) > 0 {
			r := rows[0]
			versions[key] = r["version"]
			if r["kind"] != kind {
				changes = append(changes, store.Row{"set": name, "action": "保留本地不同类型配置"})
				continue
			}
			w.ID = store.Int(r["id"])
			w.Version = store.Int(r["version"])
			w.Entries = store.Array(r["entries"])
			w.Fields["description"] = r["description"]
		}
		byKey := entriesByKey(w.Entries)
		index := map[string]int{}
		for i, v := range w.Entries {
			index[store.String(store.Object(v)["key"])] = i
		}
		dirty := w.ID == 0
		for _, v := range next {
			entry := store.Object(v)
			k := store.String(entry["key"])
			local := byKey[k]
			last := old[key][k]
			action := ""
			switch {
			case local == nil && last == nil:
				w.Entries = append(w.Entries, entry)
				action = "新增"
				dirty = true
			case local == nil:
				action = "保留本地删除"
			case store.Digest(local) == store.Digest(entry):
				continue
			case last != nil && store.Digest(local) == store.Digest(last):
				w.Entries[index[k]] = entry
				action = "更新"
				dirty = true
			default:
				action = "保留本地值"
			}
			changes = append(changes, store.Row{"set": name, "key": k, "action": action})
		}
		if dirty {
			writes = append(writes, w)
		}
	}
	result := store.Row{"from": er["preset_version"], "to": version, "changes": changes, "required_resources": presetWithLocalSlots(p["required_resources"], er["required_resources"]), "previous_resources": store.Array(er["required_resources"])}
	result["checksum"] = store.Digest([]any{env, id, result, versions, p["profile_template"]})
	if checksum == "" {
		return result, nil
	}
	if checksum != result["checksum"] {
		return nil, conflict("预览后环境配置已变化，请重新核对")
	}
	for _, w := range writes {
		if _, e = s.saveConfigTx(ctx, tx, w.ID, w.Version, actor, w.Fields, w.Entries); e != nil {
			return nil, e
		}
	}
	e = store.Update(ctx, tx, "environments", env, store.Row{"preset_id": id, "preset_version": version, "required_resources": store.JSON(result["required_resources"]), "updated_at": now(), "updated_by": actor})
	if e == nil {
		e = seedResourceSlots(ctx, tx, env)
	}
	return result, e
}
func (s *Server) presetPreviewRoutes() {
	s.Handle("POST", "/api/environments/{id}/apply-preset/preview", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		var r store.Row
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			var err error
			r, err = s.presetUpgrade(q.Context(), tx, q.ID(), store.Int(m["preset_id"]), store.Int(m["preset_version"]), q.User.ID(), "")
			return err
		})
		return r, e
	})
}
