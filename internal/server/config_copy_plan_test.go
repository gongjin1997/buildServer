package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestConfigCopyRequiresCurrentScopedPreview(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	api := func(path string, body store.Row) store.Row {
		t.Helper()
		code, r, _ := call(t, s, "POST", path, body, cookie, true)
		if code != 200 {
			t.Fatalf("%s: %d %v", path, code, r)
		}
		return r
	}
	src := api("/api/environments", store.Row{"name": "复制来源", "code": "copy-source", "tier": "dev"})
	dst := api("/api/environments", store.Row{"name": "复制目标", "code": "copy-target", "tier": "test"})
	other := api("/api/environments", store.Row{"name": "另一目标", "code": "copy-other", "tier": "test"})
	field := api("/api/environments/"+store.String(src["id"])+"/system-config", store.Row{
		"key": "COPY_PREVIEW_VALUE", "kind": "env", "value": "reviewed", "enabled": true,
	})
	base := "/api/environments/" + store.String(dst["id"]) + "/config-copy"
	body := store.Row{"source_environment_id": src["id"], "view": "global", "mode": "overwrite", "keys": []string{"COPY_PREVIEW_VALUE"}}
	preview := api(base+"/preview", body)
	if store.String(preview["preview_token"]) == "" {
		t.Fatal("preview must return a signed token")
	}
	secondUser := workspaceUser(t, s, cookie, "copy-reviewer", true)
	assertRejected := func(path string, change store.Row, actor *http.Cookie, want string) {
		t.Helper()
		request := store.Clone(body)
		request["preview_token"] = preview["preview_token"]
		for k, v := range change {
			request[k] = v
		}
		code, result, _ := call(t, s, "POST", path, request, actor, true)
		if code != 409 || result["code"] != want {
			t.Fatalf("unconfirmed copy must fail: %d %v", code, result)
		}
		row, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_catalog WHERE environment_id IN ($1,$2) AND key_name='COPY_PREVIEW_VALUE'", dst["id"], other["id"])
		if err != nil || store.Int(row["n"]) != 0 {
			t.Fatalf("rejected copy must not write any target: %v %v", row, err)
		}
	}
	assertRejected(base, store.Row{"preview_token": ""}, cookie, "CONFIG_COPY_PREVIEW_REQUIRED")
	assertRejected(base, store.Row{"preview_token": "invalid"}, cookie, "CONFIG_COPY_PLAN_CHANGED")
	assertRejected(base, store.Row{"mode": "missing_only"}, cookie, "CONFIG_COPY_PLAN_CHANGED")
	assertRejected(base, nil, secondUser, "CONFIG_COPY_PLAN_CHANGED")
	assertRejected("/api/environments/"+store.String(other["id"])+"/config-copy", nil, cookie, "CONFIG_COPY_PLAN_CHANGED")
	if _, err := s.DB.Exec(ctx, "UPDATE environment_catalog SET value_text='changed',version=version+1 WHERE id=$1", field["id"]); err != nil {
		t.Fatal(err)
	}
	assertRejected(base, nil, cookie, "CONFIG_COPY_PLAN_CHANGED")
	preview = api(base+"/preview", body)
	// A target edit after preview is also a conflict, even when no source row changes.
	targetField := api("/api/environments/"+store.String(dst["id"])+"/system-config", store.Row{
		"key": "COPY_PREVIEW_VALUE", "kind": "env", "value": "target-edit", "enabled": true,
	})
	body["preview_token"] = preview["preview_token"]
	code, result, _ := call(t, s, "POST", base, body, cookie, true)
	if code != 409 || result["code"] != "CONFIG_COPY_PLAN_CHANGED" {
		t.Fatalf("target edits must invalidate preview: %d %v", code, result)
	}
	row, err := s.DB.One(ctx, "SELECT value_text FROM environment_catalog WHERE id=$1", targetField["id"])
	if err != nil || row["value_text"] != "target-edit" {
		t.Fatalf("stale copy overwrote target: %v %v", row, err)
	}
	preview = api(base+"/preview", body)
	body["preview_token"] = preview["preview_token"]
	if result := api(base, body); store.Int(result["applied"]) != 1 {
		t.Fatalf("fresh preview must apply: %v", result)
	}
	row, err = s.DB.One(ctx, "SELECT value_text FROM environment_catalog WHERE id=$1", targetField["id"])
	if err != nil || row["value_text"] != "changed" {
		t.Fatalf("confirmed copy not saved: %v %v", row, err)
	}
	if result := api(base, body); store.Int(result["applied"]) != 1 {
		t.Fatalf("retry must return original receipt: %v", result)
	}
	row, err = s.DB.One(ctx, "SELECT COUNT(*) AS n FROM audit_logs WHERE action='environment.config.copy' AND target=$1", store.String(dst["id"]))
	if err != nil || store.Int(row["n"]) != 1 {
		t.Fatalf("confirmed retry must not duplicate the audit: %v %v", row, err)
	}
}

func TestConfigCopyProtectsEmptyLocksAndSensitiveRequestParameters(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	create := func(code, tier string) int64 {
		t.Helper()
		status, row, _ := call(t, s, "POST", "/api/environments", store.Row{"name": code, "code": code, "tier": tier}, cookie, true)
		if status != 200 {
			t.Fatal(status, row)
		}
		return store.Int(row["id"])
	}
	src, dst := create("copy-prod", "prod"), create("copy-dev", "dev")
	insert := func(env int64, key, category string, secret, locked bool, value any) int64 {
		t.Helper()
		row := store.Row{"environment_id": env, "key_name": key, "category": category, "level": "global", "app_id": 0,
			"definition": store.JSON(store.Row{"secret": secret, "kind": "env"}), "locked": locked, "enabled": true, "value_text": value}
		if secret && value != nil {
			cipher, err := s.Box.Encrypt(store.String(value))
			if err != nil {
				t.Fatal(err)
			}
			row["ciphertext"], row["value_text"] = cipher, nil
		}
		id, err := store.Insert(ctx, s.DB.SQL, "environment_catalog", row)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	insert(src, "EMPTY_LOCK", "runtime", false, false, "must-not-copy")
	lockedID := insert(dst, "EMPTY_LOCK", "runtime", false, true, nil)
	insert(src, "COPY_SENSITIVE_REQUEST", "request", true, false, "prod-secret-test")
	insert(src, "COPY_TYPE_MISMATCH", "runtime", false, false, "ordinary")
	insert(dst, "COPY_TYPE_MISMATCH", "runtime", true, false, "keep-secret-test")
	for _, view := range []string{"global", "request"} {
		body := store.Row{"source_environment_id": src, "view": view, "mode": "overwrite"}
		path := "/api/environments/" + store.String(dst) + "/config-copy"
		status, preview, _ := call(t, s, "POST", path+"/preview", body, cookie, true)
		if status != 200 {
			t.Fatal(status, preview)
		}
		found := 0
		for _, raw := range store.Array(preview["items"]) {
			item := store.Object(raw)
			if item["key"] == "EMPTY_LOCK" || item["key"] == "COPY_SENSITIVE_REQUEST" || item["key"] == "COPY_TYPE_MISMATCH" {
				found++
				if item["action"] != "skip" {
					t.Fatalf("protected key must be skipped: %v", item)
				}
			}
		}
		if found == 0 || strings.Contains(store.JSON(preview), "prod-secret-test") || strings.Contains(store.JSON(preview), "keep-secret-test") {
			t.Fatal("missing protection or leaked secret in preview")
		}
		body["keys"] = []string{"EMPTY_LOCK", "COPY_SENSITIVE_REQUEST", "COPY_TYPE_MISMATCH"}
		body["preview_token"] = preview["preview_token"]
		status, result, _ := call(t, s, "POST", path, body, cookie, true)
		if status != 200 || store.Int(result["applied"]) != 0 {
			t.Fatalf("protected keys must not be copied: %d %v", status, result)
		}
	}
	row, err := s.DB.One(ctx, "SELECT value_text,locked FROM environment_catalog WHERE id=$1", lockedID)
	if err != nil || row["value_text"] != nil || !store.Bool(row["locked"]) {
		t.Fatalf("empty lock changed: %v %v", row, err)
	}
	row, err = s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_catalog WHERE environment_id=$1 AND key_name='COPY_SENSITIVE_REQUEST'", dst)
	if err != nil || store.Int(row["n"]) != 0 {
		t.Fatalf("sensitive request copied down: %v %v", row, err)
	}
}
