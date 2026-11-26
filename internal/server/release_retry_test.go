package server

import (
	"context"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestConcurrentDeploymentRequestIsAuditedOnce(t *testing.T) {
	s, service, job, cookie, _ := deploymentFixture(t, false)
	token := snapshotTestPlan(t, s, service, job, cookie)["preview_token"]
	type response struct {
		code int
		row  store.Row
	}
	const requests = 4
	results := make(chan response, requests)
	start := make(chan struct{})
	for i := 0; i < requests; i++ {
		go func() {
			<-start
			code, row := submitPlanTest(s, service, job, cookie, token, "same-deployment-request")
			results <- response{code, row}
		}()
	}
	close(start)
	var id int64
	for i := 0; i < requests; i++ {
		r := <-results
		got := store.Int(r.row["id"])
		if r.code != 200 || got == 0 || id != 0 && got != id {
			t.Fatalf("parallel submit: %d %v, expected release #%d", r.code, r.row, id)
		}
		id = got
	}
	counts, err := s.DB.One(context.Background(), "SELECT (SELECT COUNT(*) FROM deployments WHERE service_id=$1) AS releases, (SELECT COUNT(*) FROM audit_logs WHERE action='deployment.submit' AND target=$2) AS audits", service, store.String(id))
	if err != nil || store.Int(counts["releases"]) != 1 || store.Int(counts["audits"]) != 1 {
		t.Fatal(counts, err)
	}
	if code, _ := submitPlanTest(s, service, job, cookie, "changed-input", "same-deployment-request"); code != 409 {
		t.Fatalf("reused key and changed payload: %d", code)
	}
}
