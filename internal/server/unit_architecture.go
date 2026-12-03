package server

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/store"
)

// XAC 部署架构 per deployment unit: the identity attributes and the resource types of XAC's DeployArch sheet
// (redis_cluster, kafka, ingress_elb, gauss_cluster, etcd, elb_certificate and the application resources
// kafka_app, gauss_user, gauss_schema, gauss_db as SWR resource types). The CCE cluster and namespace follow
// where the unit runs.
var (
	xacArchitectureTypes      = []string{"redis", "kafka", "elb", "gauss_cluster", "etcd", "elb_certificate", "kafka_app", "gauss_user", "gauss_schema", "gauss_db"}
	xacArchitectureAttributes = []string{"appId", "opAccount", "templateRenterScope"}
)

// copyUnitArchitecture copies one unit's 部署架构 to other units of the same application, as XAC seeds a new DU
// from a sibling of its product. info copies the identity attributes; resources replaces the targets' bindings of
// XAC's resource types and keeps their other bindings. Each target is checked, saved and audited on its own row,
// all in one transaction; a target that cannot take the copy is reported instead of failing the others.
func (s *Server) copyUnitArchitecture(q *Request) (any, error) {
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if err = only(m, "targets", "info", "resources"); err != nil {
		return nil, err
	}
	info, resources := store.Bool(m["info"]), store.Bool(m["resources"])
	if !info && !resources {
		return nil, invalid("请选择要复制的部署单元信息或关联资源")
	}
	source := routeID(q, "unit")
	var targets []int64
	for _, raw := range store.Array(m["targets"]) {
		if id := store.Int(raw); id > 0 && id != source && !slices.Contains(targets, id) {
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 || len(targets) > 200 {
		return nil, invalid("请选择 1–200 个目标部署单元")
	}
	ctx := q.Context()
	result := store.Row{"updated": 0, "skipped": []store.Row{}}
	skip := func(id int64, name, reason string) {
		result["skipped"] = append(result["skipped"].([]store.Row), store.Row{"id": id, "name": name, "reason": reason})
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		src, err := environmentUnit(ctx, tx, q.ID(), source, false)
		if err != nil {
			return err
		}
		if !q.User.In("namespace", store.Int(src["namespace_id"]), "namespace.view") {
			return forbidden()
		}
		attrs := store.Object(src["unit_attributes"])
		pins, err := store.Query(ctx, tx, `SELECT b.resource_id,b.alias,b.pinned_version,r.type,r.scope_type,r.scope_id FROM service_resource_bindings b
			JOIN resources r ON r.id=b.resource_id AND r.deleted_at IS NULL WHERE b.service_id=$1 ORDER BY b.resource_type,b.resource_order,b.resource_id`, source)
		if err != nil {
			return err
		}
		for _, id := range targets {
			target, err := environmentUnit(ctx, tx, q.ID(), id, true)
			if errors.Is(err, sql.ErrNoRows) {
				skip(id, "", "部署单元不存在或不在当前环境")
				continue
			}
			if err != nil {
				return err
			}
			name, ns := store.String(target["name"]), store.Int(target["namespace_id"])
			switch {
			case store.Int(target["app_id"]) != store.Int(src["app_id"]):
				skip(id, name, "不属于同一应用")
				continue
			case !q.User.In("namespace", ns, "service.config"):
				skip(id, name, "没有修改此部署单元的权限")
				continue
			}
			var valid []store.Row
			if resources {
				own, err := store.Query(ctx, tx, `SELECT b.resource_id,b.alias,b.pinned_version,r.type FROM service_resource_bindings b
					JOIN resources r ON r.id=b.resource_id AND r.deleted_at IS NULL WHERE b.service_id=$1 ORDER BY b.resource_type,b.resource_order,b.resource_id`, id)
				if err != nil {
					return err
				}
				raw := []any{}
				for _, p := range own {
					if !slices.Contains(xacArchitectureTypes, store.String(p["type"])) {
						raw = append(raw, bindingInput(p))
					}
				}
				for _, p := range pins {
					// A namespace resource belongs to its own namespace only.
					if !slices.Contains(xacArchitectureTypes, store.String(p["type"])) || p["scope_type"] == "namespace" && store.Int(p["scope_id"]) != ns {
						continue
					}
					raw = append(raw, bindingInput(p))
				}
				if valid, err = s.validatedPins(q, tx, ns, raw); err != nil {
					skip(id, name, impactError(err))
					continue
				}
			}
			if info {
				merged := store.Object(target["unit_attributes"])
				for _, key := range xacArchitectureAttributes {
					if value := store.String(attrs[key]); value != "" {
						merged[key] = value
					} else {
						delete(merged, key)
					}
				}
				merged["containerType"] = "cce"
				if _, err = tx.ExecContext(ctx, "UPDATE services SET unit_attributes=$1 WHERE id=$2", store.JSON(merged), id); err != nil {
					return err
				}
			}
			if resources {
				if err = saveUnitPins(ctx, tx, id, q.User.ID(), valid); err != nil {
					return err
				}
			}
			if err = bumpUnit(ctx, tx, id); err != nil {
				return err
			}
			copied := []string{}
			if info {
				copied = append(copied, "部署单元信息")
			}
			if resources {
				copied = append(copied, "关联资源")
			}
			if err = q.AuditTx(tx, "environment.unit.update", id, store.Row{"object_name": name, "copied_from": src["name"], "copied": strings.Join(copied, "、")}); err != nil {
				return err
			}
			result["updated"] = store.Int(result["updated"]) + 1
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// environmentUnit reads a live unit of the environment, locking it for an update when lock is set.
func environmentUnit(ctx context.Context, tx *sql.Tx, env, id int64, lock bool) (store.Row, error) {
	query := `SELECT s.id,s.name,s.app_id,s.namespace_id,s.unit_attributes FROM services s JOIN namespaces n ON n.id=s.namespace_id
		WHERE s.id=$1 AND n.environment_id=$2 AND s.deleted_at IS NULL AND n.deleted_at IS NULL`
	if lock {
		query += " FOR UPDATE OF s"
	}
	return store.One(ctx, tx, query, id, env)
}

// bindingInput turns a stored binding into the input validatedPins expects, keeping a pin or a follow.
func bindingInput(p store.Row) store.Row {
	if version := store.Int(p["pinned_version"]); version > 0 {
		return store.Row{"resource_id": p["resource_id"], "alias": p["alias"], "version": version}
	}
	return store.Row{"resource_id": p["resource_id"], "alias": p["alias"], "follow": true}
}
