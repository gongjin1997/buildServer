package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

const (
	buildCatalogTimeout = 50 * time.Second
	buildPreviewTimeout = 90 * time.Second
)

func buildReadError(source string, err, fallback error) error {
	var problem *buildengine.RegistryError
	if errors.As(err, &problem) {
		status := 502
		if problem.Code == "REGISTRY_TIMEOUT" {
			status = 504
		}
		return fail(status, problem.Code, source+" · "+problem.Error())
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fail(504, "REGISTRY_TIMEOUT", source+"读取超时，请检查仓库或认证服务响应后重试")
	}
	return fallback
}

// 构建页和应用版本详情从同一目标仓库取标签。详情另外读取上一版本元数据。
func (s *Server) appVersions(q *Request, details bool) (any, error) {
	ctx := q.Context()
	app, err := s.get(ctx, "apps", q.ID())
	if err != nil {
		return nil, err
	}
	permission := "build.run"
	if details {
		permission = "app.view"
	}
	if !q.User.In("project", store.Int(app["project_id"]), permission) {
		return nil, missing()
	}
	selection := store.Row{"environment_id": q.Int("environment_id"), "registry_id": q.Int("registry_id"),
		"registry_version": q.Int("registry_version"), "organization": q.R.URL.Query().Get("organization")}
	var cfg liveSettings
	var target store.Row
	var scope erpBuildScope
	var reserved []string
	erp := app["build_profile"] == buildengine.ERPProfile
	var located store.Row
	if erp && !details && locateRequested(q, selection) {
		pick, info, err := s.locateERPPushTarget(q, app, store.Int(selection["environment_id"]))
		if err != nil {
			return nil, err
		}
		if pick != nil {
			selection["registry_id"], selection["organization"] = pick["id"], pick["organization"]
		}
		located = info
	}
	if erp {
		scope, err = s.erpBuildScope(q, app, selection)
		if err != nil {
			return nil, err
		}
		target = scope.push
		cfg = scope.target.settings
		reserved, err = s.reservedBuildTags(ctx, erpDestination(app, scope.environment, target))
	} else {
		cfg, target, err = s.resolveBuildConnection(q, app, selection)
		if err == nil {
			destRepo := registryHost(cfg.Registry.Server) + "/" + strings.Trim(store.String(target["organization"]), "/") + "/" + strings.Trim(store.String(store.Object(app["data"])["repository"]), "/")
			reserved, err = s.reservedBuildTags(ctx, destRepo)
		}
	}
	if err != nil {
		return nil, err
	}
	data := store.Clone(store.Object(app["data"]))
	if erp {
		data = appDataForTier(data, store.String(scope.environment["tier"]))
	}
	data["organization"] = target["organization"]
	timeout := max(buildCatalogTimeout, 2*cfg.Registry.RequestTimeout()-10*time.Second)
	if details {
		timeout = max(buildPreviewTimeout, 3*cfg.Registry.RequestTimeout())
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	versionContext := buildengine.WithRegistryLog(ctx, "registry_id", target["id"], "registry_version", target["version"], "credential_purpose", "version_read", "build_role", "target_versions")
	registry := s.registryClient(cfg)
	org := store.String(target["organization"])
	var result store.Row
	if details {
		result, err = buildengine.VersionDetails(versionContext, registry, data, org, reserved)
	} else {
		result, err = buildengine.VersionCatalog(versionContext, registry, data, org, reserved)
	}
	if err != nil {
		source := "应用镜像版本"
		if name := strings.TrimSpace(store.String(target["name"])); name != "" {
			source = fmt.Sprintf("应用镜像版本（%s）", name)
		}
		fallback := invalid(err.Error())
		if details {
			fallback = fail(502, "REGISTRY_UNAVAILABLE", err.Error())
		}
		return nil, buildReadError(source, err, fallback)
	}

	if erp {
		if scope.rootErr == nil {
			result["root_connection"] = scope.root.public()
		} else {
			result["root_error"] = impactError(scope.rootErr)
		}
		history, err := s.erpHistory(ctx, app, scope)
		if err != nil {
			return nil, err
		}
		if len(history) > 0 {
			root, err := s.readERPRoot(ctx, scope, store.String(data["platform"]))
			if err != nil {
				if q.Context().Err() != nil {
					return nil, q.Context().Err()
				}
				warning := "应用仓库标签已读取，但无法核对环境基础镜像：" + impactError(err)
				if previous := store.String(result["warning"]); previous != "" {
					warning = previous + "。" + warning
				}
				result["warning"] = warning
			} else {
				result["base_candidates"] = erpCandidateTags(history, root.digest, store.Strings(result["tags"]))
			}
		}
	}
	if !q.User.Can("platform.admin") {
		delete(result, "root_connection")
	}
	if located != nil {
		// The page selects the organization this catalog was read from.
		for key, value := range located {
			result[key] = value
		}
		result["registry_id"], result["registry_version"], result["organization"] = target["id"], target["version"], target["organization"]
	}
	if !details {
		return result, nil
	}
	// ERP 旧客户端用 items 分页选择兼容基线。tags 始终是仓库实有标签，包括外部推送的镜像。
	items := []store.Row{}
	if erp {
		if candidates, ok := result["base_candidates"].([]store.Row); ok {
			items = candidates
		}
	} else {
		for _, tag := range store.Strings(result["tags"]) {
			items = append(items, store.Row{"tag": tag})
		}
	}
	response := page(q, items)
	for _, key := range []string{"tags", "image_repo", "latest", "latest_info", "next_tag", "max_layers", "warning", "root_connection", "root_error"} {
		if value, ok := result[key]; ok {
			response[key] = value
		}
	}
	return response, nil
}
