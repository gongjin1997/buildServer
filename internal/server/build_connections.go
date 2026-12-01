package server

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"strings"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

// 空的授权前缀表示整个组织。按路径段匹配，避免将同名前缀的相邻仓库算入授权。
func repositoryAllowed(repository string, value any) bool {
	if !buildengine.ValidRepository(repository) {
		return false
	}
	prefixes := store.Strings(value)
	if len(prefixes) == 0 {
		return true
	}
	for _, prefix := range prefixes {
		prefix = strings.TrimSuffix(prefix, "/")
		if prefix != "" && (repository == prefix || strings.HasPrefix(repository, prefix+"/")) {
			return true
		}
	}
	return false
}

func validateLegacySources(ctx context.Context, db store.Queryer, project, registry any, host string, data store.Row) error {
	refs := []string{}
	if base := strings.TrimSpace(store.String(data["base_image"])); base != "" && base != "scratch" {
		refs = append(refs, base)
	}
	for _, field := range []string{"full_template", "incremental_template"} {
		stages := map[string]bool{}
		for _, line := range legacyTemplateLines(store.String(data[field])) {
			parts := strings.Fields(line)
			if len(parts) == 0 {
				continue
			}
			// COPY --from=<镜像> 与 RUN --mount=...,from=<镜像> 同样会拉取镜像，必须与 FROM 一样校验项目授权（BLD-02）。
			for _, ref := range legacyStageReferences(parts) {
				if _, numeric := strconv.Atoi(ref); numeric != nil && !stages[strings.ToLower(ref)] && ref != "{{BASE_IMAGE}}" {
					refs = append(refs, ref)
				}
			}
			if !strings.EqualFold(parts[0], "FROM") {
				continue
			}
			i := 1
			for i < len(parts) && strings.HasPrefix(parts[i], "--") {
				i++
			}
			if i == len(parts) {
				return invalid("Dockerfile 的 FROM 指令缺少镜像")
			}
			ref := parts[i]
			if !strings.EqualFold(ref, "scratch") && !stages[strings.ToLower(ref)] && ref != "{{BASE_IMAGE}}" {
				refs = append(refs, ref)
			}
			if i+2 < len(parts) && strings.EqualFold(parts[i+1], "AS") {
				stages[strings.ToLower(parts[i+2])] = true
			}
		}
	}
	if len(refs) == 0 {
		return nil
	}
	rows, err := store.Query(ctx, db, "SELECT namespace,base_prefixes_json FROM project_registry_orgs WHERE project_id=$1 AND registry_id=$2", project, store.Int(registry))
	if err != nil {
		return err
	}
	for _, ref := range refs {
		repo, _, err := imageReference(host, ref)
		org, path, found := strings.Cut(repo, "/")
		if err != nil || !found || !slices.ContainsFunc(rows, func(r store.Row) bool {
			return r["namespace"] == org && repositoryAllowed(path, r["base_prefixes_json"])
		}) {
			return fail(403, "REGISTRY_SOURCE_DENIED", "项目未授权该基础镜像的仓库、组织或路径")
		}
	}
	return nil
}

// legacyTemplateLines 把 Dockerfile 模板按指令拆行（续行合并）。
func legacyTemplateLines(template string) []string {
	return strings.Split(strings.ReplaceAll(strings.ReplaceAll(template, "\r\n", "\n"), "\\\n", " "), "\n")
}

// legacyStageReferences 返回指令参数中通过 --from= 或 --mount=...,from= 引用的镜像或构建阶段。
func legacyStageReferences(parts []string) []string {
	refs := []string{}
	for _, part := range parts[1:] {
		if !strings.HasPrefix(part, "--") {
			break
		}
		lower := strings.ToLower(part)
		switch {
		case strings.HasPrefix(lower, "--from="):
			refs = append(refs, part[len("--from="):])
		case strings.HasPrefix(lower, "--mount="):
			for _, kv := range strings.Split(part[len("--mount="):], ",") {
				if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(strings.TrimSpace(k), "from") && v != "" {
					refs = append(refs, v)
				}
			}
		}
	}
	return refs
}

// legacyTemplateInstructions 是不具备 build.template.manage 的用户可在非 ERP 模板中使用的指令；
// RUN/ADD/SHELL/ONBUILD 会在构建机上执行命令或下载外部内容（BLD-02）。
var legacyTemplateInstructions = map[string]bool{"FROM": true, "ARG": true, "WORKDIR": true, "COPY": true, "ENV": true, "LABEL": true, "EXPOSE": true, "USER": true, "CMD": true, "ENTRYPOINT": true, "VOLUME": true, "STOPSIGNAL": true, "HEALTHCHECK": true, "MAINTAINER": true}

var dockerfileDirective = regexp.MustCompile(`(?i)^#\s*(syntax|escape|check)\s*=`)

func validateLegacyTemplate(template string) error {
	for _, line := range legacyTemplateLines(template) {
		trimmed := strings.TrimSpace(line)
		if dockerfileDirective.MatchString(trimmed) {
			return fail(403, "BUILD_TEMPLATE_DENIED", "非 ERP 构建模板不允许解析器指令，请由具备模板管理权限的管理员维护")
		}
		parts := strings.Fields(trimmed)
		if len(parts) == 0 || strings.HasPrefix(parts[0], "#") || strings.EqualFold(parts[0], "{{COPY_FILES}}") {
			continue
		}
		instruction := strings.ToUpper(parts[0])
		if !legacyTemplateInstructions[instruction] {
			return fail(403, "BUILD_TEMPLATE_DENIED", "非 ERP 构建模板不允许 "+parts[0]+" 指令，请由具备模板管理权限的管理员维护")
		}
	}
	return nil
}

// Unqualified grants from early installations refer only to the original single registry.
func (s *Server) projectRegistries(ctx context.Context, project any, repository string) ([]store.Row, error) {
	return s.projectRegistriesFrom(ctx, s.DB.SQL, project, repository)
}

func (s *Server) projectRegistriesFrom(ctx context.Context, db store.Queryer, project any, repository string) ([]store.Row, error) {
	rows, err := store.Query(ctx, db, `SELECT g.registry_id AS id,g.namespace AS organization,g.base_prefixes_json,r.name,v.number AS version,p.tiers,v.attributes FROM project_registry_orgs g
		LEFT JOIN resources r ON r.id=g.registry_id AND r.deleted_at IS NULL
		LEFT JOIN resource_versions v ON v.id=r.current_version_id LEFT JOIN registry_connections p ON p.resource_id=r.id
		WHERE g.project_id=$1 AND (g.registry_id=0 OR (r.id IS NOT NULL AND r.scope_type='platform' AND p.enabled=TRUE AND p.status<>'draft')) ORDER BY r.name,g.namespace`, project)
	if err != nil {
		return nil, err
	}
	out := []store.Row{}
	for _, r := range rows {
		if !repositoryAllowed(repository, r["base_prefixes_json"]) {
			continue
		}
		delete(r, "base_prefixes_json")
		if store.Int(r["id"]) == 0 {
			c := s.current()
			if c.Registry.Server == "" {
				continue
			}
			r["name"] = "原平台镜像仓库"
			r["server"] = registryHost(c.Registry.Server)
			r["version"] = c.Version
			r["tiers"] = allTiers()
			r["timeout"] = c.Registry.RequestTimeout().Seconds()
			r["endpoint"], _ = buildengine.RegistryEndpoint(c.Registry)
		} else {
			r["server"] = store.Object(r["attributes"])["server"]
			r["timeout"] = store.Object(r["attributes"])["timeout"]
			r["tiers"] = store.Strings(r["tiers"])
			cfg, err := s.pushConfiguration(ctx, db, r["id"], r["version"])
			if err != nil {
				return nil, err
			}
			cfg.Server = store.String(r["server"])
			r["endpoint"], _ = buildengine.RegistryEndpoint(cfg)
		}
		r["current_version"], r["current_endpoint"] = r["version"], r["endpoint"]
		delete(r, "attributes")
		out = append(out, r)
	}
	return out, nil
}
func (s *Server) resolveBuildConnection(q *Request, app, m store.Row) (liveSettings, store.Row, error) {
	ctx := q.Context()
	current := s.current()
	options, err := s.projectRegistries(ctx, app["project_id"], store.String(store.Object(app["data"])["repository"]))
	if err != nil {
		return current, nil, err
	}
	var selected store.Row
	org := store.String(store.Object(app["data"])["organization"])
	if explicit := store.String(m["organization"]); explicit != "" {
		org = explicit
	}
	for _, option := range options {
		if id := store.Int(m["registry_id"]); id > 0 && store.Int(option["id"]) != id {
			continue
		}
		if org != "" && org != store.String(option["organization"]) {
			continue
		}
		if q.User.ProductionRegistries[store.Int(option["id"])] && !q.User.InTier("project", store.Int(app["project_id"]), "build.run", "prod") {
			if store.Int(m["registry_id"]) > 0 {
				return current, nil, forbidden()
			}
			continue
		}
		if selected != nil {
			return current, nil, invalid("请选择构建目标仓库和已授权的组织")
		}
		selected = option
	}
	if selected == nil {
		return current, nil, invalid("该项目尚未授权所选仓库和组织，请在项目详情中配置")
	}
	cfg, err := s.connectionAt(ctx, selected["id"], selected["version"], registryBuildRead)
	if err == nil {
		cfg.Registry.Organization = store.String(selected["organization"])
	}
	if err == nil {
		err = validateLegacySources(ctx, s.DB.Reader(ctx), app["project_id"], selected["id"], registryHost(cfg.Registry.Server), store.Object(app["data"]))
	}
	return cfg, selected, err
}
func (s *Server) projectRegistryRoutes() {
	s.Handle("GET", "/api/apps/{id}/build-targets", "build.run", false, false, func(q *Request) (any, error) {
		app, err := s.get(q.Context(), "apps", q.ID())
		if err != nil {
			return nil, err
		}
		pid := store.Int(app["project_id"])
		if !q.User.In("project", pid, "build.run") {
			return nil, missing()
		}
		if app["build_profile"] == buildengine.ERPProfile {
			id := q.Int("environment_id")
			if id == 0 {
				envs, err := s.erpBuildEnvironments(q, app)
				if err != nil {
					return nil, err
				}
				if len(envs) == 1 {
					onlyID := store.Int(envs[0]["id"])
					if env, envErr := s.erpBuildEnvironment(q, app, onlyID); envErr == nil {
						if options, optErr := s.erpPushOptions(q.Context(), s.DB.SQL, app, env); optErr == nil {
							for _, option := range options {
								s.describeERPBuildSource(q.Context(), env, option)
							}
							return visibleBuildTargets(q, store.Row{
								"items":        options,
								"environments": envs,
								"environment":  store.Row{"id": onlyID, "name": env["name"], "tier": env["tier"], "erp_base_image": env["erp_base_image"]},
							}), nil
						}
					}
				}
				return visibleBuildTargets(q, store.Row{"items": []store.Row{}, "environments": envs}), nil
			}
			env, err := s.erpBuildEnvironment(q, app, id)
			if err != nil {
				return nil, err
			}
			options, err := s.erpPushOptions(q.Context(), s.DB.SQL, app, env)
			if err == nil {
				for _, option := range options {
					s.describeERPBuildSource(q.Context(), env, option)
				}
			}
			resp := store.Row{"items": options, "environment": store.Row{"id": id, "name": env["name"], "tier": env["tier"], "erp_base_image": env["erp_base_image"]}}
			if q.R.URL.Query().Get("include_environments") == "true" {
				if envs, envErr := s.erpBuildEnvironments(q, app); envErr == nil {
					resp["environments"] = envs
				}
			}
			return visibleBuildTargets(q, resp), err
		}
		rows, err := s.projectRegistries(q.Context(), pid, store.String(store.Object(app["data"])["repository"]))
		if !q.User.InTier("project", pid, "build.run", "prod") {
			rows = slices.DeleteFunc(rows, func(r store.Row) bool { return q.User.ProductionRegistries[store.Int(r["id"])] })
		}
		if org := store.String(store.Object(app["data"])["organization"]); org != "" {
			var preferred []store.Row
			for _, row := range rows {
				if row["organization"] == org {
					preferred = append(preferred, row)
				}
			}
			if len(preferred) == 1 {
				preferred[0]["default"] = true
			}
		}
		return visibleBuildTargets(q, store.Row{"items": rows}), err
	})
	s.Handle("GET", "/api/environments/erp-base-connections", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.Can("environment.config") {
			return nil, forbidden()
		}
		ctx := q.Context()
		env := store.Row{}
		if id := q.Int("environment_id"); id > 0 {
			var err error
			env, err = s.get(ctx, "environments", id)
			if err != nil {
				return nil, err
			}
		}
		if tier := q.R.URL.Query().Get("tier"); tier != "" {
			if !validTier(tier) && !(tier == "staging" && env["tier"] == tier) {
				return nil, invalid("环境级别无效")
			}
			env["tier"] = tier
		}
		rows, err := s.erpPullOptions(ctx, s.DB.SQL, env)
		if err != nil {
			return nil, err
		}
		return store.Row{"items": rows}, nil
	})
	s.Handle("GET", "/api/projects/registry-options", "project.manage", false, false, func(q *Request) (any, error) {
		if !q.User.Can("project.manage") {
			return nil, forbidden()
		}
		rows, err := s.DB.Query(q.Context(), registrySelect+" AND r.scope_type='platform' AND p.enabled=TRUE AND p.status<>'draft' ORDER BY r.name")
		if err != nil {
			return nil, err
		}
		out := []store.Row{}
		for _, r := range rows {
			out = append(out, store.Row{"id": r["id"], "name": r["name"], "server": store.Object(r["attributes"])["server"], "tiers": store.Strings(r["tiers"])})
		}
		return store.Row{"items": out}, nil
	})
	s.Handle("PUT", "/api/projects/{id}/registry-orgs", "project.manage", false, false, func(q *Request) (any, error) {
		if !q.User.Can("project.manage") {
			return nil, forbidden()
		}
		if _, err := s.get(q.Context(), "projects", q.ID()); err != nil {
			return nil, err
		}
		m, err := q.Body()
		if err != nil {
			return nil, err
		}
		rawOrgs, ok := m["registry_orgs"]
		if !ok {
			return nil, invalid("请提供 registry_orgs 授权列表")
		}
		if _, isArr := rawOrgs.([]any); !isArr {
			return nil, invalid("registry_orgs 必须为数组")
		}
		err = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			return s.saveProjectOrgsTx(q.Context(), tx, q.ID(), store.Array(rawOrgs))
		})
		if err != nil {
			return nil, err
		}
		q.Audit("project.registry_orgs.save", q.ID())
		orgs, err := s.DB.Query(q.Context(), "SELECT g.namespace,g.base_prefixes_json,g.registry_id,r.name AS registry_name FROM project_registry_orgs g LEFT JOIN resources r ON r.id=g.registry_id WHERE g.project_id=$1 ORDER BY r.name,g.namespace", q.ID())
		if err != nil {
			return nil, err
		}
		for _, org := range orgs {
			org["base_prefixes"] = store.Array(org["base_prefixes_json"])
			delete(org, "base_prefixes_json")
		}
		return store.Row{"registry_orgs": orgs}, nil
	})
}

func (s *Server) saveProjectOrgsTx(ctx context.Context, tx *sql.Tx, id int64, orgs []any) error {
	if _, err := store.One(ctx, tx, "SELECT id FROM projects WHERE id=$1 FOR UPDATE", id); err != nil {
		return err
	}
	old, err := store.Query(ctx, tx, "SELECT registry_id,namespace FROM project_registry_orgs WHERE project_id=$1", id)
	if err != nil {
		return err
	}
	previous := map[string]bool{}
	for _, row := range old {
		previous[store.String(row["registry_id"])+"/"+store.String(row["namespace"])] = true
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM project_registry_orgs WHERE project_id=$1", id); err != nil {
		return err
	}
	for _, x := range orgs {
		m := store.Object(x)
		org := strings.TrimSpace(store.String(m["namespace"]))
		if !registryOrganization.MatchString(org) {
			return invalid("镜像组织格式无效")
		}
		rid := store.Int(m["registry_id"])
		if rid == 0 {
			rows, err := store.Query(ctx, tx, "SELECT resource_id FROM registry_connections WHERE preset_key='legacy'")
			if err != nil {
				return err
			}
			if len(rows) > 0 {
				rid = store.Int(rows[0]["resource_id"])
			}
		}
		if rid > 0 && !previous[store.String(rid)+"/"+org] {
			if _, err := store.One(ctx, tx, "SELECT r.id FROM resources r JOIN registry_connections p ON p.resource_id=r.id WHERE r.id=$1 AND r.scope_type='platform' AND r.deleted_at IS NULL AND p.enabled=TRUE AND p.status<>'draft' FOR UPDATE OF r", rid); err != nil {
				return invalid("请选择可用的平台仓库")
			}
		}
		prefixes := store.Array(m["base_prefixes"])
		if _, ok := m["base_prefixes"].([]any); m["base_prefixes"] != nil && !ok {
			if _, typed := m["base_prefixes"].([]string); !typed {
				return invalid("镜像仓库授权前缀必须为数组")
			}
		}
		for _, value := range prefixes {
			prefix, ok := value.(string)
			if !ok || !buildengine.ValidRepository(strings.TrimSuffix(prefix, "/")) {
				return invalid("镜像仓库授权前缀无效")
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO project_registry_orgs(project_id,registry_id,namespace,base_prefixes_json) VALUES($1,$2,$3,$4)", id, rid, org, store.JSON(store.Array(m["base_prefixes"]))); err != nil {
			return err
		}
	}
	return nil
}
