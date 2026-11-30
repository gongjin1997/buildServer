package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// OLD-REL-05: a write that may not have completed is replayed instead of trusting a read-back that only shows
// the desired fields are present; quantity equivalence is limited to resource quantities.
func TestReleaseRecoveryReplaysUncertainWrites(t *testing.T) {
	live := `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"unit-configmap","namespace":"ns","uid":"cm-1"},"data":{"A":"1","REMOVED":"stale"}}`
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(live)) }))
	defer kube.Close()
	k := &delivery.KubeClient{URL: kube.URL, HTTP: kube.Client()}
	desired := store.Row{"apiVersion": "v1", "kind": "ConfigMap", "metadata": store.Row{"name": "unit-configmap", "namespace": "ns"}, "data": store.Row{"A": "1"}}
	key := "apply/" + objectKey(desired)
	journal := func(state string) *releaseStepJournal {
		return &releaseStepJournal{steps: map[string]store.Row{key: {"object_key": objectKey(desired), "action": "apply", "state": state, "uid": "cm-1"}}}
	}
	ctx := context.Background()
	if uid, found, err := journal("writing").reconcileApply(ctx, k, desired, false); err != nil || found || uid != "cm-1" {
		t.Fatalf("an unconfirmed write must be replayed: %q %v %v", uid, found, err)
	}
	if _, found, err := journal("writing").reconcileApply(ctx, k, desired, true); err != nil || !found {
		t.Fatalf("a takeover write pins the live version and keeps the read-back match: %v %v", found, err)
	}
	if _, found, err := journal("applied").reconcileApply(ctx, k, desired, false); err != nil || !found {
		t.Fatalf("a confirmed write is reused: %v %v", found, err)
	}
}

func TestReleaseQuantityEquivalenceOnlyForResourceQuantities(t *testing.T) {
	if !includesReleaseFields(store.Row{"resources": store.Row{"requests": store.Row{"cpu": "500m"}}}, store.Row{"resources": store.Row{"requests": store.Row{"cpu": "0.5"}}}) {
		t.Fatal("resource quantities compare by value")
	}
	if !includesReleaseFields(store.Row{"metrics": []any{store.Row{"resource": store.Row{"target": store.Row{"averageValue": "1Gi"}}}}},
		store.Row{"metrics": []any{store.Row{"resource": store.Row{"target": store.Row{"averageValue": "1024Mi"}}}}}) {
		t.Fatal("HPA average values compare by value")
	}
	for _, c := range [][2]string{{"1000", "1k"}, {"1000", "1e3"}, {"0.1", "100m"}} {
		if includesReleaseFields(store.Row{"data": store.Row{"A": c[0]}}, store.Row{"data": store.Row{"A": c[1]}}) {
			t.Fatalf("configuration values compare exactly: %q vs %q", c[0], c[1])
		}
		env := func(v string) store.Row { return store.Row{"env": []any{store.Row{"name": "X", "value": v}}} }
		if includesReleaseFields(env(c[0]), env(c[1])) {
			t.Fatalf("environment values compare exactly: %q vs %q", c[0], c[1])
		}
	}
}

// OLD-REL-07: the approval clock restarts whenever a release returns to approval; an expiring release that already
// wrote objects is reconciled instead of cancelled, and every expiry is logged and audited.
func TestPendingApprovalExpiryUsesLatestRequest(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	project, err := store.Insert(ctx, s.DB.SQL, "projects", store.Row{"name": "审批时钟", "slug": "approval-clock", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	cluster, err := s.DB.One(ctx, "SELECT id FROM clusters WHERE deleted_at IS NULL LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	ns, err := store.Insert(ctx, s.DB.SQL, "namespaces", store.Row{"name": "approval-clock", "cluster_id": cluster["id"], "tier": "test", "policy_json": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	hoursAgo := func(h int) string {
		return time.Now().Add(-time.Duration(h) * time.Hour).UTC().Format(time.RFC3339Nano)
	}
	insert := func(created, requested string, phase string) int64 {
		t.Helper()
		row := store.Row{"project_id": project, "namespace_id": ns, "status": "pending_approval", "image": "registry.invalid/app:1", "created_at": created, "release_phase": phase}
		if requested != "" {
			row["approval_requested_at"] = requested
		}
		id, err := store.Insert(ctx, s.DB.SQL, "deployments", row)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	reRequested := insert(hoursAgo(30), hoursAgo(1), "planned")
	stale := insert(hoursAgo(30), hoursAgo(25), "planned")
	legacy := insert(hoursAgo(26), "", "planned")
	recovering := insert(hoursAgo(30), hoursAgo(25), "recovering")
	s.expirePendingApprovals(ctx)
	status := func(id int64) store.Row {
		t.Helper()
		r, err := s.DB.One(ctx, "SELECT status,error FROM deployments WHERE id=$1", id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := status(reRequested); r["status"] != "pending_approval" {
		t.Fatalf("a release sent back for approval an hour ago keeps its approval window: %v", r)
	}
	if r := status(stale); r["status"] != "cancelled" {
		t.Fatalf("stale approvals are cancelled: %v", r)
	}
	if r := status(legacy); r["status"] != "cancelled" {
		t.Fatalf("rows without a request time fall back to the creation time: %v", r)
	}
	if r := status(recovering); r["status"] != "unknown" || !strings.Contains(store.String(r["error"]), "核对") {
		t.Fatalf("a release with written objects is reconciled, not cancelled: %v", r)
	}
	audits, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM audit_logs WHERE action='deployment.expire'")
	if err != nil || store.Int(audits["n"]) != 3 {
		t.Fatalf("every expiry is audited: %v %v", audits, err)
	}
	logged, err := os.ReadFile(filepath.Join(s.Config.DataDir, "deployments", fmt.Sprint(stale)+".log"))
	if err != nil || !strings.Contains(string(logged), "审批超过 24 小时未处理") {
		t.Fatalf("the expiry is written to the release log: %q %v", logged, err)
	}
}

func TestNamespacePolicyIsValidatedOnSave(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"items":[]}`)) }))
	defer kube.Close()
	kubeYAML := "apiVersion: v1\nkind: Config\ncurrent-context: ctx\nclusters:\n- name: c\n  cluster:\n    server: " + kube.URL + "\n    insecure-skip-tls-verify: true\nusers:\n- name: u\n  user:\n    token: fixture-token\ncontexts:\n- name: ctx\n  context:\n    cluster: c\n    user: u\n"
	status, cluster, _ := call(t, s, "POST", "/api/clusters", store.Row{"name": "policy-cluster", "kubeconfig": kubeYAML, "tiers": []string{"test"}}, cookie, true)
	if status != 200 {
		t.Fatal(status, cluster)
	}
	status, ns, _ := call(t, s, "POST", "/api/namespaces", store.Row{"cluster_id": cluster["id"], "name": "policy-check", "tier": "test"}, cookie, true)
	if status != 200 {
		t.Fatal(status, ns)
	}
	path := fmt.Sprintf("/api/namespaces/%d", store.Int(ns["id"]))
	base := store.Row{"cluster_id": cluster["id"], "name": "policy-check", "tier": "test"}
	for _, bad := range []store.Row{{"rollout_timeout": 0}, {"deploy_windows": []any{store.Row{"tz": "Mars/Base", "start": "08:00", "end": "18:00", "days": []any{1}}}}} {
		body := store.Clone(base)
		body["policy"] = bad
		if status, resp, _ := call(t, s, "PUT", path, body, cookie, true); status != 400 {
			t.Fatalf("invalid policy %v must be rejected: %d %v", bad, status, resp)
		}
	}
	body := store.Clone(base)
	body["policy"] = store.Row{"rollout_timeout": 900, "min_approvals": 2}
	if status, resp, _ := call(t, s, "PUT", path, body, cookie, true); status != 200 {
		t.Fatalf("valid policy saved: %d %v", status, resp)
	}
}

// OLD-REL-09: when the workload is renamed (here by the namespace naming rule), the release removes the previous
// workload of the same service instead of leaving it running beside the new one, asks for approval, and retires
// the old target pointer.
func TestRenamedWorkloadRetiresThePreviousTarget(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	nid := store.Int(service["namespace_id"])
	status, first := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(status, first)
	}
	if d := executeTest(t, s, store.Int(first["id"])); d["status"] != "success" {
		t.Fatal(d["status"], d["error"])
	}
	profile := store.Clone(delivery.Defaults.Profile)
	naming := store.Clone(store.Object(profile["naming"]))
	naming["deployment"] = "{base}-workload"
	profile["naming"] = naming
	if _, err = s.DB.Exec(ctx, "UPDATE environment_profiles SET profile=$1 WHERE namespace_id=$2", store.JSON(profile), nid); err != nil {
		t.Fatal(err)
	}
	plan := snapshotTestPlan(t, s, svc, job, c)
	code, second := submitPlanTest(s, svc, job, c, plan["preview_token"], "renamed-workload-1")
	if code != 200 || second["status"] != "pending_approval" {
		t.Fatalf("removing the previous workload needs an approval: %d %v", code, second)
	}
	manifest, err := s.DB.One(ctx, "SELECT inputs FROM deployment_manifests WHERE deployment_id=$1", second["id"])
	if err != nil {
		t.Fatal(err)
	}
	inputs := store.Object(manifest["inputs"])
	removed := []string{}
	for _, raw := range store.Array(inputs["removals"]) {
		removed = append(removed, objectKey(store.Object(raw)))
	}
	if !strings.Contains(strings.Join(removed, ","), "Deployment/orders-app") || len(store.Array(inputs["retired_targets"])) != 1 {
		t.Fatalf("the previous workload is planned for removal: %v %v", removed, inputs["retired_targets"])
	}
	code, approver, _ := call(t, s, "POST", "/api/users", store.Row{"username": "rename-approver", "password": "ReviewTest1234", "enabled": true}, c, true)
	if code != 200 {
		t.Fatal(code, approver)
	}
	aid := store.Int(approver["id"])
	if err = store.Update(ctx, s.DB.SQL, "users", aid, store.Row{"must_change_password": false}); err != nil {
		t.Fatal(err)
	}
	role, err := store.Insert(ctx, s.DB.SQL, "custom_roles", store.Row{"code": "rename-approver-role", "name": "rename approver", "scope_type": "namespace", "permissions": store.JSON([]string{"deploy.approve"}), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	for table, row := range map[string]store.Row{
		"role_bindings": {"subject_type": "user", "subject_id": aid, "role": "rename-approver-role", "custom_role_id": role, "scope_type": "namespace", "scope_id": nid, "created_at": now()},
		"approvals":     {"deployment_id": second["id"], "approver_id": aid, "decision": "approved", "created_at": now()},
	} {
		if _, err = store.Insert(ctx, s.DB.SQL, table, row); err != nil {
			t.Fatal(table, err)
		}
	}
	if d := executeTest(t, s, store.Int(second["id"])); d["status"] != "success" {
		t.Fatalf("the approved release succeeds: %v %v", d["status"], d["error"])
	}
	pointers, err := s.DB.Query(ctx, "SELECT target_key,deployment_id FROM deployment_active_targets WHERE service_id=$1", svc)
	if err != nil || len(pointers) != 1 || store.Int(pointers[0]["deployment_id"]) != store.Int(second["id"]) {
		t.Fatalf("only the renamed workload's target remains: %v %v", pointers, err)
	}
}

// OLD-REL-11: a release whose executor stopped renewing its lease is queued again once as recovering; a second
// expiry, a configuration-batch item or a recycled unit waits for a person.
func TestExpiredReleaseLeasesRecoverOnce(t *testing.T) {
	s, svc, _, _, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	// One active release per service: each case gets its own service.
	units := 0
	insert := func(status string, recoveries int) int64 {
		t.Helper()
		units++
		unit, err := store.Insert(ctx, s.DB.SQL, "services", store.Row{"name": fmt.Sprintf("lease-unit-%d", units), "project_id": service["project_id"], "namespace_id": service["namespace_id"], "app_id": service["app_id"], "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		id, err := store.Insert(ctx, s.DB.SQL, "deployments", store.Row{"project_id": service["project_id"], "service_id": unit, "namespace_id": service["namespace_id"],
			"status": status, "image": "registry.invalid/app:1", "release_phase": "rollout", "lease_owner": "gone-worker", "lease_until": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano),
			"lease_recoveries": recoveries, "created_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := insert("verifying", 0)
	again := insert("applying", 1)
	s.reclaimExpiredReleaseLeases(ctx)
	row := func(id int64) store.Row {
		t.Helper()
		r, err := s.DB.One(ctx, "SELECT status,release_phase,lease_owner,lease_recoveries FROM deployments WHERE id=$1", id)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := row(first); r["status"] != "queued" || r["release_phase"] != "recovering" || r["lease_owner"] != nil || store.Int(r["lease_recoveries"]) != 1 {
		t.Fatalf("the first expiry is recovered automatically: %v", r)
	}
	if r := row(again); r["status"] != "unknown" {
		t.Fatalf("a recovery that also expires waits for a person: %v", r)
	}
	logged, err := os.ReadFile(filepath.Join(s.Config.DataDir, "deployments", fmt.Sprint(first)+".log"))
	if err != nil || !strings.Contains(string(logged), "重新排队") {
		t.Fatalf("the recovery is logged: %q %v", logged, err)
	}
	recycled := insert("verifying", 0)
	if _, err = s.DB.Exec(ctx, "UPDATE services SET deleted_at=CURRENT_TIMESTAMP WHERE id=(SELECT service_id FROM deployments WHERE id=$1)", recycled); err != nil {
		t.Fatal(err)
	}
	s.reclaimExpiredReleaseLeases(ctx)
	if r := row(recycled); r["status"] != "unknown" {
		t.Fatalf("a recycled unit's release is not resumed automatically: %v", r)
	}
}

// OLD-REL-12: the namespace probe also covers what releases delete, list and extend; those gaps are warnings.
func TestNamespaceProbeCoversCleanupAndExtensionPermissions(t *testing.T) {
	deny := map[string]bool{}
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"metadata":{"name":"probe-ns"}}`))
			return
		}
		var review store.Row
		_ = json.NewDecoder(r.Body).Decode(&review)
		attrs := store.Object(store.Object(review["spec"])["resourceAttributes"])
		allowed := !deny[store.String(attrs["resource"])+"/"+store.String(attrs["verb"])]
		_, _ = fmt.Fprintf(w, `{"status":{"allowed":%v}}`, allowed)
	}))
	defer kube.Close()
	k := &delivery.KubeClient{URL: kube.URL, HTTP: kube.Client()}
	check, _ := checkCCEReleaseAccess(context.Background(), k, "probe-ns")
	if check.Status != "passed" || len(check.Capabilities) != 0 {
		t.Fatalf("all permissions granted: %+v", check)
	}
	deny["ingresses/delete"], deny["pods/list"] = true, true
	check, _ = checkCCEReleaseAccess(context.Background(), k, "probe-ns")
	if check.Status != "passed" || len(check.Capabilities) != 2 || check.Capabilities[0].Status != "warning" {
		t.Fatalf("cleanup and extension gaps are warnings: %+v", check)
	}
	deny["deployments/create"] = true
	check, _ = checkCCEReleaseAccess(context.Background(), k, "probe-ns")
	if check.Status != "failed" || !strings.Contains(check.Message, "基础发布权限") {
		t.Fatalf("a missing base permission fails the probe: %+v", check)
	}
}

// OLD-REL-14: an object held by finalizers (deletionTimestamp set, same UID) is reported as an accepted deletion.
func TestDeletionWaitAcceptsFinalizerHeldObjects(t *testing.T) {
	previous := deletionAcceptGrace
	deletionAcceptGrace = 0
	defer func() { deletionAcceptGrace = previous }()
	body := `{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"old","namespace":"ns","uid":"ing-1","deletionTimestamp":"2026-11-29T00:00:00Z","finalizers":["elb.cce/listener"]}}`
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer kube.Close()
	k := &delivery.KubeClient{URL: kube.URL, HTTP: kube.Client()}
	obj := store.Row{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": store.Row{"name": "old", "namespace": "ns"}}
	j := &releaseStepJournal{ctx: context.Background(), steps: map[string]store.Row{}}
	if accepted, err := j.waitForDeletion(k, obj, "ing-1"); err != nil || !accepted {
		t.Fatalf("finalizer-held deletion is accepted: %v %v", accepted, err)
	}
	if _, err := j.waitForDeletion(k, obj, "other-uid"); err == nil {
		t.Fatal("a replaced object is still a conflict")
	}
}

// OLD-REL-15: a rollout whose status can no longer be read (expired credentials) ends at once with the reason.
func TestRolloutPollingClassifiesReadFailures(t *testing.T) {
	var written atomic.Bool
	s, svc, job, c, _ := deploymentFixture(t, false, func(w http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/deployments/") {
			if r.Method == "PATCH" && r.URL.Query().Get("dryRun") == "" {
				defer written.Store(true)
				return false
			}
			if r.Method == "GET" && written.Load() {
				write(w, 403, store.Row{"reason": "Forbidden"})
				return true
			}
		}
		return false
	})
	status, submission := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(status, submission)
	}
	d := executeTest(t, s, store.Int(submission["id"]))
	if d["status"] != "unknown" || !strings.Contains(store.String(d["error"]), "凭据已失效或缺少读取权限") {
		t.Fatalf("an unreadable rollout ends with the reason: %v %v", d["status"], d["error"])
	}
}

// OLD-REL-18: cleanup reference lists are paged and shared by the checks of one release phase.
func TestCleanupListsArePagedAndShared(t *testing.T) {
	var requests atomic.Int32
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Query().Get("limit") != "500" {
			t.Errorf("list without a page size: %s", r.URL.RawQuery)
		}
		if r.URL.Query().Get("continue") == "" {
			_, _ = w.Write([]byte(`{"metadata":{"continue":"page-2"},"items":[{"metadata":{"name":"a"}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"metadata":{},"items":[{"metadata":{"name":"b"}}]}`))
	}))
	defer kube.Close()
	k := &delivery.KubeClient{URL: kube.URL, HTTP: kube.Client()}
	ctx := withKubeListCache(context.Background())
	items, err := listNamespaced(ctx, k, "/api/v1/namespaces/ns/pods")
	if err != nil || len(items) != 2 || requests.Load() != 2 {
		t.Fatalf("both pages are read: %v %v %d", items, err, requests.Load())
	}
	if again, err := listNamespaced(ctx, k, "/api/v1/namespaces/ns/pods"); err != nil || len(again) != 2 || requests.Load() != 2 {
		t.Fatalf("the phase cache serves repeated checks: %v %d", err, requests.Load())
	}
}

// OLD-SVC-04: deleting a configuration key from a taken-over ConfigMap removes the imported value as well.
func TestTakenOverConfigMapDropsDeletedKeys(t *testing.T) {
	live := store.Row{"kind": "ConfigMap", "x-swr-native-config": store.Row{"data": store.Row{"KEEP": "enc-keep", "DROP": "enc-drop", "NATIVE_ONLY": "enc-native"}}}
	prev := store.Row{"kind": "ConfigMap", "data": store.Row{"KEEP": "1", "DROP": "2"}}
	gen := store.Row{"kind": "ConfigMap", "data": store.Row{"KEEP": "1"}}
	dropRemovedNativeConfig(live, prev, gen)
	values := store.Object(store.Object(live["x-swr-native-config"])["data"])
	if _, ok := values["DROP"]; ok {
		t.Fatal("a key removed by the platform is removed from the imported values")
	}
	if values["KEEP"] != "enc-keep" || values["NATIVE_ONLY"] != "enc-native" {
		t.Fatalf("kept and unmodeled keys stay: %v", values)
	}
}

// OLD-SVC-06: a missing optional reference does not block takeover; a missing required one names the object.
func TestTakeoverSkipsMissingOptionalReferences(t *testing.T) {
	missing := map[string]bool{"/api/v1/namespaces/ns/secrets/overrides": true}
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if missing[r.URL.Path] {
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"reason":"NotFound"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/configmaps/app-config") {
			_, _ = w.Write([]byte(`{"kind":"ConfigMap","metadata":{"name":"app-config","namespace":"ns"},"data":{"A":"1"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer kube.Close()
	k := &delivery.KubeClient{URL: kube.URL, HTTP: kube.Client()}
	work := store.Row{"kind": "Deployment", "apiVersion": "apps/v1", "metadata": store.Row{"name": "app", "namespace": "ns"}, "spec": store.Row{"template": store.Row{"spec": store.Row{
		"containers": []any{store.Row{"name": "app", "envFrom": []any{
			store.Row{"configMapRef": store.Row{"name": "app-config"}},
			store.Row{"secretRef": store.Row{"name": "overrides", "optional": true}},
		}}},
	}}}}
	if refs := optionalPodReferences(podSpec(work)); !refs["Secret/overrides"] || refs["ConfigMap/app-config"] {
		t.Fatalf("optional references: %v", refs)
	}
	s := &Server{}
	objects, shared, err := s.takeoverInventoryWithShared(context.Background(), k, "ns", work)
	if err != nil || len(objects) != 2 || len(shared) != 1 || !strings.Contains(store.String(shared[0]["purpose"]), "可选引用") {
		t.Fatalf("a missing optional secret is skipped and reported: %v %v %v", objects, shared, err)
	}
	missing["/api/v1/namespaces/ns/configmaps/app-config"] = true
	if _, _, err = s.takeoverInventoryWithShared(context.Background(), k, "ns", work); err == nil || !strings.Contains(err.Error(), "ConfigMap/app-config 不存在") {
		t.Fatalf("a missing required reference names the object: %v", err)
	}
}

// OLD-SVC-07: a taken-over Service keeps each port's protocol and node port in the adopted spec.
func TestAdoptedServiceKeepsProtocolAndNodePort(t *testing.T) {
	work := store.Row{"kind": "Deployment", "metadata": store.Row{"name": "app"}, "spec": store.Row{"replicas": 1, "selector": store.Row{"matchLabels": store.Row{"app": "app"}},
		"template": store.Row{"metadata": store.Row{"labels": store.Row{"app": "app"}}, "spec": store.Row{"containers": []any{store.Row{"name": "app", "image": "registry.invalid/app:1"}}}}}}
	svc := store.Row{"kind": "Service", "metadata": store.Row{"name": "app-svc"}, "spec": store.Row{"type": "NodePort", "ports": []any{
		store.Row{"port": 8443, "targetPort": 8443, "protocol": "TCP", "nodePort": 30443},
		store.Row{"port": 53, "targetPort": 53, "protocol": "UDP"},
	}}}
	spec, err := adoptedSpec(work, []store.Row{work, svc}, "app")
	if err != nil {
		t.Fatal(err)
	}
	ports := store.Array(store.Object(spec["service"])["ports"])
	first, second := store.Object(ports[0]), store.Object(ports[1])
	if store.Int(first["node_port"]) != 30443 || first["protocol"] != "TCP" || second["protocol"] != "UDP" || second["node_port"] != nil {
		t.Fatalf("adopted ports keep protocol and node port: %v", ports)
	}
	objects, err := delivery.Render(delivery.RenderInput{Name: "app", Namespace: "ns", Image: "registry.invalid/app:1", Spec: spec, Profile: delivery.Defaults.Profile})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objects {
		if o["kind"] == "Service" {
			rendered := store.Array(store.Object(o["spec"])["ports"])
			if store.Int(store.Object(rendered[0])["nodePort"]) != 30443 || store.Object(rendered[1])["protocol"] != "UDP" {
				t.Fatalf("rendered ports: %v", rendered)
			}
			return
		}
	}
	t.Fatal("no Service rendered")
}

// OLD-SVC-08: runtime and takeover checks read only the workload's own Pods and their events.
func TestWorkloadReadsAreNarrowed(t *testing.T) {
	var mu sync.Mutex
	seen := []string{}
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer kube.Close()
	k := &delivery.KubeClient{URL: kube.URL, HTTP: kube.Client()}
	work := store.Row{"kind": "Deployment", "metadata": store.Row{"uid": "w-1"}, "spec": store.Row{"selector": store.Row{"matchLabels": store.Row{"app": "orders"}}}}
	if _, err := workloadPods(context.Background(), k, "ns", work); err != nil {
		t.Fatal(err)
	}
	for _, path := range seen {
		if !strings.Contains(path, "labelSelector=app%3Dorders") {
			t.Fatalf("workload lists are narrowed by the selector: %s", path)
		}
	}
	seen = nil
	workloadPodEvents(context.Background(), k, "ns", map[string]bool{"orders-a": true, "orders-b": true})
	if len(seen) != 2 || !strings.Contains(strings.Join(seen, " "), "involvedObject.name%3Dorders-a") {
		t.Fatalf("a few Pods are queried by name: %v", seen)
	}
	seen = nil
	many := map[string]bool{}
	for i := range 21 {
		many[fmt.Sprintf("orders-%d", i)] = true
	}
	workloadPodEvents(context.Background(), k, "ns", many)
	if len(seen) != 1 || !strings.Contains(seen[0], "limit=500") {
		t.Fatalf("many Pods fall back to one capped namespace query: %v", seen)
	}
}

// OLD-SVC-11: re-staging a takeover drops the superseded candidate revision.
func TestRestagedTakeoverDropsSupersededCandidate(t *testing.T) {
	s, svc, _, _, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := store.Insert(ctx, s.DB.SQL, "service_revisions", store.Row{"service_id": svc, "number": 2, "spec_json": store.JSON(service["spec"]), "created_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO service_takeovers(service_id,base_revision,candidate_revision,spec,objects,live_pins,target_image,digest,plan_hash,created_by,updated_at) VALUES($1,$2,$3,'{}','','{}','img','sha256:x','old-plan',1,CURRENT_TIMESTAMP)",
		svc, service["current_revision_id"], candidate); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		return dropSupersededTakeover(ctx, tx, svc, store.Int(service["current_revision_id"]))
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.DB.Query(ctx, "SELECT id FROM service_revisions WHERE service_id=$1", svc)
	if err != nil || len(rows) != 1 || store.Int(rows[0]["id"]) != store.Int(service["current_revision_id"]) {
		t.Fatalf("only the current revision remains: %v %v", rows, err)
	}
}

// OLD-SVC-12: unbinding a resource that is not bound is reported as missing and not audited.
func TestUnbindingAbsentResourceIsMissing(t *testing.T) {
	s, svc, _, c, _ := deploymentFixture(t, false)
	status, body, _ := call(t, s, "DELETE", fmt.Sprintf("/api/services/%d/bindings/987654", svc), nil, c, true)
	if status != 404 {
		t.Fatalf("absent binding: %d %v", status, body)
	}
	audits, err := s.DB.One(context.Background(), "SELECT COUNT(*) AS n FROM audit_logs WHERE action='service.resource.unbind'")
	if err != nil || store.Int(audits["n"]) != 0 {
		t.Fatalf("no audit for a non-change: %v %v", audits, err)
	}
}

// OLD-SVC-14: takeover limitations say which container, probe or metric is the problem; a workload scaled to zero
// is told to scale up instead of waiting for a rollout.
func TestTakeoverLimitationsAreSpecific(t *testing.T) {
	if _, _, err := liveContainerDigest(store.Row{"spec": store.Row{"template": store.Row{"spec": store.Row{"containers": []any{store.Row{"name": "app", "image": "x"}}}}}}, nil, "app"); err == nil || !strings.Contains(err.Error(), "扩容至少 1 个副本") {
		t.Fatalf("zero replicas: %v", err)
	}
	work := store.Row{"kind": "Deployment", "metadata": store.Row{"name": "app"}, "spec": store.Row{"replicas": 1, "selector": store.Row{"matchLabels": store.Row{"app": "app"}},
		"template": store.Row{"spec": store.Row{"containers": []any{store.Row{"name": "app", "livenessProbe": store.Row{"grpc": store.Row{"port": 9000}}}}}}}}
	if _, err := adoptedSpec(work, []store.Row{work}, "app"); err == nil || !strings.Contains(err.Error(), "容器 app 的 livenessProbe") {
		t.Fatalf("unsupported probe: %v", err)
	}
}

// OLD-SVC-15: a template's extra Service does not count as the base Service a locked service.enabled=false governs.
func TestObjectSwitchesCountBaseObjectsOnly(t *testing.T) {
	i := delivery.RenderInput{Name: "orders", Namespace: "ns", Spec: delivery.Defaults.Spec, Profile: delivery.Defaults.Profile}
	names := delivery.ObjectNames(i)
	out := []store.Row{
		{"kind": "Service", "metadata": store.Row{"name": "orders-headless"}},
		{"kind": "Deployment", "metadata": store.Row{"name": names["deployment"]}},
	}
	if baseObjectSwitches(i, out)["Service"] {
		t.Fatal("an extra template Service is not the base Service")
	}
	out = append(out, store.Row{"kind": "Service", "metadata": store.Row{"name": names["service"]}})
	if !baseObjectSwitches(i, out)["Service"] {
		t.Fatal("the base Service counts")
	}
}

// A release whose outcome is unknown keeps its service out of the recycle bin until someone resolves it, and a
// keyed DELETE retry replays the first result.
func TestUnknownReleaseBlocksRecycle(t *testing.T) {
	s, svc, _, _, _ := deploymentFixture(t, false)
	cookie := loginTest(t, s)
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	release, err := store.Insert(ctx, s.DB.SQL, "deployments", store.Row{"project_id": service["project_id"], "service_id": svc, "namespace_id": service["namespace_id"],
		"status": "unknown", "image": "registry.invalid/app:1", "created_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	status, preview, _ := call(t, s, "POST", "/api/recycle/preview", store.Row{"target": store.Row{"type": "service", "id": svc}}, cookie, true)
	if status != 200 || store.Bool(preview["can_apply"]) || len(store.Array(preview["blockers"])) == 0 {
		t.Fatalf("an unknown release blocks recycling: %d %v", status, preview)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE deployments SET status='failed' WHERE id=$1", release); err != nil {
		t.Fatal(err)
	}
	del := func() int {
		r := httptest.NewRequest("DELETE", fmt.Sprintf("/api/services/%d", svc), nil)
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.Header.Set("Idempotency-Key", "delete-retry-0001")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if first, retry := del(), del(); first >= 300 || retry >= 300 {
		t.Fatalf("a keyed DELETE is replayed: %d then %d", first, retry)
	}
}
