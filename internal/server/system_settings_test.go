package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

func settingsAudit(t *testing.T, s *Server, admin *http.Cookie) []any {
	t.Helper()
	return store.Array(accountRequest(t, s, admin, 200, "GET", "/api/audit?object_type=settings", nil)["items"])
}

func TestSettingsSaveOnlyChangesAndSyncAcrossReplicas(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := context.Background()
	hit := func(want int, body store.Row) store.Row {
		t.Helper()
		return accountRequest(t, s, admin, want, "PUT", "/api/system/settings", body)
	}
	other := New(s.DB, s.Box, s.Config)
	if err := other.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}

	same := hit(200, store.Row{"base_version": 0, "general": store.Row{"site_name": "测试平台"}})
	if store.Int(same["changed"]) != 0 || store.Int(same["version"]) != 0 || len(settingsAudit(t, s, admin)) != 0 {
		t.Fatal("an unchanged value must not bump the version or write an audit event", same)
	}
	for _, body := range []store.Row{
		{"build": store.Row{"timeout_seconds": 10}},
		{"build": store.Row{"max_concurrent": "3"}},
		{"build": store.Row{"max_upload_mb": 1.5}},
		{"security": store.Row{"max_login_failures": 2}},
		{"security": store.Row{"lock_minutes": 0}},
		{"general": store.Row{"site_name": strings.Repeat("长", 61)}},
		{"general": store.Row{"site_name": "  "}},
		{"general": store.Row{"deploy_enabled": "false"}},
		{"general": store.Row{"theme": "dark"}},
	} {
		hit(400, body)
	}
	hit(200, store.Row{"base_version": 0, "build": store.Row{"timeout_seconds": 3600}})
	saved := hit(200, store.Row{"base_version": 1, "general": store.Row{"site_name": " 新平台 "}, "build": store.Row{"max_concurrent": 3, "timeout_seconds": 3600}})
	if store.Int(saved["version"]) != 2 || store.Int(saved["changed"]) != 2 || s.current().General.SiteName != "新平台" {
		t.Fatal("trimmed name and concurrency should be the only saved changes", saved)
	}
	events := settingsAudit(t, s, admin)
	detail := store.Object(store.Object(events[0])["detail"])
	if len(events) != 2 || store.JSON(detail["changed_fields"]) != `["build.max_concurrent","general.site_name"]` || detail["setting_section"] != nil {
		t.Fatal("audit must name only the changed fields", events)
	}
	changes := store.JSON(detail["changes"])
	if !strings.Contains(changes, `{"field":"general.site_name","from":"测试平台","to":"新平台"}`) || !strings.Contains(changes, `"to":3`) {
		t.Fatal("audit must keep before and after values of ordinary settings", changes)
	}
	hit(409, store.Row{"base_version": 1, "build": store.Row{"max_concurrent": 4}})

	hit(200, store.Row{"security": store.Row{"max_login_failures": 3, "lock_minutes": 1}})
	view := accountRequest(t, s, admin, 200, "GET", "/api/system/settings", nil)
	security := store.Object(view["security"])
	if store.Int(security["max_login_failures"]) != 3 || store.Int(security["lock_minutes"]) != 1 {
		t.Fatal("lockout settings are not reported", security)
	}
	accountRequest(t, s, admin, 200, "POST", "/api/users", store.Row{"username": "lockout-check", "password": "LockoutFixture1234"})
	for range 3 {
		accountLogin(t, s, "lockout-check", "WrongFixture1234", 401)
	}
	if locked := accountRequest(t, s, nil, 429, "POST", "/api/auth/login", store.Row{"username": "lockout-check", "password": "LockoutFixture1234"}); locked["code"] != "ACCOUNT_LOCKED" {
		t.Fatal("the saved failure limit must take effect at once", locked)
	}

	hit(200, store.Row{"security": store.Row{"initial_password": "InitialFixture5432"}})
	raised := hit(200, store.Row{"security": store.Row{"password_min_length": 20}})
	if !strings.Contains(store.JSON(raised["warnings"]), "默认初始密码") {
		t.Fatal("raising the minimum above the default password must warn", raised)
	}
	if text := store.JSON(settingsAudit(t, s, admin)); strings.Contains(text, "InitialFixture5432") || strings.Contains(text, `"field":"security.initial_password"`) {
		t.Fatal("secret settings must be named without values", text)
	}

	if other.current().General.SiteName == "新平台" {
		t.Fatal("the second replica unexpectedly saw the change before syncing")
	}
	if err := other.syncSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if other.current().General.SiteName != "新平台" || other.current().Security.MaxLoginFailures != 3 || other.current().Version != s.current().Version {
		t.Fatal("replica did not pick up the saved settings", other.current().Version, s.current().Version)
	}
}

func TestAccountListFiltersResetPasswordAndPartialUpdate(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(want int, method, path string, body store.Row) store.Row {
		t.Helper()
		return accountRequest(t, s, admin, want, method, path, body)
	}
	const password = "AccountFixture1234"
	a := hit(200, "POST", "/api/users", store.Row{"username": "qa-alpha", "display_name": "甲", "email": "alpha@example.com", "password": password})
	b := hit(200, "POST", "/api/users", store.Row{"username": "qa-beta", "password": password, "enabled": false})
	hit(200, "POST", "/api/users", store.Row{"username": "qa-gamma", "password": password})
	hit(409, "POST", "/api/users", store.Row{"username": "QA-ALPHA", "password": password})
	hit(400, "POST", "/api/users", store.Row{"username": "qa-mail", "password": password, "email": "not-an-address"})
	hit(400, "POST", "/api/users", store.Row{"username": "qa-name", "password": password, "display_name": strings.Repeat("名", 101)})
	hit(400, "POST", "/api/users", store.Row{"username": "qa-flag", "password": password, "enabled": "yes"})

	all := hit(200, "GET", "/api/users", nil)
	summary := store.Object(all["summary"])
	if store.Int(summary["total"]) != 4 || store.Int(summary["enabled"]) != 3 || store.Int(summary["disabled"]) != 1 ||
		store.Int(summary["password_pending"]) != 2 || store.Int(summary["admins"]) != 1 {
		t.Fatal("unexpected account summary", summary)
	}
	disabled := hit(200, "GET", "/api/users?q=qa-&status=disabled", nil)
	if store.Int(disabled["total"]) != 1 || store.Object(store.Array(disabled["items"])[0])["username"] != "qa-beta" ||
		store.Int(store.Object(disabled["summary"])["total"]) != 3 {
		t.Fatal("status filter or keyword summary is wrong", disabled)
	}
	if store.Int(hit(200, "GET", "/api/users?q=%25", nil)["total"]) != 0 || store.Int(hit(200, "GET", "/api/users?q=alpha@", nil)["total"]) != 1 {
		t.Fatal("keyword must match literally across username and email")
	}
	hit(400, "GET", "/api/users?status=locked", nil)
	paged := hit(200, "GET", "/api/users?limit=1&offset=1", nil)
	if store.Int(paged["total"]) != 4 || len(store.Array(paged["items"])) != 1 || store.Object(store.Array(paged["items"])[0])["username"] != "qa-beta" {
		t.Fatal("pagination must happen in SQL order", paged)
	}

	project := hit(200, "POST", "/api/projects", store.Row{"name": "账号概况项目", "slug": "account-summary"})
	hit(200, "POST", "/api/bindings", store.Row{"subject_id": a["id"], "role": "project_viewer", "scope_type": "project", "scope_id": project["id"]})
	if _, err := s.DB.Exec(context.Background(), "UPDATE users SET must_change_password=FALSE WHERE id=$1", a["id"]); err != nil {
		t.Fatal(err)
	}
	_, session := accountLogin(t, s, "qa-alpha", password, 200)
	row := store.Object(store.Array(hit(200, "GET", "/api/users?q=qa-alpha", nil)["items"])[0])
	if store.Int(row["grant_count"]) != 1 || store.JSON(row["roles"]) != `["项目只读"]` || row["last_login_at"] == nil || store.Int(row["session_count"]) != 1 {
		t.Fatal("account row must summarize grants, sessions and the last sign-in", row)
	}

	id := store.String(a["id"])
	updated := hit(200, "PUT", "/api/users/"+id, store.Row{"email": "alpha2@example.com"})
	if updated["display_name"] != "甲" || updated["email"] != "alpha2@example.com" {
		t.Fatal("partial update changed an omitted field", updated)
	}
	hit(400, "PUT", "/api/users/"+id, store.Row{"email": "bad address"})
	before := store.Int(hit(200, "GET", "/api/audit?object_type=account&object_id="+id, nil)["total"])
	hit(200, "PUT", "/api/users/"+id, store.Row{"display_name": "甲"})
	if after := store.Int(hit(200, "GET", "/api/audit?object_type=account&object_id="+id, nil)["total"]); after != before {
		t.Fatal("an update without changes must not write audit events")
	}
	hit(200, "PUT", "/api/users/"+store.String(b["id"]), store.Row{"enabled": true})
	event := store.Object(store.Object(store.Array(hit(200, "GET", "/api/audit?object_type=account&object_id="+store.String(b["id"]), nil)["items"])[0])["detail"])
	if store.JSON(event["changed_fields"]) != `["enabled"]` || !strings.Contains(store.JSON(event["changes"]), `{"field":"enabled","from":false,"to":true}`) {
		t.Fatal("status toggle audit is not precise", event)
	}

	hit(200, "PUT", "/api/system/settings", store.Row{"security": store.Row{"password_min_length": 24}})
	generated := hit(200, "POST", "/api/users/"+id+"/reset-password", store.Row{"mode": "generate"})
	secret := store.String(generated["password"])
	if generated["mode"] != "generate" || len(secret) < 24 || security.PasswordPolicy(secret, 24) != nil {
		t.Fatal("generated password must satisfy a long minimum length", len(secret))
	}
	accountRequest(t, s, session, 401, "GET", "/api/auth/me", nil)
	me, _ := accountLogin(t, s, "qa-alpha", secret, 200)
	if !store.Bool(me["must_change_password"]) {
		t.Fatal("reset accounts must change the password on next sign-in")
	}
	if denied := hit(409, "POST", "/api/users/"+id+"/reset-password", store.Row{"mode": "default"}); denied["code"] != "INITIAL_PASSWORD_REQUIRED" {
		t.Fatal(denied)
	}
	hit(200, "PUT", "/api/system/settings", store.Row{"security": store.Row{"initial_password": "DefaultFixture123456789012"}})
	if result := hit(200, "POST", "/api/users/"+id+"/reset-password", store.Row{"mode": "default"}); result["password"] != nil {
		t.Fatal("the default password must not be echoed", result)
	}
	accountLogin(t, s, "qa-alpha", "DefaultFixture123456789012", 200)
	hit(400, "POST", "/api/users/"+id+"/reset-password", store.Row{"mode": "manual", "password": "short1"})
	hit(400, "POST", "/api/users/"+id+"/reset-password", store.Row{"mode": "default", "password": "ManualFixture12345678901"})
	hit(400, "POST", "/api/users/"+id+"/reset-password", store.Row{"mode": "magic"})
	if result := hit(200, "POST", "/api/users/"+id+"/reset-password", store.Row{"mode": "manual", "password": "ManualFixture12345678901"}); result["password"] != nil {
		t.Fatal("a manual password must not be echoed", result)
	}
	modes := []string{}
	for _, item := range store.Array(hit(200, "GET", "/api/audit?object_type=account&object_id="+id, nil)["items"]) {
		if detail := store.Object(store.Object(item)["detail"]); detail["mode"] != nil {
			modes = append(modes, store.String(detail["mode"]))
		}
	}
	if strings.Join(modes, ",") != "manual,default,generate" || strings.Contains(store.JSON(modes), secret) {
		t.Fatal("reset audit must record the mode only", modes)
	}

	accountLogin(t, s, "no-such-account", "Whatever1234", 401)
	failed := store.Object(store.Array(hit(200, "GET", "/api/audit?object_type=login&result=failed", nil)["items"])[0])
	if store.Object(failed["detail"])["object_name"] != "no-such-account" || failed["object_label"] != "登录与会话" || strings.Contains(store.String(failed["ip"]), ":") {
		t.Fatal("failed sign-in must record the attempted name and the client host", failed)
	}
	if text := store.JSON(hit(200, "GET", "/api/audit?exclude_object_type=login&limit=100", nil)); strings.Contains(text, `"auth.login`) {
		t.Fatal("excluded sign-in events still listed")
	}
	hit(400, "GET", "/api/audit?exclude_object_type=nothing", nil)
}

func TestRoleEditorAndBatchGrantLifecycle(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(want int, method, path string, body store.Row) store.Row {
		t.Helper()
		return accountRequest(t, s, admin, want, method, path, body)
	}
	const password = "GrantFixture12345"
	hit(400, "POST", "/api/roles", store.Row{"code": "qa-empty", "name": "空角色", "scope_type": "project", "permissions": []string{}})
	hit(400, "POST", "/api/roles", store.Row{"code": "developer", "name": "重名", "scope_type": "project", "permissions": []string{"app.view"}})
	hit(400, "POST", "/api/roles", store.Row{"code": "qa-long", "name": "说明过长", "scope_type": "project", "permissions": []string{"app.view"}, "description": strings.Repeat("长", 501)})
	hit(200, "POST", "/api/roles", store.Row{"code": "qa-viewer", "name": "观察员", "scope_type": "project", "permissions": []string{"app.view", "app.view"}})
	if conflict := hit(409, "POST", "/api/roles", store.Row{"code": "qa-viewer", "name": "观察员二", "scope_type": "project", "permissions": []string{"app.view"}}); !strings.Contains(store.String(conflict["detail"]), "角色编码已存在") {
		t.Fatal(conflict)
	}
	hit(200, "PUT", "/api/roles/qa-viewer", store.Row{"name": "观察员", "scope_type": "project", "permissions": []string{"app.view", "job.view"}})
	hit(200, "PUT", "/api/roles/qa-viewer", store.Row{"name": "观察员", "scope_type": "project", "permissions": []string{"job.view", "app.view"}})
	events := store.Array(hit(200, "GET", "/api/audit?object_type=role&object_id=qa-viewer", nil)["items"])
	if len(events) != 2 || store.Object(events[0])["action_label"] != "更新角色" ||
		store.JSON(store.Object(store.Object(events[0])["detail"])["permissions_added"]) != `["job.view"]` {
		t.Fatal("role audit must record added permissions once", events)
	}

	project := hit(200, "POST", "/api/projects", store.Row{"name": "批量授权项目", "slug": "batch-grants"})
	users := []any{}
	for _, name := range []string{"qa-g1", "qa-g2", "qa-g3", "qa-g4"} {
		users = append(users, hit(200, "POST", "/api/users", store.Row{"username": name, "password": password})["id"])
	}
	off := hit(200, "POST", "/api/users", store.Row{"username": "qa-off", "password": password, "enabled": false})
	grant := func(want int, subjects ...any) store.Row {
		t.Helper()
		return hit(want, "POST", "/api/bindings", store.Row{"subject_ids": subjects, "role": "project_viewer", "scope_type": "project", "scope_id": project["id"], "note": "批量"})
	}
	if denied := grant(400, users[0], off["id"]); !strings.Contains(store.String(denied["detail"]), "qa-off") {
		t.Fatal(denied)
	}
	if total := store.Int(hit(200, "GET", "/api/bindings?role=project_viewer", nil)["total"]); total != 0 {
		t.Fatal("a rejected batch must not grant anyone", total)
	}
	first := grant(200, users[0], users[1], users[2])
	second := grant(200, users[0], users[3])
	skipped := store.Array(second["skipped"])
	if store.Int(first["created"]) != 3 || store.Int(second["created"]) != 1 || len(skipped) != 1 || store.Int(store.Object(skipped[0])["subject_id"]) != store.Int(users[0]) ||
		store.Object(skipped[0])["username"] != "qa-g1" || store.Int(store.Object(skipped[0])["scope_id"]) != store.Int(project["id"]) {
		t.Fatal("batch grant must skip existing grants", first, second)
	}
	grant(409, users[0])
	hit(400, "POST", "/api/bindings", store.Row{"subject_ids": []any{}, "role": "project_viewer", "scope_type": "project", "scope_id": project["id"]})
	roles := store.Array(hit(200, "GET", "/api/roles", nil)["items"])
	viewer := store.Object(roles[slices.IndexFunc(roles, func(r any) bool { return store.Object(r)["code"] == "project_viewer" })])
	if store.Int(viewer["grant_count"]) != 4 || store.Int(viewer["account_count"]) != 4 || store.Int(viewer["permission_count"]) == 0 {
		t.Fatal("role list must count grants", viewer)
	}
	groups := hit(200, "GET", "/api/roles", nil)["permission_groups"]
	if !strings.Contains(store.JSON(groups), `"code":"platform"`) {
		t.Fatal("permission groups missing", groups)
	}

	id := store.String(store.Array(first["ids"])[0])
	soon := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	hit(200, "PUT", "/api/bindings/"+id, store.Row{"expires_at": soon, "note": "临时"})
	expiring := hit(200, "GET", "/api/bindings?status=expiring", nil)
	// Four viewer grants plus the administrator's own grant are active; one of them now expires soon.
	if store.Int(expiring["total"]) != 1 || store.Int(store.Object(expiring["summary"])["expiring"]) != 1 || store.Int(store.Object(expiring["summary"])["active"]) != 5 {
		t.Fatal("renewed grant must be reported as expiring", expiring)
	}
	hit(200, "PUT", "/api/bindings/"+id, store.Row{"expires_at": ""})
	if store.Int(hit(200, "GET", "/api/bindings?status=expiring", nil)["total"]) != 0 {
		t.Fatal("clearing the expiry should make the grant long-term")
	}
	hit(400, "PUT", "/api/bindings/"+id, store.Row{"expires_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)})
	// The role can change, but only to one that fits the grant's scope (binding_edit_test.go covers role and scope edits).
	hit(400, "PUT", "/api/bindings/"+id, store.Row{"role": "deployer"})
	adminGrant := store.Object(store.Array(hit(200, "GET", "/api/bindings?role=platform_admin", nil)["items"])[0])
	hit(400, "PUT", "/api/bindings/"+store.String(adminGrant["id"]), store.Row{"note": "改不了"})
	updates := store.Array(hit(200, "GET", "/api/audit?object_type=binding&object_id="+id, nil)["items"])
	if store.Object(updates[0])["action_label"] != "修改授权" || !strings.Contains(store.JSON(updates[1]), `"field":"note","from":"批量","to":"临时"`) {
		t.Fatal("grant updates must be audited with their values", updates)
	}

	outside := hit(200, "POST", "/api/projects", store.Row{"name": "其他项目", "slug": "batch-outside"})
	manager := workspaceUser(t, s, admin, "qa-manager", false)
	managerID := store.Int(accountRequest(t, s, manager, 200, "GET", "/api/auth/me", nil)["id"])
	hit(200, "POST", "/api/bindings", store.Row{"subject_id": managerID, "role": "project_admin", "scope_type": "project", "scope_id": outside["id"]})
	accountRequest(t, s, manager, 403, "PUT", "/api/bindings/"+id, store.Row{"note": "越权"})
	if roles := accountRequest(t, s, manager, 403, "GET", "/api/roles", nil); strings.Contains(store.JSON(roles), "grant_count") {
		t.Fatal("scoped managers must not see platform-wide grant counts")
	}
}

func TestRecycleBatchViewGroupsCascades(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	hit := func(method, path string, want int, data any) store.Row {
		t.Helper()
		return recycleOK(t, s, cookie, method, path, want, data, "")
	}
	project := hit("POST", "/api/projects", 200, store.Row{"name": "批次回收项目", "slug": "recycle-batch"})
	root := contracts.RecycleTarget{Type: "project", ID: store.Int(project["id"])}
	var apps []contracts.RecycleTarget
	for _, name := range []string{"batch-one", "batch-two"} {
		app := hit("POST", "/api/apps", 200, store.Row{"project_id": root.ID, "name": name, "repository": name})
		apps = append(apps, contracts.RecycleTarget{Type: "app", ID: store.Int(app["id"])})
	}
	input := contracts.RecycleRequest{Target: root, Selected: apps}
	input.PreviewToken = store.String(hit("POST", "/api/recycle/preview", 200, input)["token"])
	applied := recycleOK(t, s, cookie, "POST", "/api/recycle/apply", 200, input, "batch-view-apply")
	hit("POST", "/api/roles", 200, store.Row{"code": "qa-recycled", "name": "待回收角色", "scope_type": "project", "permissions": []string{"app.view"}})
	hit("DELETE", "/api/roles/qa-recycled", 204, nil)

	batches := hit("GET", "/api/recycle?view=batches", 200, nil)
	items := store.Array(batches["items"])
	if store.Int(batches["total"]) != 2 {
		t.Fatal("each batch must be listed once", batches)
	}
	var head store.Row
	for _, item := range items {
		if store.Object(item)["type"] == "project" {
			head = store.Object(item)
		}
	}
	if head == nil || store.Int(head["batch_size"]) != 3 || store.JSON(head["batch_types"]) != `[{"count":2,"type":"app"}]` {
		t.Fatal("cascade batch must be headed by the project", items)
	}
	members := hit("GET", fmt.Sprintf("/api/recycle?batch_id=%d", store.Int(applied["batch_id"])), 200, nil)
	if store.Int(members["total"]) != 3 {
		t.Fatal("batch filter must list every object in the batch", members)
	}
	if store.Int(hit("GET", "/api/recycle", 200, nil)["total"]) != 4 {
		t.Fatal("flat view must still list objects one by one")
	}
	found := hit("GET", "/api/recycle?view=batches&q="+url.QueryEscape("batch-two"), 200, nil)
	if store.Int(found["total"]) != 1 || store.Object(store.Array(found["items"])[0])["type"] != "project" {
		t.Fatal("searching a member must find its batch", found)
	}
	hit("GET", "/api/recycle?view=tree", 400, nil)
}

func TestAuditExportWorkbookIsAudited(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(c *http.Cookie, want int, path string) store.Row {
		t.Helper()
		return accountRequest(t, s, c, want, "GET", path, nil)
	}
	accountLogin(t, s, "admin", "WrongFixture1234", 401)
	logins := store.Int(hit(admin, 200, "/api/audit?object_type=login")["total"])
	book := hit(admin, 200, "/api/audit/export?object_type=login")
	content, err := base64.StdEncoding.DecodeString(store.String(book["content_base64"]))
	if err != nil || !strings.HasSuffix(store.String(book["filename"]), ".xlsx") {
		t.Fatal("export must return an xlsx workbook", err, book["filename"])
	}
	f, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := f.GetRows("操作审计")
	if err != nil || len(rows) != int(logins)+1 || rows[0][0] != "操作时间" || !slices.Contains(rows[1], "登录失败") {
		t.Fatal("workbook must hold the filtered events", err, rows)
	}
	exports := store.Array(hit(admin, 200, "/api/audit?object_type=audit")["items"])
	if len(exports) != 1 || store.Int(store.Object(store.Object(exports[0])["detail"])["count"]) != logins {
		t.Fatal("exporting the audit trail must itself be audited", exports)
	}
	hit(admin, 400, "/api/audit/export?object_type=account_import")
	hit(admin, 400, "/api/audit/export?from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z")
	viewer := workspaceUser(t, s, admin, "qa-no-audit", false)
	hit(viewer, 403, "/api/audit/export")
}

// Every audit event the server writes must have a readable label rather than the generic fallback.
func TestAuditActionsHaveLabels(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	// A literal followed by "+" is completed at run time and is matched by its full codes in the label table instead.
	literal := regexp.MustCompile(`(?:Audit|AuditContext)\("([a-z_.]+)",|(?:insertAudit|writeAudit)\([^"\n]*"([a-z_.]+)",|VALUES\(CURRENT_TIMESTAMP,\$1,'([a-z_.]+)'`)
	seen := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range literal.FindAllStringSubmatch(string(source), -1) {
			action := match[1] + match[2] + match[3]
			if !strings.Contains(action, ".") || seen[action] {
				continue
			}
			seen[action] = true
			if label := auditLabel(action, auditKind(action)); label == "其他操作" {
				t.Errorf("audit action %s has no label", action)
			}
		}
	}
	if len(seen) < 40 {
		t.Fatalf("expected to find the server's audit actions, found %d", len(seen))
	}
}

// The sign-in page shows the site name only; the release stays on /healthz for operators.
func TestAuthConfigShowsNoRelease(t *testing.T) {
	s := testServer(t)
	code, body, _ := call(t, s, "GET", "/api/auth/config", nil, nil, false)
	if code != 200 || store.String(body["site_name"]) == "" || body["version"] != nil {
		t.Fatal("登录页配置不应包含版本", code, body)
	}
}
