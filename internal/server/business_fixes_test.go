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
	status, svc, _ := call(t, s, "POST", "/api/services", store.Row{
		"project_id": proj["id"], "app_id": app["id"], "namespace_id": ns["id"], "name": "orders-svc",
		"spec": store.Row{
			"mode":     "managed",
			"replicas": 1,
			"service":  store.Row{"enabled": true, "type": "LoadBalancer", "port": 8080, "target_port": 8080},
			"ingress":  store.Row{"enabled": false},
		},
	}, cookie, true)
	if status != 200 {
		t.Fatalf("create service failed: %d %v", status, svc)
	}
	sid := store.Int(svc["id"])
	if _, err := s.DB.Exec(ctx, "UPDATE services SET environment_bound=TRUE WHERE id=$1", sid); err != nil {
		t.Fatal(err)
	}

	// 1. Unit attributes whitelist supports serviceCode & containerType, rejects invalid containerType, and projects SERVICE_CODE
	unitURL := "/api/environments/" + strconv.FormatInt(eid, 10) + "/units/" + strconv.FormatInt(sid, 10)
	status, unit, _ := call(t, s, "GET", unitURL, nil, cookie, false)
	if status != 200 {
		t.Fatalf("get unit failed: %d %v", status, unit)
	}
	status, badAttr, _ := call(t, s, "PUT", unitURL, store.Row{
		"base_version": unit["version"],
		"attributes":   store.Row{"containerType": "docker"},
	}, cookie, true)
	if status != 400 {
		t.Fatalf("invalid containerType must be rejected with 400: %d %v", status, badAttr)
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
}
