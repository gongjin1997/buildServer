package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestWorkspaceSearchRanksVisibleMatches(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	user := workspaceUser(t, s, admin, "search-ranked", false)
	status, me, _ := call(t, s, "GET", "/api/auth/me", nil, user, false)
	if status != 200 {
		t.Fatal(status, me)
	}
	grant := func(id int64) {
		t.Helper()
		status, body, _ := call(t, s, "POST", "/api/bindings", store.Row{"subject_id": me["id"], "role": "project_viewer", "scope_type": "project", "scope_id": id}, admin, true)
		if status != 200 {
			t.Fatal(status, body)
		}
	}
	insert := func(name, slug string, visible, deleted bool) int64 {
		t.Helper()
		row := store.Row{"name": name, "slug": slug, "created_at": now(), "updated_at": now()}
		id, err := store.Insert(context.Background(), s.DB.SQL, "projects", row)
		if err != nil {
			t.Fatal(err)
		}
		if visible {
			grant(id)
		}
		if deleted {
			if err := store.Update(t.Context(), s.DB.SQL, "projects", id, store.Row{"deleted_at": now()}); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	for i := range 6 {
		insert(fmt.Sprintf("订单-0%d", i), fmt.Sprintf("hidden-%d", i), false, false)
	}
	exact := insert("订单", "warehouse_main", true, false)
	first := insert("订单-A", "visible-a", true, false)
	second := insert("订单-b", "visible-b", true, false)
	third := insert("订单-c", "visible-c", true, false)
	contained := insert("归档订单", "visible-contained", true, false)
	insert("订单-000", "deleted", true, true)

	assertIDs := func(c *http.Cookie, query string, want ...int64) {
		t.Helper()
		items := workspaceSearchItems(t, s, c, query)
		got := []int64{}
		for _, item := range items {
			if item["kind"] == "project" {
				got = append(got, store.Int(item["id"]))
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("query %q returned %v, want %v", query, got, want)
		}
	}
	assertIDs(user, "　订单 ", exact, first, second, third, contained)
	fourth := insert("订单-d", "visible-d", true, false)
	assertIDs(user, "订单", exact, first, second, third, fourth)
	assertIDs(user, "WAREHOUSE_MAIN", exact)
	assertIDs(user, "house_MA", exact)
	assertIDs(user, fmt.Sprintf("%07d", exact), exact)
	assertIDs(user, "%")
	assertIDs(user, "_", exact)
	assertIDs(user, "warehouse!_main")
	assertIDs(user, "warehouse_main ", exact)
	if code, _, _ := call(t, s, "GET", "/api/workspace/search?q=订单", nil, nil, false); code != 401 {
		t.Fatalf("anonymous search returned HTTP %d", code)
	}
	code, body, _ := call(t, s, "GET", "/api/workspace/search?q=%20%20", nil, user, false)
	if code != 200 || store.JSON(body["items"]) != "[]" {
		t.Fatalf("empty query response: %d %v", code, body)
	}
}

func TestWorkspaceSearchUsesDetailPermissionsAndSafeContext(t *testing.T) {
	s, svc, _, admin, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	rename := func(table string, id any, fields store.Row) {
		t.Helper()
		if err := store.Update(ctx, s.DB.SQL, table, store.Int(id), fields); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(table string, row store.Row) int64 {
		t.Helper()
		row["created_at"], row["updated_at"] = now(), now()
		id, err := store.Insert(ctx, s.DB.SQL, table, row)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	rename("projects", service["project_id"], store.Row{"name": "检索项目", "slug": "search-project"})
	rename("apps", service["app_id"], store.Row{"name": "检索应用", "data": `{"repository":"hidden-registry-entry","full_template":"private-template-phrase"}`})
	rename("services", svc, store.Row{"name": "检索服务"})
	env := insert("environments", store.Row{"name": "检索环境", "code": "QA-SEARCH", "tier": "test", "description": "private-description-phrase"})
	rename("namespaces", service["namespace_id"], store.Row{"environment_id": env})
	secondNamespace := insert("namespaces", store.Row{"name": "orders-second", "cluster_id": service["cluster_id"], "tier": "test", "environment_id": env, "policy_json": "{}"})
	secondService := insert("services", store.Row{"name": "检索服务", "project_id": service["project_id"], "app_id": service["app_id"], "namespace_id": secondNamespace})
	deletedService := insert("services", store.Row{"name": "检索已删服务", "project_id": service["project_id"], "app_id": service["app_id"], "namespace_id": secondNamespace, "deleted_at": now()})
	deletedEnvironment := insert("environments", store.Row{"name": "检索已删环境", "code": "contains-deleted", "tier": "test", "deleted_at": now()})

	grant := func(c *http.Cookie, role, scope string, id any) {
		t.Helper()
		code, me, _ := call(t, s, "GET", "/api/auth/me", nil, c, false)
		if code != 200 {
			t.Fatal(code, me)
		}
		code, result, _ := call(t, s, "POST", "/api/bindings", store.Row{"subject_id": me["id"], "role": role, "scope_type": scope, "scope_id": id}, admin, true)
		if code != 200 {
			t.Fatal(code, result)
		}
	}
	projectUser := workspaceUser(t, s, admin, "search-project-only", false)
	grant(projectUser, "project_viewer", "project", service["project_id"])
	namespaceUser := workspaceUser(t, s, admin, "search-ns-only", false)
	grant(namespaceUser, "namespace_viewer", "namespace", service["namespace_id"])
	unscoped := workspaceUser(t, s, admin, "search-unscoped", false)

	collect := func(c *http.Cookie, want ...string) []store.Row {
		t.Helper()
		items := workspaceSearchItems(t, s, c, "检索")
		kinds := []string{}
		for _, item := range items {
			kinds = append(kinds, store.String(item["kind"]))
		}
		if !slices.Equal(kinds, want) {
			t.Fatalf("got %v, want %v", items, want)
		}
		return items
	}
	p := collect(projectUser, "project", "app", "service", "service")
	if p[0]["code"] != "search-project" || p[1]["project_name"] != "检索项目" || store.Int(p[2]["id"]) != svc || store.Int(p[3]["id"]) != secondService || p[2]["namespace_name"] == p[3]["namespace_name"] {
		t.Fatalf("unexpected product or service context: %v", p)
	}
	n := collect(namespaceUser, "environment", "service")
	if n[0]["code"] != "QA-SEARCH" || n[1]["environment_name"] != "检索环境" || n[1]["project_name"] != "检索项目" || store.Int(n[1]["environment_id"]) != env {
		t.Fatalf("unexpected environment context: %v", n)
	}
	grant(namespaceUser, "namespace_viewer", "namespace", secondNamespace)
	collect(namespaceUser, "environment", "service", "service")
	collect(unscoped)
	collect(admin, "project", "app", "environment", "service", "service")

	for _, query := range []string{"private-template-phrase", "hidden-registry-entry", "private-description-phrase", "contains-deleted"} {
		if items := workspaceSearchItems(t, s, admin, query); len(items) != 0 {
			t.Errorf("query %q returned %v", query, items)
		}
	}
	for kind, id := range map[string]int64{"service": deletedService, "environment": deletedEnvironment} {
		for _, item := range workspaceSearchItems(t, s, admin, store.String(id)) {
			if item["kind"] == kind && store.Int(item["id"]) == id {
				t.Errorf("returned deleted %s %d", kind, id)
			}
		}
	}
}

func workspaceSearchItems(t *testing.T, s *Server, c *http.Cookie, query string) []store.Row {
	t.Helper()
	status, body, _ := call(t, s, "GET", "/api/workspace/search?q="+url.QueryEscape(query), nil, c, false)
	if status != 200 {
		t.Fatalf("search %q returned HTTP %d: %v", query, status, body)
	}
	return rowsFromArray(store.Array(body["items"]))
}
