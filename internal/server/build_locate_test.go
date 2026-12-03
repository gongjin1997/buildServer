package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// When the environment's default organization has no image of the app, the build page's version catalog looks in
// the other organizations granted on the same connection and selects the one with the newest version; with no image
// anywhere it stays on the default. An organization chosen on the page is never second-guessed.
func TestBuildVersionsLocateTheOrganizationHoldingTheImage(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	var mu sync.Mutex
	repos := map[string][]string{}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/tags/list") {
			repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v2/"), "/tags/list")
			mu.Lock()
			tags, ok := repos[repo]
			mu.Unlock()
			if !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"errors":[{"code":"NAME_UNKNOWN","message":"repository name not known to registry"}]}`))
				return
			}
			write(w, 200, store.Row{"name": repo, "tags": tags})
			return
		}
		http.NotFound(w, r)
	}))
	defer peer.Close()
	hit := func(method, path string, body any) store.Row {
		t.Helper()
		code, result, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatal(method, path, code, result)
		}
		return result
	}
	host := registryHost(peer.URL)
	reg := hit("POST", "/api/registries", store.Row{"name": "多组织仓库", "server": host, "insecure": true, "timeout": 1,
		"username": "fixture-builder", "password": "fixture-password", "tiers": []string{"test"}})
	for _, org := range []string{"team", "beta", "gamma"} {
		if _, err := s.DB.Exec(t.Context(), "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,$2)", reg["id"], org); err != nil {
			t.Fatal(err)
		}
	}
	env := hit("POST", "/api/environments", store.Row{"code": "locate-org", "name": "多组织环境", "tier": "test", "erp_base_image": host + "/sdk/java:8",
		"erp_base_registry_id": reg["id"], "selections": store.Row{"swr": reg["id"]}, "target_organization": "team"})
	app := hit("POST", "/api/apps", store.Row{"name": "定位组织应用", "repository": "orders", "project_id": 1})
	catalog := func(query string) store.Row {
		t.Helper()
		return hit("GET", "/api/apps/"+store.String(app["id"])+"/build-versions?environment_id="+store.String(env["id"])+query, nil)
	}
	set := func(next map[string][]string) {
		mu.Lock()
		repos = next
		mu.Unlock()
	}

	// The default organization has no image; beta has the newest version.
	set(map[string][]string{"beta/orders": {"1.0.0", "1.2.0"}, "gamma/orders": {"1.1.0"}})
	got := catalog("&locate=1")
	if got["organization"] != "beta" || got["organization_source"] != "located" || got["default_organization"] != "team" ||
		store.Int(got["registry_id"]) != store.Int(reg["id"]) || got["latest"] != "1.2.0" {
		t.Fatal("应选择镜像所在且版本最新的组织", got)
	}
	searched := store.JSON(got["searched_organizations"])
	for _, want := range []string{`"organization":"team","status":"empty"`, `"latest":"1.2.0","organization":"beta","status":"found"`, `"latest":"1.1.0","organization":"gamma","status":"found"`} {
		if !strings.Contains(searched, want) {
			t.Fatal("查找记录不完整", want, searched)
		}
	}
	// The default organization has the image: it stays.
	set(map[string][]string{"team/orders": {"2.0.0"}, "beta/orders": {"3.0.0"}})
	if got = catalog("&locate=1"); got["organization"] != "team" || got["organization_source"] != "default" || got["latest"] != "2.0.0" {
		t.Fatal("默认组织有镜像时不应切换", got)
	}
	// No image anywhere: back to the default, where the first build creates the repository.
	set(map[string][]string{})
	if got = catalog("&locate=1"); got["organization"] != "team" || got["organization_source"] != "fallback" || got["new_tag"] != "1.0.0" {
		t.Fatal("各组织都没有镜像时应回到默认组织", got)
	}
	// An organization chosen on the page is read as is.
	set(map[string][]string{"beta/orders": {"1.2.0"}})
	if got = catalog("&locate=1&registry_id=" + store.String(reg["id"]) + "&organization=gamma"); got["organization_source"] != nil || !strings.HasSuffix(store.String(got["image_repo"]), "/gamma/orders") {
		t.Fatal("页面已选择组织时不应再查找", got)
	}
}

// The environment's SWR slot connection is offered first, and its organization counts as the default only where
// the project is granted it; otherwise the application's default organization applies.
func TestERPPushOptionsPreferTheSlotAndGrantedOrganizations(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body any) store.Row {
		t.Helper()
		code, result, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatal(method, path, code, result)
		}
		return result
	}
	other := hit("POST", "/api/registries", store.Row{"name": "另一仓库", "server": "other.example.test", "timeout": 1,
		"username": "fixture-builder", "password": "fixture-password", "tiers": []string{"test"}})
	slot := hit("POST", "/api/registries", store.Row{"name": "环境仓库", "server": "slot.example.test", "timeout": 1,
		"username": "fixture-builder", "password": "fixture-password", "tiers": []string{"test"}})
	for _, grant := range []struct {
		registry any
		org      string
	}{{other["id"], "aaa"}, {slot["id"], "team"}, {slot["id"], "beta"}} {
		if _, err := s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,$2)", grant.registry, grant.org); err != nil {
			t.Fatal(err)
		}
	}
	env := hit("POST", "/api/environments", store.Row{"code": "slot-first", "name": "槽位优先", "tier": "test",
		"selections": store.Row{"swr": slot["id"]}, "target_organization": "not-granted"})
	app := hit("POST", "/api/apps", store.Row{"name": "槽位应用", "repository": "orders", "project_id": 1})
	appRow, err := s.DB.One(ctx, "SELECT * FROM apps WHERE id=$1", app["id"])
	if err != nil {
		t.Fatal(err)
	}
	data := store.Object(appRow["data"])
	data["organization"] = "beta"
	if _, err := s.DB.Exec(ctx, "UPDATE apps SET data=$1 WHERE id=$2", store.JSON(data), app["id"]); err != nil {
		t.Fatal(err)
	}
	appRow["data"] = store.JSON(data)
	envRow, err := s.DB.One(ctx, "SELECT * FROM environments WHERE id=$1", env["id"])
	if err != nil {
		t.Fatal(err)
	}
	options, err := s.erpPushOptions(ctx, s.DB.SQL, appRow, envRow)
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 3 || store.Int(options[0]["id"]) != store.Int(slot["id"]) || store.Int(options[1]["id"]) != store.Int(slot["id"]) || store.Int(options[2]["id"]) != store.Int(other["id"]) {
		t.Fatal("环境槽位的连接应排在前面", options)
	}
	var defaults []string
	for _, option := range options {
		if store.Bool(option["default"]) {
			defaults = append(defaults, store.String(option["organization"]))
		}
	}
	if len(defaults) != 1 || defaults[0] != "beta" {
		t.Fatal("槽位组织未授权时应改用应用默认组织", defaults)
	}
}
