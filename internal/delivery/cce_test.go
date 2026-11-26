package delivery

import (
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

func TestCCESigningVector(t *testing.T) {
	// The canonical request is Huawei's published VPC example. The key is a local fixture.
	req, err := http.NewRequest(http.MethodGet, "https://service.region.example.com/v1/77b6a44cba5143ab91d13ab9a8ff44fd/vpcs?marker=13551d6b-755d-4757-b956-536f674975c0&limit=2", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	at, err := time.Parse(cceDateFormat, "20191115T033655Z")
	if err != nil {
		t.Fatal(err)
	}
	if err := signCCERequest(req, nil, at, "fixture-ak", "fixture-sk"); err != nil {
		t.Fatal(err)
	}
	const signature = "SDK-HMAC-SHA256 Access=fixture-ak, SignedHeaders=content-type;host;x-sdk-date, Signature=85d1ab6ff86609032ef08fe2e60744f6bad84074bcc74f466426ba5530687b31"
	if req.Header.Get("Authorization") != signature || req.Header.Get("X-Sdk-Date") != "20191115T033655Z" {
		t.Fatal("签名与标准请求的独立测试向量不匹配")
	}
}

func TestCCEGatewaySignsPinnedHostAndDryRun(t *testing.T) {
	var endpoint, targetHost string
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		at, err := time.Parse(cceDateFormat, r.Header.Get("X-Sdk-Date"))
		if err != nil {
			t.Error("请求缺少签名时间")
		}
		signed := r.Clone(r.Context())
		if err := signCCERequest(signed, payload, at, "fixture-ak", "fixture-sk"); err != nil || signed.Header.Get("Authorization") != r.Header.Get("Authorization") {
			t.Error("签名未覆盖实际发起的 HTTPS 请求")
		}
		switch {
		case r.URL.Path == "/api/v3/projects/project-id/clusters" && r.Host == endpoint:
			io.WriteString(w, `{"items":[{"metadata":{"uid":"cluster-id","name":"testcluster"},"spec":{"version":"v1.25"},"status":{"phase":"Available"}}]}`)
		case r.URL.Path == "/version" && r.Host == targetHost:
			io.WriteString(w, `{"gitVersion":"v1.25.0"}`)
		case r.URL.Path == "/apis/apps/v1/namespaces/qa/deployments/demo" && r.Host == targetHost && r.Method == http.MethodGet:
			http.NotFound(w, r)
		case r.URL.Path == "/apis/apps/v1/namespaces/qa/deployments/demo" && r.Host == targetHost && r.Method == http.MethodPatch:
			if r.URL.Query().Get("dryRun") != "All" || r.URL.Query().Get("fieldManager") != "swr-builder" || !strings.Contains(string(payload), `"name":"demo"`) {
				t.Error("网关预检应保留对象正文和 Kubernetes 查询参数")
			}
			if r.Header.Get("Content-Type") != "application/apply-patch+yaml" || r.TLS.ServerName != "cluster-id.example.com" {
				t.Error("网关应使用集群子域名完成 SNI 和签名，保留请求类型")
			}
			http.Error(w, `{"message":"dryRun unsupported with private-fixture"}`, 422)
		default:
			t.Errorf("意外的网关请求 %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	addr := peer.Listener.Addr().String()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, targetHost = "example.com:"+port, "cluster-id.example.com:"+port
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw})
	cloud, err := NewCCEClient("https://"+endpoint, "project-id", "fixture-ak", "fixture-sk", string(ca), false)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	cloud.http.Transport.(*http.Transport).DialContext = dial
	cluster, err := cloud.FindCluster(t.Context(), "cluster-id")
	if err != nil || cluster.Name != "testcluster" || cluster.Version != "v1.25" {
		t.Fatal("CCE 项目集群发现未读取官方响应元数据", err)
	}
	kube, err := cloud.Gateway(cluster.ID)
	if err != nil || kube.URL != "https://"+targetHost {
		t.Fatal("网关未固定包含目标集群 ID 的 HTTPS 地址", err)
	}
	if _, err := kube.Do(t.Context(), http.MethodGet, "/version", nil); err != nil {
		t.Fatal(err)
	}
	obj := store.Row{"kind": "Deployment", "metadata": store.Row{"namespace": "qa", "name": "demo"}}
	if err := kube.DryRunApply(t.Context(), obj, false); err == nil || !strings.Contains(err.Error(), "Deployment/demo") || !strings.Contains(err.Error(), "dryRun=All") || strings.Contains(err.Error(), "private-fixture") {
		t.Fatal("预检需要报告具体对象和能力缺口，并保留上游响应正文的私密性")
	}
	for _, skip := range []bool{false, true} {
		cloud, err := NewCCEClient("https://"+endpoint, "project-id", "fixture-ak", "fixture-sk", "", skip)
		if err != nil {
			t.Fatal(err)
		}
		cloud.http.Transport.(*http.Transport).DialContext = dial
		_, cloudErr := cloud.FindCluster(t.Context(), "cluster-id")
		kube, err := cloud.Gateway("cluster-id")
		if err != nil {
			t.Fatal(err)
		}
		_, gatewayErr := kube.Do(t.Context(), http.MethodGet, "/version", nil)
		if (cloudErr == nil) != skip || (gatewayErr == nil) != skip {
			t.Fatalf("未配置 CA 的云侧和网关应同时遵循显式证书校验选项，收到 %v, %v", cloudErr, gatewayErr)
		}
	}
}
