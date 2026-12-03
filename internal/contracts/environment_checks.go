package contracts

// EnvironmentCheckItem is one target checked by POST /api/environments/{id}/checks/run: a required requirement of the
// environment (key = requirement key) or one associated namespace (key = "namespace:<id>").
type EnvironmentCheckItem struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Label       string `json:"label"`
	Target      string `json:"target"`
	NamespaceID int64  `json:"namespace_id,omitempty"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

// EnvironmentCheckRun reports one check of everything an environment needs; skipped items exceeded the check budget.
type EnvironmentCheckRun struct {
	Items   []EnvironmentCheckItem `json:"items"`
	Success int                    `json:"success"`
	Failed  int                    `json:"failed"`
	Skipped int                    `json:"skipped"`
}
