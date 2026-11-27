package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
	"swr.local/swr-builder/internal/version"
)

var openAPIPathParam = regexp.MustCompile(`\{([^}]+)\}`)

func (s *Server) systemRoutes() {
	s.Handle("GET", "/api/info", "authenticated", false, false, func(q *Request) (any, error) {
		return store.Row{"version": version.Version, "release": version.Release, "site_name": s.current().General.SiteName, "deploy_enabled": s.current().General.DeployEnabled}, nil
	})
	s.Handle("GET", "/api/system/settings", "settings.manage", false, false, func(q *Request) (any, error) {
		saved := s.current()
		legacy, legacyErr := s.legacyRegistryConfig(q.Context(), s.DB.Reader(q.Context()), saved.Registry)
		if legacyErr != nil {
			return nil, legacyErr
		}
		saved.Registry = legacy
		metadata := store.Row{}
		rows, err := s.DB.Query(q.Context(), "SELECT key,updated_at,updated_by FROM settings ORDER BY updated_at DESC,key")
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			section, _, _ := strings.Cut(store.String(row["key"]), ".")
			if section == "general" || section == "build" || section == "security" {
				if _, exists := metadata[section]; !exists {
					metadata[section] = store.Row{"updated_at": row["updated_at"], "updated_by": row["updated_by"]}
				}
			}
		}
		policy, err := s.accountPasswordPolicy(q.Context(), s.DB.Reader(q.Context()))
		if err != nil {
			return nil, err
		}
		status := policy.status()
		securityStatus := contracts.LiveSecuritySettingsView{
			PasswordMinLength:     status.PasswordMinLength,
			SessionHours:          saved.Security.SessionHours,
			InitialPasswordSet:    status.InitialPasswordSet,
			InitialPasswordUsable: status.InitialPasswordUsable,
		}
		username, masked := registryUserDisplay(saved.Registry.Username, saved.Registry.MaskUsername)
		return store.Row{"version": saved.Version, "metadata": metadata, "general": store.Row{"site_name": saved.General.SiteName, "deploy_enabled": saved.General.DeployEnabled}, "registry": store.Row{"server": saved.Registry.Server, "organization": saved.Registry.Organization, "username": username, "username_masked": masked, "password_set": saved.Registry.Password != ""}, "build": store.Row{"max_concurrent": saved.Build.MaxConcurrent, "max_upload_mb": saved.Build.MaxUploadMB, "timeout_seconds": saved.Build.TimeoutSeconds}, "security": securityStatus}, nil
	})
	s.Handle("PUT", "/api/system/settings", "settings.manage", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		values := store.Row{}
		permitted := map[string]bool{"general.site_name": true, "general.deploy_enabled": true, "registry.server": true, "registry.organization": true, "registry.username": true, "registry.password": true, "build.max_concurrent": true, "build.max_upload_mb": true, "build.timeout_seconds": true, "security.password_min_length": true, "security.session_hours": true, accountPasswordSetting: true}
		base, versioned := m["base_version"]
		delete(m, "base_version")
		for section, raw := range m {
			if _, ok := raw.(map[string]any); !ok {
				return nil, invalid("设置分类格式无效")
			}
			for key, value := range store.Object(raw) {
				name := section + "." + key
				if !permitted[name] {
					return nil, invalid("不支持的设置字段: " + name)
				}
				if name == accountPasswordSetting {
					password, ok := value.(string)
					if !ok || len(password) > 512 {
						return nil, invalid("默认初始密码格式无效")
					}
				} else if strings.HasPrefix(name, "build.") || strings.HasPrefix(name, "security.") {
					n := store.Int(value)
					if n < 1 || n > 102400 {
						return nil, invalid("数值设置超出范围")
					}
					if name == "security.password_min_length" && (n < 8 || n > 128) {
						return nil, invalid("密码最少长度必须为 8–128")
					}
					if name == "build.max_concurrent" && n > 20 {
						return nil, invalid("最大并发范围为 1–20")
					}
					if name == "security.session_hours" && n > 720 {
						return nil, invalid("会话有效期最多 720 小时")
					}
					if fmt.Sprint(value) != strconv.FormatInt(n, 10) {
						return nil, invalid("请输入整数")
					}
					value = n
				}
				if name == "general.deploy_enabled" {
					if _, ok := value.(bool); !ok {
						return nil, invalid("部署开关必须是布尔值")
					}
				}
				if strings.HasPrefix(name, "registry.") || name == "general.site_name" {
					v, ok := value.(string)
					if !ok || len(v) > 4096 {
						return nil, invalid("设置值格式无效")
					}
					if name == "general.site_name" && strings.TrimSpace(v) == "" {
						return nil, invalid("平台名称不能为空")
					}
					if name == "registry.server" && v != "" && !validRegistryHost(strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "http://")) {
						return nil, invalid("仓库地址格式无效")
					}
					if name == "registry.username" && strings.HasSuffix(strings.TrimSpace(v), "@****") {
						return nil, invalid("请填写完整仓库账号")
					}
				}
				if name == "registry.password" {
					cipher, err := s.Box.Encrypt(store.String(value))
					if err != nil {
						return nil, err
					}
					value = cipher
				}
				values[name] = value
			}
		}
		s.settingsMu.Lock()
		defer s.settingsMu.Unlock()
		var next liveSettings
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			rev, err := store.One(q.Context(), tx, "SELECT version FROM settings_revision WHERE id=1 FOR UPDATE")
			if err != nil {
				return err
			}
			version := store.Int(rev["version"])
			if versioned && version != store.Int(base) {
				return conflict("设置已更新，请刷新后再保存")
			}
			previous, err := s.settingsFrom(q.Context(), tx, version)
			if err != nil {
				return err
			}
			if value, changed := values[accountPasswordSetting]; changed {
				minimum := previous.Security.PasswordMinLength
				if nextMinimum, changed := values["security.password_min_length"]; changed {
					minimum = int(store.Int(nextMinimum))
				}
				password := store.String(value)
				if err = security.PasswordPolicy(password, minimum); err != nil {
					return invalid("默认初始" + err.Error())
				}
				values[accountPasswordSetting], err = s.Box.Encrypt(password)
				if err != nil {
					return err
				}
			}
			if err = s.rememberRegistry(q.Context(), tx, previous); err != nil {
				return err
			}
			if _, err := tx.ExecContext(q.Context(), "LOCK TABLE settings IN EXCLUSIVE MODE"); err != nil {
				return err
			}
			for name, value := range values {
				rows, err := store.Query(q.Context(), tx, "SELECT key FROM settings WHERE key=$1", name)
				if err != nil {
					return err
				}
				if len(rows) == 0 {
					_, err = tx.ExecContext(q.Context(), "INSERT INTO settings(key,value,updated_at,updated_by) VALUES($1,$2,CURRENT_TIMESTAMP,$3)", name, store.JSON(value), q.User.User["username"])
				} else {
					_, err = tx.ExecContext(q.Context(), "UPDATE settings SET value=$1,updated_at=CURRENT_TIMESTAMP,updated_by=$2 WHERE key=$3", store.JSON(value), q.User.User["username"], name)
				}
				if err != nil {
					return err
				}
			}
			next, err = s.settingsFrom(q.Context(), tx, version+1)
			if err != nil {
				return err
			}
			if section, changed := m["registry"]; changed {
				reg, err := s.legacyRegistryConfig(q.Context(), tx, previous.Registry)
				if err != nil {
					return err
				}
				for key, value := range store.Object(section) {
					switch key {
					case "server":
						reg.Server = store.String(value)
					case "organization":
						reg.Organization = store.String(value)
					case "username":
						reg.Username = store.String(value)
					case "password":
						reg.Password = store.String(value)
					}
				}
				if reg.Server == "" {
					reg = next.Registry
				}
				next.Registry = reg
				if err = s.syncLegacyRegistry(q.Context(), tx, reg, true); err != nil {
					return err
				}
			} else {
				next.Registry, err = s.legacyRegistryConfig(q.Context(), tx, next.Registry)
				if err != nil {
					return err
				}
			}
			if err = s.rememberRegistry(q.Context(), tx, next); err != nil {
				return err
			}
			if previous.General.DeployEnabled && !next.General.DeployEnabled {
				if _, err = tx.ExecContext(q.Context(), "UPDATE deployments d SET status=CASE WHEN "+releaseNeedsReconciliation+" THEN 'unknown' ELSE 'cancelled' END,error=CASE WHEN "+releaseNeedsReconciliation+" THEN '发布已关闭，待恢复' ELSE '发布已关闭，尚未下发' END,finished_at=CURRENT_TIMESTAMP,lease_owner=NULL,lease_until=NULL WHERE d.status='queued'"); err != nil {
					return err
				}
				if _, err = tx.ExecContext(q.Context(), "UPDATE config_releases SET status='cancelled',finished_at=CURRENT_TIMESTAMP WHERE status='running'"); err != nil {
					return err
				}
				if _, err = tx.ExecContext(q.Context(), "UPDATE config_release_items SET status='skipped',message='发布已关闭' WHERE status='waiting' AND release_id IN (SELECT id FROM config_releases WHERE status='cancelled')"); err != nil {
					return err
				}
			}
			_, err = tx.ExecContext(q.Context(), "UPDATE settings_revision SET version=$1 WHERE id=1", next.Version)
			return err
		})
		if e != nil {
			return nil, e
		}

		s.settings.Store(&next)
		changes := make([]string, 0, len(values))
		for field := range values {
			changes = append(changes, field)
		}
		sort.Strings(changes)
		metadata := store.Row{"scope_type": "global", "version": next.Version, "base_version": next.Version - 1, "changed_fields": changes}
		if len(changes) > 0 {
			section, _, _ := strings.Cut(changes[0], ".")
			last, _, _ := strings.Cut(changes[len(changes)-1], ".")
			if section == last {
				metadata["setting_section"] = section
			}
		}
		q.AuditContext("settings.update", next.Version, metadata)
		return store.Row{"ok": true, "restart_required": false, "version": next.Version, "message": "设置已生效"}, nil
	})
	s.Handle("POST", "/api/system/registry/test", "settings.manage", false, false, func(q *Request) (any, error) {
		reg, e := s.legacyRegistryConfig(q.Context(), s.DB.Reader(q.Context()), s.current().Registry)
		if e != nil {
			return nil, e
		}
		cfg := s.current()
		cfg.Registry = reg
		return probeRegistry(q.Context(), cfg, "推送")
	})
	s.Handle("GET", "/api/audit", "audit.view", false, false, s.auditList)
	s.Handle("GET", "/api/openapi.json", "authenticated", false, false, func(q *Request) (any, error) { return s.OpenAPI(), nil })
}
func (s *Server) OpenAPI() store.Row {
	paths := store.Row{}
	for _, r := range s.Routes {
		op := store.Row{"operationId": strings.NewReplacer("/", "_", "{", "", "}", "").Replace(r.Method + r.Path), "summary": r.Path, "responses": store.Row{"200": store.Row{"description": "操作成功"}, "400": store.Row{"description": "参数错误"}, "401": store.Row{"description": "需要登录"}, "403": store.Row{"description": "权限不足"}, "409": store.Row{"description": "版本或资源冲突"}}, "x-permission": r.Permission}
		if !r.Public {
			op["security"] = []any{store.Row{"sessionCookie": []any{}}}
		}
		if r.Method == "DELETE" {
			op["responses"] = store.Row{"204": store.Row{"description": "删除完成"}, "401": store.Row{"description": "需要登录"}, "403": store.Row{"description": "权限不足"}, "409": store.Row{"description": "资源仍被引用"}}
		}
		responseType := ""
		if r.Path == "/api/auth/me" || r.Path == "/api/auth/login" {
			responseType = "Session"
		}
		if r.Path == "/api/environments/{id}" || r.Path == "/api/environments" && r.Method == "POST" {
			responseType = "Environment"
		}
		if r.Path == "/api/product-tree" {
			responseType = "ProductTree"
		}
		if r.Path == "/api/workspace/search" {
			responseType = "WorkspaceSearchResult"
		}
		if r.Path == "/api/environments/{id}/catalog" {
			responseType = "CatalogPage"
		}
		if r.Path == "/api/environments/{id}/app-bindings/preview" {
			responseType = "AppBindingPreview"
		}
		switch r.Path {
		case "/api/environments/{id}/cce-baseline":
			responseType = "CCEBaselineView"
		case "/api/environments/{id}/cce-baseline/preview":
			responseType = "CCEBaselinePreview"
		case "/api/environments/{id}/cce-baseline/apply":
			responseType = "CCEBaselineResult"
		case "/api/environments/{id}/config-copy/preview":
			responseType = "ConfigCopyPreview"
		case "/api/environments/{id}/config-copy":
			responseType = "ConfigCopyResult"
		case "/api/recycle":
			responseType = "RecyclePage"
		case "/api/recycle/preview":
			responseType = "RecyclePreview"
		case "/api/recycle/restore/preview":
			responseType = "RestorePreview"
		case "/api/recycle/apply", "/api/recycle/restore":
			responseType = "RecycleResult"
		case "/api/system/settings":
			if r.Method == "GET" {
				responseType = "LiveSettingsView"
			}
		case "/api/users":
			if r.Method == "POST" {
				responseType = "AccountRecord"
			}
		case "/api/users/initial-password":
			responseType = "AccountPasswordStatus"
		case accountImportBase + "template":
			responseType = "ConfigWorkbook"
		case accountImportBase + "preview":
			responseType = "AccountImportPreview"
		case accountImportBase + "apply":
			responseType = "AccountImportResult"
		}
		if strings.HasPrefix(r.Path, transferBase) {
			switch strings.TrimPrefix(r.Path, transferBase) {
			case "template", "export":
				responseType = "ConfigWorkbook"
			case "preview":
				responseType = "ConfigImportPreview"
			case "apply":
				responseType = "ConfigImportResult"
			}
		}
		switch r.Path {
		case "/api/workload-templates":
			if r.Method == "GET" {
				responseType = "WorkloadTemplatePage"
			} else {
				responseType = "WorkloadTemplateInfo"
			}
		case "/api/workload-templates/{id}", "/api/workload-templates/{id}/draft", "/api/workload-templates/{id}/versions":
			responseType = "WorkloadTemplateInfo"
		case "/api/workload-templates/{id}/versions/{version}":
			responseType = "WorkloadTemplateVersion"
		case "/api/workload-templates/{id}/versions/{version}/preview", "/api/workload-templates/{id}/preview", "/api/environments/{id}/units/{unit}/manifest", "/api/environments/{id}/units/{unit}/workload-template", "/api/environments/{id}/units/{unit}/workload-template/preview":
			responseType = "EnvironmentUnitManifest"
		case "/api/environments/{id}/workload-template":
			responseType = "EnvironmentTemplateSelection"
		case "/api/environments/{id}/resource-slots":
			responseType = "ResourceSlotPage"
		case "/api/environments/{id}/system-config/batch":
			responseType = "SystemFieldsSaved"
		}
		switch r.Path {
		case "/api/registries", "/api/clusters":
			if r.Method == "GET" {
				responseType = "ConnectionPage"
			} else if r.Method == "POST" {
				responseType = "Connection"
			}
		case "/api/registries/{id}", "/api/clusters/{id}":
			if r.Method == "PUT" || r.Method == "GET" {
				responseType = "Connection"
			}
		case "/api/clusters/cce/discover":
			responseType = "CCEDiscovery"
		case "/api/registries/{id}/test", "/api/system/registry/test", "/api/registries/test-draft", "/api/registries/{id}/test-draft":
			responseType = "RegistryTestResult"
		case "/api/clusters/{id}/test":
			responseType = "ClusterTestResult"
		case platformArtifactTemplate, platformArtifactTemplate + "/reveal", appArtifactDraft, appArtifactDraft + "/reveal":
			responseType = "ArtifactEditor"
		case appArtifactDraft + "/publish":
			responseType = "ConfigArtifactInfo"
		case "/api/environments/{id}/namespace-candidates":
			responseType = "EnvironmentNamespaceCandidates"
		case "/api/environments/{id}/namespace-registrations":
			responseType = "EnvironmentNamespaceRegistration"
		case "/api/apps/{id}/config-artifacts":
			if r.Method == "GET" {
				responseType = "ConfigArtifactPage"
			} else {
				responseType = "ConfigArtifactInfo"
			}
		case "/api/services/{id}/config-artifact":
			responseType = "ArtifactSelection"
		case "/api/apps/{id}/build-targets":
			responseType = "BuildTargets"
		case "/api/apps/{id}/versions":
			responseType = "BuildVersions"
		case "/api/apps/{id}/build-versions":
			responseType = "BuildVersionCatalog"
		case "/api/apps/{id}/preview":
			responseType = "BuildPlan"
		case "/api/apps/{id}/build-migration/preview":
			responseType = "BuildMigrationPreview"
		case "/api/apps/{id}/build-migration":
			responseType = "BuildApplication"
		case "/api/apps", "/api/apps/{id}":
			if r.Method == "POST" || r.Method == "PUT" || (r.Method == "GET" && r.Path == "/api/apps/{id}") {
				responseType = "BuildApplication"
			}
		case "/api/builds":
			responseType = "EnqueuedBuild"
		case "/api/jobs/{id}":
			responseType = "BuildJob"
		case "/api/environments/erp-base-connections":
			responseType = "ERPBaseConnections"
		case "/api/services/{id}/release-target":
			responseType = "ReleaseTarget"
		case "/api/services/{id}/rollback-preview":
			responseType = "RollbackPreview"
		case "/api/services/{id}/render":
			responseType = "RenderManifestResult"
		case "/api/deployments/{id}":
			responseType = "ReleaseDetail"
		case "/api/deployments/{id}/resume", "/api/deployments/{id}/resolve":
			responseType = "DeploymentResume"
		}
		if responseType != "" {
			store.Object(op["responses"])["200"] = store.Row{"description": "操作成功", "content": store.Row{"application/json": store.Row{"schema": store.Row{"$ref": "#/components/schemas/" + responseType}}}}
		}
		requestType := ""
		switch r.Path {
		case "/api/environments/{id}/cce-baseline/preview":
			requestType = "CCEBaselineInput"
		case "/api/environments/{id}/cce-baseline/apply":
			requestType = "CCEBaselineConfirmation"
		case "/api/environments/{id}/config-copy/preview":
			requestType = "ConfigCopyRequest"
		case "/api/environments/{id}/config-copy":
			requestType = "ConfigCopyConfirmation"
		case "/api/recycle/preview", "/api/recycle/apply":
			requestType = "RecycleRequest"
		case "/api/recycle/restore", "/api/recycle/restore/preview":
			requestType = "RestoreRequest"
		case "/api/deployments/{id}/resolve":
			requestType = "DeploymentResolve"
		}
		if r.Path == "/api/environments" && r.Method == "POST" {
			requestType = "EnvironmentCreate"
		}
		if r.Method == "POST" && r.Path == "/api/environments/preview" {
			requestType = "EnvironmentCreate"
		}
		if r.Method == "PUT" && r.Path == "/api/environments/{id}" {
			requestType = "EnvironmentUpdate"
		}
		if strings.HasPrefix(r.Path, "/api/config-sets") && (r.Method == "POST" || r.Method == "PUT") && !strings.HasSuffix(r.Path, "/reveal") {
			requestType = "ConfigWrite"
		}
		if r.Method == "PUT" && r.Path == "/api/environments/{id}/resource-request" {
			requestType = "EnvironmentRequestWrite"
		}
		if r.Method == "POST" {
			switch r.Path {
			case "/api/environments/{id}/units/{unit}/bindings/{resource}/check":
				requestType = "BindingCheckWrite"
			case "/api/environments/{id}/preparations":
				requestType = "PreparationWrite"
			case "/api/environments/{id}/checks":
				requestType = "ResourceCheck"
			case "/api/environments/{id}/config-releases":
				requestType = "ConfigBatchWrite"
			}
		}
		switch r.Path {
		case "/api/services/{id}/takeover", "/api/services/{id}/adopt":
			requestType = "TakeoverConfirmation"
		case "/api/environments/{id}/catalog/{item}":
			requestType = "CatalogWrite"
		case "/api/system/settings":
			if r.Method == "PUT" {
				requestType = "LiveSettingsUpdate"
			}
		}
		if r.Method == "POST" || r.Method == "PUT" {
			switch r.Path {
			case "/api/workload-templates":
				requestType = "WorkloadTemplateCreate"
			case "/api/workload-templates/{id}/draft":
				requestType = "WorkloadDraftWrite"
			case "/api/workload-templates/{id}/versions":
				requestType = "WorkloadPublish"
			case "/api/workload-templates/{id}/versions/{version}/preview":
				requestType = "PublishedWorkloadPreview"
			case "/api/workload-templates/{id}/preview":
				requestType = "WorkloadDraftPreview"
			case "/api/environments/{id}/workload-template", "/api/environments/{id}/units/{unit}/workload-template", "/api/environments/{id}/units/{unit}/workload-template/preview":
				requestType = "WorkloadSelection"
			case "/api/environments/{id}/system-config/batch":
				requestType = "SystemFieldsBatch"
			case "/api/environments/{id}/app-bindings", "/api/environments/{id}/app-bindings/preview":
				requestType = "AppBindingWrite"
			case "/api/environments/{id}/app-bindings/{app}/template":
				requestType = "AppTemplateWrite"
			case "/api/environments/{id}/units/{unit}":
				requestType = "UnitWrite"
			case "/api/environments/{id}/units/{unit}/certificates":
				requestType = "UnitCertificatesWrite"
			case "/api/environments/{id}/system-config", "/api/environments/{id}/system-config/{field}":
				requestType = "EnvironmentFieldWrite"
			}
		}
		if r.Method == "PUT" || r.Method == "POST" {
			switch r.Path {
			case "/api/registries", "/api/registries/{id}", "/api/registries/test-draft", "/api/registries/{id}/test-draft":
				requestType = "RegistryWrite"
			case platformArtifactTemplate, appArtifactDraft:
				requestType = "ArtifactEditorWrite"
			case platformArtifactTemplate + "/reveal", appArtifactDraft + "/reveal":
				requestType = "ArtifactDraftRevision"
			case appArtifactDraft + "/publish":
				requestType = "ArtifactDraftPublish"
			case "/api/environments/{id}/namespace-registrations":
				requestType = "EnvironmentNamespaceRegistrationWrite"
			case "/api/clusters", "/api/clusters/{id}":
				requestType = "ClusterWrite"
			case "/api/clusters/cce/discover":
				requestType = "CCEDiscoverWrite"
			case "/api/clusters/{id}/test":
				requestType = "ClusterTestWrite"
			case "/api/apps/{id}/preview":
				requestType = "BuildSelection"
			case "/api/apps":
				requestType = "ERPAppCreate"
			case "/api/apps/{id}/build-migration":
				requestType = "BuildMigrationWrite"
			}
		}
		if r.Method == "PUT" && r.Path == "/api/services/{id}/config-artifact" {
			requestType = "ArtifactSelectionWrite"
		}
		if r.Method == "POST" {
			switch r.Path {
			case "/api/services/{id}/deployments":
				requestType = "SubmitImageDeployment"
			case "/api/services/{id}/rollback":
				requestType = "RollbackDeployment"
			case "/api/services/{id}/render":
				requestType = "RenderManifestRequest"
			}
		}
		if r.Method == "POST" && r.Path == "/api/users" {
			requestType = "AccountCreate"
		}
		if r.Method == "POST" && strings.HasPrefix(r.Path, accountImportBase) {
			properties := store.Row{"file": store.Row{"type": "string", "format": "binary", "description": "账号导入 .xlsx，最多 10 MiB、200 行"}}
			required := []string{"file"}
			if r.Path == accountImportBase+"apply" {
				properties["token"] = store.Row{"type": "string", "description": "此文件的预检令牌，可用于重试同一批次"}
				required = append(required, "token")
			}
			op["requestBody"] = store.Row{"required": true, "content": store.Row{"multipart/form-data": store.Row{"schema": store.Row{"type": "object", "properties": properties, "required": required}}}}
		}
		if r.Method == "POST" && r.Path == "/api/apps/{id}/config-artifacts" {
			binary := store.Row{"type": "string", "format": "binary"}
			op["requestBody"] = store.Row{"required": true, "description": "上传一个配置 ZIP，或指定 version 并上传一份或两份 properties。file 也接受标准 properties 文件名。", "content": store.Row{"multipart/form-data": store.Row{"schema": store.Row{"type": "object", "properties": store.Row{"file": binary, "config_global": binary, "config_secret": binary, "version": store.Row{"type": "string"}}}}}}
		}
		if r.Method == "POST" && r.Path == "/api/builds" {
			properties := store.Row{
				"app_id":         store.Row{"type": "integer"},
				"environment_id": store.Row{"type": "integer", "description": "ERP 构建必须指定环境"},
				"registry_id":    store.Row{"type": "integer"}, "registry_version": store.Row{"type": "integer"},
				"files":         store.Row{"type": "array", "minItems": 1, "items": store.Row{"type": "string", "format": "binary"}, "description": "ERP 构建直接上传一个 JAR"},
				"preview_token": store.Row{"type": "string", "description": "ERP 构建必须提交与当前环境、构建计划及 JAR 文件名和大小匹配的预览令牌"},
			}
			for _, field := range []string{"mode", "tag", "base_tag", "organization", "remark", "request_key"} {
				properties[field] = store.Row{"type": "string"}
			}
			op["requestBody"] = store.Row{"required": true, "content": store.Row{"multipart/form-data": store.Row{"schema": store.Row{"type": "object", "required": []string{"app_id", "files"}, "properties": properties}}}}
		}
		if requestType != "" {
			op["requestBody"] = store.Row{"required": true, "content": store.Row{"application/json": store.Row{"schema": store.Row{"$ref": "#/components/schemas/" + requestType}}}}
		}
		parameters := []any{}
		if strings.HasPrefix(r.Path, appArtifactDraft) && r.Path != appArtifactDraft+"/publish" {
			parameters = append(parameters, store.Row{"in": "query", "name": "source", "description": "省略沿用草稿；template 使用当前平台标准，也可填写本应用已有制品的 ID", "schema": store.Row{"type": "string"}})
		}
		if r.Path == "/api/environments/{id}/namespace-candidates" {
			parameters = append(parameters, store.Row{"in": "query", "name": "cluster_id", "description": "环境已绑定集群时可省略", "schema": store.Row{"type": "integer", "minimum": 1}})
		}
		if r.Path == "/api/recycle/apply" || r.Path == "/api/recycle/restore" {
			parameters = append(parameters, store.Row{"in": "header", "name": "Idempotency-Key", "required": true, "schema": store.Row{"type": "string", "minLength": 8, "maxLength": 128}})
		}
		if r.Path == "/api/recycle" {
			for _, name := range []string{"type", "q"} {
				parameters = append(parameters, store.Row{"in": "query", "name": name, "schema": store.Row{"type": "string"}})
			}
		}
		if r.Method == "GET" && r.Path == "/api/workload-templates" {
			parameters = append(parameters, store.Row{"in": "query", "name": "environment_id", "schema": store.Row{"type": "integer"}})
		}
		if strings.HasPrefix(r.Path, transferBase) {
			parameters = append(parameters, store.Row{"name": "view", "in": "query", "required": true, "schema": store.Row{"type": "string", "enum": []string{"request", "global", "unit", "sensitive", "certificates", "resources", "bindings"}}})
			for _, k := range []string{"unit_id", "project_id", "app_id", "q", "category", "state", "flow", "group", "key", "description", "type", "service_id"} {
				typ := "string"
				if strings.HasSuffix(k, "_id") {
					typ = "integer"
				}
				parameters = append(parameters, store.Row{"name": k, "in": "query", "schema": store.Row{"type": typ}})
			}
			if r.Method == "POST" {
				properties := store.Row{"file": store.Row{"type": "string", "format": "binary", "description": "Excel .xlsx，最多 10 MiB"}}
				required := []string{"file"}
				if r.Path == transferBase+"apply" {
					properties["token"] = store.Row{"type": "string"}
					required = append(required, "token")
				}
				op["requestBody"] = store.Row{"required": true, "content": store.Row{"multipart/form-data": store.Row{"schema": store.Row{"type": "object", "properties": properties, "required": required}}}}
			}
		}
		if r.Method == "GET" && r.Path == transferBase+"export" {
			for _, key := range []string{"kind", "value"} {
				parameters = append(parameters, store.Row{"name": key, "in": "query", "schema": store.Row{"type": "string"}})
			}
		}
		if r.Method == "GET" {
			switch r.Path {
			case "/api/services/{id}/release-target":
				parameters = append(parameters, store.Row{"in": "query", "name": "job_id", "required": true, "schema": store.Row{"type": "integer", "minimum": 1}},
					store.Row{"in": "query", "name": "validate", "schema": store.Row{"type": "boolean"}})
			case "/api/services/{id}/rollback-preview":
				parameters = append(parameters, store.Row{"in": "query", "name": "target_deployment_id", "required": true, "schema": store.Row{"type": "integer", "minimum": 1}})
			case "/api/services/{id}/runtime":
				parameters = append(parameters, store.Row{"in": "query", "name": "view", "description": "status 仅读取工作负载、Pod 和事件", "schema": store.Row{"type": "string", "enum": []string{"status"}}})
			case "/api/apps/{id}/build-targets", "/api/apps/{id}/versions", "/api/apps/{id}/build-versions", "/api/environments/erp-base-connections", "/api/jobs":
				parameters = append(parameters, store.Row{"in": "query", "name": "environment_id", "schema": store.Row{"type": "integer", "minimum": 1}})
				if r.Path == "/api/apps/{id}/versions" || r.Path == "/api/apps/{id}/build-versions" {
					numeric := []string{"registry_id", "registry_version"}
					if r.Path == "/api/apps/{id}/versions" {
						numeric = append(numeric, "offset", "limit")
					}
					for _, parameter := range numeric {
						parameters = append(parameters, store.Row{"in": "query", "name": parameter, "schema": store.Row{"type": "integer"}})
					}
					parameters = append(parameters, store.Row{"in": "query", "name": "organization", "schema": store.Row{"type": "string"}})
				}
				if r.Path == "/api/environments/erp-base-connections" {
					parameters = append(parameters, store.Row{"in": "query", "name": "tier", "schema": store.Row{"type": "string"}})
				}
			case "/api/environments":
				parameters = append(parameters, store.Row{"in": "query", "name": "sort", "description": "环境目录排序", "schema": store.Row{"type": "string", "enum": []string{"stage", "name", "updated"}}})
			case "/api/users", "/api/presets":
				parameters = append(parameters, store.Row{"in": "query", "name": "q", "description": "按名称、标识或相关对象搜索", "schema": store.Row{"type": "string"}})
			case "/api/roles", "/api/bindings", "/api/audit":
				fields := []string{"q", "scope_type"}
				if r.Path == "/api/bindings" {
					fields = append(fields, "user_id", "scope_id", "binding_id", "role", "status")
				} else if r.Path == "/api/audit" {
					fields = []string{"q", "actor", "module", "object_type", "object_id", "result", "from", "to"}
				}
				for _, name := range fields {
					typ := "string"
					if r.Path == "/api/bindings" && strings.HasSuffix(name, "_id") {
						typ = "integer"
					}
					schema := store.Row{"type": typ}
					if name == "from" || name == "to" {
						schema["format"] = "date-time"
					}
					parameters = append(parameters, store.Row{"in": "query", "name": name, "schema": schema})
				}
			case "/api/certificates", "/api/environments/{env}/certificates":
				for _, key := range []string{"q", "kind"} {
					parameters = append(parameters, store.Row{"in": "query", "name": key, "schema": store.Row{"type": "string"}})
				}
				if r.Path == "/api/environments/{env}/certificates" {
					parameters = append(parameters, store.Row{"in": "query", "name": "unit_id", "schema": store.Row{"type": "integer", "minimum": 1}})
				}
			case "/api/workspace/search":
				parameters = append(parameters, store.Row{"in": "query", "name": "q", "description": "按业务对象名称、编码或正整数编号搜索，每类最多返回五条", "schema": store.Row{"type": "string"}})
			}
		}
		if r.Path == "/api/namespaces/{id}" && (r.Method == "PUT" || r.Method == "DELETE") {
			parameters = append(parameters, store.Row{"in": "query", "name": "environment_id", "description": "仅更新或删除仍属于该环境的命名空间登记", "schema": store.Row{"type": "integer", "minimum": 1}})
			store.Object(op["responses"])["404"] = store.Row{"description": "登记不存在或已移出该环境"}
		}
		if r.Method == "POST" && (r.Path == "/api/environments/{id}/preparations" || r.Path == "/api/environments/{id}/config-releases") {
			parameters = append(parameters, store.Row{"in": "header", "name": "Idempotency-Key", "required": strings.HasSuffix(r.Path, "/preparations"), "schema": store.Row{"type": "string", "minLength": 8, "maxLength": 128}})
		}

		if r.Method == "POST" && (r.Path == "/api/services/{id}/deployments" || r.Path == "/api/services/{id}/rollback" || r.Path == "/api/services/{id}/restart" || r.Path == "/api/services/{id}/adopt") {
			parameters = append(parameters, store.Row{"in": "header", "name": "Idempotency-Key", "required": true, "schema": store.Row{"type": "string", "minLength": 8, "maxLength": 128}})
			store.Object(op["responses"])["409"] = store.Row{"description": "发布计划、已生效基线或目标已变化，或同一目标存在在途任务"}
		}
		if r.Method == "POST" && r.Path == "/api/environments/{id}/app-bindings" {
			parameters = append(parameters, store.Row{"in": "header", "name": "Idempotency-Key", "required": true, "schema": store.Row{"type": "string", "minLength": 8, "maxLength": 128}})
		}
		if r.Method == "GET" && r.Path == "/api/environments/{id}/system-config" {
			for _, key := range []string{"view", "category", "unit_id", "q", "flow", "group", "key", "value", "kind", "description", "state", "offset", "limit"} {
				typ := "string"
				if key == "unit_id" || key == "offset" || key == "limit" {
					typ = "integer"
				}
				parameters = append(parameters, store.Row{"in": "query", "name": key, "schema": store.Row{"type": typ}})
			}
		}
		if r.Method == "POST" && (r.Path == "/api/environments" || r.Path == "/api/apps" || r.Path == "/api/builds") {
			parameters = append(parameters, store.Row{"in": "header", "name": "Idempotency-Key", "schema": store.Row{"type": "string", "minLength": 8, "maxLength": 128}})
		}
		for _, match := range openAPIPathParam.FindAllStringSubmatch(r.Path, -1) {
			parameters = append(parameters, store.Row{"in": "path", "name": match[1], "required": true, "schema": store.Row{"type": "string"}})
		}
		if len(parameters) > 0 {
			op["parameters"] = parameters
		}
		item := store.Object(paths[r.Path])
		item[strings.ToLower(r.Method)] = op
		paths[r.Path] = item
	}
	return store.Row{
		"x-environment-tiers": environmentTiers,
		"openapi":             "3.0.3",
		"info":                store.Row{"title": "SWR v4 API", "version": version.Version},
		"paths":               paths,
		"components": store.Row{
			"schemas": contracts.Schemas(),
			"securitySchemes": store.Row{
				"sessionCookie": store.Row{"type": "apiKey", "in": "cookie", "name": s.sessionCookie()},
				"bearerAuth":    store.Row{"type": "http", "scheme": "bearer"},
			},
		},
	}
}

type liveSettings struct {
	config.Config
	Version int64
}

func (s *Server) current() liveSettings {
	if current := s.settings.Load(); current != nil {
		return *current
	}
	return liveSettings{Config: s.Config}
}
func (s *Server) LoadSettings(ctx context.Context) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	var next liveSettings
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		rev, err := store.One(ctx, tx, "SELECT version FROM settings_revision WHERE id=1 FOR UPDATE")
		if err != nil {
			return err
		}
		next, err = s.settingsFrom(ctx, tx, store.Int(rev["version"]))
		if err != nil {
			return err
		}
		return s.rememberRegistry(ctx, tx, next)
	})
	if err == nil {
		s.settings.Store(&next)
	}
	return err
}
func (s *Server) settingsFrom(ctx context.Context, db store.Queryer, version int64) (liveSettings, error) {
	next := liveSettings{Config: s.Config, Version: version}
	target := &next.Config
	var ak, sk, project string
	rows, e := store.Query(ctx, db, "SELECT key,value FROM settings ORDER BY key")
	if e != nil {
		return next, e
	}
	for _, r := range rows {
		key := store.String(r["key"])
		if key == accountPasswordSetting {
			continue
		}
		value := store.String(r["value"])
		var decoded any
		if json.Unmarshal([]byte(value), &decoded) == nil {
			value = store.String(decoded)
		}
		if strings.HasPrefix(value, "enc:") {
			value, e = s.Box.Decrypt(value)
			if e != nil {
				return next, e
			}
		}
		switch key {
		case "registry.address":
			target.Registry.Server = value
			target.Registry.Insecure = strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "http://")
		case "registry.ak":
			ak = value
		case "registry.sk":
			sk = value
		case "registry.project":
			project = value
		case "registry.insecure":
			target.Registry.InsecureSkipTLSVerify = value == "true"
		case "registry.timeout":
			seconds, err := strconv.ParseFloat(value, 64)
			if err != nil || !config.ValidRegistryTimeout(seconds) {
				return next, invalid("旧仓库请求超时设置无效")
			}
			target.Registry.TimeoutSeconds = seconds
		case "registry.server", "registry.host":
			target.Registry.Server = value
		case "registry.organization":
			target.Registry.Organization = value
		case "registry.username":
			target.Registry.Username = value
			target.Registry.MaskUsername = false
		case "registry.password":
			target.Registry.Password = value
		case "general.site_name":
			target.General.SiteName = value
		case "general.deploy_enabled":
			target.General.DeployEnabled = value == "true"
		case "build.max_concurrent":
			target.Build.MaxConcurrent, _ = strconv.Atoi(value)
		case "build.max_upload_mb":
			target.Build.MaxUploadMB, _ = strconv.ParseInt(value, 10, 64)
		case "build.timeout_seconds":
			target.Build.TimeoutSeconds, _ = strconv.Atoi(value)
		case "security.password_min_length":
			target.Security.PasswordMinLength, _ = strconv.Atoi(value)
		case "security.session_hours":
			target.Security.SessionHours, _ = strconv.Atoi(value)
		}
	}
	if ak != "" || sk != "" {
		username, password, mask, err := config.RegistryLogin(target.Registry.Username, target.Registry.Password, project, ak, sk)
		if err != nil {
			return next, err
		}
		target.Registry.Username, target.Registry.Password, target.Registry.MaskUsername = username, password, mask
	}
	return next, nil
}
