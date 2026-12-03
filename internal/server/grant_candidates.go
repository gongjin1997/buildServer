package server

import (
	"sort"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

// Grant management is reserved for the platform administrator: /api/roles, /api/bindings and /api/users are
// platform management routes, so these checks only repeat that boundary for handlers that read them.
func canManageBindings(p *access.Principal) bool {
	return p.Can("platform.admin")
}

// grantScopes are the scope types a binding can use. Namespace roles can be bound on an environment.
var grantScopes = []string{"global", "project", "environment", "namespace"}

func canGrantRole(p *access.Principal, role access.Role, scope string, id int64) bool {
	// Administrator identity is assigned and removed by the account workflow.
	if !role.Enabled || role.Retired || role.Code == "platform_admin" || !role.GrantableOn(scope) || !p.Can("platform.admin") {
		return false
	}
	if scope == "global" {
		return id == 0
	}
	return id > 0
}

func canRevokeBinding(p *access.Principal, role access.Role, scope string, id int64) bool {
	// Revocation keeps the same boundary, even for expired, disabled or retired roles.
	role.Enabled, role.Retired = true, false
	if !role.GrantableOn(scope) {
		role.Scope = scope
	}
	return canGrantRole(p, role, scope, id)
}

// productionTarget reports whether a grant target is production: a production environment or a namespace that is
// production by its own tier or its environment's.
func productionTarget(p *access.Principal, scope string, id int64) bool {
	switch scope {
	case "environment":
		return p.ProductionEnvironments[id]
	case "namespace":
		return p.ProductionNamespaces[id]
	}
	return false
}

func grantScopeName(row store.Row, scope string) string {
	if scope == "global" {
		return "全平台"
	}
	return store.String(row["name"])
}

// permissionLabels lists what a set of permissions allows, in catalog group order.
func permissionLabels(set map[string]bool) []string {
	order := map[string]int{}
	for i, group := range access.Catalog.Groups {
		order[group.Code] = i
	}
	codes := access.Sorted(set)
	sort.SliceStable(codes, func(i, j int) bool {
		return order[access.Catalog.Permissions[codes[i]].Group] < order[access.Catalog.Permissions[codes[j]].Group]
	})
	labels := make([]string, 0, len(codes))
	for _, code := range codes {
		if label := access.Catalog.Permissions[code].Label; label != "" {
			labels = append(labels, label)
		}
	}
	return labels
}

// grantCandidates returns what the grant form chooses from: enabled accounts, grantable roles with the scope types
// they can be bound on, and the targets of each scope type. Production-only roles are bound to production targets.
func (s *Server) grantCandidates(q *Request) (any, error) {
	if !canManageBindings(q.User) {
		return nil, forbidden()
	}
	ctx := q.Context()
	roles, err := s.roles(ctx)
	if err != nil {
		return nil, err
	}
	roleRows := []store.Row{}
	for _, role := range roles {
		scopes := []string{}
		for _, scope := range grantScopes {
			id := int64(1)
			if scope == "global" {
				id = 0
			}
			if canGrantRole(q.User, role, scope, id) {
				scopes = append(scopes, scope)
			}
		}
		if len(scopes) == 0 {
			continue
		}
		effective := role.EffectivePermissions()
		appScoped, dropped := false, map[string]bool{}
		for code := range effective {
			appScoped = appScoped || access.AppScoped[code]
			if !access.AppScoped[code] && !access.LimitedView(code) {
				dropped[code] = true
			}
		}
		roleRows = append(roleRows, store.Row{"code": role.Code, "name": role.Name, "description": role.Description, "scope_type": role.Scope,
			"scopes": scopes, "builtin": role.Builtin, "production_only": role.ProductionNamespaceOnly(),
			"permissions": access.Sorted(effective), "capabilities": permissionLabels(effective),
			// app_scoped roles can be limited to some applications; limited_dropped is what such a grant leaves out.
			"app_scoped": appScoped, "limited_dropped": permissionLabels(dropped)})
	}
	sort.Slice(roleRows, func(i, j int) bool { return store.String(roleRows[i]["code"]) < store.String(roleRows[j]["code"]) })
	projects, err := s.DB.Query(ctx, "SELECT id,name FROM projects WHERE deleted_at IS NULL ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	environments, err := s.DB.Query(ctx, `SELECT e.id,e.name,e.tier,(SELECT COUNT(*) FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
		WHERE n.environment_id=e.id AND n.deleted_at IS NULL) AS namespace_count FROM environments e WHERE e.deleted_at IS NULL ORDER BY e.name,e.id`)
	if err != nil {
		return nil, err
	}
	for _, row := range environments {
		row["production"] = productionTarget(q.User, "environment", store.Int(row["id"]))
	}
	namespaces, err := s.DB.Query(ctx, `SELECT n.id,n.name,c.name AS cluster_name,COALESCE(e.name,'') AS environment_name,COALESCE(n.environment_id,0) AS environment_id FROM namespaces n
		JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL LEFT JOIN environments e ON e.id=n.environment_id AND e.deleted_at IS NULL
		WHERE n.deleted_at IS NULL AND (n.environment_id IS NULL OR e.id IS NOT NULL) ORDER BY c.name,n.name,n.id`)
	if err != nil {
		return nil, err
	}
	for _, row := range namespaces {
		row["production"] = productionTarget(q.User, "namespace", store.Int(row["id"]))
	}
	accounts, err := s.DB.Query(ctx, "SELECT id,username,display_name FROM users WHERE deleted_at IS NULL AND enabled=TRUE ORDER BY username,id")
	if err != nil {
		return nil, err
	}
	// Applications a release or approval grant can be limited to, with their projects.
	apps, err := s.DB.Query(ctx, `SELECT a.id,a.name,COALESCE(a.display_name,'') AS display_name,a.project_id,p.name AS project_name FROM apps a
		JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL WHERE a.deleted_at IS NULL ORDER BY p.name,a.name,a.id`)
	if err != nil {
		return nil, err
	}
	return store.Row{"accounts": accounts, "roles": roleRows, "apps": apps,
		"targets": store.Row{"project": projects, "environment": environments, "namespace": namespaces}}, nil
}
