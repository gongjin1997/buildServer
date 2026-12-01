package server

import (
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/store"
)

func TestSharedRenderKeysAndNamespacePackage(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, out, _ := call(t, s, method, path, body, admin, true)
		if code != want {
			t.Fatalf("%s %s = %d want %d: %v", method, path, code, want, out)
		}
		return out
	}
	env := hit("POST", "/api/environments", store.Row{"name": "渲染环境", "code": "shared-test", "tier": "test", "config_delivery_profile": "swr-spring-secret"}, 200)
	second := hit("POST", "/api/environments", store.Row{"name": "另一环境", "code": "shared-other", "tier": "test"}, 200)
	if env["config_delivery_profile"] != "cce-cnnc-shared" || second["config_delivery_profile"] != "cce-cnnc-shared" {
		t.Fatal("legacy mode still selected")
	}
	base := "/api/environments/" + store.String(env["id"])
	other := "/api/environments/" + store.String(second["id"])
	field := func(root, key string) store.Row {
		t.Helper()
		page := hit("GET", root+"/system-config?view=global&key="+key, nil, 200)
		for _, raw := range store.Array(page["items"]) {
			r := store.Object(raw)
			if r["key"] == key {
				return r
			}
		}
		t.Fatalf("missing %s", key)
		return nil
	}
	log := field(base, "image.log4j2.mount.enabled")
	if !store.Bool(log["inherits_common"]) || log["value"] != "false" {
		t.Fatal(log)
	}
	for key, output := range map[string]string{"T_ENTRY_POLICY": "application-iac.properties", "MQS_SERVER_API": "application-global.properties", "APM2_ENABLED": "运行变量 ConfigMap"} {
		f := field(base, key)
		if f["output_file"] != output || store.Bool(f["has_value"]) {
			t.Fatalf("%s wrong file/default: %s", key, f["output_file"])
		}
		hit("PUT", base+"/system-config/"+store.String(f["id"]), store.Row{"base_version": f["base_version"], "value": "fixture", "enabled": true}, 200)
	}
	sharedFiles, err := s.sharedCCEFiles(ctx, store.Int(env["id"]), 0)
	if err != nil || sharedFiles.Global["MQS_SERVER_API"] != "fixture" || sharedFiles.Infrastructure["T_ENTRY_POLICY"] != "fixture" || sharedFiles.Global["APM2_ENABLED"] != "" {
		t.Fatalf("shared output files: %v", err)
	}
	row := field(base, "LOG_LEVEL")
	hit("PUT", base+"/system-config/"+store.String(row["id"]), store.Row{"base_version": row["base_version"], "value": "debug", "enabled": true}, 200)
	hit("PUT", "/api/common-render-keys/LOG_LEVEL", store.Row{"base_version": 1, "value": "info"}, 200)
	hit("PUT", "/api/common-render-keys/LOG_LEVEL", store.Row{"base_version": 1, "value": "ignored"}, 409)
	if field(base, "LOG_LEVEL")["value"] != "debug" || field(other, "LOG_LEVEL")["value"] != "info" {
		t.Fatal("local override or shared propagation failed")
	}
	row = field(base, "LOG_LEVEL")
	hit("PUT", base+"/system-config/"+store.String(row["id"]), store.Row{"base_version": row["base_version"], "inherit_common": true}, 200)
	if field(base, "LOG_LEVEL")["value"] != "info" {
		t.Fatal("restore common")
	}
	viewer := workspaceUser(t, s, admin, "render-key-viewer", false)
	if code, _, _ := call(t, s, "PUT", "/api/common-render-keys/LOG_LEVEL", store.Row{"base_version": 2, "value": "warn"}, viewer, true); code != 403 {
		t.Fatal(code)
	}

	r := hit("POST", "/api/resources", store.Row{"name": "cache", "type": "redis", "scope_type": "environment", "scope_id": env["id"], "attributes": store.Row{"host": "cache.example.test", "port": 6379, "password": "isolated-sensitive-fixture"}}, 200)
	hit("POST", base+"/resource-slots", store.Row{"type": "redis", "required": false}, 409)
	request := hit("GET", base+"/resource-request", nil, 200)
	hit("PUT", base+"/resource-request", store.Row{"base_version": request["version"], "entries": []any{}, "selections": store.Row{"redis": r["id"]}}, 200)
	pack, err := configartifact.FromFiles(map[string][]byte{"config_global": []byte("redis.url=${REDIS_URL}\nservice.name=${UNIT_INPUT}\nlevel=${LOG_LEVEL}\n"), "config_secret": []byte("secret.key=${PASSWORD}\n")}, "1.0")
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := s.Box.Encrypt("private-fixture")
	if err != nil {
		t.Fatal(err)
	}
	type projected struct{ shared, unit, options string }
	build := func(name string, mount bool) projected {
		t.Helper()
		svc := store.Row{"id": int64(900), "name": name, "app_id": int64(99), "config_artifact_version_id": int64(100)}
		ns := store.Row{"id": int64(901), "environment_id": env["id"], "tier": "test"}
		cfg := store.Row{"env": []any{store.Row{"key": "UNIT_INPUT", "value": name}, store.Row{"key": "T_ENTRY_POLICY", "value": name, "output_file": "application-iac.properties"}, store.Row{"key": "image.log4j2.mount.enabled", "value": store.String(mount)}, store.Row{"key": "JAVA_OPTS", "value": "-Xmx1g " + cceLogOption}},
			"secret_env": []any{store.Row{"key": "PASSWORD", "ciphertext": cipher}}}
		output, _, _, missing, err := s.projectArtifact(ctx, svc, ns, nil, store.Row{}, cfg, nil, pack)
		if err != nil || len(missing) > 0 {
			t.Fatalf("projection: %v %v", err, missing)
		}
		res := projected{}
		for _, raw := range store.Array(output["files"]) {
			f := store.Object(raw)
			switch f["name"] {
			case sharedCCEPackageName:
				if store.Object(f["origin"])["scope_type"] != "environment" {
					t.Fatal("individual ownership")
				}
				res.shared = store.JSON(f["entries"])
			case name + "-properties":
				res.unit = store.JSON(f["entries"])
			}
		}
		for _, raw := range store.Array(output["env"]) {
			v := store.Object(raw)
			if v["key"] == "JAVA_OPTS" {
				res.options = store.String(v["value"])
			}
		}
		return res
	}
	a, b := build("orders-a", true), build("orders-b", false)
	if a.shared != b.shared || !strings.Contains(a.shared, "application-iac.properties") || !strings.Contains(a.shared, "cache.example.test") || !strings.Contains(a.shared, "LOG_LEVEL=info") ||
		strings.Contains(a.shared, "SERVER_PORT=") || strings.Contains(a.shared, "orders-") || strings.Contains(a.shared, "sensitive-fixture") || strings.Contains(a.shared, "private-fixture") {
		t.Fatal("shared package isolation failed")
	}
	if !strings.Contains(a.unit, "T_ENTRY_POLICY=orders-a") || !strings.Contains(b.unit, "T_ENTRY_POLICY=orders-b") || !strings.Contains(a.unit, "UNIT_INPUT=orders-a") || strings.Contains(b.unit, "orders-a") || !strings.Contains(a.unit, "log4j2-std.xml") || strings.Contains(b.unit, "log4j2-std.xml") ||
		strings.Count(a.options, cceLogOption) != 1 || strings.Contains(b.options, cceLogOption) {
		t.Fatal("unit logging or local override")
	}
	inputs := hit("GET", base+"/template-inputs", nil, 200)
	if !strings.Contains(store.JSON(inputs), "REDIS_URL") || strings.Contains(store.JSON(inputs), "cache.example.test") || strings.Contains(store.JSON(inputs), "sensitive-fixture") {
		t.Fatal("template input index must expose names only")
	}
}
