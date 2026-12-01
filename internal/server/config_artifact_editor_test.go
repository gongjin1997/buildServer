package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/store"
)

func TestArtifactEditorTemplateFilesAndVersions(t *testing.T) {
	s, sid, _, admin, _ := deploymentFixture(t, false)
	ctx := context.Background()
	svc, err := s.service(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	app := store.Int(svc["app_id"])
	root := "/api/apps/" + store.String(app)
	path := root + "/config-artifact-draft"
	target := "/api/services/" + store.String(sid) + "/config-artifact"
	hit := func(user *http.Cookie, method, path string, data store.Row, want int) store.Row {
		t.Helper()
		code, r, _ := call(t, s, method, path, data, user, true)
		if code != want {
			t.Fatalf("%s %s got %d, want %d (%v)", method, path, code, want, r["detail"])
		}
		return r
	}
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	rev := func(d store.Row) store.Row {
		return store.Row{"base_version": d["version"], "template_version": d["template_version"]}
	}
	write := func(user *http.Cookie, path string, d store.Row, files store.Row, want int) store.Row {
		m := rev(d)
		m["files"] = files
		return hit(user, "PUT", path, m, want)
	}
	file := func(d store.Row, k string) store.Row { return store.Object(store.Object(d["files"])[k]) }
	get := func(p string) store.Row { return hit(admin, "GET", p, nil, 200) }
	first := get(path)
	if store.Int(first["version"]) != 0 || !strings.Contains(store.String(file(first, "config_global")["text"]), "server.port=") || file(first, "config_secret")["text"] != nil {
		t.Fatal("初始模板或文件脱敏异常")
	}
	if store.Int(get(root + "/config-artifacts")["total"]) != 0 {
		t.Fatal("未确认就登记了版本")
	}
	global := "# 原始注释\r\nsample=from-template\r\n"
	local := write(admin, path, first, store.Row{"config_global": b64(global), "config_secret": b64("private=qa-synthetic-secret\n")}, 200)
	write(admin, path, first, store.Row{}, 409)
	platform := get(platformArtifactTemplate)
	write(admin, platformArtifactTemplate, platform, store.Row{"config_secret": b64("x=literal\n")}, 400)
	write(admin, platformArtifactTemplate, platform, store.Row{"config_global": b64("sample=changed-standard\n")}, 200)
	if file(get(path), "config_global")["text"] != global {
		t.Fatal("平台模板覆盖了已有应用草稿")
	}
	external := hit(admin, "POST", "/api/apps", store.Row{"name": "Other-App", "project_id": svc["project_id"]}, 200)
	if external["repository"] != "other-app" {
		t.Fatal("API 未默认使用应用名")
	}
	if !strings.Contains(store.String(file(get("/api/apps/"+store.String(external["id"])+"/config-artifact-draft"), "config_global")["text"]), "changed-standard") {
		t.Fatal("新应用未获得已修改的标准")
	}
	hit(admin, "POST", "/api/apps", store.Row{"name": "中文应用", "project_id": svc["project_id"]}, 400)
	hit(admin, "POST", "/api/apps", store.Row{"name": "中文应用", "project_id": svc["project_id"], "repository": "manual/path"}, 200)
	developer := workspaceUser(t, s, admin, "artifact-editor-user", false)
	uid := hit(developer, "GET", "/api/auth/me", nil, 200)["id"]
	hit(admin, "POST", "/api/bindings", store.Row{"subject_id": uid, "role": "developer", "scope_type": "project", "scope_id": svc["project_id"]}, 200)
	if strings.Contains(store.JSON(hit(developer, "GET", path, nil, 403)), "qa-synthetic-secret") {
		t.Fatal("草稿读取返回了敏感原文")
	}
	hit(developer, "POST", path+"/reveal", rev(local), 403)
	if file(hit(admin, "POST", path+"/reveal", rev(local), 200), "config_secret")["text"] != "private=qa-synthetic-secret\n" {
		t.Fatal("显式查看原文不一致")
	}
	register := func(d store.Row, label string, want int) store.Row {
		m := rev(d)
		m["version"] = label
		return hit(admin, "POST", path+"/publish", m, want)
	}
	version := register(local, "v1", 200)
	if register(local, "v1", 200)["id"] != version["id"] {
		t.Fatal("重复登记产生新版本")
	}
	selection := get(target)
	hit(admin, "PUT", target, store.Row{"base_version": selection["base_version"], "config_artifact_version_id": version["id"], "runtime_sources": store.Row{}}, 200)
	write(developer, path, local, store.Row{}, 403)
	changed := write(admin, path, local, store.Row{"config_global": b64("sample=replaced\n")}, 200)
	if len(store.Object(changed["files"])) != 2 || file(changed, "config_secret")["text"] != nil {
		t.Fatal("单文件替换丢失或泄漏另一份")
	}
	register(changed, "v1", 409)
	register(changed, "v2", 200)
	svc, _ = s.service(ctx, sid)
	objects, _, err := s.render(ctx, svc, "example.test/team/orders@sha256:"+strings.Repeat("a", 64), 0)
	if err != nil {
		t.Fatal(err)
	}
	preview := store.JSON(redactObjects(objects))
	if !strings.Contains(preview, "sample=from-template") || strings.Contains(preview, "qa-synthetic-secret") || strings.Contains(preview, "sample=replaced") {
		t.Fatal("发布固定版本或敏感预览失效")
	}
	found := false
	for _, o := range objects {
		if objectKey(o) != "Secret/"+store.String(svc["name"])+"-secret-properties" {
			continue
		}
		m, err := s.materialize(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		data, err := base64.StdEncoding.DecodeString(store.String(store.Object(m["data"])["application-secret.properties"]))
		found = err == nil && strings.Contains(string(data), "private=qa-synthetic-secret")
	}
	if !found {
		t.Fatal("敏感文件未生成正确的 Secret")
	}
	// All import paths retain raw file identity, including old encoding, BOM and newlines.
	ordinary := []byte("# comment\r\ncity=caf\xe9\r\n")
	secret := []byte("x=opaque-fixture\r\n")
	upload := func(archive bool) store.Row {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if archive {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			for g, b := range map[string][]byte{"global": ordinary, "secret": secret} {
				f, _ := z.Create("config_" + g + "/v3/application-" + g + ".properties")
				f.Write(b)
			}
			z.Close()
			f, _ := form.CreateFormFile("file", "deployment.zip")
			f.Write(buf.Bytes())
		} else {
			form.WriteField("version", "v3")
			for k, b := range map[string][]byte{"config_global": ordinary, "config_secret": secret} {
				f, _ := form.CreateFormFile(k, "single.properties")
				f.Write(b)
			}
		}
		form.Close()
		r := httptest.NewRequest("POST", root+"/config-artifacts", &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.AddCookie(admin)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("上传 properties/ZIP 失败 %d", w.Code)
		}
		var out store.Row
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	direct := upload(false)
	zipped := upload(true)
	if direct["id"] != zipped["id"] || direct["digest"] != zipped["digest"] {
		t.Fatal("相同文件未共享摘要/记录")
	}
	derived := get(path + "?source=" + store.String(direct["id"]))
	if file(derived, "config_global")["text"] != configartifact.SourceText(ordinary) {
		t.Fatal("注释、编码或换行丢失")
	}
	if store.Int(derived["template_version"]) <= 0 {
		t.Fatal("OLD-CFG-14: a draft derived from a registered edition keeps its template version", derived["template_version"])
	}
	newDraft := write(admin, path+"?source="+store.String(direct["id"]), derived, store.Row{"config_secret": nil}, 200)
	only := register(newDraft, "v4", 200)
	if len(store.Object(store.Object(only["manifest"])["files"])) != 1 {
		t.Fatal("只登记普通文件失败")
	}
	secondApp := "/api/apps/" + store.String(external["id"]) + "/config-artifact-draft"
	hit(admin, "GET", secondApp+"?source="+store.String(direct["id"]), nil, 404)
}
