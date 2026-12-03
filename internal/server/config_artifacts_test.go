package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/store"
)

func TestConfigArtifactReferencesAndReleaseSnapshot(t *testing.T) {
	s, sid, job, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	svc, err := s.service(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	app := store.Int(svc["app_id"])
	path := fmt.Sprintf("/api/apps/%d/config-artifacts", app)
	upload := func(version, extra string, want int) store.Row {
		t.Helper()
		var b, body bytes.Buffer
		z := zip.NewWriter(&b)
		for _, f := range [][2]string{{"global", "one=${VALUE}\nauth=${j2c.old}\nstatic=${APPLICATION_LATE}\njava.opts=-Dexample=${JVM_FLAG:local}\n" + extra}, {"secret", "auth=${KEY}\nspring_start_class=Fixture\n"}} {
			w, e := z.Create("config_" + f[0] + "/" + version + "/application-" + f[0] + ".properties")
			if e != nil {
				t.Fatal(e)
			}
			io.WriteString(w, f[1])
		}
		z.Close()
		mw := multipart.NewWriter(&body)
		f, _ := mw.CreateFormFile("file", "deployment.zip")
		f.Write(b.Bytes())
		mw.Close()
		r := httptest.NewRequest("POST", path, &body)
		r.AddCookie(cookie)
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("上传返回 %d，期望 %d: %s", w.Code, want, w.Body.String())
		}
		var row store.Row
		json.Unmarshal(w.Body.Bytes(), &row)
		return row
	}
	one := upload("v1", "", 200)
	two := upload("v2", "local=changed", 200)
	if upload("v1", "", 200)["id"] != one["id"] {
		t.Fatal("重复上传不幂等")
	}
	upload("v1", "different=yes", 409)
	hit := func(method, url string, m store.Row, want int) store.Row {
		t.Helper()
		code, r, _ := call(t, s, method, url, m, cookie, true)
		if code != want {
			t.Fatalf("%s %s got %d want %d: %v", method, url, code, want, r["detail"])
		}
		return r
	}
	ac := fmt.Sprintf("/api/services/%d/config-artifact", sid)
	cfg := hit("GET", ac, nil, 200)
	// Importing publishes: the unit follows what the application imported last (v1 again).
	if cfg["mode"] != "follow" || store.Int(store.Object(cfg["artifact"])["id"]) != store.Int(one["id"]) || store.Int(store.Object(cfg["app_artifact"])["id"]) != store.Int(one["id"]) {
		t.Fatal("单元未跟随应用最近导入的配置制品", cfg)
	}
	if listed := hit("GET", path, nil, 200); store.Int(listed["total"]) != 2 {
		t.Fatal("缺少发布历史", listed)
	}
	selectVersion := func(v any) {
		q := hit("GET", ac, nil, 200)
		hit("PUT", ac, store.Row{"config_artifact_version_id": v, "base_version": q["base_version"], "runtime_sources": store.Row{"APPLICATION_LATE": "app"}}, 200)
	}
	selectVersion(one["id"])
	hit("PUT", ac, store.Row{"config_artifact_version_id": two["id"], "base_version": cfg["base_version"]}, 409)
	putSet := func(name, kind, key, value string) store.Row {
		return hit("POST", "/api/config-sets", store.Row{"scope_type": "service", "scope_id": sid, "name": name, "level": "service", "kind": kind, "entries": []any{store.Row{"key": key, "value": value}}}, 200)
	}
	putSet("normal", "env", "VALUE", "one")
	putSet("jvm", "env", "JVM_FLAG", "environment-specific")
	putSet("sensitive", "secret_env", "KEY", "private-fixture-initial")
	svc, _ = s.service(ctx, sid)
	objects, inputs, err := s.render(ctx, svc, "repo.test/org/fixture@sha256:"+strings.Repeat("a", 64), 0)
	if err != nil {
		t.Fatal(err)
	}
	if store.Int(inputs["config_artifact_version_id"]) != store.Int(one["id"]) || strings.Contains(store.JSON(objects), "private-fixture-initial") {
		t.Fatal("快照明文或版本无效")
	}
	var frozen store.Row
	configMap := func(items []store.Row) store.Row {
		t.Helper()
		for _, o := range items {
			if objectKey(o) == "ConfigMap/orders-configmap" {
				return store.Object(o["data"])
			}
		}
		t.Fatal("缺少工作负载运行 ConfigMap")
		return nil
	}
	if cfg := configMap(objects); cfg["JVM_FLAG"] != nil || !strings.Contains(store.String(cfg["JAVA_OPTS"]), "${JVM_FLAG:local}") {
		t.Fatal("固定旧版本的运行变量发生变化")
	}
	current, err := s.workloadVersion(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	v3 := store.Clone(svc)
	v3["workload_template_version_id"] = current["id"]
	currentObjects, _, err := s.render(ctx, v3, "repo.test/org/fixture@sha256:"+strings.Repeat("a", 64), 0)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := configMap(currentObjects); cfg["JVM_FLAG"] != "environment-specific" || !strings.Contains(store.String(cfg["JAVA_OPTS"]), "${JVM_FLAG:local}") || cfg["KEY"] != nil {
		t.Fatal("当前模板的 JVM 运行引用未正确投影")
	}
	for _, o := range objects {
		switch objectKey(o) {
		case "ConfigMap/orders-properties":
			f := store.String(store.Object(o["data"])["application-custom.properties"])
			if !strings.Contains(f, "one=${VALUE}") || !strings.Contains(f, "VALUE=one") || strings.Contains(f, "auth=") {
				t.Fatal("普通制品没有保留表达式或混入敏感项")
			}
		case "ConfigMap/production-deploy-config":
			f := store.String(store.Object(o["data"])["application-global.properties"])
			if strings.Contains(f, "VALUE=one") || strings.Contains(f, "KEY=") || store.Object(o["data"])["application-iac.properties"] == nil {
				t.Fatal("普通引用投影错误")
			}
		case "Secret/orders-secret-properties":
			frozen = store.Clone(o)
		}
	}
	sealed, err := s.sealArtifactObjects([]store.Row{frozen})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(store.JSON(sealed), "private-fixture") || strings.Contains(store.JSON(sealed), "${KEY}") || !strings.Contains(store.JSON(sealed), "sealed") {
		t.Fatal("持久化敏感配方未加密")
	}
	frozen = sealed[0]
	if frozen == nil {
		t.Fatal("缺原生 Secret")
	}
	clear := func() string {
		t.Helper()
		m, e := s.materialize(ctx, frozen)
		if e != nil {
			t.Fatal(e)
		}
		v, e := base64.StdEncoding.DecodeString(store.String(store.Object(m["data"])["application-secret.properties"]))
		if e != nil {
			t.Fatal(e)
		}
		return string(v)
	}
	if !strings.Contains(clear(), "auth=private-fixture-initial") {
		t.Fatal("Secret 没有解析应用属性")
	}
	if strings.Contains(store.JSON(redactObjects(objects)), "artifact_recipe") || strings.Contains(store.JSON(redactObjects(objects)), "private-fixture") {
		t.Fatal("预览泄漏内部数据")
	}
	putSet("sensitive-jvm", "secret_env", "JAVA_OPTS", "-Dcredential=private-fixture-jvm")
	withSecretOpts, _, err := s.render(ctx, v3, "repo.test/org/fixture@sha256:"+strings.Repeat("a", 64), 0)
	if err != nil {
		t.Fatal(err)
	}
	if cfg := configMap(withSecretOpts); cfg["JAVA_OPTS"] != nil || strings.Contains(store.JSON(redactObjects(withSecretOpts)), "private-fixture-jvm") {
		t.Fatal("预览泄漏 JVM 敏感配置")
	}
	foundSecretOpts := false
	for _, o := range withSecretOpts {
		if store.Object(o["x-swr-secret-entries"])["JAVA_OPTS"] != nil {
			foundSecretOpts = true
			materialized, err := s.materialize(ctx, o)
			if err != nil || store.Object(materialized["data"])["JAVA_OPTS"] != base64.StdEncoding.EncodeToString([]byte("-Dcredential=private-fixture-jvm")) {
				t.Fatal("敏感 JVM 参数未按 Secret 原值注入", err)
			}
			break
		}
	}
	if !foundSecretOpts {
		t.Fatal("缺少 JVM 运行 Secret")
	}
	selectVersion(two["id"])
	if !strings.Contains(clear(), "auth=private-fixture-initial") {
		t.Fatal("固定版本没有独立恢复")
	}
	r := httptest.NewRequest("POST", fmt.Sprintf("/api/services/%d/deployments", sid), strings.NewReader(store.JSON(store.Row{"job_id": job, "preview_token": "stale-plan", "config_artifact_version_id": one["id"]})))
	r.AddCookie(cookie)
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Header.Set("Idempotency-Key", "stale-artifact-release")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 409 {
		t.Fatalf("失效的发布选择返回 %d", w.Code)
	}
}

func TestArtifactJavaRuntimeReferences(t *testing.T) {
	value := func(text string) store.Row { return store.Row{"value": text} }
	options := "-Dmode=${MODE} -Dpath=${UNSET:${CACHE.endpoint}} -DfromImage=${IMAGE_INPUT} -Dempty=${EMPTY:unused}"
	values := store.Row{"JAVA_OPTS": value(options), "MODE": value("${LOCKED_MODE}"), "LOCKED_MODE": value("locked"), "EMPTY": value("")}
	bindings := store.Row{"aliases": store.Row{"CACHE": store.Row{"endpoint": value("cache.example.test:6379"), "password": store.Row{"secret": true, "value": "encrypted-fixture"}}}}
	keys, err := artifactJavaRuntimeKeys(values, bindings, func(string) bool { return false })
	if err != nil || len(keys) != 4 || !keys["MODE"] || !keys["LOCKED_MODE"] || !keys["EMPTY"] || !keys["CACHE.endpoint"] {
		t.Fatalf("JVM 引用收集不一致 %v %v", keys, err)
	}
	if store.Object(values["CACHE.endpoint"])["value"] != "cache.example.test:6379" || store.Object(values["JAVA_OPTS"])["value"] != options || store.Object(values["EMPTY"])["value"] != "" {
		t.Fatal("运行值或默认值表达式发生了不必要的改写")
	}
	values["MODE"] = value("${CACHE.password}")
	if _, err := artifactJavaRuntimeKeys(values, bindings, func(string) bool { return false }); err == nil || !strings.Contains(err.Error(), "CACHE.password") || strings.Contains(err.Error(), "encrypted-fixture") {
		t.Fatal("间接敏感 JVM 引用未安全阻止", err)
	}
	values["MODE"] = value("${JAVA_OPTS}")
	if _, err := artifactJavaRuntimeKeys(values, bindings, func(string) bool { return false }); err == nil || !strings.Contains(err.Error(), "循环") {
		t.Fatal("循环 JVM 引用未阻止", err)
	}
}

func TestArtifactJavaOptsKeepLockedAndExplicitEmptyInputs(t *testing.T) {
	var s Server
	pack := &configartifact.Package{Global: map[string]string{"java.opts": "-Dfallback=true"}}
	origin := store.Row{"level": "global", "version": 4}
	values := store.Row{"image.additional.java.opts": store.Row{"value": "", "source": "环境锁定", "origin": origin, "locked": true}}
	if err := s.applyArtifactRuntimeInputs(context.Background(), nil, nil, values, pack, true, false); err != nil {
		t.Fatal(err)
	}
	opts := store.Object(values["JAVA_OPTS"])
	if strings.Contains(store.String(opts["value"]), "fallback") || !enforcedRuntime(opts) || store.Int(store.Object(opts["origin"])["version"]) != 4 {
		t.Fatal("空的锁定附加参数失效", opts)
	}
	values["JAVA_OPTS"] = store.Row{"value": "", "source": "部署单元"}
	if err := s.applyArtifactRuntimeInputs(context.Background(), nil, nil, values, pack, true, false); err != nil {
		t.Fatal(err)
	}
	if store.Object(values["JAVA_OPTS"])["value"] != "" {
		t.Fatal("显式 JAVA_OPTS 未保留")
	}
}
