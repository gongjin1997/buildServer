package server

import (
	"database/sql"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestOverviewSeparatesNamespaceMembershipFromDefaultChecks(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body store.Row) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, admin, true)
		if status != 200 {
			t.Fatalf("%s %s: %d %v", method, path, status, out)
		}
		return out
	}
	cluster, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": "multi-namespace", "server": "https://unused.invalid", "tiers": `["test"]`,
		"auth_type": "sa_token", "credential_encrypted": "unused", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	env := hit("POST", "/api/environments", store.Row{"name": "多命名空间", "code": "multi-ns", "tier": "test", "selections": store.Row{"cluster": cluster}})["id"]
	base := "/api/environments/" + store.String(env)
	add := func(name string) any {
		return hit("POST", "/api/namespaces", store.Row{"cluster_id": cluster, "environment_id": env, "name": name})["id"]
	}
	a, b := add("apps"), add("workers")
	items := func(r store.Row, field string) map[string]store.Row {
		out := map[string]store.Row{}
		for _, v := range store.Array(r[field]) {
			row := store.Object(v)
			out[store.String(row["key"])] = row
		}
		return out
	}
	overview := func() map[string]store.Row { return items(hit("GET", base+"/overview", nil), "readiness") }
	state := hit("GET", base+"/resource-request", nil)
	if def := items(state, "items")["namespace"]; def["status"] != "missing" || def["label"] != "默认检测命名空间" {
		t.Fatal("multiple memberships must not select an arbitrary default", def)
	}
	rows := overview()
	slotReadiness := items(hit("GET", base+"/resource-slots", nil), "items")
	if store.Digest(slotReadiness["namespace"]["readiness"]) != store.Digest(rows["namespace"]) {
		t.Fatal("铺底清单必须沿用环境关联数量")
	}
	if ns := rows["namespace"]; ns["status"] != "configured" || ns["default_target"] != nil || store.Int(ns["namespace_count"]) != 2 {
		t.Fatal("both associations must count without a default", ns)
	}
	prepare := func(id any) {
		t.Helper()
		if _, err := s.DB.Exec(ctx, "INSERT INTO environment_profiles(namespace_id,profile,updated_at) VALUES($1,$2,$3)", id, `{"image_pull_secret":"pull"}`, now()); err != nil {
			t.Fatal(err)
		}
		_, err := store.Insert(ctx, s.DB.SQL, "environment_preparations", store.Row{"environment_id": env, "namespace_id": id, "cluster_id": cluster,
			"namespace_name": "ns", "cluster_server": "https://unused.invalid", "secret_name": "pull", "secret_mode": "reference",
			"request_key": "ns-test-" + store.String(id), "request_hash": "test", "status": "success", "created_by": 1, "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Like the reference platform, the platform no longer presets an image pull secret item.
	if pull, preset := overview()["image_secret"]; preset {
		t.Fatal("平台默认不应预置镜像拉取 Secret", pull)
	}
	// An environment can still declare it; its readiness counts preparation receipts per namespace.
	if _, err := s.DB.Exec(ctx, `UPDATE environments SET required_resources='[{"type":"image_secret"}]' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Tx(ctx, func(tx *sql.Tx) error { return seedResourceSlots(ctx, tx, store.Int(env)) }); err != nil {
		t.Fatal(err)
	}
	prepare(a)
	slotReadiness = items(hit("GET", base+"/resource-slots", nil), "items")
	if store.Digest(slotReadiness["image_secret"]["readiness"]) != store.Digest(overview()["image_secret"]) {
		t.Fatal("铺底清单必须展示实际凭据覆盖")
	}
	if pull := overview()["image_secret"]; store.Int(pull["prepared_namespace_count"]) != 1 || pull["status"] != "missing" {
		t.Fatal("a receipt in one namespace must not cover the other", pull)
	}
	hit("PUT", base+"/resource-request", store.Row{"base_version": state["version"], "entries": []any{}, "selections": store.Row{"cluster": cluster, "namespace": a}})
	if ns := overview()["namespace"]; ns["default_target"] != "apps" || store.Int(ns["namespace_count"]) != 2 {
		t.Fatal("choosing a default must keep both memberships", ns)
	}
	prepare(b)
	if pull := overview()["image_secret"]; store.Int(pull["prepared_namespace_count"]) != 2 || pull["status"] != "configured" || pull["check_status"] == "success" {
		t.Fatal("both effective receipts should be visible without claiming a connectivity test", pull)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE environment_profiles SET profile='{}' WHERE namespace_id=$1", a); err != nil {
		t.Fatal(err)
	}
	if pull := overview()["image_secret"]; store.Int(pull["prepared_namespace_count"]) != 1 || pull["status"] != "missing" {
		t.Fatal("superseded profile references must not count", pull)
	}
}
