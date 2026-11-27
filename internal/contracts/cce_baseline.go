package contracts

type CCEBaselineInput struct {
	Snapshot          map[string]any    `json:"snapshot"`
	DisplayNames      string            `json:"display_names,omitempty"`
	RepositoryAliases map[string]string `json:"repository_aliases,omitempty"`
	ProjectNames      map[string]string `json:"project_names,omitempty"`
	ClusterID         int64             `json:"cluster_id,omitempty"`
}
type CCEBaselineConfirmation struct {
	CCEBaselineInput
	PreviewToken string `json:"preview_token"`
}
type CCEBaselineAction struct {
	Type   string `json:"type"`
	Key    string `json:"key"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Reason string `json:"reason"`
}
type CCEBaselinePreview struct {
	Plan           map[string]any      `json:"plan"`
	Actions        []CCEBaselineAction `json:"actions"`
	Counts         map[string]int      `json:"counts"`
	PreviewToken   string              `json:"preview_token"`
	AlreadyApplied bool                `json:"already_applied"`
}
type CCEBaselineResult struct {
	ID             int64          `json:"id"`
	Counts         map[string]int `json:"counts"`
	IDs            map[string]any `json:"ids,omitempty"`
	AlreadyApplied bool           `json:"already_applied"`
}
type CCEBaselineRecord struct {
	ID           int64             `json:"id"`
	SourceDigest string            `json:"source_digest"`
	CreatedAt    string            `json:"created_at"`
	Plan         map[string]any    `json:"plan"`
	Result       CCEBaselineResult `json:"result"`
}
type CCEBaselineView struct {
	Baseline *CCEBaselineRecord `json:"baseline"`
}
