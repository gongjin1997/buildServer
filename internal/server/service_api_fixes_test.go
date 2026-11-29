package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// OLD-SVC-13: the managed-service preview renders only the fields a caller may choose. Internal columns in the
// request (environment binding, pinned template or artifact versions) are ignored, and environment namespaces
// preview units through the environment.
func TestServicePreviewIgnoresInternalFields(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "预览项目", "slug": "preview-proj"}, cookie, true)
	if status != 200 {
		t.Fatal(status, proj)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "preview-app", "repository": "preview-app"}, cookie, true)
	if status != 200 {
		t.Fatal(status, app)
	}
	cluster, err := s.DB.One(ctx, "SELECT id FROM clusters WHERE deleted_at IS NULL LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := store.Insert(ctx, s.DB.SQL, "namespaces", store.Row{"name": "preview-plain", "cluster_id": cluster["id"], "tier": "test", "policy_json": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "预览环境", "code": "preview-env", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	bound, err := store.Insert(ctx, s.DB.SQL, "namespaces", store.Row{"name": "preview-bound", "cluster_id": cluster["id"], "environment_id": env["id"], "tier": "test", "policy_json": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range []int64{plain, bound} {
		if _, err = s.DB.Exec(ctx, "INSERT INTO project_namespaces(project_id,namespace_id,created_at) VALUES($1,$2,$3)", proj["id"], ns, now()); err != nil {
			t.Fatal(err)
		}
	}
	// Services outside environments render with the namespace's saved deployment profile.
	nsPath := fmt.Sprintf("/api/namespaces/%d/profile", plain)
	status, profile, _ := call(t, s, "GET", nsPath, nil, cookie, false)
	if status != 200 {
		t.Fatal(status, profile)
	}
	if status, saved, _ := call(t, s, "PUT", nsPath, store.Row{"profile": profile["profile"], "base_version": 0}, cookie, true); status != 200 {
		t.Fatal(status, saved)
	}
	body := store.Row{"name": "preview-svc", "project_id": proj["id"], "app_id": app["id"], "namespace_id": plain, "spec": store.Row{"mode": "managed"},
		"environment_bound": true, "environment_id": env["id"], "workload_template_version_id": 987654, "config_artifact_version_id": 987654}
	status, preview, _ := call(t, s, "POST", "/api/services/preview", body, cookie, true)
	if status != 200 || len(store.Array(preview["objects"])) == 0 {
		t.Fatalf("injected internal fields must be ignored: %d %v", status, preview)
	}
	if !strings.Contains(store.JSON(preview["objects"]), "preview-svc") {
		t.Fatalf("preview renders the requested service: %v", preview)
	}
	body["namespace_id"] = bound
	if status, conflictBody, _ := call(t, s, "POST", "/api/services/preview", body, cookie, true); status != 409 {
		t.Fatalf("environment namespaces preview units through the environment: %d %v", status, conflictBody)
	}
	body["namespace_id"], body["name"] = plain, "Bad_Name"
	if status, invalidBody, _ := call(t, s, "POST", "/api/services/preview", body, cookie, true); status != 400 {
		t.Fatalf("service names are validated: %d %v", status, invalidBody)
	}
}

// OLD-SVC-17: the template list comes from the versioned workload templates, not a hard-coded "Web 服务 v1".
func TestServiceTemplatesListPublishedWorkloadTemplates(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, body, _ := call(t, s, "GET", "/api/services/templates", nil, cookie, false)
	if status != 200 {
		t.Fatal(status, body)
	}
	items := store.Array(body["items"])
	published, err := s.DB.One(context.Background(), "SELECT COUNT(*) AS n FROM workload_templates WHERE environment_id IS NULL AND version>0")
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(items)) != store.Int(published["n"]) || len(items) == 0 {
		t.Fatalf("templates follow the published platform templates: %d items, %v published", len(items), published["n"])
	}
	for _, raw := range items {
		item := store.Object(raw)
		if item["code"] == "web" || store.Int(item["version"]) <= 0 || store.String(item["name"]) == "" {
			t.Fatalf("unexpected template entry: %s", fmt.Sprint(item))
		}
	}
}
