package contracts

type EnvironmentUpdate struct {
	Name                   string `json:"name"`
	Tier                   string `json:"tier"`
	BaseVersion            *int64 `json:"base_version,omitempty"`
	Version                *int64 `json:"version,omitempty"`
	Platform               string `json:"platform,omitempty"`
	Region                 string `json:"region,omitempty"`
	Description            string `json:"description,omitempty"`
	ERPBaseImage           string `json:"erp_base_image,omitempty"`
	ERPBaseRegistryID      *int64 `json:"erp_base_registry_id,omitempty"`
	ERPBaseRegistryVersion *int64 `json:"erp_base_registry_version,omitempty"`
	Arch                   string `json:"arch,omitempty"`
	Slice                  string `json:"slice,omitempty"`
	DockerEnv              string `json:"docker_env,omitempty"`
	ConfigDeliveryProfile  string `json:"config_delivery_profile,omitempty"`
}

type BuildEnvironment struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Code         string `json:"code,omitempty"`
	Tier         string `json:"tier"`
	Version      int64  `json:"version,omitempty"`
	ERPBaseImage string `json:"erp_base_image,omitempty"`
}

type ERPBaseConnection struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Version  int64  `json:"version"`
	Server   string `json:"server"`
	Endpoint string `json:"endpoint,omitempty"`
}

type ERPBaseConnections struct {
	Items []ERPBaseConnection `json:"items"`
}

type BuildArtifact struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest,omitempty"`
}

type BuildBaseline struct {
	ID  *int64 `json:"id,omitempty"`
	Tag string `json:"tag"`
}

type BuildRegistryConnection struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Version         int64  `json:"version"`
	Endpoint        string `json:"endpoint"`
	Selection       string `json:"selection"`
	CurrentVersion  *int64 `json:"current_version,omitempty"`
	CurrentEndpoint string `json:"current_endpoint,omitempty"`
}

type BuildVersions struct {
	RootConnection *BuildRegistryConnection `json:"root_connection,omitempty"`
	RootError      string                   `json:"root_error,omitempty"`
	Tags           []string                 `json:"tags"`
	ImageRepo      string                   `json:"image_repo,omitempty"`
	Latest         string                   `json:"latest,omitempty"`
	LatestInfo     map[string]any           `json:"latest_info,omitempty"`
	NextTag        string                   `json:"next_tag,omitempty"`
	MaxLayers      *int64                   `json:"max_layers,omitempty"`
	Warning        string                   `json:"warning,omitempty"`
	Items          []BuildBaseline          `json:"items"`
	Total          int64                    `json:"total"`
}

type BuildVersionCatalog struct {
	RootConnection  *BuildRegistryConnection `json:"root_connection,omitempty"`
	RootError       string                   `json:"root_error,omitempty"`
	ImageRepo       string                   `json:"image_repo"`
	Tags            []string                 `json:"tags"`
	Latest          string                   `json:"latest,omitempty"`
	NewTag          string                   `json:"new_tag,omitempty"`
	PreviewRequired bool                     `json:"preview_required,omitempty"`
	SuggestionError string                   `json:"suggestion_error,omitempty"`
	Stale           bool                     `json:"stale,omitempty"`
	Warning         string                   `json:"warning,omitempty"`
	BaseCandidates  []BuildBaseline          `json:"base_candidates,omitempty"`
	// Filled when the page asked to locate the organization holding the image (locate=1).
	RegistryID            int64                    `json:"registry_id,omitempty"`
	RegistryVersion       int64                    `json:"registry_version,omitempty"`
	Organization          string                   `json:"organization,omitempty"`
	OrganizationSource    string                   `json:"organization_source,omitempty"`
	DefaultOrganization   string                   `json:"default_organization,omitempty"`
	SearchedOrganizations []BuildOrganizationProbe `json:"searched_organizations,omitempty"`
}

// BuildOrganizationProbe is one organization read while locating the app's image: found (latest is its newest
// version), empty, or unreadable (message says why).
type BuildOrganizationProbe struct {
	Organization string `json:"organization"`
	Status       string `json:"status"`
	Latest       string `json:"latest,omitempty"`
	Message      string `json:"message,omitempty"`
}

type BuildPlan struct {
	RootConnection      *BuildRegistryConnection `json:"root_connection,omitempty"`
	BuildProfile        string                   `json:"build_profile,omitempty"`
	Repository          string                   `json:"repo_path"`
	ImageRepo           string                   `json:"image_repo"`
	Image               string                   `json:"image"`
	Latest              string                   `json:"latest"`
	NewTag              string                   `json:"new_tag"`
	BaseTag             string                   `json:"base_tag"`
	BaseImage           string                   `json:"base_image"`
	Mode                string                   `json:"mode"`
	RequestedMode       string                   `json:"requested_mode"`
	Platform            *string                  `json:"platform"`
	Notes               []string                 `json:"notes"`
	RegistryID          int64                    `json:"registry_id"`
	RegistryVersion     int64                    `json:"registry_version"`
	RegistryName        string                   `json:"registry_name"`
	Organization        string                   `json:"organization"`
	EnvironmentID       int64                    `json:"environment_id,omitempty"`
	EnvironmentName     string                   `json:"environment_name,omitempty"`
	EnvironmentVersion  int64                    `json:"environment_version,omitempty"`
	RootBaseImage       string                   `json:"root_base_image,omitempty"`
	RootBaseDigest      string                   `json:"root_base_digest,omitempty"`
	RootRegistryID      int64                    `json:"root_registry_id,omitempty"`
	RootRegistryVersion int64                    `json:"root_registry_version,omitempty"`
	BaseRegistryID      int64                    `json:"base_registry_id,omitempty"`
	BaseRegistryVersion int64                    `json:"base_registry_version,omitempty"`
	BaseRegistryName    string                   `json:"base_registry_name,omitempty"`
	BaseJobID           int64                    `json:"base_job_id,omitempty"`
	BaseCandidates      []BuildBaseline          `json:"base_candidates,omitempty"`
	TargetPath          string                   `json:"target_path,omitempty"`
	Artifact            *BuildArtifact           `json:"artifact,omitempty"`
	Dockerfile          string                   `json:"dockerfile,omitempty"`
	PreviewToken        string                   `json:"preview_token,omitempty"`
}

type ERPAppCreate struct {
	ProjectID        int64  `json:"project_id"`
	Name             string `json:"name"`
	Repository       string `json:"repository,omitempty"`
	Description      string `json:"description,omitempty"`
	Platform         string `json:"platform,omitempty"`
	DefaultMode      string `json:"default_mode,omitempty"`
	InitialTag       string `json:"initial_tag,omitempty"`
	TagRegex         string `json:"tag_regex,omitempty"`
	TagTemplate      string `json:"tag_template,omitempty"`
	VersionIncrement string `json:"version_increment,omitempty"`
	LatestStrategy   string `json:"latest_strategy,omitempty"`
	MaxLayers        *int64 `json:"max_layers,omitempty"`
}

type BuildApplication struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	ProjectID          int64  `json:"project_id"`
	Repository         string `json:"repository,omitempty"`
	BuildProfile       string `json:"build_profile"`
	BuildConfigVersion string `json:"build_config_version"`
}

type BuildMigrationPreview struct {
	Checksum string               `json:"checksum"`
	Before   BuildMigrationBefore `json:"before"`
	After    BuildMigrationAfter  `json:"after"`
}

// BuildMigrationBefore is the traditional build configuration an application migrates away from.
type BuildMigrationBefore struct {
	BaseImage  string `json:"base_image,omitempty"`
	Platform   string `json:"platform,omitempty"`
	TargetDir  string `json:"target_dir,omitempty"`
	TargetName string `json:"target_name,omitempty"`
	ExtractZip bool   `json:"extract_zip,omitempty"`
	PushLatest bool   `json:"push_latest,omitempty"`
}

// BuildMigrationAfter is the ERP build configuration the application will use.
type BuildMigrationAfter struct {
	BuildProfile    string `json:"build_profile"`
	BaseImageSource string `json:"base_image_source"`
	TargetPath      string `json:"target_path"`
	Platform        string `json:"platform"`
}

type BuildMigrationWrite struct {
	Checksum string `json:"checksum"`
}

type EnqueuedBuild struct {
	ID int64 `json:"id"`
}

type BuildJob struct {
	CanCancel           *bool           `json:"can_cancel,omitempty"`
	CanReconcile        *bool           `json:"can_reconcile,omitempty"`
	ID                  int64           `json:"id"`
	ProjectID           int64           `json:"project_id"`
	AppID               *int64          `json:"app_id"`
	Status              string          `json:"status"`
	BuildProfile        string          `json:"build_profile"`
	NewTag              *string         `json:"new_tag"`
	Mode                *string         `json:"mode"`
	RequestedMode       *string         `json:"requested_mode"`
	Image               *string         `json:"image"`
	Digest              *string         `json:"digest"`
	Platform            *string         `json:"platform"`
	BaseImage           *string         `json:"base_image"`
	RootBaseImage       *string         `json:"root_base_image"`
	RootBaseDigest      *string         `json:"root_base_digest"`
	EnvironmentID       *int64          `json:"environment_id"`
	EnvironmentName     *string         `json:"environment_name"`
	EnvironmentVersion  *int64          `json:"environment_version"`
	BaseJobID           *int64          `json:"base_job_id"`
	BaseRegistryID      *int64          `json:"base_registry_id"`
	BaseRegistryVersion *int64          `json:"base_registry_version"`
	BaseRegistryName    *string         `json:"base_registry_name"`
	RegistryID          *int64          `json:"registry_id"`
	RegistryVersion     *int64          `json:"registry_version"`
	RegistryName        *string         `json:"registry_name"`
	Files               []BuildArtifact `json:"files"`
	Notes               []string        `json:"notes"`
	Dockerfile          *string         `json:"dockerfile"`
	CancelRequested     bool            `json:"cancel_requested"`
	ProjectName         *string         `json:"project_name,omitempty"`
	AppName             *string         `json:"app_name"`
	Repository          *string         `json:"repository"`
	DestinationRepo     *string         `json:"destination_repo"`
	RequestedTag        *string         `json:"requested_tag"`
	RequestedBaseTag    *string         `json:"requested_base_tag"`
	PrevTag             *string         `json:"prev_tag"`
	BaseTag             *string         `json:"base_tag"`
	Step                *string         `json:"step"`
	Operator            *string         `json:"operator"`
	Remark              *string         `json:"remark"`
	Error               *string         `json:"error"`
	CreatedBy           *int64          `json:"created_by"`
	CreatedAt           string          `json:"created_at"`
	StartedAt           *string         `json:"started_at"`
	FinishedAt          *string         `json:"finished_at"`
}

func erpBuildContracts() []any {
	return []any{EnvironmentUpdate{}, BuildEnvironment{}, ERPBaseConnection{}, ERPBaseConnections{}, BuildRegistryConnection{}, BuildArtifact{}, BuildBaseline{}, BuildVersions{}, BuildVersionCatalog{}, BuildOrganizationProbe{}, BuildPlan{}, ERPAppCreate{}, BuildApplication{}, BuildMigrationPreview{}, BuildMigrationBefore{}, BuildMigrationAfter{}, BuildMigrationWrite{}, EnqueuedBuild{}, BuildJob{}}
}
