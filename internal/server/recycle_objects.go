package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

type recycleType struct {
	table, name, predicate string
}

var recycleTypes = map[string]recycleType{
	"project":           {table: "projects", name: "name"},
	"app":               {table: "apps", name: "name"},
	"environment":       {table: "environments", name: "name"},
	"namespace":         {table: "namespaces", name: "name"},
	"service":           {table: "services", name: "name"},
	"cluster":           {table: "clusters", name: "name"},
	"registry":          {table: "resources", name: "name", predicate: " AND type='swr' AND scope_type='platform'"},
	"resource":          {table: "resources", name: "name", predicate: " AND (type<>'swr' OR scope_type<>'platform')"},
	"certificate":       {table: "certificates", name: "name"},
	"config_set":        {table: "config_sets", name: "name"},
	"parameters":        {table: "parameter_sets"},
	"config_field":      {table: "environment_catalog", name: "key_name"},
	"preset":            {table: "environment_presets", name: "name"},
	"workload_template": {table: "workload_templates", name: "name"},
	"user":              {table: "users", name: "username"},
	"role":              {table: "custom_roles", name: "name"},
}

// Parent objects precede children when a recycle operation takes row locks.
var recycleOrder = []string{"environment", "project", "app", "cluster", "namespace", "service", "registry", "resource", "certificate", "config_set", "parameters", "config_field", "preset", "workload_template", "user", "role"}

type recycleObject struct {
	contracts.RecycleObject
	row store.Row
}

func recycleRead(ctx context.Context, db store.Queryer, ref contracts.RecycleTarget, lock bool) (recycleObject, error) {
	typ, ok := recycleTypes[ref.Type]
	if !ok || ref.ID <= 0 {
		return recycleObject{}, invalid("回收对象类型或编号无效")
	}
	query := "SELECT " + recycleColumns(ref.Type) + " FROM " + typ.table + " WHERE id=$1" + typ.predicate
	if lock {
		query += " FOR UPDATE"
	}
	row, err := store.One(ctx, db, query, ref.ID)
	if err != nil {
		return recycleObject{}, err
	}
	return recycleObjectFrom(ref, row), nil
}

// recycleColumns selects everything recycleObjectFrom needs from a recycle type's table.
func recycleColumns(kind string) string {
	columns := "*"
	if kind == "registry" {
		columns += ",EXISTS(SELECT 1 FROM registry_connections p WHERE p.resource_id=resources.id AND p.preset_key='legacy') AS legacy_registry"
	}
	return columns
}

func recycleObjectFrom(ref contracts.RecycleTarget, row store.Row) recycleObject {
	object := recycleObject{RecycleObject: contracts.RecycleObject{RecycleTarget: ref, Name: store.String(row[recycleTypes[ref.Type].name]), ScopeType: "global"}, row: row}
	switch ref.Type {
	case "app":
		object.ScopeType, object.ScopeID = "project", store.Int(row["project_id"])
	case "service":
		object.ScopeType, object.ScopeID = "namespace", store.Int(row["namespace_id"])
	case "resource", "config_set", "parameters":
		object.ScopeType, object.ScopeID = store.String(row["scope_type"]), store.Int(row["scope_id"])
	case "certificate", "config_field", "workload_template", "namespace":
		if id := store.Int(row["environment_id"]); id > 0 {
			object.ScopeType, object.ScopeID = "environment", id
		}
	}
	if ref.Type == "parameters" {
		object.Name = "结构参数"
	}
	return object
}

func recycleAllowed(ctx context.Context, db store.Queryer, user *access.Principal, object recycleObject) (bool, error) {
	return recycleAllowedWith(user, object, func(id int64) (int64, bool, error) { return serviceNamespace(ctx, db, id) })
}

// serviceNamespace reports the namespace of a service, including recycled ones.
func serviceNamespace(ctx context.Context, db store.Queryer, id int64) (int64, bool, error) {
	row, err := store.One(ctx, db, "SELECT namespace_id FROM services WHERE id=$1", id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return store.Int(row["namespace_id"]), err == nil, err
}

// recycleAllowedWith takes the service lookup as a parameter so list pages can resolve it once per service.
func recycleAllowedWith(user *access.Principal, object recycleObject, namespaceOf func(int64) (int64, bool, error)) (bool, error) {
	serviceScope := func(id int64, permission string) (bool, error) {
		namespace, found, err := namespaceOf(id)
		if err != nil || !found {
			return false, err
		}
		return user.In("namespace", namespace, permission), nil
	}
	switch object.Type {
	case "project":
		return user.Can("project.manage"), nil
	case "app":
		return user.In("project", object.ScopeID, "app.manage"), nil
	case "environment":
		return user.In("environment", object.ID, "environment.config"), nil
	case "namespace":
		return user.In("namespace", object.ID, "cluster.manage"), nil
	case "cluster":
		return user.In("cluster", object.ID, "cluster.manage"), nil
	case "service":
		return user.In("namespace", object.ScopeID, "service.delete"), nil
	case "registry":
		return user.In("registry", object.ID, "settings.manage"), nil
	case "resource":
		return user.In(object.ScopeType, object.ScopeID, "resource.manage"), nil
	case "certificate":
		return user.Can("certificate.manage") && (object.ScopeID == 0 || user.In("environment", object.ScopeID, "environment.config")), nil
	case "preset", "workload_template":
		if object.ScopeID != 0 {
			return user.In("environment", object.ScopeID, "environment.config"), nil
		}
		return user.Can("config.manage"), nil
	case "config_field":
		definition := store.Object(object.row["definition"])
		if id := store.Int(definition["owner_unit"]); id > 0 {
			allowed, err := serviceScope(id, "service.config")
			if err != nil || !allowed || !store.Bool(definition["secret"]) {
				return allowed, err
			}
			return serviceScope(id, "secret.manage")
		}
		return user.In("environment", object.ScopeID, "environment.config") && (!store.Bool(definition["secret"]) || user.In("environment", object.ScopeID, "secret.manage")), nil
	case "config_set", "parameters":
		switch object.ScopeType {
		case "platform":
			return user.Can("config.manage"), nil
		case "project":
			return user.In("project", object.ScopeID, "config.manage"), nil
		case "environment":
			return user.In("environment", object.ScopeID, "environment.config"), nil
		case "namespace":
			return user.In("namespace", object.ScopeID, "environment.config"), nil
		case "service":
			return serviceScope(object.ScopeID, "service.config")
		}
	case "user":
		return user.Can("user.manage"), nil
	case "role":
		return user.Can("role.manage"), nil
	}
	return false, nil
}

type ownedRecycleQuery struct {
	kind, statement string
	required        bool
}

type recycleEdge struct {
	target   contracts.RecycleTarget
	required bool
}

func recycleChildren(ctx context.Context, db store.Queryer, object recycleObject) ([]recycleEdge, error) {
	var queries []ownedRecycleQuery
	switch object.Type {
	case "project":
		queries = append(queries, ownedRecycleQuery{"app", "SELECT id FROM apps WHERE project_id=$1 AND deleted_at IS NULL", true})
	case "app":
		queries = append(queries, ownedRecycleQuery{"service", "SELECT id FROM services WHERE app_id=$1 AND deleted_at IS NULL", true})
	case "environment":
		queries = append(queries, ownedRecycleQuery{"namespace", "SELECT id FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL", true},
			ownedRecycleQuery{"certificate", "SELECT id FROM certificates WHERE environment_id=$1 AND deleted_at IS NULL", false},
			ownedRecycleQuery{"workload_template", "SELECT id FROM workload_templates WHERE environment_id=$1 AND builtin=FALSE AND deleted_at IS NULL", false})
	case "namespace":
		queries = append(queries, ownedRecycleQuery{"service", "SELECT id FROM services WHERE namespace_id=$1 AND deleted_at IS NULL", true})
	case "service":
		queries = append(queries, ownedRecycleQuery{"config_field", "SELECT id FROM environment_catalog WHERE level='unit-' || CAST(CAST($1 AS bigint) AS text) AND deleted_at IS NULL", false})
	case "resource":
		queries = append(queries, ownedRecycleQuery{"resource", "SELECT c.id FROM resources c JOIN resources p ON p.id=c.parent_id WHERE p.id=$1 AND c.scope_type=p.scope_type AND c.scope_id=p.scope_id AND c.deleted_at IS NULL", true})
	}
	switch object.Type {
	case "project", "environment", "namespace", "service":
		queries = append(queries,
			ownedRecycleQuery{"config_set", "SELECT id FROM config_sets WHERE scope_type='" + object.Type + "' AND scope_id=$1 AND deleted_at IS NULL", false},
			ownedRecycleQuery{"parameters", "SELECT id FROM parameter_sets WHERE scope_type='" + object.Type + "' AND scope_id=$1 AND deleted_at IS NULL", false})
		if object.Type == "environment" || object.Type == "namespace" {
			queries = append(queries, ownedRecycleQuery{"resource", "SELECT id FROM resources WHERE scope_type='" + object.Type + "' AND scope_id=$1 AND deleted_at IS NULL", false})
		}
	}
	var edges []recycleEdge
	for _, query := range queries {
		rows, err := store.Query(ctx, db, query.statement+" ORDER BY id", object.ID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			edges = append(edges, recycleEdge{contracts.RecycleTarget{Type: query.kind, ID: store.Int(row["id"])}, query.required})
		}
	}
	return edges, nil
}

func recycleParents(object recycleObject) []contracts.RecycleTarget {
	var result []contracts.RecycleTarget
	add := func(kind string, value any) {
		if id := store.Int(value); id > 0 {
			ref := contracts.RecycleTarget{Type: kind, ID: id}
			if !slices.Contains(result, ref) {
				result = append(result, ref)
			}
		}
	}
	add(object.ScopeType, object.ScopeID)
	switch object.Type {
	case "namespace":
		add("cluster", object.row["cluster_id"])
	case "service":
		add("project", object.row["project_id"])
		add("app", object.row["app_id"])
	case "config_field":
		add("app", object.row["app_id"])
		add("service", store.Object(object.row["definition"])["owner_unit"])
	}
	return result
}

func recycleProtected(object recycleObject) string {
	switch object.Type {
	case "registry":
		// registry_connections.preset_key identifies the system settings connection.
		if object.row["legacy_registry"] == true {
			return "系统兼容仓库请在连接设置中维护"
		}
	case "workload_template":
		if store.Bool(object.row["builtin"]) {
			return "内置工作负载模板不可回收"
		}
	case "config_field":
		if protectedRecycleField(object.row) {
			return "系统必需或已锁定的配置项不可回收"
		}
	case "role":
		if _, builtin := access.Catalog.Roles[store.String(object.row["code"])]; builtin {
			return "内置角色不可回收"
		}
	}
	return ""
}

func protectedRecycleField(row store.Row) bool {
	d := store.Object(row["definition"])
	_, structural := delivery.StructuralFields[store.String(row["key_name"])]
	return store.Bool(d["required"]) || store.Bool(row["locked"]) || structural && row["category"] == "structure" || row["category"] == "deployment"
}

func sortRecycleTargets(targets []contracts.RecycleTarget) {
	slices.SortFunc(targets, compareRecycleTargets)
}

func compareRecycleTargets(a, b contracts.RecycleTarget) int {
	left, right := slices.Index(recycleOrder, a.Type), slices.Index(recycleOrder, b.Type)
	if left != right {
		return left - right
	}
	if a.ID < b.ID {
		return -1
	}
	if a.ID > b.ID {
		return 1
	}
	return 0
}

func recycleObjectKey(target contracts.RecycleTarget) string {
	return fmt.Sprintf("%s/%d", target.Type, target.ID)
}

func recycleActiveParent(ctx context.Context, db store.Queryer, kind string, id int64) error {
	if kind == "platform" || kind == "global" {
		if id != 0 {
			return invalid("平台配置范围无效")
		}
		return nil
	}
	r, err := recycleRead(ctx, db, contracts.RecycleTarget{Type: kind, ID: id}, false)
	if err != nil {
		return err
	}
	if r.row["deleted_at"] != nil {
		return missing()
	}
	for _, parent := range recycleParents(r) {
		if err := recycleActiveParent(ctx, db, parent.Type, parent.ID); err != nil {
			return err
		}
	}
	return nil
}

func lockRecycleScope(ctx context.Context, tx *sql.Tx, kind string, id int64) error {
	if kind == "platform" {
		return recycleActiveParent(ctx, tx, kind, id)
	}
	// Scope rows coordinate new references with deletion of their owner.
	r, err := recycleRead(ctx, tx, contracts.RecycleTarget{Type: kind, ID: id}, true)
	if err != nil {
		return err
	}
	if r.row["deleted_at"] != nil {
		return missing()
	}
	for _, parent := range recycleParents(r) {
		if err := recycleActiveParent(ctx, tx, parent.Type, parent.ID); err != nil {
			return err
		}
	}
	return nil
}
