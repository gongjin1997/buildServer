package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

// A grant can be limited within an environment: to some namespaces, and for releasing and approving to some
// applications. A limited 部署员 releases only those applications' units in those namespaces; a limited 审批员 sees and
// approves only those applications' releases; views stay namespace-wide.
func TestGrantLimitsNarrowReleaseAndApproval(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := context.Background()
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, res, _ := call(t, s, method, path, body, admin, true)
		if code != want {
			t.Fatal(method, path, code, res)
		}
		return res
	}
	env := hit("POST", "/api/environments", store.Row{"name": "限定授权", "code": "grant-limits", "tier": "test"}, 200)
	proj := hit("POST", "/api/projects", store.Row{"name": "限定项目", "slug": "grant-limits"}, 200)
	other := hit("POST", "/api/projects", store.Row{"name": "其他项目", "slug": "grant-other"}, 200)
	orders := hit("POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "orders", "repository": "orders"}, 200)
	billing := hit("POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "billing", "repository": "billing"}, 200)
	audit := hit("POST", "/api/apps", store.Row{"project_id": other["id"], "name": "audit", "repository": "audit"}, 200)
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: https://10.0.0.1:6443\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	cluster := hit("POST", "/api/clusters", store.Row{"name": "limit-cluster", "kubeconfig": kubeYAML, "tiers": []string{"test"}}, 200)
	ns1 := hit("POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "environment_id": env["id"], "name": "limit-a", "tier": "test"}, 200)
	ns2 := hit("POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "environment_id": env["id"], "name": "limit-b", "tier": "test"}, 200)
	unit := func(app, ns store.Row, name string) int64 {
		id, err := store.Insert(ctx, s.DB.SQL, "services", store.Row{"name": name, "project_id": app["project_id"], "app_id": app["id"], "namespace_id": ns["id"],
			"environment_id": env["id"], "environment_bound": true, "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	ordersA, billingA, ordersB, auditA := unit(orders, ns1, "orders-a"), unit(billing, ns1, "billing-a"), unit(orders, ns2, "orders-b"), unit(audit, ns1, "audit-a")
	deployerCookie := workspaceUser(t, s, admin, "limited-deployer", false)
	approverCookie := workspaceUser(t, s, admin, "limited-approver", false)
	userID := func(name string) int64 {
		row, err := s.DB.One(ctx, "SELECT id FROM users WHERE username=$1", name)
		if err != nil {
			t.Fatal(err)
		}
		return store.Int(row["id"])
	}
	deployer, approver := userID("limited-deployer"), userID("limited-approver")

	// Validation.
	hit("POST", "/api/bindings", store.Row{"subject_id": deployer, "role": "project_viewer", "scope_type": "project", "scope_id": proj["id"], "limits": store.Row{"app_ids": []any{orders["id"]}}}, 400)
	hit("POST", "/api/bindings", store.Row{"subject_id": deployer, "role": "namespace_viewer", "scope_type": "environment", "scope_id": env["id"], "limits": store.Row{"app_ids": []any{orders["id"]}}}, 400)
	hit("POST", "/api/bindings", store.Row{"subject_id": deployer, "role": "deployer", "scope_type": "environment", "scope_id": env["id"], "limits": store.Row{"namespace_ids": []any{999999}}}, 400)

	// 部署员 on the environment, only namespace limit-a and only the orders application.
	hit("POST", "/api/bindings", store.Row{"subject_id": deployer, "role": "deployer", "scope_type": "environment", "scope_id": env["id"],
		"limits": store.Row{"namespace_ids": []any{ns1["id"]}, "app_ids": []any{orders["id"]}}}, 200)
	// 环境审批员 on the environment for the whole 限定项目 project, and separately for the audit application.
	hit("POST", "/api/bindings", store.Row{"subject_id": approver, "role": "namespace_approver", "scope_type": "environment", "scope_id": env["id"],
		"limits": store.Row{"project_ids": []any{proj["id"]}}}, 200)
	hit("POST", "/api/bindings", store.Row{"subject_id": approver, "role": "namespace_approver", "scope_type": "environment", "scope_id": env["id"],
		"limits": store.Row{"app_ids": []any{audit["id"]}}}, 200)
	// The same limits again is a duplicate.
	hit("POST", "/api/bindings", store.Row{"subject_id": approver, "role": "namespace_approver", "scope_type": "environment", "scope_id": env["id"],
		"limits": store.Row{"app_ids": []any{audit["id"]}}}, 409)

	list := hit("GET", fmt.Sprintf("/api/bindings?user_id=%d", deployer), nil, 200)
	row := store.Object(store.Array(list["items"])[0])
	if !strings.Contains(store.String(row["limits_text"]), "命名空间 limit-a") || !strings.Contains(store.String(row["limits_text"]), "应用 orders") ||
		strings.Contains(store.JSON(row["capabilities"]), "登记") {
		t.Fatal("授权列表应说明限定范围，且不再列出被去掉的能力", row)
	}

	load := func(id int64) *access.Principal {
		t.Helper()
		user, err := s.get(ctx, "users", id)
		if err != nil {
			t.Fatal(err)
		}
		p, err := access.LoadFrom(ctx, s.DB.SQL, user)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := load(deployer)
	check := func(p *access.Principal, ns store.Row, app store.Row, code string) bool {
		return p.ForApp(store.Int(ns["id"]), store.Int(app["id"]), store.Int(app["project_id"]), code, "")
	}
	if !check(p, ns1, orders, "service.deploy") || check(p, ns1, billing, "service.deploy") || check(p, ns2, orders, "service.deploy") {
		t.Fatal("受限部署员只能发布 limit-a 中 orders 的单元")
	}
	if !p.In("namespace", store.Int(ns1["id"]), "namespace.view") || p.In("namespace", store.Int(ns2["id"]), "namespace.view") || p.In("namespace", store.Int(ns1["id"]), "service.create") {
		t.Fatal("受限授权只保留所选命名空间的查看权限，不授予登记等其他权限")
	}
	// The unit page flags follow the same rule.
	flag := func(cookie any, id int64) bool {
		t.Helper()
		code, res, _ := call(t, s, "GET", fmt.Sprintf("/api/services/%d", id), nil, deployerCookie, false)
		if code != 200 {
			return false
		}
		return store.Bool(store.Object(res["permissions"])["service.deploy"])
	}
	if !flag(nil, ordersA) || flag(nil, billingA) || flag(nil, ordersB) {
		t.Fatal("单元页的发布按钮应只对 limit-a 的 orders 单元可用")
	}

	a := load(approver)
	if !check(a, ns1, orders, "deploy.approve") || !check(a, ns2, billing, "deploy.approve") || !check(a, ns1, audit, "deploy.approve") {
		t.Fatal("审批员应能审批限定项目与限定应用的发布")
	}
	// Pending releases: the approvals inbox lists those the limited approver may decide.
	release := func(service int64, app store.Row, ns store.Row) int64 {
		id, err := store.Insert(ctx, s.DB.SQL, "deployments", store.Row{"project_id": app["project_id"], "app_id": app["id"], "service_id": service,
			"namespace_id": ns["id"], "kind": "deploy", "status": "pending_approval", "environment": "test", "image": "registry.invalid/x:1",
			"created_by": deployer, "created_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	keep, skip := release(ordersA, orders, ns1), int64(0)
	otherProject := hit("POST", "/api/projects", store.Row{"name": "无关项目", "slug": "grant-none"}, 200)
	stranger := hit("POST", "/api/apps", store.Row{"project_id": otherProject["id"], "name": "stranger", "repository": "stranger"}, 200)
	skip = release(unit(stranger, ns1, "stranger-a"), stranger, ns1)
	auditRelease := release(auditA, audit, ns1)
	code, inbox, _ := call(t, s, "GET", "/api/deployments?attention=approvals", nil, approverCookie, false)
	ids := map[int64]bool{}
	for _, raw := range store.Array(inbox["items"]) {
		ids[store.Int(store.Object(raw)["id"])] = true
	}
	if code != 200 || !ids[keep] || !ids[auditRelease] || ids[skip] {
		t.Fatal("待审批列表应只包含限定项目与限定应用的发布", code, inbox)
	}
	if code, _, _ := call(t, s, "POST", fmt.Sprintf("/api/deployments/%d/reject", skip), store.Row{"comment": "不在授权范围"}, approverCookie, true); code != 403 {
		t.Fatal("不应能处理限定范围外的发布", code)
	}
}
