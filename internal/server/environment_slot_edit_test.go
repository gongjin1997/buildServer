package server

import (
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestEnvironmentBaselineItemLifecycle(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, admin, true)
		if status != want {
			t.Fatalf("%s %s: want %d got %d: %v", method, path, want, status, out)
		}
		return out
	}
	env := hit("POST", "/api/environments", store.Row{"code": "floor", "name": "铺底", "tier": "test"}, 200)["id"]
	other := hit("POST", "/api/environments", store.Row{"code": "other", "name": "另一个环境", "tier": "test"}, 200)["id"]
	base := "/api/environments/" + store.String(env)
	path := base + "/resource-slots"
	slots := func() map[string]store.Row {
		out := map[string]store.Row{}
		for _, raw := range store.Array(hit("GET", path, nil, 200)["items"]) {
			r := store.Object(raw)
			out[store.String(r["key"])] = r
		}
		return out
	}
	builtins := slots()
	// Like the reference platform, the platform presets no image pull secret item; Kafka and Nginx are not part of the
	// deployment configuration (2026-12-04).
	if len(builtins) != 12 || builtins["image_secret"] != nil || builtins["nginx"] != nil || builtins["kafka"] != nil || builtins["redis"]["required"] != false ||
		store.Object(builtins["redis"]["readiness"])["status"] != "optional" || builtins["cluster"]["source"] != "平台预置" {
		t.Fatal(builtins)
	}
	if code, _, _ := call(t, s, "POST", path, store.Row{"type": "nginx", "required": false}, admin, true); code != 400 {
		t.Fatalf("a retired type must not be added as a resource item: %d", code)
	}
	hit("DELETE", path+"/"+store.String(builtins["cluster"]["id"]), nil, 409)
	viewer := workspaceUser(t, s, admin, "baseline-viewer", false)
	if code, _, _ := call(t, s, "POST", path, store.Row{"type": "redis", "required": true}, viewer, true); code != 403 {
		t.Fatalf("unprivileged add: %d", code)
	}
	hit("POST", path, store.Row{"type": "bad", "required": false}, 400)
	hit("POST", path, store.Row{"type": "endpoint", "name": "bad/name", "required": false}, 400)
	hit("POST", path, store.Row{"type": "swr", "required": true}, 409)
	item := store.Row{"type": "endpoint", "name": "orders", "required": true}
	statuses := make(chan int, 2)
	for range 2 {
		go func() {
			code, _, _ := call(t, s, "POST", path, item, admin, true)
			statuses <- code
		}()
	}
	for range 2 {
		if code := <-statuses; code != 200 {
			t.Fatalf("concurrent add: %d", code)
		}
	}
	hit("POST", path, store.Row{"type": "endpoint", "name": "orders", "required": false}, 409)
	hit("POST", path, store.Row{"type": "redis", "name": "cache", "required": false}, 200)
	rows := slots()
	k := "endpoint/orders"
	if len(rows) != 14 || rows[k]["source"] != "环境自定义" || store.Object(rows[k]["readiness"])["status"] != "missing" || store.Object(rows["redis/cache"]["readiness"])["status"] != "optional" {
		t.Fatal(rows)
	}
	hit("DELETE", "/api/environments/"+store.String(other)+"/resource-slots/"+store.String(rows[k]["id"]), nil, 404)
	resource := hit("POST", "/api/resources", store.Row{"name": "orders", "type": "endpoint", "scope_type": "environment", "scope_id": env, "attributes": store.Row{"name": "API", "url": "https://example.test"}}, 200)
	req := hit("GET", base+"/resource-request", nil, 200)
	hit("PUT", base+"/resource-request", store.Row{"base_version": req["version"], "entries": []any{}, "selections": store.Row{k: resource["id"]}}, 200)
	// Mark an existing reference unavailable and save an unrelated INIT parameter.
	if _, err := s.DB.Exec(t.Context(), "UPDATE resources SET deleted_at=CURRENT_TIMESTAMP WHERE id=$1", resource["id"]); err != nil {
		t.Fatal(err)
	}
	req = hit("GET", base+"/resource-request", nil, 200)
	next := store.Row{"base_version": req["version"], "entries": []any{store.Row{"key": "INIT_ZONE", "value": "zone"}}, "selections": req["selections"]}
	hit("PUT", base+"/resource-request", next, 200)
	if _, err := s.DB.Exec(t.Context(), "UPDATE resources SET deleted_at=NULL WHERE id=$1", resource["id"]); err != nil {
		t.Fatal(err)
	}
	hit("POST", path, store.Row{"type": "obs", "name": "files", "required": false}, 200)
	rows = slots()
	if rows[k]["status"] != "linked" || rows["redis/cache"]["source"] != "环境自定义" || rows["obs/files"]["source"] != "环境自定义" {
		t.Fatal(rows)
	}
	hit("DELETE", path+"/"+store.String(rows[k]["id"]), nil, 200)
	if slots()[k] != nil {
		t.Fatal("removed requirement survived", slots()[k])
	}
	if code, _, _ := call(t, s, "DELETE", path+"/"+store.String(rows["redis/cache"]["id"]), nil, viewer, true); code != 403 {
		t.Fatalf("unprivileged removal: %d", code)
	}
	hit("DELETE", path+"/"+store.String(rows["redis/cache"]["id"]), nil, 200)
	if slots()["redis/cache"] != nil {
		t.Fatal("removed item survived")
	}
	hit("GET", "/api/resources/"+store.String(resource["id"]), nil, 200)
}
