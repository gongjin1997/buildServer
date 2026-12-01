package contracts

type ManifestDependency struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Key       string `json:"key,omitempty"`
	Path      string `json:"path"`
	Consumer  string `json:"consumer"`
	Purpose   string `json:"purpose"`
	Optional  bool   `json:"optional"`
	Status    string `json:"status,omitempty"`
}
type ManifestDiagnostic struct {
	Object  string `json:"object"`
	Code    string `json:"code"`
	Level   string `json:"level"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message,omitempty"`
}
type ReleaseStep struct {
	ObjectKey string `json:"object_key"`
	Action    string `json:"action"`
	State     string `json:"state"`
	UID       string `json:"uid,omitempty"`
	UpdatedAt string `json:"updated_at"`
}
type ReleasePlan struct {
	ReleaseEffect        ReleaseEffect        `json:"release_effect,omitempty"`
	ReleaseEffectMessage string               `json:"release_effect_message,omitempty"`
	ImageChanged         *bool                `json:"image_changed,omitempty"`
	BaselineID           *int64               `json:"baseline_id,omitempty"`
	Resources            []ManifestResource   `json:"resources"`
	Dependencies         []ManifestDependency `json:"dependencies,omitempty"`
	Diagnostics          []ManifestDiagnostic `json:"diagnostics,omitempty"`
	Steps                []ReleaseStep        `json:"steps,omitempty"`
	// ConfigWarnings lists active configuration deprecations that have not reached their deadline yet.
	ConfigWarnings []string `json:"config_warnings,omitempty"`
}
type ReleaseEffect string
type RollbackPreview struct {
	ReleasePlan
	Ready              bool   `json:"ready"`
	SourceDeploymentID int64  `json:"source_deployment_id"`
	TargetImage        string `json:"target_image"`
	Namespace          string `json:"namespace"`
	Digest             string `json:"digest"`
	PreviewToken       string `json:"preview_token"`
}
type RollbackDeployment struct {
	TargetDeploymentID int64  `json:"target_deployment_id"`
	PreviewToken       string `json:"preview_token"`
}
type ApprovalDecisionResult struct {
	OK bool `json:"ok"`
}

type ApprovalRecord struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"display_name"`
	Decision    string `json:"decision"`
	Comment     string `json:"comment"`
}

type ReleaseDetail struct {
	ProjectID            int64            `json:"project_id"`
	ProjectName          *string          `json:"project_name,omitempty"`
	NamespaceID          int64            `json:"namespace_id"`
	NamespaceName        *string          `json:"namespace_name,omitempty"`
	EnvironmentID        *int64           `json:"environment_id,omitempty"`
	EnvironmentName      *string          `json:"environment_name,omitempty"`
	ServiceName          *string          `json:"service_name,omitempty"`
	TargetName           string           `json:"target_name,omitempty"`
	Image                string           `json:"image"`
	Digest               *string          `json:"digest,omitempty"`
	Operator             string           `json:"operator,omitempty"`
	Remark               string           `json:"remark,omitempty"`
	ApprovalCount        int              `json:"approval_count"`
	RequiredApprovals    int              `json:"required_approvals"`
	RequireAdminApproval bool             `json:"require_admin_approval"`
	CanApprove           bool             `json:"can_approve"`
	CanReject            bool             `json:"can_reject"`
	ReviewReason         string           `json:"review_reason,omitempty"`
	Approvals            []ApprovalRecord `json:"approvals"`
	RemovedObjects       []string         `json:"removed_objects"`
	ID                   int64            `json:"id"`
	ServiceID            int64            `json:"service_id"`
	Status               string           `json:"status"`
	Phase                string           `json:"release_phase"`
	CanResume            bool             `json:"can_resume"`
	CanResolve           bool             `json:"can_resolve"`
	CanCancel            bool             `json:"can_cancel"`
	// CanAbortRollout lets an operator stop waiting on a verifying rollout (for example ImagePullBackOff).
	CanAbortRollout bool        `json:"can_abort_rollout"`
	ReleasePlan     ReleasePlan `json:"release_plan"`
}
type RenderManifestRequest struct {
	Image  string `json:"image"`
	DryRun bool   `json:"dry_run,omitempty"`
}
type RenderManifestResult struct {
	ReleasePlan
	Objects   []map[string]any `json:"objects"`
	Inputs    map[string]any   `json:"inputs"`
	Message   string           `json:"message,omitempty"`
	Validated bool             `json:"validated"`
}
type DeploymentResume struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
}

// DeploymentResolve 记录待核对发布的人工核对结论（REL-02）。
type DeploymentResolve struct {
	Comment string `json:"comment"`
}
