package contracts

type ArtifactManifest struct {
	GlobalVersion string            `json:"global_version"`
	SecretVersion string            `json:"secret_version"`
	GlobalCount   int               `json:"global_count"`
	SecretCount   int               `json:"secret_count"`
	Files         map[string]string `json:"files"`
	OrdinaryRefs  []string          `json:"ordinary_refs"`
	SensitiveRefs []string          `json:"sensitive_refs"`
}
type ConfigArtifactInfo struct {
	ID    int64 `json:"id"`
	AppID int64 `json:"app_id"`
	// ServiceID 为服务专属配置的所属部署单元；应用发布的制品为空。
	ServiceID *int64 `json:"service_id,omitempty"`
	// Current 表示应用当前发布、跟随应用的部署单元正在使用的制品。
	Current   bool             `json:"current,omitempty"`
	Version   string           `json:"version"`
	Digest    string           `json:"digest"`
	Manifest  ArtifactManifest `json:"manifest"`
	CreatedAt string           `json:"created_at"`
	CreatedBy int64            `json:"created_by"`
}
type ConfigArtifactPage struct {
	Items []ConfigArtifactInfo `json:"items"`
	Total int                  `json:"total"`
}

// ArtifactSelectionWrite：mode 为 follow 时部署单元恢复跟随应用的配置制品；给出 config_artifact_version_id
// （应用或本服务历史中的制品，0 为不使用）时以其作为服务专属配置；两者都不给时只更新运行期来源。
type ArtifactSelectionWrite struct {
	BaseVersion             int64             `json:"base_version"`
	Mode                    string            `json:"mode,omitempty"`
	ConfigArtifactVersionID *int64            `json:"config_artifact_version_id,omitempty"`
	RuntimeSources          map[string]string `json:"runtime_sources,omitempty"`
}
type ArtifactSelection struct {
	AppID                   int64  `json:"app_id"`
	BaseVersion             int64  `json:"base_version"`
	ConfigArtifactVersionID *int64 `json:"config_artifact_version_id"`
	// Mode：follow 跟随应用发布的配置制品；own 使用服务专属配置。
	Mode           string            `json:"mode"`
	RuntimeSources map[string]string `json:"runtime_sources"`
	CanEdit        bool              `json:"can_edit"`
	// Artifact 为部署单元正在使用的制品，AppArtifact 为应用当前发布的制品。
	Artifact    *ConfigArtifactInfo  `json:"artifact,omitempty"`
	AppArtifact *ConfigArtifactInfo  `json:"app_artifact,omitempty"`
	History     []ConfigArtifactInfo `json:"history"`
}
type SubmitImageDeployment struct {
	JobID        int64  `json:"job_id"`
	PreviewToken string `json:"preview_token"`
	Remark       string `json:"remark,omitempty"`
	// Location 为预检采用的发布位置键（release-target 返回的 target_location）。
	Location                string `json:"location,omitempty"`
	ConfigArtifactVersionID *int64 `json:"config_artifact_version_id,omitempty"`
}

type ArtifactEditorFile struct {
	Bytes     int     `json:"bytes"`
	Count     int     `json:"count"`
	Protected bool    `json:"protected"`
	Text      *string `json:"text,omitempty"`
}

type ArtifactEditor struct {
	Version         int64                         `json:"version"`
	TemplateVersion int64                         `json:"template_version"`
	Origin          string                        `json:"origin"`
	Files           map[string]ArtifactEditorFile `json:"files"`
	CanReveal       bool                          `json:"can_reveal"`
}
type ArtifactEditorWrite struct {
	BaseVersion     int64              `json:"base_version"`
	TemplateVersion int64              `json:"template_version"`
	Files           map[string]*string `json:"files"`
}
type ArtifactDraftRevision struct {
	BaseVersion     int64 `json:"base_version"`
	TemplateVersion int64 `json:"template_version"`
}
type ArtifactDraftPublish struct {
	BaseVersion     int64 `json:"base_version"`
	TemplateVersion int64 `json:"template_version"`
	// Version 可省略，由平台按发布顺序命名。
	Version string `json:"version,omitempty"`
}
