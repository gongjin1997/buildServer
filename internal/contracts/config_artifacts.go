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
	ID        int64            `json:"id"`
	AppID     int64            `json:"app_id"`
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
type ArtifactSelectionWrite struct {
	BaseVersion             int64             `json:"base_version"`
	ConfigArtifactVersionID int64             `json:"config_artifact_version_id"`
	RuntimeSources          map[string]string `json:"runtime_sources"`
}
type ArtifactSelection struct {
	AppID                   int64                `json:"app_id"`
	BaseVersion             int64                `json:"base_version"`
	ConfigArtifactVersionID *int64               `json:"config_artifact_version_id"`
	RuntimeSources          map[string]string    `json:"runtime_sources"`
	CanEdit                 bool                 `json:"can_edit"`
	Versions                []ConfigArtifactInfo `json:"versions"`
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
	BaseVersion     int64  `json:"base_version"`
	TemplateVersion int64  `json:"template_version"`
	Version         string `json:"version"`
}
