package server

import (
	"fmt"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func insertCatalogSeed(t *testing.T, s *Server, env any, d store.Row) int64 {
	t.Helper()
	if d == nil {
		t.Fatal("缺少升级夹具的源定义")
	}
	id, err := store.Insert(t.Context(), s.DB.SQL, "environment_catalog", store.Row{
		"environment_id": env, "category": d["category"], "key_name": d["key"], "level": d["level"], "definition": store.JSON(d),
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCatalogUpgradeRemovesUnusedSeedsFromEveryOldVersion(t *testing.T) {
	s := testServer(t)
	ctx := t.Context()
	cookie := loginTest(t, s)
	envs := []int64{}
	for _, version := range []int{0, 1, 2, 3} {
		status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"code": fmt.Sprintf("catalog-v%d", version), "name": "目录迁移", "tier": "test"}, cookie, true)
		if status != 200 {
			t.Fatal(status, env)
		}
		eid := store.Int(env["id"])
		envs = append(envs, eid)
		legacy := indexCatalogDefinitions(delivery.RetiredEnvironmentCatalog)
		if version <= 2 {
			legacy = indexCatalogDefinitions(delivery.RetiredEnvironmentCatalog, delivery.RetiredAnalyticsCatalog)
		}
		if version <= 1 {
			legacy = indexCatalogDefinitions(delivery.RetiredEnvironmentCatalog, delivery.RetiredAnalyticsCatalog, delivery.APSeedCatalog)
		}
		// Build an actual pre-34 environment, before adding the earlier version's seed definitions.
		if _, err := s.DB.Exec(ctx, "DELETE FROM environment_catalog WHERE environment_id=$1 AND category='request' AND key_name NOT IN ('REGION','ENVIRONMENT','ENVIRONMENT_UPPER')", eid); err != nil {
			t.Fatal(err)
		}
		for _, d := range legacy {
			insertCatalogSeed(t, s, eid, d)
		}
		state := "ready"
		if version == 0 {
			state = "pending"
		}
		if _, err := s.DB.Exec(ctx, "UPDATE environments SET catalog_version=$1,isolation_status=$2 WHERE id=$3", version, state, eid); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := s.Bootstrap(ctx); err != nil {
			t.Fatal(err)
		}
		for version, eid := range envs {
			row, err := s.DB.One(ctx, `SELECT e.catalog_version,e.isolation_status,(SELECT COUNT(*) FROM environment_catalog c WHERE c.environment_id=e.id) AS total
				FROM environments e WHERE e.id=$1`, eid)
			if err != nil || store.Int(row["catalog_version"]) != delivery.CatalogVersion || store.Int(row["total"]) != 254 || row["isolation_status"] != "ready" {
				t.Fatal(version, row, err)
			}
		}
	}
}

func TestCatalogUpgradeKeepsLocalStateAndHistoricalReferences(t *testing.T) {
	s, sid, _, cookie, _ := deploymentFixture(t, false)
	ctx := t.Context()
	svc, err := s.service(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "catalog-history", "name": "目录历史", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	eid, nid, aid := env["id"], svc["namespace_id"], svc["app_id"]
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(table string, fields store.Row) int64 {
		t.Helper()
		id, err := store.Insert(ctx, s.DB.SQL, table, fields)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec("UPDATE namespaces SET environment_id=$1 WHERE id=$2", eid, nid)
	// Schema 40 seeds some keys the old catalog had retired; an environment from before it had only the legacy rows.
	// APIGW_HOST is a runtime key of every environment since Schema 51, so its runtime row stays; the legacy request row
	// below is what such an environment had besides.
	exec("DELETE FROM environment_catalog WHERE environment_id=$1 AND key_name IN ('JWT_PRIVATEKEY','JWT_PUBLICKEY','JWT_SIGNKEY')", eid)
	ids := map[string]int64{}
	for _, key := range []string{"DATASOURCE_URL", "SERVER_PORT", "OBS_SK", "OBS_BUCKETNAME", "TLS_VERIFY_CERT", "TLS_ENABLE", "IAM_HOST", "DOMAINNAME_IAM", "OBS_ENDPOINT", "IAM_LOGIN", "JWT_PRIVATEKEY", "STARLING_ENV", "IAM_ENDPOINT", "SA_GET_USER_URL", "OVERRIDE_SENSITIVE_FIELD_LIST_DEFAULT", "GAUSS_PASSWORD", "cae.apig.host", "SERVER_SSL_ENABLED", "EDM_SITE", "STARLING_REGION", "ACCESS_KEY", "HIS_APP_CREDENTIAL", "JWT_PUBLICKEY", "JWT_SIGNKEY"} {
		ids[key] = insertCatalogSeed(t, s, eid, unusedSeedDefinitions[definitionKey("runtime", key, "global")])
	}
	custom := store.Clone(unusedSeedDefinitions[definitionKey("runtime", "log4j2.content", "global")])
	custom["groups"], custom["description"] = []string{"自定义"}, "专用日志设置"
	insertCatalogSeed(t, s, eid, custom)
	ids["APIGW_HOST"] = insertCatalogSeed(t, s, eid, unusedSeedDefinitions[definitionKey("request", "APIGW_HOST", "global")])
	ids["containerType"] = insertCatalogSeed(t, s, eid, unusedSeedDefinitions[definitionKey("architecture", "containerType", "application")])
	exec("UPDATE environment_catalog SET value_text='' WHERE id=$1", ids["DATASOURCE_URL"])
	exec("UPDATE environment_catalog SET value_text='8080' WHERE id=$1", ids["SERVER_PORT"])
	cipher, err := s.Box.Encrypt("test-only")
	if err != nil {
		t.Fatal(err)
	}
	exec("UPDATE environment_catalog SET ciphertext=$1 WHERE id=$2", cipher, ids["OBS_SK"])
	exec("UPDATE environment_catalog SET bindings=$1 WHERE id=$2", `[{"id":1,"type":"obs"}]`, ids["OBS_BUCKETNAME"])
	exec("UPDATE environment_catalog SET locked=TRUE WHERE id=$1", ids["TLS_VERIFY_CERT"])
	exec("UPDATE environment_catalog SET enabled=TRUE WHERE id=$1", ids["TLS_ENABLE"])
	exec("UPDATE environment_catalog SET usage_scoped=TRUE WHERE id=$1", ids["IAM_HOST"])
	exec("UPDATE environment_catalog SET version=2 WHERE id=$1", ids["DOMAINNAME_IAM"])
	exec("UPDATE environment_catalog SET app_id=$1,level='application' WHERE id=$2", aid, ids["OBS_ENDPOINT"])
	exec("INSERT INTO unit_config_values(service_id,field_id,enabled,referenced) VALUES($1,$2,FALSE,TRUE)", sid, ids["IAM_LOGIN"])
	exec("INSERT INTO environment_requests(environment_id,entries,version,updated_by,updated_at) VALUES($1,$2,1,1,CURRENT_TIMESTAMP)", eid, `[{"key":"APIGW_HOST","value":"test-only"}]`)
	exec("UPDATE environment_profiles SET required_params=$1 WHERE namespace_id=$2", `["STARLING_ENV"]`, nid)
	platformTemplate := insert("workload_templates", store.Row{"name": "历史模板", "draft": "{}", "version": 1})
	platformVersion := insert("workload_template_versions", store.Row{"template_id": platformTemplate, "number": 1, "definition": `{"parameters":[{"name":"iam","source":"IAM_ENDPOINT"}]}`})
	appTemplate := store.JSON(store.Row{"secret_refs": []string{"JWT_PRIVATEKEY"}, "workload_template_version_id": platformVersion})
	exec("INSERT INTO environment_app_templates(environment_id,app_id,version,spec) VALUES($1,$2,1,$3)", eid, aid, appTemplate)
	// These keys occur only in previous revisions, copied layers, preset history or snapshots.
	revision := insert("service_revisions", store.Row{"service_id": sid, "number": 2, "spec_json": `{"required_params":["SA_GET_USER_URL"]}`, "secret_versions_json": `{"GAUSS_PASSWORD":1}`, "created_at": now()})
	set := insert("config_sets", store.Row{"scope_type": "service", "scope_id": sid, "name": "旧配置", "kind": "env", "created_at": now(), "updated_at": now(), "deleted_at": now()})
	insert("config_set_versions", store.Row{"config_set_id": set, "number": 1, "entries": `[{"key":"OVERRIDE_SENSITIVE_FIELD_LIST_DEFAULT"}]`, "checksum": "fixture", "created_at": now()})
	param := insert("parameter_sets", store.Row{"scope_type": "namespace", "scope_id": nid, "updated_at": now()})
	insert("parameter_versions", store.Row{"set_id": param, "number": 1, "entries": `[{"key":"SERVER_SSL_ENABLED"}]`, "inherit_enabled": false, "created_at": now()})
	exec("INSERT INTO environment_inherited(environment_id,family,source_id,payload) VALUES($1,'config',1,$2)", eid, `{"kind":"env","entries":[{"key":"EDM_SITE"}]}`)
	preset := insert("environment_presets", store.Row{"name": "历史预置", "profile_template": "{}", "default_config_sets": "[]", "created_at": now(), "updated_at": now()})
	insert("preset_versions", store.Row{"preset_id": preset, "number": 1, "snapshot": `{"profile_template":{"applications":{"1":{"required_params":["STARLING_REGION"]}}}}`, "created_at": now()})
	insert("preset_versions", store.Row{"preset_id": preset, "number": 2, "snapshot": `{}`, "created_at": now()})
	deployment := insert("deployments", store.Row{"project_id": svc["project_id"], "service_id": sid, "namespace_id": nid, "image": "registry.invalid/test:v1", "status": "success", "revision_id": revision, "created_at": now()})
	previousArtifact := insert("app_config_artifacts", store.Row{"app_id": aid, "version": "v1", "digest": "historical-fixture", "manifest": `{"sensitive_refs":["JWT_SIGNKEY"]}`, "content_encrypted": cipher})
	exec(`INSERT INTO deployment_manifests(deployment_id,service_id,inputs,objects,checksum,created_at)
		VALUES($1,$2,$3,$4,'fixture',CURRENT_TIMESTAMP)`, deployment, sid,
		store.JSON(store.Row{"config_artifact_version_id": previousArtifact}), `[{"kind":"ConfigMap","data":{"app.properties":"value=${ACCESS_KEY:default}"}}]`)
	artifact := insert("app_config_artifacts", store.Row{"app_id": aid, "version": "v2", "digest": "fixture", "manifest": `{"sensitive_refs":["JWT_PUBLICKEY"]}`, "content_encrypted": cipher})
	exec("UPDATE services SET config_artifact_version_id=$1 WHERE id=$2", artifact, sid)
	// A stored CAE inventory field must not reserve the key for future runtimes.
	exec("UPDATE environment_catalog SET value_text='inventory-test' WHERE id=$1", ids["cae.apig.host"])
	exec("UPDATE environments SET catalog_version=3,preset_id=$1,preset_version=2 WHERE id=$2", preset, eid)
	old, err := s.DB.Query(ctx, "SELECT * FROM environment_catalog WHERE environment_id=$1 ORDER BY id", eid)
	if err != nil {
		t.Fatal(err)
	}
	expected := []store.Row{}
	for _, r := range old {
		if r["key_name"] != "HIS_APP_CREDENTIAL" && r["key_name"] != "containerType" {
			expected = append(expected, r)
		}
	}
	for range 2 {
		if err := s.Bootstrap(ctx); err != nil {
			t.Fatal(err)
		}
		actual, err := s.DB.Query(ctx, "SELECT * FROM environment_catalog WHERE environment_id=$1 ORDER BY id", eid)
		if err != nil || store.Digest(actual) != store.Digest(expected) {
			t.Fatal("升级改动了旧环境已有配置或引用", len(actual), len(expected), err)
		}
	}
	path := fmt.Sprintf("/api/environments/%v/system-config", eid)
	status, field, _ := call(t, s, "POST", path, store.Row{"key": "cae.apig.host", "kind": "env", "value": "runtime-test"}, cookie, true)
	if status != 200 || store.Int(field["id"]) == ids["cae.apig.host"] {
		t.Fatal("保留的管理库存阻止新增运行配置", status)
	}
	rows, err := s.resolvedFields(ctx, store.Int(eid), sid, "runtime")
	if err != nil {
		t.Fatal(err)
	}
	var matches []store.Row
	for _, row := range rows {
		if row["key_name"] == "cae.apig.host" {
			matches = append(matches, row)
		}
	}
	if len(matches) != 1 || matches[0]["value_text"] != "runtime-test" {
		t.Fatal("保留的管理库存影响运行解析")
	}
}
