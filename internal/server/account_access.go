package server

import (
	"time"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

// Every account can read what its own grants allow; the platform administrator can read any account's.
func (s *Server) accountAccessRoutes() {
	s.Handle("GET", "/api/account/access", "authenticated", false, false, func(q *Request) (any, error) {
		return s.accessSummary(q, q.User.User)
	})
	s.Handle("GET", "/api/users/{id}/access", "user.manage", false, false, func(q *Request) (any, error) {
		user, err := s.get(q.Context(), "users", q.ID())
		if err != nil {
			return nil, err
		}
		return s.accessSummary(q, user)
	})
}

// accessSummary explains an account's active grants. Grants on production targets also report the capabilities
// that still need the matching production grant there, so a 部署员 on a production environment is not misread.
func (s *Server) accessSummary(q *Request, user store.Row) (contracts.AccessSummary, error) {
	ctx := q.Context()
	id := store.Int(user["id"])
	holder := store.Clone(user)
	holder["enabled"], holder["deleted_at"] = true, nil
	p, err := access.LoadFrom(ctx, s.DB.SQL, holder)
	if err != nil {
		return contracts.AccessSummary{}, err
	}
	summary := contracts.AccessSummary{Enabled: store.Bool(user["enabled"]) && user["deleted_at"] == nil, PlatformAdmin: p.Can("platform.admin"), Grants: []contracts.AccessGrant{}}
	rows, err := s.DB.Query(ctx, `SELECT b.id,b.role,b.custom_role_id,b.scope_type,b.scope_id,b.limits,b.expires_at,
		COALESCE(pr.name,e.name,n.name,'') AS scope_name,COALESCE(cl.name,'') AS cluster_name,COALESCE(ne.name,'') AS environment_name,
		CASE WHEN b.scope_type='environment' THEN (SELECT COUNT(*) FROM namespaces en JOIN clusters ec ON ec.id=en.cluster_id AND ec.deleted_at IS NULL
			WHERE en.environment_id=b.scope_id AND en.deleted_at IS NULL) ELSE 0 END AS namespace_count,
		(b.expires_at IS NOT NULL AND b.expires_at<=$2) AS expiring
		FROM role_bindings b
		LEFT JOIN projects pr ON b.scope_type='project' AND pr.id=b.scope_id AND pr.deleted_at IS NULL
		LEFT JOIN environments e ON b.scope_type='environment' AND e.id=b.scope_id AND e.deleted_at IS NULL
		LEFT JOIN namespaces n ON b.scope_type='namespace' AND n.id=b.scope_id AND n.deleted_at IS NULL
		LEFT JOIN clusters cl ON cl.id=n.cluster_id
		LEFT JOIN environments ne ON ne.id=n.environment_id AND ne.deleted_at IS NULL
		WHERE b.subject_type='user' AND b.subject_id=$1 AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP)
		AND (b.scope_type='global' OR pr.id IS NOT NULL OR e.id IS NOT NULL OR n.id IS NOT NULL)
		ORDER BY CASE b.scope_type WHEN 'global' THEN 0 WHEN 'project' THEN 1 WHEN 'environment' THEN 2 ELSE 3 END,scope_name,b.id`,
		id, time.Now().Add(grantExpiryNotice))
	if err != nil {
		return summary, err
	}
	roles, err := s.roles(ctx)
	if err != nil {
		return summary, err
	}
	parsed := make([]access.Limits, len(rows))
	for i, row := range rows {
		parsed[i] = access.ParseLimits(row["limits"])
	}
	names, err := s.limitNames(ctx, parsed)
	if err != nil {
		return summary, err
	}
	for i, row := range rows {
		scope, sid := store.String(row["scope_type"]), store.Int(row["scope_id"])
		role := bindingRole(roles, row)
		grant := contracts.AccessGrant{
			ID: store.Int(row["id"]), Role: store.String(row["role"]), RoleName: role.Name, ScopeType: scope, ScopeID: sid,
			ScopeName: store.String(row["scope_name"]), ClusterName: store.String(row["cluster_name"]), EnvironmentName: store.String(row["environment_name"]),
			NamespaceCount: int(store.Int(row["namespace_count"])), Production: productionTarget(q.User, scope, sid), ProductionOnly: role.ProductionNamespaceOnly(),
			Expiring: store.Bool(row["expiring"]), Effective: true, Capabilities: []string{}, ProductionBlocked: []string{},
			LimitsText: limitsText(parsed[i], names),
		}
		if scope == "global" {
			grant.ScopeName = "全平台"
		}
		if text := store.String(row["expires_at"]); text != "" {
			grant.ExpiresAt = &text
		}
		switch {
		case role.Code == "":
			grant.Effective, grant.Reason, grant.RoleName = false, "角色已删除", store.String(row["role"])
		case !role.Enabled:
			grant.Effective, grant.Reason = false, "角色已停用"
		case !role.GrantableOn(scope):
			grant.Effective, grant.Reason = false, "角色的作用范围已变化"
		case grant.ProductionOnly && !grant.Production:
			grant.Effective, grant.Reason = false, "授权对象已不是生产环境"
		}
		if !grant.Effective {
			summary.Grants = append(summary.Grants, grant)
			continue
		}
		if role.Code == "platform_admin" {
			grant.Capabilities = []string{"全部权限"}
			summary.Grants = append(summary.Grants, grant)
			continue
		}
		set := limitedPermissions(role.EffectivePermissions(), parsed[i])
		// A grant bound on a production environment or namespace also shows that production target (access.LoadFrom).
		if grant.Production && (scope == "environment" || scope == "namespace") {
			set["production.view"] = true
		}
		grant.Capabilities = permissionLabels(set)
		if grant.Production {
			blocked := map[string]bool{}
			for code := range set {
				if guard := access.Catalog.Permissions[code].ProductionGuard; guard != "" && !p.Has(scope, sid, guard) {
					blocked[code] = true
				}
			}
			grant.ProductionBlocked = permissionLabels(blocked)
		}
		summary.Grants = append(summary.Grants, grant)
	}
	return summary, nil
}
