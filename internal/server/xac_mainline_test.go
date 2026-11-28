package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/ccebaseline"
	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func TestConfigGovernanceDeprecationsAndReverseReferences(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "治理测试", "code": "gov-env", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatalf("create env failed: %d %v", status, env)
	}
	envID := store.Int(env["id"])
	base := fmt.Sprintf("/api/environments/%d", envID)

	// Add a catalog entry referencing ${LEGACY_KEY}
	status, _, _ = call(t, s, "POST", base+"/system-config", store.Row{"key": "LEGACY_KEY", "kind": "env", "value": "old-val", "enabled": true}, cookie, true)
	if status != 200 {
		t.Fatalf("add LEGACY_KEY failed: %d", status)
	}
	status, _, _ = call(t, s, "POST", base+"/system-config", store.Row{"key": "CONSUMER_KEY", "kind": "env", "value": "prefix-${LEGACY_KEY}", "enabled": true}, cookie, true)
	if status != 200 {
		t.Fatalf("add CONSUMER_KEY failed: %d", status)
	}

	// Register expired deprecation rule
	pastDDL := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	status, dep, _ := call(t, s, "POST", base+"/config-deprecations", store.Row{
		"key_name": "LEGACY_KEY",
		"ddl_time": pastDDL,
		"prompt":   "请迁移至 NEW_KEY",
		"status":   "active",
	}, cookie, true)
	if status != 200 || store.Int(dep["id"]) <= 0 {
		t.Fatalf("register deprecation failed: %d %v", status, dep)
	}

	// Verify list endpoint
	status, list, _ := call(t, s, "GET", base+"/config-deprecations", nil, cookie, false)
	if status != 200 || len(store.Array(list["items"])) != 1 {
		t.Fatalf("list deprecations unexpected: %d %v", status, list)
	}

	// Verify reverse-reference lookup finds both direct definition and placeholder reference
	status, refs, _ := call(t, s, "GET", base+"/config-references?key=LEGACY_KEY", nil, cookie, false)
	if status != 200 || store.Int(refs["total"]) < 2 {
		t.Fatalf("expected >=2 reverse references, got %d %v", status, refs)
	}

	// Verify expired deprecation blocks render check
	cfg := store.Row{"env": []any{store.Row{"key": "LEGACY_KEY", "value": "old-val"}}}
	if _, err := s.checkConfigDeprecations(context.Background(), envID, cfg); err == nil || !strings.Contains(err.Error(), "LEGACY_KEY") {
		t.Fatalf("expected expired deprecation to block deployment, got %v", err)
	}

	// Update to future DDL -> warning only, no blocking error
	futureDDL := time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339)
	status, _, _ = call(t, s, "POST", base+"/config-deprecations", store.Row{
		"key_name": "LEGACY_KEY",
		"ddl_time": futureDDL,
		"prompt":   "即将下线",
		"status":   "active",
	}, cookie, true)
	if status != 200 {
		t.Fatalf("update deprecation failed: %d", status)
	}
	warns, err := s.checkConfigDeprecations(context.Background(), envID, cfg)
	if err != nil || len(warns) != 1 {
		t.Fatalf("expected future deprecation warning without error, got warns=%v err=%v", warns, err)
	}

	// Delete deprecation
	status, _, _ = call(t, s, "DELETE", fmt.Sprintf("%s/config-deprecations/%v", base, dep["id"]), nil, cookie, true)
	if status != 200 {
		t.Fatalf("delete deprecation failed: %d", status)
	}
}

func TestAbortDeploymentRolloutTransitionsVerifyingToFailed(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()

	// Seed minimal project, app, namespace, service, revision, and a stuck verifying deployment.
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "回滚项目", "slug": "abort-proj"}, cookie, true)
	if status != 200 {
		t.Fatal(status, proj)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "abort-app", "repository": "abort-app"}, cookie, true)
	if status != 200 {
		t.Fatal(status, app)
	}
	clusterRow, err := s.DB.One(ctx, "SELECT id FROM clusters WHERE deleted_at IS NULL LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	nsID, err := store.Insert(ctx, s.DB.SQL, "namespaces", store.Row{"name": "abort-ns", "cluster_id": clusterRow["id"], "tier": "test", "policy_json": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	svcID, err := store.Insert(ctx, s.DB.SQL, "services", store.Row{"name": "abort-svc", "project_id": proj["id"], "app_id": app["id"], "namespace_id": nsID, "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	revID, err := store.Insert(ctx, s.DB.SQL, "service_revisions", store.Row{"service_id": svcID, "number": 1, "spec_json": `{"mode":"managed"}`, "created_by": 1, "created_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	depID, err := store.Insert(ctx, s.DB.SQL, "deployments", store.Row{
		"project_id":    proj["id"],
		"app_id":        app["id"],
		"service_id":    svcID,
		"namespace_id":  nsID,
		"revision_id":   revID,
		"kind":          "deploy",
		"image":         "registry.example/org/abort-app:1.0.0",
		"status":        "verifying",
		"release_phase": "verifying",
		"target_name":   "Deployment/abort-svc-app",
		"created_by":    1,
		"created_at":    now(),
	})
	if err != nil {
		t.Fatal(err)
	}

	status, detail, _ := call(t, s, "GET", fmt.Sprintf("/api/deployments/%d", depID), nil, cookie, false)
	if status != 200 || !store.Bool(detail["can_abort_rollout"]) {
		t.Fatalf("expected can_abort_rollout=true for verifying deployment, got %d %v", status, detail)
	}

	status, aborted, _ := call(t, s, "POST", fmt.Sprintf("/api/deployments/%d/abort-rollout", depID), store.Row{"reason": "ImagePullBackOff 卡死"}, cookie, true)
	if status != 200 || aborted["status"] != "failed" {
		t.Fatalf("abort-rollout failed: %d %v", status, aborted)
	}
	row, err := s.DB.One(ctx, "SELECT status,release_phase,error FROM deployments WHERE id=$1", depID)
	if err != nil || row["status"] != "failed" || row["release_phase"] != "aborted" || !strings.Contains(store.String(row["error"]), "ImagePullBackOff") {
		t.Fatalf("unexpected aborted deployment row: %v %v", row, err)
	}
}

func TestResourceDependencyCycleAndOptionalSecretClear(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "依赖测试", "code": "dep-env", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	createRes := func(name string) int64 {
		t.Helper()
		st, r, _ := call(t, s, "POST", "/api/resources", store.Row{
			"name":       name,
			"type":       "redis",
			"scope_type": "environment",
			"scope_id":   env["id"],
			"attributes": store.Row{"host": "10.1.2.3", "port": 6379, "password": "initial-secret"},
		}, cookie, true)
		if st != 200 {
			t.Fatalf("create resource %s failed: %d %v", name, st, r)
		}
		return store.Int(r["id"])
	}
	resA := createRes("redis-a")
	resB := createRes("redis-b")

	// Verify cycle detection across resource_dependencies (B -> A exists, then A -> B forms a cycle).
	ctx := context.Background()
	if _, err := s.DB.Exec(ctx, "INSERT INTO resource_dependencies(resource_id,dependency_id) VALUES($1,$2)", resB, resA); err != nil {
		t.Fatalf("insert B->A dependency failed: %v", err)
	}
	cyclic, err := s.hasResourceDependencyCycle(ctx, s.DB.SQL, resA, resB)
	if err != nil || !cyclic {
		t.Fatalf("expected cycle A->B->A detected, got cyclic=%v err=%v", cyclic, err)
	}
	acyclic, err := s.hasResourceDependencyCycle(ctx, s.DB.SQL, resB, resA)
	if err != nil || acyclic {
		t.Fatalf("expected existing edge B->A not reported as cycle when rechecking B->A, got cyclic=%v err=%v", acyclic, err)
	}

	// Clear optional secret password on redis-a via {"clear": true}
	status, cleared, _ := call(t, s, "PUT", fmt.Sprintf("/api/resources/%d", resA), store.Row{
		"name":         "redis-a",
		"base_version": 1,
		"attributes":   store.Row{"host": "10.1.2.3", "port": 6379, "password": store.Row{"clear": true}},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("clearing optional secret failed: %d %v", status, cleared)
	}
	if store.Bool(store.Object(cleared["secrets"])["password"]) {
		t.Fatalf("expected optional secret password cleared, got %v", cleared["secrets"])
	}
}

func TestTakeoverClassifiesSharedConfigAndCertSecretAsExternal(t *testing.T) {
	s := testServer(t)
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/cnnc-pro/services":
			_ = json.NewEncoder(w).Encode(store.Row{"items": []store.Row{
				{"metadata": store.Row{"name": "orders-svc"}, "spec": store.Row{"selector": store.Row{"app": "orders"}}},
			}})
		case "/apis/networking.k8s.io/v1/namespaces/cnnc-pro/ingresses":
			// Multi-service shared ingress routing to both orders-svc and billing-svc
			_ = json.NewEncoder(w).Encode(store.Row{"items": []store.Row{
				{
					"metadata": store.Row{"name": "shared-gateway-ing"},
					"spec": store.Row{"rules": []store.Row{{
						"http": store.Row{"paths": []store.Row{
							{"path": "/orders", "backend": store.Row{"service": store.Row{"name": "orders-svc"}}},
							{"path": "/billing", "backend": store.Row{"service": store.Row{"name": "billing-svc"}}},
						}},
					}}},
				},
			}})
		case "/apis/autoscaling/v2/namespaces/cnnc-pro/horizontalpodautoscalers",
			"/apis/apps/v1/namespaces/cnnc-pro/daemonsets",
			"/apis/apps/v1/namespaces/cnnc-pro/statefulsets":
			_ = json.NewEncoder(w).Encode(store.Row{"items": []any{}})
		case "/apis/apps/v1/namespaces/cnnc-pro/deployments":
			_ = json.NewEncoder(w).Encode(store.Row{"items": []store.Row{
				{
					"kind": "Deployment", "metadata": store.Row{"name": "billing-app"},
					"spec": store.Row{"template": store.Row{
						"metadata": store.Row{"labels": store.Row{"app": "billing"}},
						"spec": store.Row{
							"containers": []store.Row{{"name": "app", "envFrom": []store.Row{{"configMapRef": store.Row{"name": "shared-runtime-cm"}}}}},
						},
					}},
				},
			}})
		case "/api/v1/namespaces/cnnc-pro/configmaps/orders-own-cm":
			_ = json.NewEncoder(w).Encode(store.Row{"kind": "ConfigMap", "apiVersion": "v1", "metadata": store.Row{"name": "orders-own-cm", "namespace": "cnnc-pro"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer kube.Close()

	k := &delivery.KubeClient{URL: kube.URL, HTTP: kube.Client()}
	work := store.Row{
		"kind": "Deployment",
		"metadata": store.Row{"name": "orders-app", "namespace": "cnnc-pro"},
		"spec": store.Row{"template": store.Row{
			"metadata": store.Row{"labels": store.Row{"app": "orders"}},
			"spec": store.Row{
				"containers": []store.Row{{
					"name": "app",
					"envFrom": []store.Row{
						{"configMapRef": store.Row{"name": "orders-own-cm"}},
						{"configMapRef": store.Row{"name": "shared-runtime-cm"}},
					},
				}},
				"volumes": []store.Row{
					{"name": "shared-cfg", "configMap": store.Row{"name": "production-deploy-config"}},
					{"name": "common-cert", "secret": store.Row{"secretName": "certificate-secret"}},
					{"name": "v2-certs", "secret": store.Row{"secretName": "orders-certs-secret"}},
				},
			},
		}},
	}
	owned, shared, err := s.takeoverInventoryWithShared(context.Background(), k, "cnnc-pro", work)
	if err != nil {
		t.Fatalf("expected shared CM/Secret/Ingress to be classified rather than 409 conflict, got: %v", err)
	}
	ownedKeys := map[string]bool{}
	for _, o := range owned {
		ownedKeys[objectKey(o)] = true
	}
	if !ownedKeys["Deployment/orders-app"] || !ownedKeys["ConfigMap/orders-own-cm"] || !ownedKeys["Service/orders-svc"] {
		t.Fatalf("expected exclusive owned objects present, got %v", ownedKeys)
	}
	if ownedKeys["ConfigMap/production-deploy-config"] || ownedKeys["ConfigMap/shared-runtime-cm"] || ownedKeys["Ingress/shared-gateway-ing"] || ownedKeys["Secret/orders-certs-secret"] {
		t.Fatalf("shared objects must not enter exclusive owned takeover set: %v", ownedKeys)
	}
	sharedKeys := map[string]bool{}
	for _, ref := range shared {
		sharedKeys[store.String(ref["object"])] = true
	}
	for _, want := range []string{"ConfigMap/production-deploy-config", "ConfigMap/shared-runtime-cm", "Ingress/shared-gateway-ing"} {
		if !sharedKeys[want] {
			t.Fatalf("expected %s in external_shared_refs, got %v", want, sharedKeys)
		}
	}
	if !siteSecretReference("Secret/orders-certs-secret") || !siteSecretReference("Secret/certificate-secret") {
		t.Fatal("V2 *-certs-secret and certificate-secret must be recognized as site secrets")
	}
}

func TestCCEBaselineSixLayerSeedingCustomDraftAndHealthChecks(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()

	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "六层铺底验证", "code": "six-layer-test", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	envID := store.Int(env["id"])
	base := fmt.Sprintf("/api/environments/%d/cce-baseline", envID)

	snap := baselineSnapshotFixture()
	ns := snap["namespaces"].([]store.Row)[0]
	// Add ekslog -> /applog, Downward API fieldRef, custom properties, plaintext secret in CM, broken IAM_HOST, and middleware URLs.
	cms := ns["configmaps"].([]store.Row)
	cms = append(cms, store.Row{
		"name": "orders-custom-cm",
		"keys": []string{"application-custom.properties"},
		"data": store.Row{
			"application-custom.properties": "custom.feature.flag=enabled\ncustom.batch.size=200\nj2c.server.ssl.key-store.pwd.password=super-plaintext-secret-value\n",
		},
	})
	for i := range cms {
		if strings.HasSuffix(store.String(cms[i]["name"]), "-configmap") {
			d := cms[i]["data"].(store.Row)
			d["DATASOURCE_URL"] = "jdbc:opengauss://10.10.1.5:8000/erp_db"
			d["REDIS_URL"] = "10.10.1.6:6379"
			d["MQS_SERVER"] = "10.10.1.7:9876"
			d["IAM_HOST"] = "/relative-broken-path"
			cms[i]["keys"] = append(cms[i]["keys"].([]string), "DATASOURCE_URL", "REDIS_URL", "MQS_SERVER", "IAM_HOST")
		}
	}
	ns["configmaps"] = cms
	wls := ns["workloads"].([]store.Row)
	for i := range wls {
		vols := wls[i]["volumes"].([]store.Row)
		vols = append(vols,
			store.Row{"name": "ekslog", "type": "hostPath", "source": "/var/log/eks"},
			store.Row{"name": "custom-cfg", "type": "ConfigMap", "source": "orders-custom-cm"},
		)
		wls[i]["volumes"] = vols
		ctrs := wls[i]["containers"].([]store.Row)
		mounts := ctrs[0]["volumeMounts"].([]store.Row)
		mounts = append(mounts,
			store.Row{"name": "ekslog", "mountPath": "/applog"},
			store.Row{"name": "custom-cfg", "mountPath": "/app/config/application-custom.properties", "subPath": "application-custom.properties"},
		)
		ctrs[0]["volumeMounts"] = mounts
		ctrs[0]["env"] = []store.Row{
			{"name": "POD_IP", "valueFrom": store.Row{"fieldRef": store.Row{"fieldPath": "status.podIP"}}},
		}
	}
	ns["workloads"] = wls

	// Verify pure ccebaseline.Analyze results first.
	raw, _ := json.Marshal(snap)
	plan, err := ccebaseline.Analyze(raw, "orders 订单服务", ccebaseline.Options{})
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	foundApplog := false
	for _, f := range plan.Fields {
		if f.Key == "log.mount_path" && f.Value != nil && *f.Value == "/applog" {
			foundApplog = true
		}
	}
	if !foundApplog {
		t.Fatal("expected ekslog / /applog to be recognized as log.mount_path")
	}
	if len(plan.Units) == 0 || plan.Units[0].Observed["downward_api"] == nil {
		t.Fatal("expected Downward API fieldRef recorded in Observed.downward_api")
	}
	hasPlaintextIssue, hasBrokenEndpoint := false, false
	for _, issue := range plan.HealthIssues {
		if strings.Contains(issue.Message, "super-plaintext-secret-value") {
			t.Fatal("health issue leaked plaintext secret value!")
		}
		if issue.Code == "PLAINTEXT_SECRET_IN_CONFIGMAP" {
			hasPlaintextIssue = true
		}
		if issue.Code == "BROKEN_RELATIVE_ENDPOINT" {
			hasBrokenEndpoint = true
		}
	}
	if !hasPlaintextIssue || !hasBrokenEndpoint {
		t.Fatalf("expected PLAINTEXT_SECRET_IN_CONFIGMAP and BROKEN_RELATIVE_ENDPOINT, got %+v", plan.HealthIssues)
	}
	mwTypes := map[string]bool{}
	for _, mw := range plan.DiscoveredMiddleware {
		mwTypes[mw.Type] = true
	}
	if !mwTypes["gauss_db"] || !mwTypes["redis"] || !mwTypes["mqs"] {
		t.Fatalf("expected gauss_db, redis, mqs middleware discovery, got %+v", plan.DiscoveredMiddleware)
	}

	// Now preview & apply via HTTP API and verify custom properties routed to app_config_artifact_drafts!
	body := store.Row{"snapshot": snap, "display_names": "orders 订单服务", "project_names": store.Row{"fixture-project": "铺底测试项目"}}
	status, preview, _ := call(t, s, "POST", base+"/preview", body, cookie, true)
	if status != 200 || len(store.Array(preview["health_issues"])) == 0 || len(store.Array(preview["discovered_middleware"])) == 0 {
		t.Fatalf("preview missing diagnostics: %d %v", status, preview)
	}
	if strings.Contains(store.JSON(preview), "super-plaintext-secret-value") {
		t.Fatal("preview leaked plaintext secret!")
	}
	body["preview_token"] = preview["preview_token"]
	status, applied, _ := call(t, s, "POST", base+"/apply", body, cookie, true)
	if status != 200 {
		t.Fatalf("apply failed: %d %v", status, applied)
	}

	// Custom properties must be in app_config_artifact_drafts, NOT bloating environment_catalog!
	catCustom, err := s.DB.Query(ctx, "SELECT key_name FROM environment_catalog WHERE environment_id=$1 AND key_name IN ('custom.feature.flag','custom.batch.size')", envID)
	if err != nil || len(catCustom) != 0 {
		t.Fatalf("application-custom.properties should route to artifact draft, not bloat environment_catalog: %v %v", catCustom, err)
	}
	draftRow, err := s.DB.One(ctx, "SELECT d.app_id,d.content_encrypted FROM app_config_artifact_drafts d JOIN apps a ON a.id=d.app_id WHERE a.name='orders'")
	if err != nil {
		t.Fatalf("expected app_config_artifact_drafts seeded for orders: %v", err)
	}
	pack, err := s.decodeDraftPack(draftRow["content_encrypted"])
	if err != nil || pack.Global["custom.feature.flag"] != "enabled" || pack.Global["custom.batch.size"] != "200" {
		t.Fatalf("artifact draft missing expected custom properties: %v %+v", err, pack)
	}
	if _, leaked := pack.Global["j2c.server.ssl.key-store.pwd.password"]; leaked {
		t.Fatal("secret key leaked into artifact draft!")
	}

	// Verify environment_app_templates.spec.secret_refs populated and namespace policy_json usable
	tplRow, err := s.DB.One(ctx, "SELECT spec FROM environment_app_templates WHERE environment_id=$1 LIMIT 1", envID)
	if err != nil {
		t.Fatal(err)
	}
	secretRefs := store.Strings(store.Object(tplRow["spec"])["secret_refs"])
	if len(secretRefs) == 0 {
		t.Fatalf("expected secret_refs populated on environment_app_templates, got %v", tplRow["spec"])
	}
	nsRow, err := s.DB.One(ctx, "SELECT policy_json FROM namespaces WHERE environment_id=$1 LIMIT 1", envID)
	if err != nil || !store.Bool(store.Object(nsRow["policy_json"])["hpa_enabled"]) {
		t.Fatalf("expected usable default policy_json on seeded namespace, got %v %v", nsRow, err)
	}
}

func TestThreeModeConfigDeliveryProfileRendering(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	pack, err := configartifact.FromFiles(map[string][]byte{
		"config_global": []byte("app.title=erp-orders\napp.endpoint=${ENDPOINT}\n"),
		"config_secret": []byte("db.password=${DB_PWD}\n"),
	}, "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	cipherPwd, err := s.Box.Encrypt("s3cr3t-db-password")
	if err != nil {
		t.Fatal(err)
	}
	ns := store.Row{"id": int64(1), "name": "cnnc-erp", "tier": "prod"}
	baseConfig := store.Row{
		"env": []any{
			store.Row{"key": "ENDPOINT", "value": "https://api.example.test", "origin": store.Row{"scope_type": "environment", "level": "default", "version": 1}},
			store.Row{"key": "guomi.encrypt.sm4.enabled", "value": "true", "origin": store.Row{"scope_type": "environment", "level": "default", "version": 1}},
		},
		"secret_env": []any{
			store.Row{"key": "DB_PWD", "ciphertext": cipherPwd, "origin": store.Row{"scope_type": "environment", "level": "default", "version": 1}},
		},
	}

	// Mode 1: cce-cnnc-shared
	svcCNNC := store.Row{
		"id": int64(10), "name": "orders", "app_id": int64(1),
		"config_artifact_version_id": int64(1),
		"config_delivery_profile":    delivery.ConfigProfileCNNCShared,
	}
	resCNNC, _, _, missingCNNC, err := s.projectArtifact(ctx, svcCNNC, ns, store.Row{}, store.Row{}, store.Clone(baseConfig), store.Row{}, pack)
	if err != nil || len(missingCNNC) != 0 {
		t.Fatalf("cce-cnnc-shared projection failed: err=%v missing=%v", err, missingCNNC)
	}
	foundIACFile, foundLog4j2 := false, false
	for _, raw := range store.Array(resCNNC["files"]) {
		f := store.Object(raw)
		for _, er := range store.Array(f["entries"]) {
			k := store.String(store.Object(er)["key"])
			if k == "application-iac.properties" {
				foundIACFile = true
			}
			if k == "log4j2-std.xml" {
				foundLog4j2 = true
			}
		}
	}
	if !foundIACFile || foundLog4j2 {
		t.Fatalf("cce-cnnc-shared expected application-iac.properties without default log4j2-std.xml, got iac=%v log4j2=%v", foundIACFile, foundLog4j2)
	}
	cnncEnv := map[string]string{}
	for _, raw := range store.Array(resCNNC["env"]) {
		e := store.Object(raw)
		cnncEnv[store.String(e["key"])] = store.String(e["value"])
	}
	if cnncEnv["hae.config.enabled"] != "false" || cnncEnv["ADS_GRAY"] != "pro" {
		t.Fatalf("cce-cnnc-shared runtime env mismatch: %v", cnncEnv)
	}

	// Mode 2: xac-v2-j2c (with SM4 enabled)
	svcV2 := store.Row{
		"id": int64(11), "name": "orders", "app_id": int64(1),
		"config_artifact_version_id": int64(1),
		"config_delivery_profile":    delivery.ConfigProfileXACV2J2C,
	}
	resV2, _, _, missingV2, err := s.projectArtifact(ctx, svcV2, ns, store.Row{}, store.Row{}, store.Clone(baseConfig), store.Row{}, pack)
	if err != nil || len(missingV2) != 0 {
		t.Fatalf("xac-v2-j2c projection failed: err=%v missing=%v", err, missingV2)
	}
	v2Files := map[string][]string{}
	for _, raw := range store.Array(resV2["files"]) {
		f := store.Object(raw)
		fn := store.String(f["name"])
		for _, er := range store.Array(f["entries"]) {
			v2Files[fn] = append(v2Files[fn], store.String(store.Object(er)["key"]))
		}
	}
	if len(v2Files["orders-configcenter"]) == 0 || v2Files["orders-configcenter"][0] != "configcenter.json" {
		t.Fatalf("xac-v2-j2c missing orders-configcenter/configcenter.json: %v", v2Files)
	}
	if len(v2Files["orders-certs-secret"]) < 2 {
		t.Fatalf("xac-v2-j2c missing orders-certs-secret rootkeys (1.key, 2.key): %v", v2Files)
	}
	v2Env := map[string]string{}
	for _, raw := range store.Array(resV2["env"]) {
		e := store.Object(raw)
		v2Env[store.String(e["key"])] = store.String(e["value"])
	}
	if v2Env["hae.config.enabled"] != "true" || !strings.Contains(v2Env["JAVA_OPTS"], "-Dlog4j.configurationFile=/app/config/log4j2-std.xml") {
		t.Fatalf("xac-v2-j2c runtime env mismatch: %v", v2Env)
	}
}

// TestRealSnapshotsSixLayerMetrics validates all real CNNC snapshots when CCE_BASELINE_SNAPSHOTS is set.
// Strictly logs only aggregate counts/codes; never logs raw secret or config values.
func TestRealSnapshotsSixLayerMetrics(t *testing.T) {
	dir := os.Getenv("CCE_BASELINE_SNAPSHOTS")
	if dir == "" {
		t.Skip("CCE_BASELINE_SNAPSHOTS not set")
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no snapshot files found in %s", dir)
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := ccebaseline.Analyze(raw, "", ccebaseline.Options{})
		if err != nil {
			t.Fatalf("Analyze(%s) failed: %v", filepath.Base(p), err)
		}
		applogCount := 0
		for _, f := range plan.Fields {
			if f.Key == "log.mount_path" && f.Value != nil && *f.Value == "/applog" {
				applogCount++
			}
		}
		issueCodes := map[string]int{}
		for _, iss := range plan.HealthIssues {
			issueCodes[iss.Code]++
		}
		mwTypes := map[string]int{}
		for _, mw := range plan.DiscoveredMiddleware {
			mwTypes[mw.Type]++
		}
		customKeys := 0
		for _, kv := range plan.CustomPropertyFiles {
			customKeys += len(kv)
		}
		t.Logf("snapshot=%s units=%d apps=%d applog=%d custom_draft_keys=%d middleware=%v health_codes=%v",
			filepath.Base(p), len(plan.Units), len(plan.Applications), applogCount, customKeys, mwTypes, issueCodes)
	}
}

// TestRealUpgradeSchema26To28 verifies upgrading a real Schema 26 database clone to SchemaVersion (28) when SWR_UPGRADE_TEST_URL is set.
func TestRealUpgradeSchema26To28(t *testing.T) {
	dsn := os.Getenv("SWR_UPGRADE_TEST_URL")
	if dsn == "" {
		t.Skip("SWR_UPGRADE_TEST_URL not set")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, dsn, "postgres", 4)
	if err != nil {
		t.Fatalf("store.Open upgrade failed: %v", err)
	}
	defer db.SQL.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("db.Migrate(26->28) failed: %v", err)
	}
	ver, err := db.One(ctx, "SELECT MAX(version) AS v FROM schema_migrations")
	if err != nil || store.Int(ver["v"]) != store.SchemaVersion {
		t.Fatalf("expected schema version %d, got %v (err=%v)", store.SchemaVersion, ver, err)
	}
	// Verify v28 tables/columns and backfills succeeded cleanly.
	for _, check := range []struct {
		name, q string
	}{
		{"environments_v28_cols", "SELECT count(*) AS n FROM environments WHERE config_delivery_profile IS NOT NULL"},
		{"services_env_backfill", "SELECT count(*) AS n FROM services WHERE environment_id IS NOT NULL"},
		{"srb_order_backfill", "SELECT count(*) AS n FROM service_resource_bindings WHERE resource_order >= 0"},
		{"config_deprecations_table", "SELECT count(*) AS n FROM config_deprecations"},
		{"cnnc_xac_template", "SELECT count(*) AS n FROM workload_templates WHERE name='CNNC/XAC 标准工作负载'"},
	} {
		row, err := db.One(ctx, check.q)
		if err != nil {
			t.Fatalf("post-upgrade check %s failed: %v", check.name, err)
		}
		t.Logf("upgrade check %s: n=%d", check.name, store.Int(row["n"]))
	}
}


