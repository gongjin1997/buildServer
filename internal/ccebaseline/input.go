package ccebaseline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

type object = map[string]any

type snapshot struct {
	Format      string `json:"format"`
	CollectedAt string `json:"collected_at"`
	Cluster     struct {
		Name  string   `json:"name"`
		Tiers []string `json:"tiers"`
	} `json:"cluster"`
	Namespaces []namespace       `json:"namespaces"`
	Warnings   []json.RawMessage `json:"warnings"`
}

type namespace struct {
	Name       string            `json:"name"`
	Workloads  []workload        `json:"workloads"`
	ConfigMaps []configMap       `json:"configmaps"`
	Secrets    []secret          `json:"secrets"`
	Services   []service         `json:"services"`
	Ingresses  []ingress         `json:"ingresses"`
	HPAs       []hpa             `json:"hpas"`
	Warnings   []json.RawMessage `json:"warnings"`
}

type workload struct {
	Name             string            `json:"name"`
	Kind             string            `json:"kind"`
	UID              string            `json:"uid"`
	Replicas         any               `json:"replicas"`
	Labels           map[string]string `json:"labels"`
	Containers       []container       `json:"containers"`
	Volumes          []object          `json:"volumes"`
	ImagePullSecrets []string          `json:"imagePullSecrets"`
	AntiAffinity     *bool             `json:"has_anti_affinity"`
	TopologySpread   *bool             `json:"has_topology_spread"`
	AntiAffinityMode string            `json:"anti_affinity_mode"`
	TopologyMode     string            `json:"topology_spread_mode"`
	NodeSelector     map[string]string `json:"nodeSelector"`
}

type container struct {
	Name            string      `json:"name"`
	Image           string      `json:"image"`
	Organization    string      `json:"organization"`
	Repository      string      `json:"repository"`
	ImagePullPolicy string      `json:"imagePullPolicy"`
	Env             []env       `json:"env"`
	EnvFrom         []reference `json:"envFrom"`
	Ports           []object    `json:"ports"`
	Resources       object      `json:"resources"`
	VolumeMounts    []object    `json:"volumeMounts"`
	LivenessProbe   object      `json:"livenessProbe"`
	ReadinessProbe  object      `json:"readinessProbe"`
	StartupProbe    object      `json:"startupProbe"`
	SecurityContext object      `json:"securityContext"`
}

type env struct {
	Name          string  `json:"name"`
	Value         *string `json:"value"`
	ValueFrom     object  `json:"value_from"`
	KubeValueFrom object  `json:"valueFrom"`
	Redacted      bool    `json:"redacted"`
}

type reference struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
}

type configMap struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Keys      []string          `json:"keys"`
	Data      map[string]string `json:"data"`
	KeyCount  *int              `json:"key_count"`
	Truncated bool              `json:"truncated"`
}

// 故意不声明 data/stringData，Secret 仅解码元数据中的 keys。
type secret struct {
	Name      string   `json:"name"`
	Namespace string   `json:"namespace"`
	Type      string   `json:"type"`
	Keys      []string `json:"keys"`
	KeyCount  *int     `json:"key_count"`
}

type service struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Type      string            `json:"type"`
	Selector  map[string]string `json:"selector"`
	Ports     []object          `json:"ports"`
}

type ingress struct {
	Name             string   `json:"name"`
	Namespace        string   `json:"namespace"`
	IngressClassName string   `json:"ingressClassName"`
	ELB              object   `json:"elb"`
	Rules            []object `json:"rules"`
	TLS              []object `json:"tls"`
}

type hpa struct {
	Name           string `json:"name"`
	Namespace      string `json:"namespace"`
	ScaleTargetRef struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"scaleTargetRef"`
	MinReplicas any      `json:"minReplicas"`
	MaxReplicas any      `json:"maxReplicas"`
	Metrics     []object `json:"metrics"`
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,252}$`)

// 先限量扫描，拒绝重复 JSON 键和过深结构，避免解码器静默取最后一个值。
func decode(raw []byte) (*snapshot, error) {
	if len(raw) == 0 || len(raw) > MaxInputBytes || !utf8.Valid(raw) {
		return nil, fmt.Errorf("快照必须为有效 UTF-8 JSON，且不超过 %d 字节", MaxInputBytes)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	objects := 0
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return fmt.Errorf("JSON 嵌套超过限制")
		}
		t, err := d.Token()
		if err != nil {
			return fmt.Errorf("快照 JSON 无效")
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		if delim == '{' {
			objects++
			if objects > MaxObjects {
				return fmt.Errorf("快照对象数量超过 %d", MaxObjects)
			}
			seen := map[string]bool{}
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return fmt.Errorf("快照 JSON 无效")
				}
				s, ok := k.(string)
				if !ok || seen[s] {
					return fmt.Errorf("快照含重复 JSON 键")
				}
				seen[s] = true
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		} else if delim == '[' {
			for d.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		} else {
			return fmt.Errorf("快照 JSON 无效")
		}
		_, err = d.Token()
		if err != nil {
			return fmt.Errorf("快照 JSON 无效")
		}
		return nil
	}
	if err := walk(0); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("快照含多余 JSON 内容")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var s snapshot
	if err := d.Decode(&s); err != nil {
		return nil, fmt.Errorf("快照结构或字段类型无效")
	}
	if s.Format != "swr-cce-snapshot-v1" {
		return nil, fmt.Errorf("仅支持 swr-cce-snapshot-v1")
	}
	if len(s.Cluster.Tiers) != 1 || (s.Cluster.Tiers[0] != "dev" && s.Cluster.Tiers[0] != "test" && s.Cluster.Tiers[0] != "prod") {
		return nil, fmt.Errorf("cluster.tiers 必须恰好包含一个 dev、test 或 prod")
	}
	if s.Namespaces == nil {
		return nil, fmt.Errorf("缺少 namespaces 数组")
	}
	seenNS := map[string]bool{}
	units := 0
	for _, ns := range s.Namespaces {
		if !identifier.MatchString(ns.Name) || seenNS[ns.Name] {
			return nil, fmt.Errorf("命名空间名称无效或重复")
		}
		seenNS[ns.Name] = true
		seen := map[string]bool{}
		check := func(kind, name, explicitNS string) error {
			if !identifier.MatchString(name) || (explicitNS != "" && explicitNS != ns.Name) {
				return fmt.Errorf("%s 内对象名称或命名空间无效", ns.Name)
			}
			k := kind + "/" + name
			if seen[k] {
				return fmt.Errorf("%s 内存在重复 %s", ns.Name, k)
			}
			seen[k] = true
			return nil
		}
		for _, w := range ns.Workloads {
			if !identifier.MatchString(w.Kind) {
				return nil, fmt.Errorf("工作负载 kind 无效")
			}
			if err := check(w.Kind, w.Name, ""); err != nil {
				return nil, err
			}
			cs := map[string]bool{}
			for _, c := range w.Containers {
				if !identifier.MatchString(c.Name) || cs[c.Name] {
					return nil, fmt.Errorf("%s/%s/%s 内 unit 重复或容器名无效", ns.Name, w.Kind, w.Name)
				}
				cs[c.Name] = true
				units++
				if units > MaxUnits {
					return nil, fmt.Errorf("DU 数量超过 %d", MaxUnits)
				}
				for _, r := range c.EnvFrom {
					if !identifier.MatchString(r.Name) || (r.Kind != "ConfigMap" && r.Kind != "Secret") || !validKey(r.Prefix+"X") {
						return nil, fmt.Errorf("envFrom 引用无效")
					}
				}
			}
		}
		for _, cm := range ns.ConfigMaps {
			if err := check("ConfigMap", cm.Name, cm.Namespace); err != nil {
				return nil, err
			}
		}
		for _, sec := range ns.Secrets {
			if err := check("Secret", sec.Name, sec.Namespace); err != nil {
				return nil, err
			}
		}
		for _, svc := range ns.Services {
			if err := check("Service", svc.Name, svc.Namespace); err != nil {
				return nil, err
			}
		}
		for _, ing := range ns.Ingresses {
			if err := check("Ingress", ing.Name, ing.Namespace); err != nil {
				return nil, err
			}
		}
		for _, h := range ns.HPAs {
			if err := check("HorizontalPodAutoscaler", h.Name, h.Namespace); err != nil {
				return nil, err
			}
		}
	}
	return &s, nil
}

func validKey(s string) bool { return s != "" && len(s) <= 512 && !strings.ContainsAny(s, "\r\n\x00") }
func obj(v any) object       { m, _ := v.(map[string]any); return m }
func str(v any) string       { s, _ := v.(string); return s }
func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	default:
		return "", false
	}
}
func keys[V any](m map[string]V) []string {
	a := make([]string, 0, len(m))
	for k := range m {
		a = append(a, k)
	}
	sort.Strings(a)
	return a
}
func unique(a []string) []string {
	m := map[string]bool{}
	for _, s := range a {
		if s != "" {
			m[s] = true
		}
	}
	return keys(m)
}
func source(ns, kind, name string) string { return ns + "/" + kind + "/" + name }
