package server

import (
	"encoding/base64"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/store"
)

func TestResourceWorkbookNaturalIdentityAndRedaction(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	request := func(method, path string, body store.Row) store.Row {
		t.Helper()
		status, data, _ := call(t, s, method, path, body, cookie, method != "GET")
		if status != 200 {
			t.Fatalf("%s %s: %d %v", method, path, status, data)
		}
		return data
	}
	newEnvironment := func(name string) (int64, string) {
		row := request("POST", "/api/environments", store.Row{"code": name, "name": name, "tier": "test"})
		return store.Int(row["id"]), "/api/environments/" + store.String(row["id"])
	}
	source, sourcePath := newEnvironment("source-resources")
	target, targetPath := newEnvironment("target-resources")
	sourceRegistry := request("POST", "/api/resources", store.Row{
		"name": "workbook-registry", "type": "swr", "scope_type": "environment", "scope_id": source,
		"attributes": store.Row{"server": "images.example", "username": "source-account", "password": "source-private"},
	})
	targetRegistry := request("POST", "/api/resources", store.Row{
		"name": "workbook-registry", "type": "swr", "scope_type": "environment", "scope_id": target,
		"attributes": store.Row{"server": "images.example", "username": "old-account", "password": "target-private"},
	})
	export := request("GET", sourcePath+"/config-transfer/export?view=resources&type=swr&q=workbook", nil)
	data, err := base64.StdEncoding.DecodeString(store.String(export["content_base64"]))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := configxlsx.Read(data, "resources", false)
	if err != nil || len(parsed.Rows) != 1 {
		t.Fatalf("resource export: %v %v", parsed.Rows, err)
	}
	if exported := parsed.Rows[0].Cells["属性"]; !strings.Contains(exported, "******") || strings.Contains(exported, "source-private") || strings.Contains(exported, "enc:") {
		t.Fatalf("unexpected masked attribute export %q", exported)
	}
	importSheet := func(action string, data []byte, token string, expected int) store.Row {
		t.Helper()
		status, result := uploadTestSheet(t, s, cookie, targetPath+"/config-transfer/"+action+"?view=resources", data, token)
		if status != expected {
			t.Fatalf("%s: %d %v", action, status, result)
		}
		return result
	}
	preview := importSheet("preview", data, "", 200)
	if !store.Bool(preview["can_apply"]) || store.Int(store.Object(preview["counts"])["update"]) != 1 {
		t.Fatal(preview)
	}
	if payload := store.JSON(preview["rows"]); strings.Contains(payload, "source-private") || strings.Contains(payload, "target-private") {
		t.Fatalf("preview revealed a password: %s", payload)
	}
	before := request("GET", "/api/resources/"+store.String(targetRegistry["id"]), nil)
	if store.Object(before["attributes"])["username"] != "old-account" {
		t.Fatal("preview wrote the target")
	}
	importSheet("apply", data, store.String(preview["token"]), 200)
	reveal := request("POST", "/api/resources/"+store.String(targetRegistry["id"])+"/reveal", nil)
	if attrs := store.Object(reveal["attributes"]); attrs["password"] != "target-private" || attrs["username"] != "source-account" {
		t.Fatal("target secret or imported ordinary attribute was changed incorrectly")
	}
	original := request("GET", "/api/resources/"+store.String(sourceRegistry["id"]), nil)
	if store.Int(original["version"]) != 1 {
		t.Fatal("export/import changed the source resource")
	}

	workbook, err := configxlsx.Write("resources", false, []map[string]string{
		{"资源类型": "gauss_schema", "资源名称": "sheet-schema", "上级类型": "gauss_db", "上级名称": "sheet-db", "属性": `{"database":"business","schema":"online"}`},
		{"资源类型": "gauss_db", "资源名称": "sheet-db", "依赖资源": `["gauss_cluster/sheet-cluster"]`, "属性": `{"host":"data.example","port":5432}`},
		{"资源类型": "gauss_cluster", "资源名称": "sheet-cluster", "属性": `{"servers":"node.example"}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	tree := importSheet("preview", workbook, "", 200)
	if !store.Bool(tree["can_apply"]) || store.Int(store.Object(tree["counts"])["create"]) != 3 {
		t.Fatal(tree)
	}
	applied := importSheet("apply", workbook, store.String(tree["token"]), 200)
	if store.Int(applied["applied"]) != 3 {
		t.Fatal(applied)
	}
	database := request("GET", targetPath+"/resources?type=gauss_db", nil)
	items := store.Array(database["items"])
	if len(items) != 1 {
		t.Fatal(database)
	}
	full := request("GET", "/api/resources/"+store.String(store.Object(items[0])["id"]), nil)
	deps := store.Array(full["dependencies"])
	if len(deps) != 1 || store.Object(deps[0])["name"] != "sheet-cluster" {
		t.Fatal("same-workbook dependency was not resolved", deps)
	}

	invalid, err := configxlsx.Write("resources", false, []map[string]string{
		{"资源类型": "gauss_db", "资源名称": "invalid-db", "属性": `{"host":"data.example","port":12.3}`},
		{"资源类型": "gauss_schema", "资源名称": "invalid-schema", "上级类型": "gauss_db", "上级名称": "missing-db", "属性": `{"database":"business","schema":"online"}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	errors := importSheet("preview", invalid, "", 200)
	if store.Bool(errors["can_apply"]) || store.Int(store.Object(errors["counts"])["error"]) != 2 {
		t.Fatal(errors)
	}
}

func TestResourceWorkbookNamespaceAndLinks(t *testing.T) {
	inventory := resourceTransferInventory{spaces: []store.Row{
		{"id": int64(1), "name": "test", "cluster_name": "north"}, {"id": int64(2), "name": "test", "cluster_name": "south"},
	}}
	cells := map[string]string{"资源名称": "orders-db", "作用域": "命名空间", "命名空间": "test"}
	if _, _, err := inventory.workbookKey(5, cells); err == nil {
		t.Fatal("ambiguous same-name namespaces must require a cluster")
	}
	cells["集群"] = "south"
	key, _, err := inventory.workbookKey(5, cells)
	if err != nil || key.id != 2 {
		t.Fatal(key, err)
	}
	typ, name, err := workbookDependency([]byte(`{"type":"gauss_cluster","name":"orders-db","scope":"platform"}`))
	if err != nil || typ != "platform:gauss_cluster" || name != "orders-db" {
		t.Fatal(typ, name, err)
	}
	for _, invalid := range []string{`"gauss_cluster/"`, `{"type":"gauss_cluster","name":"orders-db","scope":"outside"}`, `[1]`} {
		if _, _, err := workbookDependency([]byte(invalid)); err == nil {
			t.Fatal("invalid dependency accepted", invalid)
		}
	}
}
