package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestRegistryDraftAKSKAndCredentialRotation(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	const key = "e3758479ddcfdb4b5f25b8f061ad6fa38049469e6838086320d9ab87ecec6c91"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
			w.WriteHeader(401)
			return
		}
		if user != "site@example-access" || pass != key {
			w.WriteHeader(403)
			return
		}
		fmt.Fprint(w, "{}")
	}))
	defer upstream.Close()
	data := store.Row{"name": "临时仓库", "server": upstream.URL, "project": "site", "ak": "example-access", "sk": "example-secret", "pull_project": "reader", "pull_ak": "reader-ak", "pull_sk": "reader-sk", "timeout": 47}
	code, probe, _ := call(t, s, "POST", "/api/registries/test-draft", data, cookie, true)
	if code != 200 || probe["authenticated"] != true {
		t.Fatal(code, probe)
	}
	before, _ := s.DB.One(t.Context(), "SELECT count(*) AS n FROM registry_connections")
	code, row, _ := call(t, s, "POST", "/api/registries", data, cookie, true)
	if code != 200 || row["username"] != "site@****" || row["pull_username"] != "reader@****" || store.Int(row["timeout"]) != 47 {
		t.Fatal(code)
	}
	for _, secret := range []string{"example-secret", "reader-ak", "reader-sk", "example-access", key} {
		if strings.Contains(store.JSON(row), secret) {
			t.Fatal("连接公开数据泄露凭据")
		}
	}
	after, _ := s.DB.One(t.Context(), "SELECT count(*) AS n FROM registry_connections")
	if store.Int(after["n"]) != store.Int(before["n"])+1 {
		t.Fatal("草稿验证写入了仓库记录")
	}
	path := "/api/registries/" + store.String(row["id"])
	rev := row["version"]
	if code, _, _ := call(t, s, "POST", path+"/test-draft", store.Row{"base_version": rev, "password": "bad-input"}, cookie, true); code != 502 {
		t.Fatal("草稿中的错误口令未生效", code)
	}
	if code, saved, _ := call(t, s, "GET", path, nil, cookie, false); code != 200 || saved["status"] != "unverified" || saved["version"] != rev {
		t.Fatal("草稿测试影响了保存的版本或状态")
	}
	if code, _, _ := call(t, s, "POST", path+"/test", nil, cookie, true); code != 200 {
		t.Fatal("保存的凭据失效", code)
	}
	write, err := s.connectionAt(t.Context(), row["id"], rev, registryPush)
	read, err2 := s.connectionAt(t.Context(), row["id"], rev, registryPull)
	if err != nil || err2 != nil || write.Registry.Password != key || read.Registry.Username != "reader@reader-ak" || read.Registry.Password == key || read.Registry.TimeoutSeconds != 47 {
		t.Fatal("读取了错误用途或版本的配置")
	}
	if s.registryClient(write) != s.registryClient(write) || s.registryClient(read) == s.registryClient(write) {
		t.Fatal("不同凭据共享了认证状态")
	}
}

func TestRegistryRepositoryPolicyAtBuildEntrypoints(t *testing.T) {
	s, _, _, cookie, _ := deploymentFixture(t, false)
	ctx := t.Context()
	_, err := s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,namespace,base_prefixes_json) VALUES(1,'team',$1)", `["orders/api"]`)
	if err != nil {
		t.Fatal(err)
	}
	data := store.Row{"organization": "team", "repository": "orders/api2"}
	save := func() {
		t.Helper()
		if err := store.Update(ctx, s.DB.SQL, "apps", 1, store.Row{"data": store.JSON(data)}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	code, row, _ := call(t, s, "GET", "/api/apps/1/build-targets", nil, cookie, false)
	if code != 200 || len(store.Array(row["items"])) != 0 {
		t.Fatal("相似路径不应列为目标", code, row)
	}
	if code, _, _ := call(t, s, "GET", "/api/apps/1/build-versions", nil, cookie, false); code == 200 {
		t.Fatal("相似路径不应读取版本")
	}
	data["repository"] = "orders/api/worker"
	data["base_image"] = registryHost(s.current().Registry.Server) + "/team/orders/api/base:1"
	data["full_template"] = "FROM {{BASE_IMAGE}} AS stage\nFROM stage"
	save()
	if code, row, _ := call(t, s, "GET", "/api/apps/1/build-versions", nil, cookie, false); code != 200 || row["latest"] != "1.0.0" {
		t.Fatal(code, row)
	}
	data["full_template"] = "FROM --platform=linux/amd64 " + registryHost(s.current().Registry.Server) + "/team/orders/private:1"
	save()
	if code, row, _ := call(t, s, "POST", "/api/apps/1/preview", store.Row{}, cookie, true); code != 403 || row["code"] != "REGISTRY_SOURCE_DENIED" {
		t.Fatal(code, row)
	}
}

func TestRegistryWorkerRejectsWrongPlatformBeforePushAndDifferentReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, arch, state string
		push              bool
	}{{"wrong platform", "arm64", "failed", false}, {"changed tag", "amd64", "unknown", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, jobID, cookie, _ := deploymentFixture(t, false)
			ctx := t.Context()
			_, me, _ := call(t, s, "GET", "/api/auth/me", nil, cookie, false)
			_, err := s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,namespace) VALUES(1,'team')")
			if err != nil {
				t.Fatal(err)
			}
			image := registryHost(s.current().Registry.Server) + "/team/orders:2"
			err = store.Update(ctx, s.DB.SQL, "jobs", jobID, store.Row{"created_by": me["id"], "status": "queued", "repository": "team/orders", "image": image, "app_snapshot": store.JSON(store.Row{"platform": "linux/amd64"}), "base_image": image, "new_tag": "2", "mode": "full", "files": `[{"name":"app.jar","size":1}]`})
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(s.Config.DataDir, "jobs", fmt.Sprint(jobID))
			if err = os.MkdirAll(filepath.Join(dir, "files"), 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, "files", "app.jar"), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(t.TempDir(), "push")
			t.Setenv("SWR_TEST_PUSH_MARK", marker)
			fake := filepath.Join(t.TempDir(), "docker")
			script := "#!/bin/sh\ncase \"$1\" in\nbuild) true;;\nimage) echo linux/" + tc.arch + ";;\npush) touch \"$SWR_TEST_PUSH_MARK\"; echo 'digest: sha256:" + strings.Repeat("b", 64) + "';;\n*) exit 1;;\nesac\n"
			if err = os.WriteFile(fake, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			s.Config.Build.DockerBinary = fake
			s.Config.Build.TimeoutSeconds = 20
			s.Config.Build.MaxConcurrent = 1
			job, err := s.claimBuild(ctx)
			if err != nil || job == nil {
				t.Fatal(err)
			}
			s.executeBuild(ctx, job)
			done, err := s.DB.One(ctx, "SELECT status,error FROM jobs WHERE id=$1", jobID)
			_, statErr := os.Stat(marker)
			message := "产物平台"
			if tc.push {
				message = "推送回执"
			}
			if err != nil || done["status"] != tc.state || (statErr == nil) != tc.push || !strings.Contains(store.String(done["error"]), message) {
				t.Fatal(done, err, statErr)
			}
		})
	}
}
