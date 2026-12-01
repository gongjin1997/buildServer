package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func TestImageReleasePlanRequiredAndFrozen(t *testing.T) {
	s, svc, job, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	status, body := submitPlanTest(s, svc, job, cookie, nil, "missing-plan")
	if status != 409 || body["code"] != "RELEASE_PREVIEW_REQUIRED" {
		t.Fatalf("missing preview %d %v", status, body)
	}
	old := snapshotTestPlan(t, s, svc, job, cookie)
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	change := func(value string) {
		t.Helper()
		profile := delivery.Merge(delivery.Defaults.Profile, store.Row{"scheduling": store.Row{"node_pool": value}})
		if _, err := s.DB.Exec(ctx, "UPDATE environment_profiles SET profile=$1,version=version+1 WHERE namespace_id=$2", store.JSON(profile), service["namespace_id"]); err != nil {
			t.Fatal(err)
		}
	}
	change("first-pool")
	status, body = submitPlanTest(s, svc, job, cookie, old["preview_token"], "stale-plan-test")
	if status != 409 || body["code"] != "RELEASE_PLAN_CHANGED" {
		t.Fatalf("stale preview %d %v", status, body)
	}
	next := snapshotTestPlan(t, s, svc, job, cookie)
	status, body = submitPlanTest(s, svc, job, cookie, next["preview_token"], "freeze-plan-test")
	if status != 200 {
		t.Fatal(status, body)
	}
	id := store.Int(body["id"])
	change("second-pool")
	if d := executeTest(t, s, id); d["status"] != "success" {
		t.Fatal(d["status"], d["error"])
	}
	objects, _, err := s.readReleaseManifest(ctx, id)
	if err != nil || !strings.Contains(store.JSON(objects), "first-pool") || strings.Contains(store.JSON(objects), "second-pool") {
		t.Fatal("worker plan used later settings", err)
	}
	pointer, err := s.DB.One(ctx, "SELECT active_deployment_id FROM services WHERE id=$1", svc)
	if err != nil || store.Int(pointer["active_deployment_id"]) != id {
		t.Fatal(pointer, err)
	}
}

func TestReleaseReconcilesPartialApply(t *testing.T) {
	rejected := false
	s, svc, job, cookie, writes := deploymentFixture(t, false, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "PATCH" && r.URL.Query().Get("dryRun") == "" && strings.Contains(r.URL.Path, "/secrets/") && !rejected {
			rejected = true
			write(w, 500, store.Row{"reason": "InternalError"})
			return true
		}
		return false
	})
	status, submission := submitTest(t, s, svc, job, cookie)
	if status != 200 {
		t.Fatal(submission)
	}
	id := store.Int(submission["id"])
	if current := executeTest(t, s, id); current["status"] != "unknown" || writes() != 1 {
		t.Fatal(current["status"], current["error"], writes())
	}
	plan := snapshotTestPlan(t, s, svc, job, cookie)
	status, blocked := submitPlanTest(s, svc, job, cookie, plan["preview_token"], "partial-blocked")
	if status != 409 || blocked["code"] != "RELEASE_BUSY" {
		t.Fatal(status, blocked)
	}
	status, detail, _ := call(t, s, "GET", fmt.Sprintf("/api/deployments/%d", id), nil, cookie, false)
	if status != 200 || !store.Bool(detail["can_resume"]) || len(store.Array(store.Object(detail["release_plan"])["steps"])) != 2 {
		t.Fatal(status, detail)
	}
	status, resumed, _ := call(t, s, "POST", fmt.Sprintf("/api/deployments/%d/resume", id), store.Row{}, cookie, true)
	if status != 200 || resumed["status"] != "queued" {
		t.Fatal(status, resumed)
	}
	if current := executeTest(t, s, id); current["status"] != "success" || writes() != 4 {
		t.Fatal(current["status"], current["error"], writes())
	}
}

func TestReleasePreflightReportsMissingExternalSecretWithoutWriting(t *testing.T) {
	s, svc, job, cookie, writes := deploymentFixture(t, false, func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/secrets/default-secret") {
			write(w, 404, store.Row{"reason": "NotFound"})
			return true
		}
		return false
	})
	url := "/api/services/" + store.String(svc) + "/release-target?validate=true&job_id=" + store.String(job)
	code, result, _ := call(t, s, "GET", url, nil, cookie, false)
	deps := store.Array(result["dependencies"])
	if code != 200 || store.Bool(result["ready"]) || len(deps) != 1 || store.Object(deps[0])["status"] != "missing" || writes() != 0 {
		t.Fatal(code, result, writes())
	}
	code, submission := submitTest(t, s, svc, job, cookie)
	if code != 200 {
		t.Fatal(code, submission)
	}
	if d := executeTest(t, s, store.Int(submission["id"])); d["status"] != "failed" || writes() != 0 {
		t.Fatal(d["status"], d["error"], writes())
	}
}

func TestGovernedRuntimeFieldUsesFinalReferenceAndSource(t *testing.T) {
	config := store.Row{"env": []any{store.Row{"key": "CHOICE", "value": "", "origin": store.Row{"level": "global", "scope_type": "environment", "version": 3}}}}
	spec := delivery.Merge(delivery.Defaults.Spec, store.Row{"container": store.Row{"env": []any{store.Row{"name": "CHOICE", "value": "overlay"}, store.Row{"name": "OTHER", "value": "keep"}}}})
	input := delivery.RenderInput{Name: "unit", Namespace: "fixture", Image: "registry.invalid/app:1", Spec: spec, Profile: delivery.Defaults.Profile, Config: config}
	objects, err := delivery.Render(input)
	if err != nil {
		t.Fatal(err)
	}
	trace := delivery.WorkloadSources{}
	if err := enforceRuntimeConfiguration(input, objects, trace); err != nil {
		t.Fatal(err)
	}
	for _, obj := range objects {
		if !delivery.IsWorkload(obj["kind"]) {
			continue
		}
		env := store.Array(targetContainer(obj, "unit")["env"])
		first := store.Object(env[0])
		if first["value"] != nil || store.Object(store.Object(first["valueFrom"])["configMapKeyRef"])["key"] != "CHOICE" || store.Object(env[1])["name"] != "OTHER" {
			t.Fatalf("governed variable and its neighboring entry lost ordering %v", env)
		}
		if rows := trace[objectKey(obj)]; len(rows) != 1 || rows[0]["source"] != "环境锁定" {
			t.Fatalf("wrong final field trace %v", trace)
		}
		return
	}
	t.Fatal("missing workload")
}

func TestConfigBatchCancellationDistinguishesTerminalAndIdempotent(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := context.Background()
	env, err := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "batch-test", "name": "批次测试", "tier": "test", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	insert := func(status string) int64 {
		t.Helper()
		id, err := store.Insert(ctx, s.DB.SQL, "config_releases", store.Row{"environment_id": env, "status": status, "created_by": 1, "created_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	cancel := func(id int64) int {
		t.Helper()
		code, _, _ := call(t, s, "POST", fmt.Sprintf("/api/config-releases/%d/cancel", id), store.Row{}, cookie, true)
		return code
	}
	batch := insert("running")
	if first, repeated := cancel(batch), cancel(batch); first != 200 || repeated != 200 {
		t.Fatal(first, repeated)
	}
	audits, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM audit_logs WHERE action='config_release.cancel'")
	if err != nil || store.Int(audits["n"]) != 1 {
		t.Fatal(audits, err)
	}
	if finished, unknown := cancel(insert("success")), cancel(9000); finished != 409 || unknown != 404 {
		t.Fatal(finished, unknown)
	}
}

func TestRollbackUsesConfirmedHistoricalObjects(t *testing.T) {
	s, svc, job, cookie, _ := deploymentFixture(t, false)
	code, first := submitTest(t, s, svc, job, cookie)
	if code != 200 {
		t.Fatal(first)
	}
	if d := executeTest(t, s, store.Int(first["id"])); d["status"] != "success" {
		t.Fatal(d["status"], d["error"])
	}
	path := "/api/services/" + store.String(svc)
	submit := func(token any, key string) (int, store.Row) {
		t.Helper()
		fields := store.Row{"target_deployment_id": first["id"]}
		if token != nil {
			fields["preview_token"] = token
		}
		r := httptest.NewRequest("POST", path+"/rollback", strings.NewReader(store.JSON(fields)))
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.Header.Set("Idempotency-Key", key)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, store.Object(w.Body.String())
	}
	if code, body := submit(nil, "rollback-no-preview"); code != 409 || body["code"] != "RELEASE_PREVIEW_REQUIRED" {
		t.Fatal(code, body)
	}
	code, preview, _ := call(t, s, "GET", path+"/rollback-preview?target_deployment_id="+store.String(first["id"]), nil, cookie, false)
	if code != 200 || len(store.Array(preview["resources"])) == 0 {
		t.Fatal(code, preview)
	}
	code, second := submit(preview["preview_token"], "rollback-confirmed")
	if code != 200 {
		t.Fatal(code, second)
	}
	if d := executeTest(t, s, store.Int(second["id"])); d["status"] != "success" {
		t.Fatal(d["status"], d["error"])
	}
	before, _, err := s.readReleaseManifest(t.Context(), store.Int(first["id"]))
	if err != nil {
		t.Fatal(err)
	}
	after, _, err := s.readReleaseManifest(t.Context(), store.Int(second["id"]))
	if err != nil || store.Digest(before) != store.Digest(after) {
		t.Fatal("rollback diverged from historical objects", err)
	}
}

func TestReleaseRecordOwnsRollbackAndEffectiveVersion(t *testing.T) {
	f := newWorkspaceListFixture(t)
	scope := f.scope("ledger")
	revision := f.insert("service_revisions", store.Row{"service_id": scope.service, "number": 1, "spec_json": `{"mode":"managed"}`, "created_by": f.admin.id})
	f.update("services", scope.service, store.Row{"current_revision_id": revision, "deployed_revision_id": revision})
	historical := f.deployment(scope, store.Row{"revision_id": revision})
	current := f.deployment(scope, store.Row{"revision_id": revision})
	readonly := f.user("ledger-read")
	f.grant(readonly, "project", scope.project, "deploy.view")
	rollback := f.user("ledger-rollback")
	f.grant(rollback, "namespace", scope.namespace, "service.rollback", "deploy.view")
	check := func(actor workspaceListActor, id int64, effective, canRollback bool) {
		t.Helper()
		code, row, _ := call(t, f.s, "GET", "/api/deployments/"+store.String(id), nil, actor.cookie, false)
		if code != 200 || store.Bool(row["is_current"]) != effective || store.Bool(row["can_rollback"]) != canRollback {
			t.Fatalf("deployment %d: http=%d current=%v rollback=%v", id, code, row["is_current"], row["can_rollback"])
		}
	}
	check(rollback, historical, false, true)
	check(rollback, current, true, false)
	check(readonly, historical, false, false)
	rows := f.page(readonly, "/api/deployments?service_id="+store.String(scope.service), 2, current, historical)
	if !store.Bool(rows[0]["is_current"]) || store.Bool(rows[1]["is_current"]) {
		t.Fatal("historical baseline marker is inconsistent")
	}
	f.update("services", scope.service, store.Row{"active_deployment_id": historical})
	check(rollback, historical, true, false)
	check(rollback, current, false, true)
	f.update("services", scope.service, store.Row{"deleted_at": now()})
	check(rollback, current, false, false)
}
