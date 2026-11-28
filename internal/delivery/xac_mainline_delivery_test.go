package delivery

import (
	"context"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestWorkloadTemplateWhenAndIdentityMerge(t *testing.T) {
	raw := store.Row{
		"list_merge": "identity",
		"parameters": []store.Row{
			{"name": "enable_sidecar", "type": "boolean", "default": false},
			{"name": "enable_toleration", "type": "boolean", "default": true},
		},
		"objects": []store.Row{
			{
				"key":  "workload",
				"base": "workload",
				"yaml": `
spec:
  template:
    spec:
      containers:
        - name: ${container.name}
          env:
            - name: CONDITIONAL_ENV
              value: "active"
              $when: "params.enable_sidecar"
        - name: metrics-sidecar
          image: busybox:1.36
          $when: "params.enable_sidecar"
      tolerations:
        - key: dedicated
          operator: Equal
          value: erp
          effect: NoSchedule
          $when: "params.enable_toleration"
`,
			},
			{"key": "configmap", "base": "configmap", "yaml": ""},
			{"key": "secret", "base": "secret", "yaml": ""},
		},
	}
	tpl, err := DecodeWorkloadTemplate(raw)
	if err != nil {
		t.Fatalf("DecodeWorkloadTemplate failed: %v", err)
	}
	input := RenderInput{
		ServiceID: 1,
		Name:      "orders",
		Namespace: "erp-prod",
		Image:     "registry.example/org/orders:1.0.0",
		Spec:      store.Row{"workload": store.Row{"kind": "Deployment"}, "replicas": 2},
		Profile:   Defaults.Profile,
		Config:    store.Row{"env": []any{}, "secret_env": []any{}},
	}
	generated, err := Render(input)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	// Case 1: enable_sidecar=false, enable_toleration=true
	objs, _, err := tpl.Apply(input, generated, store.Row{"enable_sidecar": false, "enable_toleration": true})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	var dep store.Row
	for _, o := range objs {
		if o["x-swr-role"] != nil {
			t.Fatalf("x-swr-role leaked onto applied object %v", o["kind"])
		}
		if o["kind"] == "Deployment" {
			dep = o
		}
	}
	podSpec := store.Object(store.Object(store.Object(dep["spec"])["template"])["spec"])
	containers := store.Array(podSpec["containers"])
	if len(containers) != 1 {
		t.Fatalf("expected sidecar omitted when enable_sidecar=false, got %d containers", len(containers))
	}
	if len(store.Array(podSpec["tolerations"])) != 1 {
		t.Fatalf("expected toleration kept when enable_toleration=true, got %v", podSpec["tolerations"])
	}
	// Case 2: enable_sidecar=true, enable_toleration=false
	generated2, _ := Render(input)
	objs2, _, err := tpl.Apply(input, generated2, store.Row{"enable_sidecar": true, "enable_toleration": false})
	if err != nil {
		t.Fatalf("Apply (sidecar enabled) failed: %v", err)
	}
	for _, o := range objs2 {
		if o["kind"] == "Deployment" {
			dep = o
		}
	}
	podSpec2 := store.Object(store.Object(store.Object(dep["spec"])["template"])["spec"])
	if len(store.Array(podSpec2["containers"])) != 2 {
		t.Fatalf("expected sidecar included when enable_sidecar=true, got %d", len(store.Array(podSpec2["containers"])))
	}
	if len(store.Array(podSpec2["tolerations"])) != 0 {
		t.Fatalf("expected toleration omitted when enable_toleration=false, got %v", podSpec2["tolerations"])
	}
	// Case 3: Undeclared param in $when must fail decode.
	bad := store.Clone(raw)
	bad["objects"].([]store.Row)[0]["yaml"] = "metadata:\n  annotations:\n    a: b\n    $when: params.missing_flag\n"
	if _, err := DecodeWorkloadTemplate(bad); err == nil || !strings.Contains(err.Error(), "missing_flag") {
		t.Fatalf("expected undeclared $when param error, got %v", err)
	}
}

func TestResourceCheckBlocksHuaweiMetadataSSRF(t *testing.T) {
	err := CheckEndpoint(context.Background(), "redis", store.Row{"host": "100.125.1.10", "port": 6379})
	if err == nil || !strings.Contains(err.Error(), "元数据") {
		t.Fatalf("expected Huawei Cloud metadata IP 100.125.1.10 to be blocked, got err=%v", err)
	}
}

func TestConfigResolveSourcePriority(t *testing.T) {
	sets := []store.Row{
		{
			"name": "legacy-set", "kind": "env", "level": "default", "scope_type": "environment", "version": 1, "source_priority": 10,
			"entries": []any{store.Row{"key": "SHARED_KEY", "value": "from-legacy"}},
		},
		{
			"name": "catalog-set", "kind": "env", "level": "default", "scope_type": "environment", "version": 2, "source_priority": 100,
			"entries": []any{store.Row{"key": "SHARED_KEY", "value": "from-catalog"}},
		},
	}
	resolved, err := Resolve(sets, false)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	envs := store.Array(resolved["env"])
	if len(envs) != 1 || store.Object(envs[0])["value"] != "from-catalog" {
		t.Fatalf("expected higher source_priority to win, got %v", envs)
	}
}

func TestDUMappingAndDeliveryProfiles(t *testing.T) {
	if !ValidConfigDeliveryProfile(ConfigProfileSpringSecret) || !ValidConfigDeliveryProfile(ConfigProfileCNNCShared) {
		t.Fatal("standard delivery profiles must be valid")
	}
	if ValidConfigDeliveryProfile("unknown-profile") || ValidConfigDeliveryProfile("xac-v2-j2c") {
		t.Fatal("unsupported delivery profiles must be rejected")
	}
	if got := EffectiveConfigDeliveryProfile("", "cce-cnnc-shared"); got != ConfigProfileCNNCShared {
		t.Fatalf("expected env profile fallback, got %s", got)
	}
	if got := EffectiveConfigDeliveryProfile("cce-cnnc-shared", "swr-spring-secret"); got != ConfigProfileCNNCShared {
		t.Fatalf("expected service profile override, got %s", got)
	}
	if got := EffectiveConfigDeliveryProfile("xac-v2-j2c", ""); got != ConfigProfileSpringSecret {
		t.Fatalf("unsupported stored profile must fall back to the default, got %s", got)
	}
	if got := ResolveOriginDU("orders-service", ""); got != "orders-service" {
		t.Fatalf("ResolveOriginDU fallback failed, got %s", got)
	}
	// Entries come from XAC's standardDuToRealDuMap (SecretExportConstants).
	if len(StandardDuToRealDu) != 74 {
		t.Fatalf("XAC maps 74 standard DUs, got %d", len(StandardDuToRealDu))
	}
	for standard, real := range map[string]string{"hprod-item": "S_ITEM", "hah-ae-entryagent": "ae-entry-agent", "renter-m": "xsc-rm-service", "ops-common-service": "ops-common-service"} {
		if got := ResolveRealDU(standard, ""); got != real {
			t.Fatalf("expected XAC mapping %s->%s, got %s", standard, real, got)
		}
	}
	if got := ResolveRealDU("sip-btp", ""); got != "sip-btp" {
		t.Fatalf("unmapped DU keeps its own name, got %s", got)
	}
	if got := ResolveRealDU("hprod-item", "cnnc-item"); got != "cnnc-item" {
		t.Fatalf("explicit real DU must win, got %s", got)
	}
}

func TestEveryTemplateKindHasAnAPIPath(t *testing.T) {
	for kind := range workloadAPIs {
		obj := store.Row{"kind": kind, "metadata": store.Row{"namespace": "ns", "name": "x"}}
		if _, err := ObjectPath(obj); err != nil {
			t.Fatalf("template kind %s is accepted but cannot be applied or cleaned up: %v", kind, err)
		}
	}
	if _, ok := workloadAPIs["StatefulSet"]; ok {
		t.Fatal("StatefulSet is not a supported workload and must not be declared as a template object")
	}
}
