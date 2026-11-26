package server

import (
	"database/sql"

	"swr.local/swr-builder/internal/store"
)

func deploymentCancelOwner(q *Request, d store.Row) bool {
	return store.Int(d["created_by"]) == q.User.ID() || q.User.Can("platform.admin")
}

func deploymentCanCancel(d store.Row) bool {
	if store.Bool(d["needs_reconciliation"]) {
		return false
	}
	switch d["status"] {
	case "queued", "pending_approval":
		return true
	case "applying":
		return d["release_phase"] == "planned"
	default:
		return false
	}
}

func (s *Server) cancelDeployment(q *Request) (any, error) {
	ctx := q.Context()
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		d, err := store.One(ctx, tx, "SELECT created_by,namespace_id,status,release_phase FROM deployments WHERE id=$1 FOR UPDATE", q.ID())
		if err != nil {
			return err
		}
		if !deploymentCancelOwner(q, d) || (!q.User.Can("platform.admin") && !q.User.In("namespace", store.Int(d["namespace_id"]), "deploy.view")) {
			return forbidden()
		}
		if d["status"] == "cancelled" {
			return nil
		}
		// Read the journal after acquiring the same row lock used by journal writes.
		receipt, err := store.One(ctx, tx, "SELECT "+releaseNeedsReconciliation+" AS needs_reconciliation FROM deployments d WHERE d.id=$1", q.ID())
		if err != nil {
			return err
		}
		d["needs_reconciliation"] = receipt["needs_reconciliation"]
		if !deploymentCanCancel(d) {
			switch d["status"] {
			case "queued", "pending_approval", "applying", "verifying", "unknown":
				return conflict("发布已开始下发或需要核对集群状态，无法取消")
			default:
				return conflict("发布已结束，无法取消")
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE deployments SET status='cancelled',finished_at=CURRENT_TIMESTAMP,lease_owner=NULL,lease_until=NULL WHERE id=$1", q.ID()); err != nil {
			return err
		}
		return insertAudit(ctx, tx, q.User, "deployment.cancel", store.String(q.ID()), q.R.RemoteAddr, nil)
	})
	if err != nil {
		return nil, err
	}
	return store.Row{"ok": true}, nil
}
