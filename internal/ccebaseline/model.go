// Package ccebaseline 将离线 CCE 快照转换为待审阅的 XAC 铺底计划。
// 本包不读取文件、环境变量、数据库或网络；输入及映射完全由调用方提供。
package ccebaseline

// Options 中仓库别名的值是应用规范名；键可为 repository、org/repository
// 或 registry/org/repository。映射冲突会报错，不进行客户专属拼写纠正。
type Options struct {
	RepositoryAliases map[string]string `json:"repository_aliases"`
	ProjectNames      map[string]string `json:"project_names"`
}

// Plan 的数组永不为 null。SourceDigest 是原始输入的 SHA-256 小写十六进制。
// 共享字段仅为 default 候选，模型没有 locked 语义；调用方不得自动锁定。
type Plan struct {
	SourceDigest string         `json:"source_digest"`
	CollectedAt  string         `json:"collected_at"`
	Tier         string         `json:"tier"`
	ClusterName  string         `json:"cluster_name"`
	Namespaces   []string       `json:"namespaces"`
	Projects     []Project      `json:"projects"`
	Applications []Application  `json:"applications"`
	Fields       []Field        `json:"fields"`
	Resources    []Resource     `json:"resources"`
	Units        []Unit         `json:"units"`
	Warnings     []string       `json:"warnings"`
	Counts       map[string]int `json:"counts"`
	// Extended diagnostics & structured seed artifacts (excluded from Plan's fixed 12-key JSON schema).
	HealthIssues          []HealthIssue                `json:"-"`
	DiscoveredMiddleware  []MiddlewareCandidate        `json:"-"`
	CustomPropertyFiles   map[string]map[string]string `json:"-"`
	SuggestedRegistryOrgs map[string][]string          `json:"-"`
}

type HealthIssue struct {
	Severity   string `json:"severity"`
	Code       string `json:"code"`
	Target     string `json:"target"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion"`
}

type MiddlewareCandidate struct {
	Key        string         `json:"key"`
	Type       string         `json:"type"`
	Name       string         `json:"name"`
	Endpoint   string         `json:"endpoint"`
	Source     string         `json:"source"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

type Project struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type Application struct {
	Key          string `json:"key"`
	ProjectKey   string `json:"project_key"`
	Name         string `json:"name"`
	DisplayName  string `json:"display_name"`
	Organization string `json:"organization"`
	Repository   string `json:"repository"`
}

// Field.Key 是原始配置键或部署参数路径，并非全局唯一 ID。
// 唯一定位需使用 category/scope/project_key/app_key/unit/key/source。
// Unit 是 Unit.Key；Namespace 在跨命名空间提升后为空。
// Source 用换行连接排序去重后的来源；冲突来源仍作为独立 unit 字段保留。
// Value=null 表示未取得可安全使用的值，空字符串则是已知空值。
// Pending=true 的条目必须人工确认，调用方不得自动启用。
type Field struct {
	Key        string  `json:"key"`
	Category   string  `json:"category"`
	Kind       string  `json:"kind"`
	Scope      string  `json:"scope"`
	ProjectKey string  `json:"project_key"`
	AppKey     string  `json:"app_key"`
	Namespace  string  `json:"namespace"`
	Unit       string  `json:"unit"`
	Source     string  `json:"source"`
	Reason     string  `json:"reason"`
	Value      *string `json:"value"`
	Secret     bool    `json:"secret"`
	Pending    bool    `json:"pending"`
}

type Resource struct {
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Attributes map[string]any `json:"attributes"`
}

type Unit struct {
	Key             string         `json:"key"`
	Name            string         `json:"name"`
	Namespace       string         `json:"namespace"`
	AppKey          string         `json:"app_key"`
	ProjectKey      string         `json:"project_key"`
	Kind            string         `json:"kind"`
	UID             string         `json:"uid"`
	Image           string         `json:"image"`
	Container       string         `json:"container"`
	Observed        map[string]any `json:"observed"`
	SecretRefs      []string       `json:"secret_refs"`
	CertificateRefs []string       `json:"certificate_refs"`
}

const (
	ScopeEnvironment   = "environment"
	ScopeApplication   = "application"
	ScopeUnit          = "unit"
	CategoryRuntime    = "runtime"
	CategoryDeployment = "deployment"
	KindEnv            = "env"
	KindSecretEnv      = "secret_env"
	KindParameter      = "parameter"

	MaxInputBytes = 16 << 20
	MaxObjects    = 100000
	MaxUnits      = 10000
	MaxFields     = 200000
)
