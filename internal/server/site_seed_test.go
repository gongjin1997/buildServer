package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/siteseed"
	"swr.local/swr-builder/internal/store"
)

func writeSiteSeed(t *testing.T, dir string, manifest store.Row, baseline store.Row) {
	t.Helper()
	if baseline != nil {
		raw, err := json.Marshal(store.Row{"format": "swr-cce-baseline-input-v1", "snapshot": baseline, "display_names": "orders 订单服务", "project_names": store.Row{"fixture-project": "铺底测试项目"}})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "baseline-sit.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		env := store.Object(store.Array(manifest["environments"])[0])
		env["baseline"] = store.Row{"file": "baseline-sit.json", "sha256": hex.EncodeToString(sum[:])}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, siteseed.Manifest), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func siteSeedManifest() store.Row {
	return store.Row{"format": siteseed.Format, "name": "fixture-site", "environments": []any{store.Row{
		"code": "SIT", "name": "集成测试", "tier": "test", "cluster": "测试集群",
		"shared": []any{
			store.Row{"key": "SHARED_ENDPOINT", "file": siteseed.GlobalFile, "value": "https://example.com/shared", "description": "共享服务地址"},
			store.Row{"key": "OPERATOR_URL", "file": siteseed.GlobalFile, "value": "https://example.com/bundle"},
			store.Row{"key": "KEYSTORE_PASSWORD", "file": siteseed.GlobalFile, "secret": true},
			store.Row{"key": "TLS_ENABLE", "value": "true"},
			store.Row{"key": "image.deploy.replicas", "value": "2"},
			store.Row{"key": "image.deploy.startupProbe.failureThreshold", "value": "120"},
		},
		"projects": []any{store.Row{"project": "fixture-project", "shared": []any{store.Row{"key": "IAM_ACCOUNT", "file": siteseed.GlobalFile, "value": "op_fixture"}}}},
		"slots":    store.Row{"redis": "redis-fixture"},
	}}}
}

// A site seed bundle creates its environments through the regular paths once, fills only undecided values and never
// carries credentials. Running it again changes nothing.
func TestSiteSeedSeedsEnvironmentsOnce(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	cookie := loginTest(t, s)
	// The environment exists already; an administrator has given one key a value.
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "已有环境", "code": "sit", "tier": "dev"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	id := store.Int(env["id"])
	base := "/api/environments/" + store.String(id)
	if status, body, _ := call(t, s, "POST", base+"/system-config", store.Row{"key": "OPERATOR_URL", "kind": "env", "value": "https://example.com/operator", "enabled": true}, cookie, true); status != 200 {
		t.Fatal(status, body)
	}
	dir := t.TempDir()
	writeSiteSeed(t, dir, siteSeedManifest(), baselineSnapshotFixture())
	s.Config.SeedDir = dir
	result, err := s.applySiteSeed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seeded := store.Object(result["SIT"])
	if seeded["error"] != nil || store.Int(seeded["environment_id"]) != id || seeded["environment"] != "adopted" {
		t.Fatalf("seed result: %v", result)
	}
	one := func(query string, args ...any) store.Row {
		t.Helper()
		r, err := s.DB.One(ctx, query, args...)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return r
	}
	if r := one("SELECT tier FROM environments WHERE id=$1", id); r["tier"] != "test" {
		t.Fatalf("an unused environment takes the bundle's tier: %v", r)
	}
	value := func(key, category string, project int64) store.Row {
		t.Helper()
		return one("SELECT value_text,enabled,ciphertext,definition FROM environment_catalog WHERE environment_id=$1 AND key_name=$2 AND category=$3 AND app_id=0 AND project_id=$4 AND deleted_at IS NULL ORDER BY id DESC LIMIT 1", id, key, category, project)
	}
	if r := value("SHARED_ENDPOINT", "runtime", 0); r["value_text"] != "https://example.com/shared" || !store.Bool(r["enabled"]) {
		t.Fatalf("shared value: %v", r)
	}
	if r := value("OPERATOR_URL", "runtime", 0); r["value_text"] != "https://example.com/operator" {
		t.Fatalf("an administrator's value must stay: %v", r)
	}
	if r := value("KEYSTORE_PASSWORD", "runtime", 0); r["value_text"] != nil || r["ciphertext"] != nil || !store.Bool(store.Object(r["definition"])["secret"]) {
		t.Fatalf("a sensitive key is declared without a value: %v", r)
	}
	if r := value("TLS_ENABLE", "runtime", 0); r["value_text"] != "true" || !store.Bool(r["enabled"]) {
		t.Fatalf("template input: %v", r)
	}
	rows, err := s.DB.Query(ctx, "SELECT level,value_text FROM environment_catalog WHERE environment_id=$1 AND key_name='image.deploy.replicas' AND app_id=0 AND project_id=0 AND deleted_at IS NULL", id)
	if err != nil || len(rows) == 0 {
		t.Fatal(rows, err)
	}
	for _, r := range rows {
		if r["value_text"] != "2" {
			t.Fatalf("every environment-level row of a structure parameter takes the bundle value: %v", rows)
		}
	}
	if r := value("image.deploy.startupProbe.failureThreshold", "structure", 0); r["value_text"] != "120" || !store.Bool(r["enabled"]) {
		t.Fatalf("an untouched platform default takes the bundle value: %v", r)
	}
	project := one("SELECT id FROM projects WHERE slug='fixture-project'")
	if r := value("IAM_ACCOUNT", "runtime", store.Int(project["id"])); r["value_text"] != "op_fixture" || !store.Bool(r["enabled"]) {
		t.Fatalf("project override: %v", r)
	}
	if r := one("SELECT name FROM environment_resource_slots WHERE environment_id=$1 AND requirement='redis'", id); r["name"] != "redis-fixture" {
		t.Fatalf("slot name: %v", r)
	}
	if r := one("SELECT count(*) AS n FROM services WHERE environment_id=$1 AND lifecycle_mode='draft'", id); store.Int(r["n"]) != 2 {
		t.Fatalf("snapshot workloads become draft units: %v", r)
	}
	if r := one("SELECT count(*) AS n FROM audit_logs WHERE action='environment.site_seed.apply' AND username=$1", siteSeedActor); store.Int(r["n"]) != 1 {
		t.Fatalf("audit: %v", r)
	}
	if strings.Contains(store.JSON(one("SELECT result_json FROM site_seed_receipts")), "never-import-secret") {
		t.Fatal("a snapshot secret reached the receipt")
	}
	before := one("SELECT count(*) AS n, COALESCE(SUM(version),0) AS v FROM environment_catalog WHERE environment_id=$1", id)
	if result, err = s.applySiteSeed(ctx); err != nil || len(result) != 0 {
		t.Fatalf("a seeded environment is not seeded again: %v %v", result, err)
	}
	if after := one("SELECT count(*) AS n, COALESCE(SUM(version),0) AS v FROM environment_catalog WHERE environment_id=$1", id); store.Int(after["n"]) != store.Int(before["n"]) || store.Int(after["v"]) != store.Int(before["v"]) {
		t.Fatalf("second run changed the catalog: %v -> %v", before, after)
	}
}

// A broken bundle is reported and skipped; the platform still starts.
func TestSiteSeedBrokenBundleDoesNotBlockStartup(t *testing.T) {
	s := testServer(t)
	dir := t.TempDir()
	manifest := siteSeedManifest()
	store.Object(store.Array(manifest["environments"])[0])["tier"] = "staging"
	writeSiteSeed(t, dir, manifest, nil)
	s.Config.SeedDir = dir
	if _, err := s.applySiteSeed(context.Background()); err == nil {
		t.Fatal("an invalid bundle must be rejected")
	}
	if err := s.Bootstrap(context.Background()); err != nil {
		t.Fatalf("startup must survive a broken bundle: %v", err)
	}
	if r, err := s.DB.One(context.Background(), "SELECT count(*) AS n FROM environments"); err != nil || store.Int(r["n"]) != 0 {
		t.Fatal(r, err)
	}
}

// A bundle environment whose code is taken by an environment already in use with another tier is left alone.
func TestSiteSeedKeepsEnvironmentInUse(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "生产", "code": "SIT", "tier": "prod"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	if _, err := s.DB.Exec(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id) VALUES($1,'cluster','cluster',1)", env["id"]); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeSiteSeed(t, dir, siteSeedManifest(), nil)
	s.Config.SeedDir = dir
	result, err := s.applySiteSeed(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if store.String(store.Object(result["SIT"])["error"]) == "" {
		t.Fatalf("a tier conflict must be reported: %v", result)
	}
	if r, _ := s.DB.One(ctx, "SELECT tier FROM environments WHERE id=$1", env["id"]); r["tier"] != "prod" {
		t.Fatalf("tier changed: %v", r)
	}
	if r, _ := s.DB.One(ctx, "SELECT count(*) AS n FROM site_seed_receipts"); store.Int(r["n"]) != 0 {
		t.Fatal("a failed environment must not get a receipt")
	}
}
