package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

// An environment grant covers every namespace associated with the environment, including ones associated later,
// and a deployer sees the release records of the scope it releases to.
func TestEnvironmentGrantCoversNamespacesAndExplainsAccess(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(c *http.Cookie, method, path string, body store.Row, want int) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, c, true)
		if status != want {
			t.Fatalf("%s %s: want %d, got %d: %v", method, path, want, status, out)
		}
		return out
	}
	cluster := func(name, tier string) int64 {
		id, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": name, "server": "https://unused.invalid", "tiers": `["` + tier + `"]`,
			"auth_type": "sa_token", "credential_encrypted": "unused", "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	testCluster, prodCluster := cluster("access-test", "test"), cluster("access-prod", "prod")
	env := hit(admin, "POST", "/api/environments", store.Row{"name": "联调权限", "code": "access-sit", "tier": "test", "selections": store.Row{"cluster": testCluster}}, 200)["id"]
	prod := hit(admin, "POST", "/api/environments", store.Row{"name": "生产权限", "code": "access-prod", "tier": "prod", "selections": store.Row{"cluster": prodCluster}}, 200)["id"]
	namespace := func(clusterID int64, envID any, name string) int64 {
		return store.Int(hit(admin, "POST", "/api/namespaces", store.Row{"cluster_id": clusterID, "environment_id": envID, "name": name}, 200)["id"])
	}
	apps := namespace(testCluster, env, "apps")
	user := workspaceUser(t, s, admin, "env-deployer", false)
	uid := hit(user, "GET", "/api/auth/me", nil, 200)["id"]
	grant := func(role, scope string, target any, want int) store.Row {
		t.Helper()
		return hit(admin, "POST", "/api/bindings", store.Row{"subject_id": uid, "role": role, "scope_type": scope, "scope_id": target}, want)
	}
	perms := func(id int64) []string {
		t.Helper()
		for _, raw := range store.Array(hit(user, "GET", "/api/auth/me", nil, 200)["namespaces"]) {
			if row := store.Object(raw); store.Int(row["id"]) == id {
				return store.Strings(row["perms"])
			}
		}
		return nil
	}
	hit(user, "GET", "/api/deployments", nil, 403)
	deployer := grant("deployer", "environment", env, 200)
	if got := perms(apps); !slices.Contains(got, "service.deploy") || !slices.Contains(got, "deploy.view") || slices.Contains(got, "service.rollback") {
		t.Fatal("环境授权应覆盖环境内的命名空间，且部署员可查看发布记录", got)
	}
	workers := namespace(testCluster, env, "workers")
	if !slices.Contains(perms(workers), "service.operate") {
		t.Fatal("后关联的命名空间应自动纳入环境授权")
	}
	hit(user, "GET", "/api/deployments", nil, 200)
	hit(user, "GET", "/api/users/"+store.String(uid)+"/access", nil, 403)

	// Wrong scopes, retired roles and production-only roles on test environments are refused.
	grant("developer", "environment", env, 400)
	grant("config_admin", "global", 0, 400)
	grant("production_deployer", "environment", env, 400)
	grant("deployer", "environment", 999999, 404)

	list := hit(admin, "GET", "/api/bindings?scope_type=environment&user_id="+store.String(uid), nil, 200)
	row := store.Object(store.Array(list["items"])[0])
	if row["scope_name"] != "联调权限" || store.Int(row["namespace_count"]) != 2 || row["status"] != "active" || !slices.Contains(store.Strings(row["capabilities"]), "查看发布记录") {
		t.Fatal("授权列表应显示环境名称、覆盖的命名空间与能力", row)
	}

	// A production environment: the production deployer adds production releases there; a deployer grant on the
	// same environment still needs production grants for operations, and the access summary says so.
	payments := namespace(prodCluster, prod, "payments")
	grant("production_deployer", "environment", prod, 200)
	grant("deployer", "environment", prod, 200)
	if got := perms(payments); !slices.Contains(got, "service.deploy") || !slices.Contains(got, "production.deploy") || slices.Contains(got, "service.operate") {
		t.Fatal("生产环境的发布须持有生产部署授权，运维仍需生产运维授权", got)
	}
	summary := hit(user, "GET", "/api/account/access", nil, 200)
	if store.Bool(summary["platform_admin"]) || len(store.Array(summary["grants"])) != 3 {
		t.Fatal("访问概览应列出全部有效授权", summary)
	}
	var production store.Row
	for _, raw := range store.Array(summary["grants"]) {
		if g := store.Object(raw); g["role"] == "deployer" && g["scope_name"] == "生产权限" {
			production = g
		}
	}
	if production == nil || !store.Bool(production["production"]) || !store.Bool(production["effective"]) {
		t.Fatal("生产环境的部署员授权缺失", summary)
	}
	if blocked := store.Strings(production["production_blocked"]); !slices.Contains(blocked, "运维部署单元（重启、中止滚动）") || slices.Contains(blocked, "发布部署单元") {
		t.Fatal("访问概览应指出生产环境中还缺哪些生产授权", blocked)
	}
	if other := hit(admin, "GET", "/api/users/"+store.String(uid)+"/access", nil, 200); store.Digest(other["grants"]) != store.Digest(summary["grants"]) {
		t.Fatal("平台管理员查看的访问概览应与本人一致")
	}

	hit(admin, "DELETE", "/api/bindings/"+store.String(deployer["id"]), nil, 204)
	if got := perms(apps); slices.Contains(got, "service.deploy") {
		t.Fatal("撤销环境授权后应失去命名空间权限", got)
	}
}

// The grant form previews exactly what a grant would create, grants one role on several targets at once and renews
// or revokes grants in batches with an audit entry for each.
func TestGrantPreviewMultipleTargetsAndBatchActions(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(c *http.Cookie, method, path string, body store.Row, want int) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, c, true)
		if status != want {
			t.Fatalf("%s %s: want %d, got %d: %v", method, path, want, status, out)
		}
		return out
	}
	alpha := hit(admin, "POST", "/api/projects", store.Row{"name": "甲项目", "slug": "grant-alpha"}, 200)["id"]
	beta := hit(admin, "POST", "/api/projects", store.Row{"name": "乙项目", "slug": "grant-beta"}, 200)["id"]
	first := hit(admin, "POST", "/api/users", store.Row{"username": "grant-first", "password": "SyntheticGrant1234"}, 200)["id"]
	second := hit(admin, "POST", "/api/users", store.Row{"username": "grant-second", "password": "SyntheticGrant1234"}, 200)["id"]
	hit(admin, "POST", "/api/bindings", store.Row{"subject_id": first, "role": "developer", "scope_type": "project", "scope_id": alpha}, 200)
	body := store.Row{"subject_ids": []any{first, second}, "role": "developer", "scope_type": "project", "scope_ids": []any{alpha, beta}, "preview": true}
	preview := hit(admin, "POST", "/api/bindings", body, 200)
	skipped := store.Array(preview["skipped"])
	if !store.Bool(preview["preview"]) || store.Int(preview["created"]) != 3 || len(skipped) != 1 || store.Object(skipped[0])["scope_name"] != "甲项目" {
		t.Fatal("预检应列出将创建与已存在的授权", preview)
	}
	if count, _ := s.DB.One(t.Context(), "SELECT COUNT(*) AS n FROM role_bindings WHERE role='developer'"); store.Int(count["n"]) != 1 {
		t.Fatal("预检不能写入授权")
	}
	delete(body, "preview")
	created := hit(admin, "POST", "/api/bindings", body, 200)
	ids := store.Array(created["ids"])
	if store.Int(created["created"]) != 3 || len(ids) != 3 {
		t.Fatal("应一次为两个账号在两个项目授权", created)
	}
	hit(admin, "POST", "/api/bindings", body, 409)

	soon := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	hit(admin, "POST", "/api/bindings/batch", store.Row{"action": "renew", "ids": ids, "expires_at": soon}, 200)
	renewed := hit(admin, "POST", "/api/bindings/batch", store.Row{"action": "renew", "ids": ids, "days": 30}, 200)
	if store.Int(renewed["updated"]) != 3 {
		t.Fatal("续期应逐条延长", renewed)
	}
	row, err := s.DB.One(t.Context(), "SELECT expires_at FROM role_bindings WHERE id=$1", ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if expiry, err := time.Parse(time.RFC3339, store.String(row["expires_at"])); err != nil || expiry.Before(time.Now().Add(31*24*time.Hour)) || expiry.After(time.Now().Add(33*24*time.Hour)) {
		t.Fatal("续期应从原到期时间起延长 30 天", expiry)
	}
	hit(admin, "POST", "/api/bindings/batch", store.Row{"action": "renew", "ids": ids}, 400)
	hit(admin, "POST", "/api/bindings/batch", store.Row{"action": "renew", "ids": ids, "days": 30, "expires_at": soon}, 400)
	adminGrant, err := s.DB.One(t.Context(), "SELECT id FROM role_bindings WHERE role='platform_admin' AND revoked_at IS NULL ORDER BY id LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	revoked := hit(admin, "POST", "/api/bindings/batch", store.Row{"action": "revoke", "ids": append(slices.Clone(ids), adminGrant["id"])}, 200)
	if store.Int(revoked["updated"]) != 3 || !strings.Contains(store.JSON(revoked["skipped"]), "平台管理员") {
		t.Fatal("批量撤销应跳过平台管理员身份", revoked)
	}
	audit := hit(admin, "GET", "/api/audit?object_type=binding&object_id="+store.String(ids[1]), nil, 200)
	actions := []string{}
	for _, raw := range store.Array(audit["items"]) {
		actions = append(actions, store.String(store.Object(raw)["action"]))
	}
	if !slices.Contains(actions, "binding.revoke") || !slices.Contains(actions, "binding.update") || !slices.Contains(actions, "binding.create") {
		t.Fatal("批量操作应逐条审计", actions)
	}
	user := workspaceUser(t, s, admin, "grant-outsider", false)
	hit(user, "POST", "/api/bindings/batch", store.Row{"action": "revoke", "ids": ids}, 403)
	hit(user, "GET", "/api/bindings/candidates", nil, 403)
}
