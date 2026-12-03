package delivery

import (
	"strings"
	"swr.local/swr-builder/internal/store"
	"testing"
	"time"
)

func layer(id int, scope, level, value string) store.Row {
	return store.Row{"id": id, "scope_type": scope, "scope_id": id, "kind": "env", "level": level, "version": 1, "entries": []any{store.Row{"key": "VALUE", "value": value}}}
}
func TestLevelsPrecedence(t *testing.T) {
	sets := []store.Row{layer(1, "platform", "default", "default"), layer(2, "environment", "global", ""), layer(3, "service", "service", "service")}
	r, e := Resolve(sets, false)
	if e != nil {
		t.Fatal(e)
	}
	got := store.Object(store.Array(r["env"])[0])
	if got["value"] != "" || store.Object(got["origin"])["level"] != "global" {
		t.Fatalf("全局空字符串必须覆盖服务: %v", got)
	}
	legacy, e := Resolve(sets, true)
	if e != nil || store.Object(store.Array(legacy["env"])[0])["value"] != "service" {
		t.Fatal("旧规则对照无效")
	}
}
func TestSecretConflicts(t *testing.T) {
	normal := layer(1, "platform", "default", "normal")
	secret := layer(2, "environment", "global", "secret")
	secret["kind"] = "secret_env"
	if _, e := Resolve([]store.Row{normal, secret}, false); e == nil {
		t.Fatal("敏感与普通同名必须明确报错")
	}
}
func TestRedaction(t *testing.T) {
	entry := PublicEntry(store.Row{"key": "PASSWORD", "ciphertext": "enc:v2:private", "encoding": "text"})
	if entry["ciphertext"] != nil || entry["value"] != nil || entry["has_value"] != true {
		t.Fatal("敏感值泄露")
	}
}
func TestPolicyOvernightWindow(t *testing.T) {
	p := Policy(store.Row{"require_approval": false, "deploy_windows": []any{store.Row{"tz": "Asia/Shanghai", "start": "23:00", "end": "01:00", "days": []any{1}}}})
	now := time.Date(2026, 11, 16, 16, 30, 0, 0, time.UTC)
	if e := PolicyBlock(p, now); e != nil {
		t.Fatal(e)
	}
	if PolicyBlock(p, now.Add(2*time.Hour)) == nil {
		t.Fatal("窗口外不能发布")
	}
	if RequiredApprovals(p, "prod") < 1 {
		t.Fatal("生产发布必须审批")
	}
}
func TestKubeconfigRejectsExecutableCredentials(t *testing.T) {
	raw := "apiVersion: v1\nkind: Config\ncurrent-context: test\ncontexts:\n- name: test\n  context: {cluster: test, user: test}\nclusters:\n- name: test\n  cluster: {server: https://cluster.example}\nusers:\n- name: test\n  user:\n    exec: {command: sh}\n"
	if _, _, _, e := ParseKubeconfig(raw); e == nil || !strings.Contains(e.Error(), "exec") {
		t.Fatal("不能执行凭据插件", e)
	}
}
func TestRenderSixKindsAndHPAScaling(t *testing.T) {
	spec := Merge(Defaults.Spec, store.Row{"ingress": store.Row{"enabled": true}, "hpa": store.Row{"enabled": true}})
	objects, e := Render(RenderInput{ServiceID: 2, RevisionID: 3, Name: "orders", Namespace: "orders-test", Image: "swr.example/team/orders:1.0.0", Spec: spec, Profile: Defaults.Profile, Config: store.Row{}})
	if e != nil {
		t.Fatal(e)
	}
	kinds := map[string]bool{}
	for _, o := range objects {
		kinds[store.String(o["kind"])] = true
		if o["kind"] == "Deployment" {
			if _, ok := store.Object(o["spec"])["replicas"]; ok {
				t.Fatal("HPA 启用时不争用 replicas")
			}
		}
	}
	for _, kind := range []string{"Deployment", "Service", "Ingress", "HorizontalPodAutoscaler", "ConfigMap", "Secret"} {
		if !kinds[kind] {
			t.Fatal("缺少对象", kind)
		}
	}
}

func TestRenderIngressJoinsSharedELBListener(t *testing.T) {
	spec := Merge(Defaults.Spec, store.Row{"ingress": store.Row{"enabled": true}})
	profile := store.Clone(Defaults.Profile)
	profile["ingress_entry"] = store.Row{"elb_id": "elb-id-1", "elb_class": "performance", "port": 443,
		"listener_master_ingress": "shared-ns/shared-ingress", "certificate_ids": []any{"cert-id-1"}}
	objects, err := Render(RenderInput{ServiceID: 5, RevisionID: 1, Name: "orders", Namespace: "orders-test", Image: "registry.example/team/orders@sha256:" + strings.Repeat("a", 64), Spec: spec, Profile: profile, Config: store.Row{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if o["kind"] != "Ingress" {
			continue
		}
		annotations := store.Object(store.Object(o["metadata"])["annotations"])
		if annotations["kubernetes.io/elb.listener-master-ingress"] != "shared-ns/shared-ingress" || annotations["kubernetes.io/elb.id"] != "elb-id-1" {
			t.Fatalf("ingress annotations = %v", annotations)
		}
		return
	}
	t.Fatal("ingress not rendered")
}
