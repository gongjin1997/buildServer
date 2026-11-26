package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

func TestGrantCandidatesRespectScopeAndAudit(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(c *http.Cookie, method, path string, input store.Row, want int) store.Row {
		t.Helper()
		status, result, _ := call(t, s, method, path, input, c, true)
		if status != want {
			t.Fatalf("%s %s: want %d, got %d: %v", method, path, want, status, result)
		}
		return result
	}
	project := hit(admin, "POST", "/api/projects", store.Row{"name": "授权范围", "slug": "qa-access"}, 200)
	outside := hit(admin, "POST", "/api/projects", store.Row{"name": "其他范围", "slug": "qa-other"}, 200)
	manager := workspaceUser(t, s, admin, "qa-member-admin", false)
	m := hit(manager, "GET", "/api/auth/me", nil, 200)
	password := "SyntheticTemporary9"
	subject := hit(admin, "POST", "/api/users", store.Row{"username": "qa-grantee", "password": password, "email": "private@localhost"}, 200)
	disabled := hit(admin, "POST", "/api/users", store.Row{"username": "qa-disabled", "password": password, "enabled": false}, 200)
	makeGrant := func(user, role, id any) store.Row {
		return store.Row{"subject_id": user, "role": role, "scope_type": "project", "scope_id": id}
	}
	hit(manager, "GET", "/api/bindings/candidates", nil, 403)
	managerGrant := hit(admin, "POST", "/api/bindings", makeGrant(m["id"], "project_admin", project["id"]), 200)
	hit(manager, "DELETE", "/api/bindings/"+store.String(managerGrant["id"]), nil, 403)
	candidates := hit(manager, "GET", "/api/bindings/candidates", nil, 200)
	objects := store.Array(candidates["objects"])
	if len(objects) != 1 || store.Object(objects[0])["scope_id"] != project["id"] {
		t.Fatal("project grant candidates escaped their authorized scope", objects)
	}
	available := store.JSON(store.Object(objects[0])["roles"])
	if !strings.Contains(available, "project_viewer") || strings.Contains(available, "project_admin") {
		t.Fatal("candidates include escalated role or omit permitted role", available)
	}
	accounts := store.JSON(candidates["accounts"])
	if strings.Contains(accounts, "qa-disabled") || strings.Contains(accounts, password) || strings.Contains(accounts, "private@localhost") {
		t.Fatal("candidates expose unrestricted account fields")
	}
	hit(manager, "POST", "/api/bindings", makeGrant(subject["id"], "project_viewer", outside["id"]), 403)
	hit(manager, "POST", "/api/bindings", makeGrant(subject["id"], "project_admin", project["id"]), 403)
	hit(manager, "POST", "/api/bindings", makeGrant(disabled["id"], "project_viewer", project["id"]), 400)
	hit(admin, "POST", "/api/bindings", store.Row{"subject_id": subject["id"], "role": "platform_admin", "scope_type": "global", "scope_id": 0}, 403)
	payload := makeGrant(subject["id"], "project_viewer", project["id"])
	grant := hit(manager, "POST", "/api/bindings", payload, 200)
	hit(manager, "POST", "/api/bindings", payload, 409)
	list := hit(manager, "GET", "/api/bindings?role=project_viewer&user_id="+store.String(subject["id"]), nil, 200)
	if store.Int(list["total"]) != 1 || !store.Bool(store.Object(store.Array(list["items"])[0])["can_revoke"]) {
		t.Fatal("scoped grant management missing", list)
	}
	id := store.String(grant["id"])
	hit(manager, "DELETE", "/api/bindings/"+id, nil, 204)
	renewal := hit(manager, "POST", "/api/bindings", payload, 200)
	if store.String(renewal["id"]) != id {
		t.Fatal("renewal should retain audit identity")
	}
	hit(manager, "GET", "/api/audit?object_type=binding&object_id="+id, nil, 403)
	from := url.QueryEscape(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	audit := hit(admin, "GET", "/api/audit?object_type=binding&object_id="+id+"&result=success&actor=qa-member&from="+from, nil, 200)
	items := store.Array(audit["items"])
	if len(items) != 3 || store.Object(items[0])["action_label"] != "授予角色" || store.Object(store.Object(items[0])["detail"])["scope_type"] != "project" {
		t.Fatal("audit did not return expected grant lifecycle", audit)
	}
	userAudit := hit(admin, "GET", "/api/audit?object_type=account&object_id="+store.String(subject["id"]), nil, 200)
	result := store.JSON(userAudit)
	if strings.Contains(result, password) || !strings.Contains(result, "changed_fields") || !strings.Contains(result, "password") {
		t.Fatal("credential change audit must record the field without its value")
	}
}
