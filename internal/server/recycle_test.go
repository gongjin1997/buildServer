package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

func recycleOK(t *testing.T, s *Server, c *http.Cookie, method, path string, want int, input any, key string) store.Row {
	t.Helper()
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(payload))
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	r.AddCookie(c)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var body store.Row
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != want {
		t.Fatalf("%s %s: got %d, want %d, %v", method, path, w.Code, want, body)
	}
	return body
}

func TestRecycleCascadePreservesHistoryAndRestoreIdentity(t *testing.T) {
	s, service, job, cookie, _ := deploymentFixture(t, false)
	hit := func(method, path string, want int, data any) store.Row {
		t.Helper()
		return recycleOK(t, s, cookie, method, path, want, data, "")
	}
	serviceRow := hit("GET", fmt.Sprintf("/api/services/%d", service), 200, nil)
	root := contracts.RecycleTarget{Type: "project", ID: store.Int(serviceRow["project_id"])}
	app := contracts.RecycleTarget{Type: "app", ID: store.Int(serviceRow["app_id"])}
	unit := contracts.RecycleTarget{Type: "service", ID: service}
	input := contracts.RecycleRequest{Target: root}
	if reply := hit("POST", "/api/recycle/preview", 200, input); store.Bool(reply["can_apply"]) || len(store.Array(reply["candidates"])) != 2 {
		t.Fatalf("project must offer application and service cascade: %v", reply)
	}
	input.Selected = []contracts.RecycleTarget{app, unit}
	preview := hit("POST", "/api/recycle/preview", 200, input)
	if !store.Bool(preview["can_apply"]) {
		t.Fatal(preview)
	}
	additional := store.Row{"project_id": root.ID, "name": "second-application", "repository": "second-application"}
	extra := hit("POST", "/api/apps", 200, additional)
	input.PreviewToken = store.String(preview["token"])
	recycleOK(t, s, cookie, "POST", "/api/recycle/apply", 409, input, "cascade-stale")
	hit("DELETE", "/api/apps/"+store.String(extra["id"]), 204, nil)
	preview = hit("POST", "/api/recycle/preview", 200, input)
	input.PreviewToken = store.String(preview["token"])
	applied := recycleOK(t, s, cookie, "POST", "/api/recycle/apply", 200, input, "cascade-apply")
	replayed := recycleOK(t, s, cookie, "POST", "/api/recycle/apply", 200, input, "cascade-apply")
	if store.Int(applied["batch_id"]) == 0 || store.Digest(applied) != store.Digest(replayed) {
		t.Fatalf("archive replay changed its receipt: %v %v", applied, replayed)
	}
	hit("GET", fmt.Sprintf("/api/services/%d", service), 404, nil)
	hit("GET", fmt.Sprintf("/api/apps/%d", app.ID), 404, nil)
	hit("GET", fmt.Sprintf("/api/jobs/%d", job), 200, nil)
	if rows := hit("GET", "/api/recycle?type=project", 200, nil); store.Int(rows["total"]) != 1 {
		t.Fatal(rows)
	}
	if rows := hit("GET", fmt.Sprintf("/api/audit?object_type=project&object_id=%d", root.ID), 200, nil); store.Int(rows["total"]) != 1 {
		t.Fatalf("one successful archive must write one event: %v", rows)
	}
	original, err := s.DB.One(t.Context(), "SELECT name,slug FROM projects WHERE id=$1", root.ID)
	if err != nil {
		t.Fatal(err)
	}
	replacement := hit("POST", "/api/projects", 200, original)
	if store.Int(replacement["id"]) == root.ID {
		t.Fatal("same-name replacement reused original identity")
	}
	back := contracts.RestoreRequest{BatchID: store.Int(applied["batch_id"]), Items: []contracts.RecycleTarget{root, app, unit}}
	if reply := hit("POST", "/api/recycle/restore/preview", 200, back); store.Bool(reply["can_apply"]) || !strings.Contains(store.JSON(reply["blockers"]), "同名") {
		t.Fatalf("replacement must keep the original tombstone: %v", reply)
	}
	hit("DELETE", "/api/projects/"+store.String(replacement["id"]), 204, nil)
	reply := hit("POST", "/api/recycle/restore/preview", 200, back)
	if !store.Bool(reply["can_apply"]) {
		t.Fatalf("expected original identities to be restorable: %v", reply)
	}
	back.PreviewToken = store.String(reply["token"])
	recycleOK(t, s, cookie, "POST", "/api/recycle/restore", 200, back, "cascade-restore")
	recycleOK(t, s, cookie, "POST", "/api/recycle/restore", 200, back, "cascade-restore")
	hit("GET", fmt.Sprintf("/api/services/%d", service), 200, nil)
}

func TestRecycleRoleCodeReuseKeepsGrantsSeparate(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	subject := workspaceUser(t, s, admin, "recycle-role-user", false)
	hit := func(c *http.Cookie, method, path string, want int, data any) store.Row {
		t.Helper()
		return recycleOK(t, s, c, method, path, want, data, "")
	}
	member := hit(subject, "GET", "/api/auth/me", 200, nil)
	roleInput := store.Row{"code": "recycle-reader", "name": "读取角色", "scope_type": "project", "permissions": []string{"app.view"}}
	old := hit(admin, "POST", "/api/roles", 200, roleInput)
	grantInput := store.Row{"subject_id": member["id"], "role": "recycle-reader", "scope_type": "project", "scope_id": 1}
	a := hit(admin, "POST", "/api/bindings", 200, grantInput)
	hit(subject, "GET", "/api/apps", 200, nil)
	hit(admin, "DELETE", "/api/roles/recycle-reader", 204, nil)
	next := hit(admin, "POST", "/api/roles", 200, roleInput)
	if store.Int(old["id"]) <= 0 || old["id"] == next["id"] {
		t.Fatalf("new role has no fresh identity: %v %v", old, next)
	}
	hit(subject, "GET", "/api/apps", 403, nil)
	b := hit(admin, "POST", "/api/bindings", 200, grantInput)
	if a["id"] == b["id"] {
		t.Fatalf("grant was recycled across distinct roles: %v", a)
	}
	hit(subject, "GET", "/api/apps", 200, nil)
}

func TestRecycleAccountProtectsDisabledAdminAndRevokesSessions(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	manager := workspaceUser(t, s, admin, "recycle-account-manager", false)
	hit := func(c *http.Cookie, method, path string, want int, data any) store.Row {
		t.Helper()
		return recycleOK(t, s, c, method, path, want, data, "")
	}
	managerID := hit(manager, "GET", "/api/auth/me", 200, nil)["id"]
	hit(admin, "POST", "/api/roles", 200, store.Row{"code": "recycle-account-admin", "name": "账号管理", "scope_type": "global", "permissions": []string{"user.manage"}})
	hit(admin, "POST", "/api/bindings", 200, store.Row{"subject_id": managerID, "role": "recycle-account-admin", "scope_type": "global"})
	disabled := hit(admin, "POST", "/api/users", 200, store.Row{"username": "recycle-disabled-admin", "password": "SyntheticAccountPassword9", "platform_admin": true, "enabled": false})
	path := "/api/users/" + store.String(disabled["id"])
	hit(manager, "PUT", path, 403, store.Row{"enabled": true})
	hit(manager, "POST", path+"/reset-password", 403, store.Row{"password": "UnauthorizedReplacement12"})
	hit(manager, "DELETE", path, 400, nil)

	user := workspaceUser(t, s, admin, "recycle-account-session", false)
	me := hit(user, "GET", "/api/auth/me", 200, nil)
	path = "/api/users/" + store.String(me["id"])
	hit(admin, "DELETE", path, 204, nil)
	hit(user, "GET", "/api/auth/me", 401, nil)
	found := hit(admin, "GET", "/api/recycle?type=user&q=recycle-account-session", 200, nil)
	record := store.Object(store.Array(found["items"])[0])
	back := contracts.RestoreRequest{BatchID: store.Int(record["batch_id"]), Items: []contracts.RecycleTarget{{Type: "user", ID: store.Int(me["id"])}}}
	preview := hit(admin, "POST", "/api/recycle/restore/preview", 200, back)
	back.PreviewToken = store.String(preview["token"])
	recycleOK(t, s, admin, "POST", "/api/recycle/restore", 200, back, "user-restore-test")
	if restored := hit(admin, "GET", path, 200, nil); store.Bool(restored["enabled"]) {
		t.Fatal("restore silently enabled the account")
	}
	hit(user, "GET", "/api/auth/me", 401, nil)
}

func TestRecycleCustomConfigurationParametersTemplatesAndLegacyTombstone(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	hit := func(method, path string, want int, data any) store.Row {
		t.Helper()
		return recycleOK(t, s, cookie, method, path, want, data, "")
	}
	env := hit("POST", "/api/environments", 200, store.Row{"name": "配置回收", "code": "catalog-recycle", "tier": "test"})
	base := "/api/environments/" + store.String(env["id"])
	fields := base + "/system-config"
	config := store.Row{"key": "RECYCLE_OPTIONAL", "kind": "env", "value": "saved", "enabled": true}
	field := hit("POST", fields, 200, config)
	hit("DELETE", fields+"/"+store.String(field["id"]), 204, nil)
	if rows := hit("GET", fields+"?q=RECYCLE_OPTIONAL", 200, nil); store.Int(rows["total"]) != 0 {
		t.Fatal(rows)
	}
	next := hit("POST", fields, 200, config)
	if next["id"] == field["id"] {
		t.Fatal("custom configuration did not receive a distinct identity")
	}
	query := "SELECT id FROM environment_catalog WHERE environment_id=$1 AND category='deployment' AND deleted_at IS NULL ORDER BY id LIMIT 1"
	required, err := s.DB.One(t.Context(), query, env["id"])
	if err != nil {
		t.Fatal(err)
	}
	hit("DELETE", fields+"/"+store.String(required["id"]), 409, nil)

	params := store.Row{"scope_type": "environment", "scope_id": env["id"], "entries": []any{}, "base_version": 0, "inherit_enabled": true}
	old := hit("PUT", "/api/parameters", 200, params)
	hit("DELETE", "/api/parameters/"+store.String(old["id"]), 204, nil)
	if result := hit("GET", "/api/parameters?scope_type=environment&scope_id="+store.String(env["id"]), 200, nil); store.Int(result["version"]) != 0 || result["id"] != nil {
		t.Fatal(result)
	}
	rebuilt := hit("PUT", "/api/parameters", 200, params)
	if rebuilt["id"] == old["id"] {
		t.Fatal("parameter rebuild did not receive a distinct identity")
	}
	template := hit("POST", "/api/workload-templates", 200, store.Row{"name": "可归档模板"})
	path := "/api/workload-templates/" + store.String(template["id"])
	published := hit("POST", path+"/versions", 200, store.Row{"base_version": template["draft_version"]})
	hit("DELETE", path, 204, nil)
	hit("GET", path, 404, nil)
	hit("GET", path+"/versions/"+store.String(published["version_id"]), 200, nil)
	hit("POST", "/api/workload-templates", 404, store.Row{"name": "陈旧模板派生", "source_version_id": published["version_id"]})
	hit("DELETE", "/api/workload-templates/1", 409, nil)

	legacy := hit("POST", "/api/projects", 200, store.Row{"name": "旧回收对象", "slug": "legacy-recycle"})
	if err = store.Update(t.Context(), s.DB.SQL, "projects", store.Int(legacy["id"]), store.Row{"deleted_at": now()}); err != nil {
		t.Fatal(err)
	}
	legacyRows := hit("GET", "/api/recycle?type=project", 200, nil)
	if only := store.Object(store.Array(legacyRows["items"])[0]); only["id"] != legacy["id"] || store.Int(only["batch_id"]) != 0 {
		t.Fatal(legacyRows)
	}
	restore := contracts.RestoreRequest{Items: []contracts.RecycleTarget{{Type: "project", ID: store.Int(legacy["id"])}}}
	preview := hit("POST", "/api/recycle/restore/preview", 200, restore)
	if !store.Bool(preview["can_apply"]) {
		t.Fatal(preview)
	}
	restore.PreviewToken = store.String(preview["token"])
	recycleOK(t, s, cookie, "POST", "/api/recycle/restore", 200, restore, "legacy-restore")
	hit("GET", "/api/projects/"+store.String(legacy["id"]), 200, nil)
}

func TestRecycleServicePreservesKubernetesAndChecksUIDForRestore(t *testing.T) {
	var changed, inaccessible atomic.Bool
	var reads atomic.Int64
	var serviceID int64
	s, service, _, cookie, writes := deploymentFixture(t, false, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/deployments/orders") {
			return false
		}
		reads.Add(1)
		if inaccessible.Load() {
			write(w, 403, store.Row{"reason": "Forbidden"})
			return true
		}
		uid := "original-uid"
		if changed.Load() {
			uid = "replacement-uid"
		}
		write(w, 200, store.Row{"metadata": store.Row{"uid": uid, "labels": store.Row{"swr-builder/service": store.String(serviceID)}}})
		return true
	})
	serviceID = service
	svc, err := s.service(t.Context(), service)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(t.Context(), "INSERT INTO workload_targets(service_id,namespace_id,kind,name,container,uid,ownership) VALUES($1,$2,'Deployment','orders','app','original-uid','managed')", service, svc["namespace_id"]); err != nil {
		t.Fatal(err)
	}
	recycleOK(t, s, cookie, "DELETE", fmt.Sprintf("/api/services/%d", service), 204, nil, "")
	if reads.Load() != 0 || writes() != 0 {
		t.Fatal("archive contacted Kubernetes")
	}
	row, err := s.DB.One(t.Context(), "SELECT batch_id FROM recycle_items WHERE object_type='service' AND object_id=$1", service)
	if err != nil {
		t.Fatal(err)
	}
	input := contracts.RestoreRequest{BatchID: store.Int(row["batch_id"]), Items: []contracts.RecycleTarget{{Type: "service", ID: service}}}
	readPreview := func() store.Row {
		return recycleOK(t, s, cookie, "POST", "/api/recycle/restore/preview", 200, input, "")
	}
	changed.Store(true)
	if reply := readPreview(); store.Bool(reply["can_apply"]) || store.Object(store.Array(reply["online_checks"])[0])["state"] != "changed" {
		t.Fatal(reply)
	}
	changed.Store(false)
	inaccessible.Store(true)
	if reply := readPreview(); store.Bool(reply["can_apply"]) || store.Object(store.Array(reply["online_checks"])[0])["state"] != "unavailable" {
		t.Fatal(reply)
	}
	inaccessible.Store(false)
	verified := readPreview()
	if !store.Bool(verified["can_apply"]) || store.Object(store.Array(verified["online_checks"])[0])["state"] != "verified" {
		t.Fatal(verified)
	}
	input.PreviewToken = store.String(verified["token"])
	changed.Store(true)
	recycleOK(t, s, cookie, "POST", "/api/recycle/restore", 409, input, "kube-restore")
	changed.Store(false)
	recycleOK(t, s, cookie, "POST", "/api/recycle/restore", 200, input, "kube-restore")
	if writes() != 0 {
		t.Fatal("restore wrote to Kubernetes")
	}
}

// An account manager only manages accounts whose permissions it holds itself.
func TestAccountManagerCannotTakeOverWiderAccounts(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	manager := workspaceUser(t, s, admin, "scoped-account-manager", false)
	hit := func(c *http.Cookie, method, path string, want int, data any) store.Row {
		t.Helper()
		return recycleOK(t, s, c, method, path, want, data, "")
	}
	managerID := hit(manager, "GET", "/api/auth/me", 200, nil)["id"]
	hit(admin, "POST", "/api/roles", 200, store.Row{"code": "scoped-account-admin", "name": "账号管理", "scope_type": "global", "permissions": []string{"user.manage"}})
	hit(admin, "POST", "/api/bindings", 200, store.Row{"subject_id": managerID, "role": "scoped-account-admin", "scope_type": "global"})
	hit(admin, "POST", "/api/roles", 200, store.Row{"code": "scoped-settings", "name": "设置管理", "scope_type": "global", "permissions": []string{"settings.manage"}})
	wider := hit(admin, "POST", "/api/users", 200, store.Row{"username": "scoped-settings-owner", "password": "SyntheticAccountPassword9"})
	hit(admin, "POST", "/api/bindings", 200, store.Row{"subject_id": wider["id"], "role": "scoped-settings", "scope_type": "global"})
	plain := hit(admin, "POST", "/api/users", 200, store.Row{"username": "scoped-plain", "password": "SyntheticAccountPassword9"})
	widerPath := "/api/users/" + store.String(wider["id"])
	if body := hit(manager, "POST", widerPath+"/reset-password", 403, store.Row{"mode": "manual", "password": "UnauthorizedReplacement12"}); !strings.Contains(store.String(body["detail"])+store.String(body["message"]), "管理范围") {
		t.Fatalf("reset of a wider account: %v", body)
	}
	hit(manager, "PUT", widerPath, 403, store.Row{"enabled": false})
	if status, _, _ := call(t, s, "DELETE", widerPath, nil, manager, true); status < 400 {
		t.Fatalf("removing a wider account must be refused: %d", status)
	}
	hit(manager, "POST", "/api/users/"+store.String(plain["id"])+"/reset-password", 200, store.Row{"mode": "manual", "password": "AllowedReplacement123"})
}
