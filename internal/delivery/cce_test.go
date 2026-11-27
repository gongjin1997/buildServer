package delivery

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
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

func testGenerateCertPair(t *testing.T, cn string, notBefore, notAfter time.Time) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	return certPEM, keyPEM
}

func TestCCEGatewayProjectIDFallbackErrorHintsAndCertRotation(t *testing.T) {
	now := time.Now()
	ca1, _ := testGenerateCertPair(t, "cce-ca-1", now.Add(-time.Hour), now.Add(24*time.Hour))
	ca2, _ := testGenerateCertPair(t, "cce-ca-2", now.Add(-time.Hour), now.Add(24*time.Hour))
	leafCert, leafKey := testGenerateCertPair(t, "cce-client", now.Add(2*time.Minute), now.Add(24*time.Hour))

	var gotProjectHeader, gotAuthHeader, gotDuration string
	var endpoint, targetHost string
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/version" && r.Host == targetHost:
			gotProjectHeader = r.Header.Get("X-Project-Id")
			gotAuthHeader = r.Header.Get("Authorization")
			io.WriteString(w, `{"gitVersion":"v1.28.0"}`)
		case r.URL.Path == "/api/v3/projects/proj-1/clusters/cluster-ab/openapi":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"errorCode":"CCE.01400005","errorMessage":"secret-upstream-detail"}`)
		case r.URL.Path == "/api/v3/projects/proj-1/clusters/cluster-ab":
			io.WriteString(w, `{"metadata":{"uid":"cluster-ab","name":"ab"},"spec":{"version":"v1.28"},"status":{"phase":"Available","endpoints":[{"type":"Internal","url":"https://10.10.0.8:5443"}]}}`)
		case r.URL.Path == "/api/v3/projects/proj-1/clusters/cluster-ab/clustercert":
			var req struct {
				Duration int `json:"duration"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotDuration = strings.TrimSpace(string(rune('0' + req.Duration)))
			if req.Duration == -1 {
				gotDuration = "-1"
			}
			kube := map[string]any{
				"apiVersion":      "v1",
				"kind":            "Config",
				"current-context": "internal",
				"contexts":        []map[string]any{{"name": "internal", "context": map[string]any{"cluster": "internalCluster", "user": "user"}}},
				"clusters":        []map[string]any{{"name": "internalCluster", "cluster": map[string]any{"server": "https://10.10.0.8:5443", "certificate-authority-data": base64.StdEncoding.EncodeToString([]byte(ca1))}}},
				"users":           []map[string]any{{"name": "user", "user": map[string]any{"client-certificate-data": base64.StdEncoding.EncodeToString([]byte(leafCert)), "client-key-data": base64.StdEncoding.EncodeToString([]byte(leafKey))}}},
			}
			_ = json.NewEncoder(w).Encode(kube)
		case r.URL.Path == "/api/v3/projects/proj-1/clusters/bad-sig":
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"errorCode":"APIGW.0301","errorMessage":"private-token-leak"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()

	addr := peer.Listener.Addr().String()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, targetHost = "example.com:"+port, "cluster-ab.example.com:"+port
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw})
	cloud, err := NewCCEClient("https://"+endpoint, "proj-1", "fixture-ak", "fixture-sk", string(ca), false)
	if err != nil {
		t.Fatal(err)
	}
	cloud.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	kube, err := cloud.Gateway("Cluster-AB")
	if err != nil || kube.URL != "https://"+targetHost {
		t.Fatalf("Gateway lowercase host failed: url=%v err=%v", kube, err)
	}
	if _, err := kube.Do(t.Context(), http.MethodGet, "/version", nil); err != nil {
		t.Fatal(err)
	}
	if gotProjectHeader != "proj-1" || !strings.Contains(gotAuthHeader, "x-project-id") {
		t.Fatalf("Gateway 应注入并签名 X-Project-Id: header=%q auth=%q", gotProjectHeader, gotAuthHeader)
	}

	privateServer, err := cloud.PrivateServer(t.Context(), "cluster-ab")
	if err != nil || privateServer != "https://10.10.0.8:5443" {
		t.Fatalf("PrivateServer 应从 /openapi 404 回退到 /clusters/{id}: got=%q err=%v", privateServer, err)
	}

	cert, err := cloud.IssueCertificate(t.Context(), "cluster-ab", privateServer, -1)
	if err != nil || gotDuration != "-1" {
		t.Fatalf("IssueCertificate(-1) 应支持 5 分钟时钟偏移与 duration=-1: duration=%q err=%v", gotDuration, err)
	}

	rotated := cert
	rotated.CA = ca1 + "\n" + ca2
	if !rotated.SameTrustAs(cert) {
		t.Fatal("双 CA 轮换包包含原 CA 时 SameTrustAs 应返回 true")
	}
	unrelated := cert
	unrelated.CA = ca2
	if unrelated.SameTrustAs(cert) {
		t.Fatal("无关 CA 替换时 SameTrustAs 必须返回 false")
	}

	_, err = cloud.GetCluster(t.Context(), "bad-sig")
	if err == nil || !strings.Contains(err.Error(), "APIGW.0301") || !strings.Contains(err.Error(), "AK/SK 签名校验失败") || strings.Contains(err.Error(), "private-token-leak") {
		t.Fatalf("错误提示应映射已知 errorCode 且不泄露上游原文: %v", err)
	}
}

func TestCCERegionV11SigningAndFallback(t *testing.T) {
	if got := InferCCERegion("https://cce.ndc302-region-1.huaweicloud.cnnc.cn"); got != "ndc302-region-1" {
		t.Fatalf("InferCCERegion failed: got %q", got)
	}
	if got := InferCCERegion("https://cce.cn-north-4.myhuaweicloud.com:443/"); got != "cn-north-4" {
		t.Fatalf("InferCCERegion failed: got %q", got)
	}
	if got := InferCCERegion("https://10.0.0.1:5443"); got != "" {
		t.Fatalf("InferCCERegion IP should be empty: got %q", got)
	}

	var calls []string
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		calls = append(calls, auth)
		if r.Header.Get("X-Project-Id") != "proj-1" || r.Header.Get("X-Domain-Id") != "dom-123" {
			t.Errorf("missing X-Project-Id or X-Domain-Id: proj=%q dom=%q", r.Header.Get("X-Project-Id"), r.Header.Get("X-Domain-Id"))
		}
		if strings.HasPrefix(auth, "SDK-HMAC-SHA256 ") {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"errorCode":"CCE.01403001","errorMessage":"upstream-secret-forbidden"}`)
			return
		}
		if !strings.HasPrefix(auth, "V11-HMAC-SHA256 ") {
			t.Errorf("unexpected auth header: %q", auth)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		at, err := time.Parse(cceDateFormat, r.Header.Get("X-Sdk-Date"))
		if err != nil {
			t.Errorf("invalid X-Sdk-Date: %v", err)
		}
		payload, _ := io.ReadAll(r.Body)
		verifyReq := r.Clone(r.Context())
		if err := signCCERequestV11(verifyReq, payload, at, "fixture-ak", "fixture-sk", "ndc302-region-1", "cce"); err != nil || verifyReq.Header.Get("Authorization") != auth {
			t.Errorf("V11 signature mismatch: want=%q got=%q err=%v", verifyReq.Header.Get("Authorization"), auth, err)
		}
		if !strings.Contains(auth, "Credential=fixture-ak/") || !strings.Contains(auth, "/ndc302-region-1/cce") || !strings.Contains(auth, "x-project-id") || !strings.Contains(auth, "x-domain-id") {
			t.Errorf("V11 auth header missing scope or headers: %q", auth)
		}
		io.WriteString(w, `{"items":[{"metadata":{"uid":"c-1","name":"hcs-cluster"},"spec":{"version":"v1.28"},"status":{"phase":"Available"}}]}`)
	}))
	defer peer.Close()

	addr := peer.Listener.Addr().String()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	endpointURL := "https://cce.ndc302-region-1.huaweicloud.cnnc.cn:" + port
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw}))
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	// auto 模式：优先 SDK-HMAC-SHA256，收到 403 后自动回退 V11-HMAC-SHA256 并成功。
	autoClient, err := NewCCEClientWithOptions(endpointURL, "proj-1", "fixture-ak", "fixture-sk", ca, false, CCEClientOptions{DomainID: "dom-123"})
	if err != nil {
		t.Fatal(err)
	}
	if autoClient.Region() != "ndc302-region-1" {
		t.Fatalf("expected auto-inferred region ndc302-region-1, got %q", autoClient.Region())
	}
	autoTransport := autoClient.http.Transport.(*http.Transport)
	autoTransport.DialContext = dial
	autoTransport.TLSClientConfig.ServerName = "example.com"
	clusters, err := autoClient.Discover(t.Context())
	if err != nil || len(clusters) != 1 || clusters[0].Name != "hcs-cluster" {
		t.Fatalf("auto fallback to V11 failed: clusters=%v err=%v", clusters, err)
	}
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "SDK-HMAC-SHA256") || !strings.HasPrefix(calls[1], "V11-HMAC-SHA256") {
		t.Fatalf("expected SDK then V11 calls, got %d calls: %v", len(calls), calls)
	}

	// 显式 v11 模式：首包直接使用 V11-HMAC-SHA256。
	calls = nil
	v11Client, err := NewCCEClientWithOptions(endpointURL, "proj-1", "fixture-ak", "fixture-sk", ca, false, CCEClientOptions{DomainID: "dom-123", AuthAlgorithm: cceAuthV11})
	if err != nil {
		t.Fatal(err)
	}
	v11Transport := v11Client.http.Transport.(*http.Transport)
	v11Transport.DialContext = dial
	v11Transport.TLSClientConfig.ServerName = "example.com"
	if _, err := v11Client.Discover(t.Context()); err != nil {
		t.Fatalf("explicit v11 failed: %v", err)
	}
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "V11-HMAC-SHA256") {
		t.Fatalf("expected single V11 call, got %v", calls)
	}

	// 显式 sdk 模式：不回退，且返回 CCE.01403001 可操作提示且不泄露上游正文。
	sdkClient, err := NewCCEClientWithOptions(endpointURL, "proj-1", "fixture-ak", "fixture-sk", ca, false, CCEClientOptions{DomainID: "dom-123", AuthAlgorithm: cceAuthSDK})
	if err != nil {
		t.Fatal(err)
	}
	sdkTransport := sdkClient.http.Transport.(*http.Transport)
	sdkTransport.DialContext = dial
	sdkTransport.TLSClientConfig.ServerName = "example.com"
	_, err = sdkClient.Discover(t.Context())
	if err == nil || !strings.Contains(err.Error(), "CCE.01403001") || !strings.Contains(err.Error(), "Region") || !strings.Contains(err.Error(), "签名算法") || strings.Contains(err.Error(), "upstream-secret-forbidden") {
		t.Fatalf("expected safe actionable CCE.01403001 hint, got: %v", err)
	}
}
