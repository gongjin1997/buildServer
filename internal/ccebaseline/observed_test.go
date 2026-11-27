package ccebaseline

import (
	"encoding/json"
	"strings"
	"testing"
)

func testIngress(name, host, svc, certificate string) ingress {
	return ingress{Name: name, IngressClassName: "example", ELB: object{"kubernetes.io/elb.id": "example-elb", "kubernetes.io/elb.class": "union", "kubernetes.io/elb.port": "443", "kubernetes.io/elb.tls-certificate-ids": certificate}, Rules: []object{{"host": host, "http": object{"paths": []any{object{"path": "/", "pathType": "Prefix", "backend": object{"service": object{"name": svc, "port": object{"number": json.Number("443")}}}}}}}}}
}

func TestObservedSecurityAndReferenceMetadata(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	mountFile(&ns, 0, "custom-files", "application-custom.properties", "example.property=value")
	w := &ns.Workloads[0]
	c := &w.Containers[0]
	w.NodeSelector = map[string]string{"example.org/pool": "pool-a"}
	c.SecurityContext = object{"runAsUser": json.Number("65532"), "runAsGroup": json.Number("65532"), "runAsNonRoot": true, "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": object{"drop": []any{"ALL"}}, "seccompProfile": object{"type": "RuntimeDefault"}, "data": "example-forbidden-security"}
	c.EnvFrom = append(c.EnvFrom, reference{Kind: "Secret", Name: "runtime"})
	ns.Secrets = []secret{{Name: "runtime", Keys: []string{"PASSWORD", "normal"}}, {Name: "certificate-secret", Keys: []string{"tls.crt", "tls.key"}, Type: "kubernetes.io/tls"}}
	w.Volumes = append(w.Volumes, object{"name": "certificate", "type": "Secret", "source": "certificate-secret", "items": []any{object{"key": "tls.crt", "path": "certificate.crt"}}})
	c.VolumeMounts = append(c.VolumeMounts, object{"name": "certificate", "mountPath": "/cert/certificate.crt", "subPath": "certificate.crt"})
	c.Env = append(c.Env, env{Name: "UNIQUE_ENV_VALUE", Value: ptr("example-not-in-observed")})
	p := analyzeFixture(t, fixture(ns))
	obs := p.Units[0].Observed
	sc := obj(obs["security_context"])
	if sc["runAsUser"] != json.Number("65532") || sc["allowPrivilegeEscalation"] != false || sc["runAsNonRoot"] != true || sc["data"] != nil {
		t.Fatal("容器安全上下文缺失或未脱敏")
	}
	if obj(obs["node_selector"])["example.org/pool"] != "pool-a" {
		t.Fatal("节点选择结构丢失")
	}
	files := obs["configmap_files"].([]object)
	if len(files) != 1 || files[0]["configmap"] != "custom-files" || files[0]["filename"] != "application-custom.properties" || files[0]["mount_path"] != "/app/config/application-custom.properties" || files[0]["file_path"] != "/app/config/application-custom.properties" {
		t.Fatal("实际文件与挂载关系丢失")
	}
	refs := obs["secret_keys"].([]object)
	if len(refs) != 2 {
		t.Fatal("Secret keys 元数据缺失")
	}
	for _, r := range refs {
		if r["usage"] == "volume" {
			ks := r["keys"].([]string)
			if len(ks) != 1 || ks[0] != "tls.crt" {
				t.Fatal("Secret subPath 未限制到实际挂载键")
			}
		}
	}
	b := string(rawFixture(t, obs))
	if strings.Contains(b, "example-not-in-observed") || strings.Contains(b, "example-forbidden-security") || strings.Contains(b, "UNIQUE_ENV_VALUE") {
		t.Fatal("Observed 包含环境或其他配置明文")
	}
}

func TestIngressCertificatesStayWithTheirBackends(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	beta := exampleNS("zone-a", "beta", 1)
	ns.Workloads = append(ns.Workloads, beta.Workloads...)
	ns.ConfigMaps = append(ns.ConfigMaps, beta.ConfigMaps...)
	for _, name := range []string{"alpha", "beta"} {
		ns.Services = append(ns.Services, service{Name: name + "-service", Selector: map[string]string{"app": name}, Type: "ClusterIP", Ports: []object{{"port": json.Number("443"), "targetPort": json.Number("8080")}}})
	}
	ns.Ingresses = []ingress{testIngress("alpha-ingress", "alpha.example.org", "alpha-service", "certificate-a"), testIngress("beta-ingress", "beta.example.org", "beta-service", "certificate-b")}
	ns.Ingresses[0].TLS = []object{{"hosts": []any{"alpha.example.org"}, "secretName": "alpha-tls"}}
	p := analyzeFixture(t, fixture(ns))
	for _, u := range p.Units {
		expected, forbidden := "certificate-a", "certificate-b"
		if strings.HasPrefix(u.Name, "beta") {
			expected, forbidden = forbidden, expected
		}
		refs := strings.Join(u.CertificateRefs, ",")
		if !strings.Contains(refs, "elb_certificate/"+expected) || strings.Contains(refs, forbidden) {
			t.Fatal("ELB 证书被广播到无关 DU")
		}
		if strings.HasPrefix(u.Name, "beta") && strings.Contains(refs, "alpha-tls") {
			t.Fatal("Ingress TLS Secret 被广播")
		}
		relations := u.Observed["ingresses"].([]object)
		if len(relations) != 1 || relations[0]["association"] != "unique" {
			t.Fatal("唯一 Ingress 关系未保留")
		}
		backends := relations[0]["backends"].([]object)
		if len(backends) != 1 || backends[0]["unit"] != u.Key {
			t.Fatal("Ingress 后端对应错误")
		}
		if len(u.Observed["namespace_ingress_inventory"].([]object)) != 0 {
			t.Fatal("可确定关系误放入未解析库存")
		}
	}
}

func TestAmbiguousIngressRemainsNamespaceInventory(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 2)
	ns.Services = []service{{Name: "shared", Selector: map[string]string{"app": "alpha"}, Ports: []object{{"port": json.Number("443"), "targetPort": json.Number("8080")}}}}
	ns.Ingresses = []ingress{testIngress("ambiguous", "service.example.org", "shared", "certificate-unassigned")}
	p := analyzeFixture(t, fixture(ns))
	for _, u := range p.Units {
		if len(u.CertificateRefs) != 0 || len(u.Observed["ingresses"].([]object)) != 0 {
			t.Fatal("歧义后端被猜测关联")
		}
		inventory := u.Observed["namespace_ingress_inventory"].([]object)
		if len(inventory) != 1 || inventory[0]["association"] != "unresolved" || !strings.Contains(string(rawFixture(t, inventory)), "certificate-unassigned") {
			t.Fatal("未解析 Ingress 或证书库存丢失")
		}
	}
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "禁止广播证书") {
		t.Fatal("缺少歧义警告")
	}
}

func TestIngressNamedPortFindsOnlyMatchingContainer(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	c := &ns.Workloads[0].Containers[0]
	c.Ports = []object{{"name": "web", "containerPort": json.Number("8080")}}
	side := *c
	side.Name = "sidecar"
	side.Ports = []object{{"name": "metrics", "containerPort": json.Number("9090")}}
	ns.Workloads[0].Containers = append(ns.Workloads[0].Containers, side)
	ns.Services = []service{{Name: "frontend", Selector: map[string]string{"app": "alpha"}, Ports: []object{{"port": json.Number("443"), "targetPort": "web"}}}}
	ns.Ingresses = []ingress{testIngress("main", "service.example.org", "frontend", "certificate-main")}
	p := analyzeFixture(t, fixture(ns))
	for _, u := range p.Units {
		if u.Container == "main" && len(u.CertificateRefs) != 1 {
			t.Fatal("目标容器未关联证书")
		}
		if u.Container == "sidecar" && len(u.CertificateRefs) != 0 {
			t.Fatal("旁路容器被关联证书")
		}
	}
}

func TestDynamicSubPathDoesNotSelectWholePackage(t *testing.T) {
	ns := exampleNS("zone-a", "alpha", 1)
	mountFile(&ns, 0, "dynamic", "application.properties", "example.dynamic=must-not-activate")
	m := ns.Workloads[0].Containers[0].VolumeMounts[0]
	delete(m, "subPath")
	m["subPathExpr"] = "$(SELECTED_FILE)"
	p := analyzeFixture(t, fixture(ns))
	if len(fields(p, "example.dynamic")) != 0 || len(p.Units[0].Observed["configmap_files"].([]object)) != 0 {
		t.Fatal("动态 subPath 错误选中了整包")
	}
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "subPathExpr") {
		t.Fatal("缺少动态文件选择警告")
	}
}
