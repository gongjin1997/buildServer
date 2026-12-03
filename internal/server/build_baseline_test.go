package server

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestERPBaselineUsesRegistryVersionRulesAndCurrentTags(t *testing.T) {
	s := testServer(t)
	s.Config.Build.MaxUploadMB = 1
	cookie := loginTest(t, s)
	var changed, removed atomic.Bool
	var reads atomic.Int64
	manifests, blobs, digests := map[string]string{}, map[string]string{}, map[string]string{}
	for tag, created := range map[string]string{"8": "2026-01-01T00:00:00Z", "1.9.0": "2026-11-25T00:00:00Z", "1.10.0": "2026-11-24T00:00:00Z", "changed": "2026-11-26T00:00:00Z"} {
		cfg := store.JSON(store.Row{"architecture": "arm64", "os": "linux", "created": created})
		configDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(cfg)))
		body := store.JSON(store.Row{"schemaVersion": 2, "config": store.Row{"digest": configDigest}, "layers": []store.Row{{"size": 1}, {"size": 2}}})
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
		manifests[tag], manifests[digest], blobs[configDigest], digests[tag] = body, body, cfg, digest
	}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		switch {
		case strings.HasSuffix(r.URL.Path, "/tags/list"):
			tags := []string{"1.9.0", "1.10.0"}
			if removed.Load() {
				tags = tags[:1]
			}
			write(w, 200, store.Row{"tags": tags})
		case strings.Contains(r.URL.Path, "/manifests/"):
			ref := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
			if ref == "1.10.0" && changed.Load() {
				ref = "changed"
			}
			body := manifests[ref]
			if body == "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Docker-Content-Digest", fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))))
			fmt.Fprint(w, body)
		case strings.Contains(r.URL.Path, "/blobs/"):
			fmt.Fprint(w, blobs[r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]])
		default:
			http.NotFound(w, r)
		}
	}))
	defer peer.Close()
	hit := func(method, path string, input store.Row, expected int) store.Row {
		t.Helper()
		status, result, _ := call(t, s, method, path, input, cookie, true)
		if status != expected {
			t.Fatal(method, path, status, result)
		}
		return result
	}
	reg := hit("POST", "/api/registries", store.Row{"name": "基线仓库", "server": peer.URL, "tiers": []string{"test"}}, 200)
	if _, err := s.DB.Exec(t.Context(), "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,'team')", reg["id"]); err != nil {
		t.Fatal(err)
	}
	env := hit("POST", "/api/environments", store.Row{"code": "baseline", "name": "基线环境", "tier": "test", "erp_base_image": registryHost(peer.URL) + "/sdk/java:8",
		"selections": store.Row{"swr": reg["id"]}, "target_organization": "team"}, 200)
	// New applications build in full by default; this one keeps incremental builds to exercise the baseline choice.
	app := hit("POST", "/api/apps", store.Row{"name": "基线应用", "repository": "orders", "project_id": 1, "default_mode": "incremental"}, 200)
	if app["default_mode"] != "incremental" {
		t.Fatal("an explicit default build mode must be kept", app)
	}
	path := "/api/apps/" + store.String(app["id"])
	preview := func(extra store.Row, status int) store.Row {
		input := store.Row{"environment_id": env["id"]}
		for key, value := range extra {
			input[key] = value
		}
		return hit("POST", path+"/preview", input, status)
	}
	root := preview(store.Row{"mode": "full"}, 200)
	for _, tag := range []string{"1.10.0", "1.9.0"} {
		if _, err := store.Insert(t.Context(), s.DB.SQL, "jobs", store.Row{"project_id": 1, "app_id": app["id"], "environment_id": env["id"], "registry_id": reg["id"],
			"destination_repo": root["image_repo"], "root_base_digest": root["root_base_digest"], "new_tag": tag, "digest": digests[tag], "platform": "linux/arm64", "build_profile": "erp", "status": "success", "created_at": now()}); err != nil {
			t.Fatal(err)
		}
	}
	plan := preview(nil, 200)
	if plan["latest"] != "1.10.0" || plan["base_tag"] != "1.10.0" || plan["mode"] != "incremental" {
		t.Fatal("job insertion order must not choose the baseline", plan)
	}
	hit("PUT", path, store.Row{"name": app["name"], "latest_strategy": "time"}, 200)
	plan = preview(nil, 200)
	if plan["latest"] != "1.9.0" || plan["base_tag"] != "1.9.0" {
		t.Fatal("time strategy differs between version and baseline", plan)
	}
	hit("PUT", path, store.Row{"name": app["name"], "latest_strategy": "version"}, 200)
	changed.Store(true)
	plan = preview(nil, 200)
	if plan["base_tag"] != "1.9.0" || !strings.Contains(store.JSON(plan["notes"]), "较早") {
		t.Fatal("changed tag must not use its old digest silently", plan)
	}
	preview(store.Row{"base_tag": "1.10.0"}, 409)
	removed.Store(true)
	preview(store.Row{"base_tag": "1.10.0"}, 400)
	catalog := hit("GET", path+"/build-versions?environment_id="+store.String(env["id"]), nil, 200)
	if candidates := store.Array(catalog["base_candidates"]); len(candidates) != 1 || store.Object(candidates[0])["tag"] != "1.9.0" {
		t.Fatal("deleted registry tags still offered as baselines", catalog)
	}
	hit("PUT", path, store.Row{"name": app["name"], "max_layers": 2}, 200)
	if plan = preview(nil, 200); plan["mode"] != "full" || !strings.Contains(store.JSON(plan["notes"]), "层上限") {
		t.Fatal(plan)
	}
	before := reads.Load()
	preview(store.Row{"mode": "invalid"}, 400)
	preview(store.Row{"artifact": store.Row{"name": "app.zip", "size": 1}}, 400)
	if reads.Load() != before {
		t.Fatal("invalid local input triggered registry access")
	}

	jar := exactSizeERPJar(t, 1<<20)
	plan = preview(store.Row{"artifact": store.Row{"name": "exact.jar", "size": len(jar)}}, 200)
	values := store.Row{"app_id": app["id"], "environment_id": env["id"], "preview_token": plan["preview_token"], "request_key": "upload-boundary"}
	status, queued := erpTestUpload(s, cookie, values, "exact.jar", [][]byte{jar})
	if status != 200 || store.Int(queued["id"]) == 0 {
		t.Fatal("multipart overhead must not reject a valid maximum-size JAR", status, queued)
	}
	values["request_key"] = "oversize-boundary"
	status, result := erpTestUpload(s, cookie, values, "exact.jar", [][]byte{exactSizeERPJar(t, (1<<20)+1)})
	if status != 400 || !strings.Contains(store.String(result["detail"]), "总大小") {
		t.Fatal(status, result)
	}
}

func exactSizeERPJar(t *testing.T, size int) []byte {
	t.Helper()
	makeJar := func(payload int) []byte {
		var data bytes.Buffer
		writer := zip.NewWriter(&data)
		manifest, err := writer.CreateHeader(&zip.FileHeader{Name: "META-INF/MANIFEST.MF", Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(manifest, "Manifest-Version: 1.0\r\n\r\n")
		file, err := writer.CreateHeader(&zip.FileHeader{Name: "payload.bin", Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(make([]byte, payload)); err != nil {
			t.Fatal(err)
		}
		if err = writer.Close(); err != nil {
			t.Fatal(err)
		}
		return data.Bytes()
	}
	result := makeJar(size - len(makeJar(0)))
	if len(result) != size {
		t.Fatal("incorrect test JAR size")
	}
	return result
}
