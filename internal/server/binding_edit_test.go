package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

// grantFixture is a small platform to grant on: two projects with an application, a test environment with two
// namespaces, a production environment with one namespace, and two accounts.
type grantFixture struct {
	s                *Server
	admin            *http.Cookie
	alpha, beta      int64
	orders           int64
	env, prod        int64
	nsA, nsB, nsProd int64
	first, second    int64
	hit              func(cookie *http.Cookie, method, path string, body store.Row, want int) store.Row
	count            func(where string, args ...any) int64
	audits           func(id any) []store.Row
	bindingRow       func(id any) store.Row
}

func newGrantFixture(t *testing.T) *grantFixture {
	t.Helper()
	s := testServer(t)
	f := &grantFixture{s: s, admin: loginTest(t, s)}
	ctx := t.Context()
	f.hit = func(cookie *http.Cookie, method, path string, body store.Row, want int) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, cookie, true)
		if status != want {
			t.Fatalf("%s %s: want %d, got %d: %v", method, path, want, status, out)
		}
		return out
	}
	f.count = func(where string, args ...any) int64 {
		t.Helper()
		row, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM role_bindings WHERE "+where, args...)
		if err != nil {
			t.Fatal(err)
		}
		return store.Int(row["n"])
	}
	f.audits = func(id any) []store.Row {
		t.Helper()
		out := []store.Row{}
		for _, raw := range store.Array(f.hit(f.admin, "GET", fmt.Sprintf("/api/audit?object_type=binding&object_id=%v", id), nil, 200)["items"]) {
			out = append(out, store.Object(raw))
		}
		return out
	}
	f.bindingRow = func(id any) store.Row {
		t.Helper()
		row, err := s.DB.One(ctx, "SELECT * FROM role_bindings WHERE id=$1", id)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	admin := f.admin
	cluster := func(name, tier string) int64 {
		id, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": name, "server": "https://unused.invalid", "tiers": `["` + tier + `"]`,
			"auth_type": "sa_token", "credential_encrypted": "unused", "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	testCluster, prodCluster := cluster("edit-test", "test"), cluster("edit-prod", "prod")
	f.alpha = store.Int(f.hit(admin, "POST", "/api/projects", store.Row{"name": "甲项目", "slug": "edit-alpha"}, 200)["id"])
	f.beta = store.Int(f.hit(admin, "POST", "/api/projects", store.Row{"name": "乙项目", "slug": "edit-beta"}, 200)["id"])
	f.orders = store.Int(f.hit(admin, "POST", "/api/apps", store.Row{"project_id": f.alpha, "name": "orders", "repository": "orders"}, 200)["id"])
	f.env = store.Int(f.hit(admin, "POST", "/api/environments", store.Row{"name": "联调", "code": "edit-sit", "tier": "test", "selections": store.Row{"cluster": testCluster}}, 200)["id"])
	f.prod = store.Int(f.hit(admin, "POST", "/api/environments", store.Row{"name": "生产", "code": "edit-prod", "tier": "prod", "selections": store.Row{"cluster": prodCluster}}, 200)["id"])
	namespace := func(clusterID, envID int64, name string) int64 {
		return store.Int(f.hit(admin, "POST", "/api/namespaces", store.Row{"cluster_id": clusterID, "environment_id": envID, "name": name}, 200)["id"])
	}
	f.nsA, f.nsB, f.nsProd = namespace(testCluster, f.env, "edit-a"), namespace(testCluster, f.env, "edit-b"), namespace(prodCluster, f.prod, "edit-pay")
	f.first = store.Int(f.hit(admin, "POST", "/api/users", store.Row{"username": "grant-one", "password": "SyntheticGrant1234"}, 200)["id"])
	f.second = store.Int(f.hit(admin, "POST", "/api/users", store.Row{"username": "grant-two", "password": "SyntheticGrant1234"}, 200)["id"])
	return f
}

func bindingAuditActions(rows []store.Row) []string {
	out := []string{}
	for _, row := range rows {
		out = append(out, store.String(row["action"]))
	}
	return out
}

// One grant can give several roles at once, each on its own kind of target: project roles on projects, release roles
// on environments with limits, production-only roles on production environments and platform-wide roles. The preview
// runs the whole grant, skips what the accounts already hold (naming the role) and writes nothing.
func TestMultiRoleGrant(t *testing.T) {
	f := newGrantFixture(t)
	hit, admin := f.hit, f.admin
	hit(admin, "POST", "/api/bindings", store.Row{"subject_id": f.first, "role": "developer", "scope_type": "project", "scope_id": f.alpha}, 200)
	before := f.count("TRUE")
	body := store.Row{"subject_ids": []any{f.first, f.second}, "note": "上线支持", "grants": []any{
		store.Row{"role": "developer", "scope_type": "project", "scope_ids": []any{f.alpha, f.beta}},
		store.Row{"role": "deployer", "scope_type": "environment", "scope_ids": []any{f.env}, "limits": store.Row{"namespace_ids": []any{f.nsA}, "app_ids": []any{f.orders}}},
		store.Row{"role": "production_deployer", "scope_type": "environment", "scope_ids": []any{f.prod}},
		store.Row{"role": "auditor", "scope_type": "global"},
	}, "preview": true}
	preview := hit(admin, "POST", "/api/bindings", body, 200)
	skipped := store.Array(preview["skipped"])
	// 2 accounts × (2 projects + 1 environment + 1 production environment + the platform) less the developer grant on 甲项目.
	if !store.Bool(preview["preview"]) || store.Int(preview["created"]) != 9 || len(skipped) != 1 {
		t.Fatal("预检应按账号 × 角色 × 对象计数并跳过已有授权", preview)
	}
	if item := store.Object(skipped[0]); item["role"] != "developer" || item["role_name"] != "开发者" || item["scope_type"] != "project" ||
		item["scope_name"] != "甲项目" || store.Int(item["subject_id"]) != f.first {
		t.Fatal("跳过项应写明角色与对象", item)
	}
	if f.count("TRUE") != before {
		t.Fatal("预检不能写入授权")
	}
	delete(body, "preview")
	created := hit(admin, "POST", "/api/bindings", body, 200)
	ids := store.Array(created["ids"])
	if store.Int(created["created"]) != 9 || len(ids) != 9 || len(store.Array(created["skipped"])) != 1 {
		t.Fatal("应一次创建 9 条授权", created)
	}
	if f.count("role='deployer' AND scope_type='environment' AND scope_id=$1 AND limits_key<>'' AND note='上线支持'", f.env) != 2 ||
		f.count("role='production_deployer' AND scope_type='environment' AND scope_id=$1", f.prod) != 2 ||
		f.count("role='auditor' AND scope_type='global' AND scope_id=0") != 2 || f.count("role='developer'") != 4 {
		t.Fatal("各角色应按各自的范围与限定写入")
	}
	for _, id := range ids {
		if actions := bindingAuditActions(f.audits(id)); !slices.Contains(actions, "binding.create") {
			t.Fatal("每条新授权都应审计", id, actions)
		}
	}
	if status, out, _ := call(t, f.s, "POST", "/api/bindings", body, admin, true); status != 409 || !strings.Contains(store.String(out["detail"]), "这些角色授权") {
		t.Fatal("全部已存在时应提示冲突", status, out)
	}

	// The whole request is refused when one role does not fit: nothing of it is written.
	before = f.count("TRUE")
	status, out, _ := call(t, f.s, "POST", "/api/bindings", store.Row{"subject_ids": []any{f.second}, "grants": []any{
		store.Row{"role": "project_viewer", "scope_type": "project", "scope_ids": []any{f.alpha}},
		store.Row{"role": "production_operator", "scope_type": "environment", "scope_ids": []any{f.env}},
	}}, admin, true)
	if status != 400 || !strings.Contains(store.String(out["detail"]), "只能授予生产环境") || f.count("TRUE") != before {
		t.Fatal("仅生产角色授予非生产环境应整批拒绝", status, out)
	}
	for _, bad := range []store.Row{
		{"subject_ids": []any{f.second}, "role": "developer", "grants": []any{store.Row{"role": "auditor", "scope_type": "global"}}},
		{"subject_ids": []any{f.second}, "grants": []any{}},
		{"subject_ids": []any{f.second}, "grants": []any{store.Row{"role": "auditor", "scope_type": "global", "subject_id": f.first}}},
		{"subject_ids": []any{f.second}, "grants": []any{store.Row{"role": "developer", "scope_type": "project", "scope_ids": []any{f.alpha}},
			store.Row{"role": "developer", "scope_type": "project", "scope_ids": []any{f.beta}}}},
		{"subject_ids": []any{f.second}, "grants": []any{store.Row{"role": "namespace_viewer", "scope_type": "project", "scope_ids": []any{f.alpha}}}},
		{"subject_ids": []any{f.second}, "grants": []any{store.Row{"role": "config_admin", "scope_type": "global"}}},
	} {
		hit(admin, "POST", "/api/bindings", bad, 400)
	}
	hit(admin, "POST", "/api/bindings", store.Row{"subject_ids": []any{f.second}, "grants": []any{store.Row{"role": "developer", "scope_type": "project", "scope_ids": []any{999999}}}}, 404)

	// At most 20 roles and 500 grants per request.
	many := []any{}
	for range 21 {
		many = append(many, store.Row{"role": "auditor", "scope_type": "global"})
	}
	if status, out, _ := call(t, f.s, "POST", "/api/bindings", store.Row{"subject_ids": []any{f.second}, "grants": many}, admin, true); status != 400 || !strings.Contains(store.String(out["detail"]), "20 个角色") {
		t.Fatal("一次最多授予 20 个角色", status, out)
	}
	projects := []any{}
	for i := range 50 {
		id, err := store.Insert(t.Context(), f.s.DB.SQL, "projects", store.Row{"name": fmt.Sprintf("批量项目%02d", i), "slug": fmt.Sprintf("bulk-%02d", i), "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		projects = append(projects, id)
	}
	accounts := []any{f.first, f.second, f.first + 100, f.first + 101, f.first + 102, f.first + 103}
	status, out, _ = call(t, f.s, "POST", "/api/bindings", store.Row{"subject_ids": accounts, "preview": true, "grants": []any{
		store.Row{"role": "developer", "scope_type": "project", "scope_ids": projects},
		store.Row{"role": "project_viewer", "scope_type": "project", "scope_ids": projects},
	}}, admin, true)
	if status != 400 || !strings.Contains(store.String(out["detail"]), "500 条") {
		t.Fatal("账号 × 角色 × 对象合计超过 500 条应拒绝", status, out)
	}

	// The older single-role body still works and reports skipped combinations with the role.
	again := hit(admin, "POST", "/api/bindings", store.Row{"subject_ids": []any{f.first, f.second}, "role": "auditor", "scope_type": "global", "scope_id": 0, "preview": true}, 200)
	if store.Int(again["created"]) != 0 || len(store.Array(again["skipped"])) != 2 || store.Object(store.Array(again["skipped"])[0])["role_name"] != "全局只读" {
		t.Fatal("单角色写法的预检应照旧", again)
	}
}

// Editing a grant can change its role, scope and limits as well as its expiry and note; the account stays. The new
// grant is checked like a new one, the change is audited with readable values, an active duplicate is a conflict and
// a revoked or expired duplicate is taken over.
func TestEditGrantRoleScopeAndLimits(t *testing.T) {
	f := newGrantFixture(t)
	hit, admin, ctx := f.hit, f.admin, t.Context()
	grant := func(body store.Row) int64 {
		t.Helper()
		body["subject_id"] = f.first
		return store.Int(hit(admin, "POST", "/api/bindings", body, 200)["id"])
	}
	edit := func(id int64, body store.Row, want int) store.Row {
		t.Helper()
		return hit(admin, "PUT", fmt.Sprintf("/api/bindings/%d", id), body, want)
	}
	changes := func(out store.Row) map[string][2]string {
		result := map[string][2]string{}
		for _, raw := range store.Array(out["changes"]) {
			change := store.Object(raw)
			result[store.String(change["field"])] = [2]string{store.String(change["from"]), store.String(change["to"])}
		}
		return result
	}
	id := grant(store.Row{"role": "developer", "scope_type": "project", "scope_id": f.alpha, "note": "构建支持"})
	original := f.bindingRow(id)

	// Preview: the effect without writing.
	move := store.Row{"role": "deployer", "scope_type": "environment", "scope_id": f.env, "limits": store.Row{"namespace_ids": []any{f.nsA}, "app_ids": []any{f.orders}}}
	moveBody := func(extra store.Row) store.Row {
		out := store.Clone(move)
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	preview := edit(id, moveBody(store.Row{"preview": true}), 200)
	got := changes(preview)
	if !store.Bool(preview["preview"]) || store.Int(preview["id"]) != id || got["role"] != [2]string{"开发者", "部署员"} ||
		got["scope"] != [2]string{"项目 · 甲项目", "环境 · 联调"} || got["limits"] != [2]string{"", "命名空间 edit-a · 应用 orders"} {
		t.Fatal("预检应列出角色、范围与限定的变化", preview)
	}
	if row := f.bindingRow(id); row["role"] != "developer" || len(f.audits(id)) != 1 {
		t.Fatal("预检不能写入", row)
	}

	// Validation follows the grant rules.
	for _, bad := range []store.Row{
		{"role": "production_deployer", "scope_type": "environment", "scope_id": f.env},
		{"role": "namespace_viewer", "scope_type": "environment", "scope_id": f.env, "limits": store.Row{"app_ids": []any{f.orders}}},
		{"role": "deployer", "scope_type": "project", "scope_id": f.alpha},
		{"role": "config_admin", "scope_type": "global"},
		{"role": "no-such-role"},
		{"role": "deployer", "scope_type": "environment", "scope_id": f.prod, "limits": store.Row{"namespace_ids": []any{f.nsA}}},
		{"role": "deployer", "scope_type": "environment"},
		{"subject_id": f.second},
		{"owner": "x"},
	} {
		edit(id, bad, 400)
	}
	edit(id, store.Row{"role": "deployer", "scope_type": "environment", "scope_id": 999999}, 404)
	edit(id, store.Row{"role": "platform_admin", "scope_type": "global"}, 403)
	outsider := workspaceUser(t, f.s, admin, "grant-editor-outsider", false)
	hit(outsider, "PUT", fmt.Sprintf("/api/bindings/%d", id), store.Row{"note": "x"}, 403)

	// Apply: the same grant now releases orders in edit-a of 联调; granter and grant time stay.
	applied := edit(id, moveBody(nil), 200)
	row := f.bindingRow(id)
	if store.Int(applied["id"]) != id || applied["replaced_id"] != nil || row["role"] != "deployer" || row["scope_type"] != "environment" ||
		store.Int(row["scope_id"]) != f.env || store.String(row["limits_key"]) == "" || row["created_by"] != original["created_by"] ||
		row["created_at"] != original["created_at"] || row["note"] != "构建支持" {
		t.Fatal("修改应在原授权上生效", applied, row)
	}
	list := hit(admin, "GET", fmt.Sprintf("/api/bindings?binding_id=%d", id), nil, 200)
	if item := store.Object(store.Array(list["items"])[0]); item["role_name"] != "部署员" || !strings.Contains(store.String(item["limits_text"]), "应用 orders") {
		t.Fatal("列表应显示修改后的角色与限定", item)
	}
	update := f.audits(id)[0]
	detail := store.Object(update["detail"])
	if update["action"] != "binding.update" || store.JSON(detail["changed_fields"]) != `["limits","role","scope"]` || detail["role"] != "deployer" ||
		detail["scope_name"] != "联调" || !strings.Contains(store.JSON(detail["changes"]), "项目 · 甲项目") {
		t.Fatal("审计应记录角色、范围与限定的前后值", update)
	}
	// Nothing to change: no write, no audit.
	if same := edit(id, moveBody(nil), 200); len(store.Array(same["changes"])) != 0 || len(f.audits(id)) != 2 {
		t.Fatal("未修改时不应写入或审计", same)
	}

	// Expiry and note alone keep working, also on a namespace grant moved to another namespace.
	soon := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	renewed := edit(id, store.Row{"expires_at": soon, "note": "续期"}, 200)
	if got := changes(renewed); got["expires_at"][1] != soon || got["note"] != [2]string{"构建支持", "续期"} {
		t.Fatal("有效期与说明照旧可改", renewed)
	}
	scoped := grant(store.Row{"role": "namespace_viewer", "scope_type": "namespace", "scope_id": f.nsA})
	if got := changes(edit(scoped, store.Row{"scope_id": f.nsB}, 200)); got["scope"] != [2]string{"命名空间 · edit-test / edit-a", "命名空间 · edit-test / edit-b"} {
		t.Fatal("只改对象时保留作用域", got)
	}

	// An active grant with the same identity is a conflict.
	viewer := grant(store.Row{"role": "namespace_viewer", "scope_type": "environment", "scope_id": f.env})
	if status, out, _ := call(t, f.s, "PUT", fmt.Sprintf("/api/bindings/%d", id), store.Row{"role": "namespace_viewer", "limits": nil}, admin, true); status != 409 ||
		store.String(out["detail"]) != "该账号已有相同的授权" {
		t.Fatal("与有效授权相同应冲突", status, out)
	}

	// A revoked grant with the same identity is taken over: it is active again with the edited values, the edited
	// grant is revoked, and both are audited.
	old := grant(store.Row{"role": "project_viewer", "scope_type": "project", "scope_id": f.beta, "note": "旧授权"})
	hit(admin, "DELETE", fmt.Sprintf("/api/bindings/%d", old), nil, 204)
	takeover := store.Row{"role": "project_viewer", "scope_type": "project", "scope_id": f.beta, "limits": nil, "note": "迁移到乙项目"}
	if out := edit(id, moveBody(store.Row{"preview": true, "role": "project_viewer", "scope_type": "project", "scope_id": f.beta, "limits": nil}), 200); store.Int(out["id"]) != old ||
		store.Int(out["replaced_id"]) != id || f.bindingRow(old)["revoked_at"] == nil {
		t.Fatal("预检应说明将恢复已撤销的同一授权", out)
	}
	moved := edit(id, takeover, 200)
	survivor, replaced := f.bindingRow(old), f.bindingRow(id)
	if store.Int(moved["id"]) != old || store.Int(moved["replaced_id"]) != id || survivor["revoked_at"] != nil || replaced["revoked_at"] == nil ||
		survivor["note"] != "迁移到乙项目" || survivor["expires_at"] != replaced["expires_at"] || survivor["created_by"] != original["created_by"] ||
		survivor["created_at"] != original["created_at"] || f.count("subject_id=$1 AND revoked_at IS NULL AND role='project_viewer'", f.first) != 1 {
		t.Fatal("应接管已撤销的同一授权并撤销原授权", moved, survivor, replaced)
	}
	survivorAudit, replacedAudit := f.audits(old)[0], f.audits(id)[0]
	if survivorAudit["action"] != "binding.update" || store.Int(store.Object(survivorAudit["detail"])["replaces"]) != id ||
		replacedAudit["action"] != "binding.revoke" || store.Int(store.Object(replacedAudit["detail"])["replaced_by"]) != old ||
		!strings.Contains(store.JSON(store.Object(replacedAudit["detail"])["changes"]), "部署员") {
		t.Fatal("接管时两条授权都应审计并互相指向", survivorAudit, replacedAudit)
	}
	edit(id, store.Row{"note": "已撤销"}, 404)

	// An expired grant with the same identity is taken over the same way.
	if _, err := f.s.DB.Exec(ctx, "UPDATE role_bindings SET expires_at=$2 WHERE id=$1", viewer, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if out := edit(scoped, store.Row{"scope_type": "environment", "scope_id": f.env}, 200); store.Int(out["id"]) != viewer || store.Int(out["replaced_id"]) != scoped ||
		f.bindingRow(viewer)["expires_at"] != nil {
		t.Fatal("应接管已过期的同一授权", out)
	}

	// Retired roles: their grants keep the expiry and note edits, but cannot move.
	retired, err := store.Insert(ctx, f.s.DB.SQL, "role_bindings", store.Row{"subject_type": "user", "subject_id": f.second, "role": "config_admin",
		"scope_type": "global", "scope_id": 0, "created_at": now(), "note": ""})
	if err != nil {
		t.Fatal(err)
	}
	edit(retired, store.Row{"note": "保留查看"}, 200)
	edit(retired, store.Row{"role": "config_admin", "scope_type": "global", "limits": store.Row{"namespace_ids": []any{f.nsA}}}, 400)
	edit(retired, store.Row{"role": "auditor"}, 200)

	// The platform administrator identity stays on the account page.
	adminGrant, err := f.s.DB.One(ctx, "SELECT id FROM role_bindings WHERE role='platform_admin' AND revoked_at IS NULL ORDER BY id LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	edit(store.Int(adminGrant["id"]), store.Row{"role": "auditor"}, 400)
}
