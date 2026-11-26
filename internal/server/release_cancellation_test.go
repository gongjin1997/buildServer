package server

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

func TestDeploymentCancellationAtDispatchBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, final string
		dryRun      bool
		cancelCode  int
	}{
		{name: "preflight", final: "cancelled", dryRun: true, cancelCode: 200},
		{name: "first-write", final: "success", cancelCode: 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			proceed := make(chan struct{})
			var trap atomic.Bool
			s, svc, job, cookie, writes := deploymentFixture(t, false, func(_ http.ResponseWriter, r *http.Request) bool {
				if r.Method == "PATCH" && (r.URL.Query().Get("dryRun") == "All") == tc.dryRun && trap.CompareAndSwap(true, false) {
					close(started)
					<-proceed
				}
				return false
			})
			code, submission := submitTest(t, s, svc, job, cookie)
			if code != 200 {
				t.Fatal(code, submission)
			}
			id := store.Int(submission["id"])
			path := "/api/deployments/" + store.String(id)
			var resume sync.Once
			defer resume.Do(func() { close(proceed) })
			workerCtx, stop := context.WithCancel(t.Context())
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				s.deploymentWorker(workerCtx)
			}()
			defer func() {
				resume.Do(func() { close(proceed) })
				stop()
				<-stopped
			}()
			trap.Store(true)
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("worker did not reach the cluster")
			}
			if code, detail, _ := call(t, s, "GET", path, nil, cookie, false); code != 200 || detail["status"] != "applying" || store.Bool(detail["can_cancel"]) != tc.dryRun {
				t.Fatal(code, detail)
			}
			if code, body, _ := call(t, s, "POST", path+"/cancel", store.Row{}, cookie, true); code != tc.cancelCode {
				t.Fatal(code, body)
			}
			resume.Do(func() { close(proceed) })
			deadline := time.Now().Add(10 * time.Second)
			var task store.Row
			for {
				var err error
				task, err = s.DB.One(t.Context(), "SELECT status,lease_owner,lease_until,finished_at FROM deployments WHERE id=$1", id)
				if err != nil {
					t.Fatal(err)
				}
				if task["status"] == tc.final && task["finished_at"] != nil && task["lease_owner"] == nil && task["lease_until"] == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("expected %s, got %v", tc.final, task)
				}
				time.Sleep(25 * time.Millisecond)
			}
			stop()
			<-stopped
			if got := writes(); (got == 0) != tc.dryRun {
				t.Fatalf("unexpected number of cluster writes: %d", got)
			}
			if code, body, _ := call(t, s, "POST", path+"/cancel", store.Row{}, cookie, true); code != tc.cancelCode {
				t.Fatal(code, body)
			}
			current, err := s.DB.One(t.Context(), "SELECT status,finished_at FROM deployments WHERE id=$1", id)
			if err != nil || current["status"] != tc.final || current["finished_at"] != task["finished_at"] {
				t.Fatal(current, err)
			}
			audits, err := s.DB.One(t.Context(), "SELECT COUNT(*) AS n FROM audit_logs WHERE action='deployment.cancel' AND target=$1", store.String(id))
			if err != nil || store.Int(audits["n"]) > 1 || (store.Int(audits["n"]) == 1) != tc.dryRun {
				t.Fatal(audits, err)
			}
		})
	}
}

func TestDeploymentCancellationWithApprovalAndLegacyTasks(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	ctx := t.Context()
	for _, tc := range []struct {
		name, status, phase, receipt string
		started                      bool
		expected                     int
	}{
		{name: "pending approval", status: "pending_approval", phase: "planned", expected: 200},
		{name: "queued", status: "queued", phase: "planned", expected: 200},
		{name: "legacy queued", status: "queued", expected: 200},
		{name: "legacy previously started", status: "queued", started: true, expected: 409},
		{name: "legacy applying", status: "applying", expected: 409},
		{name: "recovery queued", status: "queued", phase: "recovering", expected: 409},
		{name: "recorded dispatch", status: "queued", phase: "planned", receipt: "writing", expected: 409},
		{name: "rejected dispatch", status: "queued", phase: "planned", receipt: "rejected", expected: 200},
		{name: "verified", status: "verifying", phase: "rollout", expected: 409},
		{name: "successful", status: "success", phase: "complete", expected: 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := store.Row{"project_id": 1, "created_by": 1, "image": "test.invalid/orders:1", "status": tc.status, "release_phase": tc.phase, "created_at": now()}
			if tc.started {
				fields["started_at"] = now()
			}
			id, err := store.Insert(ctx, s.DB.SQL, "deployments", fields)
			if err != nil {
				t.Fatal(err)
			}
			if tc.receipt != "" {
				if _, err := s.DB.Exec(ctx, "INSERT INTO deployment_execution_steps(deployment_id,object_key,action,state,updated_at) VALUES($1,'Deployment/orders','apply',$2,CURRENT_TIMESTAMP)", id, tc.receipt); err != nil {
					t.Fatal(err)
				}
			}
			path := "/api/deployments/" + store.String(id)
			if code, detail, _ := call(t, s, "GET", path, nil, cookie, false); code != 200 || store.Bool(detail["can_cancel"]) != (tc.expected == 200) {
				t.Fatal(code, detail)
			}
			results := make(chan int, 2)
			for range 2 {
				go func() {
					code, _, _ := call(t, s, "POST", path+"/cancel", store.Row{}, cookie, true)
					results <- code
				}()
			}
			for range 2 {
				if code := <-results; code != tc.expected {
					t.Errorf("expected %d, got %d", tc.expected, code)
				}
			}
			if tc.status == "pending_approval" {
				if code, body, _ := call(t, s, "POST", path+"/approve", store.Row{}, cookie, true); code != 409 {
					t.Fatal(code, body)
				}
			}
			task, err := s.DB.One(ctx, "SELECT status FROM deployments WHERE id=$1", id)
			expectedStatus := tc.status
			if tc.expected == 200 {
				expectedStatus = "cancelled"
			}
			if err != nil || task["status"] != expectedStatus {
				t.Fatal(task, err)
			}
			audits, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM audit_logs WHERE action='deployment.cancel' AND target=$1", store.String(id))
			if err != nil || store.Int(audits["n"]) > 1 || (store.Int(audits["n"]) == 1) != (tc.expected == 200) {
				t.Fatal(audits, err)
			}
		})
	}
}

func TestConfigReleaseUnknownPausesBatchAndCancellationSkipsWaiting(t *testing.T) {
	s, svc, job, cookie, _ := deploymentFixture(t, false)
	ctx := t.Context()
	code, submitted := submitTest(t, s, svc, job, cookie)
	if code != 200 {
		t.Fatal(code, submitted)
	}
	deployment := store.Int(submitted["id"])
	if _, err := s.DB.Exec(ctx, "UPDATE deployments SET status='unknown' WHERE id=$1", deployment); err != nil {
		t.Fatal(err)
	}
	insert := func(table string, row store.Row) int64 {
		t.Helper()
		id, err := store.Insert(ctx, s.DB.SQL, table, row)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	env := insert("environments", store.Row{"code": "paused-batch", "name": "批次测试", "tier": "test", "created_at": now(), "updated_at": now()})
	batch := insert("config_releases", store.Row{"environment_id": env, "status": "running", "created_by": 1, "created_at": now()})
	first := insert("config_release_items", store.Row{"release_id": batch, "seq": 1, "service_id": svc, "status": "deploying", "deployment_id": deployment})
	second := insert("config_release_items", store.Row{"release_id": batch, "seq": 2, "service_id": svc, "status": "waiting"})
	item := func(id int64, expected string) store.Row {
		t.Helper()
		row, err := s.DB.One(ctx, "SELECT status,message,deployment_id FROM config_release_items WHERE id=$1", id)
		if err != nil || row["status"] != expected {
			t.Fatal(row, err)
		}
		return row
	}
	s.advanceConfigReleases(ctx)
	if row := item(first, "deploying"); row["message"] != "发布结果待核对" {
		t.Fatal(row)
	}
	item(second, "waiting")
	if code, body, _ := call(t, s, "POST", "/api/config-releases/"+store.String(batch)+"/cancel", store.Row{}, cookie, true); code != 200 {
		t.Fatal(code, body)
	}
	item(first, "deploying")
	item(second, "skipped")
	if code, body, _ := call(t, s, "POST", "/api/deployments/"+store.String(deployment)+"/resume", store.Row{}, cookie, true); code != 200 {
		t.Fatal(code, body)
	}
	if task := executeTest(t, s, deployment); task["status"] != "success" {
		t.Fatal(task)
	}
	s.advanceConfigReleases(ctx)
	item(first, "success")
	item(second, "skipped")
	task, err := s.DB.One(ctx, "SELECT status FROM config_releases WHERE id=$1", batch)
	if err != nil || task["status"] != "cancelled" {
		t.Fatal(task, err)
	}
}
