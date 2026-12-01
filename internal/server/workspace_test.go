package server

import (
	"context"
	"net/http"
	"strings"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func workspaceUser(t *testing.T, s *Server, admin *http.Cookie, name string, platform bool) *http.Cookie {
	t.Helper()
	code, r, _ := call(t, s, "POST", "/api/users", store.Row{"username": name, "password": "ReviewTest1234", "enabled": true, "platform_admin": platform}, admin, true)
	if code != 200 {
		t.Fatal(code, r)
	}
	if e := store.Update(context.Background(), s.DB.SQL, "users", store.Int(r["id"]), store.Row{"must_change_password": false}); e != nil {
		t.Fatal(e)
	}
	code, r, c := call(t, s, "POST", "/api/auth/login", store.Row{"username": name, "password": "ReviewTest1234"}, nil, true)
	if code != 200 || c == nil {
		t.Fatal(code, r)
	}
	return c
}
func TestWorkspaceRelationshipFilters(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	env, e := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "TEST", "name": "联调环境", "tier": "test", "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1", env); e != nil {
		t.Fatal(e)
	}
	fixtureEnvironmentRegistry(t, s, c, env)
	if e = store.Update(ctx, s.DB.SQL, "jobs", job, store.Row{"app_name": "orders", "new_tag": "2.3.4", "operator": "tester"}); e != nil {
		t.Fatal(e)
	}
	code, d := submitTest(t, s, svc, job, c)
	if code != 200 {
		t.Fatal(code, d)
	}
	for _, test := range []struct {
		path  string
		total int64
	}{
		{"/api/services?q=orders&environment_id=" + store.String(env), 1}, {"/api/services?q=missing", 0}, {"/api/services?project_id=999", 0},
		{"/api/jobs?status=failed", 0}, {"/api/jobs?status=success&q=2.3.4", 1}, {"/api/jobs?project_id=999", 0}, {"/api/jobs?environment_id=" + store.String(env) + "&q=2.3.4", 1},
		{"/api/deployments?environment_id=" + store.String(env), 1}, {"/api/deployments?environment_id=999", 0}, {"/api/deployments?project_id=999", 0}, {"/api/deployments?app_id=999", 0}, {"/api/deployments?q=missing", 0},
		{"/api/namespaces?project_id=1", 1}, {"/api/namespaces?project_id=999", 0}, {"/api/apps?environment_id=" + store.String(env), 1}, {"/api/apps?environment_id=999", 0},
	} {
		code, body, _ := call(t, s, "GET", test.path, nil, c, false)
		if code != 200 || store.Int(body["total"]) != test.total {
			t.Errorf("%s => %d %v", test.path, code, body)
		}
	}
	code, detail, _ := call(t, s, "GET", "/api/services/"+store.String(svc), nil, c, false)
	if code != 200 || detail["environment_name"] != "联调环境" || detail["app_name"] != "orders" || detail["project_name"] == nil {
		t.Fatal(code, detail)
	}
	code, overview, _ := call(t, s, "GET", "/api/workspace/overview?environment_id="+store.String(env), nil, c, false)
	counts := store.Object(overview["counts"])
	if code != 200 || store.Int(counts["services"]) != 1 || store.Int(counts["apps"]) != 1 || store.Int(counts["active_releases"]) != 1 {
		t.Fatal(code, overview)
	}
	code, contextView, _ := call(t, s, "GET", "/api/workspace/context", nil, c, false)
	if code != 200 || len(store.Array(contextView["services"])) != 1 || strings.Contains(store.JSON(contextView), "test-token") {
		t.Fatal(code, contextView)
	}
	// Resource filtering follows actual bindings, not resource names or IDs typed by users.
	rid, e := store.Insert(ctx, s.DB.SQL, "resources", store.Row{"name": "shared-db", "type": "gauss_db", "scope_type": "platform", "scope_id": 0, "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "INSERT INTO service_resource_bindings(service_id,resource_id,alias,created_at) VALUES($1,$2,'DB',CURRENT_TIMESTAMP)", svc, rid); e != nil {
		t.Fatal(e)
	}
	code, res, _ := call(t, s, "GET", "/api/resources?project_id=1&app_id=1", nil, c, false)
	if code != 200 || store.Int(res["total"]) != 1 {
		t.Fatal(code, res)
	}
	first := store.Object(store.Array(res["items"])[0])
	if len(store.Array(first["bound_services"])) != 1 {
		t.Fatal(first)
	}
	code, res, _ = call(t, s, "GET", "/api/resources?project_id=999", nil, c, false)
	if code != 200 || store.Int(res["total"]) != 0 {
		t.Fatal(code, res)
	}
	// A logged-in user without grants sees neither relationship names nor counts.
	limited := workspaceUser(t, s, c, "unscoped", false)
	code, res, _ = call(t, s, "GET", "/api/workspace/context", nil, limited, false)
	if code != 200 || len(store.Array(res["services"])) != 0 || len(store.Array(res["projects"])) != 0 || len(store.Array(res["apps"])) != 0 {
		t.Fatal(code, res)
	}
	code, res, _ = call(t, s, "GET", "/api/workspace/overview", nil, limited, false)
	if code != 200 || store.Int(store.Object(res["counts"])["services"]) != 0 || len(store.Array(res["jobs"])) != 0 || len(store.Array(res["deployments"])) != 0 {
		t.Fatal(code, res)
	}
}

func TestWorkspaceApprovalInbox(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	if _, e := s.DB.Exec(context.Background(), "UPDATE namespaces SET policy_json=$1", `{"require_approval":true,"min_approvals":2}`); e != nil {
		t.Fatal(e)
	}
	reviewer := workspaceUser(t, s, c, "reviewer", true)
	code, d := submitTest(t, s, svc, job, c)
	if code != 200 {
		t.Fatal(code, d)
	}
	path := "/api/deployments/" + store.String(d["id"])
	code, r, _ := call(t, s, "GET", "/api/deployments?attention=approvals", nil, c, false)
	if code != 200 || store.Int(r["total"]) != 0 {
		t.Fatal("submitter must not see own item as actionable", code, r)
	}
	code, r, _ = call(t, s, "GET", "/api/deployments?attention=approvals", nil, reviewer, false)
	if code != 200 || store.Int(r["total"]) != 1 {
		t.Fatal(code, r)
	}
	item := store.Object(store.Array(r["items"])[0])
	if !store.Bool(item["can_approve"]) || store.Int(item["required_approvals"]) != 2 {
		t.Fatal(item)
	}
	code, r, _ = call(t, s, "POST", path+"/approve", store.Row{"comment": "已核对"}, reviewer, true)
	if code != 200 {
		t.Fatal(code, r)
	}
	code, r, _ = call(t, s, "GET", "/api/deployments?attention=approvals", nil, reviewer, false)
	if code != 200 || store.Int(r["total"]) != 0 {
		t.Fatal("already reviewed item still actionable", code, r)
	}
	code, r, _ = call(t, s, "GET", path, nil, reviewer, false)
	if code != 200 || r["status"] != "pending_approval" || store.Bool(r["can_approve"]) || store.Bool(r["can_reject"]) || store.Int(r["approval_count"]) != 1 {
		t.Fatal(code, r)
	}
	code, r, _ = call(t, s, "POST", path+"/approve", store.Row{}, reviewer, true)
	if code != 409 {
		t.Fatal("duplicate decision must be a business conflict", code, r)
	}
	code, r, _ = call(t, s, "GET", "/api/deployments?attention=reviewed", nil, reviewer, false)
	if code != 200 || store.Int(r["total"]) != 1 {
		t.Fatal(code, r)
	}
	s.Config.General.DeployEnabled = false
	code, r, _ = call(t, s, "GET", "/api/workspace/overview", nil, reviewer, false)
	if code != 200 || store.Int(store.Object(r["counts"])["pending_approvals"]) != 0 {
		t.Fatal(code, r)
	}
}

func TestWorkspaceNamespaceApprovalPolicy(t *testing.T) {
	s, svc, job, admin, _ := deploymentFixture(t, false)
	reviewer := workspaceUser(t, s, admin, "namespace-reviewer", false)
	ctx := context.Background()
	user, err := s.DB.One(ctx, "SELECT id FROM users WHERE username='namespace-reviewer'")
	if err != nil {
		t.Fatal(err)
	}
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	code, body, _ := call(t, s, "POST", "/api/bindings", store.Row{"subject_id": user["id"], "role": "namespace_approver", "scope_type": "namespace", "scope_id": service["namespace_id"]}, admin, true)
	if code != 200 {
		t.Fatal(code, body)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET tier='prod',policy_json=$1 WHERE id=$2", `{"require_approval":true}`, service["namespace_id"]); err != nil {
		t.Fatal(err)
	}
	code, item := submitTest(t, s, svc, job, admin)
	if code != 200 {
		t.Fatal(code, item)
	}
	path := "/api/deployments/" + store.String(item["id"])
	code, body, _ = call(t, s, "GET", path, nil, reviewer, false)
	if code != 200 || store.Bool(body["can_approve"]) || store.Bool(body["can_reject"]) || store.Bool(body["require_admin_approval"]) {
		t.Fatal(code, body)
	}
	for _, action := range []string{"approve", "reject"} {
		code, body, _ = call(t, s, "POST", path+"/"+action, store.Row{"comment": "普通审批员"}, reviewer, true)
		if code != 403 {
			t.Fatal(action, code, body)
		}
	}
	code, body, _ = call(t, s, "POST", "/api/bindings", store.Row{"subject_id": user["id"], "role": "production_approver", "scope_type": "namespace", "scope_id": service["namespace_id"]}, admin, true)
	if code != 200 {
		t.Fatal(code, body)
	}
	code, body, _ = call(t, s, "GET", path, nil, reviewer, false)
	if code != 200 || !store.Bool(body["can_approve"]) || !store.Bool(body["can_reject"]) {
		t.Fatal(code, body)
	}
	code, body, _ = call(t, s, "POST", path+"/reject", store.Row{}, reviewer, true)
	if code != 400 {
		t.Fatal("rejection requires a reason", code, body)
	}
	code, body, _ = call(t, s, "POST", path+"/reject", store.Row{"comment": "目标环境有误"}, reviewer, true)
	if code != 200 {
		t.Fatal(code, body)
	}
	code, body, _ = call(t, s, "GET", "/api/deployments?attention=reviewed", nil, reviewer, false)
	if code != 200 || store.Int(body["total"]) != 1 {
		t.Fatal(code, body)
	}
	code, body, _ = call(t, s, "DELETE", "/api/projects/1/namespaces/"+store.String(service["namespace_id"]), nil, admin, true)
	if code != 409 {
		t.Fatal("assignment must remain while services use it", code, body)
	}
}

func TestNamespaceRegistrationStaysInSelectedEnvironment(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	post := func(path string, body store.Row) store.Row {
		t.Helper()
		status, row, _ := call(t, s, "POST", path, body, admin, true)
		if status != 200 {
			t.Fatalf("%s: %d %v", path, status, row)
		}
		return row
	}
	east := post("/api/environments", store.Row{"code": "east", "name": "East", "tier": "test"})
	west := post("/api/environments", store.Row{"code": "west", "name": "West", "tier": "prod"})
	cluster := post("/api/clusters", store.Row{"name": "cluster", "kubeconfig": "apiVersion: v1\nkind: Config\ncurrent-context: test\ncontexts:\n- name: test\n  context: {cluster: test, user: test}\nclusters:\n- name: test\n  cluster: {server: https://127.0.0.1}\nusers:\n- name: test\n  user: {token: test-token}\n"})
	ns := post("/api/namespaces", store.Row{"name": "east", "tier": "test", "cluster_id": cluster["id"], "environment_id": east["id"], "policy": store.Row{"require_approval": true}})
	path := "/api/namespaces/" + store.String(ns["id"])
	eastPath := path + "?environment_id=" + store.String(east["id"])
	westPath := path + "?environment_id=" + store.String(west["id"])
	body := store.Row{"name": "changed", "tier": "staging", "environment_id": east["id"]}
	for _, check := range []struct {
		method, path string
		body         store.Row
		expected     int
	}{
		{"PUT", westPath, store.Row{"name": "wrong", "tier": "prod", "environment_id": west["id"]}, 404},
		{"DELETE", westPath, nil, 404},
		{"PUT", eastPath, store.Row{"name": "moved", "tier": "prod", "environment_id": west["id"]}, 400},
		{"POST", "/api/environments/" + store.String(west["id"]) + "/namespaces", store.Row{"namespace_id": ns["id"]}, 409},
		{"PUT", eastPath, body, 200},
	} {
		status, result, _ := call(t, s, check.method, check.path, check.body, admin, true)
		if status != check.expected {
			t.Fatalf("%s %s: %d %v", check.method, check.path, status, result)
		}
	}
	status, record, _ := call(t, s, "GET", path, nil, admin, false)
	if status != 200 || record["name"] != "changed" || !store.Bool(store.Object(record["policy"])["require_approval"]) ||
		store.Int(record["environment_id"]) != store.Int(east["id"]) {
		t.Fatal(status, record)
	}
	if status, _, _ = call(t, s, "DELETE", eastPath, nil, admin, true); status != 204 {
		t.Fatal(status)
	}
}

func TestDirectorySearchAndRolePagination(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	list := func(path string) store.Row {
		t.Helper()
		status, result, _ := call(t, s, "GET", path, nil, admin, false)
		if status != 200 {
			t.Fatalf("%s: %d", path, status)
		}
		return result
	}
	for _, path := range []string{"/api/users", "/api/roles", "/api/bindings", "/api/presets"} {
		result := list(path + "?q=no-such-directory-record")
		if store.Int(result["total"]) != 0 || len(store.Array(result["items"])) != 0 {
			t.Fatalf("unfiltered %s", path)
		}
	}
	first := list("/api/roles?limit=1")
	second := list("/api/roles?limit=1&offset=1")
	all := list("/api/roles")
	items := store.Array(all["items"])
	if len(items) < 2 || int(store.Int(first["total"])) != len(items) || first["permission_catalog"] == nil {
		t.Fatal("role count or permission catalog lost")
	}
	for i, result := range []store.Row{first, second} {
		page := store.Array(result["items"])
		if len(page) != 1 || store.Object(page[0])["code"] != store.Object(items[i])["code"] {
			t.Fatalf("unstable role page %d", i)
		}
	}
	if store.Int(list("/api/users?q=ADMIN")["total"]) < 1 || store.Int(list("/api/roles?q=project_viewer")["total"]) != 1 {
		t.Fatal("searchable identities missing")
	}
}

func TestSettingsEditorPublishesCommittedVersion(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	original := s.Config.Build.MaxConcurrent
	newValue := original + 1
	status, _, _ := call(t, s, "PUT", "/api/system/settings", store.Row{"build": store.Row{"max_concurrent": newValue}, "registry": store.Row{"password": "ExampleOnly1234"}}, admin, true)
	if status != 200 {
		t.Fatal(status)
	}
	status, result, _ := call(t, s, "GET", "/api/system/settings", nil, admin, false)
	registry := store.Object(result["registry"])
	if status != 200 || store.Int(store.Object(result["build"])["max_concurrent"]) != int64(newValue) || !store.Bool(registry["password_set"]) || registry["password"] != nil || s.current().Build.MaxConcurrent != newValue || store.Int(result["version"]) != 1 {
		t.Fatal("editor and running settings are inconsistent")
	}
}

func TestEnvironmentStageOrderBeforePagination(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	for _, tier := range []string{"prod", "test", "dev"} {
		status, _, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "dir-" + tier, "name": tier, "tier": tier}, admin, true)
		if status != 200 {
			t.Fatal(status)
		}
	}
	for offset, want := range []string{"dev", "test", "prod"} {
		status, row, _ := call(t, s, "GET", "/api/environments?q=dir-&sort=stage&limit=1&offset="+store.String(offset), nil, admin, false)
		items := store.Array(row["items"])
		if status != 200 || len(items) != 1 || store.Object(items[0])["tier"] != want {
			t.Fatalf("page %d, expected %s", offset, want)
		}
	}
}
