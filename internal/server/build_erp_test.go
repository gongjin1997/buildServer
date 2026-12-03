package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	config "swr.local/swr-builder/internal/config"
	"sync/atomic"
	"testing"
	"time"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

func TestERPBuildPreviewAndWorker(t *testing.T) {
	s := testServer(t)
	ctx := t.Context()
	cookie := loginTest(t, s)
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		status, row, _ := call(t, s, method, path, body, cookie, true)
		if status != want {
			t.Fatalf("%s %s: %d != %d. %v", method, path, status, want, row)
		}
		return row
	}
	var rootGeneration atomic.Int64
	var rootRotated atomic.Bool
	root := erpTestRegistry(t, func(r *http.Request) bool {
		user, password, _ := r.BasicAuth()
		expected := "root-password"
		if rootRotated.Load() {
			expected = "rotated-after-queue"
		}
		return user == "source-reader" && password == expected
	}, func(*http.Request) (int64, int) { return rootGeneration.Load(), 2 }, func() []string { return []string{"8"} })

	stamp := filepath.Join(t.TempDir(), "pushed-tag")
	target := erpTestRegistry(t, func(r *http.Request) bool {
		user, password, _ := r.BasicAuth()
		return user == "target-reader" && password == "target-read-password"
	}, func(*http.Request) (int64, int) { return 15, 2 }, func() []string {
		if raw, err := os.ReadFile(stamp); err == nil {
			return []string{strings.TrimSpace(string(raw))}
		}
		return []string{"external-0.8.0"}
	})
	connection := func(name, address, tier, writer, readUser, readPassword string) store.Row {
		t.Helper()
		return hit("POST", "/api/registries", store.Row{"name": name, "server": address, "tiers": []string{tier}, "organization": "team", "username": writer, "password": "push-password", "pull_username": readUser, "pull_password": readPassword}, 200)
	}
	rootConnection := connection("基础镜像仓", root, "test", "source-writer", "source-reader", "root-password")
	_ = connection("同域备用凭据", root, "test", "source-writer", "other-reader", "other-password")
	targetConnection := connection("构建仓", target, "test", "target-writer", "target-reader", "target-read-password")
	prodConnection := connection("其他级别仓", target, "prod", "target-writer", "target-reader", "target-read-password")
	for _, connection := range []store.Row{targetConnection, prodConnection} {
		if _, err := s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,'team')", connection["id"]); err != nil {
			t.Fatal(err)
		}
	}
	rootImage := registryHost(root) + "/sdk/java:8"
	environmentConfig := func(code string) store.Row {
		return store.Row{"code": code, "name": code, "tier": "test", "erp_base_image": rootImage, "selections": store.Row{"swr": targetConnection["id"]}, "target_organization": "team"}
	}
	env := hit("POST", "/api/environments", environmentConfig("erp-test"), 200)
	config := environmentConfig("erp-other")
	config["erp_base_registry_id"] = rootConnection["id"]
	other := hit("POST", "/api/environments", config, 200)
	app := hit("POST", "/api/apps", store.Row{"name": "erp-orders", "project_id": 1, "repository": "orders", "build_profile": "legacy", "full_template": "FROM incorrect", "max_layers": 3}, 200)
	if app["build_profile"] != buildengine.ERPProfile || app["platform"] != "linux/arm64" || app["full_template"] != nil {
		t.Fatal(app)
	}
	basePath := "/api/apps/" + store.String(app["id"])
	options := hit("GET", basePath+"/build-targets?environment_id="+store.String(env["id"]), nil, 200)
	items := store.Array(options["items"])
	if len(items) != 1 || !store.Bool(store.Object(items[0])["default"]) || store.Object(items[0])["id"] != targetConnection["id"] {
		t.Fatal(options)
	}
	catalogPath := basePath + "/build-versions?environment_id=" + store.String(env["id"])
	catalog := hit("GET", catalogPath, nil, 200)
	if catalog["image_repo"] == nil || catalog["tags"] == nil || catalog["preview_token"] != nil {
		t.Fatal("未取得环境版本目录", catalog)
	}
	details := hit("GET", basePath+"/versions?environment_id="+store.String(env["id"]), nil, 200)
	if details["latest"] != "external-0.8.0" || len(store.Strings(details["tags"])) != 1 || details["items"] == nil || len(store.Array(details["items"])) != 0 {
		t.Fatal("版本应来自目标仓库，首次构建的兼容基线列表应为空", details)
	}
	_ = hit("POST", basePath+"/preview", store.Row{"environment_id": env["id"]}, 409)
	env = hit("PUT", "/api/environments/"+store.String(env["id"]), store.Row{"name": env["name"], "tier": "test", "base_version": env["version"], "erp_base_registry_id": rootConnection["id"]}, 200)
	if env["erp_base_registry_id"] != rootConnection["id"] || env["erp_base_registry_version"] != nil {
		t.Fatal(env)
	}
	s.Config.Build.MaxUploadMB = 8
	s.Config.Build.MaxConcurrent = 2
	s.Config.Build.TimeoutSeconds = 20
	filename := "服务 app.jar"
	artifact := testERPJar(t)
	jarDigest := fmt.Sprintf("sha256:%x", sha256.Sum256(artifact))
	preview := func(env any, tag string) store.Row {
		t.Helper()
		return hit("POST", basePath+"/preview", store.Row{"environment_id": env, "mode": "incremental", "tag": tag, "artifact": store.Row{"name": filename, "size": len(artifact)}}, 200)
	}
	first := preview(env["id"], "1.0.0")
	// FROM names the environment base image by its version; the digest read now is recorded for the worker's check.
	if first["base_image"] != rootImage || !strings.HasPrefix(store.String(first["dockerfile"]), "FROM "+rootImage+"\n") || !strings.HasPrefix(store.String(first["root_base_digest"]), "sha256:") {
		t.Fatal("ERP 构建应以版本引用基础镜像", first["base_image"], first["dockerfile"])
	}
	if first["registry_id"] != targetConnection["id"] || first["base_registry_id"] != rootConnection["id"] || first["mode"] != "full" ||
		!strings.Contains(store.String(first["dockerfile"]), `COPY --chown=nonroot:nonroot ["服务 app.jar","cnnc-erp-app.jar"]`) ||
		!strings.Contains(store.String(first["dockerfile"]), `CMD ["-jar","/app/cnnc-erp-app.jar"]`) || strings.Contains(store.String(first["dockerfile"]), "ENTRYPOINT") {
		t.Fatal(first)
	}
	rootGeneration.Store(1)
	values := store.Row{"app_id": app["id"], "environment_id": env["id"], "mode": "incremental", "tag": "1.0.0", "preview_token": first["preview_token"], "request_key": "erp-request-1"}
	upload := func(payload store.Row, name string, files [][]byte, want int) store.Row {
		t.Helper()
		status, row := erpTestUpload(s, cookie, payload, name, files)
		if status != want {
			t.Fatalf("上传 %d != %d. %v", status, want, row)
		}
		return row
	}
	upload(values, filename, [][]byte{artifact}, 409)
	upload(values, filename, [][]byte{artifact, artifact}, 400)
	upload(values, "app.zip", [][]byte{artifact}, 400)
	upload(values, "app.jar", [][]byte{[]byte("not a jar")}, 400)
	first = preview(env["id"], "1.0.0")
	values["preview_token"] = first["preview_token"]
	result := upload(values, filename, [][]byte{artifact}, 200)
	if replay := upload(values, filename, [][]byte{artifact}, 200); replay["id"] != result["id"] {
		t.Fatal(result, replay)
	}
	duplicate := store.Clone(values)
	duplicate["request_key"] = "erp-duplicate"
	upload(duplicate, filename, [][]byte{artifact}, 409)

	fake := filepath.Join(t.TempDir(), "docker-test")
	pullAuth := base64.StdEncoding.EncodeToString([]byte("source-reader:root-password"))
	pushAuth := base64.StdEncoding.EncodeToString([]byte("target-writer:push-password"))
	script := fmt.Sprintf(`#!/bin/sh
set -eu
case "$1" in
login) read -r password; test -n "$password" ;;
build)
  grep -F %q "$DOCKER_CONFIG/config.json" >/dev/null
  test "$BUILDKIT_NO_CLIENT_TOKEN" = 1
  grep -F %q Dockerfile >/dev/null
  test -f %q
  ;;
image) echo 'linux/arm64' ;;
push)
  grep -F %q "$DOCKER_CONFIG/config.json" >/dev/null
  printf '%%s\n' "${2##*:}" > %q
  printf 'digest: %s\n' 
  ;;
*) exit 3 ;;
esac
`, pullAuth, "FROM "+store.String(first["base_image"]), filename, pushAuth, stamp, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(store.JSON(store.Row{"config": store.Row{"digest": "sha256:config"}, "layers": []store.Row{nil, nil}, "generation": 15})+"\n"))))
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s.Config.Build.DockerBinary = fake
	hit("PUT", "/api/registries/"+store.String(rootConnection["id"]), store.Row{"base_version": rootConnection["version"], "pull_password": "rotated-after-queue"}, 200)
	job, err := s.claimBuild(ctx)
	if err != nil || store.Int(job["id"]) != store.Int(result["id"]) {
		t.Fatal(job, err)
	}
	s.executeBuild(ctx, job)
	done := hit("GET", "/api/jobs/"+store.String(result["id"]), nil, 200)
	if done["status"] != "success" || done["dockerfile"] != first["dockerfile"] || done["environment_id"] != env["id"] ||
		done["base_registry_version"] != rootConnection["version"] || store.Object(store.Array(done["files"])[0])["digest"] != jarDigest {
		log, _ := os.ReadFile(filepath.Join(s.Config.DataDir, "jobs", store.String(result["id"]), "build.log"))
		t.Fatalf("%v\n%s", done, log)
	}
	// 已入队任务保留历史凭据后，新预览自动使用轮换后的最新凭据。
	rootRotated.Store(true)
	catalog = hit("GET", catalogPath, nil, 200)
	candidates := store.Array(catalog["base_candidates"])
	if len(candidates) != 1 || store.Object(candidates[0])["tag"] != "1.0.0" {
		t.Fatal("兼容基线目录不正确", catalog)
	}
	inc := preview(env["id"], "1.0.1")
	if inc["mode"] != "incremental" || inc["base_job_id"] != result["id"] || inc["base_registry_id"] != targetConnection["id"] {
		t.Fatal(inc)
	}
	historicalJob := store.Row{
		"app_id": app["id"], "project_id": app["project_id"], "registry_id": targetConnection["id"],
		"environment_id": env["id"], "destination_repo": inc["image_repo"], "platform": inc["platform"],
		"root_base_digest": inc["root_base_digest"], "digest": "sha256:" + strings.Repeat("b", 64),
		"new_tag": "0.9.0", "build_profile": "erp", "status": "success", "created_at": now(),
	}
	if _, err := store.Insert(ctx, s.DB.SQL, "jobs", historicalJob); err != nil {
		t.Fatal(err)
	}
	if older := preview(env["id"], "1.0.1"); older["mode"] != "incremental" || older["base_job_id"] != result["id"] || older["base_tag"] != "1.0.0" || strings.Contains(store.JSON(older["notes"]), "较早") {
		t.Fatal(older)
	}
	if isolated := preview(other["id"], "1.0.2"); isolated["mode"] != "full" || !strings.Contains(store.JSON(isolated["notes"]), "没有可用") {
		t.Fatal(isolated)
	}
	if records := hit("GET", "/api/jobs?environment_id="+store.String(other["id"]), nil, 200); store.Int(records["total"]) != 0 {
		t.Fatal(records)
	}
	hit("PUT", basePath, store.Row{"name": app["name"], "max_layers": 2}, 200)
	if over := preview(env["id"], "1.0.3"); over["mode"] != "full" || !strings.Contains(store.JSON(over["notes"]), "层上限") {
		t.Fatal(over)
	}
	rootGeneration.Store(2)
	changed := preview(env["id"], "1.0.4")
	if changed["mode"] != "full" || !strings.Contains(store.JSON(changed["notes"]), "摘要已变化") {
		t.Fatal(changed)
	}
	historicalJob["root_base_digest"], historicalJob["new_tag"] = changed["root_base_digest"], "1.0.4"
	if _, err := store.Insert(ctx, s.DB.SQL, "jobs", historicalJob); err != nil {
		t.Fatal(err)
	}
	rootGeneration.Store(1)
	if restored := preview(env["id"], "1.0.5"); restored["mode"] != "full" || !strings.Contains(store.JSON(restored["notes"]), "摘要已变化") {
		t.Fatal("切回旧摘要的首次构建必须是全量", restored)
	}
	next := preview(env["id"], "2.0.0")
	statuses := make(chan int, 2)
	for _, key := range []string{"erp-concurrent-1", "erp-concurrent-2"} {
		go func() {
			values := store.Row{"app_id": app["id"], "environment_id": env["id"], "mode": "incremental", "tag": "2.0.0", "preview_token": next["preview_token"], "request_key": key}
			status, _ := erpTestUpload(s, cookie, values, filename, [][]byte{artifact})
			statuses <- status
		}()
	}
	a, b := <-statuses, <-statuses
	if !((a == 200 && b == 409) || (a == 409 && b == 200)) {
		t.Fatal("并发上传应该只接受一个版本", a, b)
	}
}

func erpTestRegistry(t *testing.T, auth func(*http.Request) bool, manifest func(*http.Request) (int64, int), tags func() []string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "/tags/list"):
			write(w, 200, store.Row{"tags": tags()})
		case strings.Contains(r.URL.Path, "/manifests/"):
			generation, count := manifest(r)
			layers := make([]store.Row, count)
			write(w, 200, store.Row{"config": store.Row{"digest": "sha256:config"}, "layers": layers, "generation": generation})
		case strings.Contains(r.URL.Path, "/blobs/"):
			write(w, 200, store.Row{"architecture": "arm64", "os": "linux"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func testERPJar(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	part, err := w.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write([]byte("Manifest-Version: 1.0\r\nMain-Class: Example\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func erpTestUpload(s *Server, cookie *http.Cookie, values store.Row, name string, artifacts [][]byte) (int, store.Row) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range values {
		_ = writer.WriteField(key, store.String(value))
	}
	for _, artifact := range artifacts {
		file, _ := writer.CreateFormFile("files", name)
		_, _ = file.Write(artifact)
	}
	_ = writer.Close()
	r := httptest.NewRequest("POST", "/api/builds", &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var result store.Row
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	return w.Code, result
}

func TestERPApplicationMigrationAndEnvironmentDefaults(t *testing.T) {
	s := testServer(t)
	ctx := t.Context()
	cookie := loginTest(t, s)
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		status, row, _ := call(t, s, method, path, body, cookie, true)
		if status != want {
			t.Fatalf("%s %s: %d != %d. %v", method, path, status, want, row)
		}
		return row
	}
	oldEnv, err := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "OLD", "name": "旧环境", "tier": "dev", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	oldPath := "/api/environments/" + store.String(oldEnv)
	old := hit("GET", oldPath, nil, 200)
	fresh := hit("POST", "/api/environments", store.Row{"code": "NEW", "name": "新环境", "tier": "test"}, 200)
	if old["erp_base_image"] != defaultERPBaseImage || fresh["erp_base_image"] != defaultERPBaseImage {
		t.Fatal(old, fresh)
	}
	hit("PUT", oldPath, store.Row{"name": old["name"], "tier": old["tier"], "base_version": old["version"], "erp_base_image": "registry.example/team/other:8"}, 200)
	if row := hit("GET", "/api/environments/"+store.String(fresh["id"]), nil, 200); row["erp_base_image"] != defaultERPBaseImage {
		t.Fatal(row)
	}
	ids := []int64{}
	for _, name := range []string{"迁移应用", "其他旧应用"} {
		id, err := store.Insert(ctx, s.DB.SQL, "apps", store.Row{"name": name, "project_id": 1, "data": store.JSON(store.Row{"repository": "old-app", "base_image": "registry.example/team/legacy:1", "extract_zip": true}), "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	job, err := store.Insert(ctx, s.DB.SQL, "jobs", store.Row{"project_id": 1, "app_id": ids[0], "status": "success", "dockerfile": "old snapshot", "created_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/apps/" + store.String(ids[0])
	input := hit("POST", path+"/build-migration/preview", nil, 200)
	if store.Object(input["before"])["extract_zip"] != true || store.Object(input["after"])["target_path"] != buildengine.ERPArtifactPath {
		t.Fatal(input)
	}
	hit("PUT", path, store.Row{"name": "迁移应用", "max_layers": 4}, 200)
	hit("POST", path+"/build-migration", store.Row{"checksum": input["checksum"]}, 409)
	input = hit("POST", path+"/build-migration/preview", store.Row{}, 200)
	got := hit("POST", path+"/build-migration", store.Row{"checksum": input["checksum"]}, 200)
	if got["build_profile"] != buildengine.ERPProfile || store.Int(got["max_layers"]) != 4 {
		t.Fatal(got)
	}
	if row := hit("GET", "/api/apps/"+store.String(ids[1]), nil, 200); row["build_profile"] != "legacy" {
		t.Fatal(row)
	}
	if row := hit("GET", "/api/jobs/"+store.String(job), nil, 200); row["dockerfile"] != "old snapshot" || row["build_profile"] != "legacy" {
		t.Fatal(row)
	}
}

func TestV2BuildCatalogReadsSlowTagList(t *testing.T) {
	if testing.Short() {
		t.Skip("exercises a registry slower than eight seconds")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/team/app/tags/list" {
			t.Errorf("unexpected registry request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(9 * time.Second):
			json.NewEncoder(w).Encode(map[string][]string{"tags": {"1.0.0"}})
		}
	}))
	defer srv.Close()
	registry := buildengine.NewRegistry(config.RegistryConfig{Server: srv.URL})
	registry.HTTP.Transport = srv.Client().Transport
	ctx, cancel := context.WithTimeout(context.Background(), buildCatalogTimeout)
	defer cancel()
	catalog, err := buildengine.VersionCatalog(ctx, registry, store.Row{"repository": "app", "platform": "linux/arm64", "initial_tag": "1.0.0"}, "team", nil)
	if err != nil {
		t.Fatal(err)
	}
	if tags := store.Strings(catalog["tags"]); len(tags) != 1 || tags[0] != "1.0.0" {
		t.Fatalf("unexpected registry tags %v", tags)
	}
}

// The worker checks that the base version in FROM still resolves to the digest recorded by the preview.
func TestERPBaseVersionCheckedBeforeBuild(t *testing.T) {
	s := testServer(t)
	var generation atomic.Int64
	root := erpTestRegistry(t, func(*http.Request) bool { return true }, func(*http.Request) (int64, int) { return generation.Load(), 2 }, func() []string { return []string{"8"} })
	pulling := s.current()
	pulling.Registry.Server, pulling.Registry.Insecure = root, true
	reference := registryHost(root) + "/sdk/java:8"
	digest, err := s.registryClient(pulling).ManifestDigest(t.Context(), "sdk/java", "8")
	if err != nil {
		t.Fatal(err)
	}
	job := store.Row{"base_image": reference, "root_base_digest": digest, "mode": "full"}
	if err := s.verifyERPBase(t.Context(), job, pulling); err != nil {
		t.Fatal(err)
	}
	generation.Store(1)
	if err := s.verifyERPBase(t.Context(), job, pulling); err == nil || !strings.Contains(err.Error(), "已指向其他镜像") {
		t.Fatal("基础镜像版本变化后应拒绝构建", err)
	}
	// A base pinned by digest in the environment needs no lookup.
	job["base_image"] = registryHost(root) + "/sdk/java@" + digest
	if err := s.verifyERPBase(t.Context(), job, pulling); err != nil {
		t.Fatal(err)
	}
}
