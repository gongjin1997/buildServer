package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
	"swr.local/swr-builder/internal/version"
)

var openAPIPathParam = regexp.MustCompile(`\{([^}]+)\}`)

func (s *Server) systemRoutes() {
	s.Handle("GET", "/api/info", "authenticated", false, false, func(q *Request) (any, error) {
		return store.Row{"version": version.Version, "release": version.Release, "site_name": s.current().General.SiteName, "deploy_enabled": s.current().General.DeployEnabled}, nil
	})
	s.Handle("GET", "/api/system/settings", "settings.manage", false, false, s.settingsView)
	s.Handle("PUT", "/api/system/settings", "settings.manage", false, false, s.updateSettings)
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
	s.Handle("GET", "/api/audit/export", "audit.view", false, false, s.auditExport)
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
			} else {
				responseType = "AccountPage"
			}
		case "/api/users/{id}/reset-password":
			responseType = "AccountPasswordResetResult"
		case "/api/account/access", "/api/users/{id}/access":
			responseType = "AccessSummary"
		case "/api/bindings":
			if r.Method == "POST" {
				responseType = "BindingCreated"
			}
		case "/api/bindings/batch":
			responseType = "BindingBatchResult"
		case "/api/bindings/{id}":
			if r.Method == "PUT" {
				responseType = "BindingUpdated"
			}
		case "/api/users/initial-password":
			responseType = "AccountPasswordStatus"
		case accountImportBase + "template", "/api/audit/export":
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
		case "/api/environments/{id}/render-keys", "/api/common-render-keys":
			responseType = "CommonRenderKeyPage"
		case "/api/environments/{id}/template-inputs":
			responseType = "EnvironmentTemplateInputs"
		case "/api/common-render-keys/{key}":
			responseType = "CommonRenderKeySaved"
		case "/api/environments/{id}/resource-slots":
			responseType = "ResourceSlotPage"
			if r.Method == "POST" {
				responseType = "ResourceSlotChange"
			}
		case "/api/environments/{id}/resource-slots/{slot}":
			responseType = "ResourceSlotChange"
		case "/api/environments/{id}/checks/run":
			responseType = "EnvironmentCheckRun"
		case "/api/environments/{id}/system-config/batch", "/api/environments/{env}/certificates/batch":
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
		case platformArtifactTemplate, platformArtifactTemplate + "/reveal", appArtifactDraft, appArtifactDraft + "/reveal", unitArtifactDraft, unitArtifactDraft + "/reveal":
			responseType = "ArtifactEditor"
		case appArtifactDraft + "/publish":
			responseType = "ConfigArtifactInfo"
		case "/api/environments/{id}/namespace-candidates":
			responseType = "EnvironmentNamespaceCandidates"
		case "/api/environments/{id}/namespaces/batch":
			responseType = "EnvironmentNamespaceBatchResult"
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
		case "/api/deployments/{id}/approve", "/api/deployments/{id}/reject":
			responseType = "ApprovalDecisionResult"
		case "/api/deployments/{id}/resume", "/api/deployments/{id}/resolve":
			responseType = "DeploymentResume"
		}
		if responseType != "" {
			store.Object(op["responses"])["200"] = store.Row{"description": "操作成功", "content": store.Row{"application/json": store.Row{"schema": store.Row{"$ref": "#/components/schemas/" + responseType}}}}
		}
		requestType := ""
		if r.Method == "PUT" && r.Path == "/api/common-render-keys/{key}" {
			requestType = "CommonRenderKeyWrite"
		}
		if r.Method == "POST" && r.Path == "/api/environments/{id}/resource-slots" {
			requestType = "ResourceSlotWrite"
		}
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
			case "/api/environments/{env}/certificates/batch":
				requestType = "CertificateMetadataBatch"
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
			case platformArtifactTemplate, appArtifactDraft, unitArtifactDraft:
				requestType = "ArtifactEditorWrite"
			case platformArtifactTemplate + "/reveal", appArtifactDraft + "/reveal", unitArtifactDraft + "/reveal":
				requestType = "ArtifactDraftRevision"
			case appArtifactDraft + "/publish":
				requestType = "ArtifactDraftPublish"
			case "/api/environments/{id}/namespaces/batch":
				requestType = "EnvironmentNamespaceBatch"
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
		if r.Method == "POST" && r.Path == "/api/users/{id}/reset-password" {
			requestType = "AccountPasswordReset"
		}
		if r.Method == "POST" && r.Path == "/api/bindings" {
			requestType = "BindingWrite"
		}
		if r.Method == "PUT" && r.Path == "/api/bindings/{id}" {
			requestType = "BindingUpdate"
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
			parameters = append(parameters, store.Row{"in": "query", "name": "view", "description": "batches 按回收批次每批返回一条（批次的起始对象及关联对象统计）", "schema": store.Row{"type": "string", "enum": []string{"batches"}}},
				store.Row{"in": "query", "name": "batch_id", "description": "只返回该回收批次中的对象", "schema": store.Row{"type": "integer", "minimum": 1}})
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
				if r.Path == "/api/users" {
					parameters = append(parameters, store.Row{"in": "query", "name": "status", "description": "账号状态；summary 不受此筛选影响", "schema": store.Row{"type": "string", "enum": []string{"enabled", "disabled", "password_pending", "never_logged_in", "admin"}}})
				}
			case "/api/roles", "/api/bindings", "/api/audit", "/api/audit/export":
				fields := []string{"q", "scope_type"}
				if r.Path == "/api/bindings" {
					fields = append(fields, "user_id", "scope_id", "binding_id", "role", "status")
				} else if strings.HasPrefix(r.Path, "/api/audit") {
					fields = []string{"q", "actor", "username", "module", "object_type", "exclude_object_type", "object_id", "result", "from", "to"}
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

// Kept outside the general/build/security sections so the settings page does not report it as an edit.
const keyFingerprintSetting = "system.key_fingerprint"

// VerifyKeyFingerprint stops a start with the wrong master key before any credential is decrypted
// halfway through a build or release. The first start records the fingerprint; it is never returned
// by the settings API.
func (s *Server) VerifyKeyFingerprint(ctx context.Context) error {
	want := s.Box.Fingerprint()
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "LOCK TABLE settings IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		rows, err := store.Query(ctx, tx, "SELECT value FROM settings WHERE key=$1", keyFingerprintSetting)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			_, err = tx.ExecContext(ctx, "INSERT INTO settings(key,value,updated_at,updated_by) VALUES($1,$2,CURRENT_TIMESTAMP,'system')", keyFingerprintSetting, want)
			return err
		}
		if got := store.String(rows[0]["value"]); got != want {
			return fmt.Errorf("主密钥与数据库不匹配（指纹 %s，库中记录 %s），请核对 BUILDER_SECRET_KEY 或 secret.key 备份", want, got)
		}
		return nil
	})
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
		case "security.remember_hours":
			target.Security.RememberHours, _ = strconv.Atoi(value)
		case "security.initial_password_hours":
			target.Security.InitialPasswordHours, _ = strconv.Atoi(value)
		case "security.max_login_failures":
			target.Security.MaxLoginFailures, _ = strconv.Atoi(value)
		case "security.lock_minutes":
			target.Security.LockMinutes, _ = strconv.Atoi(value)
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
