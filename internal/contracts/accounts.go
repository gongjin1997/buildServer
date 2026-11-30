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

type BindingWrite struct {
	SubjectID  int64   `json:"subject_id,omitempty"`
	SubjectIDs []int64 `json:"subject_ids,omitempty"`
	Role       string  `json:"role"`
	ScopeType  string  `json:"scope_type"`
	ScopeID    int64   `json:"scope_id"`
	ExpiresAt  string  `json:"expires_at,omitempty"`
	Note       string  `json:"note,omitempty"`
}

type BindingSkipped struct {
	SubjectID int64  `json:"subject_id"`
	Username  string `json:"username"`
}

type BindingCreated struct {
	ID      int64            `json:"id"`
	IDs     []int64          `json:"ids"`
	Created int              `json:"created"`
	Skipped []BindingSkipped `json:"skipped"`
}

type BindingUpdate struct {
	ExpiresAt *string `json:"expires_at,omitempty"`
	Note      *string `json:"note,omitempty"`
}
