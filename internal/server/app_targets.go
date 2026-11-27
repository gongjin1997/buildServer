package server

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

// 应用中文名称与“应用 × 环境级别”镜像位置的唯一口径（DESIGN §4）。
// 构建、发布、接管与纳管建议都通过本文件的函数解析组织与仓库路径。

const appDisplayNameMaxRunes = 64

func normalizeAppDisplayName(raw any) (string, error) {
	name := strings.TrimSpace(store.String(raw))
	if utf8.RuneCountInString(name) > appDisplayNameMaxRunes {
		return "", invalid("中文名称不能超过 64 个字符")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", invalid("中文名称不能包含换行或控制字符")
		}
	}
	return name, nil
}

func appDisplayName(data store.Row) string {
	return strings.TrimSpace(store.String(data["display_name"]))
}

func normalizeTierRepositories(raw any) (store.Row, error) {
	if raw == nil {
		return store.Row{}, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, invalid("分环境级别仓库路径格式无效")
	}
	out := store.Row{}
	for k, v := range obj {
		tier := strings.TrimSpace(k)
		if !validTier(tier) {
			return nil, invalid("分环境级别仓库路径仅支持 dev、test、prod")
		}
		repo := strings.Trim(strings.TrimSpace(store.String(v)), "/")
		if repo == "" {
			continue
		}
		if err := buildengine.ValidateAppRepository(repo); err != nil {
			return nil, invalid("分环境级别仓库路径无效（" + tier + "）：" + err.Error())
		}
		out[tier] = repo
	}
	return out, nil
}

// normalizeAppTargetFields 规范化中文名称、默认组织与分环境级别组织/仓库路径，ERP 与存量应用共用。
func normalizeAppTargetFields(data store.Row) error {
	if _, ok := data["display_name"]; ok {
		name, err := normalizeAppDisplayName(data["display_name"])
		if err != nil {
			return err
		}
		if name == "" {
			delete(data, "display_name")
		} else {
			data["display_name"] = name
		}
	}
	if org := strings.TrimSpace(store.String(data["organization"])); org != "" {
		if !registryOrganization.MatchString(org) {
			return invalid("镜像组织格式无效")
		}
		data["organization"] = org
	}
	for _, field := range []string{"tier_organizations", "tier_repositories"} {
		raw, ok := data[field]
		if !ok {
			continue
		}
		var normalized store.Row
		var err error
		if field == "tier_organizations" {
			normalized, err = normalizeTierOrganizations(raw)
		} else {
			normalized, err = normalizeTierRepositories(raw)
		}
		if err != nil {
			return err
		}
		if len(normalized) > 0 {
			data[field] = normalized
		} else {
			delete(data, field)
		}
	}
	return nil
}

func appTierRepository(data store.Row, tier string) string {
	tier = strings.TrimSpace(tier)
	if tier == "" {
		return ""
	}
	return strings.Trim(strings.TrimSpace(store.String(store.Object(data["tier_repositories"])[tier])), "/")
}

// appRepositoryFor 返回应用在指定环境级别使用的仓库路径：分环境仓库路径优先，否则为应用镜像仓库。
func appRepositoryFor(data store.Row, tier string) string {
	if repo := appTierRepository(data, tier); repo != "" {
		return repo
	}
	return strings.Trim(strings.TrimSpace(store.String(data["repository"])), "/")
}

// appDataForTier 返回按环境级别展开仓库路径后的应用配置副本，供构建计划与版本读取使用。
func appDataForTier(data store.Row, tier string) store.Row {
	out := store.Clone(data)
	out["repository"] = appRepositoryFor(data, tier)
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

const (
	locationAppTier    = "app_tier"
	locationEnvDefault = "env_default"
	locationService    = "service"
	locationBuild      = "build"
	locationAppDefault = "app_default"
)

var releaseLocationLabels = map[string]string{
	locationAppTier:    "应用分环境镜像位置",
	locationEnvDefault: "环境默认组织",
	locationService:    "服务当前镜像位置",
	locationBuild:      "构建原位置",
	locationAppDefault: "应用默认组织",
}

// releaseLocation 是同一目标仓库连接下可发布的一个“组织/仓库路径”位置。
type releaseLocation struct {
	Key          string
	Organization string
	Repository   string
	Image        string
	GrantOK      bool
	PolicyOK     bool
}

func (l releaseLocation) row() store.Row {
	return store.Row{"location": l.Key, "label": releaseLocationLabels[l.Key], "organization": l.Organization,
		"repository": l.Repository, "image": l.Image, "grant_ok": l.GrantOK, "policy_ok": l.PolicyOK}
}

// releaseLocationCandidates 按“越具体、越明确越优先”给出去重后的候选位置：
// 应用分环境配置 > 环境默认组织 > 纳管服务当前位置 > 构建原位置（同一仓库域名可达时）> 应用默认组织。
func releaseLocationCandidates(appData, spec store.Row, tier, envOrg, buildOrg, buildRepo string, buildReachable bool) []releaseLocation {
	repo := firstNonEmpty(appRepositoryFor(appData, tier), buildRepo)
	out := []releaseLocation{}
	seen := map[string]bool{}
	add := func(key, org, repository string) {
		org = strings.TrimSpace(org)
		repository = strings.Trim(strings.TrimSpace(repository), "/")
		if org == "" || repository == "" || !registryOrganization.MatchString(org) {
			return
		}
		id := org + "/" + repository
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, releaseLocation{Key: key, Organization: org, Repository: repository})
	}
	tierOrg := appTierOnlyOrganization(appData, tier)
	if tierOrg != "" || appTierRepository(appData, tier) != "" {
		add(locationAppTier, firstNonEmpty(tierOrg, envOrg, store.String(appData["organization"]), buildOrg), repo)
	}
	add(locationEnvDefault, envOrg, repo)
	if store.String(spec["mode"]) == "image_only" {
		target := store.Object(spec["target"])
		add(locationService, store.String(target["organization"]), firstNonEmpty(store.String(target["repository"]), repo))
	}
	if buildReachable {
		add(locationBuild, buildOrg, buildRepo)
	}
	add(locationAppDefault, store.String(appData["organization"]), repo)
	return out
}

// pickReleaseLocation 选定发布位置：显式指定时必须存在；自动时取第一个已授权且符合命名空间策略的位置。
func pickReleaseLocation(candidates []releaseLocation, requested string) (releaseLocation, error) {
	requested = strings.TrimSpace(requested)
	if requested != "" && requested != "auto" {
		for _, c := range candidates {
			if c.Key == requested {
				return c, nil
			}
		}
		return releaseLocation{}, invalid("所选发布位置已不可用，请刷新发布计划")
	}
	for _, c := range candidates {
		if c.GrantOK && c.PolicyOK {
			return c, nil
		}
	}
	if len(candidates) > 0 {
		return candidates[0], nil
	}
	return releaseLocation{}, invalid("构建镜像缺少组织或仓库名")
}

func orgNotAllowed(org string) error {
	return fail(403, "REGISTRY_ORGANIZATION_NOT_ALLOWED", "命名空间发布策略不允许镜像组织 "+org+"，请在命名空间策略「允许的镜像组织」中添加，或选择其他发布位置")
}

func imageNotInTarget(image string) error {
	return fail(409, "IMAGE_NOT_IN_TARGET", "目标仓库中没有镜像 "+image+"，请改用镜像所在的发布位置，或在目标环境重新构建")
}

// appDisplayNames 返回应用编号到中文名称的映射，供列表一次性补充显示名称。
func (s *Server) appDisplayNames(ctx context.Context) (map[int64]string, error) {
	rows, err := s.DB.Query(ctx, "SELECT id,data FROM apps WHERE deleted_at IS NULL")
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(rows))
	for _, r := range rows {
		if name := appDisplayName(store.Object(r["data"])); name != "" {
			out[store.Int(r["id"])] = name
		}
	}
	return out, nil
}
