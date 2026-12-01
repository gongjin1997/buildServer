package contracts

type RegistryWrite struct {
	AK                    string   `json:"ak,omitempty"`
	SK                    string   `json:"sk,omitempty"`
	Project               string   `json:"project,omitempty"`
	PullAK                string   `json:"pull_ak,omitempty"`
	PullSK                string   `json:"pull_sk,omitempty"`
	PullProject           string   `json:"pull_project,omitempty"`
	Timeout               *float64 `json:"timeout,omitempty"`
	Name                  string   `json:"name,omitempty"`
	Tiers                 []string `json:"tiers,omitempty"`
	Enabled               *bool    `json:"enabled,omitempty"`
	BaseVersion           *int64   `json:"base_version,omitempty"`
	Server                string   `json:"server,omitempty"`
	Organization          string   `json:"organization,omitempty"`
	Username              string   `json:"username,omitempty"`
	Password              string   `json:"password,omitempty"`
	PullUsername          string   `json:"pull_username,omitempty"`
	PullPassword          string   `json:"pull_password,omitempty"`
	Insecure              *bool    `json:"insecure,omitempty"`
	InsecureSkipTLSVerify *bool    `json:"insecure_skip_tls_verify,omitempty"`
	CAPEM                 *string  `json:"ca_pem,omitempty"`
	AuthServer            *string  `json:"auth_server,omitempty"`
}
type RegistryTestResult struct {
	OK            bool   `json:"ok"`
	Status        string `json:"status"`
	Message       string `json:"message"`
	Authenticated bool   `json:"authenticated"`
}
type ClusterWrite struct {
	Name                  string   `json:"name,omitempty"`
	Tiers                 []string `json:"tiers,omitempty"`
	Enabled               *bool    `json:"enabled,omitempty"`
	BaseVersion           *int64   `json:"base_version,omitempty"`
	Kubeconfig            string   `json:"kubeconfig,omitempty"`
	Provider              string   `json:"provider,omitempty"`
	AccessMode            string   `json:"access_mode,omitempty"`
	CCEEndpoint           string   `json:"cce_endpoint,omitempty"`
	CCERegion             string   `json:"cce_region,omitempty"`
	CCEProjectID          string   `json:"cce_project_id,omitempty"`
	CCEDomainID           string   `json:"cce_domain_id,omitempty"`
	CCEAuthAlgorithm      string   `json:"cce_auth_algorithm,omitempty"`
	CCEClusterID          string   `json:"cce_cluster_id,omitempty"`
	CCEAK                 string   `json:"cce_ak,omitempty"`
	CCESK                 string   `json:"cce_sk,omitempty"`
	CCEEndpointCA         *string  `json:"cce_endpoint_ca,omitempty"`
	CertDurationDays      *int     `json:"cert_duration_days,omitempty"`
	InsecureSkipTLSVerify *bool    `json:"insecure_skip_tls_verify,omitempty"`
}
type CCEDiscoverWrite struct {
	ConnectionID          *int64  `json:"connection_id,omitempty"`
	BaseVersion           *int64  `json:"base_version,omitempty"`
	CCEEndpoint           string  `json:"cce_endpoint,omitempty"`
	CCERegion             string  `json:"cce_region,omitempty"`
	CCEProjectID          string  `json:"cce_project_id,omitempty"`
	CCEDomainID           string  `json:"cce_domain_id,omitempty"`
	CCEAuthAlgorithm      string  `json:"cce_auth_algorithm,omitempty"`
	CCEAK                 string  `json:"cce_ak,omitempty"`
	CCESK                 string  `json:"cce_sk,omitempty"`
	CCEEndpointCA         *string `json:"cce_endpoint_ca,omitempty"`
	InsecureSkipTLSVerify *bool   `json:"insecure_skip_tls_verify,omitempty"`
}
type CCECluster struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Phase   string `json:"phase,omitempty"`
}
type CCEDiscovery struct {
	Items []CCECluster `json:"items"`
}
type ClusterTestWrite struct {
	Namespace string `json:"namespace,omitempty"`
}
type ClusterCapability struct {
	Resource string `json:"resource"`
	Verb     string `json:"verb"`
	Status   string `json:"status"`
	Message  string `json:"message,omitempty"`
}
type ClusterCheck struct {
	Stage        string              `json:"stage"`
	Status       string              `json:"status"`
	Message      string              `json:"message"`
	Capabilities []ClusterCapability `json:"capabilities,omitempty"`
}
type ClusterTestResult struct {
	OK      bool           `json:"ok"`
	Status  string         `json:"status"`
	Message string         `json:"message"`
	Checks  []ClusterCheck `json:"checks,omitempty"`
}
type Connection struct {
	CanManage             *bool    `json:"can_manage,omitempty"`
	Endpoint              string   `json:"endpoint,omitempty"`
	PresetKey             string   `json:"preset_key,omitempty"`
	Timeout               float64  `json:"timeout,omitempty"`
	ID                    int64    `json:"id"`
	Name                  string   `json:"name"`
	Tiers                 []string `json:"tiers"`
	Enabled               bool     `json:"enabled"`
	Version               int64    `json:"version"`
	Status                string   `json:"status"`
	Server                *string  `json:"server"`
	LastTestAt            *string  `json:"last_test_at"`
	LastTestMessage       string   `json:"last_test_message"`
	Organization          string   `json:"organization,omitempty"`
	Username              string   `json:"username,omitempty"`
	PasswordSet           bool     `json:"password_set,omitempty"`
	PullUsername          string   `json:"pull_username,omitempty"`
	PullPasswordSet       bool     `json:"pull_password_set,omitempty"`
	Insecure              bool     `json:"insecure,omitempty"`
	InsecureSkipTLSVerify *bool    `json:"insecure_skip_tls_verify,omitempty"`
	CAPEMSet              bool     `json:"ca_pem_set,omitempty"`
	AuthServer            string   `json:"auth_server,omitempty"`
	UsernameMasked        bool     `json:"username_masked,omitempty"`
	PullUsernameMasked    bool     `json:"pull_username_masked,omitempty"`
	AuthType              *string  `json:"auth_type,omitempty"`
	Provider              string   `json:"provider,omitempty"`
	AccessMode            string   `json:"access_mode,omitempty"`
	CCEEndpoint           *string  `json:"cce_endpoint,omitempty"`
	CCERegion             string   `json:"cce_region,omitempty"`
	CCEProjectID          *string  `json:"cce_project_id,omitempty"`
	CCEDomainID           string   `json:"cce_domain_id,omitempty"`
	CCEAuthAlgorithm      string   `json:"cce_auth_algorithm,omitempty"`
	CCEClusterID          *string  `json:"cce_cluster_id,omitempty"`
	CCEClusterName        *string  `json:"cce_cluster_name,omitempty"`
	CCEEndpointCASet      bool     `json:"cce_endpoint_ca_set,omitempty"`
	CCECredentialsSet     bool     `json:"cce_credentials_set,omitempty"`
	CertDurationDays      *int     `json:"cert_duration_days,omitempty"`
	CredentialExpiresAt   *string  `json:"credential_expires_at,omitempty"`
}
type ConnectionPage struct {
	Items []Connection `json:"items"`
	Total int64        `json:"total"`
}
type BuildTarget struct {
	RootConnection  *BuildRegistryConnection `json:"root_connection,omitempty"`
	RootError       string                   `json:"root_error,omitempty"`
	Endpoint        string                   `json:"endpoint,omitempty"`
	CurrentVersion  *int64                   `json:"current_version,omitempty"`
	CurrentEndpoint string                   `json:"current_endpoint,omitempty"`
	Timeout         *float64                 `json:"timeout,omitempty"`
	ID              int64                    `json:"id"`
	Name            string                   `json:"name"`
	Server          string                   `json:"server,omitempty"`
	Organization    string                   `json:"organization"`
	Version         int64                    `json:"version"`
	Tiers           []string                 `json:"tiers,omitempty"`
	Default         bool                     `json:"default,omitempty"`
}
type BuildTargets struct {
	Items        []BuildTarget      `json:"items"`
	Environments []BuildEnvironment `json:"environments,omitempty"`
	Environment  *BuildEnvironment  `json:"environment,omitempty"`
}
type ReleaseTarget struct {
	ReleasePlan
	SourceImage     string           `json:"source_image"`
	TargetImage     string           `json:"target_image"`
	Digest          string           `json:"digest"`
	RegistryID      *int64           `json:"registry_id,omitempty"`
	RegistryVersion *int64           `json:"registry_version,omitempty"`
	ClusterID       int64            `json:"cluster_id,omitempty"`
	Namespace       string           `json:"namespace"`
	Ready           bool             `json:"ready"`
	PreviewToken    string           `json:"preview_token,omitempty"`
	Validated       bool             `json:"validated,omitempty"`
	ConfigArtifact  map[string]any   `json:"config_artifact,omitempty"`
	MissingFields   []map[string]any `json:"missing_fields,omitempty"`
	Message         string           `json:"message,omitempty"`
	// MessageCode 为 message 对应的错误码，如 IMAGE_NOT_IN_TARGET、REGISTRY_ORGANIZATION_DENIED。
	MessageCode string `json:"message_code,omitempty"`
	// RegistryName 为目标环境仓库连接名称。
	RegistryName string `json:"registry_name,omitempty"`
	// TargetLocation 为本次预检采用的发布位置键，提交发布时原样回传 location。
	TargetLocation string `json:"target_location,omitempty"`
	// RecommendedLocation 为已授权且已存在本摘要的推荐位置。
	RecommendedLocation string `json:"recommended_location,omitempty"`
	// Candidates 为同一目标仓库下的候选发布位置及其授权、策略与镜像存在状态。
	Candidates []ReleaseLocation `json:"candidates,omitempty"`
}

// ReleaseLocation 描述目标环境仓库中的一个可发布位置（组织/仓库路径）。
type ReleaseLocation struct {
	Location      string `json:"location"`
	Label         string `json:"label"`
	Organization  string `json:"organization"`
	Repository    string `json:"repository"`
	Image         string `json:"image"`
	GrantOK       bool   `json:"grant_ok"`
	PolicyOK      bool   `json:"policy_ok"`
	DigestPresent *bool  `json:"digest_present,omitempty"`
}
type BuildSelection struct {
	RegistryID      *int64         `json:"registry_id,omitempty"`
	RegistryVersion *int64         `json:"registry_version,omitempty"`
	Organization    string         `json:"organization,omitempty"`
	Mode            string         `json:"mode,omitempty"`
	Tag             string         `json:"tag,omitempty"`
	BaseTag         string         `json:"base_tag,omitempty"`
	EnvironmentID   *int64         `json:"environment_id,omitempty"`
	Artifact        *BuildArtifact `json:"artifact,omitempty"`
}
