package contracts

type UnitBinding struct {
	ResourceID int64  `json:"resource_id"`
	Alias      string `json:"alias,omitempty"`
	Version    int64  `json:"version,omitempty"`
}
type AppBindingWrite struct {
	ProjectID    int64         `json:"project_id"`
	AppID        int64         `json:"app_id"`
	NamespaceID  int64         `json:"namespace_id"`
	Name         string        `json:"name,omitempty"`
	WorkloadKind string        `json:"workload_kind,omitempty"`
	Bindings     []UnitBinding `json:"bindings,omitempty"`
	PreviewToken string        `json:"preview_token,omitempty"`
}
type AppBindingPreview struct {
	Name         string           `json:"name"`
	WorkloadKind string           `json:"workload_kind"`
	Bindings     []UnitBinding    `json:"bindings,omitempty"`
	Ready        bool             `json:"ready"`
	Missing      []string         `json:"missing,omitempty"`
	Objects      []map[string]any `json:"objects,omitempty"`
	PreviewToken string           `json:"preview_token"`
}
type UnitCertificate struct {
	CertificateID int64  `json:"certificate_id"`
	Version       int64  `json:"version"`
	MountPath     string `json:"mount_path"`
}
type UnitWrite struct {
	UnitResourceRequirements []string          `json:"unit_resource_requirements,omitempty"`
	BaseVersion              int64             `json:"base_version"`
	Bindings                 []UnitBinding     `json:"bindings,omitempty"`
	Attributes               map[string]string `json:"attributes,omitempty"`
}
type UnitCertificatesWrite struct {
	BaseVersion  int64             `json:"base_version"`
	Inherit      bool              `json:"inherit,omitempty"`
	Certificates []UnitCertificate `json:"certificates,omitempty"`
}
type AppTemplateWrite struct {
	ConfigArtifactVersionID   *int64            `json:"config_artifact_version_id,omitempty"`
	WorkloadTemplateVersionID *int64            `json:"workload_template_version_id,omitempty"`
	BaseVersion               int64             `json:"base_version"`
	WorkloadKind              string            `json:"workload_kind"`
	RequiredParams            []string          `json:"required_params"`
	SecretRefs                []string          `json:"secret_refs"`
	RequiredResources         []string          `json:"required_resources"`
	CertificateRefs           []UnitCertificate `json:"certificate_refs"`
}
type EnvironmentFieldWrite struct {
	InheritCommon bool    `json:"inherit_common,omitempty"`
	UnitID        int64   `json:"unit_id,omitempty"`
	BaseVersion   any     `json:"base_version,omitempty"`
	Value         *string `json:"value,omitempty"`
	Enabled       *bool   `json:"enabled,omitempty"`
	Locked        *bool   `json:"locked,omitempty"`
	Inherit       bool    `json:"inherit,omitempty"`
	Referenced    *bool   `json:"referenced,omitempty"`
	Key           string  `json:"key,omitempty"`
	Kind          string  `json:"kind,omitempty"`
	Description   string  `json:"description,omitempty"`
	Filename      string  `json:"filename,omitempty"`
	MountPath     string  `json:"mount_path,omitempty"`
}

type ConfigWorkbook struct {
	Filename      string `json:"filename"`
	ContentBase64 string `json:"content_base64"`
}
type ConfigImportRow struct {
	Row     int    `json:"row"`
	Key     string `json:"key"`
	Action  string `json:"action"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Message string `json:"message,omitempty"`
	Secret  bool   `json:"secret,omitempty"`
}
type ConfigImportPreview struct {
	Rows     []ConfigImportRow `json:"rows"`
	Counts   map[string]int    `json:"counts"`
	CanApply bool              `json:"can_apply"`
	Token    string            `json:"token"`
}
type ConfigImportResult struct {
	Applied int `json:"applied"`
}

type ConfigCopyRequest struct {
	SourceEnvironmentID int64  `json:"source_environment_id"`
	View                string `json:"view,omitempty"`
	Mode                string `json:"mode,omitempty"`
}
type ConfigCopyConfirmation struct {
	ConfigCopyRequest
	Keys         []string `json:"keys,omitempty"`
	PreviewToken string   `json:"preview_token"`
}
type ConfigCopyEnvironment struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
	Tier string `json:"tier"`
}
type ConfigCopyItem struct {
	Key      string `json:"key"`
	Category string `json:"category"`
	Kind     string `json:"kind"`
	Secret   bool   `json:"secret"`
	Action   string `json:"action"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Enabled  bool   `json:"enabled"`
	Locked   bool   `json:"locked"`
	Reason   string `json:"reason"`
}
type ConfigCopyPreview struct {
	SourceEnvironment ConfigCopyEnvironment `json:"source_environment"`
	TargetEnvironment ConfigCopyEnvironment `json:"target_environment"`
	View              string                `json:"view"`
	Mode              string                `json:"mode"`
	Counts            map[string]int        `json:"counts"`
	Items             []ConfigCopyItem      `json:"items"`
	PreviewToken      string                `json:"preview_token"`
}
type ConfigCopyResult struct {
	Applied int      `json:"applied"`
	Keys    []string `json:"keys"`
}

type WorkloadDefinition struct {
	ListMerge     string              `json:"list_merge,omitempty"`
	PreStopAction string              `json:"pre_stop_action,omitempty"`
	JavaOptsRefs  bool                `json:"java_opts_refs,omitempty"`
	Parameters    []WorkloadParameter `json:"parameters"`
	Objects       []WorkloadObject    `json:"objects"`
}

type WorkloadParameter struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Source   string `json:"source,omitempty"`
	Default  any    `json:"default,omitempty"`
	Required bool   `json:"required,omitempty"`
}

type WorkloadObject struct {
	Enabled *bool  `json:"enabled,omitempty"`
	Key     string `json:"key"`
	Base    string `json:"base"`
	When    string `json:"when,omitempty"`
	YAML    string `json:"yaml"`
}

type WorkloadTemplateCreate struct {
	Name            string `json:"name"`
	EnvironmentID   int64  `json:"environment_id,omitempty"`
	SourceVersionID int64  `json:"source_version_id,omitempty"`
}

type WorkloadDraftWrite struct {
	BaseVersion int64              `json:"base_version"`
	Definition  WorkloadDefinition `json:"definition"`
}

type WorkloadPublish struct {
	BaseVersion int64 `json:"base_version"`
}

type PublishedWorkloadPreview struct {
	EnvironmentID int64  `json:"environment_id"`
	UnitID        int64  `json:"unit_id"`
	Image         string `json:"image,omitempty"`
}

type WorkloadDraftPreview struct {
	EnvironmentID int64              `json:"environment_id"`
	UnitID        int64              `json:"unit_id"`
	Parameters    map[string]any     `json:"parameters,omitempty"`
	Definition    WorkloadDefinition `json:"definition"`
}

type WorkloadSelection struct {
	BaseVersion       int64          `json:"base_version"`
	TemplateVersionID int64          `json:"template_version_id"`
	Parameters        map[string]any `json:"parameters,omitempty"`
	PreviewToken      string         `json:"preview_token,omitempty"`
}

type WorkloadTemplateInfo struct {
	ID            int64               `json:"id"`
	Name          string              `json:"name"`
	EnvironmentID *int64              `json:"environment_id,omitempty"`
	Builtin       bool                `json:"builtin"`
	BuiltinKey    string              `json:"builtin_key,omitempty"`
	Version       int64               `json:"version"`
	VersionID     *int64              `json:"version_id,omitempty"`
	DraftVersion  int64               `json:"draft_version"`
	Definition    *WorkloadDefinition `json:"definition,omitempty"`
	Versions      []map[string]any    `json:"versions,omitempty"`
}

type WorkloadTemplatePage struct {
	Items []WorkloadTemplateInfo `json:"items"`
	Total int                    `json:"total"`
}

type WorkloadTemplateVersion struct {
	Structure  map[string]string  `json:"structure"`
	ID         int64              `json:"id"`
	TemplateID int64              `json:"template_id"`
	Number     int                `json:"number"`
	Name       string             `json:"name"`
	Definition WorkloadDefinition `json:"definition"`
}

type EnvironmentTemplateSelection struct {
	Version           int64          `json:"version"`
	TemplateVersionID int64          `json:"template_version_id"`
	Template          map[string]any `json:"template"`
}

type ManifestResource struct {
	Kind         string           `json:"kind"`
	Name         string           `json:"name"`
	Namespace    string           `json:"namespace"`
	YAML         string           `json:"yaml"`
	PreviousYAML string           `json:"previous_yaml,omitempty"`
	Change       string           `json:"change"`
	Sources      []map[string]any `json:"sources"`
}

type WorkloadObjectCondition struct {
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Enabled bool   `json:"enabled"`
	Source  string `json:"source"`
}

type EnvironmentUnitManifest struct {
	RenderError       string                    `json:"render_error,omitempty"`
	ObjectConditions  []WorkloadObjectCondition `json:"object_conditions,omitempty"`
	ConfigArtifact    map[string]any            `json:"config_artifact,omitempty"`
	MissingFields     []map[string]any          `json:"missing_fields,omitempty"`
	InputVersion      string                    `json:"input_version,omitempty"`
	PreviousImage     string                    `json:"previous_image,omitempty"`
	CanObserve        bool                      `json:"can_observe,omitempty"`
	Mode              string                    `json:"mode"`
	Name              string                    `json:"name"`
	Version           int64                     `json:"version"`
	Parameters        map[string]any            `json:"parameters"`
	Permissions       map[string]bool           `json:"permissions"`
	Ready             bool                      `json:"ready"`
	Missing           []string                  `json:"missing"`
	Target            map[string]any            `json:"target,omitempty"`
	Image             string                    `json:"image,omitempty"`
	Placeholder       bool                      `json:"placeholder,omitempty"`
	TemplateVersionID int64                     `json:"template_version_id,omitempty"`
	Template          map[string]any            `json:"template,omitempty"`
	Objects           []map[string]any          `json:"objects"`
	Resources         []ManifestResource        `json:"resources"`
	Dependencies      []ManifestDependency      `json:"dependencies,omitempty"`
	PreviewToken      string                    `json:"preview_token,omitempty"`
}

type CertificateMetadataItem struct {
	ID              int64 `json:"id"`
	MetadataVersion int64 `json:"metadata_version"`
}
type CertificateMetadataBatch struct {
	Items       []CertificateMetadataItem `json:"items"`
	Group       *string                   `json:"group,omitempty"`
	Description *string                   `json:"description,omitempty"`
}

type SystemFieldsBatch struct {
	Items []map[string]any `json:"items"`
}

type SystemFieldsSaved struct {
	Saved int `json:"saved"`
}

type CommonRenderKey struct {
	KeyName      string  `json:"key_name"`
	Category     string  `json:"category"`
	Level        string  `json:"level,omitempty"`
	ValueType    string  `json:"value_type"`
	Label        string  `json:"label"`
	DefaultValue *string `json:"default_value"`
	PresetValue  *string `json:"preset_value"`
	OutputFile   string  `json:"output_file"`
	TargetPath   string  `json:"target_path"`
	Version      int64   `json:"version"`
	FieldID      *int64  `json:"field_id"`
	Inherited    bool    `json:"inherited"`
	// Sensitive keys are listed under 敏感配置 and never take a shared default.
	Sensitive bool `json:"sensitive,omitempty"`
	// The platform library (GET /api/common-render-keys) lists the environments that set their own value instead.
	Overrides []CommonRenderOverride `json:"overrides,omitempty"`
}
type CommonRenderOverride struct {
	EnvironmentID   int64   `json:"environment_id"`
	EnvironmentName string  `json:"environment_name"`
	Value           *string `json:"value"`
}
type CommonRenderKeyPage struct {
	Items []CommonRenderKey `json:"items"`
	Total int               `json:"total"`
}
type CommonRenderKeyWrite struct {
	BaseVersion int64  `json:"base_version"`
	Value       string `json:"value"`
}
type CommonRenderKeySaved struct {
	Key string `json:"key"`
}
type TemplateInput struct {
	Key       string `json:"key"`
	Source    string `json:"source"`
	Path      string `json:"path,omitempty"`
	Sensitive bool   `json:"sensitive,omitempty"`
	Missing   bool   `json:"missing,omitempty"`
	Editable  bool   `json:"editable,omitempty"`
}
type TemplateFile struct {
	Name   string          `json:"name"`
	Object string          `json:"object"`
	Inputs []TemplateInput `json:"inputs"`
}
type EnvironmentTemplateInputs struct {
	Ready            *bool          `json:"ready,omitempty"`
	Files            []TemplateFile `json:"files"`
	Profile          string         `json:"profile"`
	Mode             string         `json:"mode,omitempty"`
	UnitName         string         `json:"unit_name,omitempty"`
	WorkloadTemplate string         `json:"workload_template,omitempty"`
	ArtifactVersion  string         `json:"artifact_version,omitempty"`
	Missing          []string       `json:"missing,omitempty"`
}

type ResourceSlotWrite struct {
	Type     string `json:"type"`
	Name     string `json:"name,omitempty"`
	Required bool   `json:"required"`
}

type ResourceSlotChange struct {
	Key string `json:"key"`
}

type ResourceSlotPage struct {
	Items []map[string]any `json:"items"`
	Total int              `json:"total"`
}

type BindingCheckWrite struct {
	Version int64 `json:"version"`
}
