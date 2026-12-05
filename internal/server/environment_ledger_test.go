package server

import (
	"fmt"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// The 资源台账 reads like the reference platform's 资源管理: 状态, 检测结果, 添加方式 and who created and last saved each
// resource; items without an instance and resources still missing required details are 待创建; 一键检测 checks the
// ledger's instances, all of them or the selected ones.
func TestEnvironmentLedgerFollowsResourceManagementLayout(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body any, want int) store.Row {
		t.Helper()
		code, res, _ := call(t, s, method, path, body, admin, method != "GET")
		if code != want {
			t.Fatal(method, path, code, res)
		}
		return res
	}
	env := store.Int(hit("POST", "/api/environments", store.Row{"name": "资源管理", "code": "ledger-layout", "tier": "test"}, 200)["id"])
	base := fmt.Sprintf("/api/environments/%d", env)
	redis := hit("POST", "/api/resources", store.Row{"name": "redis-cluster-test", "type": "redis", "scope_type": "environment", "scope_id": env,
		"attributes": store.Row{"host": "127.0.0.1", "port": 1}}, 200)
	// A resource named before its details are known, as 部署架构 registers one: its required endpoint is still empty.
	pending, err := store.Insert(ctx, s.DB.SQL, "resources", store.Row{"name": "etcd-test", "type": "etcd", "category": "infrastructure", "source": "deploy_arch",
		"scope_type": "environment", "scope_id": env, "description": "", "created_at": now(), "updated_at": now(), "created_by": 1})
	if err != nil {
		t.Fatal(err)
	}
	version, err := store.Insert(ctx, s.DB.SQL, "resource_versions", store.Row{"resource_id": pending, "number": 1, "attributes": "{}", "checksum": store.Digest(store.Row{}), "created_at": now(), "created_by": 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE resources SET current_version_id=$1 WHERE id=$2", version, pending); err != nil {
		t.Fatal(err)
	}
	ledger := func(query string) map[string]store.Row {
		t.Helper()
		out := map[string]store.Row{}
		for _, raw := range store.Array(hit("GET", base+"/resources?include_requirements=1&limit=100"+query, nil, 200)["items"]) {
			row := store.Object(raw)
			out[store.String(row["name"])] = row
		}
		return out
	}
	rows := ledger("")
	r, p := rows["redis-cluster-test"], rows["etcd-test"]
	if r == nil || p == nil {
		t.Fatal("台账应列出登记的资源", rows)
	}
	if r["state"] != "registered" || r["check"] != "untested" || r["source_label"] != "手工录入" || store.String(r["created_by_name"]) == "" || r["created_by_name"] != r["updated_by_name"] {
		t.Fatal("已登记资源的状态、检测结果、添加方式与创建人", r)
	}
	if p["state"] != "pending" || p["source_label"] != "部署架构" || len(store.Strings(p["missing"])) != 1 || store.Strings(p["missing"])[0] != "服务端点" {
		t.Fatal("缺少必填参数的资源应为待创建并列出待补充项", p)
	}
	// Resource items without an instance are listed by their KEY, as 待创建 with the item's source.
	slot := rows["ledger-layout-redis"]
	if slot == nil || slot["slot_key"] != "redis" || slot["state"] != "pending" || slot["source_label"] != "平台预置" {
		t.Fatal("没有实例的资源项应以 KEY 列出并为待创建", slot)
	}
	if rows["ledger-layout-cluster"] == nil {
		t.Fatal("目标集群资源项应以 KEY 列出", rows)
	}
	// The filters of the reference platform's 资源管理: 状态, 添加方式, 检测结果.
	if got := ledger("&state=pending"); got["redis-cluster-test"] != nil || got["etcd-test"] == nil || got["ledger-layout-redis"] == nil {
		t.Fatal("按状态筛选", got)
	}
	if got := ledger("&source=部署架构"); len(got) != 1 || got["etcd-test"] == nil {
		t.Fatal("按添加方式筛选", got)
	}

	// 一键检测: the selected instances, then every instance of the ledger.
	result := hit("POST", base+"/resources/check", store.Row{"ids": []any{redis["id"]}}, 200)
	items := store.Array(result["items"])
	if len(items) != 1 || store.Object(items[0])["status"] != "failed" || store.Int(store.Object(result["counts"])["failed"]) != 1 {
		t.Fatal("检测不可达的资源应为检测失败", result)
	}
	if got := ledger("&check=failed"); len(got) != 1 || got["redis-cluster-test"] == nil {
		t.Fatal("按检测结果筛选", got)
	}
	hit("POST", base+"/resources/check", store.Row{"ids": []any{999999}}, 400)
	all := hit("POST", base+"/resources/check", store.Row{}, 200)
	if len(store.Array(all["items"])) != 2 {
		t.Fatal("一键检测应检测台账中的全部资源实例", all)
	}
	for _, raw := range store.Array(all["items"]) {
		if item := store.Object(raw); item["name"] == "etcd-test" && item["status"] != "failed" {
			t.Fatal("没有服务端点的资源检测应失败", item)
		}
	}
}
