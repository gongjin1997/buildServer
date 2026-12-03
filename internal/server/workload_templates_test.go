package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestVersionedTemplatesAndScopedManifest(t *testing.T) {
	s, unit, _, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	hit := func(method, path string, body store.Row, status int) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, body, cookie, true)
		if code != status {
			t.Fatalf("%s %s got %d: %v", method, path, code, v)
		}
		return v
	}
	first := hit("POST", "/api/environments", store.Row{"name": "第一环境", "code": "template-a", "tier": "test"}, 200)
	other := hit("POST", "/api/environments", store.Row{"name": "第二环境", "code": "template-b", "tier": "test"}, 200)
	env := fmt.Sprint(first["id"])
	base := "/api/environments/" + env
	otherBase := "/api/environments/" + fmt.Sprint(other["id"])
	old, err := s.service(ctx, unit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1 WHERE id=$2", first["id"], old["namespace_id"]); err != nil {
		t.Fatal(err)
	}
	resource := hit("POST", "/api/resources", store.Row{"name": "test-tls", "type": "elb_certificate", "scope_type": "environment", "scope_id": first["id"], "attributes": store.Row{"instance_id": "test-tls-1"}}, 200)
	id := store.Int(resource["id"])
	if _, err := s.DB.Exec(ctx, "INSERT INTO service_resource_bindings(service_id,resource_id,alias,created_by,created_at) VALUES($1,$2,'TLS',1,CURRENT_TIMESTAMP)", unit, id); err != nil {
		t.Fatal(err)
	}
	// A binding names the resource: the check probes it as it is now and needs no version.
	checkPath := fmt.Sprintf("%s/units/%d/bindings/%d/check", base, unit, id)
	hit("POST", checkPath, store.Row{}, 200)
	rec := hit("GET", fmt.Sprintf("%s/units/%d", base, unit), nil, 200)
	pin := store.Object(store.Array(rec["bindings"])[0])
	if pin["check_status"] != "success" || pin["checked_at"] == nil {
		t.Fatal("check result not shown for the bound resource")
	}
	up := base + "/units/" + fmt.Sprint(unit)
	spec := store.Object(old["spec"])
	workload := store.Object(spec["workload"])
	workload["pre_stop_seconds"] = 15
	spec["workload"] = workload
	if err := store.Update(ctx, s.DB.SQL, "service_revisions", store.Int(old["current_revision_id"]), store.Row{"spec_json": store.JSON(spec)}); err != nil {
		t.Fatal(err)
	}
	preStop := func(manifest store.Row) store.Row {
		t.Helper()
		for _, raw := range store.Array(manifest["objects"]) {
			obj := store.Object(raw)
			if obj["kind"] == "Deployment" {
				c := store.Object(store.Array(podSpec(obj)["containers"])[0])
				return store.Object(store.Object(c["lifecycle"])["preStop"])
			}
		}
		t.Fatal("部署单元预览缺少工作负载")
		return nil
	}
	before := hit("GET", up+"/manifest", nil, 200)
	if before["ready"] != true || before["placeholder"] != true || store.Int(before["template_version_id"]) != 1 || preStop(before)["sleep"] == nil {
		t.Fatal(before)
	}
	hit("GET", otherBase+"/units/"+fmt.Sprint(unit)+"/manifest", nil, 404)
	standard := store.Object(hit("GET", base+"/workload-template", nil, 200)["template"])
	if standard["name"] != "标准工作负载" || standard["builtin_key"] != "standard" {
		t.Fatal("新环境默认未使用标准工作负载", standard)
	}
	// Only the 标准工作负载 and custom templates are offered; the retired ERP template is not.
	for _, row := range store.Array(hit("GET", "/api/workload-templates", nil, 200)["items"]) {
		if store.Object(row)["builtin_key"] == "erp" {
			t.Fatal("模板库仍列出已下线的 ERP 模板")
		}
	}
	publishedPath := fmt.Sprintf("/api/workload-templates/%v/versions/%v", standard["template_id"], standard["id"])
	published := hit("GET", publishedPath, nil, 200)
	structure := store.Object(published["structure"])
	for _, item := range store.Array(store.Object(published["definition"])["objects"]) {
		part := store.Object(item)
		if !strings.Contains(store.String(structure[store.String(part["key"])]), "apiVersion:") {
			t.Fatalf("模板对象没有可读 YAML: %v", part["key"])
		}
	}
	previewInput := store.Row{"environment_id": first["id"], "unit_id": unit}
	readOnly := workspaceUser(t, s, cookie, "manifest-reader", false)
	user, err := s.DB.One(ctx, "SELECT id FROM users WHERE username=$1", "manifest-reader")
	if err != nil {
		t.Fatal(err)
	}
	hit("POST", "/api/bindings", store.Row{"subject_id": user["id"], "role": "namespace_viewer", "scope_type": "namespace", "scope_id": old["namespace_id"]}, 200)
	if code, _, _ := call(t, s, "POST", publishedPath+"/preview", previewInput, readOnly, true); code != 403 {
		t.Fatal("non-admin read template preview", code)
	}
	code, preview, _ := call(t, s, "POST", publishedPath+"/preview", previewInput, cookie, true)
	if code != 200 || !store.Bool(preview["ready"]) || preview["template_version_id"] != standard["id"] {
		t.Fatalf("管理员无法预览标准工作负载: %d %v", code, preview)
	}
	if got := preStop(preview); got["sleep"] != nil || store.JSON(store.Object(got["exec"])["command"]) != `["/bin/sh","-c","sleep 15"]` {
		t.Fatalf("标准工作负载未使用兼容退出动作: %v", got)
	}
	// A reference to a later ERP version renders the 标准工作负载; its own preview is gone with it.
	erp, err := s.DB.One(ctx, "SELECT v.id,v.template_id FROM workload_template_versions v JOIN workload_templates t ON t.id=v.template_id WHERE t.builtin_key='erp' AND v.number=2")
	if err != nil {
		t.Fatal(err)
	}
	hit("POST", fmt.Sprintf("/api/workload-templates/%v/versions/%v/preview", erp["template_id"], erp["id"]), previewInput, 404)
	if mapped, err := s.workloadVersion(ctx, store.Int(first["id"]), store.Int(erp["id"])); err != nil || store.Int(mapped["id"]) != store.Int(standard["id"]) {
		t.Fatal("ERP 后续版本未改用标准工作负载", mapped, err)
	}
	if legacy, err := s.workloadVersion(ctx, store.Int(first["id"]), 1); err != nil || store.Int(legacy["id"]) != 1 || !legacyBuiltin(legacy) {
		t.Fatal("模板之前的原有布局发生变化", legacy, err)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE environment_catalog SET enabled=TRUE,locked=TRUE,value_text='0',version=version+1 WHERE environment_id=$1 AND category='structure' AND key_name='image.deploy.lifecycle.sleep'", first["id"]); err != nil {
		t.Fatal(err)
	}
	if got := preStop(hit("POST", publishedPath+"/preview", previewInput, 200)); len(got) != 0 {
		t.Fatalf("显式锁定退出等待 0 秒仍生成动作: %v", got)
	}
	for _, entry := range store.Array(preview["objects"]) {
		labels := store.Object(store.Object(store.Object(entry)["metadata"])["labels"])
		if labels["app.kubernetes.io/part-of"] != "erp" {
			t.Fatal("实际预览没有应用发布版本声明")
		}
	}
	if original := hit("GET", up+"/manifest", nil, 200); original["template_version_id"] != before["template_version_id"] {
		t.Fatal("查看候选版本修改了现有修订")
	}
	hit("POST", publishedPath+"/preview", store.Row{"environment_id": other["id"], "unit_id": unit}, 404)
	hit("POST", fmt.Sprintf("/api/workload-templates/%v/versions/0/preview", standard["template_id"]), previewInput, 404)
	slots := hit("GET", base+"/resource-slots", nil, 200)
	if store.Int(slots["total"]) != 14 {
		t.Fatal(slots)
	}
	// An environment from an earlier build is missing the optional gateway slot.
	if _, err = s.DB.Exec(ctx, "DELETE FROM environment_resource_slots WHERE environment_id=$1 AND requirement='nginx'", first["id"]); err != nil {
		t.Fatal(err)
	}
	if err = s.ensureResourceSlots(ctx); err != nil {
		t.Fatal(err)
	}
	slots = hit("GET", base+"/resource-slots", nil, 200)
	if store.Int(slots["total"]) != 14 {
		t.Fatal("missing baseline item after startup backfill")
	}
	if err = s.ensureResourceSlots(ctx); err != nil {
		t.Fatal(err)
	}
	if again := hit("GET", base+"/resource-slots", nil, 200); store.Digest(slots) != store.Digest(again) {
		t.Fatal("resource slot creation not idempotent")
	}
	a := hit("POST", "/api/workload-templates", store.Row{"name": "环境模板", "environment_id": first["id"]}, 200)
	tp := "/api/workload-templates/" + fmt.Sprint(a["id"])
	def := store.Object(a["definition"])
	def["objects"] = append(store.Array(def["objects"]), store.Row{"key": "extra", "base": "custom", "yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: extra}\ndata: {mark: first}"})
	hit("PUT", tp+"/draft", store.Row{"base_version": a["draft_version"], "definition": def}, 200)
	hit("POST", tp+"/versions", store.Row{"base_version": a["draft_version"]}, 409)
	pub := hit("POST", tp+"/versions", store.Row{"base_version": 2}, 200)
	vid := pub["version_id"]
	hit("PUT", otherBase+"/workload-template", store.Row{"base_version": 1, "template_version_id": vid}, 404)
	hit("PUT", base+"/workload-template", store.Row{"base_version": 1, "template_version_id": vid}, 200)
	if current := hit("GET", up+"/manifest", nil, 200); current["template_version_id"] != before["template_version_id"] {
		t.Fatal("existing unit silently upgraded")
	}
	m := store.Row{"base_version": before["version"], "template_version_id": vid}
	pr := hit("POST", up+"/workload-template/preview", m, 200)
	if !store.Bool(pr["ready"]) || len(store.Array(pr["objects"])) != len(store.Array(before["objects"]))+1 {
		t.Fatal(pr["missing"])
	}
	hit("PUT", up+"/workload-template", m, 409)
	m["preview_token"] = pr["preview_token"]
	got := hit("PUT", up+"/workload-template", m, 200)
	if got["template_version_id"] != vid {
		t.Fatal(got)
	}
	hit("PUT", up+"/workload-template", m, 409)
	current := hit("GET", "/api/services/"+fmt.Sprint(unit), nil, 200)
	hit("PUT", "/api/services/"+fmt.Sprint(unit), store.Row{"base_revision": current["current_revision_id"], "spec": current["spec"]}, 200)
	if r := hit("GET", up+"/manifest", nil, 200); r["template_version_id"] != vid {
		t.Fatal("normal spec edit lost pinned version")
	}
	v1 := hit("GET", tp+"/versions/"+fmt.Sprint(vid), nil, 200)
	newDef := store.Clone(def)
	newDef["objects"] = store.Array(def["objects"])[:len(store.Array(def["objects"]))-1]
	a = hit("PUT", tp+"/draft", store.Row{"base_version": pub["draft_version"], "definition": newDef}, 200)
	hit("POST", tp+"/versions", store.Row{"base_version": a["draft_version"]}, 200)
	if v := hit("GET", tp+"/versions/"+fmt.Sprint(vid), nil, 200); store.Digest(v1) != store.Digest(v) {
		t.Fatal("published version mutated")
	}
	// The unit names the template and renders its latest publication; earlier ones are history only.
	latest := hit("GET", tp, nil, 200)
	if r := hit("GET", up+"/manifest", nil, 200); r["template_version_id"] != latest["version_id"] || len(store.Array(r["objects"])) != len(store.Array(before["objects"])) {
		t.Fatal("部署单元未使用模板的最新发布", r["template_version_id"], latest["version_id"])
	}
	// Choosing any version of a template stores its current one.
	if chosen := hit("PUT", base+"/workload-template", store.Row{"base_version": 2, "template_version_id": vid}, 200); chosen["template_version_id"] != latest["version_id"] {
		t.Fatal("选择模板未引用其当前发布", chosen)
	}
}
func TestEnvironmentConfigurationBatchIsAtomic(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	hit := func(method, path string, m store.Row, expect int) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, m, c, true)
		if code != expect {
			t.Fatal(method, path, code, v)
		}
		return v
	}
	e := hit("POST", "/api/environments", store.Row{"name": "批量", "code": "cfg-batch", "tier": "test"}, 200)
	base := "/api/environments/" + fmt.Sprint(e["id"]) + "/system-config"
	m := store.Row{"items": []any{store.Row{"key": "ZZ_UNIT_CODE", "kind": "env", "enabled": true, "value": "0011", "locked": true}, store.Row{"key": "ZZ_UNIT_MODE", "kind": "env", "enabled": true, "value": "fast"}}}
	hit("PUT", base+"/batch", m, 200)
	rows := store.Array(hit("GET", base+"?key=ZZ_UNIT&state=locked", nil, 200)["items"])
	if len(rows) != 1 || store.Object(rows[0])["key"] != "ZZ_UNIT_CODE" {
		t.Fatal(rows)
	}
	rec := store.Object(rows[0])
	m["items"] = []any{store.Row{"id": rec["id"], "base_version": rec["base_version"], "value": "updated"}, store.Row{"id": rec["id"], "base_version": -1, "value": "stale"}}
	hit("PUT", base+"/batch", m, 409)
	one := store.Array(hit("GET", base+"?key=ZZ_UNIT_CODE", nil, 200)["items"])
	if store.Object(one[0])["value"] != "0011" {
		t.Fatal("partial write")
	}
}
