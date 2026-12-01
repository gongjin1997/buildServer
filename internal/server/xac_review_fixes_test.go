package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"swr.local/swr-builder/internal/configartifact"
	"testing"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Regression tests for the review of the XAC mainline change set (DESIGN §14.2 XAC-R*).

func TestConfigReferencesMatchExactKeysOnly(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "反查精确", "code": "ref-env", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	base := fmt.Sprintf("/api/environments/%d", store.Int(env["id"]))
	for key, value := range map[string]string{
		"DB_URL":     "jdbc://x",
		"DB_URL_RO":  "jdbc://y",
		"USES_LONG":  "${DB_URL_RO}",
		"USES_EXACT": "prefix-${DB_URL:none}",
		"USES_PAREN": "$(DB_URL)",
		"DBXURL":     "z",
	} {
		if status, body, _ := call(t, s, "POST", base+"/system-config", store.Row{"key": key, "kind": "env", "value": value, "enabled": true}, cookie, true); status != 200 {
			t.Fatalf("add %s: %d %v", key, status, body)
		}
	}
	status, refs, _ := call(t, s, "GET", base+"/config-references?key=DB_URL", nil, cookie, false)
	if status != 200 {
		t.Fatal(status, refs)
	}
	got := map[string]string{}
	for _, raw := range store.Array(refs["items"]) {
		r := store.Object(raw)
		got[store.String(r["key_name"])] = store.String(r["ref_kind"])
	}
	// ${DB_URL_RO} is a different key and DBXURL only matches DB_URL as a LIKE wildcard.
	if len(got) != 3 || got["DB_URL"] != "definition" || got["USES_EXACT"] != "placeholder_ref" || got["USES_PAREN"] != "placeholder_ref" {
		t.Fatalf("reference lookup must match the exact key: %v", got)
	}
	if status, _, _ := call(t, s, "GET", base+"/config-references?key=bad%20key", nil, cookie, false); status != 400 {
		t.Fatalf("invalid key must be rejected, got %d", status)
	}
}

func TestConfigDeprecationWarningsAreOrderedAndReachPreview(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "废弃告警", "code": "dep-warn", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	envID := store.Int(env["id"])
	base := fmt.Sprintf("/api/environments/%d", envID)
	future := time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339)
	for _, key := range []string{"ZETA_KEY", "ALPHA_KEY"} {
		if status, body, _ := call(t, s, "POST", base+"/config-deprecations", store.Row{"key_name": key, "ddl_time": future, "prompt": "迁移至新键"}, cookie, true); status != 200 {
			t.Fatalf("register %s: %d %v", key, status, body)
		}
	}
	cfg := store.Row{"env": []any{store.Row{"key": "ZETA_KEY", "value": "1"}, store.Row{"key": "ALPHA_KEY", "value": "2"}}}
	warnings, err := s.checkConfigDeprecations(context.Background(), envID, cfg)
	if err != nil || len(warnings) != 2 || !strings.Contains(warnings[0], "ALPHA_KEY") || !strings.Contains(warnings[1], "ZETA_KEY") {
		t.Fatalf("warnings must be deterministic because they are part of the preview token: %v %v", warnings, err)
	}
}

func TestEnvironmentDeliveryIdentityDefaultsAndValidation(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "交付身份", "code": "id-env", "tier": "test"}, cookie, true)
	if status != 200 || env["arch"] != "arm64" || env["slice"] != "000" || env["config_delivery_profile"] != "cce-cnnc-shared" {
		t.Fatalf("XAC defaults expected (arm64, slice 000, default profile): %d %v", status, env)
	}
	for _, bad := range []store.Row{
		{"name": "x", "code": "bad-arch", "tier": "test", "arch": "hcs_arm64"},
		{"name": "x", "code": "bad-slice", "tier": "test", "slice": "a b"},
		{"name": "x", "code": "bad-env", "tier": "test", "docker_env": "cnnc/ua02"},
		{"name": "x", "code": "bad-profile", "tier": "test", "config_delivery_profile": "xac-v2-j2c"},
	} {
		if status, body, _ := call(t, s, "POST", "/api/environments", bad, cookie, true); status != 400 {
			t.Fatalf("%v must be rejected, got %d %v", bad, status, body)
		}
	}
}

func TestResourceCheckDoesNotTouchUpdatedAt(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "检测时间", "code": "check-env", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	status, res, _ := call(t, s, "POST", "/api/resources", store.Row{"name": "cfg-center", "type": "config_center", "scope_type": "environment", "scope_id": env["id"],
		"attributes": store.Row{"url": "https://127.0.0.1:9"}}, cookie, true)
	if status != 200 {
		t.Fatal(status, res)
	}
	ctx := context.Background()
	if _, err := s.DB.Exec(ctx, "UPDATE resources SET updated_at=$1 WHERE id=$2", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), res["id"]); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := call(t, s, "POST", fmt.Sprintf("/api/resources/%v/check", res["id"]), store.Row{}, cookie, true); status != 200 {
		t.Fatalf("check: %d %v", status, body)
	}
	row, err := s.DB.One(ctx, "SELECT check_status,updated_at FROM resources WHERE id=$1", res["id"])
	if err != nil || row["check_status"] == "" || row["updated_at"] != "2026-01-02T03:04:05Z" {
		t.Fatalf("a connectivity check records its status without counting as an edit: %v %v", row, err)
	}
}

func TestLiveDriftComparesDeclaredQuantities(t *testing.T) {
	desired := store.Row{"limits": store.Row{"cpu": "0.5", "memory": "1Gi"}}
	if resourcesDrifted(desired, store.Row{"limits": store.Row{"cpu": "500m", "memory": "1024Mi"}, "requests": store.Row{"cpu": "500m", "memory": "1024Mi"}}) {
		t.Fatal("normalized quantities and defaulted requests are not drift")
	}
	if !resourcesDrifted(desired, store.Row{"limits": store.Row{"cpu": "1", "memory": "1Gi"}}) {
		t.Fatal("a changed CPU limit is drift")
	}
	if !resourcesDrifted(desired, store.Row{}) {
		t.Fatal("a missing declared limit is drift")
	}
	if got := clipRunes(strings.Repeat("镜像拉取失败", 40), 10); got != "镜像拉取失败镜像拉取…" {
		t.Fatalf("diagnostics must be clipped on rune boundaries: %q", got)
	}
}

func TestDerivedPlainSecretIsDeterministic(t *testing.T) {
	s := testServer(t)
	d := delivery.DerivedConfigEntry{Key: "OBS_AK", Secret: true, Value: "AKIDPLAIN", Source: "OBS 绑定"}
	first, second := derivedArtifactValue(d), derivedArtifactValue(d)
	if store.Digest(first) != store.Digest(second) {
		t.Fatal("the preview token hashes derived inputs, so they must not be re-encrypted per render")
	}
	if got, err := s.secretValue(context.Background(), store.Object(first["entry"])); err != nil || got != "AKIDPLAIN" {
		t.Fatalf("materialization must still yield the derived value: %q %v", got, err)
	}
	cipher := derivedArtifactValue(delivery.DerivedConfigEntry{Key: "OBS_SK", Secret: true, Ciphertext: "enc:v2:x"})
	if store.Object(cipher["entry"])["ciphertext"] != "enc:v2:x" {
		t.Fatalf("stored ciphertext is passed through: %v", cipher)
	}
}

func TestServiceAccountsApplyBeforeWorkloads(t *testing.T) {
	objects := []store.Row{{"kind": "PodDisruptionBudget"}, {"kind": "Deployment"}, {"kind": "ServiceAccount"}, {"kind": "Service"}, {"kind": "ConfigMap"}}
	orderReleaseObjects(objects)
	got := []string{}
	for _, o := range objects {
		got = append(got, store.String(o["kind"]))
	}
	if strings.Join(got, ",") != "ServiceAccount,ConfigMap,Service,Deployment,PodDisruptionBudget" {
		t.Fatalf("template ServiceAccounts must exist before the workload that names them: %v", got)
	}
}

func TestServiceDUIdentityAndLifecycle(t *testing.T) {
	origin, real := serviceDUIdentity(store.Row{"name": "item-sit2", "app_origin_du": "hprod-item"})
	if origin != "hprod-item" || real != "S_ITEM" {
		t.Fatalf("application origin DU applies when the service sets none: %s %s", origin, real)
	}
	origin, real = serviceDUIdentity(store.Row{"name": "sip-btp"})
	if origin != "sip-btp" || real != "sip-btp" {
		t.Fatalf("unmapped DU keeps its name: %s %s", origin, real)
	}
	if _, _, err := duIdentityInput(store.Row{"origin_du": "bad name"}); err == nil {
		t.Fatal("DU identity must be validated")
	}
	for want, svc := range map[string]store.Row{
		"managed":    {"spec": store.Row{"mode": "managed"}, "lifecycle_mode": "image_only"},
		"image_only": {"spec": store.Row{"mode": "image_only"}, "lifecycle_mode": "managed"},
		"draft":      {"spec": store.Row{"mode": "managed"}, "lifecycle_mode": "inventory"},
	} {
		if got := serviceLifecycleMode(svc); got != want {
			t.Fatalf("lifecycle follows the workload spec with earlier ledger units awaiting verification: want %s got %s", want, got)
		}
	}
}

func TestInventoryUnitsCannotBeDeployed(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "CAE 项目", "slug": "cae-proj"}, cookie, true)
	if status != 200 {
		t.Fatal(status, proj)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "cae-app", "repository": "cae-app"}, cookie, true)
	if status != 200 {
		t.Fatal(status, app)
	}
	cluster, err := s.DB.One(ctx, "SELECT id FROM clusters WHERE deleted_at IS NULL LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	nsID, err := store.Insert(ctx, s.DB.SQL, "namespaces", store.Row{"name": "cae-ns", "cluster_id": cluster["id"], "tier": "test", "policy_json": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	svcID, err := store.Insert(ctx, s.DB.SQL, "services", store.Row{"name": "cae-svc", "project_id": proj["id"], "app_id": app["id"], "namespace_id": nsID, "lifecycle_mode": "inventory", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	revID, err := store.Insert(ctx, s.DB.SQL, "service_revisions", store.Row{"service_id": svcID, "number": 1, "spec_json": `{"mode":"managed"}`, "created_by": 1, "created_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(ctx, s.DB.SQL, "services", svcID, store.Row{"current_revision_id": revID}); err != nil {
		t.Fatal(err)
	}
	r := httptestDeploy(t, s, cookie, svcID)
	if r.Code != 409 || !strings.Contains(r.Body.String(), "UNIT_DRAFT") {
		t.Fatalf("CAE inventory units must not be deployed to Kubernetes: %d %s", r.Code, r.Body.String())
	}
}

func httptestDeploy(t *testing.T, s *Server, cookie *http.Cookie, svcID int64) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/services/%d/deployments", svcID), strings.NewReader(`{"job_id":1,"preview_token":"x"}`))
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Idempotency-Key", "inventory-guard-1")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// A second environment's baseline must not lose its application-custom.properties just because the
// application already has a configuration artifact draft from the first import.
func TestBaselineKeepsCustomPropertiesWhenDraftExists(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	importEnv := func(code, namespace, flag string) int64 {
		t.Helper()
		status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "铺底 " + code, "code": code, "tier": "test"}, cookie, true)
		if status != 200 {
			t.Fatal(status, env)
		}
		snap := baselineSnapshotFixture()
		ns := snap["namespaces"].([]store.Row)[0]
		ns["name"] = namespace
		ns["configmaps"] = append(ns["configmaps"].([]store.Row), store.Row{"name": "orders-custom-cm", "keys": []string{"application-custom.properties"},
			"data": store.Row{"application-custom.properties": "custom.feature.flag=" + flag + "\n"}})
		for _, w := range ns["workloads"].([]store.Row) {
			w["volumes"] = append(w["volumes"].([]store.Row), store.Row{"name": "custom-cfg", "type": "ConfigMap", "source": "orders-custom-cm"})
			c := w["containers"].([]store.Row)[0]
			c["volumeMounts"] = append(c["volumeMounts"].([]store.Row), store.Row{"name": "custom-cfg", "mountPath": "/app/config/application-custom.properties", "subPath": "application-custom.properties"})
		}
		base := fmt.Sprintf("/api/environments/%d/cce-baseline", store.Int(env["id"]))
		body := store.Row{"snapshot": snap, "display_names": "orders 订单服务", "project_names": store.Row{"fixture-project": "铺底测试项目"}}
		status, preview, _ := call(t, s, "POST", base+"/preview", body, cookie, true)
		if status != 200 {
			t.Fatalf("preview %s: %d %v", code, status, preview)
		}
		body["preview_token"] = preview["preview_token"]
		if status, applied, _ := call(t, s, "POST", base+"/apply", body, cookie, true); status != 200 {
			t.Fatalf("apply %s: %d %v", code, status, applied)
		}
		return store.Int(env["id"])
	}
	// Seed a real application draft independently of either environment. Each
	// import must preserve it and expose the custom property through its own units.
	sit := importEnv("draft-sit", "baseline-sit", "enabled")
	app, err := s.DB.One(ctx, "SELECT id FROM apps WHERE name='orders'")
	if err != nil {
		t.Fatal(err)
	}
	pack, err := configartifact.FromFiles(map[string][]byte{"config_global": []byte("keep.operator=true\n")}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := s.Box.Encrypt(store.JSON(pack))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO app_config_artifact_drafts(app_id,version,template_version,content_encrypted) VALUES($1,1,1,$2)", app["id"], cipher); err != nil {
		t.Fatal(err)
	}
	uat := importEnv("draft-uat", "baseline-uat", "disabled")
	row, err := s.DB.One(ctx, "SELECT content_encrypted FROM app_config_artifact_drafts WHERE app_id=$1", app["id"])
	if err != nil || store.String(row["content_encrypted"]) != cipher {
		t.Fatal("operator draft changed", err)
	}
	for _, sample := range []struct {
		env      int64
		expected string
	}{{sit, "enabled"}, {uat, "disabled"}} {
		units, err := environmentUnitTargets(ctx, s.DB.SQL, sample.env)
		if err != nil || len(units) == 0 {
			t.Fatal("no observed units", err)
		}
		for _, unit := range units {
			path := fmt.Sprintf("/api/environments/%d/system-config?view=unit&unit_id=%v&key=custom.feature.flag", sample.env, unit["id"])
			status, result, _ := call(t, s, "GET", path, nil, cookie, false)
			rows := store.Array(result["items"])
			if status != 200 || len(rows) != 1 || store.Object(rows[0])["value"] != sample.expected {
				t.Fatalf("unit property isolation status=%d rows=%d", status, len(rows))
			}
		}
	}
}
