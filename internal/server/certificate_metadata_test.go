package server

import (
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestCertificateBatchScopesGroupsAndRollsBackTogether(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, r, _ := call(t, s, method, path, body, admin, true)
		if code != want {
			t.Fatalf("%s %s: %d %v", method, path, code, r)
		}
		return r
	}
	env := func(code string) string {
		r := hit("POST", "/api/environments", store.Row{"name": code, "code": code, "tier": "test"}, 200)
		return "/api/environments/" + store.String(r["id"]) + "/certificates"
	}
	first, other := env("cert-batch"), env("cert-other")
	add := func(base, name string) any {
		return hit("POST", base, store.Row{"name": name, "filename": name + ".jks", "content_base64": "Y2VydC10ZXN0"}, 200)["id"]
	}
	a, b, foreign := add(first, "first"), add(first, "second"), add(other, "another")
	item := func(id any, version int) store.Row { return store.Row{"id": id, "metadata_version": version} }
	write := func(items []any, group string, want int) {
		hit("PUT", first+"/batch", store.Row{"items": items, "group": group}, want)
	}
	write([]any{item(a, 1), item(b, 1)}, "入站 TLS", 200)
	write([]any{item(a, 2), item(b, 1)}, "不应提交", 409)
	write([]any{item(a, 2), item(foreign, 1)}, "跨环境", 404)
	write([]any{item(a, 2), item(a, 2)}, "重复", 400)
	for _, raw := range store.Array(hit("GET", first+"?q=TLS", nil, 200)["items"]) {
		r := store.Object(raw)
		if r["config_group"] != "入站 TLS" || store.Int(r["metadata_version"]) != 2 || store.Int(r["version"]) != 1 || r["ciphertext"] != nil {
			t.Fatal("unexpected certificate metadata")
		}
	}
	if store.Int(hit("GET", first+"?q=TLS", nil, 200)["total"]) != 2 {
		t.Fatal("batch group not searchable")
	}
	viewer := workspaceUser(t, s, admin, "cert-group-viewer", false)
	if code, _, _ := call(t, s, "PUT", first+"/batch", store.Row{"items": []any{item(a, 2)}, "group": "no"}, viewer, true); code != 403 {
		t.Fatal(code)
	}
}
