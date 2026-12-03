// Package contracts 定义跨 Go / TypeScript 的公共接口类型。
package contracts

import (
	"reflect"
	"strings"
)

type Error struct {
	Detail string `json:"detail"`
	Code   string `json:"code"`
}
type Scope struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	Perms []string `json:"perms"`
}
type Session struct {
	SiteName               string            `json:"site_name,omitempty"`
	Version                string            `json:"version,omitempty"`
	ID                     int64             `json:"id"`
	Username               string            `json:"username"`
	DisplayName            string            `json:"display_name"`
	Email                  string            `json:"email"`
	MustChangePassword     bool              `json:"must_change_password"`
	Permissions            []string          `json:"permissions"`
	GlobalPermissions      []string          `json:"global_permissions"`
	Projects               []Scope           `json:"projects"`
	Namespaces             []Scope           `json:"namespaces"`
	DeployEnabled          bool              `json:"deploy_enabled"`
	ProductionEnvironments []int64           `json:"production_environments,omitempty"`
	ProductionGuards       map[string]string `json:"production_guards,omitempty"`
	PlatformAdmin          bool              `json:"platform_admin"`
}
type Environment struct {
	CatalogVersion         int64  `json:"catalog_version,omitempty"`
	IsolationStatus        string `json:"isolation_status,omitempty"`
	IsolationMessage       string `json:"isolation_message,omitempty"`
	ID                     int64  `json:"id"`
	Code                   string `json:"code"`
	Name                   string `json:"name"`
	Tier                   string `json:"tier"`
	Platform               string `json:"platform"`
	Region                 string `json:"region"`
	Description            string `json:"description"`
	Version                int64  `json:"version"`
	PresetID               *int64 `json:"preset_id"`
	PresetVersion          *int64 `json:"preset_version"`
	ConfigPolicy           string `json:"config_policy"`
	ERPBaseImage           string `json:"erp_base_image"`
	ERPBaseRegistryID      *int64 `json:"erp_base_registry_id"`
	ERPBaseRegistryVersion *int64 `json:"erp_base_registry_version"`
	// Delivery identity of the environment (D-15): architecture, slice and docker env feed DU naming and paths.
	Arch                  string `json:"arch,omitempty"`
	Slice                 string `json:"slice,omitempty"`
	DockerEnv             string `json:"docker_env,omitempty"`
	ConfigDeliveryProfile string `json:"config_delivery_profile,omitempty"`
	// Visible namespaces of the environment and their count.
	Namespaces     []EnvironmentNamespace `json:"namespaces,omitempty"`
	NamespaceCount int                    `json:"namespace_count,omitempty"`
	// Directory figures, returned to platform administrators by GET /api/environments.
	UnitCount      int     `json:"unit_count,omitempty"`
	DraftUnitCount int     `json:"draft_unit_count,omitempty"`
	LastReleaseAt  *string `json:"last_release_at,omitempty"`
	CreatedAt      string  `json:"created_at,omitempty"`
	UpdatedAt      string  `json:"updated_at,omitempty"`
	// Old config sets that still apply to the environment (GET /api/environments/{id}); the 旧配置集 tool shows only then.
	LegacyConfigSets int64 `json:"legacy_config_sets,omitempty"`
}
type EnvironmentNamespace struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ClusterID int64  `json:"cluster_id"`
	Tier      string `json:"tier"`
}
type EnvironmentCreate struct {
	TargetOrganization     string             `json:"target_organization,omitempty"`
	CatalogVersion         int64              `json:"catalog_version,omitempty"`
	Selections             map[string]int64   `json:"selections,omitempty"`
	Entries                []RequestParameter `json:"entries,omitempty"`
	Code                   string             `json:"code"`
	Name                   string             `json:"name"`
	Tier                   string             `json:"tier"`
	Platform               string             `json:"platform,omitempty"`
	Region                 string             `json:"region,omitempty"`
	Description            string             `json:"description,omitempty"`
	ERPBaseImage           string             `json:"erp_base_image,omitempty"`
	ERPBaseRegistryID      *int64             `json:"erp_base_registry_id,omitempty"`
	ERPBaseRegistryVersion *int64             `json:"erp_base_registry_version,omitempty"`
}
type RequestParameter struct {
	Key         string  `json:"key"`
	Value       *string `json:"value,omitempty"`
	Description string  `json:"description,omitempty"`
	Secret      bool    `json:"secret,omitempty"`
	Keep        bool    `json:"keep,omitempty"`
}
type EnvironmentRequestWrite struct {
	TargetOrganization string             `json:"target_organization,omitempty"`
	BaseVersion        int64              `json:"base_version"`
	Selections         map[string]int64   `json:"selections"`
	Entries            []RequestParameter `json:"entries"`
}
type PreparationWrite struct {
	NamespaceID     int64  `json:"namespace_id"`
	SecretMode      string `json:"secret_mode"`
	SecretName      string `json:"secret_name,omitempty"`
	RegistryID      int64  `json:"registry_id,omitempty"`
	RegistryVersion int64  `json:"registry_version,omitempty"`
}
type ResourceCheck struct {
	Requirement string `json:"requirement"`
}
type ConfigBatchWrite struct {
	ServiceIDs    []int64           `json:"service_ids"`
	PreviewTokens map[string]string `json:"preview_tokens"`
	Remark        string            `json:"remark,omitempty"`
}
type ConfigEntry struct {
	Key                string  `json:"key"`
	Description        string  `json:"description,omitempty"`
	Value              *string `json:"value,omitempty"`
	Keep               bool    `json:"keep,omitempty"`
	Placeholder        bool    `json:"placeholder,omitempty"`
	Format             string  `json:"format,omitempty"`
	Encoding           string  `json:"encoding,omitempty"`
	CertificateID      *int64  `json:"certificate_id,omitempty"`
	CertificateVersion *int64  `json:"certificate_version,omitempty"`
}
type ConfigWrite struct {
	ScopeType   string        `json:"scope_type"`
	ScopeID     int64         `json:"scope_id"`
	Name        string        `json:"name"`
	Kind        string        `json:"kind"`
	Level       string        `json:"level"`
	Description string        `json:"description,omitempty"`
	Entries     []ConfigEntry `json:"entries"`
	BaseVersion int64         `json:"base_version,omitempty"`
}
type ConfigSet struct {
	ID        int64         `json:"id"`
	ScopeType string        `json:"scope_type"`
	ScopeID   int64         `json:"scope_id"`
	Name      string        `json:"name"`
	Kind      string        `json:"kind"`
	Level     string        `json:"level"`
	Version   int64         `json:"version"`
	Entries   []ConfigEntry `json:"entries"`
}

// CatalogBinding names the bound object: there is no version (older clients' version and keep are ignored).
type CatalogBinding struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Field string `json:"field,omitempty"`
}
type CatalogWrite struct {
	BaseVersion int64            `json:"base_version"`
	Enabled     bool             `json:"enabled"`
	AppID       int64            `json:"app_id,omitempty"`
	Value       *string          `json:"value,omitempty"`
	Bindings    []CatalogBinding `json:"bindings,omitempty"`
	Key         string           `json:"key,omitempty"`
	Description string           `json:"description,omitempty"`
	Secret      bool             `json:"secret,omitempty"`
}
type TakeoverConfirmation struct {
	PlanHash string `json:"plan_hash"`
}
type LiveSettingsUpdate struct {
	BaseVersion *int64                     `json:"base_version,omitempty"`
	General     map[string]any             `json:"general,omitempty"`
	Registry    map[string]any             `json:"registry,omitempty"`
	Build       map[string]any             `json:"build,omitempty"`
	Security    LiveSecuritySettingsUpdate `json:"security,omitempty"`
}
type ProductApp struct {
	ID          int64  `json:"id"`
	ProjectID   int64  `json:"project_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Repository  string `json:"repository,omitempty"`
}
type ProductProject struct {
	ID   int64        `json:"id"`
	Name string       `json:"name"`
	Slug string       `json:"slug"`
	Apps []ProductApp `json:"apps"`
}
type ProductTree struct {
	Items []ProductProject `json:"items"`
}
type WorkspaceSearchKind string

const (
	WorkspaceSearchProject     WorkspaceSearchKind = "project"
	WorkspaceSearchApp         WorkspaceSearchKind = "app"
	WorkspaceSearchEnvironment WorkspaceSearchKind = "environment"
	WorkspaceSearchService     WorkspaceSearchKind = "service"
)

type WorkspaceSearchItem struct {
	Kind            WorkspaceSearchKind `json:"kind"`
	ID              int64               `json:"id"`
	Name            string              `json:"name"`
	Code            string              `json:"code,omitempty"`
	ProjectID       int64               `json:"project_id,omitempty"`
	ProjectName     string              `json:"project_name,omitempty"`
	EnvironmentID   int64               `json:"environment_id,omitempty"`
	EnvironmentName string              `json:"environment_name,omitempty"`
	NamespaceName   string              `json:"namespace_name,omitempty"`
	DisplayName     string              `json:"display_name,omitempty"`
}
type WorkspaceSearchResult struct {
	Items []WorkspaceSearchItem `json:"items"`
}
type CatalogPage struct {
	Items          []map[string]any `json:"items"`
	Total          int64            `json:"total"`
	CatalogVersion int64            `json:"catalog_version"`
}

func Schemas() map[string]any {
	types := []any{RegistryWrite{}, ClusterWrite{}, Connection{}, ConnectionPage{}, BuildTarget{}, BuildTargets{}, ReleaseTarget{}, ReleaseLocation{}, BuildSelection{}, BindingCheckWrite{}, WorkloadDefinition{}, WorkloadParameter{}, WorkloadObject{}, WorkloadTemplateCreate{}, WorkloadDraftWrite{}, WorkloadPublish{}, WorkloadDraftPreview{}, PublishedWorkloadPreview{}, WorkloadSelection{}, WorkloadTemplateInfo{}, WorkloadTemplatePage{}, WorkloadTemplateVersion{}, EnvironmentTemplateSelection{}, ManifestResource{}, WorkloadObjectCondition{}, EnvironmentUnitManifest{}, CertificateMetadataItem{}, CertificateMetadataBatch{}, SystemFieldsBatch{}, SystemFieldsSaved{}, CommonRenderKey{}, CommonRenderOverride{}, TemplateInput{}, TemplateFile{}, CommonRenderKeyPage{}, CommonRenderKeyWrite{}, CommonRenderKeySaved{}, EnvironmentTemplateInputs{}, ResourceSlotPage{}, ResourceSlotWrite{}, ResourceSlotChange{}, ConfigWorkbook{}, ConfigImportRow{}, ConfigImportPreview{}, ConfigImportResult{}, ConfigCopyRequest{}, ConfigCopyConfirmation{}, ConfigCopyItem{}, ConfigCopyEnvironment{}, ConfigCopyPreview{}, ConfigCopyResult{}, UnitBinding{}, AppBindingWrite{}, AppBindingPreview{}, UnitCertificate{}, UnitWrite{}, UnitCertificatesWrite{}, AppTemplateWrite{}, EnvironmentFieldWrite{}, CatalogBinding{}, CatalogWrite{}, TakeoverConfirmation{}, LiveSettingsUpdate{}, ProductApp{}, ProductProject{}, ProductTree{}, WorkspaceSearchItem{}, WorkspaceSearchResult{}, CatalogPage{}, Error{}, Scope{}, Session{}, Environment{}, EnvironmentNamespace{}, EnvironmentCreate{}, ConfigEntry{}, ConfigWrite{}, ConfigSet{}, RequestParameter{}, EnvironmentRequestWrite{}, PreparationWrite{}, ResourceCheck{}, ConfigBatchWrite{}}
	out := map[string]any{}
	types = append(types, CCEBaselineInput{}, CCEBaselineConfirmation{}, CCEBaselineAction{}, CCEBaselinePreview{}, CCEBaselineResult{}, CCEBaselineRecord{}, CCEBaselineView{})
	types = append(types, RegistryTestResult{})
	types = append(types, NamespaceCandidate{}, EnvironmentNamespaceCandidates{}, EnvironmentNamespaceRegistrationWrite{}, EnvironmentNamespaceRegistration{}, NamespaceBindingTarget{}, EnvironmentNamespaceBatch{}, EnvironmentNamespaceBatchResult{})
	types = append(types, ArtifactEditorFile{}, ArtifactEditor{}, ArtifactEditorWrite{}, ArtifactDraftPublish{}, ArtifactDraftRevision{})
	types = append(types, ArtifactManifest{}, ConfigArtifactInfo{}, ConfigArtifactPage{}, ArtifactSelectionWrite{}, ArtifactSelection{}, SubmitImageDeployment{})
	types = append(types, CCEDiscoverWrite{}, CCECluster{}, CCEDiscovery{}, ClusterTestWrite{}, ClusterCapability{}, ClusterCheck{}, ClusterTestResult{})
	types = append(types, erpBuildContracts()...)
	types = append(types, ReleasePlan{}, ManifestDependency{}, ManifestDiagnostic{}, ReleaseStep{}, RollbackPreview{}, RollbackDeployment{}, ReleaseDetail{}, ApprovalRecord{}, ApprovalDecisionResult{}, RenderManifestRequest{}, RenderManifestResult{}, DeploymentResume{}, DeploymentResolve{})
	types = append(types, AccountPasswordStatus{}, AccountImportRow{}, AccountImportPreview{}, ImportedAccount{}, AccountImportResult{}, AccountCreate{}, AccountRecord{}, LiveSettingsView{}, LiveSecuritySettingsView{}, LiveSecuritySettingsUpdate{})
	types = append(types, AccountSummary{}, AccountListItem{}, AccountPage{}, AccountPasswordReset{}, AccountPasswordResetResult{}, BindingWrite{}, GrantLimits{}, BindingSkipped{}, BindingCreated{}, BindingUpdate{}, AccessGrant{}, AccessSummary{}, BindingBatch{}, BindingBatchSkipped{}, BindingBatchResult{})
	types = append(types, BindingGrant{}, BindingChange{}, BindingUpdated{})
	types = append(types, EnvironmentCheckItem{}, EnvironmentCheckRun{})
	types = append(types, RecycleTarget{}, RecycleRequest{}, RecycleObject{}, RecycleCandidate{}, RecycleBlocker{}, RecyclePreview{}, RecycleTypeCount{}, RecycleRecord{}, RecyclePage{}, RecycleResult{}, RestoreRequest{}, RestorePreview{}, RestoreTargetCheck{})
	for _, v := range types {
		t := reflect.TypeOf(v)
		out[t.Name()] = schema(t, true)
	}
	passwordProperty := func(schemaName, name, description string) {
		properties := out[schemaName].(map[string]any)["properties"].(map[string]any)
		properties[name] = map[string]any{"type": "string", "format": "password", "writeOnly": true, "description": description}
	}
	passwordProperty("LiveSecuritySettingsUpdate", "initial_password", "按当前密码策略设置默认初始密码，仅用于后续账号创建及导入")
	passwordProperty("AccountCreate", "password", "普通账号省略或留空时使用当前默认初始密码，新增平台管理员必须填写")
	passwordProperty("AccountPasswordReset", "password", "仅 manual 方式填写，须符合当前密码策略")
	out["AccountPasswordReset"].(map[string]any)["properties"].(map[string]any)["mode"] = map[string]any{"type": "string", "enum": []string{"generate", "default", "manual"}, "description": "省略时：填写 password 为 manual，否则为 generate"}
	out["AccountPasswordResetResult"].(map[string]any)["properties"].(map[string]any)["mode"] = map[string]any{"type": "string", "enum": []string{"generate", "default", "manual"}}
	out["AccountPasswordResetResult"].(map[string]any)["properties"].(map[string]any)["password"] = map[string]any{"type": "string", "format": "password", "description": "仅 generate 方式返回一次"}
	out["BindingWrite"].(map[string]any)["properties"].(map[string]any)["subject_ids"] = map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "maxItems": 100, "description": "批量授权；已有同一授权的账号会跳过"}
	out["BindingWrite"].(map[string]any)["properties"].(map[string]any)["grants"] = map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/BindingGrant"}, "maxItems": 20, "description": "一次授予多个角色，账号、有效期与说明共用；与 role、scope_type、scope_id、scope_ids、limits 二选一"}
	out["BindingUpdate"].(map[string]any)["properties"].(map[string]any)["expires_at"] = map[string]any{"type": "string", "format": "date-time", "nullable": true, "description": "空串或 null 表示长期有效"}
	out["BindingUpdate"].(map[string]any)["properties"].(map[string]any)["limits"] = map[string]any{"$ref": "#/components/schemas/GrantLimits", "nullable": true, "description": "省略表示不变；null 或空对象表示不限定"}
	out["NamespaceCandidate"].(map[string]any)["properties"].(map[string]any)["kind"] = map[string]any{"type": "string", "enum": []string{"associated", "associate", "register"}}
	out["EnvironmentNamespaceRegistrationWrite"].(map[string]any)["properties"].(map[string]any)["mode"] = map[string]any{"type": "string", "enum": []string{"discover", "manual"}}
	out["EnvironmentCheckItem"].(map[string]any)["properties"].(map[string]any)["status"] = map[string]any{"type": "string", "enum": []string{"success", "failed", "skipped"}}
	return out
}
func schema(t reflect.Type, root bool) map[string]any {
	if t.Kind() == reflect.Pointer {
		s := schema(t.Elem(), false)
		s["nullable"] = true
		return s
	}
	if !root && t.Kind() == reflect.Struct {
		return map[string]any{"$ref": "#/components/schemas/" + t.Name()}
	}
	switch t.Kind() {
	case reflect.Interface:
		return map[string]any{}
	case reflect.String:
		if t == reflect.TypeFor[ReleaseEffect]() {
			return map[string]any{"type": "string", "enum": []ReleaseEffect{"no_change", "update", "unknown"}}
		}
		if t == reflect.TypeFor[WorkspaceSearchKind]() {
			return map[string]any{"type": "string", "enum": []WorkspaceSearchKind{WorkspaceSearchProject, WorkspaceSearchApp, WorkspaceSearchEnvironment, WorkspaceSearchService}}
		}
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int64:
		return map[string]any{"type": "integer", "format": "int64"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schema(t.Elem(), false)}
	case reflect.Slice:
		return map[string]any{"type": "array", "items": schema(t.Elem(), false)}
	case reflect.Struct:
		p := map[string]any{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			name := strings.Split(tag, ",")[0]
			if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
				embedded := schema(f.Type, true)
				for key, value := range embedded["properties"].(map[string]any) {
					p[key] = value
				}
				required = append(required, embedded["required"].([]string)...)
				continue
			}
			if name == "" || name == "-" {
				continue
			}
			p[name] = schema(f.Type, false)
			if !strings.Contains(tag, "omitempty") {
				required = append(required, name)
			}
		}
		return map[string]any{"type": "object", "properties": p, "required": required}
	}
	return map[string]any{"type": "object"}
}
