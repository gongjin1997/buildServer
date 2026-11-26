package server

import (
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// 现场顺序：同一连接旧版本 HTTP -> 当前 HTTPS -> 更新环境目标 -> 标签成功 -> 预览基础镜像。
func TestERPPreviewSharesRegistrySnapshotAndBuildCredentials(t *testing.T) {
	s := testServer(t)
	s.Config.Build.MaxUploadMB = 8
	cookie := loginTest(t, s)
	configuration := `{"architecture":"arm64","os":"linux","created":"2026-11-24T00:00:00Z","rootfs":{"type":"layers","diff_ids":[]}}`
	configDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(configuration)))
	manifest := fmt.Sprintf(`{"schemaVersion":2,"config":{"digest":%q},"layers":[]}`, configDigest)
	manifestDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(manifest)))
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/" {
			w.WriteHeader(200)
			return
		}
		user, password, _ := r.BasicAuth()
		if user != "fixture-builder" || password != "fixture-password" {
			w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
			w.WriteHeader(401)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/tags/list"):
			fmt.Fprint(w, `{"tags":["1.0.0"]}`)
		case strings.Contains(r.URL.Path, "/manifests/"):
			w.Header().Set("Docker-Content-Digest", manifestDigest)
			fmt.Fprint(w, manifest)
		case strings.Contains(r.URL.Path, "/blobs/"):
			fmt.Fprint(w, configuration)
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	hit := func(method, path string, body any) store.Row {
		t.Helper()
		code, result, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatal(method, path, code, result)
		}
		return result
	}
	host := registryHost(peer.URL)
	reg := hit("POST", "/api/registries", store.Row{"name": "同源构建仓库", "server": host, "insecure": true, "timeout": 1,
		"username": "fixture-builder", "password": "fixture-password", "tiers": []string{"test"}})
	if _, err := s.DB.Exec(t.Context(), "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,'team')", reg["id"]); err != nil {
		t.Fatal(err)
	}
	env := hit("POST", "/api/environments", store.Row{"code": "build-context", "name": "构建环境", "tier": "test", "erp_base_image": host + "/sdk/java:8",
		"erp_base_registry_id": reg["id"], "erp_base_registry_version": reg["version"], "selections": store.Row{"swr": reg["id"]}, "target_organization": "team"})
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw}))
	reg = hit("PUT", "/api/registries/"+store.String(reg["id"]), store.Row{"base_version": reg["version"], "insecure": false, "ca_pem": ca})
	requestPath := "/api/environments/" + store.String(env["id"]) + "/resource-request"
	request := hit("GET", requestPath, nil)
	hit("PUT", requestPath, store.Row{"base_version": request["version"], "entries": []any{}, "selections": request["selections"], "refresh_versions": store.Row{"swr": true}, "target_organization": "team"})
	app := hit("POST", "/api/apps", store.Row{"name": "同源构建应用", "repository": "orders", "project_id": 1})
	appPath := "/api/apps/" + store.String(app["id"])
	versions := hit("GET", appPath+"/build-versions?environment_id="+store.String(env["id"]), nil)
	if versions["latest"] != "1.0.0" {
		t.Fatal(versions)
	}
	jar := testERPJar(t)
	plan := hit("POST", appPath+"/preview", store.Row{"environment_id": env["id"], "artifact": store.Row{"name": "orders.jar", "size": len(jar)}})
	if plan["registry_version"] != reg["version"] || plan["root_registry_version"] != reg["version"] || plan["base_registry_version"] != reg["version"] || plan["mode"] != "full" || plan["preview_token"] == "" {
		t.Fatal("tags, source image and preview must use the same build connection", plan)
	}
	// 构建可以沿用单一账号，但集群拉取配置仍不能取得推送口令。
	pull, err := s.connectionAt(t.Context(), reg["id"], reg["version"], registryPull)
	if err != nil || pull.Registry.Password != "" {
		t.Fatal("build fallback leaked into deployment credentials", err)
	}
	code, queued := erpTestUpload(s, cookie, store.Row{"app_id": app["id"], "environment_id": env["id"], "preview_token": plan["preview_token"], "request_key": "same-snapshot-upload"}, "orders.jar", [][]byte{jar})
	if code != 200 {
		t.Fatal("enqueue did not verify the same source snapshot", code, queued)
	}
	job := hit("GET", "/api/jobs/"+store.String(queued["id"]), nil)
	if job["base_registry_version"] != reg["version"] || job["registry_version"] != reg["version"] || job["dockerfile"] != plan["dockerfile"] {
		t.Fatal(job)
	}
	hit("PUT", "/api/registries/"+store.String(reg["id"]), store.Row{"base_version": reg["version"], "password": "rotated-after-enqueue"})
	frozen, err := s.connectionAt(t.Context(), job["base_registry_id"], job["base_registry_version"], registryBuildRead)
	if err != nil || frozen.Registry.Password != "fixture-password" {
		t.Fatal("queued source credentials were not immutable", err)
	}
}
