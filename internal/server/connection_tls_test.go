package server

import (
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

func TestRegistryConnectionProbeAndPinnedTLS(t *testing.T) {
	s := testServer(t)
	user := loginTest(t, s)
	const pushUsername, pullUsername = "region_project@push-fixture-ak", "region_project@pull-fixture-ak"
	const pushPassword, pullPassword = "fixture-push-password", "fixture-pull-password"
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/":
			w.WriteHeader(http.StatusOK)
		case "/v2/team/demo/tags/list":
			if u, p, ok := r.BasicAuth(); ok && u == pullUsername && p == pullPassword {
				fmt.Fprint(w, `{"tags":["v1"]}`)
				return
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	input := store.Row{"name": "测试仓库", "server": peer.URL, "insecure": true, "username": pushUsername,
		"password": pushPassword, "pull_username": pullUsername, "pull_password": pullPassword}
	status, strict, _ := call(t, s, http.MethodPost, "/api/registries", input, user, true)
	encoded := store.JSON(strict)
	if status != 200 || strict["insecure"] != false || strict["insecure_skip_tls_verify"] != false ||
		strict["username_masked"] != true || strict["pull_username_masked"] != true {
		t.Fatal("显式 HTTPS 应决定协议，公开账号使用脱敏显示", status)
	}
	for _, secret := range []string{pushUsername, pullUsername, pushPassword, pullPassword} {
		if strings.Contains(encoded, secret) {
			t.Fatal("仓库连接响应泄露登录凭据")
		}
	}
	path := "/api/registries/" + store.String(strict["id"])
	if status, result, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true); status != 502 || result["code"] != "REGISTRY_TLS" {
		t.Fatal("应报告脱敏的 TLS 错误类别", status, result)
	}
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw}))
	status, trusted, _ := call(t, s, http.MethodPut, path, store.Row{"base_version": strict["version"], "ca_pem": ca}, user, true)
	if status != 200 || trusted["ca_pem_set"] != true || trusted["ca_pem"] != nil || trusted["status"] != "unverified" {
		t.Fatal("保存仓库 CA 应重置测试状态并仅回显存在标志", status)
	}
	status, result, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true)
	if status != 200 || result["authenticated"] != false || result["status"] != "connected" || !strings.Contains(store.String(result["message"]), "匿名") {
		t.Fatal("匿名响应只应报告镜像仓库 API 可达", status, result)
	}
	status, latest, _ := call(t, s, http.MethodPut, path, store.Row{"base_version": trusted["version"], "name": "重命名测试仓库"}, user, true)
	if status != 200 || latest["ca_pem_set"] != true {
		t.Fatal("省略 CA 和账号应保留已保存配置", status)
	}
	for _, version := range []any{trusted["version"], latest["version"]} {
		pinned, err := s.connectionAt(t.Context(), strict["id"], version, registryPull)
		if err != nil || pinned.Registry.Username != pullUsername || pinned.Registry.Password != pullPassword {
			t.Fatal("拉取连接应沿用版本固定的拉取凭据", err)
		}
		tags, err := s.registryClient(pinned).Tags(t.Context(), "team/demo")
		if err != nil || strings.Join(tags, ",") != "v1" {
			t.Fatal("业务读取应使用和仓库探测相同的 CA", tags, err)
		}
	}
	old, err := s.connectionAt(t.Context(), strict["id"], strict["version"], registryPush)
	if err != nil || old.Registry.CAPEM != "" || old.Registry.InsecureSkipTLSVerify {
		t.Fatal("仓库历史连接应保留原 TLS 策略", err)
	}
}

func TestRegistryProbeRejectsStaleResultAndLegacy404(t *testing.T) {
	s := testServer(t)
	user := loginTest(t, s)
	requested, complete := make(chan struct{}, 1), make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested <- struct{}{}
		select {
		case <-complete:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer peer.Close()
	status, row, _ := call(t, s, http.MethodPost, "/api/registries", store.Row{"name": "并发测试仓库", "server": peer.URL, "insecure": false}, user, true)
	if status != 200 || row["insecure"] != true {
		t.Fatal("显式 HTTP 应决定协议", status, row)
	}
	path := "/api/registries/" + store.String(row["id"])
	result := make(chan int, 1)
	go func() {
		status, _, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true)
		result <- status
	}()
	select {
	case <-requested:
	case <-time.After(3 * time.Second):
		close(complete)
		t.Fatal("探测未访问隔离仓库")
	}
	status, _, _ = call(t, s, http.MethodPut, path, store.Row{"base_version": row["version"], "name": "新版本"}, user, true)
	close(complete)
	if status != 200 || <-result != 409 {
		t.Fatal("并发更新后，探测结果应按版本条件拒绝写入", status)
	}
	status, version, _ := call(t, s, http.MethodGet, path, nil, user, false)
	if status != 200 || version["status"] != "unverified" || version["last_test_at"] != nil {
		t.Fatal("旧版本探测不能更改新版本状态", status, version)
	}

	missing := httptest.NewServer(http.NotFoundHandler())
	defer missing.Close()
	if status, result, _ := call(t, s, http.MethodPut, "/api/system/settings", store.Row{"registry": store.Row{"server": missing.URL}}, user, true); status != 200 {
		t.Fatal("旧系统设置应仍能维护旧仓库", status, result)
	}
	if status, result, _ := call(t, s, http.MethodPost, "/api/system/registry/test", nil, user, true); status != 502 || result["code"] != "REGISTRY_ENDPOINT_NOT_FOUND" {
		t.Fatal("旧探测应使用相同语义报告上游 404", status, result)
	}
}

func TestRegistryRowProbeSelectsAvailableCredentials(t *testing.T) {
	s := testServer(t)
	user := loginTest(t, s)
	used := make(chan string, 4)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if username, password, ok := r.BasicAuth(); ok {
			used <- username
			if (username == "fixture-reader" || username == "fixture-writer") && password == "fixture-password" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer peer.Close()
	status, row, _ := call(t, s, http.MethodPost, "/api/registries", store.Row{"name": "凭据用途仓库", "server": peer.URL}, user, true)
	if status != 200 {
		t.Fatal(status, row)
	}
	path := "/api/registries/" + store.String(row["id"])
	status, result, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true)
	if status != 502 || result["code"] != "REGISTRY_AUTH_FAILED" || !strings.Contains(store.String(result["detail"]), "要求 Docker 登录凭据") || len(used) != 0 {
		t.Fatal("匿名无访问权时应报告凭据要求", status, result)
	}
	status, row, _ = call(t, s, http.MethodPut, path, store.Row{"base_version": row["version"], "pull_username": "fixture-reader", "pull_password": "fixture-password"}, user, true)
	if status != 200 {
		t.Fatal(status, row)
	}
	assertProbe := func(wantPurpose, wantAccount string) {
		t.Helper()
		status, result, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true)
		if status != 200 || result["authenticated"] != true || !strings.Contains(store.String(result["message"]), wantPurpose+"账号") {
			t.Fatal("探测应注明实际使用的凭据用途", status, result)
		}
		select {
		case account := <-used:
			if account != wantAccount {
				t.Fatal("探测选择的账号不正确")
			}
		default:
			t.Fatal("仓库未收到登录凭据")
		}
	}
	assertProbe("拉取", "fixture-reader")
	status, row, _ = call(t, s, http.MethodPut, path, store.Row{"base_version": row["version"], "username": "fixture-writer", "password": "fixture-password"}, user, true)
	if status != 200 {
		t.Fatal(status, row)
	}
	assertProbe("推送", "fixture-writer")
}

func TestGenericClusterTLSOptionsRetainCAAndPinnedVersion(t *testing.T) {
	s := testServer(t)
	user := loginTest(t, s)
	const token = "fixture-kubernetes-token"
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/version" {
			t.Error("原生 Kubernetes 请求应沿用保存的凭据和目标")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{"gitVersion":"v1.30.0"}`)
	}))
	defer peer.Close()
	kubeconfig := func(tlsSettings store.Row) string {
		tlsSettings["server"] = peer.URL
		return store.JSON(store.Row{
			"kind": "Config", "apiVersion": "v1", "current-context": "fixture",
			"clusters": []store.Row{{"name": "cluster", "cluster": tlsSettings}},
			"contexts": []store.Row{{"name": "fixture", "context": store.Row{"cluster": "cluster", "user": "user"}}},
			"users":    []store.Row{{"name": "user", "user": store.Row{"token": token}}},
		})
	}
	status, legacy, _ := call(t, s, http.MethodPost, "/api/clusters", store.Row{"name": "旧 kubeconfig", "kubeconfig": kubeconfig(store.Row{"insecure-skip-tls-verify": true})}, user, true)
	if status != 200 || legacy[clusterSkipTLSVerify] != true || strings.Contains(store.JSON(legacy), token) {
		t.Fatal("旧 kubeconfig 的跳过行为应兼容且不可回显凭据", status)
	}
	path := "/api/clusters/" + store.String(legacy["id"])
	_, env, _ := call(t, s, http.MethodPost, "/api/environments", store.Row{"name": "固定环境", "code": "pinned-fixture", "tier": "test"}, user, true)
	cid, eid := store.Int(legacy["id"]), store.Int(env["id"])
	if err := s.DB.Tx(t.Context(), func(tx *sql.Tx) error { return pinCluster(t.Context(), tx, eid, cid, false) }); err != nil {
		t.Fatal(err)
	}
	status, strict, _ := call(t, s, http.MethodPut, path, store.Row{"base_version": legacy["version"], clusterSkipTLSVerify: false}, user, true)
	if status != 200 || strict[clusterSkipTLSVerify] != false {
		t.Fatal("显式 false 应无需重传 kubeconfig 并恢复证书校验", status, strict)
	}
	if status, _, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true); status != 502 {
		t.Fatal("新版本应拒绝未受信自签证书", status)
	}
	latestClient, err := s.kubeForNamespace(t.Context(), store.Row{"cluster_id": cid, "environment_id": eid})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := latestClient.Do(t.Context(), http.MethodGet, "/version", nil); err == nil {
		t.Fatal("更新 TLS 校验策略后环境应默认立即生效最新配置")
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw})
	status, updated, _ := call(t, s, http.MethodPut, path, store.Row{"base_version": strict["version"], clusterSkipTLSVerify: true,
		"kubeconfig": kubeconfig(store.Row{"certificate-authority-data": base64.StdEncoding.EncodeToString(ca)})}, user, true)
	if status != 200 || updated[clusterSkipTLSVerify] != true {
		t.Fatal("已验证的 kubeconfig CA 应与连接级控制一起保存", status, updated)
	}
	status, updated, _ = call(t, s, http.MethodPut, path, store.Row{"base_version": updated["version"], clusterSkipTLSVerify: false}, user, true)
	if status != 200 || updated[clusterSkipTLSVerify] != false {
		t.Fatal("再次恢复证书校验失败", status, updated)
	}
	if status, _, _ := call(t, s, http.MethodPost, path+"/test", nil, user, true); status != 200 {
		t.Fatal("重新启用校验应继续使用存量 CA 与静态凭据", status)
	}
}
