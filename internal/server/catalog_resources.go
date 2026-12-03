package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Service bindings take precedence over a matching application architecture binding.
func (s *Server) serviceBindingPins(ctx context.Context, sid int64) ([]store.Row, error) {
	var rows, bindings []store.Row
	var e error
	t, draft := ctx.Value(unitTargetKey{}).(unitTarget)
	if draft && t.Service == sid && t.Pins != nil {
		rows = make([]store.Row, 0, len(t.Pins))
		for _, pin := range t.Pins {
			rows = append(rows, store.Clone(pin))
		}
	} else {
		// A binding names the resource; version is its current revision (it keys check results only).
		rows, e = s.DB.Query(ctx, `SELECT b.resource_id,b.alias,b.resource_order,r.type,r.name,v.number AS version FROM service_resource_bindings b JOIN resources r ON r.id=b.resource_id JOIN resource_versions v ON v.id=r.current_version_id WHERE b.service_id=$1 AND r.deleted_at IS NULL ORDER BY b.resource_type,b.resource_order,b.resource_id`, sid)
		if e != nil {
			return nil, e
		}
	}
	if draft && t.Service == sid {
		bindings, e = s.DB.Query(ctx, "SELECT bindings,$3::bigint AS target_namespace FROM environment_catalog WHERE environment_id=$1 AND app_id=$2 AND deleted_at IS NULL AND enabled=TRUE AND category='architecture' ORDER BY id", t.Environment, t.App, t.Namespace)
	} else {
		bindings, e = s.DB.Query(ctx, `SELECT cat.bindings,n.id AS target_namespace FROM environment_catalog cat JOIN services se ON cat.app_id=se.app_id JOIN namespaces n ON n.id=se.namespace_id AND n.environment_id=cat.environment_id WHERE se.id=$1 AND se.deleted_at IS NULL AND n.deleted_at IS NULL AND cat.deleted_at IS NULL AND cat.enabled=TRUE AND cat.category='architecture' ORDER BY cat.id`, sid)
	}
	if e != nil {
		return nil, e
	}
	used := map[int64]bool{}
	for _, r := range rows {
		used[store.Int(r["resource_id"])] = true
	}
	for _, item := range bindings {
		for _, raw := range store.Array(item["bindings"]) {
			b := store.Object(raw)
			id := store.Int(b["id"])
			kind := store.String(b["type"])
			if _, registered := delivery.ResourceTypes[kind]; !registered || used[id] {
				continue
			}
			// Application bindings are shared across instances. A namespace resource belongs only to workloads in
			// its own namespace. The binding names the resource; its scope, name and revision are read live.
			r, err := s.DB.One(ctx, "SELECT r.name,r.scope_type,r.scope_id,v.number AS version FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.deleted_at IS NULL", id)
			if errors.Is(err, sql.ErrNoRows) {
				continue // A removed resource contributes nothing; the unit's checks report the gap.
			}
			if err != nil {
				return nil, err
			}
			if r["scope_type"] == "namespace" && store.Int(r["scope_id"]) != store.Int(item["target_namespace"]) {
				continue
			}
			used[id] = true
			rows = append(rows, store.Row{"resource_id": id, "alias": b["alias"], "type": kind, "name": r["name"], "resource_order": len(rows), "version": r["version"], "architecture": true})
		}
	}
	return rows, nil
}
func catalogAlias(kind string, id int64) string { return strings.ToUpper(kind) + "_" + fmt.Sprint(id) }
func catalogChain(ctx context.Context, db store.Queryer, r store.Row, env int64) ([]any, error) {
	chain := []any{}
	rootID := store.Int(r["id"])
	seen := map[int64]bool{rootID: true}
	type node struct {
		id  int64
		row store.Row
	}
	queue := []node{{id: rootID, row: r}}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		nextIDs := []int64{}
		if pid := store.Int(curr.row["parent_id"]); pid > 0 {
			nextIDs = append(nextIDs, pid)
		}
		deps, err := store.Query(ctx, db, "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1 ORDER BY dependency_id", curr.id)
		if err != nil {
			return nil, err
		}
		for _, dep := range deps {
			if did := store.Int(dep["dependency_id"]); did > 0 {
				nextIDs = append(nextIDs, did)
			}
		}
		for _, nid := range nextIDs {
			if nid == rootID {
				return nil, invalid("资源父链循环")
			}
			if seen[nid] {
				continue
			}
			seen[nid] = true
			row, err := store.One(ctx, db, `SELECT r.*,v.number AS version FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.deleted_at IS NULL AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$2) OR (r.scope_type='namespace' AND EXISTS(SELECT 1 FROM namespaces n WHERE n.id=r.scope_id AND n.environment_id=$2 AND n.deleted_at IS NULL)))`, nid, env)
			if err != nil {
				return nil, err
			}
			chain = append(chain, store.Row{"resource_id": nid, "version": row["version"], "type": row["type"]})
			queue = append(queue, node{id: nid, row: row})
		}
	}
	return chain, nil
}
