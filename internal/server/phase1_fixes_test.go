package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Regression tests for the old review's phase-1 items fixed in .15 (DESIGN §14.2 OLD-*).

func TestCleanupAfterHealthyRolloutIgnoresClosedWindow(t *testing.T) {
	var closeWindow func()
	s, svc, job, c, _ := deploymentFixture(t, false, func(w http.ResponseWriter, r *http.Request) bool {
		if closeWindow != nil && r.Method == "PATCH" && strings.Contains(r.URL.Path, "/deployments/") && !strings.Contains(r.URL.RawQuery, "dryRun") {
			closeWindow()
		}
		return false
	})
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	nid := store.Int(service["namespace_id"])
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET policy_json=$1 WHERE id=$2", `{"require_approval":false,"ingress":{"enabled":true}}`, nid); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE environment_profiles SET profile=$1 WHERE namespace_id=$2", store.JSON(delivery.Merge(delivery.Defaults.Profile, store.Row{"ingress_class": "cce"})), nid); err != nil {
		t.Fatal(err)
	}
	revision := store.Int(service["current_revision_id"])
	withIngress := delivery.Merge(delivery.Defaults.Spec, store.Row{"ingress": store.Row{"enabled": true, "host": "orders.example.com"}})
	if err = store.Update(ctx, s.DB.SQL, "service_revisions", revision, store.Row{"spec_json": store.JSON(withIngress)}); err != nil {
		t.Fatal(err)
	}
	status, first := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(status, first)
	}
	if d := executeTest(t, s, store.Int(first["id"])); d["status"] != "success" {
		t.Fatal(d)
	}
	// The second release drops the Ingress; the namespace freezes right after the new Deployment is written.
	if err = store.Update(ctx, s.DB.SQL, "service_revisions", revision, store.Row{"spec_json": store.JSON(delivery.Defaults.Spec)}); err != nil {
		t.Fatal(err)
	}
	plan := snapshotTestPlan(t, s, svc, job, c)
	code, second := submitPlanTest(s, svc, job, c, plan["preview_token"], "drop-ingress-1")
	if code != 200 {
		t.Fatal(code, second)
	}
	// Retiring a managed Ingress always needs an approval; grant one from a namespace approver.
	code, approver, _ := call(t, s, "POST", "/api/users", store.Row{"username": "cleanup-approver", "password": "ReviewTest1234", "enabled": true}, c, true)
	if code != 200 {
		t.Fatal(code, approver)
	}
	aid := store.Int(approver["id"])
	if err = store.Update(ctx, s.DB.SQL, "users", aid, store.Row{"must_change_password": false}); err != nil {
		t.Fatal(err)
	}
	role, err := store.Insert(ctx, s.DB.SQL, "custom_roles", store.Row{"code": "cleanup-approver-role", "name": "cleanup approver", "scope_type": "namespace", "permissions": store.JSON([]string{"deploy.approve"}), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	for table, row := range map[string]store.Row{
		"role_bindings": {"subject_type": "user", "subject_id": aid, "role": "cleanup-approver-role", "custom_role_id": role, "scope_type": "namespace", "scope_id": nid, "created_at": now()},
		"approvals":     {"deployment_id": second["id"], "approver_id": aid, "decision": "approved", "created_at": now()},
	} {
		if _, err = store.Insert(ctx, s.DB.SQL, table, row); err != nil {
			t.Fatal(table, err)
		}
	}
	closeWindow = func() {
		_, _ = s.DB.Exec(ctx, "UPDATE namespaces SET policy_json=$1 WHERE id=$2", `{"require_approval":false,"ingress":{"enabled":true},"freeze":{"enabled":true}}`, nid)
	}
	if d := executeTest(t, s, store.Int(second["id"])); d["status"] != "success" {
		t.Fatalf("retiring objects after a healthy rollout finishes the approved release: %v %v", d["status"], d["error"])
	}
}

func TestInFlightAdoptIncludesUnknown(t *testing.T) {
	s, svc, _, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Insert(ctx, s.DB.SQL, "deployments", store.Row{"project_id": service["project_id"], "service_id": svc, "namespace_id": service["namespace_id"], "kind": "adopt", "status": "unknown", "image": "registry.invalid/test:v1", "created_at": now()}); err != nil {
		t.Fatal(err)
	}
	body := store.Row{"base_revision": service["current_revision_id"], "spec": delivery.Defaults.Spec}
	status, result, _ := call(t, s, "PUT", "/api/services/"+store.String(svc), body, c, true)
	if status != 409 || !strings.Contains(store.String(result["detail"]), "接管") {
		t.Fatalf("an adopt awaiting reconciliation still blocks spec edits: %d %v", status, result)
	}
}

func TestBuildLeaseClassifiesLostOwnership(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	id := insertLeasedJob(t, s, "push_latest", time.Now().Add(time.Minute), "other-worker")
	lease := buildLease{s, id, 1}
	if err := lease.update(ctx, "lease_until="+buildLeaseDurationSQL, ""); !errors.Is(err, errBuildLeaseLost) {
		t.Fatalf("a lease held by another worker is lost, not a transient error: %v", err)
	}
}

func TestPushLatestRecoveryAwaitsReconciliation(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	expired := insertLeasedJob(t, s, "push_latest", time.Now().Add(-time.Minute), s.WorkerID)
	if err := s.recoverExpiredBuilds(ctx); err != nil {
		t.Fatal(err)
	}
	row, err := s.DB.One(ctx, "SELECT status FROM jobs WHERE id=$1", expired)
	if err != nil || row["status"] != "unknown" {
		t.Fatalf("the version image was already pushed and verified, so the job awaits reconciliation: %v %v", row, err)
	}
	failing := insertLeasedJob(t, s, "push_latest", time.Now().Add(time.Minute), s.WorkerID)
	buildLease{s, failing, 1}.failed("版本镜像已推送，但 latest 标签推送失败")
	row, err = s.DB.One(ctx, "SELECT status FROM jobs WHERE id=$1", failing)
	if err != nil || row["status"] != "unknown" {
		t.Fatalf("a latest-tag failure after the verified push is reconcilable: %v %v", row, err)
	}
}

func insertLeasedJob(t *testing.T, s *Server, step string, until time.Time, owner string) int64 {
	t.Helper()
	ctx := context.Background()
	suffix := store.String(time.Now().UnixNano())
	proj, err := store.Insert(ctx, s.DB.SQL, "projects", store.Row{"name": "lease-" + suffix, "slug": "lease-" + suffix, "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	app, err := store.Insert(ctx, s.DB.SQL, "apps", store.Row{"project_id": proj, "name": "lease-app-" + suffix, "data": "{}", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.Insert(ctx, s.DB.SQL, "jobs", store.Row{"app_id": app, "project_id": proj, "status": "running", "step": step, "lease_owner": owner, "lease_until": until.UTC(), "fencing_token": 1, "created_by": 1, "created_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTakeoverCandidateKeepsTemplateVersion(t *testing.T) {
	svc := store.Row{"workload_template_version_id": 7, "workload_parameters": store.Row{"pre_stop": "exec"}}
	rev := takeoverRevision(svc, 3, 4, store.Row{"mode": "managed"}, 9)
	if store.Int(rev["workload_template_version_id"]) != 7 || !strings.Contains(store.String(rev["workload_parameters"]), "pre_stop") {
		t.Fatalf("the candidate keeps the template version the baseline was rendered with: %v", rev)
	}
	if rev := takeoverRevision(store.Row{}, 3, 4, store.Row{}, 9); rev["workload_template_version_id"] != nil {
		t.Fatalf("services without a pinned version use the column default: %v", rev)
	}
}

func TestMasterKeyFingerprintIsRecordedAndEnforced(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	if err := s.VerifyKeyFingerprint(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyKeyFingerprint(ctx); err != nil {
		t.Fatalf("the same key passes on later starts: %v", err)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE settings SET value='0000000000000000' WHERE key=$1", keyFingerprintSetting); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyKeyFingerprint(ctx); err == nil || !strings.Contains(err.Error(), "主密钥与数据库不匹配") {
		t.Fatalf("a different key must stop the start before credentials are decrypted: %v", err)
	}
}
