package contracts

type RecycleTarget struct {
	Type string `json:"type"`
	ID   int64  `json:"id"`
}

type RecycleRequest struct {
	Target       RecycleTarget   `json:"target"`
	Selected     []RecycleTarget `json:"selected,omitempty"`
	PreviewToken string          `json:"preview_token,omitempty"`
}

type RecycleObject struct {
	RecycleTarget
	Name      string `json:"name"`
	ScopeType string `json:"scope_type"`
	ScopeID   int64  `json:"scope_id"`
}

type RecycleCandidate struct {
	Object   RecycleObject   `json:"object"`
	Required bool            `json:"required"`
	Parents  []RecycleTarget `json:"parents"`
}

type RecycleBlocker struct {
	Target  RecycleTarget `json:"target"`
	Message string        `json:"message"`
}

type RecyclePreview struct {
	Target     RecycleObject      `json:"target"`
	Candidates []RecycleCandidate `json:"candidates"`
	Blockers   []RecycleBlocker   `json:"blockers"`
	CanApply   bool               `json:"can_apply"`
	Token      string             `json:"token"`
}

type RecycleTypeCount struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

type RecycleRecord struct {
	RecycleObject
	BatchID     int64  `json:"batch_id"`
	DeletedAt   string `json:"deleted_at"`
	DeletedBy   string `json:"deleted_by"`
	CanRestore  bool   `json:"can_restore"`
	RestoreHint string `json:"restore_hint,omitempty"`
	// Set by the batch view: objects the current account may see in this batch, and their kinds besides the root.
	BatchSize  int                `json:"batch_size,omitempty"`
	BatchTypes []RecycleTypeCount `json:"batch_types,omitempty"`
}

type RecyclePage struct {
	Items []RecycleRecord `json:"items"`
	Total int             `json:"total"`
}

type RecycleResult struct {
	BatchID int64           `json:"batch_id"`
	Items   []RecycleTarget `json:"items"`
}

type RestoreRequest struct {
	BatchID      int64           `json:"batch_id"`
	Items        []RecycleTarget `json:"items"`
	PreviewToken string          `json:"preview_token,omitempty"`
}

type RestoreTargetCheck struct {
	Target  RecycleTarget `json:"target"`
	State   string        `json:"state"`
	Message string        `json:"message"`
}

type RestorePreview struct {
	Items        []RecycleObject      `json:"items"`
	Blockers     []RecycleBlocker     `json:"blockers"`
	OnlineChecks []RestoreTargetCheck `json:"online_checks"`
	CanApply     bool                 `json:"can_apply"`
	Token        string               `json:"token"`
}
