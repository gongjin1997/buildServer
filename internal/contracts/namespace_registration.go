package contracts

type NamespaceCandidate struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	NamespaceID int64  `json:"namespace_id,omitempty"`
	Phase       string `json:"phase,omitempty"`
}

type EnvironmentNamespaceCandidates struct {
	ClusterID      int64                `json:"cluster_id"`
	Items          []NamespaceCandidate `json:"items"`
	DiscoveryError string               `json:"discovery_error,omitempty"`
}

type EnvironmentNamespaceRegistrationWrite struct {
	ClusterID int64  `json:"cluster_id"`
	Name      string `json:"name"`
	Mode      string `json:"mode"`
}

type EnvironmentNamespaceRegistration struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	EnvironmentID int64  `json:"environment_id"`
	ClusterID     int64  `json:"cluster_id"`
	Tier          string `json:"tier"`
}

type NamespaceBindingTarget struct {
	Name        string `json:"name"`
	NamespaceID int64  `json:"namespace_id,omitempty"`
}

type EnvironmentNamespaceBatch struct {
	ClusterID int64                    `json:"cluster_id"`
	Items     []NamespaceBindingTarget `json:"items"`
}

type EnvironmentNamespaceBatchResult struct {
	Associated int `json:"associated"`
}
