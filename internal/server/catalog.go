package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
	"time"
)

var dnsName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)
var accountName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{1,31}$`)

func (s *Server) get(ctx context.Context, table string, id int64) (store.Row, error) {
	if id < 1 {
		return nil, missing()
	}
	query := "SELECT item.* FROM " + table + " item WHERE item.id=$1 AND item.deleted_at IS NULL"
	switch table {
	case "apps":
		query += " AND EXISTS(SELECT 1 FROM projects p WHERE p.id=item.project_id AND p.deleted_at IS NULL)"
	case "namespaces":
		query += " AND EXISTS(SELECT 1 FROM clusters c WHERE c.id=item.cluster_id AND c.deleted_at IS NULL) AND (item.environment_id IS NULL OR EXISTS(SELECT 1 FROM environments e WHERE e.id=item.environment_id AND e.deleted_at IS NULL))"
	}
	return s.DB.One(ctx, query, id)
}
func globalEnvironmentVisible(p *access.Principal) bool {
	return p.Can("namespace.view") || p.Can("environment.config") || p.Can("config.manage")
}
func (s *Server) envVisible(ctx context.Context, p *access.Principal, id int64) bool {
	if _, err := s.get(ctx, "environments", id); err != nil {
		return false
	}
	if globalEnvironmentVisible(p) {
		return true
	}
	rows, e := s.DB.Query(ctx, "SELECT id FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL", id)
	if e != nil {
		return false
	}
	for _, r := range rows {
		if p.In("namespace", store.Int(r["id"]), "namespace.view") {
			return true
		}
	}
	return false
}
func (s *Server) scopeAllowed(ctx context.Context, p *access.Principal, scope string, id int64, write bool) bool {
	if err := recycleActiveParent(ctx, s.DB.Reader(ctx), scope, id); err != nil {
		return false
	}
	switch scope {
	case "platform":
		if write {
			return p.Can("config.manage")
		}
		return p.Any("config.manage") || p.Any("project.view") || p.Any("namespace.view")
	case "project":
		code := "project.view"
		if write {
			code = "config.manage"
		}
		return p.In(scope, id, code)
	case "environment":
		if write {
			return p.Can("environment.config")
		}
		return s.envVisible(ctx, p, id)
	case "namespace":
		code := "namespace.view"
		if write {
			code = "environment.config"
		}
		return p.In(scope, id, code)
	case "service":
		r, e := s.get(ctx, "services", id)
		if e != nil {
			return false
		}
		if write {
			return p.In("namespace", store.Int(r["namespace_id"]), "service.config")
		}
		return p.In("namespace", store.Int(r["namespace_id"]), "namespace.view") || p.In("project", store.Int(r["project_id"]), "app.view")
	}
	return false
}
func (s *Server) catalogRoutes() {
	for _, kind := range []string{"projects", "apps", "namespaces"} {
		kind := kind
		view, manage := "project.view", "project.manage"
		switch kind {
		case "apps":
			view, manage = "app.view", "app.manage"
		case "namespaces":
			view, manage = "namespace.view", "cluster.manage"
		case "clusters":
			view, manage = "cluster.manage", "cluster.manage"
		}
		visible := func(q *Request, r store.Row) bool {
			switch kind {
			case "projects":
				return q.User.In("project", store.Int(r["id"]), view)
			case "apps":
				return q.User.In("project", store.Int(r["project_id"]), view)
			case "namespaces":
				return q.User.In("namespace", store.Int(r["id"]), view)
			}
			return q.User.Can(view)
		}
		s.Handle("GET", "/api/"+kind, view, false, false, func(q *Request) (any, error) {
			query := "SELECT * FROM " + kind + " WHERE deleted_at IS NULL ORDER BY id DESC"
			if kind == "apps" {
				query = "SELECT a.*,p.name AS project_name FROM apps a JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL WHERE a.deleted_at IS NULL ORDER BY a.id DESC"
			}
			if kind == "namespaces" {
				query = "SELECT n.*,c.name AS cluster_name,e.name AS environment_name FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL LEFT JOIN environments e ON e.id=n.environment_id AND e.deleted_at IS NULL WHERE n.deleted_at IS NULL AND (n.environment_id IS NULL OR e.id IS NOT NULL) ORDER BY n.id DESC"
			}
			rows, e := s.DB.Query(q.Context(), query)
			if e != nil {
				return nil, e
			}
			projectFilter := q.Int("project_id")
			envFilter := q.Int("environment_id")
			var nsInProject map[int64]bool
			if projectFilter > 0 && kind == "namespaces" {
				matched, err := s.DB.Query(q.Context(), "SELECT pn.namespace_id FROM project_namespaces pn JOIN projects p ON p.id=pn.project_id AND p.deleted_at IS NULL WHERE pn.project_id=$1", projectFilter)
				if err != nil {
					return nil, err
				}
				nsInProject = make(map[int64]bool, len(matched))
				for _, m := range matched {
					nsInProject[store.Int(m["namespace_id"])] = true
				}
			}
			var idsInEnv map[int64]bool
			if envFilter > 0 && (kind == "projects" || kind == "apps") {
				var matched []store.Row
				var err error
				if kind == "projects" {
					matched, err = s.DB.Query(q.Context(), "SELECT DISTINCT pn.project_id AS id FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE n.environment_id=$1 AND n.deleted_at IS NULL", envFilter)
				} else {
					matched, err = s.DB.Query(q.Context(), "SELECT DISTINCT se.app_id AS id FROM services se JOIN namespaces n ON n.id=se.namespace_id WHERE se.deleted_at IS NULL AND n.environment_id=$1", envFilter)
				}
				if err != nil {
					return nil, err
				}
				idsInEnv = make(map[int64]bool, len(matched))
				for _, m := range matched {
					idsInEnv[store.Int(m["id"])] = true
				}
			}
			out := []store.Row{}
			search := strings.ToLower(q.R.URL.Query().Get("q"))
			for _, r := range rows {
				if !visible(q, r) {
					continue
				}
				if projectFilter > 0 {
					switch kind {
					case "projects":
						if store.Int(r["id"]) != projectFilter {
							continue
						}
					case "namespaces":
						if !nsInProject[store.Int(r["id"])] {
							continue
						}
					default:
						if store.Int(r["project_id"]) != projectFilter {
							continue
						}
					}
				}
				if envFilter > 0 {
					if kind == "projects" || kind == "apps" {
						if !idsInEnv[store.Int(r["id"])] {
							continue
						}
					} else if store.Int(r["environment_id"]) != envFilter {
						continue
					}
				}
				if search != "" && !strings.Contains(strings.ToLower(store.String(r["name"])+" "+store.String(r["slug"])+" "+store.String(r["project_name"])+" "+store.String(store.Object(r["data"])["repository"])+" "+appDisplayName(store.Object(r["data"]))), search) {
					continue
				}
				out = append(out, s.catalogView(kind, r))
			}
			return page(q, out), nil
		})
		s.Handle("GET", "/api/"+kind+"/{id}", view, false, false, func(q *Request) (any, error) {
			r, e := s.get(q.Context(), kind, q.ID())
			if e != nil {
				return nil, e
			}
			if !visible(q, r) {
				return nil, missing()
			}
			out := s.catalogView(kind, r)
			if kind == "projects" {
				orgs, e := s.DB.Query(q.Context(), "SELECT g.namespace,g.base_prefixes_json,g.registry_id,r.name AS registry_name FROM project_registry_orgs g LEFT JOIN resources r ON r.id=g.registry_id WHERE g.project_id=$1 ORDER BY r.name,g.namespace", q.ID())
				if e != nil {
					return nil, e
				}
				for _, org := range orgs {
					org["base_prefixes"] = store.Array(org["base_prefixes_json"])
					delete(org, "base_prefixes_json")
				}
				out["registry_orgs"] = orgs
				ns, e := s.DB.Query(q.Context(), "SELECT n.id,n.name,n.cluster_id,n.tier,n.environment_id,e.name AS environment_name,c.name AS cluster_name FROM namespaces n JOIN project_namespaces p ON p.namespace_id=n.id JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL LEFT JOIN environments e ON e.id=n.environment_id AND e.deleted_at IS NULL WHERE p.project_id=$1 AND n.deleted_at IS NULL AND (n.environment_id IS NULL OR e.id IS NOT NULL)", q.ID())
				if e != nil {
					return nil, e
				}
				visibleNamespaces := []store.Row{}
				for _, n := range ns {
					if q.User.In("namespace", store.Int(n["id"]), "namespace.view") {
						visibleNamespaces = append(visibleNamespaces, n)
					}
				}
				out["namespaces"] = visibleNamespaces
			}
			return out, nil
		})
		for _, method := range []string{"POST", "PUT"} {
			method := method
			path := "/api/" + kind
			if method == "PUT" {
				path += "/{id}"
			}
			s.Handle(method, path, manage, false, false, func(q *Request) (any, error) {
				m, e := q.Body()
				if e != nil {
					return nil, e
				}
				var old store.Row
				if method == "PUT" {
					old, e = s.get(q.Context(), kind, q.ID())
					if e != nil {
						return nil, e
					}
				}
				fields := store.Row{"updated_at": now()}
				if method == "POST" {
					fields["created_at"] = now()
				}
				name, e := required(m, "name", 253)
				if e != nil {
					return nil, e
				}
				fields["name"] = name
				switch kind {
				case "projects":
					if !q.User.Can(manage) {
						return nil, forbidden()
					}
					slug, e := required(m, "slug", 80)
					if e != nil {
						return nil, e
					}
					if !dnsName.MatchString(slug) {
						return nil, invalid("项目编码只能使用小写字母、数字、点和横线")
					}
					fields["slug"] = slug
				case "apps":
					pid := store.Int(m["project_id"])
					if old != nil {
						pid = store.Int(old["project_id"])
					}
					if !q.User.In("project", pid, manage) {
						return nil, forbidden()
					}
					if _, e = s.get(q.Context(), "projects", pid); e != nil {
						return nil, e
					}
					return s.saveBuildApplication(q, name, pid, old, m)
				case "namespaces":
					if !q.User.Can(manage) {
						return nil, forbidden()
					}
					if !dnsName.MatchString(name) || len(name) > 63 {
						return nil, invalid("命名空间名称不是有效 DNS 名称")
					}
					cid := store.Int(m["cluster_id"])
					if old != nil {
						cid = store.Int(old["cluster_id"])
					}
					if _, e = s.get(q.Context(), "clusters", cid); e != nil {
						return nil, e
					}
					tier := store.String(m["tier"])
					if _, ok := m["environment_id"]; !ok && old != nil {
						m["environment_id"] = old["environment_id"]
					}
					if eid := store.Int(m["environment_id"]); eid > 0 {
						env, err := s.get(q.Context(), "environments", eid)
						if err != nil {
							return nil, err
						}
						tier = store.String(env["tier"])
					} else if tier == "" {
						tier = store.String(old["tier"])
						if tier == "" {
							tier = "test"
						}
					}
					if !validTier(tier) && !(tier == "staging" && old != nil && old["tier"] == tier) {
						return nil, invalid("环境级别无效")
					}
					if err := clusterTier(q.Context(), s.DB.SQL, cid, tier); err != nil {
						return nil, err
					}
					fields["cluster_id"] = cid
					fields["tier"] = tier
					if _, present := m["policy"]; present || old == nil {
						fields["policy_json"] = store.JSON(store.Object(m["policy"]))
					}
					fields["environment_id"] = nullable(m["environment_id"])
				case "clusters":
					if !q.User.Can(manage) {
						return nil, forbidden()
					}
					if e = s.clusterFields(m, old, fields); e != nil {
						return nil, e
					}
				}
				id := q.ID()
				if kind == "projects" {
					e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
						if method == "POST" {
							id, e = store.Insert(q.Context(), tx, kind, fields)
						} else {
							if _, err := store.One(q.Context(), tx, "SELECT id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id); err != nil {
								return err
							}
							e = store.Update(q.Context(), tx, kind, id, fields)
						}
						if e != nil {
							return e
						}
						if orgs, ok := m["registry_orgs"]; ok {
							return s.saveProjectOrgsTx(q.Context(), tx, id, store.Array(orgs))
						}
						return nil
					})
				} else {
					id, e = s.saveNamespaceRegistration(q, method, old, fields)
				}
				if e != nil {
					return nil, e
				}
				q.Audit(kind+".save", id)
				r, e := s.get(q.Context(), kind, id)
				return s.catalogView(kind, r), e
			})
		}
		s.Handle("DELETE", "/api/"+kind+"/{id}", manage, false, false, func(q *Request) (any, error) {
			return s.deleteBusinessObject(q, map[string]string{"projects": "project", "apps": "app", "namespaces": "namespace"}[kind], q.ID())
		})
	}
	s.Handle("POST", "/api/projects/{id}/namespaces", "project.manage", false, false, func(q *Request) (any, error) {
		if !q.User.Can("project.manage") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		nid := store.Int(m["namespace_id"])
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if err := lockProjectNamespace(q.Context(), tx, q.ID(), nid); err != nil {
				return err
			}
			_, err := tx.ExecContext(q.Context(), "INSERT INTO project_namespaces(project_id,namespace_id,created_at) VALUES($1,$2,CURRENT_TIMESTAMP)", q.ID(), nid)
			return err
		})
		if e == nil {
			q.Audit("project.namespace.add", q.ID())
		}
		return store.Row{"ok": e == nil}, e
	})
	s.Handle("DELETE", "/api/projects/{id}/namespaces/{namespace_id}", "project.manage", false, false, func(q *Request) (any, error) {
		if !q.User.Can("project.manage") {
			return nil, forbidden()
		}
		nid := routeID(q, "namespace_id")
		e := s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if err := lockProjectNamespace(q.Context(), tx, q.ID(), nid); err != nil {
				return err
			}
			count, err := store.One(q.Context(), tx, "SELECT COUNT(*) AS n FROM services WHERE project_id=$1 AND namespace_id=$2 AND deleted_at IS NULL", q.ID(), nid)
			if err != nil {
				return err
			}
			if store.Int(count["n"]) > 0 {
				return conflict("命名空间中仍有此项目的服务，请先处理服务")
			}
			_, err = tx.ExecContext(q.Context(), "DELETE FROM project_namespaces WHERE project_id=$1 AND namespace_id=$2", q.ID(), nid)
			return err
		})
		if e == nil {
			q.Audit("project.namespace.remove", q.ID())
		}
		return nil, e
	})
	s.accountRoutes()
	s.roleRoutes()
}

func lockProjectNamespace(ctx context.Context, tx *sql.Tx, project, namespace int64) error {
	if _, err := store.One(ctx, tx, "SELECT id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", project); err != nil {
		return err
	}
	_, err := store.One(ctx, tx, "SELECT id FROM namespaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", namespace)
	return err
}

func lockServiceParents(ctx context.Context, tx *sql.Tx, project, app, namespace int64) error {
	if _, err := store.One(ctx, tx, "SELECT id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", project); err != nil {
		return err
	}
	if _, err := store.One(ctx, tx, "SELECT id FROM apps WHERE id=$1 AND project_id=$2 AND deleted_at IS NULL FOR UPDATE", app, project); err != nil {
		return err
	}
	if _, err := store.One(ctx, tx, "SELECT id FROM namespaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", namespace); err != nil {
		return err
	}
	if err := recycleActiveParent(ctx, tx, "namespace", namespace); err != nil {
		return err
	}
	_, err := store.One(ctx, tx, "SELECT project_id FROM project_namespaces WHERE project_id=$1 AND namespace_id=$2", project, namespace)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("命名空间尚未分配给此项目")
	}
	return err
}

func (s *Server) saveNamespaceRegistration(q *Request, method string, previous, fields store.Row) (int64, error) {
	ctx, id := q.Context(), q.ID()
	oldEnv, newEnv := store.Int(previous["environment_id"]), store.Int(fields["environment_id"])
	var scopedEnv int64
	if q.R.URL.Query().Has("environment_id") {
		scopedEnv = q.Int("environment_id")
		if scopedEnv <= 0 {
			return 0, invalid("环境编号无效")
		}
		if newEnv != scopedEnv {
			return 0, invalid("命名空间登记与当前环境不匹配")
		}
	}
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		envs, err := store.Query(ctx, tx, "SELECT id,tier FROM environments WHERE id IN ($1,$2) AND deleted_at IS NULL ORDER BY id FOR UPDATE", oldEnv, newEnv)
		if err != nil {
			return err
		}
		found := newEnv == 0
		for _, env := range envs {
			if store.Int(env["id"]) == newEnv {
				fields["tier"], found = env["tier"], true
			}
		}
		if !found {
			return missing()
		}
		if newEnv > 0 && (method == "POST" || oldEnv != newEnv) {
			if _, err := environmentNamespaceCluster(ctx, tx, newEnv, store.Int(fields["cluster_id"])); err != nil {
				return err
			}
		}
		if _, err := store.One(ctx, tx, "SELECT id FROM clusters WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", fields["cluster_id"]); err != nil {
			return err
		}
		if err := clusterTier(ctx, tx, fields["cluster_id"], store.String(fields["tier"])); err != nil {
			return err
		}
		if method == "POST" {
			id, err = store.Insert(ctx, tx, "namespaces", fields)
			return err
		}
		current, err := store.One(ctx, tx, "SELECT name,environment_id FROM namespaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
		if err != nil {
			return err
		}
		actual := store.Int(current["environment_id"])
		if scopedEnv > 0 && actual != scopedEnv {
			return missing()
		}
		if actual != oldEnv {
			return conflict("命名空间归属已变化，请重新加载")
		}
		if actual != newEnv || current["name"] != fields["name"] {
			if err := protectNamespaceDetach(ctx, tx, id); err != nil {
				return err
			}
		}
		return store.Update(ctx, tx, "namespaces", id, fields)
	})
	return id, err
}
func (s *Server) catalogView(kind string, r store.Row) store.Row {
	if r == nil {
		return nil
	}
	out := store.Clone(r)
	delete(out, "deleted_at")
	if kind == "apps" {
		out["build_config_version"] = appBuildConfigVersion(r)
		for _, field := range []string{"erp_created_by", "erp_create_key", "erp_create_hash"} {
			delete(out, field)
		}
		for k, v := range store.Object(out["data"]) {
			if _, ok := out[k]; !ok {
				out[k] = v
			}
		}
		delete(out, "data")
	}
	if kind == "namespaces" {
		out["policy"] = store.Object(out["policy_json"])
		delete(out, "policy_json")
	}
	delete(out, "credential_encrypted")
	return out
}
func (s *Server) accountRoutes() {
	s.accountImportRoutes()
	s.Handle("GET", "/api/users/initial-password", "user.manage", false, false, func(q *Request) (any, error) {
		policy, err := s.accountPasswordPolicy(q.Context(), s.DB.Reader(q.Context()))
		if err != nil {
			return nil, err
		}
		return policy.status(), nil
	})
	s.Handle("GET", "/api/users", "user.manage", false, false, func(q *Request) (any, error) {
		rows, e := s.DB.Query(q.Context(), "SELECT u.*,EXISTS (SELECT 1 FROM role_bindings b WHERE b.subject_type='user' AND b.subject_id=u.id AND b.role='platform_admin' AND b.scope_type='global' AND b.revoked_at IS NULL AND (b.expires_at IS NULL OR b.expires_at>CURRENT_TIMESTAMP)) AS platform_admin FROM users u WHERE u.deleted_at IS NULL ORDER BY u.id DESC")
		if e != nil {
			return nil, e
		}
		out := []store.Row{}
		for _, r := range rows {
			if matchSearch(q, r, "username", "display_name", "email") {
				out = append(out, publicUser(r))
			}
		}
		return page(q, out), nil
	})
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
	for _, method := range []string{"POST", "PUT"} {
		method := method
		path := "/api/users"
		if method == "PUT" {
			path += "/{id}"
		}
		s.Handle(method, path, "user.manage", false, false, func(q *Request) (any, error) {
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			id := q.ID()
			fields := store.Row{"display_name": store.String(m["display_name"]), "email": store.String(m["email"]), "updated_at": now()}
			admin := store.Bool(m["platform_admin"])
			enabled := true
			if v, ok := m["enabled"]; ok {
				if _, valid := v.(bool); !valid {
					return nil, invalid("enabled 必须是布尔值")
				}
				enabled = store.Bool(v)
			}
			fields["enabled"] = enabled
			if method == "POST" {
				name, err := required(m, "username", 32)
				if err != nil || !accountName.MatchString(name) {
					return nil, invalid("用户名格式无效")
				}
				if admin && !q.User.Can("platform.admin") {
					return nil, forbidden()
				}
				password, valid := m["password"].(string)
				if _, present := m["password"]; present && !valid {
					return nil, invalid("初始密码格式无效")
				}
				if admin && password == "" {
					return nil, invalid("新增平台管理员时请填写初始密码")
				}
				e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
					policy, err := s.lockAccountPasswordPolicy(q.Context(), tx)
					if err != nil {
						return err
					}
					if password == "" {
						password, err = policy.defaultPassword()
						if err != nil {
							return err
						}
					} else if err := security.PasswordPolicy(password, policy.minimum); err != nil {
						return invalid(err.Error())
					}
					account := newAccount(name, store.String(fields["display_name"]), store.String(fields["email"]), enabled, security.HashPassword(password))
					id, err = store.Insert(q.Context(), tx, "users", account)
					if err != nil {
						return err
					}
					if admin {
						_, err = store.Insert(q.Context(), tx, "role_bindings", store.Row{"subject_type": "user", "subject_id": id, "role": "platform_admin", "scope_type": "global", "scope_id": 0, "created_at": now(), "created_by": q.User.ID()})
					}
					return err
				})
			} else {
				old, err := s.get(q.Context(), "users", id)
				if err != nil {
					return nil, err
				}
				oldAdmin, err := accountHasAdminGrant(q.Context(), s.DB.SQL, id)
				if err != nil {
					return nil, err
				}
				if _, ok := m["platform_admin"]; !ok {
					admin = oldAdmin
				}
				if (oldAdmin || admin) && !q.User.Can("platform.admin") {
					return nil, forbidden()
				}
				if id == q.User.ID() && (!enabled || admin != oldAdmin) {
					return nil, invalid("不能停用自己或修改自己的管理员身份")
				}
				e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
					if _, e := tx.ExecContext(q.Context(), "LOCK TABLE users IN EXCLUSIVE MODE"); e != nil {
						return e
					}
					if _, err := store.One(q.Context(), tx, "SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", old["id"]); err != nil {
						return err
					}
					currentAdmin, err := accountHasAdminGrant(q.Context(), tx, id)
					if err != nil {
						return err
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
					return nil
				})
			}
			if e != nil {
				return nil, e
			}
			r, e := s.get(q.Context(), "users", id)
			changes := []string{"display_name", "email", "enabled"}
			action := "user.update"
			if method == "POST" {
				action = "user.create"
				changes = append(changes, "username", "password")
			}
			if _, present := m["platform_admin"]; present {
				changes = append(changes, "platform_admin")
			}
			if e == nil {
				q.AuditContext(action, id, store.Row{"object_name": store.String(r["username"]), "scope_type": "global", "changed_fields": changes})
			}
			return publicUser(r), e
		})
	}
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
	s.Handle("POST", "/api/users/{id}/reset-password", "user.manage", false, false, func(q *Request) (any, error) {
		if q.ID() == q.User.ID() {
			return nil, invalid("请在个人账号修改密码")
		}
		user, e := s.get(q.Context(), "users", q.ID())
		if e != nil {
			return nil, e
		}
		admin, e := accountHasAdminGrant(q.Context(), s.DB.SQL, store.Int(user["id"]))
		if e != nil {
			return nil, e
		}
		if admin && !q.User.Can("platform.admin") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		password := store.String(m["password"])
		if password == "" {
			password = "Aa1" + security.Random(12)
		}
		if e = security.PasswordPolicy(password, s.current().Security.PasswordMinLength); e != nil {
			return nil, invalid(e.Error())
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
			if e := store.Update(q.Context(), tx, "users", q.ID(), store.Row{"password_hash": security.HashPassword(password), "must_change_password": true, "updated_at": now()}); e != nil {
				return e
			}
			if _, e := tx.ExecContext(q.Context(), "DELETE FROM sessions WHERE user_id=$1", q.ID()); e != nil {
				return e
			}
			_, e := tx.ExecContext(q.Context(), "DELETE FROM api_tokens WHERE user_id=$1", q.ID())
			return e
		})
		if e != nil {
			return nil, e
		}
		q.AuditContext("user.reset_password", q.ID(), store.Row{"object_name": store.String(user["username"]), "scope_type": "global", "changed_fields": []string{"password"}})
		return store.Row{"password": password}, nil
	})
}

func (s *Server) roles(ctx context.Context) (map[string]access.Role, error) {
	roles := map[string]access.Role{}
	for k, v := range access.Catalog.Roles {
		roles[k] = v
	}
	rows, e := s.DB.Query(ctx, "SELECT * FROM custom_roles WHERE deleted_at IS NULL")
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		code := store.String(r["code"])
		if _, ok := roles[code]; ok {
			continue
		}
		roles[code] = access.Role{ID: store.Int(r["id"]), Code: code, Name: store.String(r["name"]), Scope: store.String(r["scope_type"]), Permissions: store.Strings(r["permissions"]), Description: store.String(r["description"]), Enabled: store.Bool(r["enabled"])}
	}
	return roles, nil
}
func (s *Server) roleRoutes() {
	s.Handle("GET", "/api/bindings/candidates", "authenticated", false, false, s.grantCandidates)
	s.Handle("GET", "/api/roles", "authenticated", false, false, func(q *Request) (any, error) {
		if !q.User.Can("user.manage") && !q.User.Can("role.manage") && !q.User.Any("project.member.manage") && !q.User.Any("namespace.member.manage") {
			return nil, forbidden()
		}
		roles, e := s.roles(q.Context())
		if e != nil {
			return nil, e
		}
		items := []store.Row{}
		for _, r := range roles {
			row := store.Row{"code": r.Code, "name": r.Name, "scope_type": r.Scope, "permissions": r.Permissions, "effective_permissions": access.Sorted(access.Expand(r.Permissions, r.Scope)), "description": r.Description, "builtin": r.Builtin, "enabled": r.Enabled}
			if r.ID > 0 {
				row["id"] = r.ID
			}
			scope := q.R.URL.Query().Get("scope_type")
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
			return store.String(items[i]["code"]) < store.String(items[j]["code"])
		})
		result := store.Row{"items": items, "total": len(items)}
		if q.R.URL.Query().Has("limit") || q.R.URL.Query().Has("offset") {
			result = page(q, items)
		}
		result["permission_catalog"] = access.Catalog.Permissions
		return result, nil
	})
	for _, method := range []string{"POST", "PUT"} {
		method := method
		path := "/api/roles"
		if method == "PUT" {
			path += "/{code}"
		}
		s.Handle(method, path, "role.manage", false, false, func(q *Request) (any, error) {
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			code := store.String(m["code"])
			if method == "PUT" {
				code = q.R.PathValue("code")
			}
			if _, builtin := access.Catalog.Roles[code]; builtin {
				return nil, invalid("内置角色不可修改")
			}
			if !accountName.MatchString(code) {
				return nil, invalid("角色编码格式无效")
			}
			name, e := required(m, "name", 100)
			if e != nil {
				return nil, e
			}
			scope := store.String(m["scope_type"])
			if scope != "global" && scope != "project" && scope != "namespace" {
				return nil, invalid("角色作用域无效")
			}
			perms := store.Strings(m["permissions"])
			for _, code := range perms {
				p, ok := access.Catalog.Permissions[code]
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
			fields := store.Row{"name": name, "permissions": store.JSON(perms), "description": store.String(m["description"]), "enabled": enabled, "updated_at": now()}
			id := int64(0)
			if method == "POST" {
				fields["code"], fields["scope_type"] = code, scope
				id, e = store.Insert(q.Context(), s.DB.SQL, "custom_roles", fields)
			} else {
				e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
					r, err := store.One(q.Context(), tx, "SELECT id FROM custom_roles WHERE code=$1 AND scope_type=$2 AND deleted_at IS NULL FOR UPDATE", code, scope)
					if err != nil {
						return err
					}
					id = store.Int(r["id"])
					if expected := store.Int(m["id"]); expected != 0 && expected != id {
						return conflict("该角色已回收或重建，请刷新")
					}
					return store.Update(q.Context(), tx, "custom_roles", id, fields)
				})
			}
			if e != nil {
				return nil, e
			}
			q.AuditContext("role.save", code, store.Row{"object_name": name, "scope_type": scope,
				"changed_fields": []string{"name", "description", "permissions", "enabled"}})
			return store.Row{"id": id, "code": code}, nil
		})
	}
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
	s.Handle("GET", "/api/bindings", "authenticated", false, false, func(q *Request) (any, error) {
		if !canManageBindings(q.User) {
			return nil, forbidden()
		}
		rows, e := s.DB.Query(q.Context(), `SELECT b.*,u.username,u.display_name,u.enabled AS account_enabled,
			COALESCE(p.name,n.name,'') AS scope_name,
			(b.expires_at IS NOT NULL AND b.expires_at<=CURRENT_TIMESTAMP) AS expired
			FROM role_bindings b JOIN users u ON u.id=b.subject_id AND u.deleted_at IS NULL
			LEFT JOIN projects p ON b.scope_type='project' AND p.id=b.scope_id AND p.deleted_at IS NULL
			LEFT JOIN namespaces n ON b.scope_type='namespace' AND n.id=b.scope_id AND n.deleted_at IS NULL
			WHERE b.revoked_at IS NULL AND b.subject_type='user'
				AND (b.scope_type='global' OR p.id IS NOT NULL OR n.id IS NOT NULL) ORDER BY b.id DESC`)
		if e != nil {
			return nil, e
		}
		roles, err := s.roles(q.Context())
		if err != nil {
			return nil, err
		}
		out := []store.Row{}
		for _, r := range rows {
			scope := store.String(r["scope_type"])
			id := store.Int(r["scope_id"])
			if q.User.Can("user.manage") || q.User.Can("role.manage") || q.User.In(scope, id, scope+".member.manage") {
				if user := q.Int("user_id"); user > 0 && store.Int(r["subject_id"]) != user {
					continue
				}
				params := q.R.URL.Query()
				if wanted := params.Get("role"); wanted != "" && store.String(r["role"]) != wanted ||
					params.Get("scope_type") != "" && scope != params.Get("scope_type") ||
					q.Int("scope_id") > 0 && id != q.Int("scope_id") || q.Int("binding_id") > 0 && store.Int(r["id"]) != q.Int("binding_id") {
					continue
				}
				role := bindingRole(roles, r)
				r["role_name"] = role.Name
				r["status"] = "active"
				if store.Bool(r["expired"]) {
					r["status"] = "expired"
				} else if !store.Bool(r["account_enabled"]) || !role.Enabled {
					r["status"] = "disabled"
				}
				r["can_revoke"] = canRevokeBinding(q.User, role, scope, id)
				if (params.Get("status") == "" || r["status"] == params.Get("status")) && matchSearch(q, r, "username", "display_name", "role", "role_name", "scope_name") {
					out = append(out, r)
				}
			}
		}
		return page(q, out), nil
	})
	s.Handle("POST", "/api/bindings", "authenticated", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		note := strings.TrimSpace(store.String(m["note"]))
		if len([]rune(note)) > 512 {
			return nil, invalid("授权说明不能超过 512 字")
		}
		roles, e := s.roles(q.Context())
		if e != nil {
			return nil, e
		}
		role, ok := roles[store.String(m["role"])]
		scope := store.String(m["scope_type"])
		sid := store.Int(m["scope_id"])
		uid := store.Int(m["subject_id"])
		if uid == 0 {
			uid = store.Int(m["user_id"])
		}
		if !ok || !role.Enabled || role.Scope != scope {
			return nil, invalid("角色与授权作用域不匹配")
		}
		if !canGrantRole(q.User, role, scope, sid) {
			return nil, forbidden()
		}
		account, e := s.get(q.Context(), "users", uid)
		if e != nil {
			return nil, e
		}
		if !store.Bool(account["enabled"]) {
			return nil, invalid("只能向启用的账号授权")
		}
		var target store.Row
		if scope != "global" {
			target, e = s.get(q.Context(), scope+"s", sid)
			if e != nil {
				return nil, e
			}
		}
		scopeName := grantScopeName(target, scope)
		var expires any
		if raw := store.String(m["expires_at"]); raw != "" {
			t, e := time.Parse(time.RFC3339, raw)
			if e != nil || !t.After(time.Now()) {
				return nil, invalid("授权到期时间无效")
			}
			expires = t
		}
		var id int64
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			ctx := q.Context()
			if scope != "global" {
				if _, err := store.One(ctx, tx, "SELECT id FROM "+scope+"s WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", sid); err != nil {
					return err
				}
			}
			if _, err := store.One(ctx, tx, "SELECT id FROM users WHERE id=$1 AND enabled=TRUE AND deleted_at IS NULL FOR UPDATE", uid); err != nil {
				return err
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
			rows, err := store.Query(ctx, tx, "SELECT id,(revoked_at IS NULL AND (expires_at IS NULL OR expires_at>CURRENT_TIMESTAMP)) AS active FROM role_bindings WHERE subject_type='user' AND subject_id=$1 AND role=$2 AND scope_type=$3 AND scope_id=$4 AND (custom_role_id=$5 OR (custom_role_id IS NULL AND $5 IS NULL))", uid, role.Code, scope, sid, customID)
			if err != nil {
				return err
			}
			values := store.Row{"expires_at": expires, "created_by": q.User.ID(), "created_at": now(), "note": note}
			if len(rows) != 0 {
				id = store.Int(rows[0]["id"])
				if store.Bool(rows[0]["active"]) {
					return conflict("此账号已有同一范围的角色授权")
				}
				values["revoked_at"] = nil
				return store.Update(ctx, tx, "role_bindings", id, values)
			}
			values["subject_type"], values["subject_id"], values["role"] = "user", uid, role.Code
			values["custom_role_id"] = customID
			values["scope_type"], values["scope_id"] = scope, sid
			id, err = store.Insert(ctx, tx, "role_bindings", values)
			return err
		})
		if e != nil {
			return nil, e
		}
		q.AuditContext("binding.create", id, store.Row{"object_name": store.String(account["username"]) + " · " + role.Name,
			"user_id": uid, "role": role.Code, "scope_type": scope, "scope_id": sid, "scope_name": scopeName})
		return store.Row{"id": id}, nil
	})
	s.Handle("DELETE", "/api/bindings/{id}", "authenticated", false, false, func(q *Request) (any, error) {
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
		result, e := s.DB.Exec(q.Context(), "UPDATE role_bindings SET revoked_at=CURRENT_TIMESTAMP WHERE id=$1 AND revoked_at IS NULL", q.ID())
		if e != nil {
			return nil, e
		}
		if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			return nil, conflict("该授权已撤销")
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
		q.AuditContext("binding.revoke", q.ID(), store.Row{"object_name": strings.Join(names, " · "), "user_id": uid,
			"role": store.String(r["role"]), "scope_type": scope, "scope_id": sid, "scope_name": grantScopeName(target, scope)})
		return nil, nil
	})
}

func bindingRole(roles map[string]access.Role, row store.Row) access.Role {
	role := roles[store.String(row["role"])]
	if role.ID != store.Int(row["custom_role_id"]) {
		return access.Role{}
	}
	return role
}

func grantPlatformAdmin(ctx context.Context, tx *sql.Tx, id, actor int64) error {
	r, err := tx.ExecContext(ctx, "UPDATE role_bindings SET revoked_at=NULL,expires_at=NULL,created_at=CURRENT_TIMESTAMP,created_by=$2 WHERE subject_type='user' AND subject_id=$1 AND role='platform_admin' AND custom_role_id IS NULL AND scope_type='global' AND scope_id=0", id, actor)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 0 {
		return err
	}
	_, err = store.Insert(ctx, tx, "role_bindings", store.Row{"subject_type": "user", "subject_id": id, "role": "platform_admin", "scope_type": "global", "scope_id": 0, "created_at": now(), "created_by": actor})
	return err
}

func accountHasAdminGrant(ctx context.Context, db store.Queryer, id int64) (bool, error) {
	r, err := store.One(ctx, db, `SELECT EXISTS(SELECT 1 FROM role_bindings WHERE subject_type='user' AND subject_id=$1
		AND role='platform_admin' AND custom_role_id IS NULL AND scope_type='global' AND scope_id=0 AND revoked_at IS NULL
		AND (expires_at IS NULL OR expires_at>CURRENT_TIMESTAMP)) AS enabled`, id)
	return store.Bool(r["enabled"]), err
}

var _ = fmt.Sprintf
