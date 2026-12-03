package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func TestResourceRequestPreviewAndVersion(t *testing.T) {
	s, svc, _, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, e := s.service(ctx, svc)
	if e != nil {
		t.Fatal(e)
	}
	// Environment presets are retired: creating from one is refused.
	body := store.Row{"name": "交付验证", "code": "REQ", "tier": "test", "preset_id": 1, "preset_version": 1}
	if status, _, _ := call(t, s, "POST", "/api/environments/preview", body, c, true); status != 400 {
		t.Fatal("环境预置仍可使用", status)
	}
	body = store.Row{"name": "交付验证", "code": "REQ", "tier": "test", "selections": store.Row{"cluster": service["cluster_id"], "namespace": service["namespace_id"]}, "entries": []any{store.Row{"key": "REGION", "value": "east"}, store.Row{"key": "access", "value": "do-not-return-this", "secret": true}}}
	status, preview, _ := call(t, s, "POST", "/api/environments/preview", body, c, true)
	// Nothing is required up front; the image pull secret is no longer a platform requirement.
	if status != 200 || len(store.Array(preview["missing"])) != 0 {
		t.Fatal(status, preview["missing"])
	}
	count, e := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environments")
	if e != nil || store.Int(count["n"]) != 0 {
		t.Fatal("预览产生环境", e)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", body, c, true)
	if status != 200 {
		t.Fatal(env)
	}
	path := "/api/environments/" + store.String(env["id"]) + "/resource-request"
	status, state, _ := call(t, s, "GET", path, nil, c, false)
	if status != 200 || store.Int(state["version"]) != 1 || strings.Contains(store.JSON(state), "do-not-return-this") || strings.Contains(store.JSON(state), "ciphertext") {
		t.Fatal("申请参数脱敏/版本错误")
	}
	runtimeConfig := store.Row{"scope_type": "environment", "scope_id": env["id"], "name": "runtime", "kind": "env", "level": "global", "entries": []any{store.Row{"key": "REGION", "value": "west"}}}
	status, _, _ = call(t, s, "POST", "/api/config-sets", runtimeConfig, c, true)
	if status != 409 {
		t.Fatalf("申请参数被运行配置覆盖 %d", status)
	}
	runtimeConfig["entries"] = []any{store.Row{"key": "RUNTIME", "value": "west"}}
	status, _, _ = call(t, s, "POST", "/api/config-sets", runtimeConfig, c, true)
	if status != 200 {
		t.Fatal(status)
	}
	duplicate := store.Row{"base_version": 1, "selections": state["selections"], "entries": []any{store.Row{"key": "RUNTIME", "value": "east"}}}
	status, _, _ = call(t, s, "PUT", path, duplicate, c, true)
	if status != 409 {
		t.Fatalf("运行配置被申请参数遮蔽 %d", status)
	}
	update := store.Row{"base_version": 1, "selections": state["selections"], "entries": []any{store.Row{"key": "access", "secret": true, "keep": true}}}
	status, _, _ = call(t, s, "PUT", path, update, c, true)
	if status != 200 {
		t.Fatal(status)
	}
	status, _, _ = call(t, s, "PUT", path, update, c, true)
	if status != 409 {
		t.Fatal("过期资源申请", status)
	}
	status, _, _ = call(t, s, "PUT", path, store.Row{"base_version": 2, "selections": store.Row{"cluster": 99999}}, c, true)
	if status != 400 {
		t.Fatal("不可见引用", status)
	}
	_, after, _ := call(t, s, "GET", path, nil, c, false)
	if store.Int(after["version"]) != 2 || store.Int(store.Object(after["selections"])["namespace"]) != store.Int(service["namespace_id"]) {
		t.Fatal("失败后申请需要回滚")
	}
}

func TestCustomCatalogParameterMetadataKeepsBoundResource(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	hit := func(method, path string, input store.Row, want int) store.Row {
		t.Helper()
		status, result, _ := call(t, s, method, path, input, cookie, true)
		if status != want {
			t.Fatalf("%s %s: want %d, got %d %v", method, path, want, status, result)
		}
		return result
	}
	const original, renamed, secret = "QA_REQUEST_ENDPOINT", "QA_RENAMED_ENDPOINT", "synthetic-secret-not-for-display"
	env := hit("POST", "/api/environments", store.Row{"code": "qa-inline", "name": "参数行内编辑", "tier": "test",
		"entries": []any{store.Row{"key": original, "value": "initial"}},
	}, 200)
	base := "/api/environments/" + store.String(env["id"])
	r := hit("POST", "/api/resources", store.Row{"name": "qa-reference", "type": "endpoint",
		"scope_type": "environment", "scope_id": env["id"], "attributes": store.Row{"name": "DB", "url": "https://initial.example.test"},
	}, 200)
	results := hit("GET", base+"/catalog?category=request&q="+original, nil, 200)
	items := store.Array(results["items"])
	if len(items) != 1 {
		t.Fatalf("custom parameter lookup: %v", results)
	}
	item := store.Object(items[0])
	path := base + "/catalog/" + store.String(item["id"])
	pin := store.Row{"id": r["id"], "type": "endpoint", "field": "url"}
	bound := hit("PUT", path, store.Row{"base_version": item["version"], "enabled": true, "bindings": []any{pin}}, 200)
	change := store.Row{"base_version": bound["version"], "enabled": true, "key": renamed, "description": "保留绑定"}
	updated := hit("PUT", path, change, 200)
	hit("PUT", path, change, 409)
	bindings := store.Array(updated["bindings"])
	if updated["id"] != item["id"] || updated["key"] != renamed || len(bindings) != 1 ||
		store.Int(store.Object(bindings[0])["id"]) != store.Int(r["id"]) || updated["value"] != "https://initial.example.test" {
		t.Fatalf("rename or description changed the resource reference: %v", updated)
	}
	request := hit("GET", base+"/resource-request", nil, 200)
	entries := store.Array(request["entries"])
	if len(entries) != 1 || store.Object(entries[0])["key"] != renamed || store.Object(entries[0])["description"] != "保留绑定" {
		t.Fatal("request mirror failed to replace the original key", entries)
	}
	classify := store.Row{"base_version": updated["version"], "enabled": true, "secret": true}
	hit("PUT", path, classify, 400)
	classify["value"] = secret
	protected := hit("PUT", path, classify, 200)
	hit("PUT", path, store.Row{"base_version": protected["version"], "enabled": true, "secret": false, "value": "unsafe"}, 400)
	request = hit("GET", base+"/resource-request", nil, 200)
	if !store.Bool(protected["secret"]) || len(store.Array(protected["bindings"])) != 0 ||
		strings.Contains(store.JSON(protected)+store.JSON(request), secret) || strings.Contains(store.JSON(request), "ciphertext") {
		t.Fatal("secret classification exposed value or retained the incompatible reference")
	}
	disabled := hit("PUT", path, store.Row{"base_version": protected["version"], "enabled": false}, 200)
	// OLD-ENV-04: a partial update keeps what it does not mention.
	described := hit("PUT", path, store.Row{"base_version": disabled["version"], "description": "说明"}, 200)
	if store.Bool(described["enabled"]) || store.Bool(described["locked"]) {
		t.Fatalf("an omitted enabled flag keeps its stored value: %v", described)
	}
	hit("PUT", path, store.Row{"base_version": described["version"], "enabled": "yes"}, 400)
	request = hit("GET", base+"/resource-request", nil, 200)
	if len(store.Array(request["entries"])) != 0 {
		t.Fatal("disabled parameter remained active in the request")
	}
}

func TestConfigImpactPinnedAcrossChanges(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	eid, e := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "REV", "name": "范围", "tier": "test", "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1", eid); e != nil {
		t.Fatal(e)
	}
	fixtureEnvironmentRegistry(t, s, c, eid)
	status, first := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(first)
	}
	if r := executeTest(t, s, store.Int(first["id"])); r["status"] != "success" {
		t.Fatal(r["error"])
	}
	base := "/api/environments/" + strconv.FormatInt(eid, 10) + "/config-releases"
	preview := func() store.Row {
		t.Helper()
		status, p, _ := call(t, s, "GET", base+"/preview", nil, c, false)
		if status != 200 || len(store.Array(p["items"])) != 1 {
			t.Fatal(status, p)
		}
		return store.Object(store.Array(p["items"])[0])
	}
	if store.Bool(preview()["affected"]) {
		t.Fatal("原有效配置被误判有差异")
	}
	set := func(value string, id any, version int64) store.Row {
		t.Helper()
		path, method := "/api/config-sets", "POST"
		if id != nil {
			path += "/" + store.String(id)
			method = "PUT"
		}
		code, r, _ := call(t, s, method, path, store.Row{"scope_type": "environment", "scope_id": eid, "level": "global", "kind": "env", "name": "app", "entries": []any{store.Row{"key": "COLOR", "value": value}}, "base_version": version}, c, true)
		if code != 200 {
			t.Fatal(code, r)
		}
		return r
	}
	g := set("blue", nil, 0)
	old := preview()
	if !store.Bool(old["affected"]) {
		t.Fatal(old)
	}
	set("red", g["id"], 1)
	submit := func(row store.Row) (int, store.Row, *http.Cookie) {
		return call(t, s, "POST", base, store.Row{"service_ids": []any{svc}, "preview_tokens": store.Row{store.String(svc): row["preview_token"]}}, c, true)
	}
	if code, _, _ := submit(old); code != 409 {
		t.Fatal("过期影响预览", code)
	}
	code, b, _ := submit(preview())
	if code != 200 {
		t.Fatal(b)
	}
	set("green", g["id"], 2)
	s.advanceConfigReleases(ctx)
	item, e := s.DB.One(ctx, "SELECT deployment_id,status,message FROM config_release_items WHERE release_id=$1", b["id"])
	if e != nil || item["status"] != "deploying" {
		t.Fatal(item, e)
	}
	manifest, e := s.DB.One(ctx, "SELECT objects FROM deployment_manifests WHERE deployment_id=$1", item["deployment_id"])
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, v := range store.Array(manifest["objects"]) {
		obj := store.Object(v)
		if obj["kind"] == "ConfigMap" && store.Object(obj["data"])["COLOR"] == "red" {
			found = true
		}
	}
	if !found {
		t.Fatal("排队服务未使用确认时的配置")
	}
}

func TestConfigPreviewPaginatesImageOnly(t *testing.T) {
	s, svc, _, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, e := s.service(ctx, svc)
	if e != nil {
		t.Fatal(e)
	}
	eid, e := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "MANY", "name": "大范围", "tier": "test", "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1", eid); e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE service_revisions SET spec_json=$1 WHERE id=$2", `{"mode":"image_only","target":{"name":"sample","container":"app"}}`, service["current_revision_id"]); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 102; i++ {
		_, e = store.Insert(ctx, s.DB.SQL, "services", store.Row{"name": "sample-" + strconv.Itoa(i), "namespace_id": service["namespace_id"], "project_id": service["project_id"], "app_id": service["app_id"], "current_revision_id": service["current_revision_id"], "created_at": now(), "updated_at": now()})
		if e != nil {
			t.Fatal(e)
		}
	}
	code, r, _ := call(t, s, "GET", "/api/environments/"+store.String(eid)+"/config-releases/preview?limit=20&offset=100", nil, c, false)
	if code != 200 || store.Int(r["total"]) != 103 || len(store.Array(r["items"])) != 3 || store.Object(store.Array(r["items"])[0])["reason"] != "仅更新镜像" {
		t.Fatal(code, r)
	}
}

func TestResourcePreparationPinnedRetryAndOwnership(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	user := loginTest(t, s)
	namespace, secretName := "env-check", "check-pull"
	namespaceExists := false
	namespaceWrites, secretWrites := 0, 0
	secret := store.Row{"metadata": store.Row{"name": secretName, "resourceVersion": "20", "labels": store.Row{"owner": "other"}}, "type": "Opaque"}
	cluster := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/namespaces/"+namespace:
			if !namespaceExists {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(store.Row{"metadata": store.Row{"name": namespace}})
		case r.Method == "POST" && r.URL.Path == "/api/v1/namespaces":
			namespaceWrites++
			namespaceExists = true
			w.WriteHeader(201)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/secrets/"+secretName):
			if secret == nil {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(secret)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/secrets"):
			secretWrites++
			if e := json.NewDecoder(r.Body).Decode(&secret); e != nil {
				t.Error(e)
			}
			store.Object(secret["metadata"])["resourceVersion"] = "21"
			w.WriteHeader(201)
		default:
			t.Errorf("unexpected action %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", 400)
		}
	}))
	defer cluster.Close()
	cipher, _ := s.Box.Encrypt(store.JSON(store.Row{"token": "test", "insecure_skip_tls_verify": true}))
	cid, e := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": "env-test", "server": cluster.URL, "auth_type": "sa_token", "credential_encrypted": cipher, "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "准备测试", "code": "PREP", "tier": "test"}, user, true)
	if status != 200 {
		t.Fatal(env)
	}
	status, ns, _ := call(t, s, "POST", "/api/namespaces", store.Row{"name": namespace, "cluster_id": cid, "environment_id": env["id"], "tier": "test"}, user, true)
	if status != 200 {
		t.Fatal(ns)
	}
	reg := store.Row{"type": "swr", "scope_type": "environment", "scope_id": env["id"], "name": "reg", "attributes": store.Row{"server": "registry.example", "username": "read", "password": "version-one"}}
	status, rr, _ := call(t, s, "POST", "/api/resources", reg, user, true)
	if status != 200 {
		t.Fatal(rr)
	}
	path := "/api/environments/" + store.String(env["id"]) + "/preparations"
	prepare := func(body store.Row, key string) (int, store.Row) {
		t.Helper()
		r := httptest.NewRequest("POST", path, bytes.NewBufferString(store.JSON(body)))
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.Header.Set("Idempotency-Key", key)
		r.AddCookie(user)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var result store.Row
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
			t.Fatal(e)
		}
		return w.Code, result
	}
	body := store.Row{"namespace_id": ns["id"], "secret_mode": "manage", "secret_name": secretName, "registry_id": rr["id"], "registry_version": rr["version"]}
	code, task := prepare(body, "environment-test-1")
	if code != 200 {
		t.Fatal(code, task)
	}
	code, again := prepare(body, "environment-test-1")
	if code != 200 || task["id"] != again["id"] {
		t.Fatal("重复提交生成了新任务", code)
	}
	run := func() {
		t.Helper()
		if e := s.advancePreparation(ctx); e != nil {
			t.Fatal(e)
		}
	}
	detail := func() store.Row {
		t.Helper()
		status, r, _ := call(t, s, "GET", path+"/"+store.String(task["id"]), nil, user, false)
		if status != 200 {
			t.Fatal(status)
		}
		return r
	}
	run()
	run()
	receipt := detail()
	if receipt["status"] != "failed" || receipt["namespace_result"] != "已创建" || secretWrites != 0 || !strings.Contains(store.String(receipt["message"]), "不属于此环境") {
		t.Fatal("未保留部分成功或覆盖了外部对象", receipt)
	}
	secret = nil
	reg["base_version"] = 1
	store.Object(reg["attributes"])["password"] = "version-two"
	code, _, _ = call(t, s, "PUT", "/api/resources/"+store.String(rr["id"]), reg, user, true)
	if code != 200 {
		t.Fatal(code)
	}
	code, _, _ = call(t, s, "POST", path+"/"+store.String(task["id"])+"/retry", store.Row{}, user, true)
	if code != 200 {
		t.Fatal(code)
	}
	run()
	receipt = detail()
	if receipt["status"] != "success" || namespaceWrites != 1 || secretWrites != 1 {
		t.Fatal(receipt)
	}
	raw, e := base64.StdEncoding.DecodeString(store.String(store.Object(secret["data"])[".dockerconfigjson"]))
	if e != nil {
		t.Fatal(e)
	}
	value := store.String(store.Object(store.Object(store.Object(string(raw))["auths"])["registry.example"])["auth"])
	auth, e := base64.StdEncoding.DecodeString(value)
	if e != nil || string(auth) != "read:version-one" {
		t.Fatal("重试没有采用固定凭据版本")
	}
}

func TestSeparateGaussDependencyAndLegacyParent(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	register := func(kind, name string, attrs store.Row, parent int64, deps []any) store.Row {
		t.Helper()
		m := store.Row{"scope_type": "platform", "scope_id": 0, "type": kind, "name": name, "attributes": attrs, "parent_id": parent}
		if deps != nil {
			m["dependency_ids"] = deps
		}
		status, result, _ := call(t, s, "POST", "/api/resources", m, cookie, true)
		if status != 200 {
			t.Fatal(status, result)
		}
		return result
	}
	cluster := register("gauss_cluster", "dbs", store.Row{"servers": "db.example:5432"}, 0, nil)
	db := register("gauss_db", "orders-db", store.Row{"host": "db.example", "port": 5432}, 0, []any{cluster["id"]})
	usr := register("gauss_user", "app-user", store.Row{"user": "app", "password": "qa-value"}, 0, []any{db["id"]})
	schema := register("gauss_schema", "schema", store.Row{"database": "orders", "schema": "app"}, store.Int(db["id"]), []any{db["id"], usr["id"]})
	old := register("gauss_user", "legacy-user", store.Row{"user": "legacy", "password": "qa-value"}, store.Int(schema["id"]), nil)
	if store.Int(old["parent_id"]) != store.Int(schema["id"]) || store.Int(usr["parent_id"]) != 0 {
		t.Fatal("父链未独立保存")
	}
	path := "/api/resources/" + store.String(usr["id"])
	status, result, _ := call(t, s, "GET", path+"/usage", nil, cookie, false)
	if status != 200 || store.Int(result["total"]) != 1 {
		t.Fatal(result)
	}
	status, _, _ = call(t, s, "DELETE", path, nil, cookie, true)
	if status != 409 {
		t.Fatal("删除应受创建依赖保护")
	}
}
