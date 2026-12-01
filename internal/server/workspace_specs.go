package server

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Keep SWR deployment settings that have no equivalent in the imported XAC dictionary.
func seedWorkspaceSpecs(ctx context.Context, tx *sql.Tx, env int64) error {
	existing, err := store.Query(ctx, tx, "SELECT key_name FROM environment_catalog WHERE environment_id=$1 AND category='deployment'", env)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, r := range existing {
		used[store.String(r["key_name"])] = true
	}
	for _, f := range missingWorkspaceSpecs(used) {
		key := store.String(f["key"])
		def := store.Clone(f)
		def["category"] = "deployment"
		def["key"] = key
		def["groups"] = []string{store.String(f["group"])}
		def["secret"] = false
		var value any
		if f["default"] != nil {
			value = store.String(f["default"])
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO environment_catalog(environment_id,category,key_name,level,definition,value_text,usage_scoped) VALUES($1,'deployment',$2,'default',$3,$4,TRUE)", env, key, store.JSON(def), value); err != nil {
			return err
		}
	}
	if err := seedInfrastructureParameters(ctx, tx, env); err != nil {
		return err
	}
	return seedCommonRenderReferences(ctx, tx, env)
}

// missingWorkspaceSpecs lists the deployment specifications an environment does not have yet.
func missingWorkspaceSpecs(used map[string]bool) []store.Row {
	mapped := map[string]bool{"spec:hpa.cpu_utilization": true}
	for _, f := range delivery.StructuralFields {
		mapped["spec:"+f.Path] = true
	}
	out := []store.Row{}
	for _, f := range delivery.Parameters {
		key := store.String(f["key"])
		targets := store.Strings(f["targets"])
		if len(targets) == 0 || mapped[targets[0]] || strings.HasPrefix(key, "naming.") || used[key] {
			continue
		}
		out = append(out, f)
	}
	return out
}

// ensureWorkspaceSpecs adds deployment specifications introduced by a newer release to every environment; seeding is
// idempotent, so environments that already have some specifications receive only the missing ones (OLD-ENV-14).
func (s *Server) ensureWorkspaceSpecs(ctx context.Context) error {
	rows, e := s.DB.Query(ctx, "SELECT id FROM environments e WHERE deleted_at IS NULL ORDER BY id")
	if e != nil {
		return e
	}
	for _, r := range rows {
		e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 FOR UPDATE", r["id"]); err != nil {
				return err
			}
			env := store.Int(r["id"])
			if err := seedWorkspaceSpecs(ctx, tx, env); err != nil {
				return err
			}
			return backfillSnapshotGlobals(ctx, tx, env)
		})
		if e != nil {
			return e
		}
	}
	return nil
}
func deploymentValue(d store.Row, val string) (any, error) {
	limits := store.Object(d["constraints"])
	bad := invalid(store.String(d["label"]) + " 的值无效")
	switch d["type"] {
	case "boolean":
		if val != "true" && val != "false" {
			return nil, bad
		}
		return val == "true", nil
	case "integer":
		n, e := strconv.ParseInt(val, 10, 64)
		if e != nil || limits["min"] != nil && n < store.Int(limits["min"]) || limits["max"] != nil && n > store.Int(limits["max"]) {
			return nil, bad
		}
		return n, nil
	default:
		if len(val) > 1024 {
			return nil, bad
		}
		choices := store.Strings(limits["choices"])
		if len(choices) > 0 {
			found := false
			for _, c := range choices {
				if c == val {
					found = true
				}
			}
			if !found {
				return nil, bad
			}
		}
		return val, nil
	}
}
func (s *Server) applyWorkspaceSpecs(ctx context.Context, env, sid int64, spec, profile store.Row) error {
	rows, e := s.resolvedFields(ctx, env, sid, "deployment")
	if e != nil {
		return e
	}
	for _, r := range rows {
		d := store.Object(r["definition"])
		val, e := deploymentValue(d, store.String(r["value_text"]))
		if e != nil {
			return e
		}
		for _, target := range store.Strings(d["targets"]) {
			parts := strings.SplitN(target, ":", 2)
			if len(parts) != 2 {
				return fmt.Errorf("部署字段映射缺失")
			}
			root := spec
			if parts[0] == "profile" {
				root = profile
			}
			setPath(root, strings.Split(parts[1], "."), val)
		}
	}
	return nil
}
func (s *Server) deploymentAttributes(ctx context.Context, t unitTarget) (store.Row, error) {
	attrs := store.Row{}
	rows, e := s.DB.Query(ctx, "SELECT key_name,value_text FROM environment_catalog WHERE environment_id=$1 AND app_id=$2 AND deleted_at IS NULL AND category='architecture' AND enabled=TRUE AND value_text IS NOT NULL ORDER BY id", t.Environment, t.App)
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		attrs[store.String(r["key_name"])] = r["value_text"]
	}
	if t.Service > 0 {
		r, e := s.DB.One(ctx, "SELECT unit_attributes FROM services WHERE id=$1", t.Service)
		if e != nil {
			return nil, e
		}
		for k, v := range store.Object(r["unit_attributes"]) {
			if store.String(v) != "" {
				attrs[k] = v
			}
		}
	}
	return attrs, nil
}
