// Package access 是 HTTP 与后台任务共用的资源权限计算器。
package access

import (
	"context"
	_ "embed"
	"encoding/json"
	"slices"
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

// AppScoped are the permissions a grant may limit to some applications (or projects): releasing, rolling back and
// operating units, and approving their releases, with their production guards.
var AppScoped = map[string]bool{
	"service.deploy": true, "service.rollback": true, "service.operate": true, "deploy.approve": true,
	"production.deploy": true, "production.rollback": true, "production.operate": true, "production.approve": true,
}

// Limits narrows a grant: an environment grant to some of its namespaces, and the application-scoped permissions of
// a namespace or environment grant to some applications or projects. An empty Limits narrows nothing.
type Limits struct {
	Namespaces []int64 `json:"namespace_ids,omitempty"`
	Projects   []int64 `json:"project_ids,omitempty"`
	Apps       []int64 `json:"app_ids,omitempty"`
}

// ByApp reports whether the limits name applications or projects.
func (l Limits) ByApp() bool { return len(l.Apps) > 0 || len(l.Projects) > 0 }

// Empty reports whether the limits narrow nothing.
func (l Limits) Empty() bool { return len(l.Namespaces) == 0 && !l.ByApp() }

// ParseLimits reads a stored limits document; anything unreadable narrows nothing.
func ParseLimits(raw any) Limits {
	var out Limits
	if text := store.String(raw); text != "" && text != "{}" {
		_ = json.Unmarshal([]byte(text), &out)
	}
	return out
}

// LimitedView is kept namespace-wide by an application-limited grant: seeing the namespace and its releases and logs.
func LimitedView(code string) bool { return strings.HasSuffix(code, ".view") }

// limitedGrant holds the application-scoped permissions one limited grant gives in one namespace.
type limitedGrant struct {
	codes    map[string]bool
	apps     map[int64]bool
	projects map[int64]bool
}

type Principal struct {
	User     store.Row
	Global   map[string]bool
	Projects map[int64]map[string]bool
	// Environments holds environment-level grants. They are also expanded into Namespaces.
	Environments map[int64]map[string]bool
	Namespaces   map[int64]map[string]bool
	// Limited holds, per namespace, application-scoped permissions granted only for some applications or projects.
	Limited                map[int64][]limitedGrant
	ProductionNamespaces   map[int64]bool
	ProductionEnvironments map[int64]bool
	ProductionRegistries   map[int64]bool
	productionConnections  map[string]map[int64]bool
	// productionEnvironmentNamespaces lists the namespaces of each production environment.
	productionEnvironmentNamespaces map[int64][]int64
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

// SeesProduction reports whether the principal may see a namespace or an environment at all. A production target is
// visible only with production.view: granted platform-wide, by any grant bound on that production environment or
// namespace, or by a production role. Everything else is visible as far as the other permissions allow.
func (p *Principal) SeesProduction(scope string, id int64) bool {
	switch scope {
	case "namespace":
		return !p.ProductionNamespaces[id] || p.Has("namespace", id, "production.view")
	case "environment":
		if !p.ProductionEnvironments[id] || p.Can("production.view") || p.Environments[id]["production.view"] {
			return true
		}
		for _, nid := range p.productionEnvironmentNamespaces[id] {
			if p.Namespaces[nid]["production.view"] {
				return true
			}
		}
		return false
	}
	return true
}

// HiddenProduction lists, in order, the production namespaces or environments the principal may not see.
func (p *Principal) HiddenProduction(scope string) []int64 {
	targets := p.ProductionNamespaces
	if scope == "environment" {
		targets = p.ProductionEnvironments
	}
	out := []int64{}
	for id := range targets {
		if !p.SeesProduction(scope, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// ForApp checks a permission on a deployment unit of an application in a namespace: a namespace-wide grant, or a
// grant limited to that application or its project. On production the guard is checked the same way.
func (p *Principal) ForApp(nid, app, project int64, code string, tier any) bool {
	if p.InTier("namespace", nid, code, tier) {
		return true
	}
	if !AppScoped[code] {
		return false
	}
	has := func(c string) bool {
		if p.Has("namespace", nid, c) {
			return true
		}
		for _, g := range p.Limited[nid] {
			if g.codes[c] && (g.apps[app] && app > 0 || g.projects[project] && project > 0) {
				return true
			}
		}
		return false
	}
	prod := tier == "prod" || p.ProductionNamespaces[nid]
	guard := Catalog.Permissions[code].ProductionGuard
	return has(code) && (!prod || guard == "" || has(guard))
}

// LimitedApps lists, per namespace, the applications and projects for which a limited grant gives the code; it lets
// list queries include exactly the releases such a grant may act on.
func (p *Principal) LimitedApps(code string) map[int64][2][]int64 {
	out := map[int64][2][]int64{}
	for nid, grants := range p.Limited {
		for _, g := range grants {
			if !g.codes[code] {
				continue
			}
			pair := out[nid]
			for id := range g.apps {
				pair[0] = append(pair[0], id)
			}
			for id := range g.projects {
				pair[1] = append(pair[1], id)
			}
			out[nid] = pair
		}
	}
	return out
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
	for _, grants := range p.Limited {
		for _, g := range grants {
			if g.codes[code] {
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
	for _, grants := range p.Limited {
		for _, g := range grants {
			for k := range g.codes {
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
	p := &Principal{User: user, Global: map[string]bool{}, Projects: map[int64]map[string]bool{}, Environments: map[int64]map[string]bool{}, Namespaces: map[int64]map[string]bool{}, Limited: map[int64][]limitedGrant{}, ProductionNamespaces: map[int64]bool{}, ProductionEnvironments: map[int64]bool{}, ProductionRegistries: map[int64]bool{}, productionConnections: map[string]map[int64]bool{"cluster": {}, "registry": {}}, productionEnvironmentNamespaces: map[int64][]int64{}}
	if !store.Bool(user["enabled"]) || user["deleted_at"] != nil {
		return p, nil
	}
	rows, e := store.Query(ctx, db, `SELECT b.role,b.custom_role_id,b.scope_type,b.scope_id,b.limits,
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
	targets, e := store.Query(ctx, db, `SELECT id,'environment' AS scope,0 AS environment_id FROM environments WHERE tier='prod'
        UNION ALL SELECT n.id,'namespace' AS scope,COALESCE(n.environment_id,0) FROM namespaces n LEFT JOIN environments e ON e.id=n.environment_id
        WHERE n.tier='prod' OR e.tier='prod'
        UNION ALL SELECT r.id,'build_registry',0 FROM resources r LEFT JOIN registry_connections rc ON rc.resource_id=r.id
        LEFT JOIN environments e ON r.scope_type='environment' AND e.id=r.scope_id
        WHERE r.type='swr' AND (e.tier='prod' OR CAST(rc.tiers AS JSONB)='["prod"]'::jsonb)
        UNION ALL SELECT c.id,'cluster',0 FROM clusters c WHERE (c.tiers IS NULL OR CAST(c.tiers AS JSONB) @> '["prod"]'::jsonb)
            OR EXISTS (SELECT 1 FROM namespaces n LEFT JOIN environments e ON e.id=n.environment_id WHERE n.cluster_id=c.id AND n.deleted_at IS NULL AND (n.tier='prod' OR e.tier='prod'))
            OR EXISTS (SELECT 1 FROM environment_selections s JOIN environments e ON e.id=s.environment_id WHERE s.target_type='cluster' AND s.target_id=c.id AND e.tier='prod')
        UNION ALL SELECT rc.resource_id,'registry',0 FROM registry_connections rc WHERE (rc.tiers IS NULL OR CAST(rc.tiers AS JSONB) @> '["prod"]'::jsonb)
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
			if env := store.Int(target["environment_id"]); env > 0 {
				p.productionEnvironmentNamespaces[env] = append(p.productionEnvironmentNamespaces[env], store.Int(target["id"]))
			}
		}
	}
	var limited []pendingLimit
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
		codes := role.EffectivePermissions()
		// A grant bound on a production environment or namespace is a production grant: it also shows that production
		// target, whatever the role.
		if production && (scope == "environment" || scope == "namespace") {
			codes["production.view"] = true
		}
		// A limited grant applies namespace by namespace once the environment's namespaces are known.
		if limits := ParseLimits(b["limits"]); !limits.Empty() && (scope == "environment" || scope == "namespace") {
			limited = append(limited, pendingLimit{scope: scope, id: id, limits: limits, codes: codes})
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
		for k := range codes {
			target[k] = true
		}
	}
	if err := p.expandEnvironments(ctx, db); err != nil {
		return nil, err
	}
	if err := p.applyLimits(ctx, db, limited); err != nil {
		return nil, err
	}
	return p, nil
}

type pendingLimit struct {
	scope  string
	id     int64
	limits Limits
	codes  map[string]bool
}

// applyLimits grants limited bindings: in each covered namespace (an environment's namespaces, kept to the listed
// ones), application limits keep the view permissions namespace-wide, give the application-scoped permissions only
// for the listed applications and projects, and drop the rest.
func (p *Principal) applyLimits(ctx context.Context, db store.Queryer, pending []pendingLimit) error {
	if len(pending) == 0 {
		return nil
	}
	members := map[int64][]int64{}
	var envs []any
	var marks []string
	for _, item := range pending {
		if item.scope == "environment" {
			envs = append(envs, item.id)
			marks = append(marks, "$"+strconv.Itoa(len(envs)))
		}
	}
	if len(envs) > 0 {
		rows, err := store.Query(ctx, db, `SELECT n.id,n.environment_id FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
			WHERE n.deleted_at IS NULL AND n.environment_id IN (`+strings.Join(marks, ",")+`)`, envs...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			env := store.Int(row["environment_id"])
			members[env] = append(members[env], store.Int(row["id"]))
		}
	}
	for _, item := range pending {
		namespaces := []int64{item.id}
		if item.scope == "environment" {
			namespaces = nil
			for _, nid := range members[item.id] {
				if len(item.limits.Namespaces) == 0 || slices.Contains(item.limits.Namespaces, nid) {
					namespaces = append(namespaces, nid)
				}
			}
		}
		for _, nid := range namespaces {
			if !item.limits.ByApp() {
				target := scopedSet(p.Namespaces, nid)
				for code := range item.codes {
					target[code] = true
				}
				continue
			}
			grant := limitedGrant{codes: map[string]bool{}, apps: map[int64]bool{}, projects: map[int64]bool{}}
			for code := range item.codes {
				switch {
				case AppScoped[code]:
					grant.codes[code] = true
				case LimitedView(code):
					scopedSet(p.Namespaces, nid)[code] = true
				}
			}
			for _, id := range item.limits.Apps {
				grant.apps[id] = true
			}
			for _, id := range item.limits.Projects {
				grant.projects[id] = true
			}
			if len(grant.codes) > 0 {
				p.Limited[nid] = append(p.Limited[nid], grant)
			}
		}
	}
	return nil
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
