package server

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func fixtureEnvironmentRegistry(t *testing.T, s *Server, c *http.Cookie, eid any) {
	t.Helper()
	ctx := t.Context()
	row, err := s.DB.One(ctx, "SELECT resource_id FROM registry_connections WHERE preset_key='test'")
	if err != nil {
		t.Fatal(err)
	}
	rid := row["resource_id"]
	status, r, _ := call(t, s, "PUT", "/api/registries/"+store.String(rid), store.Row{"server": s.Config.Registry.Server, "insecure": true, "tiers": []string{"test"}}, c, true)
	if status != 200 {
		t.Fatal(r)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,'team')", rid); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id) SELECT $1,'cluster','cluster',MIN(cluster_id) FROM namespaces WHERE environment_id=$1", eid); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id,target_version) VALUES($1,'swr','swr',$2,$3)", eid, rid, r["version"]); err != nil {
		t.Fatal(err)
	}
}
func TestAnalyticsRetirementProtectsLocalAndDeclaredValues(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	ctx := context.Background()
	st, env, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "analyst", "name": "数据清理", "tier": "test"}, c, true)
	if st != 200 {
		t.Fatal(env)
	}
	eid := env["id"]
	rows := map[string]int64{}
	for _, d := range delivery.RetiredAnalyticsCatalog {
		rows[store.String(d["key"])] = insertCatalogSeed(t, s, eid, d)
	}
	for _, key := range []string{"GAUSS_PASSWORD", "OBS_BUCKET_NAME_HGC"} {
		insertCatalogSeed(t, s, eid, unusedSeedDefinitions[definitionKey("runtime", key, "global")])
	}
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{"UPDATE environment_catalog SET value_text='',enabled=TRUE,version=2 WHERE id=$1", []any{rows["MRS_KAFKA_URI"]}},
		{"INSERT INTO environment_requests(environment_id,entries,version,updated_by,updated_at) SELECT $1,$2,1,min(id),CURRENT_TIMESTAMP FROM users", []any{eid, store.JSON([]store.Row{{"key": "services.bds.projectId", "value": "local"}})}},
		{"UPDATE environments SET catalog_version=2 WHERE id=$1", []any{eid}},
	} {
		if strings.HasPrefix(stmt.sql, "INSERT INTO environment_requests") {
			if _, err := s.DB.Exec(ctx, "DELETE FROM environment_requests WHERE environment_id=$1", eid); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.DB.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}
	// Existing v2 installations can have a system-only version increment. A separate local
	// transaction at the same timestamp still has independent provenance.
	if err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE environment_catalog SET version=2,updated_at='2026-11-01T00:00:00Z' WHERE environment_id=$1 AND category='runtime' AND key_name IN ('GAUSS_PASSWORD','OBS_BUCKET_NAME_HGC','MRS_CLUSTER_MAP')", eid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE environment_catalog SET version=2,updated_at='2026-11-01T00:00:00Z' WHERE id=$1", rows["MODERNBI_URL"]); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Bootstrap(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"MRS_KAFKA_URI", "services.bds.projectId", "MODERNBI_URL"} {
		r, err := s.DB.One(ctx, "SELECT key_name,id FROM environment_catalog WHERE id=$1", rows[k])
		if err != nil || r["key_name"] != k {
			t.Fatal(k, err)
		}
	}
	row, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_catalog WHERE environment_id=$1", eid)
	if err != nil || store.Int(row["n"]) != 346 {
		t.Fatal(row, err)
	}
}
func TestConnectionPresetsAndTiers(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	for _, path := range []string{"/api/registries", "/api/clusters"} {
		st, page, _ := call(t, s, "GET", path, nil, c, false)
		if st != 200 || store.Int(page["total"]) != 3 {
			t.Fatal(path, page)
		}
		for _, raw := range store.Array(page["items"]) {
			r := store.Object(raw)
			if r["status"] != "draft" || len(store.Strings(r["tiers"])) != 1 {
				t.Fatal(path, r)
			}
		}
	}
	if st, r, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "old", "name": "old", "tier": "staging"}, c, true); st != 400 {
		t.Fatal(st, r)
	}
	st, r, _ := call(t, s, "POST", "/api/registries", store.Row{"name": "共享仓", "server": "registry.example", "tiers": []string{"dev", "test"}, "username": "push", "password": "push-test", "pull_username": "read", "pull_password": "pull-test"}, c, true)
	if st != 200 {
		t.Fatal(st, r)
	}
	for purpose, user := range map[registryCredentialPurpose]string{registryPush: "push", registryPull: "read", registryBuildRead: "read"} {
		cfg, e := s.connectionAt(t.Context(), r["id"], r["version"], purpose)
		if e != nil || cfg.Registry.Username != user {
			t.Fatal(e)
		}
	}
	id := store.String(r["id"])
	st, newer, _ := call(t, s, "PUT", "/api/registries/"+id, store.Row{"base_version": r["version"], "pull_password": "read-2"}, c, true)
	if st != 200 || store.Int(newer["version"]) != 2 {
		t.Fatal(st, newer)
	}
	st, _, _ = call(t, s, "PUT", "/api/registries/"+id, store.Row{"base_version": 1, "server": "elsewhere.example"}, c, true)
	if st != 409 {
		t.Fatal(st)
	}
	pin, e := s.connectionAt(t.Context(), r["id"], 1, registryPull)
	if e != nil || pin.Registry.Password != "pull-test" {
		t.Fatal("不可变凭据版本", e)
	}
}
