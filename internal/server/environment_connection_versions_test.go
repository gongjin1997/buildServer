package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestEnvironmentSelectionVersionsAreDeprecated(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body store.Row) store.Row {
		t.Helper()
		code, result, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatalf("%s %s: %d %v", method, path, code, result)
		}
		return result
	}
	reg := hit("POST", "/api/registries", store.Row{"name": "current-registry", "server": "registry.example.test", "organization": "team", "tiers": []string{"test"}})
	elbInput := store.Row{"name": "current-elb", "type": "elb", "scope_type": "platform", "scope_id": 0, "attributes": store.Row{"instance_id": "elb-original"}}
	elb := hit("POST", "/api/resources", elbInput)
	env := hit("POST", "/api/environments", store.Row{"name": "当前连接", "code": "current-connections", "tier": "test",
		"erp_base_image": "registry.example.test/sdk/java:8", "erp_base_registry_id": reg["id"], "erp_base_registry_version": 999,
		"selections": store.Row{"swr": reg["id"], "elb": elb["id"]}, "target_organization": "team"})
	base := "/api/environments/" + store.String(env["id"])
	assertUnpinned := func() {
		t.Helper()
		rows, err := s.DB.Query(ctx, "SELECT target_version FROM environment_selections WHERE environment_id=$1", env["id"])
		if err != nil || len(rows) != 2 {
			t.Fatalf("environment selections: %v %v", rows, err)
		}
		for _, row := range rows {
			if store.Int(row["target_version"]) != 0 {
				t.Fatal("environment save wrote a deprecated version", row)
			}
		}
	}
	if env["erp_base_registry_version"] != nil {
		t.Fatal("environment creation accepted a deprecated registry version")
	}
	assertUnpinned()
	// 模拟升级前存量列；后续保存连接和环境基本信息都不得维护这些固定值。
	if _, err := s.DB.Exec(ctx, "UPDATE environments SET erp_base_registry_version=1 WHERE id=$1", env["id"]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE environment_selections SET target_version=1 WHERE environment_id=$1", env["id"]); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Insert(ctx, s.DB.SQL, "environment_checks", store.Row{"environment_id": env["id"], "requirement": "elb", "target_id": elb["id"], "target_version": "1", "status": "success", "message": "原版本检查通过", "checked_by": 1, "checked_at": now()}); err != nil {
		t.Fatal(err)
	}
	reg = hit("PUT", "/api/registries/"+store.String(reg["id"]), store.Row{"base_version": reg["version"], "organization": "new-default"})
	elbInput["base_version"], elbInput["attributes"] = elb["version"], store.Row{"instance_id": "elb-current"}
	elb = hit("PUT", "/api/resources/"+store.String(elb["id"]), elbInput)
	env = hit("PUT", base, store.Row{"name": "更新环境", "tier": "test", "base_version": env["version"], "erp_base_registry_version": 999})
	if store.Int(env["erp_base_registry_version"]) != 1 {
		t.Fatal("environment update rewrote the compatibility column")
	}
	old, err := s.DB.One(ctx, "SELECT target_version,target_organization FROM environment_selections WHERE environment_id=$1 AND requirement='swr'", env["id"])
	if err != nil || store.Int(old["target_version"]) != 1 || old["target_organization"] != "team" {
		t.Fatalf("registry save rewrote environment selections: %v %v", old, err)
	}
	root, err := s.erpRootConnection(ctx, s.DB.SQL, env, "registry.example.test")
	if err != nil || store.Int(root["version"]) != store.Int(reg["version"]) {
		t.Fatalf("root connection did not use the current version: %v %v", root, err)
	}
	request := hit("GET", base+"/resource-request", nil)
	for _, raw := range store.Array(request["items"]) {
		item := store.Object(raw)
		want := map[string]store.Row{"swr": reg, "elb": elb}[store.String(item["key"])]
		if want == nil {
			continue
		}
		if store.Int(store.Object(item["target"])["version"]) != store.Int(want["version"]) || item["pinned_version"] != nil || item["version_available"] != nil || item["check_status"] != "untested" {
			t.Fatal("readiness retained a legacy pin or check result", item)
		}
	}
	defaults, err := s.environmentDefaultPins(ctx, s.DB.SQL, store.Int(env["id"]), 0)
	if err != nil || len(defaults) != 2 {
		t.Fatalf("default bindings: %v %v", defaults, err)
	}
	for _, pin := range defaults {
		if store.Int(pin["version"]) != 2 {
			t.Fatal("new unit default retained the legacy environment version", pin)
		}
	}
	entry, pins, err := s.ingressEntry(ctx, store.Row{"id": 0}, store.Row{"id": 0, "environment_id": env["id"]}, store.Row{})
	if err != nil || entry["elb_id"] != "elb-current" || len(pins) != 1 || store.Int(store.Object(pins[0])["version"]) != 2 {
		t.Fatalf("ingress did not snapshot the current environment default: %v %v %v", entry, pins, err)
	}
	hit("PUT", base+"/resource-request", store.Row{"base_version": request["version"], "selections": request["selections"], "entries": []any{}, "refresh_versions": store.Row{"elb": false, "swr": true}})
	assertUnpinned()
	selected, err := s.DB.One(ctx, "SELECT target_organization FROM environment_selections WHERE environment_id=$1 AND requirement='swr'", env["id"])
	if err != nil || selected["target_organization"] != "team" {
		t.Fatal("saving selections lost the explicit organization", err)
	}
}

func TestPreparationSnapshotsCurrentConnections(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body store.Row) store.Row {
		t.Helper()
		code, result, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatalf("%s %s: %d %v", method, path, code, result)
		}
		return result
	}
	kubeconfig := func(server, token string) string {
		return store.JSON(store.Row{"apiVersion": "v1", "kind": "Config", "current-context": "test",
			"clusters": []store.Row{{"name": "test", "cluster": store.Row{"server": server}}},
			"contexts": []store.Row{{"name": "test", "context": store.Row{"cluster": "test", "user": "test"}}},
			"users":    []store.Row{{"name": "test", "user": store.Row{"token": token}}}})
	}
	cluster := hit("POST", "/api/clusters", store.Row{"name": "snapshot-cluster", "tiers": []string{"test"}, "kubeconfig": kubeconfig("https://original.example.test", "original-token")})
	reg := hit("POST", "/api/registries", store.Row{"name": "snapshot-registry", "server": "registry.example.test", "tiers": []string{"test"}, "pull_username": "reader", "pull_password": "original-pull", "username": "writer", "password": "original-push"})
	env := hit("POST", "/api/environments", store.Row{"name": "快照环境", "code": "snapshot-env", "tier": "test", "selections": store.Row{"cluster": cluster["id"], "swr": reg["id"]}})
	ns := hit("POST", "/api/namespaces", store.Row{"name": "snapshot-ns", "cluster_id": cluster["id"], "environment_id": env["id"]})
	// 旧安装中的固定列不能决定新准备任务的版本。
	if _, err := s.DB.Exec(ctx, "UPDATE environment_selections SET target_version=1 WHERE environment_id=$1 AND requirement='swr'", env["id"]); err != nil {
		t.Fatal(err)
	}
	prepare := func(key string) store.Row {
		t.Helper()
		body := store.Row{"namespace_id": ns["id"], "secret_mode": "manage", "secret_name": "pull-secret", "registry_id": reg["id"], "registry_version": reg["version"]}
		r := httptest.NewRequest("POST", "/api/environments/"+store.String(env["id"])+"/preparations", bytes.NewBufferString(store.JSON(body)))
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.Header.Set("Idempotency-Key", key)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var result store.Row
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 {
			t.Fatalf("preparation: %d %v %v", w.Code, result, err)
		}
		row, err := s.DB.One(ctx, "SELECT registry_id,registry_version,cluster_id,cluster_server,cluster_credential FROM environment_preparations WHERE id=$1", result["id"])
		if err != nil {
			t.Fatal(err)
		}
		row["id"] = result["id"]
		return row
	}
	first := prepare("snapshot-original")
	if _, err := s.DB.Exec(ctx, "UPDATE environment_preparations SET status='success' WHERE id=$1", first["id"]); err != nil {
		t.Fatal(err)
	}
	reg = hit("PUT", "/api/registries/"+store.String(reg["id"]), store.Row{"base_version": reg["version"], "pull_password": "current-pull", "password": "current-push"})
	cluster = hit("PUT", "/api/clusters/"+store.String(cluster["id"]), store.Row{"base_version": cluster["version"], "kubeconfig": kubeconfig("https://current.example.test", "current-token")})
	second := prepare("snapshot-current")
	if store.Int(second["registry_version"]) != store.Int(reg["version"]) || second["cluster_server"] != cluster["server"] || second["cluster_credential"] == first["cluster_credential"] {
		t.Fatal("new preparation did not snapshot saved registry and cluster settings")
	}
	old, err := s.DB.One(ctx, "SELECT registry_version,cluster_server,cluster_credential FROM environment_preparations WHERE id=$1", first["id"])
	if err != nil || store.Int(old["registry_version"]) != store.Int(first["registry_version"]) || old["cluster_server"] != first["cluster_server"] || old["cluster_credential"] != first["cluster_credential"] {
		t.Fatal("saved connections changed an existing task snapshot", err)
	}
	for purpose, expected := range map[registryCredentialPurpose]string{registryPull: "original-pull", registryPush: "original-push"} {
		cfg, err := s.connectionAt(ctx, first["registry_id"], first["registry_version"], purpose)
		if err != nil || cfg.Registry.Password != expected {
			t.Fatal("historical registry credentials were overwritten", err)
		}
	}
	versions, err := s.DB.One(ctx, "SELECT count(*) AS n FROM resource_versions v JOIN registry_push_versions p ON p.resource_version_id=v.id WHERE v.resource_id=$1", reg["id"])
	if err != nil || store.Int(versions["n"]) != 2 {
		t.Fatal("registry credential history was not retained", err)
	}
}

func TestERPRegistryChangesInvalidatePreview(t *testing.T) {
	s := testServer(t)
	s.Config.Build.MaxUploadMB = 8
	cookie := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body store.Row) store.Row {
		t.Helper()
		code, result, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatalf("%s %s: %d %v", method, path, code, result)
		}
		return result
	}
	connection := func(name string) store.Row {
		t.Helper()
		peer := erpTestRegistry(t, func(*http.Request) bool { return true }, func(*http.Request) (int64, int) { return 1, 1 }, func() []string { return []string{} })
		return hit("POST", "/api/registries", store.Row{"name": name, "server": peer, "tiers": []string{"test"}, "organization": "team", "username": "writer", "password": "original-password"})
	}
	root, target := connection("preview-root"), connection("preview-target")
	if _, err := s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,'team')", target["id"]); err != nil {
		t.Fatal(err)
	}
	env := hit("POST", "/api/environments", store.Row{"name": "预览变更", "code": "preview-changed", "tier": "test", "erp_base_image": store.String(root["server"]) + "/sdk/java:8", "erp_base_registry_id": root["id"], "selections": store.Row{"swr": target["id"]}, "target_organization": "team"})
	app := hit("POST", "/api/apps", store.Row{"name": "preview-changed", "project_id": 1, "repository": "orders"})
	jar := testERPJar(t)
	preview := func() store.Row {
		return hit("POST", "/api/apps/"+store.String(app["id"])+"/preview", store.Row{"environment_id": env["id"], "tag": "1.0.0", "artifact": store.Row{"name": "orders.jar", "size": len(jar)}})
	}
	values := store.Row{"app_id": app["id"], "environment_id": env["id"], "tag": "1.0.0", "request_key": "preview-changed-upload"}
	for _, reg := range []*store.Row{&root, &target} {
		plan := preview()
		*reg = hit("PUT", "/api/registries/"+store.String((*reg)["id"]), store.Row{"base_version": (*reg)["version"], "password": "current-password"})
		values["preview_token"] = plan["preview_token"]
		code, result := erpTestUpload(s, cookie, values, "orders.jar", [][]byte{jar})
		if code != 409 || result["code"] != "BUILD_PLAN_CHANGED" || !strings.Contains(store.String(result["detail"]), "仓库配置已变更，请重新预览") {
			t.Fatalf("stale registry preview: %d %v", code, result)
		}
		count, err := s.DB.One(ctx, "SELECT count(*) AS n FROM jobs WHERE app_id=$1", app["id"])
		if err != nil || store.Int(count["n"]) != 0 {
			t.Fatal("stale preview queued a job", err)
		}
	}
	plan := preview()
	if plan["registry_version"] != target["version"] || plan["base_registry_version"] != root["version"] {
		t.Fatal("new preview did not use saved connections", plan)
	}
	values["preview_token"] = plan["preview_token"]
	code, result := erpTestUpload(s, cookie, values, "orders.jar", [][]byte{jar})
	if code != 200 {
		t.Fatalf("fresh preview: %d %v", code, result)
	}
	job, err := s.DB.One(ctx, "SELECT registry_id,registry_version,base_registry_id,base_registry_version FROM jobs WHERE id=$1", result["id"])
	if err != nil || store.Int(job["registry_version"]) != store.Int(target["version"]) || store.Int(job["base_registry_version"]) != store.Int(root["version"]) {
		t.Fatal("job did not preserve both registry snapshots", err)
	}
	for _, role := range []string{"", "base_"} {
		hit("PUT", "/api/registries/"+store.String(job[role+"registry_id"]), store.Row{"base_version": job[role+"registry_version"], "password": "after-enqueue"})
		cfg, err := s.connectionAt(ctx, job[role+"registry_id"], job[role+"registry_version"], registryBuildRead)
		if err != nil || cfg.Registry.Password != "current-password" {
			t.Fatal("queued build credentials changed", err)
		}
	}
}
