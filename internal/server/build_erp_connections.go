package server

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

const defaultERPBaseImage = "swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp_sdk/java:8-huawei-r30-arm64"

func (s *Server) erpPullOptions(ctx context.Context, db store.Queryer, env store.Row) ([]store.Row, error) {
	rows, err := store.Query(ctx, db, registrySelect+" AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$1)) ORDER BY r.name,r.id", store.Int(env["id"]))
	if err != nil {
		return nil, err
	}
	out := []store.Row{}
	for _, row := range rows {
		if store.Bool(row["enabled"]) && row["status"] != "draft" && usableInTier(row["tiers"], store.String(env["tier"])) && store.Int(row["version"]) > 0 {
			server := store.String(store.Object(row["attributes"])["server"])
			item := store.Row{"id": row["id"], "name": row["name"], "version": row["version"], "current_version": row["version"], "server": server}
			if cfg, cfgErr := s.pushConfiguration(ctx, db, row["id"], row["version"]); cfgErr == nil {
				cfg.Server = server
				if endpoint, epErr := buildengine.RegistryEndpoint(cfg); epErr == nil {
					item["endpoint"] = endpoint
					item["current_endpoint"] = endpoint
				}
			}
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *Server) environmentERPFields(ctx context.Context, db store.Queryer, fields, m, old store.Row) error {
	image := defaultERPBaseImage
	if old != nil {
		image = store.String(old["erp_base_image"])
	}
	if supplied, ok := m["erp_base_image"]; ok {
		image = strings.TrimSpace(store.String(supplied))
	}
	host, _, _, err := buildengine.ERPImageReference(image)
	if err != nil {
		return invalid(err.Error())
	}
	fields["erp_base_image"] = image
	id := store.Int(old["erp_base_registry_id"])
	if supplied, ok := m["erp_base_registry_id"]; ok {
		id = store.Int(supplied)
	}
	// erp_base_registry_version 已废弃，仅保留兼容列，不再读写环境固定版本。
	fields["erp_base_registry_id"] = nil
	if id == 0 {
		return nil
	}
	options, err := s.erpPullOptions(ctx, db, store.Row{"id": old["id"], "tier": fields["tier"]})
	if err != nil {
		return err
	}
	for _, item := range options {
		if store.Int(item["id"]) != id {
			continue
		}
		if !strings.EqualFold(registryHost(store.String(item["server"])), host) {
			return invalid("基础镜像和拉取连接必须属于相同的仓库域名")
		}
		fields["erp_base_registry_id"] = item["id"]
		return nil
	}
	return invalid("请选择适用于当前环境级别的拉取连接")
}

func (s *Server) erpRootConnection(ctx context.Context, db store.Queryer, env store.Row, host string) (store.Row, error) {
	options, err := s.erpPullOptions(ctx, db, env)
	if err != nil {
		return nil, err
	}
	explicit := store.Int(env["erp_base_registry_id"])
	if explicit > 0 {
		for _, item := range options {
			if store.Int(item["id"]) == explicit {
				if strings.EqualFold(registryHost(store.String(item["server"])), host) {
					return item, nil
				}
				break
			}
		}
		return nil, conflict("环境基础镜像的拉取连接不可用，请在环境基本信息中更新")
	}
	bound, err := erpEnvironmentRegistry(ctx, db, env["id"])
	if err != nil {
		return nil, err
	}
	var matches []store.Row
	for _, item := range options {
		if store.Int(item["id"]) == store.Int(bound["target_id"]) && strings.EqualFold(registryHost(store.String(item["server"])), host) {
			return item, nil
		}
		if strings.EqualFold(registryHost(store.String(item["server"])), host) {
			matches = append(matches, item)
		}
	}
	switch len(matches) {
	case 0:
		return nil, conflict("基础镜像所在仓库没有可用的拉取连接，请在环境基本信息中配置")
	case 1:
		return matches[0], nil
	default:
		return nil, conflict("基础镜像域名匹配多个拉取连接，请在环境基本信息中选择")
	}
}

func erpEnvironmentRegistry(ctx context.Context, db store.Queryer, environment any) (store.Row, error) {
	r, err := store.One(ctx, db, "SELECT target_id,target_organization FROM environment_selections WHERE environment_id=$1 AND requirement='swr' AND target_type='swr'", environment)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func (s *Server) erpBuildEnvironments(q *Request, app store.Row) ([]store.Row, error) {
	rows, err := s.DB.Query(q.Context(), `SELECT e.id,e.name,e.code,e.tier,e.version,e.erp_base_image,
		EXISTS(SELECT 1 FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE pn.project_id=$1 AND n.environment_id=e.id AND n.deleted_at IS NULL) AS project_assigned
		FROM environments e WHERE e.deleted_at IS NULL ORDER BY e.name,e.id`, app["project_id"])
	if err != nil {
		return nil, err
	}
	out := []store.Row{}
	for _, row := range rows {
		if row["tier"] == "prod" && !q.User.InTier("project", store.Int(app["project_id"]), "build.run", row["tier"]) {
			continue
		}
		if store.Bool(row["project_assigned"]) || s.envVisible(q.Context(), q.User, store.Int(row["id"])) {
			delete(row, "project_assigned")
			out = append(out, row)
		}
	}
	return out, nil
}

func (s *Server) erpBuildEnvironment(q *Request, app store.Row, id int64) (store.Row, error) {
	if id <= 0 {
		return nil, invalid("请选择构建环境")
	}
	// 直接校验单个目标环境，消除全量环境 N+1 扫描。
	row, err := s.DB.One(q.Context(), `SELECT e.*,
		EXISTS(SELECT 1 FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE pn.project_id=$1 AND n.environment_id=e.id AND n.deleted_at IS NULL) AS project_assigned
		FROM environments e WHERE e.id=$2 AND e.deleted_at IS NULL`, app["project_id"], id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, missing()
	}
	if err != nil {
		return nil, err
	}
	if !store.Bool(row["project_assigned"]) && !s.envVisible(q.Context(), q.User, id) {
		return nil, missing()
	}
	if row["tier"] == "prod" && !q.User.InTier("project", store.Int(app["project_id"]), "build.run", row["tier"]) {
		return nil, forbidden()
	}
	delete(row, "project_assigned")
	return row, nil
}

// erpPushOptions 列出环境可用、项目已授权的推送仓库与组织，并按 DESIGN §4.3 标记默认组织：
// 应用分环境组织 > 环境默认组织 > 应用默认组织 > 唯一授权组织 > 连接配置组织。
func (s *Server) erpPushOptions(ctx context.Context, db store.Queryer, app, env store.Row) ([]store.Row, error) {
	appData := store.Object(app["data"])
	tier := store.String(env["tier"])
	options, err := s.projectRegistriesFrom(ctx, db, app["project_id"], appRepositoryFor(appData, tier))
	if err != nil {
		return nil, err
	}
	bound, err := erpEnvironmentRegistry(ctx, db, env["id"])
	if err != nil {
		return nil, err
	}
	boundID := store.Int(bound["target_id"])
	// The connection bound to the environment's SWR slot is listed first.
	var preferred, others []store.Row
	for _, item := range options {
		if !usableInTier(item["tiers"], tier) {
			continue
		}
		if boundID > 0 && store.Int(item["id"]) == boundID {
			preferred = append(preferred, item)
		} else {
			others = append(others, item)
		}
	}
	out := append(append([]store.Row{}, preferred...), others...)
	tierOrg := appTierOnlyOrganization(appData, tier)
	appDefaultOrg := strings.TrimSpace(store.String(appData["organization"]))
	markDefault := func(match func(store.Row) bool) {
		for i, item := range out {
			if match(item) {
				cloned := store.Clone(item)
				cloned["default"] = true
				out[i] = cloned
			}
		}
	}
	if len(preferred) == 0 {
		// 环境未绑定可用的目标仓库：分环境组织或默认组织在全部候选中唯一匹配时才标记默认。
		for _, want := range []string{tierOrg, appDefaultOrg} {
			if want == "" {
				continue
			}
			count := 0
			for _, item := range out {
				if store.String(item["organization"]) == want {
					count++
				}
			}
			if count == 1 {
				markDefault(func(item store.Row) bool { return store.String(item["organization"]) == want })
				break
			}
		}
		return out, nil
	}
	granted := func(org string) bool {
		return org != "" && slices.ContainsFunc(preferred, func(item store.Row) bool { return store.String(item["organization"]) == org })
	}
	org := ""
	switch {
	case granted(tierOrg):
		org = tierOrg
	case granted(store.String(bound["target_organization"])):
		// The slot's organization counts only where the project is granted it.
		org = store.String(bound["target_organization"])
	case granted(appDefaultOrg):
		org = appDefaultOrg
	case len(preferred) == 1:
		org = store.String(preferred[0]["organization"])
	default:
		cfg, err := s.pushConfiguration(ctx, db, boundID, store.Int(preferred[0]["version"]))
		if err != nil {
			return nil, err
		}
		org = cfg.Organization
	}
	// 默认始终使用仓库最新配置，仅标记环境默认组织。
	if org != "" {
		markDefault(func(item store.Row) bool {
			return store.Int(item["id"]) == boundID && store.String(item["organization"]) == org
		})
	}
	return out, nil
}

func selectERPPushTarget(options []store.Row, selection store.Row) (store.Row, error) {
	org := store.String(selection["organization"])
	for _, option := range options {
		matches := org != "" && store.Int(option["id"]) == store.Int(selection["registry_id"]) && option["organization"] == org
		if matches || org == "" && store.Int(selection["registry_id"]) == 0 && store.Bool(option["default"]) {
			return option, nil
		}
	}
	return nil, invalid("请选择适用此环境且已授权的推送仓库和组织")
}
