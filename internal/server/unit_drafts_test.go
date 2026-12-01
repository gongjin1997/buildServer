package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// Workloads recorded by an offline baseline become draft units of the environment: they reserve the workload,
// cannot be released or taken over, and turn into image-only units only after an online check.
func TestSnapshotWorkloadsBecomeDraftUnits(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	var liveUID atomic.Value
	liveUID.Store("uid-snapshot-1")
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/cnnc-sip-sit15/deployments/cnnc-sip-btp-sit1501-app":
			_, _ = fmt.Fprintf(w, `{"kind":"Deployment","metadata":{"name":"cnnc-sip-btp-sit1501-app","namespace":"cnnc-sip-sit15","uid":%q},
				"spec":{"template":{"spec":{"containers":[{"name":"cnnc-sip-btp-sit1501-app","image":"swr.cn-east-3.example.com/metaerp_sdk/cnnc-sip-btp:1.0.3"}]}}}}`, liveUID.Load())
		default:
			http.NotFound(w, r)
		}
	}))
	defer kube.Close()
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: " + kube.URL + "\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	status, cluster, _ := call(t, s, "POST", "/api/clusters", store.Row{"name": "sit15-cce", "kubeconfig": kubeYAML, "tiers": []string{"dev"}}, cookie, true)
	if status != 200 {
		t.Fatalf("cluster: %d %v", status, cluster)
	}
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"name": "开发 SIT15", "code": "sit15", "tier": "dev"}, cookie, true)
	if status != 200 {
		t.Fatalf("env: %d %v", status, env)
	}
	envID := store.Int(env["id"])
	status, ns, _ := call(t, s, "POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "environment_id": envID, "name": "cnnc-sip-sit15", "tier": "dev"}, cookie, true)
	if status != 200 {
		t.Fatalf("namespace: %d %v", status, ns)
	}
	status, proj, _ := call(t, s, "POST", "/api/projects", store.Row{"name": "核智枢", "slug": "cnnc-sip"}, cookie, true)
	if status != 200 {
		t.Fatalf("project: %d %v", status, proj)
	}
	status, _, _ = call(t, s, "POST", fmt.Sprintf("/api/projects/%d/namespaces", store.Int(proj["id"])), store.Row{"namespace_id": ns["id"]}, cookie, true)
	if status != 200 {
		t.Fatalf("assign namespace: %d", status)
	}
	status, app, _ := call(t, s, "POST", "/api/apps", store.Row{"project_id": proj["id"], "name": "sip-btp", "repository": "cnnc-sip-btp"}, cookie, true)
	if status != 200 {
		t.Fatalf("app: %d %v", status, app)
	}
	observations := store.Row{"workload_kind": "Deployment", "snapshot_observations": store.Row{"status": "pending_live_verification", "units": []store.Row{
		{"unit_key": "cnnc-sip-sit15/Deployment/cnnc-sip-btp-sit1501-app/cnnc-sip-btp-sit1501-app", "namespace": "cnnc-sip-sit15", "name": "cnnc-sip-btp-sit1501-app", "uid": "uid-snapshot-1", "container": "cnnc-sip-btp-sit1501-app"},
		{"unit_key": "cnnc-other/Deployment/cnnc-sip-btp-other-app/c", "namespace": "cnnc-other", "name": "cnnc-sip-btp-other-app", "uid": "uid-other", "container": "c"},
	}}}
	if _, err := s.DB.Exec(ctx, "INSERT INTO environment_app_templates(environment_id,app_id,version,spec) VALUES($1,$2,1,$3)", envID, app["id"], store.JSON(observations)); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/environments/%d", envID)
	status, plan, _ := call(t, s, "GET", base+"/snapshot-units", nil, cookie, false)
	if status != 200 || store.Int(plan["create"]) != 1 || len(store.Array(plan["items"])) != 2 {
		t.Fatalf("plan lists one creatable workload and one outside the environment: %d %v", status, plan)
	}
	if status, body, _ := call(t, s, "POST", base+"/snapshot-units", store.Row{"plan_hash": "stale"}, cookie, true); status != 409 {
		t.Fatalf("a stale plan is refused: %d %v", status, body)
	}
	status, created, _ := call(t, s, "POST", base+"/snapshot-units", store.Row{"plan_hash": plan["plan_hash"]}, cookie, true)
	if status != 200 || store.Int(created["created"]) != 1 {
		t.Fatalf("register: %d %v", status, created)
	}
	unitID := store.Int(store.Array(created["service_ids"])[0])
	svc, err := s.service(ctx, unitID)
	if err != nil {
		t.Fatal(err)
	}
	if svc["lifecycle_mode"] != "draft" || !store.Bool(svc["environment_bound"]) || store.Object(svc["spec"])["mode"] != "image_only" || store.Int(svc["environment_id"]) != envID {
		t.Fatalf("draft unit row: %v", svc)
	}
	if status, again, _ := call(t, s, "GET", base+"/snapshot-units", nil, cookie, false); status != 200 || store.Int(again["create"]) != 0 {
		t.Fatalf("registered workloads are kept: %d %v", status, again)
	}
	status, overview, _ := call(t, s, "GET", base+"/overview", nil, cookie, false)
	if status != 200 || store.Int(store.Object(overview["units"])["draft"]) != 1 {
		t.Fatalf("overview counts drafts: %d %v", status, overview)
	}
	// A draft can be neither released nor taken over, and its spec stays as recorded until verified.
	svcPath := fmt.Sprintf("/api/services/%d", unitID)
	if status, body, _ := call(t, s, "GET", svcPath+"/release-target?job_id=1", nil, cookie, false); status != 409 || body["code"] != "UNIT_DRAFT" {
		t.Fatalf("release preview refuses drafts: %d %v", status, body)
	}
	if status, body, _ := call(t, s, "POST", svcPath+"/takeover/preview", store.Row{}, cookie, true); status != 409 || body["code"] != "UNIT_DRAFT" {
		t.Fatalf("takeover refuses drafts: %d %v", status, body)
	}
	if status, body, _ := call(t, s, "PUT", svcPath, store.Row{"spec": svc["spec"], "base_revision": svc["current_revision_id"]}, cookie, true); status != 409 {
		t.Fatalf("spec edits wait for verification: %d %v", status, body)
	}
	// The live workload was recreated after the snapshot: verification asks before accepting the new object.
	liveUID.Store("uid-recreated-2")
	verify := fmt.Sprintf("%s/units/%d/verify", base, unitID)
	if status, body, _ := call(t, s, "POST", verify, store.Row{}, cookie, true); status != 409 || body["code"] != "UNIT_WORKLOAD_REPLACED" {
		t.Fatalf("replaced workloads need confirmation: %d %v", status, body)
	}
	status, verified, _ := call(t, s, "POST", verify, store.Row{"accept_replaced": true}, cookie, true)
	if status != 200 || verified["lifecycle_mode"] != "image_only" {
		t.Fatalf("verify: %d %v", status, verified)
	}
	svc, err = s.service(ctx, unitID)
	if err != nil {
		t.Fatal(err)
	}
	target := store.Object(store.Object(svc["spec"])["target"])
	if serviceLifecycleMode(svc) != "image_only" || target["uid"] != "uid-recreated-2" || target["image"] != "swr.cn-east-3.example.com/metaerp_sdk/cnnc-sip-btp:1.0.3" || target["organization"] != "metaerp_sdk" {
		t.Fatalf("verified unit follows the live workload: %v", svc)
	}
	reserved, err := s.DB.One(ctx, "SELECT uid FROM workload_targets WHERE service_id=$1", unitID)
	if err != nil || reserved["uid"] != "uid-recreated-2" {
		t.Fatalf("workload reservation follows the live UID: %v %v", reserved, err)
	}
	if status, body, _ := call(t, s, "POST", verify, store.Row{}, cookie, true); status != 409 {
		t.Fatalf("only drafts are verified: %d %v", status, body)
	}
}

func TestUnitDraftDecision(t *testing.T) {
	assigned := map[string]bool{"1/2": true}
	existing := []store.Row{{"namespace_id": int64(2), "name": "taken", "target_kind": "Deployment", "target_name": "taken-workload"},
		{"namespace_id": int64(2), "name": "recycled", "target_kind": "Deployment", "target_name": "recycled-workload", "recycled": true}}
	cases := []struct {
		w      snapshotWorkload
		action string
	}{
		{snapshotWorkload{Kind: "Deployment", Name: "new-app", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 3}, "create"},
		{snapshotWorkload{Kind: "StatefulSet", Name: "db", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 3}, "pending"},
		{snapshotWorkload{Kind: "Deployment", Name: "new-app", Container: "c", NamespaceID: 0, ProjectID: 1, AppID: 3}, "pending"},
		{snapshotWorkload{Kind: "Deployment", Name: "new-app", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 0}, "pending"},
		{snapshotWorkload{Kind: "Deployment", Name: "taken", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 3}, "keep"},
		{snapshotWorkload{Kind: "Deployment", Name: "taken-workload", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 3}, "keep"},
		{snapshotWorkload{Kind: "Deployment", Name: "new-app", Container: "c", NamespaceID: 2, ProjectID: 9, AppID: 3}, "pending"},
		{snapshotWorkload{Kind: "Deployment", Name: "Bad_Name", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 3}, "pending"},
		// A unit in the recycle bin still holds its workload; its name alone does not block a new unit.
		{snapshotWorkload{Kind: "Deployment", Name: "recycled-workload", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 3}, "pending"},
		{snapshotWorkload{Kind: "Deployment", Name: "recycled", Container: "c", NamespaceID: 2, ProjectID: 1, AppID: 3}, "create"},
	}
	for i, c := range cases {
		if action, reason := unitDraftDecision(c.w, assigned, existing); action != c.action {
			t.Fatalf("case %d: %s (%s), want %s", i, action, reason, c.action)
		}
	}
}
