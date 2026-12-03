package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func baselineSnapshotFixture() store.Row {
	workloads, configmaps := []store.Row{}, []store.Row{}
	configmaps = append(configmaps, store.Row{"name": "production-deploy-config", "keys": []string{"application-global.properties"}, "data": store.Row{"application-global.properties": "SHARED_ENDPOINT=https://example.com/shared\n"}})
	for _, name := range []string{"orders-a", "orders-b"} {
		configmaps = append(configmaps, store.Row{"name": name + "-configmap", "keys": []string{"project", "APP_URL", "INSTANCE"}, "data": store.Row{"project": "fixture-project", "APP_URL": "https://example.com/snapshot", "INSTANCE": name}})
		workloads = append(workloads, store.Row{"name": name, "kind": "Deployment", "uid": "fixture-" + name, "replicas": 1, "imagePullSecrets": []string{"default-secret"}, "containers": []store.Row{{"name": "app", "image": "registry.example.com/team/orders:1.2.3", "repository": "orders", "organization": "team", "imagePullPolicy": "Always", "envFrom": []store.Row{{"kind": "ConfigMap", "name": name + "-configmap"}, {"kind": "Secret", "name": "runtime-secret"}}, "startupProbe": store.Row{"type": "httpGet", "port": 9080, "path": "/actuator/health", "scheme": "HTTP"}, "ports": []store.Row{{"name": "http", "containerPort": 8003}}, "resources": store.Row{"requests": store.Row{"cpu": "500m", "memory": "4Gi"}, "limits": store.Row{"cpu": "2", "memory": "4Gi"}}}}})
		workloads[len(workloads)-1]["volumes"] = []store.Row{{"name": "shared", "type": "ConfigMap", "source": "production-deploy-config"}}
		containers := workloads[len(workloads)-1]["containers"].([]store.Row)
		containers[0]["volumeMounts"] = []store.Row{{"name": "shared", "mountPath": "/app/config/application-global.properties", "subPath": "application-global.properties"}}
	}
	return store.Row{"format": "swr-cce-snapshot-v1", "sanitized": true, "collected_at": "2026-11-27T08:45:00Z", "cluster": store.Row{"name": "测试集群", "tiers": []string{"test"}}, "namespaces": []store.Row{{"name": "baseline-test", "workloads": workloads, "configmaps": configmaps, "secrets": []store.Row{{"name": "runtime-secret", "keys": []string{"DB_PASSWORD"}, "data": store.Row{"DB_PASSWORD": "never-import-secret"}}}, "services": []store.Row{}, "ingresses": []store.Row{}, "hpas": []store.Row{}}}}
}

func TestCCEBaselinePreviewApplyPreservesConfigurationAndReplays(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "基线环境", "code": "baseline-test", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	base := "/api/environments/" + store.String(env["id"])
	status, _, _ = call(t, s, "POST", base+"/system-config", store.Row{"key": "APP_URL", "kind": "env", "value": "https://example.com/operator", "enabled": true}, cookie, true)
	if status != 200 {
		t.Fatal(status)
	}
	body := store.Row{"snapshot": baselineSnapshotFixture(), "display_names": "orders 订单服务", "project_names": store.Row{"fixture-project": "铺底测试项目"}}
	count := func(table string) int64 {
		t.Helper()
		r, e := s.DB.One(ctx, "SELECT count(*) AS n FROM "+table)
		if e != nil {
			t.Fatal(e)
		}
		return store.Int(r["n"])
	}
	before := count("projects")
	status, preview, _ := call(t, s, "POST", base+"/cce-baseline/preview", body, cookie, true)
	if status != 200 || store.String(preview["preview_token"]) == "" {
		t.Fatalf("preview %d %v", status, preview)
	}
	if count("projects") != before || count("environment_baselines") != 0 {
		t.Fatal("preview wrote baseline data")
	}
	if strings.Contains(store.JSON(preview), "never-import-secret") {
		t.Fatal("secret payload leaked")
	}
	body["preview_token"] = preview["preview_token"]
	status, result, _ := call(t, s, "POST", base+"/cce-baseline/apply", body, cookie, true)
	if status != 200 || store.Int(result["id"]) <= 0 {
		t.Fatalf("apply %d %v", status, result)
	}
	app, err := s.DB.One(ctx, "SELECT id,data FROM apps WHERE name='orders'")
	if err != nil {
		t.Fatal(err)
	}
	if store.Object(app["data"])["display_name"] != "订单服务" {
		t.Fatal("application Chinese name missing")
	}
	row, err := s.DB.One(ctx, "SELECT value_text FROM environment_catalog WHERE environment_id=$1 AND key_name='APP_URL'", env["id"])
	if err != nil || row["value_text"] != "https://example.com/operator" {
		t.Fatal("existing configuration was overwritten", err)
	}
	property, err := s.DB.One(ctx, "SELECT value_text,enabled,definition FROM environment_catalog WHERE environment_id=$1 AND key_name='SHARED_ENDPOINT'", env["id"])
	if err != nil || property["value_text"] != "https://example.com/shared" || store.Bool(property["enabled"]) || !store.Bool(store.Object(property["definition"])["snapshot_file_property"]) {
		t.Fatal("file property lost its inactive file provenance", err, property)
	}
	// Observed workloads become draft units: reserved so nobody registers them twice, never released offline.
	drafts, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM services WHERE lifecycle_mode='draft' AND environment_bound=TRUE AND environment_id=$1", env["id"])
	if err != nil || count("deployments") != 0 || count("services") == 0 || store.Int(drafts["n"]) != count("services") || count("workload_targets") != count("services") {
		t.Fatal("offline baseline must register draft units without releases", err, drafts, count("services"), count("workload_targets"))
	}
	if count("namespaces") != 1 || count("project_namespaces") != 1 {
		t.Fatal("namespace registration or project assignment missing")
	}
	status, replay, _ := call(t, s, "POST", base+"/cce-baseline/apply", body, cookie, true)
	if status != 200 || !store.Bool(replay["already_applied"]) || replay["id"] != result["id"] || count("environment_baselines") != 1 {
		t.Fatal("confirmed replay must reuse receipt", status, replay)
	}
	audit, err := s.DB.One(ctx, "SELECT count(*) AS n FROM audit_logs WHERE action='environment.cce_baseline.apply'")
	if err != nil || store.Int(audit["n"]) != 1 {
		t.Fatal("duplicate/missing audit", err)
	}
	status, saved, _ := call(t, s, "GET", base+"/cce-baseline", nil, cookie, false)
	if status != 200 || len(store.Array(store.Object(store.Object(saved["baseline"])["plan"])["units"])) != 2 || strings.Contains(store.JSON(saved), "never-import-secret") {
		t.Fatal("saved baseline/secret boundary", status)
	}
	status, updated, _ := call(t, s, "PUT", base+"/app-bindings/"+store.String(app["id"])+"/template", store.Row{"base_version": 1, "workload_kind": "Deployment", "required_params": []string{}, "secret_refs": []string{}, "required_resources": []string{}, "certificate_refs": []any{}}, cookie, true)
	if status != 200 {
		t.Fatal("template edit failed", status, updated)
	}
	template, err := s.DB.One(ctx, "SELECT spec FROM environment_app_templates WHERE environment_id=$1 AND app_id=$2", env["id"], app["id"])
	if err != nil || store.Object(template["spec"])["snapshot_observations"] == nil {
		t.Fatal("normal template edit erased snapshot provenance", err)
	}
	// Import registers both observed workloads as drafts, including their workload target identity.
	registered, err := environmentUnitTargets(ctx, s.DB.SQL, store.Int(env["id"]))
	if err != nil || len(registered) != 2 {
		t.Fatalf("expected two registered targets, got %d: %v", len(registered), err)
	}
	seen := map[string]bool{}
	for _, identity := range registered {
		id := identity["id"]
		status, result, _ := call(t, s, "GET", base+"/system-config?view=unit&unit_id="+store.String(id)+"&key=INSTANCE", nil, cookie, false)
		rows := store.Array(result["items"])
		if status != 200 || len(rows) != 1 {
			t.Fatalf("unit scope HTTP %d rows=%d error=%v", status, len(rows), result["message"])
		}
		row := store.Object(rows[0])
		if row["key"] != "INSTANCE" || row["value"] != identity["name"] || row["source"] != "集群快照" {
			t.Fatal("snapshot value does not match registered workload")
		}
		seen[store.String(row["value"])] = true
	}
	if len(seen) != 2 {
		t.Fatal("sibling units shared the same snapshot value")
	}
	// A unit's list shows the unit's own values: its 集群快照 rows are read-only reference, counted and listed on request.
	unitID := store.String(registered[0]["id"])
	status, plain, _ := call(t, s, "GET", base+"/system-config?view=unit&limit=100&unit_id="+unitID, nil, cookie, false)
	_, withSnapshot, _ := call(t, s, "GET", base+"/system-config?view=unit&limit=100&snapshot=1&unit_id="+unitID, nil, cookie, false)
	if status != 200 || store.Int(plain["snapshot_count"]) == 0 || store.Int(withSnapshot["snapshot_count"]) != 0 ||
		store.Int(withSnapshot["total"]) != store.Int(plain["total"])+store.Int(plain["snapshot_count"]) {
		t.Fatal("集群快照默认不列出，snapshot=1 时列出", plain["total"], plain["snapshot_count"], withSnapshot["total"])
	}
	for _, raw := range store.Array(plain["items"]) {
		if store.Object(raw)["source"] == "集群快照" {
			t.Fatal("部署单元配置默认不列出集群快照")
		}
	}
	status, onlyGlobal, _ := call(t, s, "GET", base+"/system-config?view=global&key=INSTANCE", nil, cookie, false)
	if status != 200 {
		t.Fatal(status)
	}
	for _, row := range store.Array(onlyGlobal["items"]) {
		if store.Object(row)["key"] == "INSTANCE" {
			t.Fatal("unit observation appeared in global configuration")
		}
	}
}

func TestCCEBaselineRejectsStaleForeignAndUnprivilegedConfirmation(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	create := func(code string) store.Row {
		t.Helper()
		status, r, _ := call(t, s, "POST", "/api/environments", store.Row{"name": code, "code": code, "tier": "test"}, cookie, true)
		if status != 200 {
			t.Fatal(status, r)
		}
		return r
	}
	env, other := create("baseline-one"), create("baseline-other")
	base := "/api/environments/" + store.String(env["id"]) + "/cce-baseline"
	body := store.Row{"snapshot": baselineSnapshotFixture(), "display_names": "orders 订单服务"}
	status, preview, _ := call(t, s, "POST", base+"/preview", body, cookie, true)
	if status != 200 {
		t.Fatal(status, preview)
	}
	user := workspaceUser(t, s, cookie, "baseline-reader", false)
	for _, method := range []string{"GET", "POST"} {
		path := base
		if method == "POST" {
			path += "/preview"
		}
		status, _, _ = call(t, s, method, path, body, user, true)
		if status != 403 {
			t.Fatalf("%s must require admin, got %d", method, status)
		}
	}
	status, r, _ := call(t, s, "POST", base+"/apply", body, cookie, true)
	if status != 409 || r["code"] != "CCE_BASELINE_PREVIEW_REQUIRED" {
		t.Fatal(status, r)
	}
	body["preview_token"] = preview["preview_token"]
	status, r, _ = call(t, s, "POST", "/api/environments/"+store.String(other["id"])+"/cce-baseline/apply", body, cookie, true)
	if status != 409 || r["code"] != "CCE_BASELINE_PLAN_CHANGED" {
		t.Fatal(status, r)
	}
	second := workspaceUser(t, s, cookie, "baseline-other-admin", true)
	status, r, _ = call(t, s, "POST", base+"/apply", body, second, true)
	if status != 409 || r["code"] != "CCE_BASELINE_PLAN_CHANGED" {
		t.Fatal(status, r)
	}
	status, _, _ = call(t, s, "POST", "/api/environments/"+store.String(env["id"])+"/system-config", store.Row{"key": "NEW_VALUE", "kind": "env", "value": "operator change", "enabled": true}, cookie, true)
	if status != 200 {
		t.Fatal(status)
	}
	status, r, _ = call(t, s, "POST", base+"/apply", body, cookie, true)
	if status != 409 || r["code"] != "CCE_BASELINE_PLAN_CHANGED" {
		t.Fatal(status, r)
	}
	row, err := s.DB.One(context.Background(), "SELECT count(*) AS n FROM environment_baselines")
	if err != nil || store.Int(row["n"]) != 0 {
		t.Fatal("rejected import left writes")
	}
}

func TestCCEBaselineReusesApplicationProjectAndPreservesUserTargets(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	hit := func(path string, body store.Row) store.Row {
		t.Helper()
		status, r, _ := call(t, s, "POST", path, body, cookie, true)
		if status != 200 {
			t.Fatal(path, status, r)
		}
		return r
	}
	p := hit("/api/projects", store.Row{"name": "已有项目", "slug": "local-project"})
	hit("/api/apps", store.Row{"project_id": p["id"], "name": "orders", "repository": "existing/orders", "display_name": "人工中文名", "tier_organizations": store.Row{"test": "existing-team"}})
	env := hit("/api/environments", store.Row{"name": "基线复用", "code": "reuse-baseline", "tier": "test"})
	base := fmt.Sprintf("/api/environments/%v/cce-baseline", env["id"])
	body := store.Row{"snapshot": baselineSnapshotFixture(), "display_names": "orders 订单服务"}
	preview := hit(base+"/preview", body)
	body["preview_token"] = preview["preview_token"]
	hit(base+"/apply", body)
	row, err := s.DB.One(context.Background(), "SELECT project_id,data FROM apps WHERE name='orders'")
	if err != nil {
		t.Fatal(err)
	}
	d := store.Object(row["data"])
	if store.Int(row["project_id"]) != store.Int(p["id"]) || d["display_name"] != "人工中文名" || d["repository"] != "existing/orders" || store.Object(d["tier_organizations"])["test"] != "existing-team" {
		t.Fatal("existing app identity/config changed")
	}
	var plan map[string]any
	_ = json.Unmarshal([]byte(store.JSON(preview["plan"])), &plan)
	if len(store.Array(plan["applications"])) != 1 {
		t.Fatal("fixture app grouping")
	}
}

func TestCCEBaselineHonorsSiteSecretDefinitions(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "敏感分类", "code": "baseline-secrecy", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	base := "/api/environments/" + store.String(env["id"])
	status, r, _ := call(t, s, "POST", base+"/system-config", store.Row{"key": "CUSTOM_MARKER", "kind": "secret_env", "value": "preserve-existing-secret", "enabled": true}, cookie, true)
	if status != 200 {
		t.Fatal(status, r)
	}
	snapshot := baselineSnapshotFixture()
	ns := snapshot["namespaces"].([]store.Row)[0]
	for _, cm := range ns["configmaps"].([]store.Row) {
		if strings.HasSuffix(store.String(cm["name"]), "-configmap") {
			cm["data"].(store.Row)["CUSTOM_MARKER"] = "opaque-fixture-content-17"
			cm["keys"] = append(cm["keys"].([]string), "CUSTOM_MARKER")
		}
	}
	body := store.Row{"snapshot": snapshot, "display_names": "orders 订单服务"}
	status, preview, _ := call(t, s, "POST", base+"/cce-baseline/preview", body, cookie, true)
	if status != 200 {
		t.Fatal(status, preview)
	}
	if strings.Contains(store.JSON(preview), "opaque-fixture-content-17") {
		t.Fatal("site-sensitive value exposed by preview")
	}
	body["preview_token"] = preview["preview_token"]
	status, r, _ = call(t, s, "POST", base+"/cce-baseline/apply", body, cookie, true)
	if status != 200 {
		t.Fatal(status, r)
	}
	row, err := s.DB.One(context.Background(), "SELECT plan_json FROM environment_baselines WHERE id=$1", r["id"])
	if err != nil || strings.Contains(store.String(row["plan_json"]), "opaque-fixture-content-17") {
		t.Fatal("site-sensitive value stored in baseline JSON", err)
	}
}

func TestCCEBaselineKeepsMultipleELBsAndCertificatesUnbound(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "多入口基线", "code": "baseline-multi-elb", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	snapshot := baselineSnapshotFixture()
	ns := snapshot["namespaces"].([]store.Row)[0]
	for _, suffix := range []string{"one", "two"} {
		ns["ingresses"] = append(ns["ingresses"].([]store.Row), store.Row{"name": "entry-" + suffix, "ingressClassName": "cce", "elb": store.Row{"kubernetes.io/elb.id": "elb-" + suffix, "kubernetes.io/elb.class": "performance", "kubernetes.io/elb.port": "443", "kubernetes.io/elb.tls-certificate-ids": "cert-" + suffix}})
	}
	body := store.Row{"snapshot": snapshot, "display_names": "orders 订单服务"}
	base := "/api/environments/" + store.String(env["id"]) + "/cce-baseline"
	status, preview, _ := call(t, s, "POST", base+"/preview", body, cookie, true)
	if status != 200 {
		t.Fatal(status, preview)
	}
	body["preview_token"] = preview["preview_token"]
	status, r, _ := call(t, s, "POST", base+"/apply", body, cookie, true)
	if status != 200 {
		t.Fatal(status, r)
	}
	row, err := s.DB.One(context.Background(), "SELECT count(*) AS n FROM environment_selections WHERE environment_id=$1 AND target_type IN ('elb','elb_certificate')", env["id"])
	if err != nil || store.Int(row["n"]) != 0 {
		t.Fatal("ambiguous ELB/certificate was made an environment-wide binding", err)
	}
	row, err = s.DB.One(context.Background(), "SELECT count(*) AS n FROM resources WHERE scope_type='environment' AND scope_id=$1", env["id"])
	if err != nil || store.Int(row["n"]) != 4 {
		t.Fatal("ELB/certificate inventory missing", err)
	}
}
