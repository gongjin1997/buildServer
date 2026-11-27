package ccebaseline

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStaleSubappDoesNotRenameUnits(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 2)
	ns.ConfigMaps[0].Data["pcloud_subapp_name"] = "different-workload"
	p := analyzeFixture(t, fixture(ns))
	for i, u := range p.Units {
		if u.Name != ns.Workloads[i].Name || u.Key != "zone-a/Deployment/"+ns.Workloads[i].Name+"/main" {
			t.Fatal("陈旧配置替换了 DU 元数据身份")
		}
	}
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "pcloud_subapp_name") {
		t.Fatal("缺少陈旧名称警告")
	}
	for _, f := range fields(p, "pcloud_subapp_name") {
		if !f.Pending || f.Scope != ScopeUnit {
			t.Fatal("陈旧名称字段被自动启用")
		}
	}
}

func TestGlobalApplicationNameRequiresUnambiguousProject(t *testing.T) {
	first, second := exampleNS("zone-a", "alpha", 1), exampleNS("zone-b", "alpha", 1)
	second.ConfigMaps[0].Data["project"] = "second-project"
	second.Workloads[0].Containers[0].Image = "registry.example.org/other/alpha:1"
	second.Workloads[0].Containers[0].Organization = "other"
	s := fixture(first, second)
	if _, err := Analyze(rawFixture(t, s), "", Options{}); err == nil || !strings.Contains(err.Error(), "不同项目") {
		t.Fatal("跨项目同名应用未拒绝")
	}
	p, err := Analyze(rawFixture(t, s), "", Options{RepositoryAliases: map[string]string{"team/alpha": "first-alpha", "other/alpha": "second-alpha"}})
	if err != nil || len(p.Applications) != 2 || p.Applications[0].Name == p.Applications[1].Name {
		t.Fatal("显式仓库别名消歧失败")
	}
}

func TestNamespacesNeverBorrowConfigMaps(t *testing.T) {
	first, second := exampleNS("zone-a", "alpha", 1), exampleNS("zone-b", "alpha", 1)
	for i, n := range []*namespace{&first, &second} {
		body := "example.location=zone-a"
		if i == 1 {
			body = "example.location=zone-b"
		}
		mountedPackage(n, map[string]string{"application-global.properties": body})
	}
	p := analyzeFixture(t, fixture(first, second))
	fs := fields(p, "example.location")
	if len(fs) != 2 {
		t.Fatal("命名空间配置被混合")
	}
	for _, f := range fs {
		if f.Scope != ScopeUnit || f.Value == nil || *f.Value != f.Namespace || !strings.Contains(f.Source, f.Namespace+"/ConfigMap/") {
			t.Fatal("命名空间来源错误")
		}
	}
}

func TestContainerSpecificFilesAndExplicitReferences(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	mountFile(&ns, 0, "custom-cm", "application-custom.properties", "private.mode=main-only")
	main := ns.Workloads[0].Containers[0]
	side := main
	side.Name = "sidecar"
	side.VolumeMounts = nil
	side.Env = []env{{Name: "DIRECT", ValueFrom: object{"configMapKeyRef": object{"name": "alpha-env", "key": "CHOICE"}}}, {Name: "PRIVATE", ValueFrom: object{"secretKeyRef": object{"name": "metadata-only", "key": "normal"}}}, {Name: "POD_NAME", ValueFrom: object{"fieldRef": object{"fieldPath": "metadata.name"}}}}
	ns.Workloads[0].Containers = append(ns.Workloads[0].Containers, side)
	ns.ConfigMaps[0].Data["CHOICE"] = "example-choice"
	ns.Secrets = []secret{{Name: "metadata-only", Keys: []string{"normal"}}}
	p := analyzeFixture(t, fixture(ns))
	f := one(t, p, "private.mode")
	if f.Scope != ScopeUnit || !strings.HasSuffix(f.Unit, "/main") {
		t.Fatal("非挂载容器获得了 custom 配置")
	}
	f = one(t, p, "DIRECT")
	if f.Value == nil || *f.Value != "example-choice" || f.Pending {
		t.Fatal("显式 ConfigMap 引用未解析")
	}
	f = one(t, p, "PRIVATE")
	if !f.Secret || f.Value != nil || !f.Pending {
		t.Fatal("显式 Secret 引用包含值")
	}
	f = one(t, p, "POD_NAME")
	if f.Value != nil || !f.Pending {
		t.Fatal("不能假定动态字段引用的实际值")
	}
}

func TestDeploymentExceptionsAndNamedPorts(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 2)
	for i := range ns.Workloads {
		w := &ns.Workloads[i]
		c := &w.Containers[0]
		if i == 1 {
			w.Replicas = json.Number("5")
		}
		c.Ports = []object{{"name": "web", "containerPort": json.Number("8080")}}
		c.LivenessProbe = object{"type": "httpGet", "scheme": "HTTP", "path": "/live", "port": "web"}
		c.ReadinessProbe = object{"type": "httpGet", "scheme": "HTTP", "path": "/ready", "port": "web"}
	}
	ns.Services = []service{{Name: "alpha-service", Selector: map[string]string{"app": "alpha"}, Type: "ClusterIP", Ports: []object{{"port": json.Number("80"), "targetPort": "web"}}}}
	p := analyzeFixture(t, fixture(ns))
	for _, key := range []string{"replicas", "probe.path"} {
		for _, f := range fields(p, key) {
			if f.Scope != ScopeUnit {
				t.Fatalf("%s 的 DU 例外被提升", key)
			}
		}
	}
	for _, key := range []string{"probe.port", "service.target_port"} {
		f := one(t, p, key)
		if f.Value == nil || *f.Value != "8080" || f.Pending {
			t.Fatalf("%s 命名端口未解析", key)
		}
	}
	ns.Workloads[0].Containers[0].Ports = nil
	p = analyzeFixture(t, fixture(ns))
	for _, f := range fields(p, "probe.port") {
		if f.Unit == "zone-a/Deployment/alpha-0/main" && (f.Value != nil || !f.Pending) {
			t.Fatal("命名端口缺少证据仍被采用")
		}
	}
}

func TestUnsupportedProbeAndHPAAreObservedOnly(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	ns.Workloads[0].Containers[0].LivenessProbe = object{"type": "exec", "command_args_count": json.Number("2"), "command": []any{"example-secret-command"}}
	h := hpa{Name: "extended", MinReplicas: json.Number("1"), MaxReplicas: json.Number("3"), Metrics: []object{{"type": "Resource", "resource": object{"name": "memory", "target": object{"type": "Utilization", "averageUtilization": json.Number("80")}}}}}
	h.ScaleTargetRef.Name = ns.Workloads[0].Name
	h.ScaleTargetRef.Kind = "Deployment"
	ns.HPAs = []hpa{h}
	p := analyzeFixture(t, fixture(ns))
	if f := one(t, p, "probe.type"); f.Value != nil || !f.Pending {
		t.Fatal("不支持的 exec 被自动启用")
	}
	if len(fields(p, "hpa.memory_utilization")) != 0 {
		t.Fatal("生成了父端不支持的参数")
	}
	b := string(rawFixture(t, p.Units[0].Observed))
	if !strings.Contains(b, "memory") || strings.Contains(b, "example-secret-command") {
		t.Fatal("原生结构未保留或未脱敏")
	}
}

func TestImageIdentityNestedRepositoryAndCredentials(t *testing.T) {
	c := container{Image: "registry.example.org:5000/team/folder/alpha-pro:1", Organization: "team", Repository: "folder/alpha-pro"}
	host, org, repo, err := imageIdentity(c)
	if err != nil || host != "registry.example.org:5000" || org != "team" || repo != "folder/alpha-pro" {
		t.Fatal("镜像路径与快照采集器语义不一致")
	}
	n, err := names("alpha 示例", Options{})
	if err != nil {
		t.Fatal(err)
	}
	app, _, err := n.app(c, "project")
	if err != nil || app.Name != "alpha" {
		t.Fatal("嵌套仓库后缀识别失败")
	}
	c.Image = "registry.example.org/team/alpha@sha256:" + strings.Repeat("a", 64)
	c.Repository = "alpha"
	if _, _, _, err := imageIdentity(c); err != nil {
		t.Fatal("合法摘要被拒绝")
	}
	for _, img := range []string{"example-user:example-pass@registry.example.org/team/alpha", "registry.example.org/team/alpha@unexpected", "registry.example.org/team/alpha:bad?tag"} {
		c.Image = img
		c.Repository = ""
		c.Organization = ""
		if _, _, _, err := imageIdentity(c); err == nil {
			t.Fatal("凭据或非法镜像身份被接受")
		}
	}
}

func TestELBPortNormalizationAndListeners(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	for i, port := range []string{"443", "0443", "8443"} {
		ns.Ingresses = append(ns.Ingresses, ingress{Name: []string{"a", "b", "c"}[i], IngressClassName: "example", ELB: object{"kubernetes.io/elb.id": "example-elb", "kubernetes.io/elb.class": "union", "kubernetes.io/elb.port": port}})
	}
	p := analyzeFixture(t, fixture(ns))
	if len(p.Resources) != 2 {
		t.Fatal("端口规范化或不同监听语义丢失")
	}
}

func TestAdditionalValidationAndBounds(t *testing.T) {
	for _, mutate := range []func(*snapshot){
		func(s *snapshot) { s.Format = "other" },
		func(s *snapshot) { s.CollectedAt = "invalid" },
		func(s *snapshot) { s.Namespaces = nil },
		func(s *snapshot) { s.Namespaces[0].ConfigMaps[0].Namespace = "other" },
		func(s *snapshot) { n := &s.Namespaces[0]; n.ConfigMaps = append(n.ConfigMaps, n.ConfigMaps[0]) },
		func(s *snapshot) { n := &s.Namespaces[0]; n.Workloads = append(n.Workloads, n.Workloads[0]) },
		func(s *snapshot) {
			s.Namespaces[0].Workloads[0].Containers[0].Env = []env{{Name: "KEY", Value: ptr("x"), ValueFrom: object{"fieldRef": object{"fieldPath": "metadata.name"}}}}
		},
	} {
		s := fixture(exampleNS("zone-a", "alpha", 1))
		mutate(&s)
		if _, err := Analyze(rawFixture(t, s), "", Options{}); err == nil {
			t.Fatal("无效结构未拒绝")
		}
	}
	s := fixture(exampleNS("zone-a", "alpha", 1))
	for _, text := range []string{"invalid-line", "alpha one\nalpha two", strings.Repeat("x", (64<<10)+1)} {
		if _, err := Analyze(rawFixture(t, s), text, Options{}); err == nil {
			t.Fatal("无效名称表未拒绝")
		}
	}
	ns := exampleNS("zone-a", "alpha", 1)
	var body strings.Builder
	for i := 0; i < 6001; i++ {
		body.WriteString("key")
		body.WriteString(strings.Repeat("x", i%4))
		body.WriteString(string(rune(0x4e00 + i)))
		body.WriteString("=value\n")
	}
	mountedPackage(&ns, map[string]string{"application.properties": body.String()})
	if _, err := Analyze(rawFixture(t, fixture(ns)), "", Options{}); err == nil || !strings.Contains(err.Error(), "6000") {
		t.Fatal("属性展开限制未执行")
	}
}

func TestValueDetectionDoesNotDependOnSensitiveKey(t *testing.T) {
	for _, v := range []string{"https://reader:example-private@service.example.org/a", "https://service.example.org?access_key=example-private", "https://service.example.org?password%3Dexample-private", "〈隐藏〉", "[REDACTED]", "Bearer example-private", "-----BEGIN PRIVATE KEY-----\nexample-private"} {
		f := sanitizeField(Field{Category: CategoryRuntime, Key: "example.innocent", Value: &v}, false, false)
		if f.Value != nil || !f.Secret || !f.Pending {
			t.Fatal("疑似秘密仍保留值")
		}
	}
}

func TestMountedPackagesOnlyAndSubPathMapping(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	for _, name := range []string{"production-deploy-config", "production-deploy-config-alpha"} {
		ns.ConfigMaps = append(ns.ConfigMaps, configMap{Name: name, Data: map[string]string{"application.properties": "example.unreferenced=must-not-be-used"}})
	}
	ns.ConfigMaps = append(ns.ConfigMaps, configMap{Name: "actual-independent-bundle", Data: map[string]string{
		"application.properties":        "example.unmounted=file-a",
		"application-iac.properties":    "example.selected=selected-file",
		"application-global.properties": "example.unmounted=file-b",
	}})
	w := &ns.Workloads[0]
	w.Volumes = []object{{"name": "real-config-volume", "type": "ConfigMap", "source": "actual-independent-bundle", "items": []any{object{"key": "application-iac.properties", "path": "renamed.properties"}}}}
	w.Containers[0].VolumeMounts = []object{{"name": "real-config-volume", "subPath": "renamed.properties", "mountPath": "/app/config/application-iac.properties"}}
	p := analyzeFixture(t, fixture(ns))
	if len(fields(p, "example.unreferenced")) != 0 || len(fields(p, "example.unmounted")) != 0 {
		t.Fatal("通过名字猜测或无视 subPath 导入了配置")
	}
	f := one(t, p, "example.selected")
	if f.Value == nil || *f.Value != "selected-file" || !strings.Contains(f.Source, "actual-independent-bundle#application-iac.properties") {
		t.Fatal("挂载来源或原始文件名丢失")
	}
}

func TestInterpolatedKeysRemainPending(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	mountFile(&ns, 0, "independent", "application-global.properties", "cache.#{example_host}.url=https://cache.example.org\n")
	p := analyzeFixture(t, fixture(ns))
	f := one(t, p, "cache.#{example_host}.url")
	if f.Scope != ScopeUnit || !f.Pending || f.Value == nil || !strings.Contains(f.Reason, "属性键含插值") {
		t.Fatal("插值键不能自动写 catalog")
	}
}

func TestHTTPSAndHTTPAreNotUnified(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 2)
	for i, scheme := range []string{"HTTP", "HTTPS"} {
		ns.Workloads[i].Containers[0].LivenessProbe = object{"type": "httpGet", "scheme": scheme, "path": "/health", "port": json.Number("8080")}
	}
	p := analyzeFixture(t, fixture(ns))
	fs := fields(p, "probe.scheme")
	if len(fs) != 2 {
		t.Fatal("HTTP 和 HTTPS 被合并")
	}
	for _, f := range fs {
		if f.Scope != ScopeUnit || f.Value == nil || f.Pending {
			t.Fatal("确定的 scheme 应保留为各 DU 的例外")
		}
	}
}

func TestSecretClassificationSurvivesCustomOverride(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	mountedPackage(&ns, map[string]string{"application-global.properties": "example.opaque=〈隐藏〉\n"})
	mountFile(&ns, 0, "overrides", "custom.properties", "example.opaque=example-potential-secret\n")
	f := one(t, analyzeFixture(t, fixture(ns)), "example.opaque")
	if f.Value != nil || !f.Secret || !f.Pending || f.Scope != ScopeUnit {
		t.Fatal("custom 覆盖使已知敏感键重新暴露")
	}
}

// 名称对照中的括号别名不能混进显示名，按别名识别到的容器仍归入应用名。
func TestDisplayNameAliasesMapToCanonicalApplication(t *testing.T) {
	n, err := names("sip (sip-itax)  财务模块集成服务\nsip-btp 商旅系统集成服务\n", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"cnnc-sip", "cnnc-sip-itax", "sip-itax-pro"} {
		app, _, err := n.app(container{Image: "registry.example.org/team/" + repo + ":1", Organization: "team", Repository: repo}, "project")
		if err != nil || app.Name != "sip" || app.DisplayName != "财务模块集成服务" {
			t.Fatal(repo, app, err)
		}
	}
	app, _, err := n.app(container{Image: "registry.example.org/team/cnnc-sip-btp:1", Organization: "team", Repository: "cnnc-sip-btp"}, "project")
	if err != nil || app.Name != "sip-btp" || app.DisplayName != "商旅系统集成服务" {
		t.Fatal(app, err)
	}
	if _, err := names("sip 财务\nsip 另一个名称\n", Options{}); err == nil {
		t.Fatal("conflicting display names must be rejected")
	}
}
