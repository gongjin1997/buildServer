package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"swr.local/swr-builder/internal/store"
	"sync"
	"testing"
)

func TestEnvironmentBindingAndUnitConfig(t *testing.T) {
	s, old, _, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	legacy, err := s.service(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, r, _ := call(t, s, method, path, body, cookie, true)
		if code != want {
			t.Fatalf("%s %s: %d %v", method, path, code, r)
		}
		return r
	}
	env := hit("POST", "/api/environments", store.Row{"name": "交付", "code": "binding-qa", "tier": "test"}, 200)["id"]
	base := "/api/environments/" + store.String(env)
	other := hit("POST", "/api/environments", store.Row{"name": "隔离", "code": "second-qa", "tier": "test"}, 200)["id"]
	nid, pid, aid := legacy["namespace_id"], legacy["project_id"], legacy["app_id"]
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1 WHERE id=$2", env, nid); err != nil {
		t.Fatal(err)
	}
	hit("PUT", base+"/app-bindings/"+store.String(aid)+"/template", store.Row{"base_version": 0, "workload_kind": "Deployment", "required_resources": []string{"endpoint"}, "required_params": []string{}, "secret_refs": []string{}, "certificate_refs": []any{}}, 200)
	list := hit("GET", base+"/app-bindings", nil, 200)
	if len(store.Array(list["apps"])) == 0 || len(store.Array(list["project_namespaces"])) == 0 {
		t.Fatal("缺少应用或命名空间")
	}
	send := func(body store.Row, key string) (int, store.Row) {
		r := httptest.NewRequest("POST", base+"/app-bindings", bytes.NewBufferString(store.JSON(body)))
		r.AddCookie(cookie)
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var response store.Row
		json.Unmarshal(w.Body.Bytes(), &response)
		return w.Code, response
	}
	bind := func(name string, ready bool) int64 {
		t.Helper()
		body := store.Row{"name": name, "project_id": pid, "app_id": aid, "namespace_id": nid}
		preview := hit("POST", base+"/app-bindings/preview", body, 200)
		if store.Bool(preview["ready"]) != ready {
			t.Fatal(preview["missing"])
		}
		body["preview_token"] = preview["preview_token"]
		results := make([]store.Row, 2)
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func(i int) { defer wg.Done(); codes[i], results[i] = send(body, "binding-"+name) }(i)
		}
		wg.Wait()
		if codes[0] != 200 || codes[1] != 200 || results[0]["id"] != results[1]["id"] {
			t.Fatal(codes, results)
		}
		return store.Int(results[0]["id"])
	}
	primary, worker := bind("api", false), bind("worker", false)
	if primary == worker {
		t.Fatal("部署单元被合并")
	}
	url := func(id int64) string { return fmt.Sprintf("%s/units/%d", base, id) }
	resource := hit("POST", "/api/resources", store.Row{"type": "endpoint", "scope_type": "environment", "scope_id": env, "name": "db", "attributes": store.Row{"name": "DATABASE", "url": "https://db.example.test"}}, 200)
	editResource := func(sid int64) {
		u := hit("GET", url(sid), nil, 200)
		r := hit("PUT", url(sid), store.Row{"base_version": u["version"], "bindings": []any{store.Row{"resource_id": resource["id"], "alias": "MAIN"}}}, 200)
		if !store.Bool(r["ready"]) {
			t.Fatal(r["missing"])
		}
	}
	// A unit follows the reference platform's image package, whose Ingress needs the environment's ELB: until one is selected the unit
	// reports the entry as missing.
	unit := hit("GET", url(primary), nil, 200)
	gap := hit("PUT", url(primary), store.Row{"base_version": unit["version"], "bindings": []any{store.Row{"resource_id": resource["id"], "alias": "MAIN"}}}, 200)
	if store.Bool(gap["ready"]) || !strings.Contains(store.JSON(gap["missing"]), "ELB") {
		t.Fatal("a standard-layout unit without an ELB must report its missing ingress entry", gap["missing"])
	}
	elb := hit("POST", "/api/resources", store.Row{"type": "elb", "scope_type": "environment", "scope_id": env, "name": "entry", "attributes": store.Row{"instance_id": "elb-id-1", "elb_class": "performance", "ingress_class": "cce", "port": 443}}, 200)
	request := hit("GET", base+"/resource-request", nil, 200)
	hit("PUT", base+"/resource-request", store.Row{"base_version": request["version"], "entries": []any{}, "selections": store.Row{"elb": elb["id"]}}, 200)
	editResource(primary)
	editResource(worker)
	// An environment can need a cache without every DU consuming it. A DU-specific
	// declaration participates in the same readiness check as a named application requirement.
	cache := hit("POST", "/api/resources", store.Row{"type": "redis", "scope_type": "environment", "scope_id": env, "name": "cache29", "attributes": store.Row{"host": "cache.example.test", "port": 6379}}, 200)
	req := hit("GET", base+"/resource-request", nil, 200)
	hit("PUT", base+"/resource-request", store.Row{"base_version": req["version"], "entries": []any{}, "selections": store.Row{"redis": cache["id"], "elb": elb["id"]}}, 200)
	isolated := hit("GET", url(primary), nil, 200)
	need := hit("PUT", url(primary), store.Row{"base_version": isolated["version"], "unit_resource_requirements": []string{"redis/CACHE"}}, 200)
	if store.Bool(need["ready"]) || !strings.Contains(store.JSON(need["missing"]), "redis/CACHE") || !store.Bool(hit("GET", url(worker), nil, 200)["ready"]) {
		t.Fatal("DU-specific resource requirement leaked or failed to block", need["missing"])
	}
	hit("PUT", url(primary), store.Row{"base_version": isolated["version"], "unit_resource_requirements": []string{}}, 409)
	hit("PUT", url(primary), store.Row{"base_version": need["version"], "unit_resource_requirements": []string{"redis", "redis"}}, 400)
	need = hit("PUT", url(primary), store.Row{"base_version": need["version"], "bindings": []any{store.Row{"resource_id": resource["id"], "alias": "MAIN"}, store.Row{"resource_id": cache["id"], "alias": "CACHE"}}}, 200)
	if !store.Bool(need["ready"]) || len(store.Array(need["resource_needs"])) != 2 {
		t.Fatal("bound requirement did not resolve", need["resource_needs"], need["missing"])
	}
	for _, item := range store.Array(need["resource_needs"]) {
		if !store.Bool(store.Object(item)["bound"]) {
			t.Fatal("binding and release disagree")
		}
	}
	newPreview := hit("POST", base+"/app-bindings/preview", store.Row{"name": "no-copy", "project_id": pid, "app_id": aid, "namespace_id": nid}, 200)
	if len(store.Array(newPreview["bindings"])) != 0 {
		t.Fatal("environment inventory auto-bound to a new DU")
	}
	otherURL := "/api/environments/" + store.String(other)
	hit("GET", fmt.Sprintf("%s/units/%d", otherURL, primary), nil, 404)
	fields := base + "/system-config"
	get := func(key string, sid int64, view string) store.Row {
		t.Helper()
		for _, v := range store.Array(hit("GET", fmt.Sprintf("%s?q=%s&view=%s&unit_id=%d", fields, key, view, sid), nil, 200)["items"]) {
			r := store.Object(v)
			if r["key"] == key {
				return r
			}
		}
		t.Fatalf("找不到 %s", key)
		return nil
	}
	set := func(key string, sid int64, view string, body store.Row, want int) {
		t.Helper()
		r := get(key, sid, view)
		body["base_version"] = r["base_version"]
		if sid > 0 {
			body["unit_id"] = sid
		}
		hit("PUT", fields+"/"+store.String(r["id"]), body, want)
	}
	objects := func(id int64) string {
		t.Helper()
		svc, e := s.service(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		os, _, e := s.render(ctx, svc, "registry.test/team/app:1", 0)
		if e != nil {
			t.Fatal(e)
		}
		return store.JSON(redactObjects(os))
	}
	hit("POST", fields, store.Row{"key": "TEAM_FLAG", "kind": "env", "value": "env-only", "enabled": true}, 200)
	// Following the reference platform, a configuration key reaches the container when the unit's artifact references it or, as here,
	// when the application template declares it as a runtime parameter.
	appTemplate := hit("GET", base+"/app-bindings/"+store.String(aid)+"/template", nil, 200)
	hit("PUT", base+"/app-bindings/"+store.String(aid)+"/template", store.Row{"base_version": appTemplate["version"], "workload_kind": "Deployment", "required_resources": []string{"endpoint"}, "required_params": []string{"TEAM_FLAG"}, "secret_refs": []string{}, "certificate_refs": []any{}}, 200)
	// The unit editor starts with local records. Adding an inherited key by name makes the override.
	hit("POST", fields, store.Row{"key": "TEAM_FLAG", "unit_id": primary, "kind": "env", "description": "", "value": "", "enabled": true}, 200)
	if strings.Contains(objects(primary), "env-only") || !strings.Contains(objects(worker), "env-only") {
		t.Fatal("显式空值或环境继承")
	}
	// Configuration has no lock (2026-12-03): the environment cannot stop a unit's own value, and a locked flag is ignored.
	set("TEAM_FLAG", 0, "global", store.Row{"locked": true}, 200)
	set("TEAM_FLAG", primary, "unit", store.Row{"value": "unit-own"}, 200)
	if !strings.Contains(objects(primary), "unit-own") || !strings.Contains(objects(worker), "env-only") {
		t.Fatal("部署单元的值应覆盖环境值")
	}
	set("TEAM_FLAG", primary, "unit", store.Row{"inherit": true}, 200)
	// A service created with the old inheritance flag can move one field into the new unit editor.
	if _, err = store.Insert(ctx, s.DB.SQL, "parameter_sets", store.Row{"scope_type": "service", "scope_id": primary, "entries": store.JSON([]any{store.Row{"key": "replicas", "value": 2}}), "version": 1, "inherit_enabled": true, "updated_at": now()}); err != nil {
		t.Fatal(err)
	}
	hit("POST", fields, store.Row{"key": "image.deploy.replicas", "unit_id": primary, "kind": "env", "value": "0", "enabled": true}, 200)
	hit("POST", fields, store.Row{"key": "service.enabled", "unit_id": primary, "kind": "env", "value": "false", "enabled": true}, 200)
	// the reference platform's Ingress routes to the unit's Service, so a unit without a Service also switches its Ingress off.
	hit("POST", fields, store.Row{"key": "ingress.enabled", "unit_id": primary, "kind": "env", "value": "false", "enabled": true}, 200)
	if !strings.Contains(objects(primary), `"replicas":0`) || strings.Contains(objects(primary), `"kind":"Service"`) || strings.Contains(objects(primary), `"kind":"Ingress"`) {
		t.Fatal("零副本与禁用 Service 应进入渲染")
	}
	key := "GAUSS_PASSWORD"
	hit("POST", fields, store.Row{"key": key, "kind": "secret_env", "enabled": false}, 200)
	set(key, primary, "sensitive", store.Row{"referenced": true}, 200)
	u := hit("GET", url(primary), nil, 200)
	if store.Bool(u["ready"]) || !strings.Contains(store.JSON(u["missing"]), key) {
		t.Fatal(u)
	}
	set(key, 0, "sensitive", store.Row{"value": "fixture-only", "enabled": true}, 200)
	if !strings.Contains(objects(primary), key) || strings.Contains(objects(worker), key) || strings.Contains(objects(primary), "fixture-only") {
		t.Fatal("敏感分发或预览脱敏错误")
	}
	cert := hit("POST", base+"/certificates", store.Row{"name": "chain", "filename": "chain.crt", "content_base64": "dGVzdA=="}, 200)
	u = hit("GET", url(primary), nil, 200)
	hit("PUT", url(primary)+"/certificates", store.Row{"base_version": u["version"], "certificates": []any{store.Row{"certificate_id": cert["id"], "version": 1, "mount_path": "/etc/qa/chain.crt"}}}, 200)
	hit("POST", base+"/certificates/"+store.String(cert["id"])+"/rotate", store.Row{"filename": "chain.crt", "content_base64": "Y29uZmln", "base_version": 1}, 200)
	if !strings.Contains(objects(primary), "/etc/qa/chain.crt") || strings.Contains(objects(worker), "/etc/qa/chain.crt") {
		t.Fatal("证书挂载越界")
	}
	hit("GET", otherURL+"/certificates/"+store.String(cert["id"]), nil, 404)
	hit("GET", "/api/certificates/"+store.String(cert["id"]), nil, 404)
	// A mount names the certificate, as the reference platform's 证书配置 does: after a re-upload it carries the new file.
	first := hit("GET", url(primary), nil, 200)
	if store.Int(store.Object(store.Array(first["certificates"])[0])["version"]) != 2 {
		t.Fatal("证书挂载应使用证书当前文件", first["certificates"])
	}
	template := base + "/app-bindings/" + store.String(aid) + "/template"
	dto := store.Row{"base_version": hit("GET", template, nil, 200)["version"], "workload_kind": "DaemonSet", "required_params": []string{"TEAM_FLAG"}, "secret_refs": []string{key}, "required_resources": []string{"endpoint/db"}, "certificate_refs": []any{store.Row{"certificate_id": cert["id"], "version": 2, "mount_path": "/etc/unit/trust.crt"}}}
	hit("PUT", template, dto, 200)
	hit("PUT", template, dto, 409)
	foreign := store.Clone(dto)
	foreign["base_version"] = 0
	hit("PUT", otherURL+"/app-bindings/"+store.String(aid)+"/template", foreign, 404)
	draft := store.Row{"project_id": pid, "app_id": aid, "namespace_id": nid, "name": "catalog-daemon", "bindings": []any{store.Row{"resource_id": resource["id"], "alias": "MAIN"}}}
	pp := hit("POST", base+"/app-bindings/preview", draft, 200)
	if !store.Bool(pp["ready"]) || pp["workload_kind"] != "DaemonSet" || !strings.Contains(store.JSON(pp["objects"]), "/etc/unit/trust.crt") {
		t.Fatal("应用预置未进入首次预览", pp["missing"])
	}
	draft["preview_token"] = pp["preview_token"]
	set("k8s.daemonSet.requests.cpu", 0, "global", store.Row{"value": "250m", "enabled": true}, 200)
	if code, _ := send(draft, "stale-draft"); code != 409 {
		t.Fatal("结构参数变动后仍能使用过期预览", code)
	}
	next := hit("POST", base+"/app-bindings/preview", draft, 200)
	draft["preview_token"] = next["preview_token"]
	code, saved := send(draft, "daemon-commit")
	if code != 200 {
		t.Fatal(code, saved)
	}
	if !strings.Contains(objects(store.Int(saved["id"])), key) || !strings.Contains(objects(store.Int(saved["id"])), "250m") {
		t.Fatal("预览与首次保存后的清单不一致")
	}
	set(key, worker, "sensitive", store.Row{"referenced": false}, 409)
	// A legacy certificate identifier must not be usable in a different environment.
	hit("POST", "/api/config-sets", store.Row{"name": "leak", "kind": "secret_files", "scope_type": "environment", "scope_id": other, "entries": []any{store.Row{"key": "ca.crt", "certificate_id": cert["id"], "certificate_version": 1}}}, 400)

}
