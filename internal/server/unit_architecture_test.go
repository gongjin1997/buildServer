package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// XAC binds a deployment unit to the resource itself: a resource update reaches every unit that follows it, while
// an explicit version still pins. A unit's 部署架构 can be copied to the other units of its application, and the
// overview counts how complete the environment's 部署架构 is.
func TestUnitArchitectureFollowsResourcesAndCopiesToSiblings(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, res, _ := call(t, s, method, path, body, admin, true)
		if code != want {
			t.Fatal(method, path, code, res)
		}
		return res
	}
	env := hit("POST", "/api/environments", store.Row{"name": "部署架构", "code": "arch-follow", "tier": "test"}, 200)
	proj := hit("POST", "/api/projects", store.Row{"name": "架构项目", "slug": "arch-follow"}, 200)
	app := hit("POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "orders", "repository": "orders"}, 200)
	other := hit("POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "billing", "repository": "billing"}, 200)
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: https://10.0.0.1:6443\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	cluster := hit("POST", "/api/clusters", store.Row{"name": "arch-cluster", "kubeconfig": kubeYAML, "tiers": []string{"test"}}, 200)
	ns := hit("POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "environment_id": env["id"], "name": "arch-ns", "tier": "test"}, 200)
	hit("POST", "/api/projects/"+store.String(proj["id"])+"/namespaces", store.Row{"namespace_id": ns["id"]}, 200)
	hit("PUT", "/api/namespaces/"+store.String(ns["id"])+"/profile", store.Row{"profile": store.Row{"defaults": store.Row{"replicas": 1}}}, 200)
	eid := store.String(env["id"])
	unit := func(appID any, name string) int64 {
		return createEnvironmentUnit(t, s, admin, eid, store.Row{"project_id": proj["id"], "app_id": appID, "namespace_id": ns["id"], "name": name}, store.Row{"mode": "managed", "replicas": 1})
	}
	source, sibling, foreign := unit(app["id"], "orders-a"), unit(app["id"], "orders-b"), unit(other["id"], "billing-a")
	resource := func(name, typ string, attrs store.Row) store.Row {
		return hit("POST", "/api/resources", store.Row{"name": name, "scope_type": "environment", "scope_id": env["id"], "type": typ, "attributes": attrs}, 200)
	}
	redis := resource("redis-cluster-sit15", "redis", store.Row{"host": "redis-a.test", "port": "6379"})
	etcd := resource("etcd-sit15", "etcd", store.Row{"endpoints": "https://etcd.test:2379"})
	endpoint := resource("orders-api", "endpoint", store.Row{"name": "API", "url": "https://api.test"})
	base := "/api/environments/" + eid + "/units/"
	detail := func(id int64) store.Row { return hit("GET", fmt.Sprintf("%s%d", base, id), nil, 200) }
	binding := func(id int64, typ string) store.Row {
		for _, raw := range store.Array(detail(id)["bindings"]) {
			if b := store.Object(raw); b["type"] == typ {
				return b
			}
		}
		return nil
	}

	// The source follows redis and pins etcd; the sibling has its own endpoint binding.
	src := detail(source)
	hit("PUT", fmt.Sprintf("%s%d", base, source), store.Row{"base_version": src["version"], "attributes": store.Row{"appId": "0505", "opAccount": "op_orders", "templateRenterScope": "0,1"},
		"bindings": []any{store.Row{"resource_id": redis["id"], "follow": true}, store.Row{"resource_id": etcd["id"], "version": 1}}}, 200)
	sib := detail(sibling)
	hit("PUT", fmt.Sprintf("%s%d", base, sibling), store.Row{"base_version": sib["version"], "bindings": []any{store.Row{"resource_id": endpoint["id"], "version": 1}}}, 200)
	if d := detail(source); d["cluster_name"] != "arch-cluster" || d["namespace_name"] != "arch-ns" {
		t.Fatal("部署架构的 cce_cluster 与 namespace 行需要单元所在位置", d["cluster_name"], d["namespace_name"])
	}
	if b := binding(source, "redis"); b == nil || store.Bool(b["pinned"]) || store.Int(b["version"]) != 1 {
		t.Fatal("跟随资源的绑定不应固定版本", b)
	}
	if b := binding(source, "etcd"); b == nil || !store.Bool(b["pinned"]) {
		t.Fatal("显式版本的绑定应固定", b)
	}
	// A resource update reaches the following binding; the pinned one stays.
	update := func(r store.Row, typ string, attrs store.Row) {
		t.Helper()
		hit("PUT", "/api/resources/"+store.String(r["id"]), store.Row{"name": r["name"], "type": typ, "scope_type": "environment", "scope_id": env["id"], "base_version": 1, "attributes": attrs}, 200)
	}
	if _, err := s.DB.Exec(t.Context(), "UPDATE resources SET check_status='success' WHERE id IN ($1,$2)", redis["id"], endpoint["id"]); err != nil {
		t.Fatal(err)
	}
	update(redis, "redis", store.Row{"host": "redis-b.test", "port": "6379"})
	update(etcd, "etcd", store.Row{"endpoints": "https://etcd-b.test:2379"})
	if b := binding(source, "redis"); store.Int(b["version"]) != 2 {
		t.Fatal("资源更新后跟随的绑定应使用新版本", b)
	}
	if b := binding(source, "etcd"); store.Int(b["version"]) != 1 {
		t.Fatal("固定的绑定不应随资源更新", b)
	}
	// A check of the old connection details no longer describes the resource; an untouched resource keeps its check.
	for id, want := range map[any]string{redis["id"]: "", endpoint["id"]: "success"} {
		if row, err := s.DB.One(t.Context(), "SELECT check_status FROM resources WHERE id=$1", id); err != nil || row["check_status"] != want {
			t.Fatal("资源连接信息变化后应重置检测状态", id, row, err)
		}
	}
	// Checking a following binding at the version the page loaded before the update asks for a refresh.
	if code, res, _ := call(t, s, "POST", fmt.Sprintf("%s%d/bindings/%v/check", base, source, redis["id"]), store.Row{"version": 1}, admin, true); code != http.StatusConflict ||
		!strings.Contains(store.JSON(res), "资源已更新") {
		t.Fatal("跟随的绑定在资源更新后应提示刷新再检测", code, res)
	}

	// Copy the source's 部署架构 to its sibling and to a unit of another application.
	copied := hit("POST", fmt.Sprintf("%s%d/architecture/copy", base, source), store.Row{"targets": []any{sibling, foreign}, "info": true, "resources": true}, 200)
	if store.Int(copied["updated"]) != 1 || !strings.Contains(store.JSON(copied["skipped"]), "不属于同一应用") {
		t.Fatal("只应复制到同一应用的部署单元", copied)
	}
	after := detail(sibling)
	types := []string{}
	for _, raw := range store.Array(after["bindings"]) {
		types = append(types, store.String(store.Object(raw)["type"]))
	}
	slices.Sort(types)
	if attrs := store.Object(after["own_attributes"]); attrs["appId"] != "0505" || attrs["opAccount"] != "op_orders" || attrs["containerType"] != "cce" ||
		strings.Join(types, ",") != "endpoint,etcd,redis" {
		t.Fatal("同应用单元应得到部署单元信息与 XAC 关联资源，并保留自身的其他绑定", attrs, types)
	}
	if b := binding(sibling, "redis"); store.Bool(b["pinned"]) {
		t.Fatal("复制后应保持跟随资源", b)
	}
	if b := binding(sibling, "etcd"); !store.Bool(b["pinned"]) || store.Int(b["version"]) != 1 {
		t.Fatal("复制后应保留固定版本", b)
	}
	hit("POST", fmt.Sprintf("%s%d/architecture/copy", base, source), store.Row{"targets": []any{sibling}}, 400)
	viewer := workspaceUser(t, s, admin, "arch-viewer", false)
	if code, _, _ := call(t, s, "POST", fmt.Sprintf("%s%d/architecture/copy", base, source), store.Row{"targets": []any{sibling}, "info": true}, viewer, true); code != http.StatusForbidden {
		t.Fatal("非平台管理员不能复制部署架构", code)
	}

	// The 部署架构 of an image-only (纳管) unit can be recorded before takeover; other unit settings still wait for it.
	svc, err := s.service(t.Context(), foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(t.Context(), "UPDATE service_revisions SET spec_json=$1 WHERE id=$2", `{"mode":"image_only","target":{"name":"billing","container":"app"}}`, svc["current_revision_id"]); err != nil {
		t.Fatal(err)
	}
	imageOnly := detail(foreign)
	kafka := resource("kafka-sit15", "kafka", store.Row{"brokers": "kafka.test:9092"})
	kafkaApp := hit("POST", "/api/resources", store.Row{"name": "billing-kafka", "scope_type": "environment", "scope_id": env["id"], "type": "kafka_app",
		"parent_id": kafka["id"], "attributes": store.Row{"name": "billing"}}, 200)
	hit("PUT", fmt.Sprintf("%s%d", base, foreign), store.Row{"base_version": imageOnly["version"], "attributes": store.Row{"appId": "0606", "containerType": "cce"},
		"bindings": []any{store.Row{"resource_id": redis["id"], "follow": true}, store.Row{"resource_id": kafkaApp["id"], "follow": true}}}, 200)
	hit("PUT", fmt.Sprintf("%s%d", base, foreign), store.Row{"base_version": store.Int(imageOnly["version"]) + 1, "origin_du": "billing"}, 409)
	if attrs := store.Object(detail(foreign)["own_attributes"]); attrs["appId"] != "0606" {
		t.Fatal("纳管单元应可登记部署单元信息", attrs)
	}
	if code, res, _ := call(t, s, "POST", fmt.Sprintf("%s%d/bindings/%v/check", base, foreign, redis["id"]), store.Row{"version": 2}, admin, true); code != http.StatusOK || res["status"] == nil {
		t.Fatal("纳管单元登记的绑定应可检测", code, res)
	}
	// A resource has one status: the other units following the same version show this check and its message.
	checked := binding(foreign, "redis")
	if b := binding(source, "redis"); b["check_status"] != checked["check_status"] || b["check_message"] != checked["check_message"] || b["check_status"] == "untested" {
		t.Fatal("同一资源版本的检测结果应在各单元一致", b, checked)
	}

	overview := hit("GET", "/api/environments/"+eid+"/overview", nil, 200)
	arch := store.Object(overview["architecture"])
	if store.Int(arch["units"]) != 3 || store.Int(arch["info_complete"]) != 2 || store.Int(arch["resources_complete"]) != 0 ||
		store.Int(store.Object(arch["missing"])["redis"]) != 0 || store.Int(store.Object(arch["missing"])["kafka"]) != 2 || store.Int(store.Object(arch["missing"])["kafka_app"]) != 2 {
		t.Fatal("概览应统计部署架构完成度", arch)
	}
}
