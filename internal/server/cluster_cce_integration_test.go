package server

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const (
	fixtureCCENamespace = "cce-test"
	fixtureCCEAK        = "local-fixture-access-id"
	fixtureCCESK        = "local-fixture-secret-key"
)

type cceTestPeer struct {
	cloud, primary, other *httptest.Server
	primaryRequests       atomic.Int32
	otherRequests         atomic.Int32
	issueRequests         atomic.Int32
	disabledReview        atomic.Bool
	differentPrivate      atomic.Bool
	wrongServerCA         atomic.Bool
}

func newCCETestPeer(t *testing.T) *cceTestPeer {
	t.Helper()
	peer := new(cceTestPeer)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture-cce-client"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(certPEM) {
		t.Fatal("invalid test client CA")
	}
	startKubernetes := func(counter *atomic.Int32) *httptest.Server {
		kube := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			if len(r.TLS.PeerCertificates) == 0 || r.Header.Get("Authorization") != "" {
				t.Error("CCE direct should use mTLS without forwarding cloud credentials")
			}
			response := store.Row{}
			switch {
			case r.Method == "GET" && r.URL.Path == "/version":
				response["gitVersion"] = "v1.25.0"
			case r.Method == "GET" && r.URL.Path == "/api/v1/namespaces/"+fixtureCCENamespace:
				response["metadata"] = store.Row{"name": fixtureCCENamespace}
			case r.Method == "POST" && r.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
				if peer.disabledReview.Load() {
					http.NotFound(w, r)
					return
				}
				var review store.Row
				if err := json.NewDecoder(r.Body).Decode(&review); err != nil || store.Object(store.Object(review["spec"])["resourceAttributes"])["namespace"] != fixtureCCENamespace {
					t.Error("权限预检应限定于用户选择的命名空间")
				}
				response["status"] = store.Row{"allowed": true}
			default:
				t.Errorf("意外的 Kubernetes 请求 %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(response)
		}))
		kube.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clientCAs}
		kube.StartTLS()
		t.Cleanup(kube.Close)
		return kube
	}
	peer.primary = startKubernetes(&peer.primaryRequests)
	peer.other = startKubernetes(&peer.otherRequests)
	peer.cloud = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "SDK-HMAC-SHA256 Access="+fixtureCCEAK+",") || r.Header.Get("X-Sdk-Date") == "" || r.Header.Get("X-Auth-Token") != "" {
			t.Error("云侧请求应使用 AK/SK 签名")
			w.WriteHeader(401)
			return
		}
		const projects = "/api/v3/projects/project-fixture/clusters"
		if r.Method == http.MethodGet && r.URL.Path == projects {
			json.NewEncoder(w).Encode(store.Row{"items": []store.Row{
				{"metadata": store.Row{"uid": "cluster-a", "name": "本地集群 A"}},
				{"metadata": store.Row{"uid": "cluster-b", "name": "本地集群 B"}},
			}})
			return
		}
		segments := strings.Split(strings.TrimPrefix(r.URL.Path, projects+"/"), "/")
		if len(segments) != 2 || (segments[0] != "cluster-a" && segments[0] != "cluster-b") {
			t.Errorf("意外的 CCE 云请求 %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		server := peer.primary
		if segments[0] == "cluster-b" || peer.differentPrivate.Load() {
			server = peer.other
		}
		if segments[1] == "openapi" && r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(store.Row{"status": store.Row{"privateEndpoint": server.URL, "publicEndpoint": "https://public.example"}})
			return
		}
		if segments[1] != "clustercert" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		peer.issueRequests.Add(1)
		var body store.Row
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || store.Int(body["duration"]) != 30 {
			t.Error("应以 JSON 提交固定的 CCE 证书有效期")
		}
		enc := base64.StdEncoding.EncodeToString
		ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
		if peer.wrongServerCA.Load() {
			ca = certPEM
		}
		json.NewEncoder(w).Encode(store.Row{
			"kind": "Config", "apiVersion": "v1", "current-context": "external",
			"clusters": []store.Row{
				{"name": "externalCluster", "cluster": store.Row{"server": "https://public.example", "insecure-skip-tls-verify": true}},
				{"name": "internalCluster", "cluster": store.Row{"server": server.URL, "certificate-authority-data": enc(ca)}},
			},
			"contexts": []store.Row{
				{"name": "external", "context": store.Row{"cluster": "externalCluster", "user": "user"}},
				{"name": "internal", "context": store.Row{"cluster": "internalCluster", "user": "user"}},
			},
			"users": []store.Row{{"name": "user", "user": store.Row{"client-certificate-data": enc(certPEM), "client-key-data": enc(keyPEM)}}},
		})
	}))
	t.Cleanup(peer.cloud.Close)
	return peer
}

func (p *cceTestPeer) options() store.Row {
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.cloud.Certificate().Raw})
	return store.Row{"cce_endpoint": p.cloud.URL, "cce_project_id": "project-fixture", "cce_ak": fixtureCCEAK, "cce_sk": fixtureCCESK, "cce_endpoint_ca": string(ca)}
}

func TestCCESkipTLSVerifyForDiscoveryAndDirectSnapshots(t *testing.T) {
	s := testServer(t)
	user := loginTest(t, s)
	peer := newCCETestPeer(t)
	peer.wrongServerCA.Store(true)
	input := peer.options()
	delete(input, "cce_endpoint_ca")
	discover := "/api/clusters/cce/discover"
	if status, _, _ := call(t, s, http.MethodPost, discover, input, user, true); status != 502 {
		t.Fatal("CCE 发现默认校验证书", status)
	}
	input[clusterSkipTLSVerify] = true
	if status, result, _ := call(t, s, http.MethodPost, discover, input, user, true); status != 200 || len(store.Array(result["items"])) != 2 {
		t.Fatal("对本连接启用后应通过 CCE 发现", status)
	}
	input["provider"], input["access_mode"], input["name"], input["cce_cluster_id"] = clusterCCE, cceDirect, "CCE 测试连接", "cluster-a"
	status, saved, _ := call(t, s, http.MethodPost, "/api/clusters", input, user, true)
	if status != 200 || !store.Bool(saved[clusterSkipTLSVerify]) || saved["cce_ak"] != nil || saved["credential_encrypted"] != nil {
		t.Fatal("CCE 应只公开校验设置与连接元数据", status)
	}
	path := "/api/clusters/" + store.String(saved["id"])
	status, result, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true)
	if status != 200 || !store.Bool(result["ok"]) || peer.primaryRequests.Load() == 0 {
		t.Fatal("CCE 云侧与直连数据面应在相同 TLS 选项下通过真实 mTLS", status, result)
	}
	original, err := s.get(t.Context(), "clusters", store.Int(saved["id"]))
	if err != nil {
		t.Fatal(err)
	}
	status, checked, _ := call(t, s, http.MethodPut, path, store.Row{"base_version": saved["version"], "name": "重命名"}, user, true)
	if status != 200 || !store.Bool(checked[clusterSkipTLSVerify]) {
		t.Fatal("省略校验字段应沿用已保存选项", status)
	}
	status, updated, _ := call(t, s, http.MethodPut, path, store.Row{"base_version": checked["version"], clusterSkipTLSVerify: false}, user, true)
	if status != 200 || updated[clusterSkipTLSVerify] != false || updated["status"] != "unverified" || peer.issueRequests.Load() != 1 {
		t.Fatal("只修改校验选项应独立保存并重置测试状态", status, updated)
	}
	status, result, _ = call(t, s, http.MethodPost, path+"/test", nil, user, true)
	if status != 200 || result["ok"] != false || result["status"] != "error" {
		t.Fatal("重新启用校验后应暴露证书错误", status, result)
	}
	pinned, err := s.kubeForClusterCredential(t.Context(), store.String(original["server"]), store.String(original["credential_encrypted"]), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pinned.Do(t.Context(), http.MethodGet, "/version", nil); err != nil {
		t.Fatal("历史快照的 TLS 策略及 mTLS 凭据应保持原值", err)
	}
}

func TestCCEDirectCertificateRenewalKeepsTarget(t *testing.T) {
	peer := newCCETestPeer(t)
	conn, cloud, err := cceInput(peer.options(), cceConnection{})
	if err != nil {
		t.Fatal(err)
	}
	conn.Mode, conn.ClusterID, conn.CertDays = cceDirect, "cluster-a", 30
	private, err := cloud.PrivateServer(t.Context(), conn.ClusterID)
	if err != nil {
		t.Fatal(err)
	}
	conn.Certificate, err = cloud.IssueCertificate(t.Context(), conn.ClusterID, private, conn.CertDays)
	if err != nil || conn.Certificate.Server != peer.primary.URL {
		t.Fatal("应使用固定 CCE 私网地址与 internal context", err)
	}
	conn.Certificate.ExpiresAt = time.Now().Add(-time.Hour)
	s := &Server{}
	for range 2 {
		kube, err := s.kubeForCCE(t.Context(), private, "pinned-test-key", conn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := kube.Do(t.Context(), http.MethodGet, "/version", nil); err != nil {
			t.Fatal("续期证书应建立真实 mTLS 连接", err)
		}
	}
	if peer.issueRequests.Load() != 2 || peer.primaryRequests.Load() != 2 {
		t.Fatal("同一个固定直连快照仅应续期一次")
	}
	peer.differentPrivate.Store(true)
	// Another pinned snapshot of the same cluster and server shares the renewal instead of issuing again (OLD-REL-17).
	if _, err := s.kubeForCCE(t.Context(), private, "different-pinned-test-key", conn); err != nil || peer.issueRequests.Load() != 2 {
		t.Fatal("同一集群的其他快照应共用已续期证书", err, peer.issueRequests.Load())
	}
	// A renewal never switches to a changed API server.
	fresh := &Server{}
	if _, err := fresh.kubeForCCE(t.Context(), private, "different-pinned-test-key", conn); err == nil || !strings.Contains(err.Error(), "私网地址已变更") || peer.otherRequests.Load() != 0 {
		t.Fatal("续期不应切换到已变更的 API Server")
	}
}

func TestCCEGatewayReportsMissingVersionAndTestsCoreAPI(t *testing.T) {
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			http.NotFound(w, r)
		case "/api/v1":
			json.NewEncoder(w).Encode(store.Row{"kind": "APIResourceList", "groupVersion": "v1"})
		default:
			t.Errorf("意外的 Kubernetes 请求 %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	kube := &delivery.KubeClient{URL: peer.URL, HTTP: peer.Client()}
	check := checkCCEKubernetes(t.Context(), kube, true)
	if check.Status != "passed" || !strings.Contains(check.Message, "未提供 Kubernetes GET /version") {
		t.Fatal("应区分 /version 能力缺口与 Kubernetes 核心 API 连通性", check)
	}
}

func TestCCEDirectConnectionRoutesAndSnapshots(t *testing.T) {
	s := testServer(t)
	user, ctx := loginTest(t, s), t.Context()
	peer := newCCETestPeer(t)
	input := peer.options()
	post := func(path string, body store.Row) store.Row {
		t.Helper()
		status, result, _ := call(t, s, http.MethodPost, path, body, user, true)
		payload := store.JSON(result)
		if strings.Contains(payload, fixtureCCEAK) || strings.Contains(payload, fixtureCCESK) || strings.Contains(payload, "enc:v2:") || strings.Contains(payload, "PRIVATE KEY") || strings.Contains(payload, "BEGIN CERTIFICATE") {
			t.Fatalf("%s 公开响应包含连接凭据", path)
		}
		if status != 200 {
			t.Fatal(path, status, result)
		}
		return result
	}
	if discovered := store.Array(post("/api/clusters/cce/discover", input)["items"]); len(discovered) != 2 || store.Object(discovered[0])["id"] != "cluster-a" {
		t.Fatal("应返回项目实际发现的集群")
	}
	input["provider"], input["access_mode"], input["name"], input["cce_cluster_id"] = clusterCCE, cceDirect, "CCE 本地测试", "absent"
	if status, _, _ := call(t, s, http.MethodPost, "/api/clusters", input, user, true); status != 422 {
		t.Fatal("应拒绝项目中不存在的集群", status)
	}
	input["cce_cluster_id"] = "cluster-a"
	cluster := post("/api/clusters", input)
	clusterID := store.Int(cluster["id"])
	clusterPath := "/api/clusters/" + store.String(clusterID)
	if cluster["server"] != peer.primary.URL || cluster["cce_project_id"] != "project-fixture" || !store.Bool(cluster["cce_credentials_set"]) || !store.Bool(cluster["cce_endpoint_ca_set"]) {
		t.Fatal("直连连接应保存所选项目、集群及已配置凭据的状态")
	}
	stored, err := s.get(ctx, "clusters", clusterID)
	if err != nil || !strings.HasPrefix(store.String(stored["credential_encrypted"]), "enc:v2:") {
		t.Fatal("CCE AK/SK、私有 CA 和客户端证书只能持久化到密文", err)
	}
	result := post(clusterPath+"/test", store.Row{"namespace": fixtureCCENamespace})
	checks := store.Array(result["checks"])
	if !store.Bool(result["ok"]) || len(checks) != 4 || store.Object(checks[2])["status"] != "passed" || store.Object(checks[3])["status"] != "skipped" {
		t.Fatal("命名空间 RBAC 和实际清单 Dry-run 应独立显示", result)
	}
	peer.disabledReview.Store(true)
	result = post(clusterPath+"/test", store.Row{"namespace": fixtureCCENamespace})
	checks = store.Array(result["checks"])
	if store.Bool(result["ok"]) || result["status"] != "connected" || len(checks) != 4 || store.Object(checks[2])["status"] != "unsupported" {
		t.Fatal("数据面连通并不代表支持命名空间权限预检", result)
	}
	env := post("/api/environments", store.Row{"name": "CCE 准备测试", "code": "cce-fixture", "tier": "test"})
	ns := post("/api/namespaces", store.Row{"name": fixtureCCENamespace, "cluster_id": clusterID, "environment_id": env["id"]})
	project := post("/api/projects", store.Row{"name": "CCE 项目", "slug": "cce-project"})
	release, err := store.Insert(ctx, s.DB.SQL, "deployments", store.Row{"project_id": project["id"], "namespace_id": ns["id"], "status": "queued", "image": "local.example/test:test", "created_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/environments/" + store.String(env["id"]) + "/preparations"
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(store.JSON(store.Row{"namespace_id": ns["id"], "secret_mode": "namespace"})))
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Header.Set("Idempotency-Key", "test-cce-preparation")
	r.AddCookie(user)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "enc:v2:") {
		t.Fatal("准备任务应存储密文目标且响应不回显", w.Code)
	}
	if err := s.DB.Tx(ctx, func(tx *sql.Tx) error { return s.pinDeploymentCluster(ctx, tx, release, ns, nil, nil) }); err != nil {
		t.Fatal(err)
	}
	status, changed, _ := call(t, s, http.MethodPut, clusterPath, store.Row{"base_version": cluster["version"], "cce_cluster_id": "cluster-b"}, user, true)
	if status != 200 || changed["server"] != peer.other.URL {
		t.Fatal("更新集群连接应可重新选择其他项目内目标", status)
	}
	if err := s.DB.Tx(ctx, func(tx *sql.Tx) error { return pinCluster(ctx, tx, store.Int(env["id"]), clusterID, true) }); err != nil {
		t.Fatal(err)
	}
	updated, err := s.kubeForNamespace(ctx, ns)
	if err != nil || updated.URL != peer.other.URL {
		t.Fatal("重新固定环境连接后应使用新版本", err)
	}
	pinned, err := s.deploymentKube(ctx, ns, release)
	if err != nil || pinned.URL != peer.primary.URL {
		t.Fatal("已排队发布仍须使用原有固定集群", err)
	}
	previousTarget := store.Row{"cluster": store.Digest(pinned.URL), "cce_target": pinned.CCETarget}
	if err := s.DB.Tx(ctx, func(tx *sql.Tx) error { return s.pinDeploymentCluster(ctx, tx, release, ns, nil, previousTarget) }); err == nil || !strings.Contains(err.Error(), "接管的集群连接目标已变更") {
		t.Fatal("目标变更后应在接管任务排队前要求重新分析", err)
	}
	before := peer.primaryRequests.Load()
	if err := s.advancePreparation(ctx); err != nil {
		t.Fatal(err)
	}
	if peer.primaryRequests.Load() <= before || peer.otherRequests.Load() != 0 {
		t.Fatal("已排队准备任务应使用原有固定集群")
	}
}

// OLD-REL-17: after a restart, a certificate renewed earlier and saved on the cluster record serves old snapshots
// of the same cluster without asking CCE to issue another one.
func TestCCEDirectRenewedCertificateSurvivesRestart(t *testing.T) {
	peer := newCCETestPeer(t)
	conn, cloud, err := cceInput(peer.options(), cceConnection{})
	if err != nil {
		t.Fatal(err)
	}
	conn.Mode, conn.ClusterID, conn.CertDays = cceDirect, "cluster-a", 30
	private, err := cloud.PrivateServer(t.Context(), conn.ClusterID)
	if err != nil {
		t.Fatal(err)
	}
	if conn.Certificate, err = cloud.IssueCertificate(t.Context(), conn.ClusterID, private, conn.CertDays); err != nil {
		t.Fatal(err)
	}
	renewed := conn
	stale := conn
	stale.Certificate.ExpiresAt = time.Now().Add(-time.Hour)
	s := testServer(t)
	cipher, err := s.Box.Encrypt(store.JSON(renewed))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Insert(t.Context(), s.DB.SQL, "clusters", store.Row{"name": "cce-restart", "provider": clusterCCE, "access_mode": cceDirect, "cce_cluster_id": "cluster-a",
		"server": private, "auth_type": "cce_ak_sk", "credential_encrypted": cipher, "created_at": now(), "updated_at": now()}); err != nil {
		t.Fatal(err)
	}
	issued := peer.issueRequests.Load()
	kube, err := s.kubeForCCE(t.Context(), private, "snapshot-from-an-old-release", stale)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kube.Do(t.Context(), http.MethodGet, "/version", nil); err != nil {
		t.Fatal("the persisted certificate opens a real mTLS connection", err)
	}
	if peer.issueRequests.Load() != issued {
		t.Fatal("no new certificate is issued while the persisted renewal is valid")
	}
}
