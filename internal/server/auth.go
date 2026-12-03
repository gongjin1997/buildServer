package server

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
	"swr.local/swr-builder/internal/version"
	"time"
)

func (s *Server) Bootstrap(ctx context.Context) error {
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "LOCK TABLE users IN EXCLUSIVE MODE"); e != nil {
			return e
		}
		r, e := store.One(ctx, tx, "SELECT COUNT(*) AS count FROM users")
		if e != nil {
			return e
		}
		if store.Int(r["count"]) > 0 {
			return nil
		}
		p := s.Config.Server.AdminPassword
		generated := p == ""
		minimum := s.current().Security.PasswordMinLength
		if generated {
			p = generatePassword(max(24, minimum))
		}
		compat := !generated && s.Config.Server.BootstrapPasswordCompat && len(p) < minimum
		if compat {
			minimum = 8
		} // 仅空库首次引导；普通修改与重置仍遵循正常策略。
		if e = security.PasswordPolicy(p, minimum); e != nil {
			return e
		}
		id, e := store.Insert(ctx, tx, "users", store.Row{"username": "admin", "display_name": "管理员", "email": "", "password_hash": security.HashPassword(p), "role": "admin", "enabled": true, "must_change_password": generated || compat, "created_at": now(), "updated_at": now()})
		if e != nil {
			return e
		}
		_, e = store.Insert(ctx, tx, "role_bindings", store.Row{"subject_type": "user", "subject_id": id, "role": "platform_admin", "scope_type": "global", "scope_id": 0, "created_at": now(), "created_by": id})
		if e != nil {
			return e
		}
		if generated {
			if e = os.MkdirAll(s.Config.DataDir, 0700); e != nil {
				return e
			}
			return os.WriteFile(filepath.Join(s.Config.DataDir, "admin-initial-password.txt"), []byte("用户名：admin\n初始密码："+p+"\n首次登录后必须修改密码。\n"), 0600)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.upgradeEnvironmentCatalogs(ctx); err != nil {
		return err
	}
	if err := s.seedArtifactTemplate(ctx); err != nil {
		return err
	}
	if err := s.retireNameInArtifactCopies(ctx); err != nil {
		return err
	}
	if err := s.bootstrapConnections(ctx); err != nil {
		return err
	}
	if err := s.isolateExisting(ctx); err != nil {
		return err
	}
	if err := s.ensureWorkspaceSpecs(ctx); err != nil {
		return err
	}
	if err := s.completeRequestDirectory(ctx); err != nil {
		return err
	}
	if err := s.ensureResourceSlots(ctx); err != nil {
		return err
	}
	// A broken seed bundle must not keep the platform from starting; unfinished environments are retried next time.
	if _, err := s.applySiteSeed(ctx); err != nil {
		if ctx.Err() != nil {
			return err
		}
		slog.Error("现场铺底未完成，下次启动时重试", "dir", s.Config.SeedDir, "error", err)
	}
	return nil
}
func (s *Server) authenticate(r *http.Request) (*access.Principal, string, error) {
	var user store.Row
	var e error
	session := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		hash := security.HashToken(strings.TrimPrefix(h, "Bearer "))
		user, e = s.DB.One(r.Context(), "SELECT u.* FROM users u JOIN api_tokens t ON t.user_id=u.id WHERE t.token_hash=$1 AND (t.expires_at IS NULL OR t.expires_at>CURRENT_TIMESTAMP) AND u.enabled=TRUE AND u.deleted_at IS NULL", hash)
	} else {
		cookie, err := r.Cookie(s.sessionCookie())
		if err != nil {
			return nil, "", fail(401, "AUTH_REQUIRED", "请先登录")
		}
		session = security.HashToken(cookie.Value)
		user, e = s.DB.One(r.Context(), "SELECT u.* FROM users u JOIN sessions se ON se.user_id=u.id WHERE se.token_hash=$1 AND se.expires_at>CURRENT_TIMESTAMP AND u.enabled=TRUE AND u.deleted_at IS NULL", session)
	}
	if errors.Is(e, sql.ErrNoRows) {
		return nil, "", fail(401, "AUTH_REQUIRED", "登录已过期，请重新登录")
	}
	if e != nil {
		return nil, "", e
	}
	s.touchCredential(r, session)
	p, e := access.Load(r.Context(), s.DB, user)
	return p, session, e
}

// touchCredential records activity for the personal session and token lists at most every five minutes, so
// reads stay cheap and an idle credential is visible (OLD-SEC-08). A failure only loses the activity mark.
func (s *Server) touchCredential(r *http.Request, session string) {
	query, key := "UPDATE sessions SET last_seen_at=CURRENT_TIMESTAMP WHERE token_hash=$1 AND (last_seen_at IS NULL OR last_seen_at<CURRENT_TIMESTAMP-INTERVAL '5 minutes')", session
	if session == "" {
		query, key = "UPDATE api_tokens SET last_used_at=CURRENT_TIMESTAMP WHERE token_hash=$1 AND (last_used_at IS NULL OR last_used_at<CURRENT_TIMESTAMP-INTERVAL '5 minutes')", security.HashToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	if _, err := s.DB.Exec(r.Context(), query, key); err != nil {
		slog.Debug("记录登录活动失败", "error", err)
	}
}
func publicUser(r store.Row) store.Row {
	x := store.Clone(r)
	delete(x, "password_hash")
	delete(x, "deleted_at")
	return x
}
func (s *Server) profile(ctx context.Context, p *access.Principal) (store.Row, error) {
	projects, e := s.DB.Query(ctx, "SELECT id,name,slug FROM projects WHERE deleted_at IS NULL ORDER BY id")
	if e != nil {
		return nil, e
	}
	visibleP := []store.Row{}
	for _, r := range projects {
		id := store.Int(r["id"])
		if p.In("project", id, "project.view") {
			perms := map[string]bool{}
			for k := range p.Global {
				perms[k] = true
			}
			for k := range p.Projects[id] {
				perms[k] = true
			}
			r["perms"] = access.Sorted(perms)
			visibleP = append(visibleP, r)
		}
	}
	namespaces, e := s.DB.Query(ctx, "SELECT id,name,cluster_id,tier,environment_id FROM namespaces WHERE deleted_at IS NULL ORDER BY id")
	if e != nil {
		return nil, e
	}
	visibleN := []store.Row{}
	visibleProd := map[int64]bool{}
	for _, r := range namespaces {
		id := store.Int(r["id"])
		if p.In("namespace", id, "namespace.view") {
			perms := map[string]bool{}
			for k := range p.Global {
				perms[k] = true
			}
			for k := range p.Namespaces[id] {
				perms[k] = true
			}
			for code := range perms {
				if !p.In("namespace", id, code) {
					delete(perms, code)
				}
			}
			eid := store.Int(r["environment_id"])
			if p.ProductionEnvironments[eid] {
				visibleProd[eid] = true
			}
			r["perms"] = access.Sorted(perms)
			visibleN = append(visibleN, r)
		}
	}
	out := publicUser(p.User)
	out["permissions"] = p.All()
	out["global_permissions"] = access.Sorted(p.Global)
	out["projects"] = visibleP
	out["namespaces"] = visibleN
	if globalEnvironmentVisible(p, "prod") {
		active, err := s.DB.Query(ctx, "SELECT id FROM environments WHERE tier='prod' AND deleted_at IS NULL ORDER BY id")
		if err != nil {
			return nil, err
		}
		for _, env := range active {
			visibleProd[store.Int(env["id"])] = true
		}
	}
	prodIDs := make([]int64, 0, len(visibleProd))
	for id := range visibleProd {
		prodIDs = append(prodIDs, id)
	}
	slices.Sort(prodIDs)
	out["production_environments"] = prodIDs
	guards := map[string]string{}
	for code, perm := range access.Catalog.Permissions {
		if perm.ProductionGuard != "" {
			guards[code] = perm.ProductionGuard
		}
	}
	out["production_guards"] = guards
	out["deploy_enabled"] = s.current().General.DeployEnabled
	out["site_name"] = s.current().General.SiteName
	out["version"] = version.Version
	out["platform_admin"] = p.Can("platform.admin")
	return out, nil
}

func (s *Server) sessionProfile(ctx context.Context, p *access.Principal) (store.Row, error) {
	if !store.Bool(p.User["must_change_password"]) {
		return s.profile(ctx, p)
	}
	out := publicUser(p.User)
	out["permissions"] = []string{}
	out["global_permissions"] = []string{}
	out["projects"] = []store.Row{}
	out["namespaces"] = []store.Row{}
	out["deploy_enabled"] = false
	out["site_name"] = s.current().General.SiteName
	out["version"] = version.Version
	out["platform_admin"] = false
	return out, nil
}

func (s *Server) authRoutes() {
	s.Handle("GET", "/api/auth/config", "", true, false, func(q *Request) (any, error) {
		// Shown before sign-in: the site name only, no release.
		return store.Row{"site_name": s.current().General.SiteName}, nil
	})
	s.Handle("POST", "/api/auth/login", "", true, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		name, e := required(m, "username", 32)
		if e != nil {
			return nil, e
		}
		password, ok := m["password"].(string)
		if !ok || len(password) > 512 {
			return nil, invalid("密码格式无效")
		}
		ip := q.ClientIP()
		lockWindow := time.Duration(s.current().Security.LockMinutes) * time.Minute
		maxFailures := s.current().Security.MaxLoginFailures
		key := strings.ToLower(name) + "|" + ip
		userKey := "user:" + strings.ToLower(name)
		s.mu.Lock()
		pruneBucket := func(k string) []time.Time {
			var recent []time.Time
			for _, t := range s.failed[k] {
				if time.Since(t) < lockWindow {
					recent = append(recent, t)
				}
			}
			if len(recent) == 0 {
				delete(s.failed, k)
			} else {
				s.failed[k] = recent
			}
			return recent
		}
		recentKey := pruneBucket(key)
		recentUser := pruneBucket(userKey)
		// 对单账号+IP 维持原阈值；跨 IP 对同一账号的暴力尝试额外以 2 倍阈值限制。
		locked := maxFailures > 0 && (len(recentKey) >= maxFailures || len(recentUser) >= maxFailures*2)
		if !locked && maxFailures > 0 {
			// 先占位再校验：口令校验耗时较长，并发请求必须在检查时就计入窗口，否则并发数可以突破阈值（SEC-03）。
			// 登录成功后清除两个桶，失败时不再重复记录。
			s.recordLoginAttempt(key, userKey, time.Now(), lockWindow, maxFailures)
		}
		s.mu.Unlock()
		if locked {
			s.writeAudit(q.Context(), nil, "auth.login_denied", "", ip, store.Row{"object_name": attemptedName(name), "result": "denied"})
			return nil, fail(429, "ACCOUNT_LOCKED", "登录失败次数过多，请稍后再试")
		}
		// 口令校验是刻意放慢的计算，限制同时进行的校验数，避免大量随机用户名的并发登录占满 CPU。
		select {
		case s.loginSlots <- struct{}{}:
			defer func() { <-s.loginSlots }()
		case <-time.After(2 * time.Second):
			s.writeAudit(q.Context(), nil, "auth.login_denied", "", ip, store.Row{"object_name": attemptedName(name), "result": "denied"})
			return nil, fail(429, "RATE_LIMITED", "登录请求过多，请稍后再试")
		case <-q.Context().Done():
			return nil, q.Context().Err()
		}
		user, e := s.DB.One(q.Context(), "SELECT * FROM users WHERE lower(username)=lower($1) AND deleted_at IS NULL", name)
		hash := dummyHash
		if e == nil {
			hash = store.String(user["password_hash"])
		}
		valid := security.VerifyPassword(password, hash)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
		if !valid || user == nil {
			var account *access.Principal
			if user != nil {
				account = &access.Principal{User: user}
			}
			// The attempted name is kept even for unknown accounts so failed sign-ins can be traced.
			s.writeAudit(q.Context(), account, "auth.login_failed", store.String(user["id"]), ip, store.Row{"object_name": attemptedName(name), "result": "failed"})
			return nil, fail(401, "AUTH_FAILED", "用户名或密码错误")
		}
		if !store.Bool(user["enabled"]) {
			s.writeAudit(q.Context(), &access.Principal{User: user}, "auth.login_denied", store.String(user["id"]), ip, store.Row{"result": "denied"})
			return nil, fail(403, "ACCOUNT_DISABLED", "账号已停用，请联系管理员")
		}
		// An issued initial password is only good for a limited time, so a shared default cannot be used later to
		// activate someone else's dormant account (OLD-SEC-07). Bootstrap accounts without an issue time are exempt.
		if issued, err := time.Parse(time.RFC3339, store.String(user["password_changed_at"])); err == nil && store.Bool(user["must_change_password"]) &&
			time.Since(issued) > time.Duration(positiveOr(s.current().Security.InitialPasswordHours, 72))*time.Hour {
			s.writeAudit(q.Context(), &access.Principal{User: user}, "auth.login_denied", store.String(user["id"]), ip, store.Row{"object_name": attemptedName(name), "result": "initial_password_expired"})
			return nil, fail(403, "INITIAL_PASSWORD_EXPIRED", "初始密码已过期，请联系管理员重置密码")
		}
		s.mu.Lock()
		delete(s.failed, key)
		delete(s.failed, userKey)
		s.mu.Unlock()
		token := security.Random(32)
		hours := s.current().Security.SessionHours
		remember := store.Bool(m["remember"])
		if remember {
			// "Remember me" follows the configured policy and never shortens a normal session (OLD-SEC-08).
			hours = max(hours, positiveOr(s.current().Security.RememberHours, 168))
		}
		until := time.Now().Add(time.Duration(hours) * time.Hour)
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			current, err := store.One(q.Context(), tx, "SELECT * FROM users WHERE id=$1 AND password_hash=$2 AND enabled=TRUE AND deleted_at IS NULL FOR UPDATE", user["id"], hash)
			if errors.Is(err, sql.ErrNoRows) {
				return fail(401, "AUTH_FAILED", "账号状态已变化，请重新登录")
			}
			if err != nil {
				return err
			}
			user = current
			if _, err = tx.ExecContext(q.Context(), "UPDATE users SET last_login_at=CURRENT_TIMESTAMP WHERE id=$1", user["id"]); err != nil {
				return err
			}
			_, err = tx.ExecContext(q.Context(), "INSERT INTO sessions(token_hash,user_id,created_at,expires_at,last_seen_at,ip,user_agent) VALUES($1,$2,CURRENT_TIMESTAMP,$3,CURRENT_TIMESTAMP,$4,$5)",
				security.HashToken(token), user["id"], until, ip, q.R.UserAgent())
			return err
		})
		if e != nil {
			return nil, e
		}
		cookie := &http.Cookie{Name: s.sessionCookie(), Value: token, Path: "/", HttpOnly: true, Secure: s.Config.Server.SecureCookie, SameSite: http.SameSiteLaxMode}
		if remember {
			cookie.MaxAge = hours * 3600
		}
		http.SetCookie(q.W, cookie)
		p, e := access.Load(q.Context(), s.DB, user)
		if e != nil {
			return nil, e
		}
		s.writeAudit(q.Context(), p, "auth.login", store.String(user["id"]), ip, store.Row{"object_name": store.String(user["username"])})
		return s.sessionProfile(q.Context(), p)
	})
	s.Handle("GET", "/api/auth/me", "authenticated", false, false, func(q *Request) (any, error) { return s.sessionProfile(q.Context(), q.User) })
	s.Handle("POST", "/api/auth/logout", "authenticated", false, false, func(q *Request) (any, error) {
		_, e := s.DB.Exec(q.Context(), "DELETE FROM sessions WHERE token_hash=$1", q.Session)
		if e != nil {
			return nil, e
		}
		http.SetCookie(q.W, &http.Cookie{Name: s.sessionCookie(), Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.Config.Server.SecureCookie, SameSite: http.SameSiteLaxMode})
		q.Audit("auth.logout", "")
		return store.Row{"ok": true}, nil
	})
	s.Handle("PUT", "/api/account/profile", "authenticated", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		if e = only(m, "display_name", "email"); e != nil {
			return nil, e
		}
		name := strings.TrimSpace(store.String(m["display_name"]))
		if name == "" {
			name = store.String(q.User.User["username"])
		}
		email := strings.TrimSpace(store.String(m["email"]))
		for _, message := range []string{displayNameError(name), emailError(email)} {
			if message != "" {
				return nil, invalid(message)
			}
		}
		e = store.Update(q.Context(), s.DB.SQL, "users", q.User.ID(), store.Row{"display_name": name, "email": email, "updated_at": now()})
		if e != nil {
			return nil, e
		}
		q.Audit("account.profile", q.User.ID())
		return store.Row{"display_name": name, "email": email}, nil
	})
	s.Handle("PUT", "/api/account/password", "authenticated", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		old, newp := store.String(m["old_password"]), store.String(m["new_password"])
		if !security.VerifyPassword(old, store.String(q.User.User["password_hash"])) {
			return nil, invalid("原密码不正确")
		}
		if old == newp {
			return nil, invalid("新密码不能与原密码相同")
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			policy, err := s.lockAccountPasswordPolicy(q.Context(), tx)
			if err != nil {
				return err
			}
			if err = security.PasswordPolicy(newp, policy.minimum); err != nil {
				return invalid(err.Error())
			}
			result, err := tx.ExecContext(q.Context(), "UPDATE users SET password_hash=$1,must_change_password=FALSE,password_changed_at=CURRENT_TIMESTAMP,updated_at=CURRENT_TIMESTAMP WHERE id=$2 AND password_hash=$3 AND enabled=TRUE AND deleted_at IS NULL",
				security.HashPassword(newp), q.User.ID(), q.User.User["password_hash"])
			if err != nil {
				return err
			}
			if affected, err := result.RowsAffected(); err != nil || affected != 1 {
				if err != nil {
					return err
				}
				return conflict("账号状态已变化，请重新登录后修改密码")
			}
			if _, err = tx.ExecContext(q.Context(), "DELETE FROM sessions WHERE user_id=$1 AND token_hash<>$2", q.User.ID(), q.Session); err != nil {
				return err
			}
			if store.Bool(q.User.User["must_change_password"]) {
				_, err = tx.ExecContext(q.Context(), "DELETE FROM api_tokens WHERE user_id=$1", q.User.ID())
			}
			return err
		})
		if e != nil {
			return nil, e
		}
		if store.String(q.User.User["username"]) == "admin" {
			os.Remove(filepath.Join(s.Config.DataDir, "admin-initial-password.txt"))
		}
		q.Audit("account.password", q.User.ID())
		return store.Row{"ok": true}, nil
	})
	s.Handle("GET", "/api/account/sessions", "authenticated", false, false, func(q *Request) (any, error) {
		rows, e := s.DB.Query(q.Context(), "SELECT token_hash AS id,created_at,expires_at,last_seen_at,ip,user_agent FROM sessions WHERE user_id=$1 AND expires_at>CURRENT_TIMESTAMP ORDER BY created_at DESC", q.User.ID())
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			r["current"] = store.String(r["id"]) == q.Session
		}
		return page(q, rows), nil
	})
	s.Handle("DELETE", "/api/account/sessions/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		_, e := s.DB.Exec(q.Context(), "DELETE FROM sessions WHERE token_hash=$1 AND user_id=$2", q.R.PathValue("id"), q.User.ID())
		if e != nil {
			return nil, e
		}
		q.Audit("account.session_revoke", "")
		return nil, nil
	})
	s.Handle("GET", "/api/account/tokens", "authenticated", false, false, func(q *Request) (any, error) {
		rows, e := s.DB.Query(q.Context(), "SELECT id,name,prefix,created_at,expires_at,last_used_at FROM api_tokens WHERE user_id=$1 ORDER BY id DESC", q.User.ID())
		return page(q, rows), e
	})
	s.Handle("POST", "/api/account/tokens", "authenticated", false, false, func(q *Request) (any, error) {
		if q.Session == "" {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		name, e := required(m, "name", 100)
		if e != nil {
			return nil, e
		}
		days := store.Int(m["expires_days"])
		if days < 1 || days > 365 {
			return nil, invalid("有效期为 1–365 天")
		}
		token := "swrb_" + security.Random(30)
		var id int64
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			ctx := q.Context()
			if _, err := store.One(ctx, tx, "SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL AND enabled=TRUE FOR UPDATE", q.User.ID()); err != nil {
				return err
			}
			if _, err := store.One(ctx, tx, "SELECT token_hash FROM sessions WHERE token_hash=$1 AND user_id=$2 AND expires_at>CURRENT_TIMESTAMP", q.Session, q.User.ID()); err != nil {
				return err
			}
			var err error
			id, err = store.Insert(ctx, tx, "api_tokens", store.Row{"user_id": q.User.ID(), "name": name, "token_hash": security.HashToken(token), "prefix": token[:12], "created_at": now(), "expires_at": time.Now().Add(time.Duration(days) * 24 * time.Hour)})
			return err
		})
		if e != nil {
			return nil, e
		}
		q.Audit("account.token_create", id)
		return store.Row{"id": id, "token": token}, nil
	})
	s.Handle("DELETE", "/api/account/tokens/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		_, e := s.DB.Exec(q.Context(), "DELETE FROM api_tokens WHERE id=$1 AND user_id=$2", q.ID(), q.User.ID())
		if e != nil {
			return nil, e
		}
		q.Audit("account.token_revoke", q.ID())
		return nil, nil
	})
}

var dummyHash = security.HashPassword("dummy-nonexistent-account")

func (s *Server) sessionCookie() string {
	if s.Config.Server.SessionCookie != "" {
		return s.Config.Server.SessionCookie
	}
	return "swr_v4_session"
}

// recordLoginAttempt 在锁定窗口中记录一次登录尝试，调用方须持有 s.mu。
func (s *Server) recordLoginAttempt(key, userKey string, at time.Time, lockWindow time.Duration, maxFailures int) {
	if len(s.failed) > 4096 {
		// 仅清理已过期条目，不清空仍在锁定窗口内的记录，防止通过大量无效用户名重置锁定表。
		for k, times := range s.failed {
			var keep []time.Time
			for _, t := range times {
				if at.Sub(t) < lockWindow {
					keep = append(keep, t)
				}
			}
			if len(keep) == 0 {
				delete(s.failed, k)
			} else {
				s.failed[k] = keep
			}
		}
		// 若仍超过上限，只淘汰最早的未锁定记录，保留已达锁定阈值的条目。
		for len(s.failed) > 4096 {
			var oldestKey string
			var oldestTime time.Time
			for k, times := range s.failed {
				if maxFailures > 0 && len(times) >= maxFailures {
					continue
				}
				last := times[len(times)-1]
				if oldestKey == "" || last.Before(oldestTime) {
					oldestKey, oldestTime = k, last
				}
			}
			if oldestKey == "" {
				break
			}
			delete(s.failed, oldestKey)
		}
	}
	s.failed[key] = append(s.failed[key], at)
	s.failed[userKey] = append(s.failed[userKey], at)
}

// attemptedName keeps a login name for the audit only when it looks like an account name, so a password typed
// into the username field never lands in the audit log (OLD-SEC-06).
func attemptedName(name string) string {
	if accountName.MatchString(name) {
		return strings.ToLower(name)
	}
	return "<无效用户名>"
}

// positiveOr keeps a configured duration, or the documented default when the setting was never written.
func positiveOr(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}
