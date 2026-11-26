package server

import (
	"fmt"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func TestPresetUpgradePreviewKeepsEnvironmentOverrides(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	req := func(method, path string, m store.Row, status int) store.Row {
		t.Helper()
		code, r, _ := call(t, s, method, path, m, admin, true)
		if code != status {
			t.Fatalf("%s %s: %d %v", method, path, code, r)
		}
		return r
	}
	entries := func(a, b string) []any {
		return []any{store.Row{"key": "A", "value": a}, store.Row{"key": "B", "value": b}}
	}
	sets := func(values []any) []any {
		return []any{store.Row{"kind": "env", "level": "default", "name": "base", "entries": values}}
	}
	pre := req("POST", "/api/presets", store.Row{"name": "平台预置", "default_config_sets": sets(entries("1", "1"))}, 200)
	env := req("POST", "/api/environments", store.Row{"name": "测试", "code": "testenv", "tier": "test", "preset_id": pre["id"], "preset_version": 1}, 200)
	ep := fmt.Sprintf("/api/environments/%v/apply-preset", env["id"])
	r := store.Object(store.Array(req("GET", fmt.Sprintf("/api/config-sets?environment_id=%v", env["id"]), nil, 200)["items"])[0])
	req("PUT", fmt.Sprintf("/api/config-sets/%v", r["id"]), store.Row{"base_version": r["version"], "level": "default", "entries": entries("1", "local")}, 200)
	req("PUT", fmt.Sprintf("/api/presets/%v", pre["id"]), store.Row{"name": "平台预置", "base_version": 1, "default_config_sets": sets(append(entries("2", "2"), store.Row{"key": "C", "value": "new"}))}, 200)
	body := store.Row{"preset_id": pre["id"], "preset_version": 2}
	diff := req("POST", ep+"/preview", body, 200)
	if len(store.Array(diff["changes"])) != 3 {
		t.Fatal(diff)
	}
	body["checksum"] = "stale"
	req("POST", ep, body, 409)
	body["checksum"] = diff["checksum"]
	req("POST", ep, body, 200)
	r = req("GET", fmt.Sprintf("/api/config-sets/%v", r["id"]), nil, 200)
	values := entriesByKey(store.Array(r["entries"]))
	if values["A"]["value"] != "2" || values["B"]["value"] != "local" || values["C"]["value"] != "new" {
		t.Fatal(values)
	}
}
