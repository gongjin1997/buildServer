package server

import (
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"swr.local/swr-builder/internal/access"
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
			"permission_count": len(effective), "description": r.Description, "builtin": r.Builtin, "enabled": r.Enabled}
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
	scopeOrder := map[string]int{"global": 0, "project": 1, "namespace": 2}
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
	where := []string{"b.revoked_at IS NULL", "b.subject_type='user'", "(b.scope_type='global' OR p.id IS NOT NULL OR n.id IS NOT NULL)"}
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
		if scope != "global" && scope != "project" && scope != "namespace" {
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
	rows, e := s.DB.Query(q.Context(), `SELECT b.id,b.subject_id,b.role,b.custom_role_id,b.scope_type,b.scope_id,b.expires_at,b.created_at,b.note,
		u.username,u.display_name,u.enabled AS account_enabled,c.username AS created_by_name,
		COALESCE(p.name,n.name,'') AS scope_name,COALESCE(cl.name,'') AS cluster_name,
		(b.expires_at IS NOT NULL AND b.expires_at<=CURRENT_TIMESTAMP) AS expired,
		(b.expires_at IS NOT NULL AND b.expires_at>CURRENT_TIMESTAMP AND b.expires_at<=$1) AS expiring
		FROM role_bindings b JOIN users u ON u.id=b.subject_id AND u.deleted_at IS NULL
		LEFT JOIN users c ON c.id=b.created_by
		LEFT JOIN projects p ON b.scope_type='project' AND p.id=b.scope_id AND p.deleted_at IS NULL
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
	summary := store.Row{"total": 0, "active": 0, "expiring": 0, "expired": 0, "disabled": 0}
	out := []store.Row{}
	for _, r := range rows {
		scope, id := store.String(r["scope_type"]), store.Int(r["scope_id"])
		if !q.User.Can("user.manage") && !q.User.Can("role.manage") && !q.User.In(scope, id, scope+".member.manage") {
			continue
		}
		role := bindingRole(roles, r)
		r["role_name"] = role.Name
		soon := store.Bool(r["expiring"])
		r["production_scope"] = scope == "namespace" && q.User.ProductionNamespaces[id]
		r["status"], r["expiring"] = "active", false
		if store.Bool(r["expired"]) {
			r["status"] = "expired"
		} else if !store.Bool(r["account_enabled"]) || !role.Enabled || role.ProductionNamespaceOnly() && !q.User.ProductionNamespaces[id] {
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

// createBindings grants one role on one scope to one or more accounts. Accounts that already hold the
// grant are reported as skipped; reactivating a revoked or expired grant keeps its audit identity.
func (s *Server) createBindings(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	note, e := grantNote(m["note"])
	if e != nil {
		return nil, e
	}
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
	roles, e := s.roles(q.Context())
	if e != nil {
		return nil, e
	}
	role, ok := roles[store.String(m["role"])]
	scope, sid := store.String(m["scope_type"]), store.Int(m["scope_id"])
	if !ok || !role.Enabled || role.Scope != scope {
		return nil, invalid("角色与授权作用域不匹配")
	}
	if role.ProductionNamespaceOnly() && !q.User.ProductionNamespaces[sid] {
		return nil, invalid("该角色只可授予生产命名空间")
	}
	if !canGrantRole(q.User, role, scope, sid) {
		return nil, forbidden()
	}
	var target store.Row
	if scope != "global" {
		if target, e = s.get(q.Context(), scope+"s", sid); e != nil {
			return nil, e
		}
	}
	scopeName := grantScopeName(target, scope)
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
	}
	var granted []created
	var skipped []store.Row
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		ctx := q.Context()
		if scope != "global" {
			if _, err := store.One(ctx, tx, "SELECT id FROM "+scope+"s WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", sid); err != nil {
				return err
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
		var customID any
		if role.ID > 0 {
			current, err := store.One(ctx, tx, "SELECT permissions FROM custom_roles WHERE id=$1 AND code=$2 AND enabled=TRUE AND deleted_at IS NULL FOR UPDATE", role.ID, role.Code)
			if err != nil || store.Digest(store.Strings(current["permissions"])) != store.Digest(role.Permissions) {
				return conflict("角色已变化，请刷新后重新授权")
			}
			customID = role.ID
		}
		if _, err := tx.ExecContext(ctx, "LOCK TABLE role_bindings IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		for _, account := range accounts {
			uid := store.Int(account["id"])
			rows, err := store.Query(ctx, tx, "SELECT id,(revoked_at IS NULL AND (expires_at IS NULL OR expires_at>CURRENT_TIMESTAMP)) AS active FROM role_bindings WHERE subject_type='user' AND subject_id=$1 AND role=$2 AND scope_type=$3 AND scope_id=$4 AND (custom_role_id=$5 OR (custom_role_id IS NULL AND $5 IS NULL))", uid, role.Code, scope, sid, customID)
			if err != nil {
				return err
			}
			values := store.Row{"expires_at": expires, "created_by": q.User.ID(), "created_at": now(), "note": note}
			if len(rows) != 0 {
				id := store.Int(rows[0]["id"])
				if store.Bool(rows[0]["active"]) {
					skipped = append(skipped, store.Row{"subject_id": uid, "username": account["username"]})
					continue
				}
				values["revoked_at"] = nil
				if err = store.Update(ctx, tx, "role_bindings", id, values); err != nil {
					return err
				}
				granted = append(granted, created{id, account})
				continue
			}
			values["subject_type"], values["subject_id"], values["role"] = "user", uid, role.Code
			values["custom_role_id"] = customID
			values["scope_type"], values["scope_id"] = scope, sid
			id, err := store.Insert(ctx, tx, "role_bindings", values)
			if err != nil {
				return err
			}
			granted = append(granted, created{id, account})
		}
		if len(granted) == 0 {
			if len(subjects) == 1 {
				return conflict("此账号已有同一范围的角色授权")
			}
			return conflict("所选账号均已有此范围的角色授权")
		}
		for _, grant := range granted {
			if err := q.AuditTx(tx, "binding.create", grant.id, store.Row{"object_name": store.String(grant.account["username"]) + " · " + role.Name,
				"user_id": grant.account["id"], "role": role.Code, "scope_type": scope, "scope_id": sid, "scope_name": scopeName}); err != nil {
				return err
			}
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	result := store.Row{"id": granted[0].id, "ids": []int64{}, "created": len(granted), "skipped": skipped}
	for _, grant := range granted {
		result["ids"] = append(result["ids"].([]int64), grant.id)
	}
	if skipped == nil {
		result["skipped"] = []store.Row{}
	}
	return result, nil
}

// updateBinding changes a grant's expiry or note within the same delegation boundary as revoking it.
func (s *Server) updateBinding(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	if e = only(m, "expires_at", "note"); e != nil {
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
	roles, e := s.roles(q.Context())
	if e != nil {
		return nil, e
	}
	var binding, account store.Row
	var role access.Role
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		ctx := q.Context()
		var err error
		binding, err = store.One(ctx, tx, "SELECT * FROM role_bindings WHERE id=$1 AND revoked_at IS NULL AND subject_type='user' FOR UPDATE", q.ID())
		if err != nil {
			return err
		}
		if store.String(binding["role"]) == "platform_admin" {
			return invalid("请从账号页面管理平台管理员身份")
		}
		scope, sid := store.String(binding["scope_type"]), store.Int(binding["scope_id"])
		if role = bindingRole(roles, binding); role.Code == "" {
			return conflict("此授权的角色已删除，请撤销后重新授权")
		}
		if !canRevokeBinding(q.User, role, scope, sid) {
			return forbidden()
		}
		if scope != "global" {
			if _, err = store.One(ctx, tx, "SELECT id FROM "+scope+"s WHERE id=$1 AND deleted_at IS NULL", sid); err != nil {
				return err
			}
		}
		if account, err = store.One(ctx, tx, "SELECT id,username FROM users WHERE id=$1 AND deleted_at IS NULL", binding["subject_id"]); err != nil {
			return err
		}
		fields := store.Row{}
		var changed []string
		var values []settingChange
		var old any
		if text := store.String(binding["expires_at"]); text != "" {
			old = text
		}
		if setExpiry {
			var next any
			if expires != nil {
				next = expires.(time.Time).UTC().Format(time.RFC3339)
			}
			if next != old {
				fields["expires_at"] = expires
				changed, values = append(changed, "expires_at"), append(values, settingChange{"expires_at", old, next})
			}
		}
		if previous := store.String(binding["note"]); setNote && note != previous {
			fields["note"] = note
			changed, values = append(changed, "note"), append(values, settingChange{"note", previous, note})
		}
		if len(fields) == 0 {
			return nil
		}
		if err := store.Update(ctx, tx, "role_bindings", q.ID(), fields); err != nil {
			return err
		}
		var target store.Row
		if scope != "global" {
			target, _ = store.One(ctx, tx, "SELECT * FROM "+scope+"s WHERE id=$1", sid)
		}
		return q.AuditTx(tx, "binding.update", q.ID(), store.Row{"object_name": store.String(account["username"]) + " · " + role.Name, "user_id": account["id"], "role": role.Code,
			"scope_type": scope, "scope_id": sid, "scope_name": grantScopeName(target, scope), "changed_fields": changed, "changes": values})
	})
	if e != nil {
		return nil, e
	}
	return store.Row{"id": q.ID()}, nil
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
