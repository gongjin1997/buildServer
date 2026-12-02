package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"
	"net/mail"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

const accountAdminGrant = `EXISTS (SELECT 1 FROM role_bindings b WHERE b.subject_type='user' AND b.subject_id=u.id
	AND b.role='platform_admin' AND b.custom_role_id IS NULL AND b.scope_type='global' AND b.scope_id=0
	AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP))`

// activeGrantScope keeps grants whose project, environment or namespace still exists, as the permission loader does.
const activeGrantScope = `(b.scope_type='global'
	OR EXISTS(SELECT 1 FROM projects p WHERE b.scope_type='project' AND p.id=b.scope_id AND p.deleted_at IS NULL)
	OR EXISTS(SELECT 1 FROM environments e WHERE b.scope_type='environment' AND e.id=b.scope_id AND e.deleted_at IS NULL)
	OR EXISTS(SELECT 1 FROM namespaces n WHERE b.scope_type='namespace' AND n.id=b.scope_id AND n.deleted_at IS NULL))`

var accountStatusFilters = map[string]string{
	"enabled":          "u.enabled=TRUE",
	"disabled":         "u.enabled=FALSE",
	"password_pending": "u.enabled=TRUE AND u.must_change_password=TRUE",
	"never_logged_in":  "u.last_login_at IS NULL",
	"admin":            accountAdminGrant,
}

func displayNameError(name string) string {
	if utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		return "显示名称最多 100 字，不能包含控制字符"
	}
	return ""
}

func emailError(email string) string {
	if email == "" {
		return ""
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return "邮箱格式无效"
	}
	return ""
}

// generatePassword returns a readable random password that meets the current policy.
func generatePassword(minimum int) string {
	const letters = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz"
	const alphabet = letters + "23456789"
	length := max(16, minimum)
	for {
		b := make([]byte, length)
		for i := range b {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
			if err != nil {
				panic(err)
			}
			b[i] = alphabet[n.Int64()]
		}
		if security.PasswordPolicy(string(b), minimum) == nil {
			return string(b)
		}
	}
}

func (s *Server) accountRoutes() {
	s.accountImportRoutes()
	s.accountAccessRoutes()
	s.Handle("GET", "/api/users/initial-password", "user.manage", false, false, func(q *Request) (any, error) {
		policy, err := s.accountPasswordPolicy(q.Context(), s.DB.Reader(q.Context()))
		if err != nil {
			return nil, err
		}
		return policy.status(), nil
	})
	s.Handle("GET", "/api/users", "user.manage", false, false, s.listAccounts)
	s.Handle("GET", "/api/users/{id}", "user.manage", false, false, func(q *Request) (any, error) {
		r, e := s.get(q.Context(), "users", q.ID())
		if e != nil {
			return nil, e
		}
		p, e := access.Load(q.Context(), s.DB, r)
		if e != nil {
			return nil, e
		}
		out, err := s.profile(q.Context(), p)
		if err == nil {
			out["platform_admin"] = p.Can("platform.admin")
		}
		return out, err
	})
	s.Handle("POST", "/api/users", "user.manage", false, false, s.createAccount)
	s.Handle("PUT", "/api/users/{id}", "user.manage", false, false, s.updateAccount)
	s.Handle("DELETE", "/api/users/{id}", "user.manage", false, false, func(q *Request) (any, error) {
		if q.ID() == q.User.ID() {
			return nil, invalid("不能删除自己")
		}
		user, e := s.get(q.Context(), "users", q.ID())
		if e != nil {
			return nil, e
		}
		admin, e := accountHasAdminGrant(q.Context(), s.DB.SQL, store.Int(user["id"]))
		if e != nil {
			return nil, e
		}
		if admin {
			return nil, invalid("请先撤销管理员身份再删除账号")
		}
		return s.deleteBusinessObject(q, "user", q.ID())
	})
	s.Handle("POST", "/api/users/{id}/reset-password", "user.manage", false, false, s.resetAccountPassword)
}

func (s *Server) listAccounts(q *Request) (any, error) {
	ctx, params := q.Context(), q.R.URL.Query()
	where := []string{"u.deleted_at IS NULL"}
	args := []any{}
	arg := func(value any) string {
		args = append(args, value)
		return "$" + fmt.Sprint(len(args))
	}
	if text := strings.TrimSpace(params.Get("q")); text != "" {
		n := arg("%" + escapeWorkspaceSearch.Replace(text) + "%")
		where = append(where, "(u.username ILIKE "+n+" ESCAPE '!' OR COALESCE(u.display_name,'') ILIKE "+n+" ESCAPE '!' OR COALESCE(u.email,'') ILIKE "+n+" ESCAPE '!')")
	}
	// The summary follows the keyword but not the status filter, so it can label the status tabs.
	summaryClause, summaryArgs := strings.Join(where, " AND "), slices.Clone(args)
	if status := params.Get("status"); status != "" {
		clause, ok := accountStatusFilters[status]
		if !ok {
			return nil, invalid("账号状态筛选无效")
		}
		where = append(where, clause)
	}
	clause := strings.Join(where, " AND ")
	totals, err := s.DB.One(ctx, `SELECT COUNT(*) AS total,
		SUM(CASE WHEN u.enabled THEN 1 ELSE 0 END) AS enabled,
		SUM(CASE WHEN u.enabled THEN 0 ELSE 1 END) AS disabled,
		SUM(CASE WHEN u.enabled AND u.must_change_password THEN 1 ELSE 0 END) AS password_pending,
		SUM(CASE WHEN `+accountAdminGrant+` THEN 1 ELSE 0 END) AS admins
		FROM users u WHERE `+summaryClause, summaryArgs...)
	if err != nil {
		return nil, err
	}
	count, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM users u WHERE "+clause, args...)
	if err != nil {
		return nil, err
	}
	limit, offset := pagination(q)
	rows, err := s.DB.Query(ctx, `SELECT u.id,u.username,u.display_name,u.email,u.enabled,u.must_change_password,
		u.created_at,u.updated_at,u.last_login_at,u.password_changed_at,`+accountAdminGrant+` AS platform_admin,
		(SELECT COUNT(*) FROM sessions se WHERE se.user_id=u.id AND se.expires_at>CURRENT_TIMESTAMP) AS session_count
		FROM users u WHERE `+clause+fmt.Sprintf(" ORDER BY u.id DESC LIMIT %d OFFSET %d", limit, offset), args...)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, store.Int(row["id"]))
	}
	grants, err := s.accountGrantSummaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	page := contracts.AccountPage{Items: []contracts.AccountListItem{}, Total: int(store.Int(count["n"])), Summary: contracts.AccountSummary{
		Total: int(store.Int(totals["total"])), Enabled: int(store.Int(totals["enabled"])), Disabled: int(store.Int(totals["disabled"])),
		PasswordPending: int(store.Int(totals["password_pending"])), Admins: int(store.Int(totals["admins"])),
	}}
	optional := func(v any) *string {
		if text := store.String(v); text != "" {
			return &text
		}
		return nil
	}
	for _, row := range rows {
		id := store.Int(row["id"])
		summary := grants[id]
		page.Items = append(page.Items, contracts.AccountListItem{
			ID: id, Username: store.String(row["username"]), DisplayName: store.String(row["display_name"]), Email: store.String(row["email"]),
			Enabled: store.Bool(row["enabled"]), MustChangePassword: store.Bool(row["must_change_password"]), PlatformAdmin: store.Bool(row["platform_admin"]),
			CreatedAt: store.String(row["created_at"]), UpdatedAt: store.String(row["updated_at"]),
			LastLoginAt: optional(row["last_login_at"]), PasswordChangedAt: optional(row["password_changed_at"]),
			SessionCount: int(store.Int(row["session_count"])), GrantCount: summary.count, Roles: summary.roles,
		})
	}
	return page, nil
}

type accountGrants struct {
	count int
	roles []string
}

// accountGrantSummaries counts each account's effective grants and lists the distinct role names, broadest scope first.
func (s *Server) accountGrantSummaries(ctx context.Context, ids []int64) (map[int64]accountGrants, error) {
	out := map[int64]accountGrants{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders, args := make([]string, len(ids)), make([]any, len(ids))
	for i, id := range ids {
		placeholders[i], args[i] = fmt.Sprintf("$%d", i+1), id
	}
	rows, err := s.DB.Query(ctx, `SELECT b.subject_id,b.role,b.custom_role_id,b.scope_type FROM role_bindings b
		WHERE b.subject_type='user' AND b.subject_id IN (`+strings.Join(placeholders, ",")+`) AND b.revoked_at IS NULL
		AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP) AND `+activeGrantScope+" ORDER BY b.id", args...)
	if err != nil {
		return nil, err
	}
	roles, err := s.roles(ctx)
	if err != nil {
		return nil, err
	}
	order := map[string]int{"global": 0, "project": 1, "environment": 2, "namespace": 3}
	type named struct {
		rank int
		name string
	}
	names := map[int64][]named{}
	for _, row := range rows {
		id := store.Int(row["subject_id"])
		name := bindingRole(roles, row).Name
		if name == "" {
			name = store.String(row["role"])
		}
		summary := out[id]
		summary.count++
		out[id] = summary
		if !slices.ContainsFunc(names[id], func(n named) bool { return n.name == name }) {
			names[id] = append(names[id], named{order[store.String(row["scope_type"])], name})
		}
	}
	for id, list := range names {
		slices.SortStableFunc(list, func(a, b named) int { return a.rank - b.rank })
		summary := out[id]
		for _, n := range list {
			summary.roles = append(summary.roles, n.name)
		}
		out[id] = summary
	}
	return out, nil
}

// accountText reads an optional string field; absent and null both mean "not supplied".
func accountText(m store.Row, key string) (string, bool, error) {
	raw, present := m[key]
	if !present || raw == nil {
		return "", false, nil
	}
	text, ok := raw.(string)
	if !ok {
		return "", true, invalid(key + " 必须是文本")
	}
	return strings.TrimSpace(text), true, nil
}

func accountFlag(m store.Row, key string) (bool, bool, error) {
	raw, present := m[key]
	if !present || raw == nil {
		return false, false, nil
	}
	flag, ok := raw.(bool)
	if !ok {
		return false, true, invalid(key + " 必须是布尔值")
	}
	return flag, true, nil
}

func accountProfile(m store.Row) (name string, hasName bool, email string, hasEmail bool, err error) {
	if name, hasName, err = accountText(m, "display_name"); err != nil {
		return
	}
	if email, hasEmail, err = accountText(m, "email"); err != nil {
		return
	}
	if message := displayNameError(name); message != "" {
		err = invalid(message)
	} else if message = emailError(email); message != "" {
		err = invalid(message)
	}
	return
}

func (s *Server) createAccount(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	name, err := required(m, "username", 32)
	if err != nil || !accountName.MatchString(name) {
		return nil, invalid("用户名需为 2–32 位，可包含字母、数字、下划线、点、@ 和连字符，首位为字母或数字")
	}
	displayName, _, email, _, err := accountProfile(m)
	if err != nil {
		return nil, err
	}
	enabled, present, err := accountFlag(m, "enabled")
	if err != nil {
		return nil, err
	}
	if !present {
		enabled = true
	}
	admin, _, err := accountFlag(m, "platform_admin")
	if err != nil {
		return nil, err
	}
	if admin && !q.User.Can("platform.admin") {
		return nil, forbidden()
	}
	password, valid := m["password"].(string)
	if _, sent := m["password"]; sent && !valid {
		return nil, invalid("初始密码格式无效")
	}
	if admin && password == "" {
		return nil, invalid("新增平台管理员时请填写初始密码")
	}
	var id int64
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		policy, err := s.lockAccountPasswordPolicy(q.Context(), tx)
		if err != nil {
			return err
		}
		if password == "" {
			if password, err = policy.defaultPassword(); err != nil {
				return err
			}
		} else if err := security.PasswordPolicy(password, policy.minimum); err != nil {
			return invalid(err.Error())
		}
		if taken, err := store.Query(q.Context(), tx, "SELECT id FROM users WHERE lower(username)=lower($1) AND deleted_at IS NULL", name); err != nil {
			return err
		} else if len(taken) > 0 {
			return fail(409, "CONFLICT", "用户名已被使用")
		}
		if id, err = store.Insert(q.Context(), tx, "users", newAccount(name, displayName, email, enabled, security.HashPassword(password))); err != nil {
			return err
		}
		changes := []string{"username", "display_name", "email", "enabled", "password"}
		if admin {
			changes = append(changes, "platform_admin")
			if _, err = store.Insert(q.Context(), tx, "role_bindings", store.Row{"subject_type": "user", "subject_id": id, "role": "platform_admin", "scope_type": "global", "scope_id": 0, "created_at": now(), "created_by": q.User.ID()}); err != nil {
				return err
			}
		}
		return q.AuditTx(tx, "user.create", id, store.Row{"object_name": name, "scope_type": "global", "changed_fields": changes})
	})
	if e != nil {
		return nil, e
	}
	r, e := s.get(q.Context(), "users", id)
	if e != nil {
		return nil, e
	}
	return publicUser(r), nil
}

// updateAccount changes only the supplied fields, so a status toggle does not need the whole profile.
func (s *Server) updateAccount(q *Request) (any, error) {
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	id := q.ID()
	old, err := s.get(q.Context(), "users", id)
	if err != nil {
		return nil, err
	}
	displayName, hasName, email, hasEmail, err := accountProfile(m)
	if err != nil {
		return nil, err
	}
	enabled, hasEnabled, err := accountFlag(m, "enabled")
	if err != nil {
		return nil, err
	}
	admin, hasAdmin, err := accountFlag(m, "platform_admin")
	if err != nil {
		return nil, err
	}
	oldAdmin, err := accountHasAdminGrant(q.Context(), s.DB.SQL, id)
	if err != nil {
		return nil, err
	}
	if !hasEnabled {
		enabled = store.Bool(old["enabled"])
	}
	if !hasAdmin {
		admin = oldAdmin
	}
	if (oldAdmin || admin) && !q.User.Can("platform.admin") {
		return nil, forbidden()
	}
	if id == q.User.ID() && (!enabled || admin != oldAdmin) {
		return nil, invalid("不能停用自己或修改自己的管理员身份")
	}
	fields := store.Row{}
	var changed []string
	var values []settingChange
	if hasName && displayName != store.String(old["display_name"]) {
		fields["display_name"] = displayName
		changed = append(changed, "display_name")
		values = append(values, settingChange{"display_name", store.String(old["display_name"]), displayName})
	}
	if hasEmail && email != store.String(old["email"]) {
		fields["email"] = email
		changed = append(changed, "email")
	}
	if enabled != store.Bool(old["enabled"]) {
		fields["enabled"] = enabled
		changed = append(changed, "enabled")
		values = append(values, settingChange{"enabled", store.Bool(old["enabled"]), enabled})
	}
	if admin != oldAdmin {
		changed = append(changed, "platform_admin")
		values = append(values, settingChange{"platform_admin", oldAdmin, admin})
	}
	if len(changed) == 0 {
		return publicUser(old), nil
	}
	fields["updated_at"] = now()
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(q.Context(), "LOCK TABLE users IN EXCLUSIVE MODE"); e != nil {
			return e
		}
		locked, err := store.One(q.Context(), tx, "SELECT id,username FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
		if err != nil {
			return err
		}
		currentAdmin, err := accountHasAdminGrant(q.Context(), tx, id)
		if err != nil {
			return err
		}
		if within, err := accountWithinActor(q.Context(), tx, q.User, id); err != nil {
			return err
		} else if !within {
			return accountOutsideActor()
		}
		if oldAdmin != currentAdmin {
			return conflict("账号的管理员身份已变化，请重新加载")
		}
		if oldAdmin && (!admin || !enabled) {
			r, e := store.One(q.Context(), tx, "SELECT COUNT(DISTINCT u.id) AS n FROM users u JOIN role_bindings b ON b.subject_id=u.id WHERE u.id<>$1 AND u.enabled=TRUE AND u.deleted_at IS NULL AND b.subject_type='user' AND b.custom_role_id IS NULL AND b.role='platform_admin' AND b.scope_type='global' AND b.scope_id=0 AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP)", id)
			if e != nil {
				return e
			}
			if store.Int(r["n"]) == 0 {
				return invalid("至少保留一个启用的平台管理员")
			}
		}
		if e := store.Update(q.Context(), tx, "users", id, fields); e != nil {
			return e
		}
		if oldAdmin != admin {
			if _, e := tx.ExecContext(q.Context(), "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE subject_type='user' AND subject_id=$1 AND role='platform_admin' AND custom_role_id IS NULL AND revoked_at IS NULL", id); e != nil {
				return e
			}
			if admin {
				if e := grantPlatformAdmin(q.Context(), tx, id, q.User.ID()); e != nil {
					return e
				}
			}
		}
		if !enabled {
			if _, e := tx.ExecContext(q.Context(), "DELETE FROM sessions WHERE user_id=$1", id); e != nil {
				return e
			}
			if _, e := tx.ExecContext(q.Context(), "DELETE FROM api_tokens WHERE user_id=$1", id); e != nil {
				return e
			}
		}
		return q.AuditTx(tx, "user.update", id, store.Row{"object_name": store.String(locked["username"]), "scope_type": "global", "changed_fields": changed, "changes": values})
	})
	if e != nil {
		return nil, e
	}
	r, e := s.get(q.Context(), "users", id)
	if e != nil {
		return nil, e
	}
	return publicUser(r), nil
}

var passwordResetModes = []string{"generate", "default", "manual"}

func (s *Server) resetAccountPassword(q *Request) (any, error) {
	if q.ID() == q.User.ID() {
		return nil, invalid("请在个人账号修改密码")
	}
	user, e := s.get(q.Context(), "users", q.ID())
	if e != nil {
		return nil, e
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	password, ok := m["password"].(string)
	if _, sent := m["password"]; sent && !ok {
		return nil, invalid("密码格式无效")
	}
	mode := store.String(m["mode"])
	if mode == "" {
		mode = "generate"
		if password != "" {
			mode = "manual"
		}
	}
	if !slices.Contains(passwordResetModes, mode) {
		return nil, invalid("重置方式无效")
	}
	if mode != "manual" && password != "" {
		return nil, invalid("仅指定密码时需要填写密码")
	}
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if _, err := store.One(q.Context(), tx, "SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		isAdmin, err := accountHasAdminGrant(q.Context(), tx, q.ID())
		if err != nil {
			return err
		}
		if isAdmin && !q.User.Can("platform.admin") {
			return forbidden()
		}
		if within, err := accountWithinActor(q.Context(), tx, q.User, q.ID()); err != nil {
			return err
		} else if !within {
			return accountOutsideActor()
		}
		policy, err := s.lockAccountPasswordPolicy(q.Context(), tx)
		if err != nil {
			return err
		}
		switch mode {
		case "default":
			if password, err = policy.defaultPassword(); err != nil {
				return err
			}
		case "generate":
			password = generatePassword(policy.minimum)
		default:
			if err = security.PasswordPolicy(password, policy.minimum); err != nil {
				return invalid(err.Error())
			}
		}
		if e := store.Update(q.Context(), tx, "users", q.ID(), store.Row{"password_hash": security.HashPassword(password), "must_change_password": true, "password_changed_at": now(), "updated_at": now()}); e != nil {
			return e
		}
		if _, e := tx.ExecContext(q.Context(), "DELETE FROM sessions WHERE user_id=$1", q.ID()); e != nil {
			return e
		}
		if _, e := tx.ExecContext(q.Context(), "DELETE FROM api_tokens WHERE user_id=$1", q.ID()); e != nil {
			return e
		}
		return q.AuditTx(tx, "user.reset_password", q.ID(), store.Row{"object_name": store.String(user["username"]), "scope_type": "global", "changed_fields": []string{"password"}, "mode": mode})
	})
	if e != nil {
		return nil, e
	}
	result := contracts.AccountPasswordResetResult{Mode: mode}
	// Only a generated password is unknown to the administrator, so only it is returned, once.
	if mode == "generate" {
		result.Password = password
	}
	return result, nil
}

// accountWithinActor reports whether every permission the target account would hold if enabled is one the actor
// holds in the same scope. An account manager therefore cannot reset, re-enable or remove an approver or a
// settings manager and sign in as them (OLD-SEC-04).
func accountWithinActor(ctx context.Context, db store.Queryer, actor *access.Principal, target int64) (bool, error) {
	if actor.Can("platform.admin") {
		return true, nil
	}
	row, err := store.One(ctx, db, "SELECT * FROM users WHERE id=$1", target)
	if err != nil {
		return false, err
	}
	row["enabled"], row["deleted_at"] = true, nil
	p, err := access.LoadFrom(ctx, db, row)
	if err != nil {
		return false, err
	}
	for code := range p.Global {
		if !actor.Can(code) {
			return false, nil
		}
	}
	for id, set := range p.Projects {
		for code := range set {
			if !actor.In("project", id, code) {
				return false, nil
			}
		}
	}
	for id, set := range p.Namespaces {
		for code := range set {
			if !actor.In("namespace", id, code) {
				return false, nil
			}
		}
	}
	return true, nil
}

func accountOutsideActor() error {
	return fail(403, "FORBIDDEN", "目标账号的权限超出你的管理范围，请联系平台管理员")
}
