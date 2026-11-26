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
	PasswordMinLength int    `json:"password_min_length,omitempty"`
	SessionHours      int    `json:"session_hours,omitempty"`
	InitialPassword   string `json:"initial_password,omitempty"`
}

type LiveSecuritySettingsView struct {
	PasswordMinLength     int  `json:"password_min_length"`
	SessionHours          int  `json:"session_hours"`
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
