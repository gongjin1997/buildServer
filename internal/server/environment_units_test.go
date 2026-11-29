package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// createEnvironmentUnit creates a deployment unit through the environment's single creation path
// (preview, then submit with the preview token) and optionally replaces its workload spec.
func createEnvironmentUnit(t *testing.T, s *Server, cookie *http.Cookie, envID any, body, spec store.Row) int64 {
	t.Helper()
	base := fmt.Sprintf("/api/environments/%v", envID)
	status, preview, _ := call(t, s, "POST", base+"/app-bindings/preview", body, cookie, true)
	if status != 200 {
		t.Fatalf("unit preview: %d %v", status, preview)
	}
	submit := store.Clone(body)
	submit["preview_token"] = preview["preview_token"]
	r := httptest.NewRequest("POST", base+"/app-bindings", bytes.NewBufferString(store.JSON(submit)))
	r.AddCookie(cookie)
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Header.Set("Idempotency-Key", fmt.Sprintf("unit-%v-%v", envID, body["name"]))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var unit store.Row
	_ = json.Unmarshal(w.Body.Bytes(), &unit)
	if w.Code != 200 || store.Int(unit["id"]) == 0 {
		t.Fatalf("unit create: %d %v", w.Code, unit)
	}
	id := store.Int(unit["id"])
	if spec != nil {
		normalized, err := delivery.NormalizeSpec(spec)
		if err != nil {
			t.Fatal(err)
		}
		svc, err := s.service(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Update(context.Background(), s.DB.SQL, "service_revisions", store.Int(svc["current_revision_id"]), store.Row{"spec_json": store.JSON(normalized)}); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// Every workload in an environment's namespace is one of that environment's units, whichever path created it.
func TestManagedServicesInEnvironmentsUseTheUnitPath(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "单元统一", "code": "unit-path", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "单元项目", "slug": "unit-proj"}, cookie, true)
	if status != 200 {
		t.Fatal(status, proj)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "unit-app", "repository": "unit-app"}, cookie, true)
	if status != 200 {
		t.Fatal(status, app)
	}
	cluster, err := s.DB.One(ctx, "SELECT id FROM clusters WHERE deleted_at IS NULL LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	nsID, err := store.Insert(ctx, s.DB.SQL, "namespaces", store.Row{"name": "unit-ns", "cluster_id": cluster["id"], "environment_id": env["id"], "tier": "test", "policy_json": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO project_namespaces(project_id,namespace_id,created_at) VALUES($1,$2,$3)", proj["id"], nsID, now()); err != nil {
		t.Fatal(err)
	}
	status, body, _ := call(t, s, "POST", "/api/services", store.Row{"name": "unit-svc", "project_id": proj["id"], "app_id": app["id"], "namespace_id": nsID, "spec": store.Row{"mode": "managed"}}, cookie, true)
	if status != 409 {
		t.Fatalf("managed workloads in an environment are created as units of that environment: %d %v", status, body)
	}
	overview, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM services WHERE namespace_id=$1", nsID)
	if err != nil || store.Int(overview["n"]) != 0 {
		t.Fatalf("no service row may be left behind: %v %v", overview, err)
	}
	status, summary, _ := call(t, s, "GET", fmt.Sprintf("/api/environments/%d/overview", store.Int(env["id"])), nil, cookie, false)
	if status != 200 || store.Int(store.Object(summary["units"])["total"]) != 0 || len(store.Array(summary["namespaces"])) != 1 {
		t.Fatalf("overview summarizes the environment: %d %v", status, summary)
	}
}
