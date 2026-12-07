package ccebaseline

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"swr.local/swr-builder/internal/delivery"
)

func ptr[T any](v T) *T { return &v }
func fixture(namespaces ...namespace) snapshot {
	s := snapshot{Format: "swr-cce-snapshot-v1", CollectedAt: "2026-01-02T03:04:05Z", Namespaces: namespaces}
	s.Cluster.Name = "example-cluster"
	s.Cluster.Tiers = []string{"prod"}
	return s
}
func exampleNS(name, repo string, n int) namespace {
	ns := namespace{Name: name, ConfigMaps: []configMap{{Name: repo + "-env", Data: map[string]string{"project": "example-project", "pcloud_app_name": "fallback-project"}}}, Secrets: []secret{}, Services: []service{}, Ingresses: []ingress{}, HPAs: []hpa{}}
	for i := 0; i < n; i++ {
		w := workload{Name: fmt.Sprintf("%s-%d", repo, i), Kind: "Deployment", UID: fmt.Sprintf("example-uid-%s-%d", repo, i), Replicas: json.Number("2"), Labels: map[string]string{"app": repo}, AntiAffinity: ptr(true), TopologySpread: ptr(false), Containers: []container{{Name: "main", Image: "registry.example.org/team/" + repo + ":1", Organization: "team", Repository: repo, ImagePullPolicy: "IfNotPresent", EnvFrom: []reference{{Kind: "ConfigMap", Name: repo + "-env"}}}}}
		ns.Workloads = append(ns.Workloads, w)
	}
	return ns
}
func rawFixture(t testing.TB, s any) []byte {
	t.Helper()
	b, e := json.Marshal(s)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func analyzeFixture(t testing.TB, s snapshot) *Plan {
	t.Helper()
	p, e := Analyze(rawFixture(t, s), "", Options{})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func fields(p *Plan, key string) []Field {
	out := []Field{}
	for _, f := range p.Fields {
		if f.Key == key {
			out = append(out, f)
		}
	}
	return out
}
func one(t testing.TB, p *Plan, key string) Field {
	t.Helper()
	fs := fields(p, key)
	if len(fs) != 1 {
		t.Fatalf("%s: 字段数=%d", key, len(fs))
	}
	return fs[0]
}
func setEnv(ns *namespace, wi int, k, v string) {
	c := &ns.Workloads[wi].Containers[0]
	c.Env = append(c.Env, env{Name: k, Value: ptr(v)})
}
func mountFile(ns *namespace, wi int, cmName, file, text string) {
	ns.ConfigMaps = append(ns.ConfigMaps, configMap{Name: cmName, Keys: []string{file}, Data: map[string]string{file: text}})
	w := &ns.Workloads[wi]
	w.Volumes = append(w.Volumes, object{"name": cmName, "type": "ConfigMap", "source": cmName})
	w.Containers[0].VolumeMounts = append(w.Containers[0].VolumeMounts, object{"name": cmName, "mountPath": "/app/config/" + file, "subPath": file})
}

func mountedPackage(ns *namespace, data map[string]string) {
	name := "production-deploy-config"
	ns.ConfigMaps = append(ns.ConfigMaps, configMap{Name: name, Data: data})
	for wi := range ns.Workloads {
		w := &ns.Workloads[wi]
		w.Volumes = append(w.Volumes, object{"name": "shared-files", "type": "ConfigMap", "source": name})
		for ci := range w.Containers {
			w.Containers[ci].VolumeMounts = append(w.Containers[ci].VolumeMounts, object{"name": "shared-files", "mountPath": "/app/config"})
		}
	}
}

func TestScopesAndNamespaceDifferences(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 2)
	beta := exampleNS("zone-a", "beta", 2)
	ns.ConfigMaps = append(ns.ConfigMaps, beta.ConfigMaps...)
	ns.Workloads = append(ns.Workloads, beta.Workloads...)
	other := exampleNS("zone-b", "alpha", 2)
	for ni, n := range []*namespace{&ns, &other} {
		for i := range n.Workloads {
			repo := n.Workloads[i].Containers[0].Repository
			setEnv(n, i, "COMMON", "same")
			setEnv(n, i, "APP_MODE", repo)
			setEnv(n, i, "ZONE", fmt.Sprint(ni))
			setEnv(n, i, "UNIT_VARIANT", fmt.Sprint(i))
		}
	}
	setEnv(&ns, 0, "PARTIAL", "one")
	p := analyzeFixture(t, fixture(ns, other))
	if f := one(t, p, "COMMON"); f.Scope != ScopeEnvironment || f.Value == nil || *f.Value != "same" || f.Namespace != "" || f.AppKey != "" || f.ProjectKey != "" || f.Unit != "" {
		t.Fatalf("环境提升错误: %+v", f)
	}
	for _, f := range fields(p, "APP_MODE") {
		if f.Scope != ScopeUnit || f.AppKey == "" || f.ProjectKey == "" || f.Unit == "" {
			t.Fatalf("单元归属错误: %+v", f)
		}
	}
	if len(fields(p, "APP_MODE")) != len(p.Units) {
		t.Fatal("每个工作负载均应保留该配置")
	}
	for _, f := range fields(p, "ZONE") {
		if f.AppKey == "example-project/alpha" && f.Scope != ScopeUnit {
			t.Fatal("跨命名空间不同值被提升")
		}
		if f.Scope == ScopeEnvironment {
			t.Fatal("命名空间值被全局化")
		}
	}
	if f := one(t, p, "PARTIAL"); f.Scope != ScopeUnit || f.Unit != "zone-a/Deployment/alpha-0/main" {
		t.Fatalf("缺席 DU 被忽略: %+v", f)
	}
	if len(p.Units) != 6 || p.Counts["units"] != 6 || p.Counts["fields"] != len(p.Fields) {
		t.Fatal("counts 不一致")
	}
	for _, f := range p.Fields {
		if f.Scope != ScopeUnit && f.Secret {
			t.Fatal("秘密被提升")
		}
		if !strings.Contains(f.Source, " <- ") {
			t.Fatal("缺少 DU 来源")
		}
	}
}

func TestPropertiesUnicodeEmptyAndExpressions(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	mountedPackage(&ns, map[string]string{"application.properties": "example.empty=\nunicode=\\u4e2d\\u6587\nface=\\uD83D\\uDE00\ncontinued=first\\\n  second\nref=${UNPROVEN:http://example.org}\nliteral=\\\\u4e2d\n"})
	p := analyzeFixture(t, fixture(ns))
	for k, want := range map[string]string{"example.empty": "", "unicode": "中文", "face": "😀", "continued": "firstsecond", "literal": `\u4e2d`} {
		f := one(t, p, k)
		if f.Value == nil || *f.Value != want || f.Pending {
			t.Fatalf("properties %s 未保真: %+v", k, f)
		}
		if !strings.Contains(f.Source, "ConfigMap/production-deploy-config#application.properties") {
			t.Fatal("文件来源丢失")
		}
	}
	f := one(t, p, "ref")
	if f.Value == nil || *f.Value != "${UNPROVEN:http://example.org}" || !f.Pending || f.Scope != ScopeUnit {
		t.Fatal("表达式被展开或自动提升")
	}
}

func TestCustomOverrideAndSourceConflicts(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	mountedPackage(&ns, map[string]string{"application.properties": "color=base\ncollision=one\n", "application-global.properties": "collision=two\n"})
	mountFile(&ns, 0, "alpha-custom", "application-custom.properties", "color=custom\n")
	ns.ConfigMaps[0].Data["DUP"] = "configmap"
	setEnv(&ns, 0, "DUP", "explicit")
	p := analyzeFixture(t, fixture(ns))
	if f := one(t, p, "color"); f.Value == nil || *f.Value != "custom" || f.Pending || !strings.Contains(f.Source, "alpha-custom#application-custom.properties") {
		t.Fatalf("custom 未覆盖: %+v", f)
	}
	for _, key := range []string{"collision", "DUP"} {
		fs := fields(p, key)
		if len(fs) != 2 {
			t.Fatalf("%s 冲突被丢弃", key)
		}
		for _, f := range fs {
			if f.Scope != ScopeUnit || !f.Pending || f.Value == nil || f.Source == "" {
				t.Fatal("冲突必须保留 unit 来源和值以待审阅")
			}
		}
	}
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "来源冲突") {
		t.Fatal("缺少冲突警告")
	}
}

func TestFileAndEnvSemanticsNeverMerge(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	beta := exampleNS("zone-a", "beta", 1)
	ns.Workloads = append(ns.Workloads, beta.Workloads...)
	ns.ConfigMaps = append(ns.ConfigMaps, beta.ConfigMaps...)
	mountFile(&ns, 0, "alpha-custom", "custom.properties", "MODE=shared\n")
	setEnv(&ns, 1, "MODE", "shared")
	p := analyzeFixture(t, fixture(ns))
	fs := fields(p, "MODE")
	if len(fs) != 2 {
		t.Fatalf("性质不同字段被合并: %d", len(fs))
	}
	for _, f := range fs {
		if f.Scope != ScopeUnit || f.Unit == "" {
			t.Fatalf("单元文件与环境变量应保留单元来源: %+v", f)
		}
	}
	setEnv(&ns, 0, "MODE", "shared")
	p = analyzeFixture(t, fixture(ns))
	for _, f := range fields(p, "MODE") {
		if f.AppKey == "example-project/alpha" && (!f.Pending || f.Scope != ScopeUnit) {
			t.Fatal("同应用不同性质同键被全局化")
		}
	}
}

func TestSecretsAreDiscardedEverywhere(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	ns.Secrets = []secret{{Name: "runtime-secret", Keys: []string{"ordinary_key", "PASSWORD"}}, {Name: "certificate-secret", Type: "kubernetes.io/tls", Keys: []string{"tls.crt", "tls.key"}}}
	ns.Workloads[0].Containers[0].EnvFrom = append(ns.Workloads[0].Containers[0].EnvFrom, reference{Kind: "Secret", Name: "runtime-secret"})
	for k, v := range map[string]string{"PASSWORD": "example-secret-plaintext", "URL": "https://example-user:example-pass@db.example.org", "QUERY": "https://api.example.org/?token=example-query-secret", "MASK": "〈隐藏〉", "AUTH": "Bearer example-authorization", "EXPR": "${UNRESOLVED}"} {
		setEnv(&ns, 0, k, v)
	}
	ns.ConfigMaps[0].Data["ordinary_key"] = "example-overlapping-secret"
	mountFile(&ns, 0, "private-file", "application-custom.properties", "db.password=example-file-password\napi_key=example-api-key\nsafe.file=${SERVICE_HOST:http://example.org}\n")
	var input object
	if err := json.Unmarshal(rawFixture(t, fixture(ns)), &input); err != nil {
		t.Fatal(err)
	}
	nsRaw := obj(array(input["namespaces"])[0])
	secretRaw := obj(array(nsRaw["secrets"])[0])
	secretRaw["data"] = object{"additional": "example-secret-base64"}
	secretRaw["stringData"] = object{"additional": "example-secret-literal"}
	input["warnings"] = []any{"example-warning-secret"}
	p, err := Analyze(rawFixture(t, input), "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"PASSWORD", "URL", "QUERY", "MASK", "AUTH", "ordinary_key", "db.password", "api_key"} {
		for _, f := range fields(p, k) {
			if f.Value != nil || !f.Pending || !f.Secret || f.Scope != ScopeUnit || f.Kind != KindSecretEnv {
				t.Fatalf("秘密保留了值: %s", k)
			}
		}
	}
	if len(fields(p, "additional")) != 0 {
		t.Fatal("读取了 Secret data 而非 keys")
	}
	if f := one(t, p, "EXPR"); f.Value == nil || *f.Value != "${UNRESOLVED}" || !f.Pending {
		t.Fatal("非秘密表达式未保留")
	}
	if len(p.Units[0].CertificateRefs) != 1 || p.Units[0].CertificateRefs[0] != "zone-a/Secret/certificate-secret" {
		t.Fatal("共有证书元数据缺失")
	}
	b := string(rawFixture(t, p))
	for _, forbidden := range []string{"example-secret-plaintext", "example-pass@", "example-query-secret", "example-authorization", "example-file-password", "example-api-key", "example-overlapping-secret", "example-secret-base64", "example-secret-literal", "example-warning-secret"} {
		if strings.Contains(b, forbidden) {
			t.Fatalf("秘密泄漏: %s", forbidden)
		}
	}
}

func TestCatalogSecretMetadata(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	key := ""
	for _, k := range keys(catalogSecrets) {
		if !sensitivePattern.MatchString(k) {
			key = k
			break
		}
	}
	if key == "" {
		t.Fatal("目录中没有可用于验证 metadata 的敏感键")
	}
	setEnv(&ns, 0, key, "example-catalog-private-value")
	f := one(t, analyzeFixture(t, fixture(ns)), key)
	if !f.Secret || f.Value != nil || !f.Pending {
		t.Fatal("未使用目录敏感元数据")
	}
}

func TestIncompleteAndMalformedProperties(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		expected   bool
	}{{"truncated", "known=example-partial\n...（内容已截断）", true}, {"hidden", "〈敏感值已隐藏〉", false}, {"unicode", "known=\\uD800", false}, {"malformed", "known=\\uZZZZ", false}} {
		t.Run(tc.name, func(t *testing.T) {
			ns := exampleNS("zone-a", "alpha", 1)
			mountedPackage(&ns, map[string]string{"application-global.properties": tc.body})
			p := analyzeFixture(t, fixture(ns))
			if tc.expected {
				f := one(t, p, "known")
				if f.Value != nil || !f.Pending || f.Scope != ScopeUnit {
					t.Fatal("不完整值未丢弃")
				}
			}
			if len(p.Warnings) == 0 {
				t.Fatal("缺少不完整警告")
			}
			if strings.Contains(string(rawFixture(t, p)), "example-partial") {
				t.Fatal("截断正文泄漏")
			}
		})
	}
	ns := exampleNS("zone-a", "alpha", 1)
	ns.ConfigMaps[0].Keys = []string{"project", "pcloud_app_name", "UNAVAILABLE"}
	f := one(t, analyzeFixture(t, fixture(ns)), "UNAVAILABLE")
	if f.Value != nil || !f.Pending {
		t.Fatal("缺失值不能变为空字符串")
	}
	ns.Workloads[0].Containers[0].EnvFrom = append(ns.Workloads[0].Containers[0].EnvFrom, reference{Kind: "ConfigMap", Name: "missing"})
	p := analyzeFixture(t, fixture(ns))
	for _, f := range p.Fields {
		if f.Category == CategoryRuntime && !f.Pending {
			t.Fatal("缺失配置源仍被自动启用")
		}
	}
}

func TestProjectAndApplicationIdentity(t *testing.T) {
	ns := exampleNS("zone-a", "prefix-long-api-pro", 1)
	p, err := Analyze(rawFixture(t, fixture(ns)), "api 通用服务\nlong-api 详细服务", Options{ProjectNames: map[string]string{"example-project": "示例项目"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Applications[0].Name != "long-api" || p.Applications[0].DisplayName != "详细服务" || p.Applications[0].Key != "example-project/long-api" || p.Projects[0].Name != "示例项目" {
		t.Fatal("最长后缀或项目识别失败")
	}
	p, err = Analyze(rawFixture(t, fixture(ns)), "api 通用服务\nlong-api 详细服务", Options{RepositoryAliases: map[string]string{"prefix-long-api": "explicit"}})
	if err != nil || p.Applications[0].Name != "explicit" {
		t.Fatal("显式别名未优先")
	}
	delete(ns.ConfigMaps[0].Data, "project")
	if p = analyzeFixture(t, fixture(ns)); p.Projects[0].Key != "fallback-project" {
		t.Fatal("pcloud_app_name 回退失败")
	}
	delete(ns.ConfigMaps[0].Data, "pcloud_app_name")
	if p = analyzeFixture(t, fixture(ns)); p.Projects[0].Key != "namespace:zone-a" || len(p.Warnings) == 0 {
		t.Fatal("缺失项目被捏造")
	}
	// 不做拼写纠正；只有 options 可以显式更名。
	typo := exampleNS("zone-a", "example-prem", 1)
	p, err = Analyze(rawFixture(t, fixture(typo)), "example-perm 权限服务", Options{})
	if err != nil || p.Applications[0].Name != "example-prem" {
		t.Fatal("不应硬编码纠正客户仓库名")
	}
	p, err = Analyze(rawFixture(t, fixture(typo)), "example-perm 权限服务", Options{RepositoryAliases: map[string]string{"example-prem": "example-perm"}})
	if err != nil || p.Applications[0].Name != "example-perm" {
		t.Fatal("显式拼写修正无效")
	}
}

func TestAliasConflicts(t *testing.T) {
	ns := exampleNS("zone-a", "alpha-pro", 1)
	for _, o := range []Options{{RepositoryAliases: map[string]string{"alpha": "one", "alpha-pro": "two"}}, {RepositoryAliases: map[string]string{"alpha-pro": "one", "team/alpha-pro": "two"}}, {RepositoryAliases: map[string]string{"alpha-pro": "bad/name"}}} {
		if _, err := Analyze(rawFixture(t, fixture(ns)), "", o); err == nil {
			t.Fatal("冲突或无效别名被接受")
		}
	}
	b := exampleNS("zone-a", "beta", 1)
	ns.Workloads = append(ns.Workloads, b.Workloads...)
	ns.ConfigMaps = append(ns.ConfigMaps, b.ConfigMaps...)
	if _, err := Analyze(rawFixture(t, fixture(ns)), "", Options{RepositoryAliases: map[string]string{"alpha-pro": "same", "beta": "same"}}); err == nil {
		t.Fatal("同 AppKey 多仓库冲突未拒绝")
	}
}

func TestDeploymentAndObservedAllowlist(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	w := &ns.Workloads[0]
	c := &w.Containers[0]
	w.ImagePullSecrets = []string{"registry-credentials"}
	c.Ports = []object{{"name": "http", "containerPort": json.Number("8080"), "protocol": "TCP", "data": "example-forbidden-ports"}}
	c.Resources = object{"requests": object{"cpu": "100m", "memory": "128Mi", "secret": "example-forbidden-resource"}, "limits": object{"cpu": "1", "memory": "1Gi"}}
	c.LivenessProbe = object{"type": "httpGet", "scheme": "HTTPS", "path": "/health", "port": json.Number("8080"), "headers": object{"Authorization": "example-forbidden-probe"}}
	c.ReadinessProbe = c.LivenessProbe
	c.Env = []env{{Name: "VISIBLE_ONLY_IN_FIELDS", Value: ptr("example-not-observed")}}
	c.VolumeMounts = []object{{"name": "logs", "mountPath": "/var/log/example", "subPathExpr": "$(POD_NAME)", "data": "example-forbidden-mount"}}
	w.Volumes = []object{{"name": "logs", "type": "hostPath", "source": "/srv/logs", "data": "example-forbidden-volume"}}
	ns.Services = []service{{Name: "alpha-service", Selector: map[string]string{"app": "alpha"}, Type: "ClusterIP", Ports: []object{{"port": json.Number("443"), "targetPort": json.Number("8080")}, {"port": json.Number("9090"), "targetPort": json.Number("9090")}}}}
	h := hpa{Name: "alpha-scale", MinReplicas: json.Number("2"), MaxReplicas: json.Number("8"), Metrics: []object{{"type": "Resource", "resource": object{"name": "cpu", "target": object{"type": "Utilization", "averageUtilization": json.Number("70"), "secret": "example-forbidden-hpa"}}}}}
	h.ScaleTargetRef.Name = w.Name
	h.ScaleTargetRef.Kind = w.Kind
	ns.HPAs = []hpa{h}
	p := analyzeFixture(t, fixture(ns))
	for k, v := range map[string]string{"probe.type": "http", "probe.scheme": "HTTPS", "probe.path": "/health", "probe.port": "8080", "service.type": "ClusterIP", "service.port": "443", "service.target_port": "8080", "image.pull_policy": "IfNotPresent", "image.pull_secret": "registry-credentials", "replicas": "2", "resources.cpu_request": "100m", "resources.memory_limit": "1Gi", "hpa.enabled": "true", "hpa.min_replicas": "2", "hpa.max_replicas": "8", "hpa.cpu_utilization": "70", "log.mount_path": "/var/log/example", "log.host_path": "/srv/logs", "scheduling.anti_affinity": "true", "scheduling.zone_spread": "false"} {
		f := one(t, p, k)
		if f.Category != CategoryDeployment || f.Kind != KindParameter || f.Value == nil || *f.Value != v || f.Pending {
			t.Fatalf("部署参数 %s 错误: %+v", k, f)
		}
	}
	obs := p.Units[0].Observed
	for _, k := range []string{"ports", "probes", "resources", "volumes", "volume_mounts", "services", "hpas"} {
		if obs[k] == nil {
			t.Fatalf("缺少 Observed.%s", k)
		}
	}
	b := string(rawFixture(t, obs))
	if strings.Contains(b, "example-forbidden") || strings.Contains(b, "example-not-observed") || strings.Contains(b, "VISIBLE_ONLY_IN_FIELDS") {
		t.Fatal("Observed 包含配置明文")
	}
	services := obs["services"].([]object)
	if len(services[0]["ports"].([]object)) != 2 {
		t.Fatal("完整端口列表丢失")
	}
}

func TestELBSemanticDedupAndClass(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	attrs := object{"kubernetes.io/elb.id": "example-elb-id", "kubernetes.io/elb.class": "performance", "kubernetes.io/elb.port": "443", "kubernetes.io/elb.listener-master-ingress": "zone-a/main-ingress", "kubernetes.io/elb.tls-certificate-ids": "example-cert, example-cert", "kubernetes.io/elb.extra": "example-forbidden"}
	ns.Ingresses = []ingress{{Name: "one", IngressClassName: "example-controller", ELB: attrs}, {Name: "two", IngressClassName: "example-controller", ELB: attrs}}
	ns.ConfigMaps[0].Data["ENDPOINT"] = "https://middleware.example.org"
	p := analyzeFixture(t, fixture(ns))
	if len(p.Resources) != 2 {
		t.Fatalf("资源语义去重失败: %d", len(p.Resources))
	}
	for _, r := range p.Resources {
		defs := obj(delivery.ResourceTypes[r.Type]["attributes"])
		for k := range r.Attributes {
			if _, ok := defs[k]; !ok {
				t.Fatalf("生产资源不支持属性 %s", k)
			}
		}
		if r.Type == "elb" {
			if r.Attributes["instance_id"] != "example-elb-id" || r.Attributes["ingress_class"] != "example-controller" || r.Attributes["port"] != 443 || r.Attributes["listener_master_ingress"] != "zone-a/main-ingress" {
				t.Fatal("ELB attributes 未对齐")
			}
		} else if r.Type != "elb_certificate" || r.Attributes["instance_id"] != "example-cert" {
			t.Fatal("从 URL 猜测了资源")
		}
	}
	ns.Ingresses[0].IngressClassName = ""
	ns.Ingresses = ns.Ingresses[:1]
	p = analyzeFixture(t, fixture(ns))
	if len(p.Resources) != 1 || p.Resources[0].Type != "elb_certificate" || !strings.Contains(strings.Join(p.Warnings, "\n"), "ingress_class") {
		t.Fatal("缺失 ingress class 被默认补齐")
	}
}

func TestMalformedAndLimits(t *testing.T) {
	base := fixture(exampleNS("zone-a", "alpha", 1))
	for _, raw := range [][]byte{nil, []byte("{"), []byte("null"), []byte("[]"), []byte(`{"format":"swr-cce-snapshot-v1","format":"other"}`), append(rawFixture(t, base), []byte("{}")...), bytes.Repeat([]byte(" "), MaxInputBytes+1), []byte(`{"unknown":"` + string([]byte{0xff}) + `"}`)} {
		if _, err := Analyze(raw, "", Options{}); err == nil {
			t.Fatal("malformed 输入被接受")
		}
	}
	for _, tiers := range [][]string{nil, {}, {"prod", "dev"}, {"prod", "prod"}, {"production"}} {
		s := base
		s.Cluster.Tiers = tiers
		if _, err := Analyze(rawFixture(t, s), "", Options{}); err == nil {
			t.Fatal("tier 未严格检查")
		}
	}
	s := fixture(exampleNS("zone-a", "alpha", 1), exampleNS("zone-a", "beta", 1))
	if _, err := Analyze(rawFixture(t, s), "", Options{}); err == nil {
		t.Fatal("重复命名空间未拒绝")
	}
	ns := exampleNS("zone-a", "alpha", 1)
	ns.Workloads[0].Containers = append(ns.Workloads[0].Containers, ns.Workloads[0].Containers[0])
	if _, err := Analyze(rawFixture(t, fixture(ns)), "", Options{}); err == nil {
		t.Fatal("重复 DU 未拒绝")
	}
	tooMany := []byte(`{"padding":[` + strings.Repeat(`{},`, MaxObjects) + `{}]}`)
	if _, err := Analyze(tooMany, "", Options{}); err == nil || !strings.Contains(err.Error(), "对象数量") {
		t.Fatal("对象数量限制未执行")
	}
	deep := []byte(strings.Repeat("[", 66) + strings.Repeat("]", 66))
	if _, err := Analyze(deep, "", Options{}); err == nil {
		t.Fatal("深度未限制")
	}
}

func TestDeterminismAndFixedJSON(t *testing.T) {
	s := fixture(exampleNS("zone-b", "beta", 2), exampleNS("zone-a", "alpha", 2))
	raw := rawFixture(t, s)
	p, err := Analyze(raw, "alpha 示例应用", Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := rawFixture(t, p)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			q, err := Analyze(raw, "alpha 示例应用", Options{})
			if err != nil {
				t.Error(err)
				return
			}
			b, e := json.Marshal(q)
			if e != nil || !bytes.Equal(want, b) {
				t.Error("相同输入结果不确定")
			}
		})
	}
	wg.Wait()
	if p.SourceDigest != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatal("source_digest 不是原文 SHA-256")
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(want, &shape); err != nil {
		t.Fatal(err)
	}
	expected := []string{"source_digest", "collected_at", "tier", "cluster_name", "namespaces", "projects", "applications", "fields", "resources", "units", "warnings", "counts"}
	sort.Strings(expected)
	if !reflect.DeepEqual(keys(shape), expected) {
		t.Fatal("Plan JSON 模型不固定")
	}
	for _, name := range []string{"namespaces", "projects", "applications", "fields", "resources", "units", "warnings"} {
		if string(shape[name]) == "null" {
			t.Fatalf("%s 不得为 null", name)
		}
	}
	// 对象数组重排不改变领域内容，摘要仍忠实反映原始字节。
	s.Namespaces[0], s.Namespaces[1] = s.Namespaces[1], s.Namespaces[0]
	for i := range s.Namespaces {
		w := s.Namespaces[i].Workloads
		w[0], w[1] = w[1], w[0]
	}
	q, err := Analyze(rawFixture(t, s), "alpha 示例应用", Options{})
	if err != nil {
		t.Fatal(err)
	}
	q.SourceDigest = p.SourceDigest
	if !bytes.Equal(want, rawFixture(t, q)) {
		t.Fatal("输入对象顺序改变了计划")
	}
}

// 只读本地真实源；未显式设置目录时跳过。日志严格仅输出 counts。
func TestRealSnapshotsCounts(t *testing.T) {
	dir := os.Getenv("CCE_BASELINE_SNAPSHOTS")
	if dir == "" {
		t.Skip("未指定只读快照目录")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatal("未找到可验证快照")
	}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal("无法读取快照")
		}
		p, err := Analyze(raw, "", Options{})
		if err != nil {
			t.Fatal("真实快照分析失败（不输出源信息）")
		}
		b, _ := json.Marshal(p.Counts)
		t.Log(string(b))
	}
}

// 共享配置文件中各应用同值的属性按环境级登记一次；保留共享文件的待确认记录。应用自己的 custom 文件是它的配置制品，
// 即使各应用取值相同也不提升为环境配置。
func TestSharedFilePropertiesPromotedOnce(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	for _, repo := range []string{"beta", "gamma"} {
		other := exampleNS("zone-a", repo, 1)
		ns.ConfigMaps = append(ns.ConfigMaps, other.ConfigMaps...)
		ns.Workloads = append(ns.Workloads, other.Workloads...)
	}
	mountedPackage(&ns, map[string]string{"application-global.properties": "SHARED=one\n"})
	for i, repo := range []string{"alpha", "beta", "gamma"} {
		mountFile(&ns, i, repo+"-properties", "application-custom.properties", "CUSTOM_SAME=x\nAPP_ONLY="+repo+"\n")
	}
	// gamma 引用了快照中缺失的 ConfigMap，采集不完整。
	ns.Workloads[2].Containers[0].EnvFrom = append(ns.Workloads[2].Containers[0].EnvFrom, reference{Kind: "ConfigMap", Name: "missing-config"})
	p := analyzeFixture(t, fixture(ns))
	shared := fields(p, "SHARED")
	envLevel, pending := 0, 0
	for _, f := range shared {
		switch {
		case f.Scope == ScopeEnvironment && f.Value != nil && *f.Value == "one" && f.AppKey == "":
			envLevel++
		case f.Scope == ScopeUnit && f.Pending && strings.Contains(f.Unit, "gamma"):
			pending++
		default:
			t.Fatalf("unexpected SHARED field: %+v", f)
		}
	}
	if envLevel != 1 || pending != 1 {
		t.Fatalf("shared file property must be registered once at environment level: %+v", shared)
	}
	for _, key := range []string{"CUSTOM_SAME", "APP_ONLY"} {
		local := fields(p, key)
		if len(local) != 3 {
			t.Fatalf("every unit keeps its own custom property %s: %v", key, local)
		}
		for _, f := range local {
			if f.Scope != ScopeUnit {
				t.Fatalf("custom property %s must stay with its unit: %+v", key, f)
			}
		}
	}

}

// The 资源台账 has no Kafka or Nginx and MQS is MQS (2026-12-07): a snapshot proposes MQS endpoints from MQS keys only
// and never a Kafka endpoint.
func TestMiddlewareCandidatesHaveNoKafka(t *testing.T) {
	for key, want := range map[string]string{
		"MQS_SERVER": "mqs", "ERP_MQ_SERVER": "mqs", "KAFKA_SERVER": "", "spring.kafka.bootstrap-servers": "",
		"rocketmq_namesrv": "", "mq.namesrv.addr": "", "REDIS_URL": "redis",
	} {
		candidate, ok := detectMiddlewareCandidate(key, "192.0.2.10:9776;192.0.2.11:9776", "custom.properties")
		if got := candidate.Type; ok != (want != "") || got != want {
			t.Fatalf("%s: candidate %q (%v), want %q", key, got, ok, want)
		}
	}
}
