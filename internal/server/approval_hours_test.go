package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// workHoursPolicy asks for one approval on workdays 08:30–17:30 (Asia/Shanghai) and none outside them.
const workHoursPolicy = `{"require_approval":true,"approval_hours":{"days":[1,2,3,4,5],"start":"08:30","end":"17:30","tz":"Asia/Shanghai"}}`

// pinReleaseClock makes releases be requested at the given Asia/Shanghai time (2027-01-09 is a Saturday,
// 2027-01-11 a Monday).
func pinReleaseClock(t *testing.T, s *Server, at string) {
	t.Helper()
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := time.ParseInLocation("2006-01-02 15:04", at, zone)
	if err != nil {
		t.Fatal(err)
	}
	s.clock = func() time.Time { return pinned }
}

func setNamespacePolicy(t *testing.T, s *Server, svc int64, policy string, tier string) int64 {
	t.Helper()
	ctx := context.Background()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	nid := store.Int(service["namespace_id"])
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET policy_json=$1,tier=$2 WHERE id=$3", policy, tier, nid); err != nil {
		t.Fatal(err)
	}
	return nid
}

func TestReleaseOutsideWorkHoursNeedsNoApproval(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	setNamespacePolicy(t, s, svc, workHoursPolicy, "test")
	pinReleaseClock(t, s, "2027-01-09 10:00")
	status, result := submitTest(t, s, svc, job, c)
	if status != 200 || result["status"] != "queued" {
		t.Fatalf("a weekend release goes ahead without approval: %d %v", status, result)
	}
	id := store.Int(result["id"])
	code, view, _ := call(t, s, "GET", "/api/deployments/"+store.String(id), nil, c, false)
	if code != 200 || view["approval_waived"] != true || store.Int(view["required_approvals"]) != 0 {
		t.Fatalf("the release shows it was requested outside the work hours: %d %v %v", code, view["approval_waived"], view["required_approvals"])
	}
	// It still runs once the work hours start: approval is judged at the time it was requested.
	pinReleaseClock(t, s, "2027-01-11 10:00")
	if d := executeTest(t, s, id); d["status"] != "success" {
		t.Fatalf("the waived release runs: %v %v", d["status"], d["error"])
	}
}

func TestReleaseInsideWorkHoursNeedsApproval(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	setNamespacePolicy(t, s, svc, workHoursPolicy, "test")
	pinReleaseClock(t, s, "2027-01-11 10:00")
	status, result := submitTest(t, s, svc, job, c)
	if status != 200 || result["status"] != "pending_approval" {
		t.Fatalf("a release in the work hours waits for approval: %d %v", status, result)
	}
	d, err := s.DB.One(context.Background(), "SELECT policy_snapshot FROM deployments WHERE id=$1", result["id"])
	if err != nil || store.Object(d["policy_snapshot"])["approval_waived"] != nil {
		t.Fatal("only waived releases are marked", d, err)
	}
	// Executing it anyway (for example after the work hours) does not skip the approval, and asking for approval again
	// later is still judged at the time the release was submitted.
	pinReleaseClock(t, s, "2027-01-11 20:00")
	if d := executeTest(t, s, store.Int(result["id"])); d["status"] != "pending_approval" {
		t.Fatalf("the approval is still required: %v %v", d["status"], d["error"])
	}
	if _, err = s.DB.Exec(context.Background(), "UPDATE deployments SET approval_requested_at=$1 WHERE id=$2", "2027-01-11T12:00:00Z", result["id"]); err != nil {
		t.Fatal(err)
	}
	code, view, _ := call(t, s, "GET", "/api/deployments/"+store.String(result["id"]), nil, c, false)
	if code != 200 || store.Int(view["required_approvals"]) != 1 || view["approval_waived"] != false {
		t.Fatalf("a release submitted in the work hours keeps needing approval: %d %v %v", code, view["required_approvals"], view["approval_waived"])
	}
}

func TestProductionReleaseNeedsApprovalAtAnyTime(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	// Work hours stored on a production namespace (an environment raised to production keeps its old policy) are ignored.
	setNamespacePolicy(t, s, svc, workHoursPolicy, "prod")
	pinReleaseClock(t, s, "2027-01-09 10:00")
	status, result := submitTest(t, s, svc, job, c)
	if status != 200 || result["status"] != "pending_approval" {
		t.Fatalf("production always waits for approval: %d %v", status, result)
	}
}

func TestRemovingObjectsNeedsApprovalOutsideWorkHours(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	nid := setNamespacePolicy(t, s, svc, workHoursPolicy, "test")
	pinReleaseClock(t, s, "2027-01-09 10:00")
	status, first := submitTest(t, s, svc, job, c)
	if status != 200 || first["status"] != "queued" {
		t.Fatal(status, first)
	}
	if d := executeTest(t, s, store.Int(first["id"])); d["status"] != "success" {
		t.Fatal(d["status"], d["error"])
	}
	profile := store.Clone(delivery.Defaults.Profile)
	naming := store.Clone(store.Object(profile["naming"]))
	naming["deployment"] = "{base}-workload"
	profile["naming"] = naming
	if _, err := s.DB.Exec(ctx, "UPDATE environment_profiles SET profile=$1 WHERE namespace_id=$2", store.JSON(profile), nid); err != nil {
		t.Fatal(err)
	}
	plan := snapshotTestPlan(t, s, svc, job, c)
	code, second := submitPlanTest(s, svc, job, c, plan["preview_token"], "work-hours-removal-1")
	if code != 200 || second["status"] != "pending_approval" {
		t.Fatalf("removing the previous workload needs approval outside the work hours too: %d %v", code, second)
	}
	d, err := s.DB.One(ctx, "SELECT policy_snapshot FROM deployments WHERE id=$1", second["id"])
	if err != nil {
		t.Fatal(err)
	}
	snapshot := store.Object(d["policy_snapshot"])
	if snapshot["approval_hours"] != nil || snapshot["approval_waived"] != nil {
		t.Fatalf("the removal snapshot asks for approval at any time: %v", snapshot)
	}
	if executed := executeTest(t, s, store.Int(second["id"])); executed["status"] != "pending_approval" {
		t.Fatalf("the removal does not run unapproved: %v", executed["status"])
	}
}

func TestProductionNamespaceRejectsWorkHours(t *testing.T) {
	s, svc, _, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	nid := setNamespacePolicy(t, s, svc, `{"require_approval":true}`, "test")
	ns, err := s.get(ctx, "namespaces", nid)
	if err != nil {
		t.Fatal(err)
	}
	body := func(tier string) store.Row {
		return store.Row{"name": ns["name"], "tier": tier, "cluster_id": ns["cluster_id"], "policy": store.Object(workHoursPolicy)}
	}
	code, saved, _ := call(t, s, "PUT", "/api/namespaces/"+store.String(nid), body("test"), c, true)
	if code != 200 {
		t.Fatalf("a test namespace takes work hours: %d %v", code, saved)
	}
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET tier='prod' WHERE id=$1", nid); err != nil {
		t.Fatal(err)
	}
	code, rejected, _ := call(t, s, "PUT", "/api/namespaces/"+store.String(nid), body("prod"), c, true)
	if code != 400 || !strings.Contains(store.String(rejected["detail"]), "生产命名空间始终需要审批") {
		t.Fatalf("production refuses work hours: %d %v", code, rejected)
	}
	code, invalid, _ := call(t, s, "PUT", "/api/namespaces/"+store.String(nid), store.Row{"name": ns["name"], "tier": "prod", "cluster_id": ns["cluster_id"],
		"policy": store.Row{"require_approval": true, "approval_hours": store.Row{"days": []any{}, "start": "08:30", "end": "17:30"}}}, c, true)
	if code != 400 || !strings.Contains(store.String(invalid["detail"]), "工作时间须至少选择一天") {
		t.Fatalf("malformed work hours are refused: %d %v", code, invalid)
	}
}
