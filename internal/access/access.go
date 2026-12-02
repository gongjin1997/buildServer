// Package access 是 HTTP 与后台任务共用的资源权限计算器。
package access

import (
	"context"
	_ "embed"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/store"
)

type Permission struct {
	Code            string   `json:"code"`
	Label           string   `json:"label"`
	Group           string   `json:"group"`
	Scopes          []string `json:"scopes"`
	Implies         []string `json:"implies"`
	Grantable       bool     `json:"grantable"`
	AdminOnly       bool     `json:"admin_only,omitempty"`
	ProductionGuard string   `json:"production_guard,omitempty"`
}
type Role struct {
	ID          int64    `json:"id,omitempty"`
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Scope       string   `json:"scope"`
	Permissions []string `json:"permissions"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Enabled     bool     `json:"enabled"`
	// ProductionOnly roles can be granted only on production environments and namespaces.
	ProductionOnly bool `json:"production_only,omitempty"`
	// Retired built-in roles keep their existing grants but can no longer be granted.
	Retired bool `json:"retired,omitempty"`
}

// ProductionNamespaceOnly reports whether a built-in role applies only to production environments and namespaces.
func (r Role) ProductionNamespaceOnly() bool {
	return r.Builtin && r.ProductionOnly
}

// GrantableOn reports whether a role can be bound on a scope type. Namespace roles can also be bound on an
// environment, which covers every namespace associated with it, including namespaces associated later.
func (r Role) GrantableOn(scope string) bool {
	return r.Scope == scope || scope == "environment" && r.Scope == "namespace"
}

//go:embed catalog.json
var catalog []byte

type PermissionGroup struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

var Catalog struct {
	Groups      []PermissionGroup     `json:"groups"`
	Permissions map[string]Permission `json:"permissions"`
	Roles       map[string]Role       `json:"roles"`
}

func init() {
	if e := json.Unmarshal(catalog, &Catalog); e != nil {
		panic(e)
	}
}
func Expand(codes []string, scope string) map[string]bool {
	out := map[string]bool{}
	queue := append([]string{}, codes...)
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == "*" {
			for k := range Catalog.Permissions {
				queue = append(queue, k)
			}
			continue
		}
		p, ok := Catalog.Permissions[c]
		if !ok || out[c] {
			continue
		}
		allowed := false
		for _, s := range p.Scopes {
			allowed = allowed || s == scope
		}
		if !allowed {
			continue
		}
		out[c] = true
		queue = append(queue, p.Implies...)
	}
	if len(out) > 0 {
		if scope == "project" {
			out["project.view"] = true
		}
		if scope == "namespace" {
			out["namespace.view"] = true
		}
	}
	return out
}

// EffectivePermissions keeps operational permissions implied by older roles, while reserving
// management access to the active built-in platform administrator binding.
func (r Role) EffectivePermissions() map[string]bool {
	codes := r.Permissions
	administrator := r.Builtin && r.Code == "platform_admin" && r.Scope == "global"
	if !administrator {
		codes = make([]string, 0, len(r.Permissions))
		for _, code := range r.Permissions {
			if code != "*" {
				codes = append(codes, code)
			}
		}
	}
	set := Expand(codes, r.Scope)
	if !administrator {
		for code := range set {
			if Catalog.Permissions[code].AdminOnly {
				delete(set, code)
			}
		}
	}
	return set
}

type Principal struct {
	User     store.Row
	Global   map[string]bool
	Projects map[int64]map[string]bool
	// Environments holds environment-level grants. They are also expanded into Namespaces.
	Environments           map[int64]map[string]bool
	Namespaces             map[int64]map[string]bool
	ProductionNamespaces   map[int64]bool
	ProductionEnvironments map[int64]bool
	ProductionRegistries   map[int64]bool
	productionConnections  map[string]map[int64]bool
}

func (p *Principal) ID() int64            { return store.Int(p.User["id"]) }
func (p *Principal) Can(code string) bool { return p.Global[code] }

// InTier also checks the recorded tier of a release or the requested tier of a new target.
func (p *Principal) InTier(scope string, id int64, code string, tier any) bool {
	prod := tier == "prod" || (scope == "namespace" && p.ProductionNamespaces[id]) || (scope == "environment" && p.ProductionEnvironments[id])
	guard := Catalog.Permissions[code].ProductionGuard
	if scope == "namespace" && code == "project.manage" {
		guard = "production.config"
	}
	if (scope == "cluster" && code == "cluster.manage") || (scope == "registry" && code == "settings.manage") {
		prod = prod || p.productionConnections[scope][id]
		guard = "production.config"
	}
	return p.Has(scope, id, code) && (!prod || guard == "" || p.Has(scope, id, guard))
}
func (p *Principal) In(scope string, id int64, code string) bool {
	return p.InTier(scope, id, code, "")
}

// Has checks the permissions an administrator can delegate at a scope, independent of the target tier.
func (p *Principal) Has(scope string, id int64, code string) bool {
	if p.Can(code) {
		return true
	}
	switch scope {
	case "project":
		return p.Projects[id][code]
	case "environment":
		return p.Environments[id][code]
	case "namespace":
		return p.Namespaces[id][code]
	}
	return false
}
func (p *Principal) Any(code string) bool {
	if p.Can(code) {
		return true
	}
	for _, set := range p.Projects {
		if set[code] {
			return true
		}
	}
	for _, scoped := range []map[int64]map[string]bool{p.Environments, p.Namespaces} {
		for _, set := range scoped {
			if set[code] {
				return true
			}
		}
	}
	return false
}
func (p *Principal) All() []string {
	set := map[string]bool{}
	for k := range p.Global {
		set[k] = true
	}
	for _, m := range []map[int64]map[string]bool{p.Projects, p.Environments, p.Namespaces} {
		for _, s := range m {
			for k := range s {
				set[k] = true
			}
		}
	}
	return Sorted(set)
}
func Sorted(s map[string]bool) []string {
	a := []string{}
	for k := range s {
		a = append(a, k)
	}
	sort.Strings(a)
	return a
}
func Load(ctx context.Context, db *store.DB, user store.Row) (*Principal, error) {
	return LoadFrom(ctx, db.SQL, user)
}
func LoadFrom(ctx context.Context, db store.Queryer, user store.Row) (*Principal, error) {
	p := &Principal{User: user, Global: map[string]bool{}, Projects: map[int64]map[string]bool{}, Environments: map[int64]map[string]bool{}, Namespaces: map[int64]map[string]bool{}, ProductionNamespaces: map[int64]bool{}, ProductionEnvironments: map[int64]bool{}, ProductionRegistries: map[int64]bool{}, productionConnections: map[string]map[int64]bool{"cluster": {}, "registry": {}}}
	if !store.Bool(user["enabled"]) || user["deleted_at"] != nil {
		return p, nil
	}
	rows, e := store.Query(ctx, db, `SELECT b.role,b.custom_role_id,b.scope_type,b.scope_id,
		cr.id AS cr_id,cr.code AS cr_code,cr.name AS cr_name,cr.scope_type AS cr_scope_type,cr.permissions AS cr_permissions
		FROM role_bindings b
		LEFT JOIN custom_roles cr ON cr.id=b.custom_role_id AND cr.deleted_at IS NULL AND cr.enabled=TRUE
		WHERE b.subject_type='user' AND b.subject_id=$1 AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP)
		AND ((b.scope_type='global' AND b.scope_id=0)
			OR (b.scope_type='project' AND EXISTS(SELECT 1 FROM projects p WHERE p.id=b.scope_id AND p.deleted_at IS NULL))
			OR (b.scope_type='environment' AND EXISTS(SELECT 1 FROM environments e WHERE e.id=b.scope_id AND e.deleted_at IS NULL))
			OR (b.scope_type='namespace' AND EXISTS(SELECT 1 FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
				LEFT JOIN environments e ON e.id=n.environment_id AND e.deleted_at IS NULL
				WHERE n.id=b.scope_id AND n.deleted_at IS NULL AND (n.environment_id IS NULL OR e.id IS NOT NULL))))`, p.ID())
	if e != nil {
		return nil, e
	}
	// Keep the two ID spaces separate. Recycle checks also need the tier of archived objects.
	targets, e := store.Query(ctx, db, `SELECT id,'environment' AS scope FROM environments WHERE tier='prod'
        UNION ALL SELECT n.id,'namespace' AS scope FROM namespaces n LEFT JOIN environments e ON e.id=n.environment_id
        WHERE n.tier='prod' OR e.tier='prod'
        UNION ALL SELECT r.id,'build_registry' FROM resources r LEFT JOIN registry_connections rc ON rc.resource_id=r.id
        LEFT JOIN environments e ON r.scope_type='environment' AND e.id=r.scope_id
        WHERE r.type='swr' AND (e.tier='prod' OR CAST(rc.tiers AS JSONB)='["prod"]'::jsonb)
        UNION ALL SELECT c.id,'cluster' FROM clusters c WHERE (c.tiers IS NULL OR CAST(c.tiers AS JSONB) @> '["prod"]'::jsonb)
            OR EXISTS (SELECT 1 FROM namespaces n LEFT JOIN environments e ON e.id=n.environment_id WHERE n.cluster_id=c.id AND n.deleted_at IS NULL AND (n.tier='prod' OR e.tier='prod'))
            OR EXISTS (SELECT 1 FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type='cluster' AND s.target_id=c.id AND e.tier='prod')
        UNION ALL SELECT rc.resource_id,'registry' FROM registry_connections rc WHERE (rc.tiers IS NULL OR CAST(rc.tiers AS JSONB) @> '["prod"]'::jsonb)
            OR EXISTS (SELECT 1 FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type='swr' AND s.target_id=rc.resource_id AND e.tier='prod')`)
	if e != nil {
		return nil, e
	}
	for _, target := range targets {
		if target["scope"] == "environment" {
			p.ProductionEnvironments[store.Int(target["id"])] = true
		} else if connections := p.productionConnections[store.String(target["scope"])]; connections != nil {
			connections[store.Int(target["id"])] = true
		} else if target["scope"] == "build_registry" {
			p.ProductionRegistries[store.Int(target["id"])] = true
		} else {
			p.ProductionNamespaces[store.Int(target["id"])] = true
		}
	}
	for _, b := range rows {
		role, ok := Catalog.Roles[store.String(b["role"])]
		if roleID := store.Int(b["custom_role_id"]); roleID > 0 {
			if store.Int(b["cr_id"]) > 0 {
				role = Role{
					ID:          store.Int(b["cr_id"]),
					Code:        store.String(b["cr_code"]),
					Name:        store.String(b["cr_name"]),
					Scope:       store.String(b["cr_scope_type"]),
					Permissions: store.Strings(b["cr_permissions"]),
					Enabled:     true,
				}
				ok = true
			} else {
				ok = false
			}
		}
		scope := store.String(b["scope_type"])
		if !ok || !role.Enabled || !role.GrantableOn(scope) {
			continue
		}
		id := store.Int(b["scope_id"])
		production := p.ProductionNamespaces[id]
		if scope == "environment" {
			production = p.ProductionEnvironments[id]
		}
		if role.ProductionNamespaceOnly() && !production {
			continue
		}
		var target map[string]bool
		switch scope {
		case "global":
			target = p.Global
		case "project":
			target = scopedSet(p.Projects, id)
		case "environment":
			target = scopedSet(p.Environments, id)
		case "namespace":
			target = scopedSet(p.Namespaces, id)
		default:
			continue
		}
		for k := range role.EffectivePermissions() {
			target[k] = true
		}
	}
	if err := p.expandEnvironments(ctx, db); err != nil {
		return nil, err
	}
	return p, nil
}

func scopedSet(sets map[int64]map[string]bool, id int64) map[string]bool {
	if sets[id] == nil {
		sets[id] = map[string]bool{}
	}
	return sets[id]
}

// expandEnvironments applies environment grants to the namespaces currently associated with each environment.
func (p *Principal) expandEnvironments(ctx context.Context, db store.Queryer) error {
	if len(p.Environments) == 0 {
		return nil
	}
	ids := make([]any, 0, len(p.Environments))
	marks := make([]string, 0, len(p.Environments))
	for id := range p.Environments {
		ids = append(ids, id)
		marks = append(marks, "$"+strconv.Itoa(len(ids)))
	}
	rows, err := store.Query(ctx, db, `SELECT n.id,n.environment_id FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
		WHERE n.deleted_at IS NULL AND n.environment_id IN (`+strings.Join(marks, ",")+`)`, ids...)
	if err != nil {
		return err
	}
	for _, row := range rows {
		target := scopedSet(p.Namespaces, store.Int(row["id"]))
		for code := range p.Environments[store.Int(row["environment_id"])] {
			target[code] = true
		}
	}
	return nil
}
