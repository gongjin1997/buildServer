package server

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/store"
)

// The 资源台账 has no Kafka and no Nginx 网关, and MQS is MQS like the reference platform's MQS (2026-12-07): MQS TCP
// 地址, 区域路由 and 区域, no RocketMQ NameServer or access keys. Kafka/Nginx resources and items an environment kept from
// before are neither listed, exported nor imported, and snapshot results no longer offer a Kafka endpoint.
func TestResourceLedgerHasNoKafkaOrNginxAndMQSIsMQS(t *testing.T) {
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
	retired := map[string]bool{"kafka": true, "kafka_app": true, "nginx": true}

	catalog := hit("GET", "/api/resource-types", nil, 200)
	mqs := store.Object(store.Object(catalog["types"])["mqs"])
	attrs := store.Object(mqs["attributes"])
	if mqs["label"] != "MQS" || len(attrs) != 3 || attrs["servers"] == nil || attrs["destination_dc"] == nil || attrs["destination_zone"] == nil {
		t.Fatal("MQS 应按参考平台只登记 TCP 地址、区域路由与区域", mqs)
	}
	if strings.Contains(strings.ToLower(store.JSON(catalog)), "rocketmq") {
		t.Fatal("资源类型与输出键说明不应再出现 RocketMQ")
	}
	keys := store.Object(catalog["config_keys"])
	for typ := range retired {
		if keys[typ] != nil {
			t.Fatal("Kafka、Nginx 不应再有资源输出键", typ, keys[typ])
		}
	}
	found := false
	for _, raw := range store.Array(keys["mqs"]) {
		if key := store.Object(raw); key["key_name"] == "MQS_SERVER" {
			found = key["source_fields"] == "servers" && key["description"] == "MQS TCP 地址"
		}
	}
	if !found {
		t.Fatal("MQS_SERVER 取自 MQS TCP 地址", keys["mqs"])
	}

	env := store.Int(hit("POST", "/api/environments", store.Row{"name": "无 Kafka", "code": "no-kafka", "tier": "test"}, 200)["id"])
	base := fmt.Sprintf("/api/environments/%d", env)
	// An MQS address carries its port; 区域路由 and 区域 default to HCS and GREEN like the reference platform.
	hit("POST", "/api/resources", store.Row{"name": "erp-mqs", "type": "mqs", "scope_type": "environment", "scope_id": env,
		"attributes": store.Row{"servers": "mqs.example"}}, 400)
	created := hit("POST", "/api/resources", store.Row{"name": "erp-mqs", "type": "mqs", "scope_type": "environment", "scope_id": env,
		"attributes": store.Row{"servers": "192.0.2.1:9776;192.0.2.2:9776"}}, 200)
	if a := store.Object(hit("GET", "/api/resources/"+store.String(created["id"]), nil, 200)["attributes"]); a["destination_dc"] != "HCS" || a["destination_zone"] != "GREEN" {
		t.Fatal("MQS 区域路由与区域应取参考平台默认值", a)
	}

	// Kafka and Nginx resources and items left from before 2026-12-07.
	for _, r := range [][2]string{{"kafka", "legacy-kafka"}, {"kafka_app", "legacy-kafka-app"}, {"nginx", "legacy-nginx"}} {
		id, err := store.Insert(ctx, s.DB.SQL, "resources", store.Row{"name": r[1], "type": r[0], "category": "infrastructure", "source": "manual",
			"scope_type": "environment", "scope_id": env, "description": "", "created_at": now(), "updated_at": now(), "created_by": 1})
		if err != nil {
			t.Fatal(err)
		}
		version, err := store.Insert(ctx, s.DB.SQL, "resource_versions", store.Row{"resource_id": id, "number": 1, "attributes": `{"servers":"192.0.2.9:9092"}`,
			"checksum": store.Digest(store.Row{"servers": "192.0.2.9:9092"}), "created_at": now(), "created_by": 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.Exec(ctx, "UPDATE resources SET current_version_id=$1 WHERE id=$2", version, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec(ctx, "UPDATE environments SET required_resources=$1 WHERE id=$2",
		`[{"type":"kafka","name":"orders"},"nginx",{"type":"redis","name":"cache"}]`, env); err != nil {
		t.Fatal(err)
	}
	for key, name := range map[string]string{"kafka/orders": "orders", "nginx": "no-kafka-nginx"} {
		if _, err := s.DB.Exec(ctx, "INSERT INTO environment_resource_slots(environment_id,requirement,name,source) VALUES($1,$2,$3,'环境预置')", env, key, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ensureResourceSlots(ctx); err != nil {
		t.Fatal(err)
	}
	ledger := hit("GET", base+"/resources?include_requirements=1&limit=200", nil, 200)
	names := map[string]bool{}
	for _, raw := range store.Array(ledger["items"]) {
		row := store.Object(raw)
		names[store.String(row["name"])] = true
		if retired[store.String(row["type"])] {
			t.Fatal("资源台账不应列出 Kafka、Nginx", row)
		}
	}
	if !names["erp-mqs"] || !names["cache"] || !names["no-kafka-mqs"] || names["orders"] || names["no-kafka-nginx"] || names["legacy-kafka"] {
		t.Fatal("资源台账照常列出其他资源与资源项，不列 Kafka、Nginx", names)
	}
	for _, raw := range store.Array(hit("GET", fmt.Sprintf("/api/resources?environment_id=%d&limit=200", env), nil, 200)["items"]) {
		if row := store.Object(raw); retired[store.String(row["type"])] {
			t.Fatal("资源列表不应列出 Kafka、Nginx", row)
		}
	}
	export := hit("GET", base+"/config-transfer/export?view=resources", nil, 200)
	data, err := base64.StdEncoding.DecodeString(store.String(export["content_base64"]))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := configxlsx.Read(data, "resources", false)
	if err != nil {
		t.Fatal(err)
	}
	exported := map[string]bool{}
	for _, row := range parsed.Rows {
		exported[row.Cells["资源类型"]] = true
	}
	if exported["kafka"] || exported["kafka_app"] || exported["nginx"] || !exported["mqs"] {
		t.Fatal("资源台账导出不含 Kafka、Nginx", exported)
	}

	// A workbook from before still lists Kafka and Nginx: those rows are skipped, the others import.
	workbook, err := configxlsx.Write("resources", false, []map[string]string{
		{"资源类型": "kafka", "资源名称": "sheet-kafka", "属性": `{"brokers":"192.0.2.9:9092"}`},
		{"资源类型": "nginx", "资源名称": "sheet-nginx", "属性": `{"servers":"192.0.2.9:80"}`},
		{"资源类型": "mqs", "资源名称": "sheet-mqs", "属性": `{"servers":"192.0.2.3:9776","destination_dc":"HCS","destination_zone":"GREEN"}`},
	})
	if err != nil {
		t.Fatal(err)
	}
	status, preview := uploadTestSheet(t, s, admin, base+"/config-transfer/preview?view=resources", workbook, "")
	if status != 200 || !store.Bool(preview["can_apply"]) || store.Int(store.Object(preview["counts"])["create"]) != 1 || store.Int(store.Object(preview["counts"])["skip"]) != 2 {
		t.Fatal("导入应跳过 Kafka、Nginx 行并导入其他行", status, preview)
	}
	for _, raw := range store.Array(preview["rows"]) {
		row := store.Object(raw)
		if row["action"] == "skip" && !strings.Contains(store.String(row["message"]), "不在资源台账中使用") {
			t.Fatal("跳过的行应说明原因", row)
		}
	}

	// Snapshot results recorded before 2026-12-07 offered a Kafka endpoint.
	result := store.Row{"counts": store.Row{}, "actions": []any{}, "discovered_middleware": []any{
		store.Row{"key": "kafka/192.0.2.9:9092", "type": "kafka", "name": "kafka-192-0-2-9-9092", "endpoint": "192.0.2.9:9092"},
		store.Row{"key": "mqs/192.0.2.3:9776", "type": "mqs", "name": "mqs-192-0-2-3-9776", "endpoint": "192.0.2.3:9776"},
	}}
	if _, err = store.Insert(ctx, s.DB.SQL, "environment_baselines", store.Row{"environment_id": env, "source_digest": "legacy", "plan_json": "{}",
		"result_json": store.JSON(result), "created_by": 1, "created_at": now()}); err != nil {
		t.Fatal(err)
	}
	stored := store.Object(store.Object(hit("GET", base+"/cce-baseline", nil, 200)["baseline"])["result"])
	if list := store.Array(stored["discovered_middleware"]); len(list) != 1 || store.Object(list[0])["type"] != "mqs" {
		t.Fatal("集群快照不应再给出 Kafka 端点候选", stored["discovered_middleware"])
	}
}
