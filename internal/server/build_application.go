package server

import (
	"database/sql"
	"regexp"
	"strconv"
	"strings"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

var erpAppFields = []string{"display_name", "origin_du", "real_du_name", "description", "organization", "tier_organizations", "tier_repositories", "repository", "default_mode", "platform", "initial_tag", "tag_regex", "tag_template", "version_increment", "latest_strategy", "max_layers"}

func normalizeTierOrganizations(raw any) (store.Row, error) {
	if raw == nil {
		return store.Row{}, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, invalid("分环境级别镜像组织格式无效")
	}
	out := store.Row{}
	for k, v := range obj {
		tier := strings.TrimSpace(k)
		if !validTier(tier) {
			return nil, invalid("分环境级别镜像组织仅支持 dev、test、prod")
		}
		org := strings.TrimSpace(store.String(v))
		if org == "" {
			continue
		}
		if !registryOrganization.MatchString(org) {
			return nil, invalid("分环境级别镜像组织格式无效：" + tier)
		}
		out[tier] = org
	}
	return out, nil
}

func appTierOnlyOrganization(data store.Row, tier string) string {
	tier = strings.TrimSpace(tier)
	if tier == "" {
		return ""
	}
	tierOrgs := store.Object(data["tier_organizations"])
	return strings.TrimSpace(store.String(tierOrgs[tier]))
}

func appTierOrganization(data store.Row, tier string) string {
	if org := appTierOnlyOrganization(data, tier); org != "" {
		return org
	}
	return strings.TrimSpace(store.String(data["organization"]))
}

func normalizeERPApp(data store.Row) error {
	for _, field := range erpAppFields {
		if field != "max_layers" && field != "tier_organizations" && field != "tier_repositories" {
			data[field] = strings.TrimSpace(store.String(data[field]))
		}
	}
	if err := normalizeAppTargetFields(data); err != nil {
		return err
	}
	if err := buildengine.ValidateAppRepository(store.String(data["repository"])); err != nil {
		return invalid(err.Error())
	}
	for key, value := range map[string]string{"platform": "linux/arm64", "default_mode": "incremental", "initial_tag": "1.0.0", "version_increment": "carry", "latest_strategy": "version"} {
		if data[key] == "" {
			data[key] = value
		}
	}
	if data["platform"] != "linux/arm64" && data["platform"] != "linux/amd64" {
		return invalid("请选择 ARM64 或 AMD64 构建架构")
	}
	if data["default_mode"] != "full" && data["default_mode"] != "incremental" {
		return invalid("请选择全量或累加构建方式")
	}
	if !buildengine.ValidTag(store.String(data["initial_tag"])) {
		return invalid("初始版本格式无效")
	}
	if raw := store.String(data["tag_regex"]); raw != "" {
		if _, err := regexp.Compile(raw); err != nil {
			return invalid("标签过滤正则无效")
		}
	}
	if template := store.String(data["tag_template"]); template != "" {
		if _, err := buildengine.TemplateTag(template, nil, "20200101"); err != nil {
			return invalid(err.Error())
		}
	}
	if data["version_increment"] != "carry" && data["version_increment"] != "last" {
		return invalid("版本递增规则无效")
	}
	if data["latest_strategy"] != "version" && data["latest_strategy"] != "time" {
		return invalid("最新版本依据无效")
	}
	if raw := store.String(data["max_layers"]); raw == "" {
		data["max_layers"] = 100
	} else {
		layers, err := strconv.Atoi(raw)
		if err != nil || layers < 0 || layers > 127 {
			return invalid("累加层数上限必须是 0 到 127 之间的整数")
		}
		data["max_layers"] = layers
	}
	return nil
}

func appBuildConfigVersion(app store.Row) string {
	return store.Digest([]any{app["id"], app["project_id"], app["name"], app["data"], app["build_profile"], app["updated_at"]})
}

func (s *Server) saveBuildApplication(q *Request, name string, project int64, old, input store.Row) (any, error) {
	ctx := q.Context()
	id := q.ID()
	key := q.R.Header.Get("Idempotency-Key")
	if old == nil && key != "" && (len(key) < 8 || len(key) > 128) {
		return nil, invalid("创建请求标识无效")
	}
	hash := store.Digest(input)
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := store.One(ctx, tx, "SELECT id FROM projects WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", project); err != nil {
			return err
		}
		profile := buildengine.ERPProfile
		fields := store.Row{"name": name, "project_id": project, "updated_at": now()}
		data := store.Row{}
		if old != nil {
			locked, err := store.One(ctx, tx, "SELECT * FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
			if err != nil {
				return err
			}
			if version := store.String(input["build_config_version"]); version != "" && version != appBuildConfigVersion(locked) {
				return conflict("应用已更新，请刷新后重试")
			}
			profile = store.String(locked["build_profile"])
			data = store.Object(locked["data"])
		} else {
			fields["created_at"] = now()
			fields["build_profile"] = profile
			if key != "" {
				if _, err := tx.ExecContext(ctx, "LOCK TABLE apps IN SHARE ROW EXCLUSIVE MODE"); err != nil {
					return err
				}
				existing, err := store.Query(ctx, tx, "SELECT id,erp_create_hash,deleted_at FROM apps WHERE erp_created_by=$1 AND erp_create_key=$2", q.User.ID(), key)
				if err != nil {
					return err
				}
				if len(existing) != 0 {
					if existing[0]["erp_create_hash"] != hash || existing[0]["deleted_at"] != nil {
						return conflict("请求标识已使用")
					}
					id = store.Int(existing[0]["id"])
					return nil
				}
				fields["erp_created_by"], fields["erp_create_key"], fields["erp_create_hash"] = q.User.ID(), key, hash
			}
		}
		nested := store.Object(input["data"])
		if profile == buildengine.ERPProfile {
			if old == nil {
				data["repository"] = buildengine.DefaultRepository(name)
			}
			for _, field := range erpAppFields {
				if v, ok := nested[field]; ok {
					data[field] = v
				}
				if v, ok := input[field]; ok {
					data[field] = v
				}
			}
			if err := normalizeERPApp(data); err != nil {
				return err
			}
		} else {
			before := store.Clone(data)
			for _, row := range []store.Row{nested, input} {
				for field, value := range row {
					switch field {
					case "id", "data", "build_profile", "build_config_version", "created_at", "updated_at":
						continue
					}
					data[field] = value
				}
			}
			// 修改非 ERP 模板时，RUN/ADD 等执行类指令只允许模板管理员维护；未改动的存量模板不影响其他字段保存（BLD-02）。
			if !q.User.Can("build.template.manage") {
				for _, field := range []string{"full_template", "incremental_template"} {
					if store.String(data[field]) != store.String(before[field]) {
						if err := validateLegacyTemplate(store.String(data[field])); err != nil {
							return err
						}
					}
				}
			}
			if repo := strings.TrimSpace(store.String(data["repository"])); repo != "" {
				data["repository"] = repo
				if err := buildengine.ValidateAppRepository(repo); err != nil {
					return invalid(err.Error())
				}
			}
			if err := normalizeAppTargetFields(data); err != nil {
				return err
			}
		}
		data["name"], data["project_id"] = name, project
		fields["display_name"] = strings.TrimSpace(store.String(data["display_name"]))
		fields["origin_du"] = strings.TrimSpace(store.String(data["origin_du"]))
		fields["real_du_name"] = strings.TrimSpace(store.String(data["real_du_name"]))
		fields["data"] = store.JSON(data)
		if old != nil {
			return store.Update(ctx, tx, "apps", id, fields)
		}
		var err error
		id, err = store.Insert(ctx, tx, "apps", fields)
		return err
	})
	if err != nil {
		return nil, err
	}
	q.Audit("apps.save", id)
	app, err := s.get(ctx, "apps", id)
	return s.catalogView("apps", app), err
}

func erpAppMigration(app store.Row) (store.Row, error) {
	if app["build_profile"] == buildengine.ERPProfile {
		return nil, conflict("该应用已使用 ERP 构建")
	}
	old := store.Object(app["data"])
	data := store.Clone(old)
	if err := normalizeERPApp(data); err != nil {
		return nil, err
	}
	return store.Row{
		"checksum": appBuildConfigVersion(app),
		"before":   store.Row{"base_image": old["base_image"], "platform": old["platform"], "target_dir": old["target_dir"], "target_name": old["target_name"], "extract_zip": old["extract_zip"], "push_latest": old["push_latest"]},
		"after":    store.Row{"build_profile": buildengine.ERPProfile, "base_image_source": "构建环境", "target_path": buildengine.ERPArtifactPath, "platform": data["platform"]},
		"data":     data,
	}, nil
}

func (s *Server) erpAppMigrationRoutes() {
	s.Handle("POST", "/api/apps/{id}/build-migration/preview", "app.manage", false, false, func(q *Request) (any, error) {
		app, err := s.get(q.Context(), "apps", q.ID())
		if err != nil {
			return nil, err
		}
		if !q.User.In("project", store.Int(app["project_id"]), "app.manage") {
			return nil, missing()
		}
		plan, err := erpAppMigration(app)
		delete(plan, "data")
		return plan, err
	})
	s.Handle("POST", "/api/apps/{id}/build-migration", "app.manage", false, false, func(q *Request) (any, error) {
		m, err := q.Body()
		if err != nil {
			return nil, err
		}
		if store.String(m["checksum"]) == "" {
			return nil, invalid("请预览应用迁移后再确认")
		}
		ctx := q.Context()
		err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			app, err := store.One(ctx, tx, "SELECT * FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
			if err != nil {
				return err
			}
			if !q.User.In("project", store.Int(app["project_id"]), "app.manage") {
				return missing()
			}
			plan, err := erpAppMigration(app)
			if err != nil {
				return err
			}
			if m["checksum"] != plan["checksum"] {
				return conflict("应用已更新，请重新预览迁移")
			}
			return store.Update(ctx, tx, "apps", q.ID(), store.Row{"data": store.JSON(plan["data"]), "build_profile": buildengine.ERPProfile, "updated_at": now()})
		})
		if err != nil {
			return nil, err
		}
		q.Audit("apps.build-migration", q.ID())
		app, err := s.get(ctx, "apps", q.ID())
		return s.catalogView("apps", app), err
	})
}
