package contracts

type AccountPasswordStatus struct {
	InitialPasswordSet    bool `json:"initial_password_set"`
	InitialPasswordUsable bool `json:"initial_password_usable"`
	PasswordMinLength     int  `json:"password_min_length"`
}

type AccountImportRow struct {
	Row         int      `json:"row"`
	Username    string   `json:"username"`
	DisplayName string   `json:"display_name"`
	Email       string   `json:"email"`
	Enabled     bool     `json:"enabled"`
	Errors      []string `json:"errors"`
}

type AccountImportPreview struct {
	Rows            []AccountImportRow    `json:"rows"`
	DefaultPassword AccountPasswordStatus `json:"default_password"`
	CanApply        bool                  `json:"can_apply"`
	Token           string                `json:"token"`
}

type ImportedAccount struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Enabled     bool   `json:"enabled"`
}

type AccountImportResult struct {
	ImportID int64             `json:"import_id"`
	Created  int               `json:"created"`
	Accounts []ImportedAccount `json:"accounts"`
}

type AccountCreate struct {
	Username      string `json:"username"`
	DisplayName   string `json:"display_name,omitempty"`
	Email         string `json:"email,omitempty"`
	Enabled       bool   `json:"enabled,omitempty"`
	PlatformAdmin bool   `json:"platform_admin,omitempty"`
	Password      string `json:"password,omitempty"`
}

type AccountRecord struct {
	ID                 int64  `json:"id"`
	Username           string `json:"username"`
	DisplayName        string `json:"display_name"`
	Email              string `json:"email"`
	Enabled            bool   `json:"enabled"`
	MustChangePassword bool   `json:"must_change_password"`
}

type LiveSecuritySettingsUpdate struct {
	PasswordMinLength    int    `json:"password_min_length,omitempty"`
	SessionHours         int    `json:"session_hours,omitempty"`
	RememberHours        int    `json:"remember_hours,omitempty"`
	InitialPasswordHours int    `json:"initial_password_hours,omitempty"`
	MaxLoginFailures     int    `json:"max_login_failures,omitempty"`
	LockMinutes          int    `json:"lock_minutes,omitempty"`
	InitialPassword      string `json:"initial_password,omitempty"`
}

type LiveSecuritySettingsView struct {
	PasswordMinLength     int  `json:"password_min_length"`
	SessionHours          int  `json:"session_hours"`
	RememberHours         int  `json:"remember_hours"`
	InitialPasswordHours  int  `json:"initial_password_hours"`
	MaxLoginFailures      int  `json:"max_login_failures"`
	LockMinutes           int  `json:"lock_minutes"`
	InitialPasswordSet    bool `json:"initial_password_set"`
	InitialPasswordUsable bool `json:"initial_password_usable"`
}

type LiveSettingsView struct {
	Version  int64                    `json:"version"`
	Metadata map[string]any           `json:"metadata"`
	General  map[string]any           `json:"general"`
	Registry map[string]any           `json:"registry"`
	Build    map[string]any           `json:"build"`
	Security LiveSecuritySettingsView `json:"security"`
}

type AccountSummary struct {
	Total           int `json:"total"`
	Enabled         int `json:"enabled"`
	Disabled        int `json:"disabled"`
	PasswordPending int `json:"password_pending"`
	Admins          int `json:"admins"`
}

type AccountListItem struct {
	ID                 int64    `json:"id"`
	Username           string   `json:"username"`
	DisplayName        string   `json:"display_name"`
	Email              string   `json:"email"`
	Enabled            bool     `json:"enabled"`
	MustChangePassword bool     `json:"must_change_password"`
	PlatformAdmin      bool     `json:"platform_admin"`
	CreatedAt          string   `json:"created_at"`
	UpdatedAt          string   `json:"updated_at"`
	LastLoginAt        *string  `json:"last_login_at"`
	PasswordChangedAt  *string  `json:"password_changed_at"`
	SessionCount       int      `json:"session_count"`
	GrantCount         int      `json:"grant_count"`
	Roles              []string `json:"roles"`
}

type AccountPage struct {
	Items   []AccountListItem `json:"items"`
	Total   int               `json:"total"`
	Summary AccountSummary    `json:"summary"`
}

type AccountPasswordReset struct {
	Mode     string `json:"mode,omitempty"`
	Password string `json:"password,omitempty"`
}

type AccountPasswordResetResult struct {
	Mode     string `json:"mode"`
	Password string `json:"password,omitempty"`
}

// AccessGrant explains one active grant to the account that holds it: the role, where it applies and what it allows.
type AccessGrant struct {
	ID              int64    `json:"id"`
	Role            string   `json:"role"`
	RoleName        string   `json:"role_name"`
	ScopeType       string   `json:"scope_type"`
	ScopeID         int64    `json:"scope_id"`
	ScopeName       string   `json:"scope_name"`
	ClusterName     string   `json:"cluster_name,omitempty"`
	EnvironmentName string   `json:"environment_name,omitempty"`
	NamespaceCount  int      `json:"namespace_count"`
	Production      bool     `json:"production"`
	ProductionOnly  bool     `json:"production_only"`
	ExpiresAt       *string  `json:"expires_at"`
	Expiring        bool     `json:"expiring"`
	Effective       bool     `json:"effective"`
	Reason          string   `json:"reason,omitempty"`
	Capabilities    []string `json:"capabilities"`
	// ProductionBlocked lists capabilities that a production target also requires a production grant for.
	ProductionBlocked []string `json:"production_blocked"`
	// LimitsText says which namespaces, applications or projects a limited grant covers.
	LimitsText string `json:"limits_text,omitempty"`
}

// AccessSummary lists an account's active grants. A platform administrator holds every permission.
type AccessSummary struct {
	Enabled       bool          `json:"enabled"`
	PlatformAdmin bool          `json:"platform_admin"`
	Grants        []AccessGrant `json:"grants"`
}

// BindingWrite grants roles to one or more accounts. It names either one role (role, scope_type, scope_id or scope_ids,
// limits) or several roles in grants; accounts, expiry and note are shared by all of them.
type BindingWrite struct {
	SubjectID  int64   `json:"subject_id,omitempty"`
	SubjectIDs []int64 `json:"subject_ids,omitempty"`
	Role       string  `json:"role,omitempty"`
	ScopeType  string  `json:"scope_type,omitempty"`
	ScopeID    int64   `json:"scope_id,omitempty"`
	ScopeIDs   []int64 `json:"scope_ids,omitempty"`
	// Grants gives several roles at once, each on its own scope type, targets and limits.
	Grants    []BindingGrant `json:"grants,omitempty"`
	ExpiresAt string         `json:"expires_at,omitempty"`
	Note      string         `json:"note,omitempty"`
	Preview   bool           `json:"preview,omitempty"`
	// Limits narrows an environment or namespace grant: some namespaces of the environment, and for releasing,
	// rolling back, operating and approving, some applications or projects.
	Limits *GrantLimits `json:"limits,omitempty"`
}

// BindingGrant is one role of a multi-role grant: the role and where it applies.
type BindingGrant struct {
	Role      string       `json:"role"`
	ScopeType string       `json:"scope_type"`
	ScopeID   int64        `json:"scope_id,omitempty"`
	ScopeIDs  []int64      `json:"scope_ids,omitempty"`
	Limits    *GrantLimits `json:"limits,omitempty"`
}

type GrantLimits struct {
	NamespaceIDs []int64 `json:"namespace_ids,omitempty"`
	ProjectIDs   []int64 `json:"project_ids,omitempty"`
	AppIDs       []int64 `json:"app_ids,omitempty"`
}

// BindingSkipped is an account, role and target combination the account already holds.
type BindingSkipped struct {
	SubjectID int64  `json:"subject_id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	RoleName  string `json:"role_name"`
	ScopeType string `json:"scope_type"`
	ScopeID   int64  `json:"scope_id"`
	ScopeName string `json:"scope_name"`
}

type BindingCreated struct {
	ID      int64            `json:"id"`
	IDs     []int64          `json:"ids"`
	Created int              `json:"created"`
	Skipped []BindingSkipped `json:"skipped"`
	Preview bool             `json:"preview,omitempty"`
}

// BindingBatch renews or revokes grants. Renewal takes either days or expires_at.
type BindingBatch struct {
	Action    string  `json:"action"`
	IDs       []int64 `json:"ids"`
	Days      int     `json:"days,omitempty"`
	ExpiresAt *string `json:"expires_at,omitempty"`
}

type BindingBatchSkipped struct {
	ID     int64  `json:"id"`
	Reason string `json:"reason"`
}

type BindingBatchResult struct {
	Updated int                   `json:"updated"`
	Skipped []BindingBatchSkipped `json:"skipped"`
}

// BindingUpdate edits one grant; omitted fields keep their values. The account cannot change.
type BindingUpdate struct {
	ExpiresAt *string      `json:"expires_at,omitempty"`
	Note      *string      `json:"note,omitempty"`
	Role      *string      `json:"role,omitempty"`
	ScopeType *string      `json:"scope_type,omitempty"`
	ScopeID   *int64       `json:"scope_id,omitempty"`
	Limits    *GrantLimits `json:"limits,omitempty"`
	Preview   bool         `json:"preview,omitempty"`
}

// BindingChange is one edited field of a grant with readable values: the role name, where it applies
// ("项目 · 结算"), the limits text, the expiry (null: long-term) or the note.
type BindingChange struct {
	Field string  `json:"field"`
	From  *string `json:"from"`
	To    *string `json:"to"`
}

// BindingUpdated reports an edit. When the edited grant equals an earlier revoked or expired grant of the account,
// that grant (ID) is active again with the edited values and the edited grant (ReplacedID) is revoked.
type BindingUpdated struct {
	ID         int64           `json:"id"`
	ReplacedID int64           `json:"replaced_id,omitempty"`
	Changes    []BindingChange `json:"changes"`
	Preview    bool            `json:"preview,omitempty"`
}
