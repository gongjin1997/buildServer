package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// 部署架构 binds by name, as the reference platform's 资源绑定 and DeployArch sheet do: a row takes the name of an
// instance in the 资源台账, or a new name. A name the environment does not know yet registers a resource on save
// (添加方式「部署架构」) whose details are filled in afterwards — from the row's 维护 action or the 资源台账 — like the
// reference platform's 待创建 resources. A name that is a 资源项 KEY of the environment binds the instance linked to
// that item; an item without one gets the new resource linked.
//
// The database application resources follow the reference platform's relations: the database belongs to the unit's
// Gauss 集群, the user to the database, and the schema to the database with its user. Their names are the database
// identifiers themselves, and a user's password may come from the sensitive configuration gauss_password_<user>.

// archResolver resolves the names of one unit's 部署架构 inside a transaction. In a dry run nothing is registered: new
// names are reported in created and come back with resource_id 0.
type archResolver struct {
	s       *Server
	q       *Request
	tx      *sql.Tx
	env, ns int64
	dryRun  bool
	created []string
}

// missingResourceAttributes lists the labels of the required attributes a resource has not filled in yet: a resource the
// 部署架构 named before its details were known (the reference platform's 待创建).
func missingResourceAttributes(typ string, attrs store.Row) []string {
	defs := store.Object(delivery.ResourceTypes[typ]["attributes"])
	keys := make([]string, 0, len(defs))
	for k := range defs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []string{}
	for _, k := range keys {
		def := store.Object(defs[k])
		if !store.Bool(def["required"]) {
			continue
		}
		if v, ok := attrs[k]; !ok || v == nil || strings.TrimSpace(store.String(v)) == "" {
			out = append(out, store.String(def["label"]))
		}
	}
	return out
}

// namedItem reports a bindings entry that names a resource instead of pointing at one.
func namedItem(raw any) (typ, name string, ok bool) {
	p := store.Object(raw)
	if store.Int(p["resource_id"]) > 0 {
		return "", "", false
	}
	typ, name = strings.TrimSpace(store.String(p["type"])), strings.TrimSpace(store.String(p["name"]))
	return typ, name, typ != "" && name != ""
}

// resolve turns the named entries of a bindings payload into resource IDs, keeping the payload's order and aliases.
// Infrastructure names resolve first, then the database, the user and the schema, so each finds its parents among
// the unit's other bindings.
func (r *archResolver) resolve(raw []any) ([]any, error) {
	out := make([]any, len(raw))
	copy(out, raw)
	types := map[int64]string{}
	for _, v := range raw {
		if id := store.Int(store.Object(v)["resource_id"]); id > 0 {
			row, err := store.One(r.q.Context(), r.tx, "SELECT type FROM resources WHERE id=$1 AND deleted_at IS NULL", id)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			types[id] = store.String(row["type"])
		}
	}
	// first returns the first bound resource of a type, in payload order (0 when none).
	first := func(typ string) int64 {
		for _, v := range out {
			if id := store.Int(store.Object(v)["resource_id"]); id > 0 && types[id] == typ {
				return id
			}
		}
		return 0
	}
	// nth returns the bound resource of a type at a position, else the first.
	nth := func(typ string, i int) int64 {
		n := 0
		for _, v := range out {
			if id := store.Int(store.Object(v)["resource_id"]); id > 0 && types[id] == typ {
				if n == i {
					return id
				}
				n++
			}
		}
		return first(typ)
	}
	pending := map[string]bool{}
	for _, phase := range []string{"", "gauss_db", "gauss_user", "gauss_schema"} {
		positions := map[string]int{}
		for i, v := range out {
			typ, name, ok := namedItem(v)
			if !ok || (phase == "" && gaussAppType(typ)) || (phase != "" && typ != phase) {
				continue
			}
			pos := positions[typ]
			positions[typ]++
			if delivery.ResourceTypes[typ] == nil || delivery.RetiredResourceType(typ) {
				return nil, invalid("部署架构不支持资源类型 " + typ)
			}
			if err := validateResourceName(typ, name); err != nil {
				return nil, err
			}
			var parent, cluster, db, user int64
			switch typ {
			case "gauss_db":
				cluster = first("gauss_cluster")
			case "gauss_user", "gauss_schema":
				db = first("gauss_db")
				if db == 0 && !pending["gauss_db"] {
					return nil, invalid("请先填写 gauss_db（数据库）")
				}
				if typ == "gauss_schema" {
					// The schema sits under the database and uses the user at the same position (else the first).
					parent, db, user = db, 0, nth("gauss_user", pos)
				}
			}
			id, err := r.ensure(typ, name, parent, cluster, db, user)
			if err != nil {
				return nil, err
			}
			if id == 0 {
				pending[typ] = true
			}
			item := store.Clone(store.Object(v))
			delete(item, "type")
			delete(item, "name")
			item["resource_id"] = id
			if id == 0 {
				item["type"], item["name"] = typ, name
			}
			types[id] = typ
			out[i] = item
		}
	}
	return out, nil
}

// ensure finds the resource a name means for this unit, or registers it. parent is the schema's database; cluster the
// database's Gauss 集群; db the user's database; user the schema's user (each 0 when there is none).
func (r *archResolver) ensure(typ, name string, parent, cluster, db, user int64) (int64, error) {
	ctx := r.q.Context()
	found, err := r.lookup(ctx, typ, name)
	if err != nil {
		return 0, err
	}
	if found != nil {
		if found["type"] != typ {
			return 0, invalid(fmt.Sprintf("名称 %s 已被「%s」使用", name, store.String(delivery.ResourceTypes[store.String(found["type"])]["label"])))
		}
		if typ == "gauss_schema" && parent > 0 && store.Int(found["parent_id"]) > 0 && store.Int(found["parent_id"]) != parent {
			return 0, invalid("Schema " + name + " 属于另一个数据库，请核对 gauss_db")
		}
		return store.Int(found["id"]), nil
	}
	label := store.String(delivery.ResourceTypes[typ]["label"])
	r.created = append(r.created, label+" "+name)
	if r.dryRun {
		return 0, nil
	}
	if !r.s.resourceAllowed(r.q, store.Row{"type": typ, "scope_type": "environment", "scope_id": r.env}, true) {
		return 0, fail(403, "FORBIDDEN", "登记新的"+label+"需要资源管理权限")
	}
	attrs := store.Row{}
	switch typ {
	case "gauss_db":
		attrs["database"] = name
	case "gauss_schema":
		attrs["schema"] = name
		if parent > 0 {
			row, err := store.One(ctx, r.tx, "SELECT r.name,v.attributes FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1", parent)
			if err != nil {
				return 0, err
			}
			database := strings.TrimSpace(store.String(store.Object(row["attributes"])["database"]))
			if database == "" {
				database = store.String(row["name"])
			}
			attrs["database"] = database
		}
	case "gauss_user":
		attrs["user"] = name
	}
	for k, v := range store.Object(delivery.ResourceTypes[typ]["attributes"]) {
		if d, ok := store.Object(v)["default"]; ok && attrs[k] == nil {
			attrs[k] = d
		}
	}
	m := store.Row{"type": typ, "name": name, "scope_type": "environment", "scope_id": r.env, "source": "deploy_arch",
		"description": "部署架构填写", "parent_id": parent}
	deps := []any{}
	for _, dep := range []int64{cluster, db, user} {
		if dep > 0 {
			deps = append(deps, dep)
		}
	}
	if len(deps) > 0 {
		m["dependency_ids"] = deps
	}
	id, err := r.s.saveResourceRecord(r.q, r.tx, 0, m, attrs)
	if err != nil {
		return 0, err
	}
	if err = r.linkSlot(ctx, typ, name, id); err != nil {
		return 0, err
	}
	return id, r.q.AuditTx(r.tx, "resource.save", id, store.Row{"object_name": name, "source": "部署架构", "environment_id": r.env})
}

// lookup finds a resource the unit can bind by name: the environment's own, the unit's namespace's, a platform
// resource selected for the environment, or the instance linked to a 资源项 KEY of that name.
func (r *archResolver) lookup(ctx context.Context, typ, name string) (store.Row, error) {
	rows, err := store.Query(ctx, r.tx, `SELECT r.id,r.type,r.parent_id,r.scope_type,r.scope_id FROM resources r WHERE r.deleted_at IS NULL AND r.name=$3 AND
 ((r.scope_type='environment' AND r.scope_id=$1) OR (r.scope_type='namespace' AND r.scope_id=$2) OR
 (r.scope_type='platform' AND EXISTS(SELECT 1 FROM environment_selections es WHERE es.environment_id=$1 AND es.target_id=r.id AND es.target_type=r.type)))
 ORDER BY CASE r.scope_type WHEN 'namespace' THEN 0 WHEN 'environment' THEN 1 ELSE 2 END, CASE WHEN r.type=$4 THEN 0 ELSE 1 END, r.id`, r.env, r.ns, name, typ)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row["type"] == typ {
			return row, nil
		}
	}
	slot, err := store.Query(ctx, r.tx, `SELECT x.id,x.type,x.parent_id,x.scope_type,x.scope_id FROM environment_resource_slots s
 JOIN environment_selections es ON es.environment_id=s.environment_id AND es.requirement=s.requirement
 JOIN resources x ON x.id=es.target_id AND x.type=es.target_type AND x.deleted_at IS NULL
 WHERE s.environment_id=$1 AND s.name=$2 AND x.type=$3 ORDER BY x.id LIMIT 1`, r.env, name, typ)
	if err != nil {
		return nil, err
	}
	if len(slot) > 0 {
		return slot[0], nil
	}
	if len(rows) > 0 {
		return rows[0], nil
	}
	return nil, nil
}

// linkSlot links a new resource to the environment's 资源项 of the same type and KEY when that item has no instance yet,
// so the 资源台账 shows the KEY with the resource the 部署架构 named.
func (r *archResolver) linkSlot(ctx context.Context, typ, name string, id int64) error {
	slot, err := store.Query(ctx, r.tx, `SELECT s.requirement FROM environment_resource_slots s WHERE s.environment_id=$1 AND s.name=$2
 AND (s.requirement=$3 OR s.requirement LIKE $4) AND NOT EXISTS (SELECT 1 FROM environment_selections es WHERE es.environment_id=s.environment_id AND es.requirement=s.requirement)
 ORDER BY s.id LIMIT 1`, r.env, name, typ, typ+"/%")
	if err != nil || len(slot) == 0 {
		return err
	}
	_, err = r.tx.ExecContext(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id) VALUES($1,$2,$3,$4)", r.env, slot[0]["requirement"], typ, id)
	return err
}
