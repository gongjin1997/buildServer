package server

import (
	"context"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestBuildLeaseFencesRecoveryAndResult(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	job := func(state, step string, expired bool) int64 {
		id, err := store.Insert(ctx, s.DB.SQL, "jobs", store.Row{"project_id": 1, "status": state, "step": step, "lease_owner": s.WorkerID, "fencing_token": 2, "created_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		expiry := buildLeaseDurationSQL
		if expired {
			expiry = "CURRENT_TIMESTAMP - INTERVAL '1 second'"
		}
		if _, err = s.DB.Exec(ctx, "UPDATE jobs SET lease_until="+expiry+" WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	running, uploading := job("running", "build", false), job("uploading", "upload", false)
	abandoned, lostPush := job("running", "build", true), job("running", "push", true)
	if err := s.recoverExpiredBuilds(ctx); err != nil {
		t.Fatal(err)
	}
	for id, state := range map[int64]string{running: "running", uploading: "uploading", abandoned: "failed", lostPush: "unknown"} {
		r, err := s.DB.One(ctx, "SELECT status FROM jobs WHERE id=$1", id)
		if err != nil || r["status"] != state {
			t.Fatal(id, state, r, err)
		}
	}
	stale := buildLease{s, running, 1}
	if err := stale.update(ctx, "step='push'", ""); err == nil {
		t.Fatal("旧执行者仍能推送")
	}
	current := buildLease{s, running, 2}
	if err := current.update(ctx, "step='push'", " AND cancel_requested=FALSE"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(ctx, "UPDATE jobs SET cancel_requested=TRUE WHERE id=$1", running); err != nil {
		t.Fatal(err)
	}
	if err := current.update(ctx, "step='push'", " AND cancel_requested=FALSE"); err == nil {
		t.Fatal("已取消任务仍能开始外部写入")
	}
	current.failed("推送中断，需要核对")
	r, err := s.DB.One(ctx, "SELECT status,lease_owner FROM jobs WHERE id=$1", running)
	if err != nil || r["status"] != "unknown" || r["lease_owner"] != nil {
		t.Fatal(r, err)
	}
}

func TestBuildWorkerRechecksAuthority(t *testing.T) {
	s, svc, _, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	row, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	_, me, _ := call(t, s, "GET", "/api/auth/me", nil, cookie, false)
	if _, err = s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,namespace) VALUES($1,'lease-org')", row["project_id"]); err != nil {
		t.Fatal(err)
	}
	job := store.Row{"created_by": me["id"], "project_id": row["project_id"], "app_id": row["app_id"], "repository": "lease-org/app"}
	if err = s.authorizeBuildExecution(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "DELETE FROM project_registry_orgs WHERE project_id=$1 AND namespace='lease-org'", row["project_id"]); err != nil {
		t.Fatal(err)
	}
	if err = s.authorizeBuildExecution(ctx, job); err == nil {
		t.Fatal("已撤销的推送范围仍可用")
	}
	if _, err = s.DB.Exec(ctx, "UPDATE users SET enabled=FALSE WHERE id=$1", me["id"]); err != nil {
		t.Fatal(err)
	}
	if err = s.authorizeBuildExecution(ctx, job); err == nil {
		t.Fatal("已停用账号仍可执行")
	}
}
