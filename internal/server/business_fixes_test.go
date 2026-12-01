package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestReconcileBuildJobHandles404And5xx(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()

	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/demo/manifests/1.0.1":
			w.WriteHeader(http.StatusNotFound)
		case "/v2/team/demo/manifests/1.0.2":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer reg.Close()

	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "核对项目", "slug": "reconcile-proj"}, cookie, true)
	if status != 200 {
		t.Fatalf("create project failed: %d %v", status, proj)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "demo", "repository": "demo"}, cookie, true)
	if status != 200 {
		t.Fatalf("create app failed: %d %v", status, app)
	}
	status, regConn, _ := call(t, s, "POST", "/api/registries", store.Row{
		"name": "本地模拟仓", "server": reg.URL, "insecure": true, "tiers": []string{"dev", "test", "prod"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create registry failed: %d %v", status, regConn)
	}

	insertUnknownJob := func(tag string) int64 {
		id, err := store.Insert(ctx, s.DB.SQL, "jobs", store.Row{
			"project_id":       proj["id"],
			"app_id":           app["id"],
			"registry_id":      regConn["id"],
			"registry_version": regConn["version"],
			"repository":       "team/demo",
			"new_tag":          tag,
			"image":            strings.TrimPrefix(reg.URL, "http://") + "/team/demo:" + tag,
			"mode":             "full",
			"status":           "unknown",
			"step":             "push",
			"created_by":       1,
			"created_at":       now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	job404 := insertUnknownJob("1.0.1")
	status, res, _ := call(t, s, "POST", "/api/jobs/"+strconv.FormatInt(job404, 10)+"/reconcile", nil, cookie, true)
	if status != 200 || res["status"] != "failed" || store.Bool(res["found"]) {
		t.Fatalf("404 tag should reconcile cleanly to failed: %d %v", status, res)
	}
	row404, err := s.DB.One(ctx, "SELECT status,error FROM jobs WHERE id=$1", job404)
	if err != nil || row404["status"] != "failed" {
		t.Fatalf("job404 DB row not updated to failed: %v %v", row404, err)
	}

	job500 := insertUnknownJob("1.0.2")
	status, res, _ = call(t, s, "POST", "/api/jobs/"+strconv.FormatInt(job500, 10)+"/reconcile", nil, cookie, true)
	if status != 502 {
		t.Fatalf("5xx registry error should keep 502: %d %v", status, res)
	}
	row500, err := s.DB.One(ctx, "SELECT status FROM jobs WHERE id=$1", job500)
	if err != nil || row500["status"] != "unknown" {
		t.Fatalf("job500 must remain unknown on transient 5xx: %v %v", row500, err)
	}
}

func TestResourceCheckMultiHopBFS(t *testing.T) {
	t.Setenv("SWR_ALLOW_LOOPBACK_CHECK", "true")
	s := testServer(t)
	cookie := loginTest(t, s)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	portNum, _ := strconv.Atoi(portStr)

	status, dbRes, _ := call(t, s, "POST", "/api/resources", store.Row{
		"name": "main-gauss-db", "type": "gauss_db", "scope_type": "platform", "scope_id": 0,
		"attributes": store.Row{"host": host, "port": portNum},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create gauss_db failed: %d %v", status, dbRes)
	}
	status, schemaRes, _ := call(t, s, "POST", "/api/resources", store.Row{
		"name": "orders-schema", "type": "gauss_schema", "scope_type": "platform", "scope_id": 0,
		"parent_id":  dbRes["id"],
		"attributes": store.Row{"database": "orders", "schema": "public"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create gauss_schema failed: %d %v", status, schemaRes)
	}
	status, userRes, _ := call(t, s, "POST", "/api/resources", store.Row{
		"name": "orders-user", "type": "gauss_user", "scope_type": "platform", "scope_id": 0,
		"parent_id":  schemaRes["id"],
		"attributes": store.Row{"user": "app", "password": "secret"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create gauss_user failed: %d %v", status, userRes)
	}

	userCheckURL := "/api/resources/" + strconv.FormatInt(store.Int(userRes["id"]), 10) + "/check"
	status, chk, _ := call(t, s, "POST", userCheckURL, nil, cookie, true)
	if status != 200 || chk["status"] != "success" || !strings.Contains(store.String(chk["message"]), "main-gauss-db") {
		t.Fatalf("multi-hop resource check should reach gauss_db through gauss_schema: %d %v", status, chk)
	}

	_ = ln.Close()
	status, chk, _ = call(t, s, "POST", userCheckURL, nil, cookie, true)
	if status != 200 || chk["status"] != "failed" || !strings.Contains(store.String(chk["message"]), "main-gauss-db") {
		t.Fatalf("multi-hop resource check should fail after listener closes: %d %v", status, chk)
	}
}

func TestRevealSystemFieldUnitIDAndUnitAttributesAndLoadBalancerELB(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()

	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "联调环境", "code": "qa-fix", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatalf("create env failed: %d %v", status, env)
	}
	eid := store.Int(env["id"])
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "订单项目", "slug": "orders-fix"}, cookie, true)
	if status != 200 {
		t.Fatalf("create project failed: %d %v", status, proj)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "orders-api", "repository": "orders-api"}, cookie, true)
	if status != 200 {
		t.Fatalf("create app failed: %d %v", status, app)
	}
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: https://10.0.0.1:6443\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	status, cluster, _ := call(t, s, "POST", "/api/clusters", store.Row{
		"name": "qa-fix-cluster", "kubeconfig": kubeYAML, "tiers": []string{"test"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create cluster failed: %d %v", status, cluster)
	}
	status, ns, _ := call(t, s, "POST", "/api/namespaces", store.Row{
		"cluster_id": cluster["id"], "environment_id": eid, "name": "qa-ns", "tier": "test",
		"policy": store.Row{"service_types": []string{"ClusterIP", "LoadBalancer"}, "require_readiness_probe": false, "resources": store.Row{"require_limits": false}},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create namespace failed: %d %v", status, ns)
	}
	status, _, _ = call(t, s, "POST", "/api/projects/"+strconv.FormatInt(store.Int(proj["id"]), 10)+"/namespaces", store.Row{"namespace_id": ns["id"]}, cookie, true)
	if status != 200 {
		t.Fatalf("assign namespace failed: %d", status)
	}
	status, _, _ = call(t, s, "PUT", "/api/namespaces/"+strconv.FormatInt(store.Int(ns["id"]), 10)+"/profile", store.Row{
		"profile": store.Row{"defaults": store.Row{"replicas": 1}},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("save namespace profile failed: %d", status)
	}
	sid := createEnvironmentUnit(t, s, cookie, eid, store.Row{"project_id": proj["id"], "app_id": app["id"], "namespace_id": ns["id"], "name": "orders-svc"}, store.Row{
		"mode":     "managed",
		"replicas": 1,
		"service":  store.Row{"enabled": true, "type": "LoadBalancer", "port": 8080, "target_port": 8080},
		"ingress":  store.Row{"enabled": false},
	})

	// 1. Unit attributes whitelist supports serviceCode & containerType, rejects invalid containerType, and projects SERVICE_CODE
	unitURL := "/api/environments/" + strconv.FormatInt(eid, 10) + "/units/" + strconv.FormatInt(sid, 10)
	status, unit, _ := call(t, s, "GET", unitURL, nil, cookie, false)
	if status != 200 {
		t.Fatalf("get unit failed: %d %v", status, unit)
	}
	for _, bad := range []store.Row{{"attributes": store.Row{"containerType": "docker"}}, {"attributes": store.Row{"containerType": "cae"}}, {"lifecycle_mode": "inventory"}} {
		bad["base_version"] = unit["version"]
		status, detail, _ := call(t, s, "PUT", unitURL, bad, cookie, true)
		if status != 400 {
			t.Fatalf("unsupported runtime must be rejected: %d %v", status, detail)
		}
	}
	status, unit, _ = call(t, s, "PUT", unitURL, store.Row{
		"base_version": unit["version"],
		"attributes": store.Row{
			"appId": "APP-01", "opAccount": "op-user", "templateRenterScope": "global",
			"serviceCode": "ORD-SVC", "containerType": "cce",
		},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("saving 5 unit attributes failed: %d %v", status, unit)
	}
	status, eff, _ := call(t, s, "GET", "/api/services/"+strconv.FormatInt(sid, 10)+"/effective-config", nil, cookie, false)
	if status != 200 {
		t.Fatalf("effective-config failed: %d %v", status, eff)
	}
	foundServiceCode := false
	for _, raw := range store.Array(eff["env"]) {
		entry := store.Object(raw)
		if entry["key"] == "SERVICE_CODE" && entry["value"] == "ORD-SVC" && store.Object(entry["origin"])["source_label"] == "部署单元属性" {
			foundServiceCode = true
			break
		}
	}
	if !foundServiceCode {
		t.Fatalf("expected SERVICE_CODE=ORD-SVC with source_label=部署单元属性 in effective config, got %v", eff["env"])
	}

	// 2. Reveal system-config secret supports unit_id via BOTH JSON body and URL query string
	status, field, _ := call(t, s, "POST", "/api/environments/"+strconv.FormatInt(eid, 10)+"/system-config", store.Row{
		"key": "API_TOKEN", "kind": "secret_env", "value": "env-secret-value", "enabled": true,
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create env secret failed: %d %v", status, field)
	}
	fid := store.Int(field["id"])
	status, sysPage, _ := call(t, s, "GET", "/api/environments/"+strconv.FormatInt(eid, 10)+"/system-config?view=sensitive&unit_id="+strconv.FormatInt(sid, 10)+"&key=API_TOKEN", nil, cookie, false)
	if status != 200 || len(store.Array(sysPage["items"])) != 1 {
		t.Fatalf("get sensitive system-config failed: %d %v", status, sysPage)
	}
	baseVer := store.Object(store.Array(sysPage["items"])[0])["base_version"]
	status, unitOverrideResp, _ := call(t, s, "PUT", "/api/environments/"+strconv.FormatInt(eid, 10)+"/system-config/"+strconv.FormatInt(fid, 10), store.Row{
		"unit_id": sid, "base_version": baseVer, "value": "unit-override-secret", "enabled": true,
	}, cookie, true)
	if status != 200 {
		t.Fatalf("set unit secret override failed: %d %v", status, unitOverrideResp)
	}
	revealBase := "/api/environments/" + strconv.FormatInt(eid, 10) + "/system-config/" + strconv.FormatInt(fid, 10) + "/reveal"
	status, revBody, _ := call(t, s, "POST", revealBase, store.Row{"unit_id": sid}, cookie, true)
	if status != 200 || revBody["value"] != "unit-override-secret" {
		t.Fatalf("reveal with JSON body unit_id should return unit override: %d %v", status, revBody)
	}
	status, revQuery, _ := call(t, s, "POST", revealBase+"?unit_id="+strconv.FormatInt(sid, 10), nil, cookie, true)
	if status != 200 || revQuery["value"] != "unit-override-secret" {
		t.Fatalf("reveal with query unit_id should return unit override: %d %v", status, revQuery)
	}

	// 3. LoadBalancer Service receives ELB annotations even when ingress.enabled=false
	status, elbRes, _ := call(t, s, "POST", "/api/resources", store.Row{
		"name": "qa-fix-elb", "type": "elb", "scope_type": "environment", "scope_id": eid,
		"attributes": store.Row{"instance_id": "elb-uuid-999", "elb_class": "performance", "ingress_class": "cce", "port": 443},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create elb resource failed: %d %v", status, elbRes)
	}
	status, unit, _ = call(t, s, "GET", unitURL, nil, cookie, false)
	if status != 200 {
		t.Fatalf("refresh unit before elb bind failed: %d %v", status, unit)
	}
	status, bindResp, _ := call(t, s, "PUT", unitURL, store.Row{
		"base_version": unit["version"],
		"bindings":     []store.Row{{"resource_id": elbRes["id"], "version": elbRes["version"]}},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("bind elb to unit failed: %d %v", status, bindResp)
	}
	svcRow, err := s.service(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	objects, _, err := s.render(ctx, svcRow, "registry.example/team/orders-api@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 0)
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	foundLB := false
	for _, obj := range objects {
		if obj["kind"] == "Service" {
			foundLB = true
			ann := store.Object(store.Object(obj["metadata"])["annotations"])
			if ann["kubernetes.io/elb.id"] != "elb-uuid-999" || ann["kubernetes.io/elb.class"] != "performance" {
				t.Fatalf("LoadBalancer Service missing ELB annotations when ingress disabled: %v", ann)
			}
		}
	}
	if !foundLB {
		t.Fatal("rendered objects missing LoadBalancer Service")
	}

	// D-07: an environment unit takes configuration from the environment catalog only. An environment config set
	// does not reach it, and a config set aimed at the unit itself is refused.
	status, _, _ = call(t, s, "POST", "/api/config-sets", store.Row{"scope_type": "environment", "scope_id": eid, "kind": "env", "name": "legacy", "entries": []any{store.Row{"key": "LEGACY_ONLY", "value": "x"}}}, cookie, true)
	if status != 200 {
		t.Fatalf("legacy environment config set: %d", status)
	}
	status, eff, _ = call(t, s, "GET", "/api/services/"+strconv.FormatInt(sid, 10)+"/effective-config", nil, cookie, false)
	if status != 200 || strings.Contains(store.JSON(eff), "LEGACY_ONLY") {
		t.Fatalf("an environment unit ignores legacy config sets: %d %v", status, eff["env"])
	}
	if status, body, _ := call(t, s, "POST", "/api/config-sets", store.Row{"scope_type": "service", "scope_id": sid, "kind": "env", "name": "unit-legacy", "entries": []any{store.Row{"key": "X", "value": "1"}}}, cookie, true); status != 409 {
		t.Fatalf("config sets aimed at a unit are refused: %d %v", status, body)
	}
}

func TestImportAutoDetectsOrgRegistryAndEnvironmentSelections(t *testing.T) {
	// 1. parseContainerImage unit cases
	cases := []struct {
		image, host, org, repo, tag string
	}{
		{"swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp-beta15/cnnc-erp-order:1.0.2", "swr.ndc302-region-1.huaweicloud.cnnc.cn", "metaerp-beta15", "cnnc-erp-order", "1.0.2"},
		{"localhost:5000/team/sub/app@sha256:" + strings.Repeat("a", 64), "localhost:5000", "team", "sub/app", "sha256:" + strings.Repeat("a", 64)},
		{"metaerp-beta15/orders-api:1.0", "", "metaerp-beta15", "orders-api", "1.0"},
		{"nginx:1.25", "", "", "nginx", "1.25"},
	}
	for _, tc := range cases {
		h, o, r, tag := parseContainerImage(tc.image)
		if h != tc.host || o != tc.org || r != tc.repo || tag != tc.tag {
			t.Fatalf("parseContainerImage(%q) = (%q,%q,%q,%q), want (%q,%q,%q,%q)", tc.image, h, o, r, tag, tc.host, tc.org, tc.repo, tc.tag)
		}
	}

	// 2. End-to-end import analyze + apply auto-detection
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()

	const regHost = "swr.ndc302-region-1.huaweicloud.cnnc.cn"
	const liveImage = regHost + "/metaerp-beta15/cnnc-erp-order:1.0.2"
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/erp-qa/deployments":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"cnnc-erp-order","uid":"uid-erp-1"},"spec":{"template":{"spec":{"containers":[{"name":"app","image":"` + liveImage + `"}]}}}}]}`))
		case "/apis/apps/v1/namespaces/erp-qa/daemonsets":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/apis/apps/v1/namespaces/erp-qa/deployments/cnnc-erp-order":
			_, _ = w.Write([]byte(`{"kind":"Deployment","metadata":{"name":"cnnc-erp-order","namespace":"erp-qa","uid":"uid-erp-1"},"spec":{"template":{"spec":{"containers":[{"name":"app","image":"` + liveImage + `"}]}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer kube.Close()

	status, reg, _ := call(t, s, "POST", "/api/registries", store.Row{
		"name": "华为云SWR", "server": regHost, "tiers": []string{"dev", "test", "prod"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create registry failed: %d %v", status, reg)
	}
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: " + kube.URL + "\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	status, cluster, _ := call(t, s, "POST", "/api/clusters", store.Row{
		"name": "hcs-cce", "kubeconfig": kubeYAML, "tiers": []string{"test"},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create cluster failed: %d %v", status, cluster)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{
		"name": "纳管联调环境", "code": "import-qa", "tier": "test",
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create env failed: %d %v", status, env)
	}
	status, ns, _ := call(t, s, "POST", "/api/namespaces", store.Row{
		"cluster_id": cluster["id"], "environment_id": env["id"], "name": "erp-qa", "tier": "test",
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create ns failed: %d %v", status, ns)
	}
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "ERP项目", "slug": "erp-import"}, cookie, true)
	if status != 200 {
		t.Fatalf("create project failed: %d %v", status, proj)
	}
	status, _, _ = call(t, s, "POST", "/api/projects/"+strconv.FormatInt(store.Int(proj["id"]), 10)+"/namespaces", store.Row{"namespace_id": ns["id"]}, cookie, true)
	if status != 200 {
		t.Fatalf("assign namespace failed: %d", status)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{
		"project_id": proj["id"], "name": "cnnc-erp-order", "repository": "cnnc-erp-order",
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create app failed: %d %v", status, app)
	}

	nsPath := "/api/namespaces/" + strconv.FormatInt(store.Int(ns["id"]), 10)
	status, analyzed, _ := call(t, s, "POST", nsPath+"/imports/analyze", store.Row{"source": "cluster"}, cookie, true)
	if status != 200 {
		t.Fatalf("analyze failed: %d %v", status, analyzed)
	}
	items := store.Array(analyzed["items"])
	if len(items) != 1 {
		t.Fatalf("expected 1 workload, got %v", items)
	}
	container := store.Object(store.Array(store.Object(items[0])["containers"])[0])
	if container["registry_host"] != regHost || container["organization"] != "metaerp-beta15" || container["repository"] != "cnnc-erp-order" ||
		container["tag"] != "1.0.2" || store.Int(container["registry_id"]) != store.Int(reg["id"]) || store.Int(container["matched_app_id"]) != store.Int(app["id"]) {
		t.Fatalf("analyze did not auto-detect image metadata: %v", container)
	}

	status, applied, _ := call(t, s, "POST", nsPath+"/imports/apply", store.Row{
		"source":      "cluster",
		"source_hash": analyzed["source_hash"],
		"selections": []store.Row{{
			"kind":         "Deployment",
			"name":         "cnnc-erp-order",
			"service_name": "cnnc-erp-order",
			"container":    "app",
			"app_id":       app["id"],
		}},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("apply failed: %d %v", status, applied)
	}
	resItem := store.Object(store.Array(applied["items"])[0])
	if resItem["status"] != "created" || resItem["detected_organization"] != "metaerp-beta15" || store.Int(resItem["detected_registry_id"]) != store.Int(reg["id"]) {
		t.Fatalf("apply did not return detected metadata: %v", resItem)
	}

	// 纳管只返回建议，不改写应用、项目授权与环境资源绑定（问题清单 P0-3）。
	suggestions := map[string]store.Row{}
	for _, raw := range store.Array(resItem["suggestions"]) {
		item := store.Object(raw)
		key := store.String(item["type"])
		if key == "environment_slot" {
			key += ":" + store.String(item["requirement"])
		}
		suggestions[key] = item
	}
	if tier := suggestions["app_tier_target"]; tier == nil || tier["tier"] != "test" || tier["organization"] != "metaerp-beta15" || !store.Bool(tier["allowed"]) {
		t.Fatalf("expected app tier target suggestion: %v", resItem["suggestions"])
	}
	if grant := suggestions["project_registry_grant"]; grant == nil || store.Int(grant["registry_id"]) != store.Int(reg["id"]) || grant["organization"] != "metaerp-beta15" {
		t.Fatalf("expected registry grant suggestion: %v", resItem["suggestions"])
	}
	if suggestions["environment_slot:cluster"] == nil || suggestions["environment_slot:swr"] == nil {
		t.Fatalf("expected environment slot suggestions: %v", resItem["suggestions"])
	}
	untouched, err := s.get(ctx, "apps", store.Int(app["id"]))
	if err != nil || store.String(store.Object(untouched["data"])["organization"]) != "" || store.Object(untouched["data"])["tier_organizations"] != nil {
		t.Fatalf("import must not write app organization: %v %v", untouched, err)
	}
	if grants, err := s.DB.Query(ctx, "SELECT 1 FROM project_registry_orgs WHERE project_id=$1", proj["id"]); err != nil || len(grants) != 0 {
		t.Fatalf("import must not grant registry orgs: %v %v", grants, err)
	}
	if sels, err := s.DB.Query(ctx, "SELECT 1 FROM environment_selections WHERE environment_id=$1", env["id"]); err != nil || len(sels) != 0 {
		t.Fatalf("import must not bind environment slots: %v %v", sels, err)
	}

	// 具备权限的用户逐项确认建议：应用分环境位置、项目组织授权，环境槽位在环境页绑定。
	appPath := "/api/apps/" + strconv.FormatInt(store.Int(app["id"]), 10)
	status, tiered, _ := call(t, s, "PUT", appPath+"/tier-targets/test", store.Row{"organization": "metaerp-beta15"}, cookie, true)
	if status != 200 || store.Object(tiered["tier_organizations"])["test"] != "metaerp-beta15" {
		t.Fatalf("confirm tier target failed: %d %v", status, tiered)
	}
	grantPath := "/api/projects/" + strconv.FormatInt(store.Int(proj["id"]), 10) + "/registry-orgs/grant"
	status, granted, _ := call(t, s, "POST", grantPath, store.Row{"registry_id": reg["id"], "organization": "metaerp-beta15"}, cookie, true)
	if status != 200 || !store.Bool(granted["created"]) {
		t.Fatalf("confirm registry grant failed: %d %v", status, granted)
	}
	if status, again, _ := call(t, s, "POST", grantPath, store.Row{"registry_id": reg["id"], "organization": "metaerp-beta15"}, cookie, true); status != 200 || store.Bool(again["created"]) {
		t.Fatalf("grant must be idempotent: %d %v", status, again)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id,target_version,target_organization) VALUES($1,'cluster','cluster',$2,0,''),($1,'swr','swr',$3,0,'')", env["id"], cluster["id"], reg["id"]); err != nil {
		t.Fatal(err)
	}
	nsRow, _ := s.get(ctx, "namespaces", store.Int(ns["id"]))
	if relReg, err := s.releaseRegistry(ctx, nsRow); err != nil || store.Int(relReg["target_id"]) != store.Int(reg["id"]) {
		t.Fatalf("releaseRegistry should succeed after binding slots: %v %v", relReg, err)
	}

	// 只有 service.create 的纳管者：建议标记为不可确认，确认接口拒绝。
	operator := workspaceUser(t, s, cookie, "import-operator", false)
	code, me, _ := call(t, s, "GET", "/api/auth/me", nil, operator, false)
	if code != 200 {
		t.Fatal(code, me)
	}
	for _, binding := range []store.Row{
		{"subject_id": me["id"], "role": "namespace_owner", "scope_type": "namespace", "scope_id": ns["id"]},
		{"subject_id": me["id"], "role": "project_viewer", "scope_type": "project", "scope_id": proj["id"]},
	} {
		if code, result, _ := call(t, s, "POST", "/api/bindings", binding, cookie, true); code != 200 {
			t.Fatal(code, result)
		}
	}
	if code, _, _ := call(t, s, "PUT", appPath+"/tier-targets/prod", store.Row{"organization": "cnnc-erp-pro"}, operator, true); code != 403 {
		t.Fatalf("operator must not change app tier targets, got %d", code)
	}
	if code, _, _ := call(t, s, "POST", grantPath, store.Row{"registry_id": reg["id"], "organization": "cnnc-erp-pro"}, operator, true); code != 403 {
		t.Fatalf("operator must not grant registry orgs, got %d", code)
	}

	// Verify build-targets automatically selects the detected org as default
	status, targets, _ := call(t, s, "GET", "/api/apps/"+strconv.FormatInt(store.Int(app["id"]), 10)+"/build-targets?environment_id="+strconv.FormatInt(store.Int(env["id"]), 10), nil, cookie, false)
	if status != 200 {
		t.Fatalf("build-targets failed: %d %v", status, targets)
	}
	targetItems := store.Array(targets["items"])
	if len(targetItems) != 1 || store.Object(targetItems[0])["organization"] != "metaerp-beta15" || !store.Bool(store.Object(targetItems[0])["default"]) {
		t.Fatalf("build-targets should auto-default to detected org: %v", targetItems)
	}
}
