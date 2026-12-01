package server

import (
	"sort"
	"strings"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

func canManageBindings(p *access.Principal) bool {
	return p.Can("user.manage") || p.Can("role.manage") ||
		p.Any("project.member.manage") || p.Any("namespace.member.manage")
}

func canGrantRole(p *access.Principal, role access.Role, scope string, id int64) bool {
	// Administrator identity is assigned and removed by the account workflow.
	if !role.Enabled || role.Scope != scope || role.Code == "platform_admin" {
		return false
	}
	if scope == "global" {
		return id == 0 && p.Can("platform.admin")
	}
	if (scope != "project" && scope != "namespace") || id <= 0 {
		return false
	}
	if p.Can("platform.admin") {
		return true
	}
	if !p.In(scope, id, scope+".member.manage") {
		return false
	}
	for permission := range access.Expand(role.Permissions, scope) {
		if strings.HasSuffix(permission, ".member.manage") || !p.In(scope, id, permission) {
			return false
		}
	}
	return true
}

func canRevokeBinding(p *access.Principal, role access.Role, scope string, id int64) bool {
	// Revocation retains the same delegation boundary, even for expired or disabled roles.
	role.Enabled, role.Scope = true, scope
	return canGrantRole(p, role, scope, id)
}

func grantScopeName(row store.Row, scope string) string {
	if scope == "global" {
		return "全平台"
	}
	return store.String(row["name"])
}

func (s *Server) grantCandidates(q *Request) (any, error) {
	if !canManageBindings(q.User) {
		return nil, forbidden()
	}
	ctx := q.Context()
	roles, err := s.roles(ctx)
	if err != nil {
		return nil, err
	}
	roleRows := func(scope string, id int64) []store.Row {
		items := []store.Row{}
		for _, role := range roles {
			if (!role.ProductionNamespaceOnly() || q.User.ProductionNamespaces[id]) && canGrantRole(q.User, role, scope, id) {
				items = append(items, store.Row{"code": role.Code, "name": role.Name, "description": role.Description})
			}
		}
		sort.Slice(items, func(i, j int) bool { return store.String(items[i]["code"]) < store.String(items[j]["code"]) })
		return items
	}
	objects := []store.Row{}
	add := func(scope string, id int64, name string) {
		if available := roleRows(scope, id); len(available) != 0 {
			objects = append(objects, store.Row{"scope_type": scope, "scope_id": id, "scope_name": name, "roles": available})
		}
	}
	add("global", 0, "全平台")
	if q.User.Can("platform.admin") || q.User.Any("project.member.manage") {
		rows, err := s.DB.Query(ctx, "SELECT id,name FROM projects WHERE deleted_at IS NULL ORDER BY name,id")
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			add("project", store.Int(row["id"]), store.String(row["name"]))
		}
	}
	if q.User.Can("platform.admin") || q.User.Any("namespace.member.manage") {
		rows, err := s.DB.Query(ctx, "SELECT n.id,n.name,c.name AS cluster FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL WHERE n.deleted_at IS NULL ORDER BY c.name,n.name,n.id")
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			name := store.String(row["cluster"]) + " / " + store.String(row["name"])
			if q.User.ProductionNamespaces[store.Int(row["id"])] {
				name = "生产 · " + name
			}
			add("namespace", store.Int(row["id"]), name)
		}
	}
	accounts := []store.Row{}
	if len(objects) > 0 {
		accounts, err = s.DB.Query(ctx, "SELECT id,username,display_name FROM users WHERE deleted_at IS NULL AND enabled=TRUE ORDER BY username,id")
		if err != nil {
			return nil, err
		}
	}
	return store.Row{"accounts": accounts, "objects": objects}, nil
}
