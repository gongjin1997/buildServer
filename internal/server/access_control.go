package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

// Grants that end within this window are reported as expiring.
const grantExpiryNotice = 7 * 24 * time.Hour

func (s *Server) roleRoutes() {
	s.Handle("GET", "/api/bindings/candidates", "authenticated", false, false, s.grantCandidates)
	s.Handle("GET", "/api/roles", "authenticated", false, false, s.listRoles)
	s.Handle("POST", "/api/roles", "role.manage", false, false, s.saveRole)
	s.Handle("PUT", "/api/roles/{code}", "role.manage", false, false, s.saveRole)
	s.Handle("DELETE", "/api/roles/{code}", "role.manage", false, false, func(q *Request) (any, error) {
		code := q.R.PathValue("code")
		if _, ok := access.Catalog.Roles[code]; ok {
			return nil, invalid("内置角色不可删除")
		}
		role, err := s.DB.One(q.Context(), "SELECT id FROM custom_roles WHERE code=$1 AND deleted_at IS NULL", code)
		if err != nil {
			return nil, err
		}
		return s.deleteBusinessObject(q, "role", store.Int(role["id"]))
	})
	s.Handle("GET", "/api/bindings", "authenticated", false, false, s.listBindings)
	s.Handle("POST", "/api/bindings", "authenticated", false, false, s.createBindings)
	s.Handle("POST", "/api/bindings/batch", "authenticated", false, false, s.batchBindings)
	s.Handle("PUT", "/api/bindings/{id}", "authenticated", false, false, s.updateBinding)
	s.Handle("DELETE", "/api/bindings/{id}", "authenticated", false, false, s.revokeBinding)
}

func roleKey(code string, customID int64) string { return fmt.Sprintf("%s|%d", code, customID) }

func (s *Server) listRoles(q *Request) (any, error) {
	if !canManageBindings(q.User) {
		return nil, forbidden()
	}
	roles, e := s.roles(q.Context())
	if e != nil {
		return nil, e
	}
	// Grant counts span every project and namespace, so only platform-wide administrators see them.
	counting := q.User.Can("user.manage") || q.User.Can("role.manage")
	grants, accounts := map[string]int64{}, map[string]int64{}
	if counting {
		rows, err := s.DB.Query(q.Context(), `SELECT b.role,b.custom_role_id,COUNT(*) AS grants,COUNT(DISTINCT b.subject_id) AS accounts
			FROM role_bindings b JOIN users u ON u.id=b.subject_id AND u.deleted_at IS NULL
			WHERE b.subject_type='user' AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP) AND `+activeGrantScope+`
			GROUP BY b.role,b.custom_role_id`)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			key := roleKey(store.String(row["role"]), store.Int(row["custom_role_id"]))
			grants[key], accounts[key] = store.Int(row["grants"]), store.Int(row["accounts"])
		}
	}
	scope := q.R.URL.Query().Get("scope_type")
	items := []store.Row{}
	for _, r := range roles {
		effective := access.Sorted(r.EffectivePermissions())
		row := store.Row{"code": r.Code, "name": r.Name, "scope_type": r.Scope, "permissions": r.Permissions, "effective_permissions": effective,
			"permission_count": len(effective), "description": r.Description, "builtin": r.Builtin, "enabled": r.Enabled,
			"production_only": r.ProductionNamespaceOnly(), "retired": r.Retired, "capabilities": permissionLabels(r.EffectivePermissions())}
		// Older custom roles may still list operations that only the platform administrator performs.
		if ignored := ignoredPermissions(r); len(ignored) > 0 {
			row["ignored_permissions"] = ignored
		}
		if r.ID > 0 {
			row["id"] = r.ID
		}
		if counting {
			row["grant_count"], row["account_count"] = grants[roleKey(r.Code, r.ID)], accounts[roleKey(r.Code, r.ID)]
		}
		if (scope == "" || r.Scope == scope) && matchSearch(q, row, "name", "code", "description") {
			items = append(items, row)
		}
	}
	scopeOrder := map[string]int{"global": 0, "project": 1, "environment": 2, "namespace": 3}
	sort.Slice(items, func(i, j int) bool {
		left, right := scopeOrder[store.String(items[i]["scope_type"])], scopeOrder[store.String(items[j]["scope_type"])]
		if left != right {
			return left < right
		}
		if a, b := store.Bool(items[i]["builtin"]), store.Bool(items[j]["builtin"]); a != b {
			return a
		}
		return store.String(items[i]["code"]) < store.String(items[j]["code"])
	})
	result := store.Row{"items": items, "total": len(items)}
	if q.R.URL.Query().Has("limit") || q.R.URL.Query().Has("offset") {
		result = page(q, items)
	}
	result["permission_catalog"] = access.Catalog.Permissions
	result["permission_groups"] = access.Catalog.Groups
	return result, nil
}

func (s *Server) saveRole(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	creating := q.R.Method == "POST"
	code := strings.TrimSpace(store.String(m["code"]))
	if !creating {
		code = q.R.PathValue("code")
	}
	if _, builtin := access.Catalog.Roles[code]; builtin {
		if creating {
			return nil, invalid("角色编码与内置角色重复")
		}
		return nil, invalid("内置角色不可修改")
	}
	if !accountName.MatchString(code) {
		return nil, invalid("角色编码需为 2–32 位，可包含字母、数字、下划线、点、@ 和连字符，首位为字母或数字")
	}
	name, e := required(m, "name", 100)
	if e != nil {
		return nil, invalid("角色名称不能为空，且不超过 100 字")
	}
	description := strings.TrimSpace(store.String(m["description"]))
	if utf8.RuneCountInString(description) > 500 {
		return nil, invalid("角色说明不能超过 500 字")
	}
	scope := store.String(m["scope_type"])
	if scope != "global" && scope != "project" && scope != "namespace" {
		return nil, invalid("角色作用域无效")
	}
	var perms []string
	for _, code := range store.Strings(m["permissions"]) {
		if !slices.Contains(perms, code) {
			perms = append(perms, code)
		}
	}
	slices.Sort(perms)
	if len(perms) == 0 {
		return nil, invalid("请至少选择一项权限")
	}
	var retainedAdminOnly []string
	for _, code := range perms {
		p, ok := access.Catalog.Permissions[code]
		if !creating && p.AdminOnly {
			retainedAdminOnly = append(retainedAdminOnly, code)
			continue
		}
		if !ok || !p.Grantable || !access.Expand([]string{code}, scope)[code] {
			return nil, invalid("权限不适用于该作用域")
		}
		if !q.User.Can("platform.admin") && !q.User.Can(code) {
			return nil, forbidden()
		}
	}
	enabled := true
	if _, ok := m["enabled"]; ok {
		enabled = store.Bool(m["enabled"])
	}
	fields := store.Row{"name": name, "permissions": store.JSON(perms), "description": description, "enabled": enabled, "updated_at": now()}
	var id int64
	audit := store.Row{"object_name": name, "scope_type": scope}
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if creating {
			taken, err := store.Query(q.Context(), tx, "SELECT id FROM custom_roles WHERE code=$1 AND deleted_at IS NULL", code)
			if err != nil {
				return err
			}
			if len(taken) > 0 {
				return fail(409, "CONFLICT", "角色编码已存在")
			}
			fields["code"], fields["scope_type"] = code, scope
			if id, err = store.Insert(q.Context(), tx, "custom_roles", fields); err != nil {
				return err
			}
			audit["changed_fields"], audit["permissions_added"] = []string{"name", "description", "permissions", "enabled"}, perms
			return q.AuditTx(tx, "role.create", code, audit)
		}
		current, err := store.One(q.Context(), tx, "SELECT id,name,description,permissions,enabled FROM custom_roles WHERE code=$1 AND scope_type=$2 AND deleted_at IS NULL FOR UPDATE", code, scope)
		if err != nil {
			return err
		}
		id = store.Int(current["id"])
		if expected := store.Int(m["id"]); expected != 0 && expected != id {
			return conflict("该角色已回收或重建，请刷新")
		}
		var changed []string
		var values []settingChange
		if old := store.String(current["name"]); old != name {
			changed, values = append(changed, "name"), append(values, settingChange{"name", old, name})
		}
		if store.String(current["description"]) != description {
			changed = append(changed, "description")
		}
		before := store.Strings(current["permissions"])
		for _, code := range retainedAdminOnly {
			if !slices.Contains(before, code) {
				return invalid("此权限仅限平台管理员")
			}
		}
		var added, removed []string
		for _, code := range perms {
			if !slices.Contains(before, code) {
				added = append(added, code)
			}
		}
		for _, code := range before {
			if !slices.Contains(perms, code) {
				removed = append(removed, code)
			}
		}
		if len(added) > 0 || len(removed) > 0 {
			changed = append(changed, "permissions")
		}
		if old := store.Bool(current["enabled"]); old != enabled {
			changed, values = append(changed, "enabled"), append(values, settingChange{"enabled", old, enabled})
		}
		if len(changed) == 0 {
			return nil
		}
		audit["changed_fields"], audit["changes"], audit["permissions_added"], audit["permissions_removed"] = changed, values, added, removed
		if err := store.Update(q.Context(), tx, "custom_roles", id, fields); err != nil {
			return err
		}
		return q.AuditTx(tx, "role.update", code, audit)
	})
	if e != nil {
		return nil, e
	}
	return store.Row{"id": id, "code": code}, nil
}

func (s *Server) listBindings(q *Request) (any, error) {
	if !canManageBindings(q.User) {
		return nil, forbidden()
	}
	params := q.R.URL.Query()
	where := []string{"b.revoked_at IS NULL", "b.subject_type='user'", "(b.scope_type='global' OR p.id IS NOT NULL OR e.id IS NOT NULL OR n.id IS NOT NULL)"}
	args := []any{time.Now().Add(grantExpiryNotice)}
	arg := func(value any) string {
		args = append(args, value)
		return "$" + fmt.Sprint(len(args))
	}
	if id := q.Int("user_id"); id > 0 {
		where = append(where, "b.subject_id="+arg(id))
	}
	if role := params.Get("role"); role != "" {
		where = append(where, "b.role="+arg(role))
	}
	if scope := params.Get("scope_type"); scope != "" {
		if !slices.Contains(grantScopes, scope) {
			return nil, invalid("授权作用域无效")
		}
		where = append(where, "b.scope_type="+arg(scope))
	}
	if id := q.Int("scope_id"); id > 0 {
		where = append(where, "b.scope_id="+arg(id))
	}
	if id := q.Int("binding_id"); id > 0 {
		where = append(where, "b.id="+arg(id))
	}
	status := params.Get("status")
	if status != "" && !slices.Contains([]string{"active", "expiring", "expired", "disabled"}, status) {
		return nil, invalid("授权状态无效")
	}
	productionOnly := params.Get("production") == "1" || params.Get("production") == "true"
	rows, e := s.DB.Query(q.Context(), `SELECT b.id,b.subject_id,b.role,b.custom_role_id,b.scope_type,b.scope_id,b.limits,b.expires_at,b.created_at,b.note,
		u.username,u.display_name,u.enabled AS account_enabled,c.username AS created_by_name,
		COALESCE(p.name,e.name,n.name,'') AS scope_name,COALESCE(cl.name,'') AS cluster_name,
		CASE WHEN b.scope_type='environment' THEN (SELECT COUNT(*) FROM namespaces en JOIN clusters ec ON ec.id=en.cluster_id AND ec.deleted_at IS NULL
			WHERE en.environment_id=b.scope_id AND en.deleted_at IS NULL) ELSE 0 END AS namespace_count,
		(b.expires_at IS NOT NULL AND b.expires_at<=CURRENT_TIMESTAMP) AS expired,
		(b.expires_at IS NOT NULL AND b.expires_at>CURRENT_TIMESTAMP AND b.expires_at<=$1) AS expiring
		FROM role_bindings b JOIN users u ON u.id=b.subject_id AND u.deleted_at IS NULL
		LEFT JOIN users c ON c.id=b.created_by
		LEFT JOIN projects p ON b.scope_type='project' AND p.id=b.scope_id AND p.deleted_at IS NULL
		LEFT JOIN environments e ON b.scope_type='environment' AND e.id=b.scope_id AND e.deleted_at IS NULL
		LEFT JOIN namespaces n ON b.scope_type='namespace' AND n.id=b.scope_id AND n.deleted_at IS NULL
		LEFT JOIN clusters cl ON cl.id=n.cluster_id
		WHERE `+strings.Join(where, " AND ")+" ORDER BY b.id DESC", args...)
	if e != nil {
		return nil, e
	}
	roles, err := s.roles(q.Context())
	if err != nil {
		return nil, err
	}
	summary := store.Row{"total": 0, "active": 0, "expiring": 0, "expired": 0, "disabled": 0, "production": 0}
	out := []store.Row{}
	parsed := make([]access.Limits, len(rows))
	for i, r := range rows {
		parsed[i] = access.ParseLimits(r["limits"])
	}
	limitNames, err := s.limitNames(q.Context(), parsed)
	if err != nil {
		return nil, err
	}
	for i, r := range rows {
		scope, id := store.String(r["scope_type"]), store.Int(r["scope_id"])
		role := bindingRole(roles, r)
		r["role_name"] = role.Name
		r["production_only"] = role.ProductionNamespaceOnly()
		r["capabilities"] = permissionLabels(limitedPermissions(role.EffectivePermissions(), parsed[i]))
		r["limits"] = parsed[i]
		if text := limitsText(parsed[i], limitNames); text != "" {
			r["limits_text"] = text
		}
		soon := store.Bool(r["expiring"])
		production := productionTarget(q.User, scope, id)
		r["production_scope"] = production
		r["status"], r["expiring"] = "active", false
		if store.Bool(r["expired"]) {
			r["status"] = "expired"
		} else if !store.Bool(r["account_enabled"]) || !role.Enabled || !role.GrantableOn(scope) || role.ProductionNamespaceOnly() && !production {
			r["status"] = "disabled"
		} else {
			r["expiring"] = soon
		}
		r["can_revoke"] = canRevokeBinding(q.User, role, scope, id)
		r["can_update"] = r["can_revoke"] == true && store.String(r["role"]) != "platform_admin"
		delete(r, "expired")
		if !matchSearch(q, r, "username", "display_name", "role", "role_name", "scope_name", "cluster_name", "note") {
			continue
		}
		// Production grants: production-only roles and any grant whose target is production.
		production = production || role.ProductionNamespaceOnly() || slices.ContainsFunc(role.Permissions, func(code string) bool { return strings.HasPrefix(code, "production.") })
		r["production"] = production
		if production {
			summary["production"] = store.Int(summary["production"]) + 1
		}
		if productionOnly && !production {
			continue
		}
		summary["total"] = store.Int(summary["total"]) + 1
		summary[store.String(r["status"])] = store.Int(summary[store.String(r["status"])]) + 1
		if r["expiring"] == true {
			summary["expiring"] = store.Int(summary["expiring"]) + 1
		}
		if status == "" || r["status"] == status || status == "expiring" && r["expiring"] == true {
			out = append(out, r)
		}
	}
	result := page(q, out)
	result["summary"] = summary
	return result, nil
}

// ignoredPermissions lists permissions a custom role names that only the platform administrator holds.
func ignoredPermissions(role access.Role) []string {
	if role.Builtin {
		return nil
	}
	out := []string{}
	for _, code := range role.Permissions {
		if p, ok := access.Catalog.Permissions[code]; ok && p.AdminOnly {
			out = append(out, p.Label)
		}
	}
	return out
}

func grantExpiry(raw any) (any, error) {
	text := strings.TrimSpace(store.String(raw))
	if text == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, text)
	if err != nil || !t.After(time.Now()) {
		return nil, invalid("授权到期时间须晚于当前时间")
	}
	return t, nil
}

func grantNote(raw any) (string, error) {
	note := strings.TrimSpace(store.String(raw))
	if utf8.RuneCountInString(note) > 512 {
		return "", invalid("授权说明不能超过 512 字")
	}
	return note, nil
}

// grantItem is one role of a grant request, checked like a grant: the role, the scope type, the targets with their
// names, and the limits with their key.
type grantItem struct {
	role    access.Role
	scope   string
	targets []int64
	names   map[int64]string
	limits  access.Limits
	key     string
}

// Most roles a single request grants at once.
const maxGrantRoles = 20

// grantRequests lists the role grants of a create request: the grants list, or the single role of the older body.
func grantRequests(m store.Row) ([]store.Row, error) {
	raw, multi := m["grants"]
	if !multi {
		return []store.Row{m}, nil
	}
	for _, key := range []string{"role", "scope_type", "scope_id", "scope_ids", "limits"} {
		if _, ok := m[key]; ok {
			return nil, invalid("一次授予多个角色时，角色与授权范围只写在 grants 中")
		}
	}
	list := store.Array(raw)
	if len(list) == 0 {
		return nil, invalid("请选择要授予的角色")
	}
	if len(list) > maxGrantRoles {
		return nil, invalid(fmt.Sprintf("一次最多授予 %d 个角色", maxGrantRoles))
	}
	items := make([]store.Row, 0, len(list))
	for _, value := range list {
		item := store.Object(value)
		if item == nil {
			return nil, invalid("授权项格式无效")
		}
		if err := only(item, "role", "scope_type", "scope_id", "scope_ids", "limits"); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// grantItem checks one role grant of a create request: the role can be granted on the scope type, at most 50 targets
// that all exist and accept the role, and limits that fit the role and targets.
func (s *Server) grantItem(ctx context.Context, p *access.Principal, roles map[string]access.Role, m store.Row) (grantItem, error) {
	role, ok := roles[store.String(m["role"])]
	scope := store.String(m["scope_type"])
	if !ok || !role.Enabled || !role.GrantableOn(scope) {
		if ok && role.Name != "" {
			return grantItem{}, invalid("「" + role.Name + "」与授权作用域不匹配")
		}
		return grantItem{}, invalid("角色与授权作用域不匹配")
	}
	if role.Retired {
		return grantItem{}, invalid("「" + role.Name + "」已停用，不能再授予")
	}
	var targets []int64
	if raw, batch := m["scope_ids"]; batch && scope != "global" {
		for _, value := range store.Array(raw) {
			id := store.Int(value)
			if id <= 0 {
				return grantItem{}, invalid("授权对象编号无效")
			}
			if !slices.Contains(targets, id) {
				targets = append(targets, id)
			}
		}
	} else {
		targets = []int64{store.Int(m["scope_id"])}
	}
	if len(targets) == 0 {
		return grantItem{}, invalid("请为「" + role.Name + "」选择授权对象")
	}
	if len(targets) > 50 {
		return grantItem{}, invalid("一次最多选择 50 个授权对象")
	}
	item := grantItem{role: role, scope: scope, targets: targets, names: map[int64]string{}}
	for _, sid := range targets {
		target, err := s.grantTarget(ctx, p, role, scope, sid)
		if err != nil {
			return grantItem{}, err
		}
		item.names[sid] = grantScopeName(target, scope)
	}
	limits, err := s.grantLimits(ctx, s.DB.SQL, m["limits"], scope, targets, role)
	if err != nil {
		return grantItem{}, err
	}
	item.limits, item.key = limits, limitsKey(limits)
	return item, nil
}

// grantTarget checks that a role can be granted on one target: the caller may grant it there, the target exists and a
// production-only role goes to a production target. It returns the target (nil for the whole platform).
func (s *Server) grantTarget(ctx context.Context, p *access.Principal, role access.Role, scope string, id int64) (store.Row, error) {
	if !canGrantRole(p, role, scope, id) {
		return nil, forbidden()
	}
	var target store.Row
	if scope != "global" {
		var err error
		if target, err = s.get(ctx, scope+"s", id); err != nil {
			return nil, err
		}
	}
	if role.ProductionNamespaceOnly() && !productionTarget(p, scope, id) {
		return nil, invalid("「" + role.Name + "」只能授予生产环境或生产命名空间：" + grantScopeName(target, scope) + " 不是生产")
	}
	return target, nil
}

// lockGrantRole holds a custom role while grants of it are written and checks it still has the permissions the
// request was checked with. It returns the custom_role_id to store (nil for a built-in role).
func lockGrantRole(ctx context.Context, tx *sql.Tx, role access.Role) (any, error) {
	if role.ID <= 0 {
		return nil, nil
	}
	current, err := store.One(ctx, tx, "SELECT permissions FROM custom_roles WHERE id=$1 AND code=$2 AND enabled=TRUE AND deleted_at IS NULL FOR UPDATE", role.ID, role.Code)
	if err != nil || store.Digest(store.Strings(current["permissions"])) != store.Digest(role.Permissions) {
		return nil, conflict("角色已变化，请刷新后重新授权")
	}
	return role.ID, nil
}

// grantIdentity finds the grants of an account with one role, target and limits: the unique identity, which revoked
// and expired grants keep.
const grantIdentity = `SELECT id,(revoked_at IS NULL AND (expires_at IS NULL OR expires_at>CURRENT_TIMESTAMP)) AS active FROM role_bindings
	WHERE subject_type='user' AND subject_id=$1 AND role=$2 AND scope_type=$3 AND scope_id=$4
	AND (custom_role_id=$5 OR (custom_role_id IS NULL AND $5 IS NULL)) AND limits_key=$6`

// errGrantPreview rolls back a grant preview after it has run the same checks and duplicate detection as a grant.
var errGrantPreview = errors.New("grant preview")

// createBindings grants roles to one or more accounts: one role on one or more targets of one scope type (role,
// scope_type, scope_id or scope_ids, limits), or several roles at once (grants, each with its own scope type, targets
// and limits); accounts, expiry and note are shared. Combinations an account already holds are reported as skipped;
// reactivating a revoked or expired grant keeps its audit identity. Everything runs in one transaction; with preview
// set it is rolled back, so the form shows precisely what would be created.
func (s *Server) createBindings(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	note, e := grantNote(m["note"])
	if e != nil {
		return nil, e
	}
	preview := store.Bool(m["preview"])
	var subjects []int64
	if raw, batch := m["subject_ids"]; batch {
		for _, value := range store.Array(raw) {
			id := store.Int(value)
			if id <= 0 {
				return nil, invalid("账号编号无效")
			}
			if !slices.Contains(subjects, id) {
				subjects = append(subjects, id)
			}
		}
	} else if id := max(store.Int(m["subject_id"]), store.Int(m["user_id"])); id > 0 {
		subjects = append(subjects, id)
	}
	if len(subjects) == 0 {
		return nil, invalid("请选择要授权的账号")
	}
	if len(subjects) > 100 {
		return nil, invalid("一次最多为 100 个账号授权")
	}
	requests, e := grantRequests(m)
	if e != nil {
		return nil, e
	}
	roles, e := s.roles(q.Context())
	if e != nil {
		return nil, e
	}
	items := make([]grantItem, 0, len(requests))
	seen := map[string]bool{}
	pairs := 0
	for _, request := range requests {
		item, err := s.grantItem(q.Context(), q.User, roles, request)
		if err != nil {
			return nil, err
		}
		// One role on one scope type with the same limits is one item; two would only skip each other.
		identity := roleKey(item.role.Code, item.role.ID) + "|" + item.scope + "|" + item.key
		if seen[identity] {
			return nil, invalid("「" + item.role.Name + "」在同一授权范围类型中出现了两次，请合并为一项")
		}
		seen[identity] = true
		pairs += len(subjects) * len(item.targets)
		items = append(items, item)
	}
	if pairs > 500 {
		return nil, invalid("一次最多创建 500 条授权，请分批授权")
	}
	expires, e := grantExpiry(m["expires_at"])
	if e != nil {
		return nil, e
	}
	placeholders, ids := make([]string, len(subjects)), make([]any, len(subjects))
	for i, id := range subjects {
		placeholders[i], ids[i] = fmt.Sprintf("$%d", i+1), id
	}
	accountQuery := "SELECT id,username,enabled FROM users WHERE id IN (" + strings.Join(placeholders, ",") + ") AND deleted_at IS NULL ORDER BY id"
	type created struct {
		id      int64
		account store.Row
		item    *grantItem
		scopeID int64
	}
	var granted []created
	skipped := []contracts.BindingSkipped{}
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		ctx := q.Context()
		for _, item := range items {
			if item.scope == "global" {
				continue
			}
			for _, sid := range item.targets {
				if _, err := store.One(ctx, tx, "SELECT id FROM "+item.scope+"s WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", sid); err != nil {
					return err
				}
			}
		}
		accounts, err := store.Query(ctx, tx, accountQuery+" FOR UPDATE", ids...)
		if err != nil {
			return err
		}
		if len(accounts) != len(subjects) {
			if len(subjects) == 1 {
				return missing()
			}
			return invalid("部分账号不存在或已删除，请刷新后重试")
		}
		for _, account := range accounts {
			if !store.Bool(account["enabled"]) {
				return invalid("只能向启用的账号授权：" + store.String(account["username"]))
			}
		}
		customIDs := make([]any, len(items))
		for i, item := range items {
			if customIDs[i], err = lockGrantRole(ctx, tx, item.role); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "LOCK TABLE role_bindings IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		for i := range items {
			item := &items[i]
			limitsJSON := store.JSON(item.limits)
			for _, sid := range item.targets {
				for _, account := range accounts {
					uid := store.Int(account["id"])
					rows, err := store.Query(ctx, tx, grantIdentity, uid, item.role.Code, item.scope, sid, customIDs[i], item.key)
					if err != nil {
						return err
					}
					values := store.Row{"expires_at": expires, "created_by": q.User.ID(), "created_at": now(), "note": note}
					if len(rows) != 0 {
						id := store.Int(rows[0]["id"])
						if store.Bool(rows[0]["active"]) {
							skipped = append(skipped, contracts.BindingSkipped{SubjectID: uid, Username: store.String(account["username"]),
								Role: item.role.Code, RoleName: item.role.Name, ScopeType: item.scope, ScopeID: sid, ScopeName: item.names[sid]})
							continue
						}
						values["revoked_at"] = nil
						if err = store.Update(ctx, tx, "role_bindings", id, values); err != nil {
							return err
						}
						granted = append(granted, created{id, account, item, sid})
						continue
					}
					values["subject_type"], values["subject_id"], values["role"] = "user", uid, item.role.Code
					values["custom_role_id"] = customIDs[i]
					values["scope_type"], values["scope_id"] = item.scope, sid
					values["limits"], values["limits_key"] = limitsJSON, item.key
					id, err := store.Insert(ctx, tx, "role_bindings", values)
					if err != nil {
						return err
					}
					granted = append(granted, created{id, account, item, sid})
				}
			}
		}
		if preview {
			return errGrantPreview
		}
		if len(granted) == 0 {
			switch {
			case len(items) > 1:
				return conflict("所选账号均已有这些角色授权")
			case len(subjects) == 1 && len(items[0].targets) == 1:
				return conflict("此账号已有同一范围的角色授权")
			}
			return conflict("所选账号均已有此范围的角色授权")
		}
		for _, grant := range granted {
			item := grant.item
			fields := store.Row{"object_name": store.String(grant.account["username"]) + " · " + item.role.Name,
				"user_id": grant.account["id"], "role": item.role.Code, "scope_type": item.scope, "scope_id": grant.scopeID, "scope_name": item.names[grant.scopeID]}
			if !item.limits.Empty() {
				fields["limits"] = item.limits
			}
			if err := q.AuditTx(tx, "binding.create", grant.id, fields); err != nil {
				return err
			}
		}
		return nil
	})
	if e != nil && !errors.Is(e, errGrantPreview) {
		return nil, e
	}
	result := contracts.BindingCreated{IDs: []int64{}, Created: len(granted), Skipped: skipped, Preview: preview}
	if !preview {
		for _, grant := range granted {
			result.IDs = append(result.IDs, grant.id)
		}
		result.ID = result.IDs[0]
	}
	return result, nil
}

// batchBindings renews or revokes up to 100 grants in one transaction, auditing each one. Renewal either extends each
// grant by a number of days from its current expiry (or from now, once expired) or sets one expiry for all of them.
func (s *Server) batchBindings(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	if e = only(m, "action", "ids", "days", "expires_at"); e != nil {
		return nil, e
	}
	action := store.String(m["action"])
	if action != "renew" && action != "revoke" {
		return nil, invalid("批量操作无效")
	}
	var ids []int64
	for _, value := range store.Array(m["ids"]) {
		if id := store.Int(value); id > 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > 100 {
		return nil, invalid("请选择 1–100 条授权")
	}
	days := store.Int(m["days"])
	_, setExpiry := m["expires_at"]
	var expiry any
	if action == "renew" {
		if (days > 0) == setExpiry || days < 0 || days > 3650 {
			return nil, invalid("续期请选择延长天数（1–3650）或指定到期时间")
		}
		if setExpiry {
			if expiry, e = grantExpiry(m["expires_at"]); e != nil {
				return nil, e
			}
		}
	}
	roles, e := s.roles(q.Context())
	if e != nil {
		return nil, e
	}
	result := contracts.BindingBatchResult{Skipped: []contracts.BindingBatchSkipped{}}
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		ctx := q.Context()
		marks, args := make([]string, len(ids)), make([]any, len(ids))
		for i, id := range ids {
			marks[i], args[i] = fmt.Sprintf("$%d", i+1), id
		}
		rows, err := store.Query(ctx, tx, `SELECT b.*,u.username FROM role_bindings b JOIN users u ON u.id=b.subject_id
			WHERE b.id IN (`+strings.Join(marks, ",")+`) AND b.subject_type='user' AND b.revoked_at IS NULL ORDER BY b.id FOR UPDATE OF b`, args...)
		if err != nil {
			return err
		}
		found := map[int64]store.Row{}
		for _, row := range rows {
			found[store.Int(row["id"])] = row
		}
		for _, id := range ids {
			binding := found[id]
			if binding == nil {
				result.Skipped = append(result.Skipped, contracts.BindingBatchSkipped{ID: id, Reason: "授权不存在或已撤销"})
				continue
			}
			if store.String(binding["role"]) == "platform_admin" {
				result.Skipped = append(result.Skipped, contracts.BindingBatchSkipped{ID: id, Reason: "平台管理员身份请在账号中维护"})
				continue
			}
			scope, sid := store.String(binding["scope_type"]), store.Int(binding["scope_id"])
			role := bindingRole(roles, binding)
			if !canRevokeBinding(q.User, role, scope, sid) {
				return forbidden()
			}
			var target store.Row
			if scope != "global" {
				target, _ = store.One(ctx, tx, "SELECT * FROM "+scope+"s WHERE id=$1", sid)
			}
			roleName := role.Name
			if roleName == "" {
				roleName = store.String(binding["role"])
			}
			detail := store.Row{"object_name": store.String(binding["username"]) + " · " + roleName, "user_id": binding["subject_id"], "role": store.String(binding["role"]),
				"scope_type": scope, "scope_id": sid, "scope_name": grantScopeName(target, scope), "batch": true}
			if action == "revoke" {
				if _, err := tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE id=$1 AND revoked_at IS NULL", id); err != nil {
					return err
				}
				if err := q.AuditTx(tx, "binding.revoke", id, detail); err != nil {
					return err
				}
				result.Updated++
				continue
			}
			// Queries return timestamps as RFC 3339 text.
			var old any
			current, parseErr := time.Parse(time.RFC3339, store.String(binding["expires_at"]))
			hasExpiry := parseErr == nil
			if hasExpiry {
				old = current.UTC().Format(time.RFC3339)
			}
			next := expiry
			if days > 0 {
				if !hasExpiry {
					result.Skipped = append(result.Skipped, contracts.BindingBatchSkipped{ID: id, Reason: "长期有效，无需续期"})
					continue
				}
				base := time.Now()
				if current.After(base) {
					base = current
				}
				next = base.Add(time.Duration(days) * 24 * time.Hour)
			}
			var nextText any
			if next != nil {
				nextText = next.(time.Time).UTC().Format(time.RFC3339)
			}
			if nextText == old {
				result.Skipped = append(result.Skipped, contracts.BindingBatchSkipped{ID: id, Reason: "有效期未变化"})
				continue
			}
			if err := store.Update(ctx, tx, "role_bindings", id, store.Row{"expires_at": next}); err != nil {
				return err
			}
			detail["changed_fields"], detail["changes"] = []string{"expires_at"}, []settingChange{{"expires_at", old, nextText}}
			if err := q.AuditTx(tx, "binding.update", id, detail); err != nil {
				return err
			}
			result.Updated++
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	return result, nil
}

// updateBinding edits one grant: its role, where it applies (scope type, target and limits), its expiry and its note.
// The account stays the same. A new role, target or limits are checked just like a new grant, and the old grant
// within the same boundary as revoking it; editing only the expiry or note keeps that revoke boundary. The audit names
// each changed field with readable values. If the edited grant equals another grant of the account, an active one is a
// conflict. A revoked or expired one (the identity is unique, revoked rows included) is taken over: it becomes active
// with the edited values, the edited grant is revoked, and both are audited. With preview set, the edit runs completely
// and is rolled back, so the form can show its effect.
func (s *Server) updateBinding(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	for _, key := range []string{"subject_id", "subject_ids", "user_id"} {
		if _, ok := m[key]; ok {
			return nil, invalid("授权的账号不能修改；如需授予其他账号，请新增授权")
		}
	}
	if e = only(m, "expires_at", "note", "role", "scope_type", "scope_id", "limits", "preview"); e != nil {
		return nil, e
	}
	_, setExpiry := m["expires_at"]
	_, setNote := m["note"]
	expires, e := grantExpiry(m["expires_at"])
	if e != nil {
		return nil, e
	}
	note, e := grantNote(m["note"])
	if e != nil {
		return nil, e
	}
	preview := store.Bool(m["preview"])
	ctx := q.Context()
	roles, e := s.roles(ctx)
	if e != nil {
		return nil, e
	}
	binding, e := s.DB.One(ctx, "SELECT * FROM role_bindings WHERE id=$1 AND revoked_at IS NULL AND subject_type='user'", q.ID())
	if e != nil {
		return nil, e
	}
	if store.String(binding["role"]) == "platform_admin" {
		return nil, invalid("请从账号页面管理平台管理员身份")
	}
	oldRole := bindingRole(roles, binding)
	oldCode, oldCustom := store.String(binding["role"]), store.Int(binding["custom_role_id"])
	oldScope, oldSid := store.String(binding["scope_type"]), store.Int(binding["scope_id"])
	oldLimits, oldKey := access.ParseLimits(binding["limits"]), store.String(binding["limits_key"])
	if !canRevokeBinding(q.User, oldRole, oldScope, oldSid) {
		return nil, forbidden()
	}
	var oldTarget store.Row
	if oldScope != "global" {
		if oldTarget, e = s.get(ctx, oldScope+"s", oldSid); e != nil {
			return nil, e
		}
	}

	// The grant after the edit; omitted fields keep their values.
	role, code, custom := oldRole, oldCode, oldCustom
	if _, set := m["role"]; set {
		var ok bool
		if role, ok = roles[strings.TrimSpace(store.String(m["role"]))]; !ok {
			return nil, invalid("所选角色不存在，请刷新后重试")
		}
		code, custom = role.Code, role.ID
	}
	scope, sid := oldScope, oldSid
	if _, set := m["scope_type"]; set {
		if scope = store.String(m["scope_type"]); !slices.Contains(grantScopes, scope) {
			return nil, invalid("授权作用域无效")
		}
	}
	if _, set := m["scope_id"]; set {
		sid = store.Int(m["scope_id"])
	} else if scope != oldScope {
		sid = 0
	}
	if scope == "global" {
		sid = 0
	} else if sid <= 0 {
		return nil, invalid("请选择授权对象")
	}
	limits := oldLimits
	if raw, set := m["limits"]; set {
		if limits, e = readLimits(raw); e != nil {
			return nil, e
		}
	}
	key := limitsKey(limits)
	// A new role, target or limits make a different grant: check it like a new one.
	moved := code != oldCode || custom != oldCustom || scope != oldScope || sid != oldSid || key != oldKey
	target := oldTarget
	if moved {
		if role.Code == "" {
			return nil, invalid("此授权的角色已删除，请改选其他角色")
		}
		if !role.Enabled || !role.GrantableOn(scope) {
			return nil, invalid("「" + role.Name + "」与授权作用域不匹配")
		}
		if role.Retired {
			return nil, invalid("「" + role.Name + "」已停用，不能再授予")
		}
		if target, e = s.grantTarget(ctx, q.User, role, scope, sid); e != nil {
			return nil, e
		}
		if e = checkLimits(ctx, s.DB.SQL, limits, scope, []int64{sid}, role); e != nil {
			return nil, e
		}
	} else if oldRole.Code == "" {
		return nil, conflict("此授权的角色已删除，请撤销后重新授权")
	}

	text := func(value string) *string { return &value }
	changes := []contracts.BindingChange{}
	if code != oldCode || custom != oldCustom {
		from := oldRole.Name
		if from == "" {
			from = oldCode
		}
		changes = append(changes, contracts.BindingChange{Field: "role", From: text(from), To: text(role.Name)})
	}
	if scope != oldScope || sid != oldSid {
		changes = append(changes, contracts.BindingChange{Field: "scope", From: text(s.grantScopeLabel(ctx, oldScope, oldTarget)), To: text(s.grantScopeLabel(ctx, scope, target))})
	}
	if key != oldKey {
		names, err := s.limitNames(ctx, []access.Limits{oldLimits, limits})
		if err != nil {
			return nil, err
		}
		changes = append(changes, contracts.BindingChange{Field: "limits", From: text(limitsText(oldLimits, names)), To: text(limitsText(limits, names))})
	}
	values := store.Row{}
	var oldExpiry, nextExpiry *string
	if current := store.String(binding["expires_at"]); current != "" {
		oldExpiry = &current
	}
	if expires != nil {
		nextExpiry = text(expires.(time.Time).UTC().Format(time.RFC3339))
	}
	if setExpiry && store.String(oldExpiry) != store.String(nextExpiry) {
		values["expires_at"] = expires
		changes = append(changes, contracts.BindingChange{Field: "expires_at", From: oldExpiry, To: nextExpiry})
	}
	if previous := store.String(binding["note"]); setNote && note != previous {
		values["note"] = note
		changes = append(changes, contracts.BindingChange{Field: "note", From: text(previous), To: text(note)})
	}
	result := contracts.BindingUpdated{ID: q.ID(), Changes: changes, Preview: preview}
	if len(changes) == 0 {
		return result, nil
	}
	changed := make([]string, len(changes))
	for i, change := range changes {
		changed[i] = change.Field
	}

	snapshot := bindingSnapshot(binding)
	e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		// Grants are written under one table lock, so two edits or grants cannot both take the same identity.
		if _, err := tx.ExecContext(ctx, "LOCK TABLE role_bindings IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		current, err := store.One(ctx, tx, "SELECT * FROM role_bindings WHERE id=$1 FOR UPDATE", q.ID())
		if err != nil {
			return err
		}
		if current["revoked_at"] != nil || bindingSnapshot(current) != snapshot {
			return conflict("此授权刚被其他操作修改，请刷新后重试")
		}
		account, err := store.One(ctx, tx, "SELECT id,username,enabled FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", current["subject_id"])
		if err != nil {
			return err
		}
		username := store.String(account["username"])
		detail := store.Row{"object_name": username + " · " + role.Name, "user_id": account["id"], "role": code,
			"scope_type": scope, "scope_id": sid, "scope_name": grantScopeName(target, scope), "changed_fields": changed, "changes": changes}
		if !moved {
			if err := store.Update(ctx, tx, "role_bindings", q.ID(), values); err != nil {
				return err
			}
			if err := q.AuditTx(tx, "binding.update", q.ID(), detail); err != nil {
				return err
			}
			if preview {
				return errGrantPreview
			}
			return nil
		}
		if !store.Bool(account["enabled"]) {
			return invalid("只能向启用的账号授权：" + username)
		}
		if scope != "global" {
			if _, err := store.One(ctx, tx, "SELECT id FROM "+scope+"s WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", sid); err != nil {
				return err
			}
		}
		customID, err := lockGrantRole(ctx, tx, role)
		if err != nil {
			return err
		}
		values["role"], values["custom_role_id"], values["scope_type"], values["scope_id"] = code, customID, scope, sid
		values["limits"], values["limits_key"] = store.JSON(limits), key
		same, err := store.Query(ctx, tx, grantIdentity+" AND id<>$7", current["subject_id"], code, scope, sid, customID, key, q.ID())
		if err != nil {
			return err
		}
		if len(same) == 0 {
			if err := store.Update(ctx, tx, "role_bindings", q.ID(), values); err != nil {
				return err
			}
			if err := q.AuditTx(tx, "binding.update", q.ID(), detail); err != nil {
				return err
			}
		} else {
			if store.Bool(same[0]["active"]) {
				return fail(409, "CONFLICT", "该账号已有相同的授权")
			}
			// Take over the earlier grant: it carries the edited grant on, from its granter and grant time, with the
			// edited expiry and note.
			other := store.Int(same[0]["id"])
			values["revoked_at"], values["created_by"], values["created_at"] = nil, current["created_by"], current["created_at"]
			if _, edited := values["expires_at"]; !edited {
				values["expires_at"] = current["expires_at"]
			}
			if _, edited := values["note"]; !edited {
				values["note"] = store.String(current["note"])
			}
			if err := store.Update(ctx, tx, "role_bindings", other, values); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE id=$1", q.ID()); err != nil {
				return err
			}
			detail["replaces"] = q.ID()
			if err := q.AuditTx(tx, "binding.update", other, detail); err != nil {
				return err
			}
			oldName := oldRole.Name
			if oldName == "" {
				oldName = oldCode
			}
			if err := q.AuditTx(tx, "binding.revoke", q.ID(), store.Row{"object_name": username + " · " + oldName, "user_id": account["id"], "role": oldCode,
				"scope_type": oldScope, "scope_id": oldSid, "scope_name": grantScopeName(oldTarget, oldScope), "changed_fields": changed, "changes": changes,
				"replaced_by": other}); err != nil {
				return err
			}
			result.ID, result.ReplacedID = other, q.ID()
		}
		if preview {
			return errGrantPreview
		}
		return nil
	})
	if e != nil && !errors.Is(e, errGrantPreview) {
		return nil, e
	}
	return result, nil
}

// bindingSnapshot fingerprints what an edit reads from a grant, so the write can tell whether it changed meanwhile.
func bindingSnapshot(row store.Row) string {
	return store.Digest([]string{store.String(row["role"]), store.String(row["custom_role_id"]), store.String(row["scope_type"]), store.String(row["scope_id"]),
		store.String(row["limits_key"]), store.String(row["expires_at"]), store.String(row["note"])})
}

// grantScopeLabel says where a grant applies, as the grant list shows it: "全平台", "项目 · 结算", "环境 · SIT15" or
// "命名空间 · cce-a / apps".
func (s *Server) grantScopeLabel(ctx context.Context, scope string, target store.Row) string {
	if scope == "global" {
		return grantScopeName(target, scope)
	}
	name := grantScopeName(target, scope)
	if scope == "namespace" {
		if cluster, err := s.DB.One(ctx, "SELECT name FROM clusters WHERE id=$1", target["cluster_id"]); err == nil && store.String(cluster["name"]) != "" {
			name = store.String(cluster["name"]) + " / " + name
		}
	}
	return map[string]string{"project": "项目", "environment": "环境", "namespace": "命名空间"}[scope] + " · " + name
}

func (s *Server) revokeBinding(q *Request) (any, error) {
	r, e := s.DB.One(q.Context(), "SELECT * FROM role_bindings WHERE id=$1 AND revoked_at IS NULL", q.ID())
	if e != nil {
		return nil, e
	}
	if store.String(r["role"]) == "platform_admin" {
		return nil, invalid("请从账号页面管理平台管理员身份")
	}
	scope := store.String(r["scope_type"])
	roles, e := s.roles(q.Context())
	if e != nil {
		return nil, e
	}
	if !canRevokeBinding(q.User, bindingRole(roles, r), scope, store.Int(r["scope_id"])) {
		return nil, forbidden()
	}
	role := bindingRole(roles, r)
	sid, uid := store.Int(r["scope_id"]), store.Int(r["subject_id"])
	var target store.Row
	if scope != "global" {
		target, _ = s.get(q.Context(), scope+"s", sid)
	}
	account, _ := s.get(q.Context(), "users", uid)
	names := []string{}
	if username := store.String(account["username"]); username != "" {
		names = append(names, username)
	}
	if role.Name != "" {
		names = append(names, role.Name)
	}
	return nil, s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		result, err := tx.ExecContext(q.Context(), "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE id=$1 AND revoked_at IS NULL", q.ID())
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			return conflict("该授权已撤销")
		}
		return q.AuditTx(tx, "binding.revoke", q.ID(), store.Row{"object_name": strings.Join(names, " · "), "user_id": uid,
			"role": store.String(r["role"]), "scope_type": scope, "scope_id": sid, "scope_name": grantScopeName(target, scope)})
	})
}
