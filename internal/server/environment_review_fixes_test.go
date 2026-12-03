package server

import (
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// The overview summarises what the ledger and the 全局配置 list show, so its numbers must be theirs.
func TestOverviewCountsFollowLedgerAndGlobalConfig(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body store.Row) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, admin, true)
		if status != 200 {
			t.Fatalf("%s %s: %d %v", method, path, status, out)
		}
		return out
	}
	env := hit("POST", "/api/environments", store.Row{"name": "计数核对", "code": "counts", "tier": "test"})["id"]
	base := "/api/environments/" + store.String(env)
	// A cluster selection lives in the clusters ID space. Preset cluster 1 and the preset registry
	// resource 1 share the number and must not be confused.
	draft, err := s.DB.One(ctx, "SELECT c.id,c.name FROM clusters c JOIN resources r ON r.id=c.id AND r.scope_type='platform' AND r.deleted_at IS NULL WHERE c.status='draft' AND c.deleted_at IS NULL ORDER BY c.id LIMIT 1")
	if err != nil {
		t.Fatal("需要一个与平台资源编号相同的集群连接：", err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id,target_organization) VALUES($1,'cluster','cluster',$2,'')", env, draft["id"]); err != nil {
		t.Fatal(err)
	}
	resources := func() store.Row { return store.Object(hit("GET", base+"/overview", nil)["resources"]) }
	if got := resources(); store.Int(got["total"]) != 0 {
		t.Fatal("集群选择不能计作资源台账实例", got)
	}
	hit("POST", "/api/resources", store.Row{"type": "redis", "scope_type": "environment", "scope_id": env, "name": "cache", "attributes": store.Row{"host": "cache.example.test", "port": 6379}})
	ledger := hit("GET", base+"/resources", nil)
	if got := resources(); store.Int(got["total"]) != 1 || store.Int(got["unchecked"]) != 1 || store.Int(ledger["total"]) != 1 {
		t.Fatal("概览与台账的实例数应一致", got, ledger["total"])
	}
	// The stale reference names its real cause: the cluster connection was never completed.
	for _, raw := range store.Array(hit("GET", base+"/overview", nil)["readiness"]) {
		item := store.Object(raw)
		if item["key"] == "cluster" && (item["status"] != "missing" || !strings.Contains(store.String(item["reason"]), store.String(draft["name"])) || !strings.Contains(store.String(item["reason"]), "尚未配置")) {
			t.Fatal("未完成配置的集群应给出准确原因", item)
		}
	}
	// "已启用" on the overview equals the same filter on the global list, and 未启用 is its complement within the whole
	// list (unset=1 also lists the placeholders nobody filled in, which the plain list leaves out).
	all := store.Int(hit("GET", base+"/system-config?view=global&unset=1&limit=1", nil)["total"])
	enabled := store.Int(hit("GET", base+"/system-config?view=global&state=enabled&limit=1", nil)["total"])
	disabled := store.Int(hit("GET", base+"/system-config?view=global&state=disabled&limit=1", nil)["total"])
	config := store.Object(hit("GET", base+"/overview", nil)["config"])
	if enabled == 0 || store.Int(config["enabled"]) != enabled || enabled+disabled != all {
		t.Fatal("概览的已启用数应与全局配置列表一致", config, enabled, disabled, all)
	}
}

// The reference platform preset descriptions and reference values reach the list, its search and the Excel sheet,
// while a reference value never becomes an effective value by itself.
func TestGlobalConfigCarriesPresetDescriptionAndReferenceValue(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(method, path string, body store.Row) store.Row {
		t.Helper()
		status, out, _ := call(t, s, method, path, body, admin, true)
		if status != 200 {
			t.Fatalf("%s %s: %d %v", method, path, status, out)
		}
		return out
	}
	env := hit("POST", "/api/environments", store.Row{"name": "预置说明", "code": "presets", "tier": "test"})["id"]
	base := "/api/environments/" + store.String(env)
	find := func(query string) store.Row {
		t.Helper()
		for _, raw := range store.Array(hit("GET", base+"/system-config?view=global&limit=100&"+query, nil)["items"]) {
			if row := store.Object(raw); row["key"] == "DATASOURCE_SSL_SSLMODE" {
				return row
			}
		}
		return nil
	}
	row := find("key=DATASOURCE_SSL_SSLMODE")
	if row == nil || !strings.Contains(store.String(row["description"]), "数据源ssl开关") || row["preset_value"] != "verify-ca" {
		t.Fatal("预置说明与参考值应随公共键返回", row)
	}
	if store.Bool(row["has_value"]) || row["value"] != nil {
		t.Fatal("参考值不是生效值", row)
	}
	if find("q=数据源ssl开关") == nil || find("description=数据源ssl开关") == nil {
		t.Fatal("按说明检索应能找到预置键")
	}
	shared, err := s.sharedCCEFiles(t.Context(), store.Int(env), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := shared.value("DATASOURCE_SSL_SSLMODE"); ok {
		t.Fatal("未填写的键不应凭参考值进入共享配置")
	}
	// An environment's own description replaces the preset one; filling the key in makes it effective.
	hit("PUT", base+"/system-config/"+store.String(row["id"]), store.Row{"base_version": row["base_version"], "description": "本环境关闭 SSL", "value": "disable"})
	if own := find("key=DATASOURCE_SSL_SSLMODE"); own["description"] != "本环境关闭 SSL" || own["value"] != "disable" || own["preset_value"] != "verify-ca" {
		t.Fatal("环境自己的说明与取值优先，参考值保持不变", own)
	}
	if shared, err = s.sharedCCEFiles(t.Context(), store.Int(env), 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := shared.value("DATASOURCE_SSL_SSLMODE"); got != "disable" {
		t.Fatal("填写后的值进入共享配置", got)
	}
}

// The tier of the environment is re-checked inside the save transaction, so a cluster that was
// re-labelled after the page computed its choices cannot be bound to the wrong level.
func TestEnvironmentRequestRechecksTierWhileSaving(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	cluster, err := store.Insert(ctx, s.DB.SQL, "clusters", store.Row{"name": "tier-check", "server": "https://unused.invalid", "tiers": `["test"]`,
		"auth_type": "sa_token", "credential_encrypted": "unused", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	status, created, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "级别复核", "code": "tier-check", "tier": "test"}, admin, true)
	if status != 200 {
		t.Fatal(status, created)
	}
	env := store.Int(created["id"])
	r := httptest.NewRequest("PUT", "/api/environments/"+store.String(env)+"/resource-request", nil)
	r.SetPathValue("id", store.String(env))
	r.AddCookie(admin)
	user, _, err := s.authenticate(r)
	if err != nil {
		t.Fatal(err)
	}
	q := &Request{R: r, Server: s, User: user}
	row, err := s.get(ctx, "environments", env)
	if err != nil {
		t.Fatal(err)
	}
	body := store.Row{"base_version": 0, "entries": []any{}, "selections": map[string]any{"cluster": cluster}}
	plan, err := s.readiness(q, env, row["required_resources"], store.String(row["platform"]), store.Object(body["selections"]), store.String(row["tier"]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, `UPDATE clusters SET tiers='["prod"]' WHERE id=$1`, cluster); err != nil {
		t.Fatal(err)
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error { return s.saveEnvironmentRequest(q, tx, env, body, plan) })
	if err == nil || !strings.Contains(err.Error(), "适用级别") {
		t.Fatal("保存事务内应按环境级别复核集群", err)
	}
	if rows, _ := s.DB.Query(ctx, "SELECT 1 FROM environment_selections WHERE environment_id=$1", env); len(rows) != 0 {
		t.Fatal("被拒绝的保存不应留下关联", rows)
	}
}
