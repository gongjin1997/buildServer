package server

import (
	"context"
	"database/sql"
	"fmt"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func definitionKey(category, key, level any) string {
	return fmt.Sprint(category, "/", key, "/", level)
}
func catalogDiff(ctx context.Context, db store.Queryer, env store.Row) (store.Row, error) {
	rows, e := store.Query(ctx, db, "SELECT category,key_name,level,definition FROM environment_catalog WHERE environment_id=$1 AND app_id=0", env["id"])
	if e != nil {
		return nil, e
	}
	existing := map[string]string{}
	for _, r := range rows {
		existing[definitionKey(r["category"], r["key_name"], r["level"])] = store.Digest(store.Object(r["definition"]))
	}
	add, update := []string{}, []string{}
	for _, d := range delivery.EnvironmentCatalog {
		k := definitionKey(d["category"], d["key"], d["level"])
		prev, ok := existing[k]
		if !ok {
			add = append(add, k)
		} else if prev != store.Digest(d) {
			update = append(update, k)
		}
	}
	// Deployment specifications seeded from parameters.json are part of the upgrade too.
	deployed := map[string]bool{}
	for _, r := range rows {
		if r["category"] == "deployment" {
			deployed[store.String(r["key_name"])] = true
		}
	}
	for _, f := range missingWorkspaceSpecs(deployed) {
		add = append(add, "deployment/"+store.String(f["key"]))
	}
	result := store.Row{"from": env["catalog_version"], "to": delivery.CatalogVersion, "added": add, "updated": update}
	result["checksum"] = store.Digest(result)
	return result, nil
}
func (s *Server) environmentGovernanceRoutes() {
	path := "/api/environments/{id}/catalog-upgrade"
	s.Handle("GET", path, "authenticated", false, false, func(q *Request) (any, error) {
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		env, e := s.get(q.Context(), "environments", q.ID())
		if e != nil {
			return nil, e
		}
		return catalogDiff(q.Context(), s.DB.SQL, env)
	})
	s.Handle("POST", path, "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			env, e := store.One(q.Context(), tx, "SELECT * FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
			if e != nil {
				return e
			}
			diff, e := catalogDiff(q.Context(), tx, env)
			if e != nil {
				return e
			}
			if diff["checksum"] != m["checksum"] {
				return conflict("目录已有变化，请重新预览")
			}
			changed := map[string]bool{}
			for _, k := range diff["updated"].([]string) {
				changed[k] = true
			}
			for _, d := range delivery.EnvironmentCatalog {
				if changed[definitionKey(d["category"], d["key"], d["level"])] {
					if _, e = tx.ExecContext(q.Context(), "UPDATE environment_catalog SET definition=$1,version=version+1 WHERE environment_id=$2 AND category=$3 AND key_name=$4 AND level=$5 AND deleted_at IS NULL", store.JSON(d), q.ID(), d["category"], d["key"], d["level"]); e != nil {
						return e
					}
				}
			}
			return seedCatalog(q.Context(), tx, env)
		})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.catalog.upgrade", q.ID())
		return store.Row{"version": delivery.CatalogVersion}, nil
	})
	s.Handle("POST", "/api/environments/{id}/isolation/retry", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		if e := s.isolateOne(q.Context(), q.ID()); e != nil {
			return nil, e
		}
		q.Audit("environment.isolation.retry", q.ID())
		env, e := s.get(q.Context(), "environments", q.ID())
		if e != nil {
			return nil, e
		}
		return s.environmentView(q, env)
	})
	s.Handle("GET", "/api/environments/{id}/inherited-copies", "authenticated", false, false, func(q *Request) (any, error) {
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		if _, e := s.get(q.Context(), "environments", q.ID()); e != nil {
			return nil, e
		}
		rows, e := s.DB.Query(q.Context(), "SELECT family,source_id,project_id,payload FROM environment_inherited WHERE environment_id=$1 ORDER BY family,source_id", q.ID())
		if e != nil {
			return nil, e
		}
		out := []store.Row{}
		for _, r := range rows {
			pid := store.Int(r["project_id"])
			if pid > 0 && !q.User.In("project", pid, "project.view") {
				continue
			}
			v := store.Object(r["payload"])
			if v["kind"] == "env" {
				safe := []any{}
				for _, raw := range store.Array(v["entries"]) {
					entry := store.Object(raw)
					if sensitiveCatalogKeys[store.String(entry["key"])] {
						delete(entry, "value")
						entry["placeholder"] = true
					}
					safe = append(safe, entry)
				}
				v["entries"] = safe
			}
			v = publicConfig(v)
			out = append(out, store.Row{"id": fmt.Sprint(r["family"], "-", r["source_id"]), "family": r["family"], "project_id": pid, "source_id": r["source_id"], "name": v["name"], "version": v["version"], "entries": v["entries"]})
		}
		return page(q, out), nil
	})
}
