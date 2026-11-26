package server

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func nestedValue(node any, parts []string) any {
	for _, part := range parts {
		switch v := node.(type) {
		case []any:
			i, e := strconv.Atoi(part)
			if e != nil || i < 0 || i >= len(v) {
				return nil
			}
			node = v[i]
		default:
			node = store.Object(node)[part]
		}
	}
	return node
}

// Older service editors submit a full specification. Only explicit differences become unit overrides.
func (s *Server) recordSpecChanges(ctx context.Context, tx *sql.Tx, svc, old, spec store.Row) error {
	rows, e := store.Query(ctx, tx, "SELECT id,key_name,category,definition,locked,enabled FROM environment_catalog WHERE environment_id=$1 AND app_id=0 AND deleted_at IS NULL AND category IN ('structure','deployment') ORDER BY id", svc["environment_id"])
	if e != nil {
		return e
	}
	for _, r := range rows {
		key := store.String(r["key_name"])
		kind := delivery.WorkloadKind(spec)
		field := delivery.StructuralFields[key]
		target := field.Path
		if r["category"] == "structure" {
			if !field.Applies(key, kind) {
				continue
			}
		} else {
			target = ""
			for _, v := range store.Strings(store.Object(r["definition"])["targets"]) {
				if strings.HasPrefix(v, "spec:") {
					target = strings.TrimPrefix(v, "spec:")
					break
				}
			}
		}
		if target == "" {
			continue
		}
		p := strings.Split(target, ".")
		before, after := nestedValue(old, p), nestedValue(spec, p)
		if store.Digest(before) == store.Digest(after) {
			continue
		}
		if store.Bool(r["locked"]) && store.Bool(r["enabled"]) {
			return conflict("环境已锁定 " + key)
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM unit_config_values WHERE service_id=$1 AND field_id=$2", svc["id"], r["id"]); e != nil {
			return e
		}
		if after == nil {
			continue
		}
		val := store.String(after)
		if r["category"] == "structure" {
			if _, e = field.Parse(val); e != nil {
				return invalid(e.Error())
			}
		} else if _, e = deploymentValue(store.Object(r["definition"]), val); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO unit_config_values(service_id,field_id,value_text,enabled) VALUES($1,$2,$3,TRUE)", svc["id"], r["id"], val); e != nil {
			return e
		}
	}
	return bumpUnit(ctx, tx, store.Int(svc["id"]))
}
func (s *Server) legacyUnitPin(q *Request, svc, m store.Row, remove bool) (any, error) {
	ctx := q.Context()
	id := store.Int(svc["id"])
	rid := store.Int(m["resource_id"])
	env := store.Int(svc["environment_id"])
	if rid < 1 {
		return nil, invalid("请选择资源")
	}
	scoped := *q
	scoped.R = q.R.Clone(ctx)
	scoped.R.SetPathValue("id", store.String(env))
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		r, e := store.One(ctx, tx, "SELECT unit_version FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
		if e != nil {
			return e
		}
		if m["base_version"] != nil && store.Int(m["base_version"]) != store.Int(r["unit_version"]) {
			return conflict("部署单元已变化")
		}
		if !remove {
			pins, e := s.validatedPins(&scoped, tx, store.Int(svc["namespace_id"]), []any{m})
			if e != nil {
				return e
			}
			p := pins[0]
			if p["alias"] != "" {
				used, e := store.Query(ctx, tx, "SELECT resource_id FROM service_resource_bindings WHERE service_id=$1 AND alias=$2 AND resource_id<>$3", id, p["alias"], rid)
				if e != nil {
					return e
				}
				if len(used) > 0 {
					return conflict("资源别名已使用")
				}
			}
			if _, e = tx.ExecContext(ctx, "DELETE FROM service_resource_bindings WHERE service_id=$1 AND resource_id=$2", id, rid); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "INSERT INTO service_resource_bindings(service_id,resource_id,alias,created_by,created_at,pinned_version,pinned_chain) VALUES($1,$2,$3,$4,CURRENT_TIMESTAMP,$5,$6)", id, rid, p["alias"], q.User.ID(), p["version"], store.JSON(p["chain"])); e != nil {
				return e
			}
		} else {
			if _, e = tx.ExecContext(ctx, "DELETE FROM service_resource_bindings WHERE service_id=$1 AND resource_id=$2", id, rid); e != nil {
				return e
			}
		}
		return bumpUnit(ctx, tx, id)
	})
	if err != nil {
		return nil, err
	}
	q.Audit("environment.unit.resources", id)
	return store.Row{"ok": true}, nil
}
