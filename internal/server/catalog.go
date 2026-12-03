package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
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

// globalEnvironmentVisible reports whether an account sees every environment of a tier without a grant on it. A
// production environment also needs production.view platform-wide.
func globalEnvironmentVisible(p *access.Principal, tier any) bool {
	all := p.Can("namespace.view") || p.Can("environment.config") || p.Can("config.manage")
	return all && (tier != "prod" || p.Can("production.view"))
}
func (s *Server) envVisible(ctx context.Context, p *access.Principal, id int64) bool {
	env, err := s.get(ctx, "environments", id)
	if err != nil || !p.SeesProduction("environment", id) {
		return false
	}
	if globalEnvironmentVisible(p, env["tier"]) {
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
			return p.In("environment", id, "environment.config")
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
		nid := store.Int(r["namespace_id"])
		return p.SeesProduction("namespace", nid) && (p.In("namespace", nid, "namespace.view") || p.In("project", store.Int(r["project_id"]), "app.view"))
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
				searchText := store.String(r["name"]) + " " + store.String(r["slug"]) + " " + store.String(r["project_name"]) + " " + appDisplayName(store.Object(r["data"]))
				if q.User.Can("platform.admin") {
					searchText += " " + store.String(store.Object(r["data"])["repository"])
				}
				if search != "" && !strings.Contains(strings.ToLower(searchText), search) {
					continue
				}
				out = append(out, s.visibleCatalogRecord(q, kind, r))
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
			out := s.visibleCatalogRecord(q, kind, r)
			if kind == "projects" && q.User.Can("platform.admin") {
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
					if !q.User.InTier("namespace", q.ID(), manage, tier) || !q.User.In("environment", store.Int(m["environment_id"]), manage) {
						return nil, forbidden()
					}
					if !validTier(tier) && !(tier == "staging" && old != nil && old["tier"] == tier) {
						return nil, invalid("环境级别无效")
					}
					fields["cluster_id"] = cid
					fields["tier"] = tier
					fields["environment_id"] = nullable(m["environment_id"])
					if !keepsNamespaceRegistration(old, fields) {
						if err := clusterTier(q.Context(), s.DB.SQL, cid, tier); err != nil {
							return nil, err
						}
					}
					if _, present := m["policy"]; present || old == nil {
						if err := delivery.ValidatePolicy(store.Object(m["policy"])); err != nil {
							return nil, invalid(err.Error())
						}
						// Production releases need approval at any time: no 工作时间 outside which approval is waived.
						if store.Object(m["policy"])["approval_hours"] != nil && (tier == "prod" || tier == "staging") {
							return nil, invalid("生产命名空间始终需要审批，不能设置免审批时段")
						}
						fields["policy_json"] = store.JSON(store.Object(m["policy"]))
					}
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
							if !q.User.Can("platform.admin") {
								return forbidden()
							}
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
				return s.visibleCatalogRecord(q, kind, r), e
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
			if !q.User.In("namespace", nid, "project.manage") {
				return forbidden()
			}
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
			if !q.User.In("namespace", nid, "project.manage") {
				return forbidden()
			}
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

// keepsNamespaceRegistration reports whether an update leaves the registration itself (name, cluster, environment and
// level) as it was and only changes the namespace's own settings, such as its release policy (发布审批). Those settings
// do not need a usable cluster connection: the release checks the cluster when it runs.
func keepsNamespaceRegistration(old, fields store.Row) bool {
	return old != nil && store.String(fields["name"]) == store.String(old["name"]) && store.Int(fields["cluster_id"]) == store.Int(old["cluster_id"]) &&
		store.Int(fields["environment_id"]) == store.Int(old["environment_id"]) && store.String(fields["tier"]) == store.String(old["tier"])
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
		if method == "POST" || !keepsNamespaceRegistration(previous, fields) {
			if err := clusterTier(ctx, tx, fields["cluster_id"], store.String(fields["tier"])); err != nil {
				return err
			}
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
func (s *Server) visibleCatalogRecord(q *Request, kind string, row store.Row) store.Row {
	if kind == "apps" && !q.User.Can("platform.admin") {
		app := selectFields(row, "id", "name", "project_id", "project_name", "created_at", "updated_at")
		data := store.Object(row["data"])
		app["display_name"] = appDisplayName(data)
		if q.User.In("project", store.Int(row["project_id"]), "build.run") {
			app["build_profile"], app["default_mode"] = row["build_profile"], data["default_mode"]
		}
		return app
	}
	return s.catalogView(kind, row)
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
			existing, ok := out[k]
			if !ok || ((k == "display_name" || k == "origin_du" || k == "real_du_name") && store.String(existing) == "" && store.String(v) != "") {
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
