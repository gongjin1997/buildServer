package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func TestEnvironmentDirectoryActualDefaultsScopesAndSecrecy(t *testing.T) {
	s := testServer(t)
	a := loginTest(t, s)
	create := func(code string) int64 {
		t.Helper()
		status, r, _ := call(t, s, "POST", "/api/environments", store.Row{"name": code, "code": code, "tier": "test", "region": "qa-east"}, a, true)
		if status != 200 {
			t.Fatal(status, r)
		}
		return store.Int(r["id"])
	}
	code, tree, _ := call(t, s, "GET", "/api/product-tree", nil, a, false)
	if code != 200 || len(store.Array(tree["items"])) == 0 {
		t.Fatal("产品树不可访问", code, tree)
	}
	first, second := create("blue"), create("green")
	directory := func(id int64) string { return fmt.Sprintf("/api/environments/%d/catalog", id) }
	get := func(path string) store.Row {
		t.Helper()
		status, r, _ := call(t, s, "GET", path, nil, a, false)
		if status != 200 {
			t.Fatal(status, r)
		}
		return r
	}
	item := func(id int64, category, key string) store.Row {
		t.Helper()
		for _, v := range store.Array(get(directory(id) + "?category=" + category + "&q=" + key)["items"]) {
			r := store.Object(v)
			if r["key"] == key && store.Int(r["app_id"]) == 0 {
				return r
			}
		}
		t.Fatal("missing", key)
		return nil
	}
	put := func(id int64, row, body store.Row, expected int) store.Row {
		t.Helper()
		status, r, _ := call(t, s, "PUT", directory(id)+"/"+store.String(row["id"]), body, a, true)
		if expected != status {
			t.Fatal(expected, status, r)
		}
		return r
	}
	if get(directory(first))["total"] != float64(321) || get(directory(first) + "?category=structure")["total"] != float64(22) {
		t.Fatal("目录不完整", get(directory(first))["total"], get(directory(first) + "?category=structure")["total"])
	}
	if item(first, "request", "ENVIRONMENT")["value"] != "blue" || item(second, "request", "ENVIRONMENT_UPPER")["value"] != "GREEN" {
		t.Fatal("环境身份串用")
	}
	k := item(first, "request", "REGION")
	saved := put(first, k, store.Row{"base_version": k["version"], "enabled": true, "value": ""}, 200)
	if !store.Bool(saved["has_value"]) || saved["value"] != "" {
		t.Fatal("未区分空串与待填")
	}
	req := get(fmt.Sprintf("/api/environments/%d/resource-request", first))
	if len(store.Array(req["entries"])) != 1 {
		t.Fatal("申请登记与目录不同步")
	}
	put(second, k, store.Row{"base_version": 1, "enabled": false}, 404)
	put(first, k, store.Row{"base_version": 1, "enabled": false}, 409)
	if item(second, "request", "REGION")["value"] != "qa-east" {
		t.Fatal("另一环境被改写")
	}
	for _, key := range []string{"GAUSS_PASSWORD", "ACCESS_KEY", "OBS_SK", "OBS_AK"} {
		if get(directory(first) + "?category=runtime&q=" + key)["total"] != float64(0) {
			t.Fatal("应用敏感名不应随环境预置", key)
		}
		fields := fmt.Sprintf("/api/environments/%d/system-config", first)
		if status, _, _ := call(t, s, "POST", fields, store.Row{"key": key, "kind": "env", "enabled": false}, a, true); status != 400 {
			t.Fatal("历史敏感键可按普通项登记", key, status)
		}
		if status, r, _ := call(t, s, "POST", fields, store.Row{"key": key, "kind": "secret_env", "enabled": false}, a, true); status != 200 {
			t.Fatal("敏感项按需登记失败", key, status, r)
		}
		k := item(first, "runtime", key)
		if !store.Bool(k["secret"]) || store.Bool(k["has_value"]) {
			t.Fatal("错误的敏感占位", key)
		}
		body := store.Row{"base_version": k["version"], "enabled": true, "value": "********"}
		put(first, k, body, 400)
		body["value"] = "example-private-test"
		r := put(first, k, body, 200)
		if r["value"] != nil || !store.Bool(r["has_value"]) {
			t.Fatal("敏感值回显或丢失")
		}
	}
	export := get(fmt.Sprintf("/api/environments/%d/export", first))
	if raw := store.JSON(export); strings.Contains(raw, "example-private-test") || strings.Contains(raw, "enc:") {
		t.Fatal("导出泄露")
	}
	preview := get(fmt.Sprintf("/api/environments/%d/catalog-upgrade", first))
	if len(store.Array(preview["added"])) != 0 {
		t.Fatal("目录版本不匹配")
	}
}

func TestIndependentMigrationKeepsRenderedValuesAfterSourceEdits(t *testing.T) {
	s, svc, _, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, e := s.service(ctx, svc)
	if e != nil {
		t.Fatal(e)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "存量验证", "code": "legacy-env", "tier": "test"}, c, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	eid, nid, pid := store.Int(env["id"]), store.Int(service["namespace_id"]), store.Int(service["project_id"])
	if _, e = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1 WHERE id=$2", eid, nid); e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE environments SET isolation_status='pending',catalog_version=0 WHERE id=$1", eid); e != nil {
		t.Fatal(e)
	}
	for _, scope := range []string{"platform", "project"} {
		sid := int64(0)
		if scope == "project" {
			sid = pid
		}
		status, r, _ := call(t, s, "POST", "/api/config-sets", store.Row{"name": scope + "-qa", "scope_type": scope, "scope_id": sid, "kind": "env", "level": "default", "entries": []any{store.Row{"key": strings.ToUpper(scope), "value": "before"}}}, c, true)
		if status != 200 {
			t.Fatal(status, r)
		}
	}
	before, _, e := s.render(ctx, service, "registry.invalid/team/orders:check", 0)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.isolateExisting(ctx); e != nil {
		t.Fatal(e)
	}
	r, e := s.get(ctx, "environments", eid)
	if e != nil || r["isolation_status"] != "ready" {
		t.Fatal(r, e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE config_set_versions SET entries='[]' WHERE config_set_id IN (SELECT id FROM config_sets WHERE scope_type IN ('platform','project'))"); e != nil {
		t.Fatal(e)
	}
	after, _, e := s.render(ctx, service, "registry.invalid/team/orders:check", 0)
	if e != nil || store.Digest(before) != store.Digest(after) {
		t.Fatal("共享来源编辑影响独立环境", e)
	}
	status, listing, _ := call(t, s, "GET", fmt.Sprintf("/api/config-sets?environment_id=%d", eid), nil, c, false)
	if status != 200 || store.Int(listing["total"]) != 0 {
		t.Fatal("独立环境仍显示实时共享数据", listing)
	}
}

func TestBuildLimitAndRegistryChangeAreLive(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	put := func(version int, section store.Row, status int) {
		t.Helper()
		section["base_version"] = version
		code, r, _ := call(t, s, "PUT", "/api/system/settings", section, cookie, true)
		if code != status {
			t.Fatal(code, r)
		}
	}
	put(0, store.Row{"build": store.Row{"max_concurrent": 2}, "general": store.Row{"site_name": "新的站点"}, "registry": store.Row{"server": "old.example"}}, 200)
	for _, name := range []string{"one", "two", "three"} {
		if _, e := store.Insert(ctx, s.DB.SQL, "jobs", store.Row{"project_id": 1, "repository": name, "status": "queued", "created_at": now()}); e != nil {
			t.Fatal(e)
		}
	}
	claim := func(expect bool) {
		t.Helper()
		r, err := s.claimBuild(ctx)
		if err != nil || (r != nil) != expect {
			t.Fatal(expect, r, err)
		}
	}
	claim(true)
	claim(true)
	claim(false)
	put(1, store.Row{"build": store.Row{"max_concurrent": 1}, "registry": store.Row{"server": "new.example"}}, 200)
	claim(false)
	put(1, store.Row{"general": store.Row{"site_name": "过期更新"}}, 409)
	saved, e := s.registryAt(ctx, 1)
	if e != nil || saved.Registry.Server != "old.example" || s.current().Registry.Server != "new.example" {
		t.Fatal("仓库版本未固定", e)
	}
	put(2, store.Row{"build": store.Row{"max_concurrent": 3}}, 200)
	claim(true)
	if e := s.LoadSettings(ctx); e != nil || s.current().General.SiteName != "新的站点" || s.current().Build.MaxConcurrent != 3 {
		t.Fatal("重载结果不一致", e)
	}
}

func TestRetireAPSeedDataPreservesEnvironmentEditsAndUnitReferences(t *testing.T) {
	s, svc, _, cookie, _ := deploymentFixture(t, false)
	ctx := t.Context()
	code, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "AP 清理验证", "code": "retire-ap", "tier": "test"}, cookie, true)
	if code != 200 {
		t.Fatal(code, env)
	}
	eid := env["id"]
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	field := func(key string) int64 {
		t.Helper()
		return insertCatalogSeed(t, s, eid, apSeedDefinitions[definitionKey("runtime", key, "global")])
	}
	discard := field("MRS_KERBEROS_DOMAIN")
	publicAP := field("BDS_IAM_SECRET")
	modified := field("services.dgc.endpoint")
	referenced := field("services.dgc.instanceId")
	declared := field("services.his.epsEnv")
	exec("INSERT INTO environment_app_templates(environment_id,app_id,version,spec) SELECT $1,app_id,1,$2 FROM services WHERE id=$3", eid, store.JSON(store.Row{"required_params": []string{"services.his.epsEnv"}}), svc)
	exec("UPDATE environment_catalog SET enabled=TRUE,value_text='',version=2 WHERE id=$1", modified)
	exec("INSERT INTO unit_config_values(service_id,field_id,value_text,referenced) VALUES($1,$2,'unit value',TRUE)", svc, referenced)
	field("DWS_DBURL")
	shared, err := s.DB.One(ctx, "SELECT id,definition FROM environment_catalog WHERE environment_id=$1 AND category='runtime' AND key_name='DWS_DBURL'", eid)
	if err != nil {
		t.Fatal(err)
	}
	d := store.Object(shared["definition"])
	d["description"] = "本环境说明"
	exec("UPDATE environment_catalog SET definition=$1 WHERE id=$2", store.JSON(d), shared["id"])
	exec("UPDATE environments SET catalog_version=1 WHERE id=$1", eid)
	for i := 0; i < 2; i++ {
		if err := s.upgradeEnvironmentCatalogs(ctx); err != nil {
			t.Fatal(err)
		}
	}
	get := func(stmt string, args ...any) store.Row {
		t.Helper()
		r, e := s.DB.One(ctx, stmt, args...)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	if store.Int(get("SELECT COUNT(*) AS n FROM environment_catalog WHERE id IN ($1,$2)", discard, publicAP)["n"]) != 0 {
		t.Fatal("AP 专属铺底未清理")
	}
	for _, id := range []int64{modified, referenced, declared} {
		r := get("SELECT definition,value_text FROM environment_catalog WHERE id=$1", id)
		d := store.Object(r["definition"])
		if store.JSON(d["groups"]) != "[\"自定义\"]" || len(store.Strings(d["flows"])) != 0 || (id == modified && r["value_text"] != "") {
			t.Fatal("使用中的环境定义发生丢失")
		}
	}
	if get("SELECT value_text FROM unit_config_values WHERE service_id=$1 AND field_id=$2", svc, referenced)["value_text"] != "unit value" {
		t.Fatal("单元值丢失")
	}
	r := get("SELECT definition,version FROM environment_catalog WHERE id=$1", shared["id"])
	d = store.Object(r["definition"])
	if store.JSON(d["flows"]) != "[\"TP\"]" || store.JSON(d["groups"]) != "[\"DWS\"]" || d["description"] != "本环境说明" || store.Int(r["version"]) != 2 {
		t.Fatal("混合来源与环境说明迁移不正确", d)
	}
	if !sensitiveCatalogKeys["MRS_KERBEROS_DOMAIN"] {
		t.Fatal("停用的历史敏感键仍需脱敏")
	}
	if store.Int(get("SELECT catalog_version FROM environments WHERE id=$1", eid)["catalog_version"]) != delivery.CatalogVersion {
		t.Fatal("目录版本未升级")
	}
}
