package delivery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

func TestParseKubeconfigEmptyFieldsWhitespaceAndSNI(t *testing.T) {
	now := time.Now()
	caPEM, _ := testGenerateCertPair(t, "k8s-ca", now.Add(-time.Hour), now.Add(24*time.Hour))
	certPEM, keyPEM := testGenerateCertPair(t, "k8s-user", now.Add(-time.Hour), now.Add(24*time.Hour))
	wrapB64 := func(s string) string {
		raw := base64.StdEncoding.EncodeToString([]byte(s))
		return raw[:12] + " \n  " + raw[12:]
	}
	kubeconfig := `
apiVersion: v1
kind: Config
current-context: prod
clusters:
- name: c1
  cluster:
    server: https://10.0.0.10:6443/
    tls-server-name: kubernetes.default.svc
    certificate-authority: ""
    certificate-authority-data: "` + strings.ReplaceAll(wrapB64(caPEM), "\n", "\\n") + `"
users:
- name: u1
  user:
    exec: ""
    auth-provider: {}
    client-certificate-data: "` + strings.ReplaceAll(wrapB64(certPEM), "\n", "\\n") + `"
    client-key-data: "` + strings.ReplaceAll(wrapB64(keyPEM), "\n", "\\n") + `"
contexts:
- name: prod
  context:
    cluster: c1
    user: u1
`
	server, kind, creds, err := ParseKubeconfig(kubeconfig)
	if err != nil {
		t.Fatalf("ParseKubeconfig should tolerate empty exec/auth-provider and whitespace base64: %v", err)
	}
	if server != "https://10.0.0.10:6443" || kind != "client_cert" {
		t.Fatalf("unexpected server=%q kind=%q", server, kind)
	}
	if store.String(creds["tls_server_name"]) != "kubernetes.default.svc" {
		t.Fatalf("expected tls_server_name preserved, got %v", creds["tls_server_name"])
	}
	client, err := NewKubeClient(server, creds)
	if err != nil {
		t.Fatal(err)
	}
	tr := client.HTTP.Transport.(*http.Transport)
	if tr.TLSClientConfig.ServerName != "kubernetes.default.svc" {
		t.Fatalf("expected TLS ServerName propagated, got %q", tr.TLSClientConfig.ServerName)
	}
}

func TestKubeApplyUsesForceAndHPAHandover(t *testing.T) {
	var patches []string
	var handoverReplicas any
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/apis/apps/v1/namespaces/qa/deployments/demo":
			_ = json.NewEncoder(w).Encode(store.Row{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": store.Row{
					"name":            "demo",
					"namespace":       "qa",
					"uid":             "uid-1",
					"resourceVersion": "42",
					"labels":          store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/service": "7"},
					"managedFields": []any{
						store.Row{
							"manager": "swr-builder",
							"fieldsV1": store.Row{
								"f:spec": store.Row{"f:replicas": store.Row{}},
							},
						},
					},
				},
				"spec": store.Row{"replicas": 3},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/apis/apps/v1/namespaces/qa/deployments/demo":
			patches = append(patches, r.URL.RawQuery)
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(r.URL.RawQuery, "fieldManager=swr-builder-handover") {
				var doc store.Row
				_ = json.Unmarshal(body, &doc)
				handoverReplicas = store.Object(doc["spec"])["replicas"]
			}
			_ = json.NewEncoder(w).Encode(store.Row{"metadata": store.Row{"uid": "uid-1", "resourceVersion": "43"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &KubeClient{URL: srv.URL, HTTP: srv.Client()}
	desired := store.Row{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": store.Row{
			"name":      "demo",
			"namespace": "qa",
			"labels":    store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/service": "7"},
		},
		"spec": store.Row{"selector": store.Row{"matchLabels": store.Row{"app": "demo"}}},
	}
	if _, err := client.Apply(t.Context(), desired, false, false); err != nil {
		t.Fatal(err)
	}
	if len(patches) != 2 {
		t.Fatalf("expected handover PATCH + main SSA PATCH, got %v", patches)
	}
	if !strings.Contains(patches[0], "fieldManager=swr-builder-handover") || !strings.Contains(patches[0], "force=true") {
		t.Fatalf("first PATCH should handover replicas with force=true, got %q", patches[0])
	}
	if store.Int(handoverReplicas) != 3 {
		t.Fatalf("handover should preserve live replicas=3, got %v", handoverReplicas)
	}
	if !strings.Contains(patches[1], "fieldManager=swr-builder") || !strings.Contains(patches[1], "force=true") {
		t.Fatalf("second PATCH should apply with fieldManager=swr-builder&force=true, got %q", patches[1])
	}
}

func TestValidateApplyTargetSharedConfigMap(t *testing.T) {
	desired := store.Row{
		"kind": "ConfigMap",
		"metadata": store.Row{
			"name":      "shared-cfg",
			"namespace": "qa",
			"labels":    store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/shared": "true"},
		},
	}
	liveManagedShared := store.Row{
		"metadata": store.Row{"labels": store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/shared": "true"}},
	}
	if err := ValidateApplyTarget(liveManagedShared, desired, false); err != nil {
		t.Fatalf("managed shared ConfigMap should pass ValidateApplyTarget: %v", err)
	}
	liveServiceOwned := store.Row{
		"metadata": store.Row{"labels": store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/service": "99"}},
	}
	if err := ValidateApplyTarget(liveServiceOwned, desired, true); err == nil {
		t.Fatal("service-owned ConfigMap must not be overwritten by shared ConfigMap")
	}
	liveUnmanaged := store.Row{"metadata": store.Row{"labels": store.Row{}}}
	if err := ValidateApplyTarget(liveUnmanaged, desired, false); err == nil {
		t.Fatal("unmanaged ConfigMap should require adopt=true")
	}
	if err := ValidateApplyTarget(liveUnmanaged, desired, true); err != nil {
		t.Fatalf("unmanaged ConfigMap should succeed with adopt=true: %v", err)
	}
}

func TestCheckEndpointMultiHostAndLoopbackGuard(t *testing.T) {
	ln1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln1.Close()
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr1, addr2 := ln1.Addr().String(), ln2.Addr().String()

	t.Setenv("SWR_ALLOW_LOOPBACK_CHECK", "")
	if err := CheckEndpoint(context.Background(), "mqs", store.Row{"servers": addr1}); err == nil || !strings.Contains(err.Error(), "禁止探测") {
		t.Fatalf("loopback endpoint must be blocked by default, got %v", err)
	}

	t.Setenv("SWR_ALLOW_LOOPBACK_CHECK", "true")
	if err := CheckEndpoint(context.Background(), "mqs", store.Row{"servers": addr1 + ";" + addr2}); err != nil {
		t.Fatalf("multi-host endpoint check should pass when all listeners are open: %v", err)
	}
	// MQS has no default port: an address without one is reported by position before anything is dialed.
	if err := CheckEndpoint(context.Background(), "mqs", store.Row{"servers": addr1 + ";127.0.0.1"}); err == nil || !strings.Contains(err.Error(), "第 2 个服务端点缺少端口") {
		t.Fatalf("an MQS address without a port must be reported, got %v", err)
	}
	// MQS resources saved before 2026-12-07 kept the address in nameserver.
	if err := CheckEndpoint(context.Background(), "mqs", store.Row{"nameserver": addr1}); err != nil {
		t.Fatalf("legacy nameserver address should still be checked: %v", err)
	}

	_ = ln2.Close()
	// OLD-REL-19: the failing endpoint is named by position, never by the dialed address.
	if err := CheckEndpoint(context.Background(), "mqs", store.Row{"servers": addr1 + ";" + addr2}); err == nil || !strings.Contains(err.Error(), "第 2 个") || strings.Contains(err.Error(), addr2) {
		t.Fatalf("multi-host endpoint check should report the failing endpoint by position, got %v", err)
	}
}
