package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
	"sync"
)

func (s *Server) configReleaseRoutes() {
	s.Handle("GET", "/api/environments/{id}/pending-services", "authenticated", false, true, func(q *Request) (any, error) {
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT se.id,se.name,se.namespace_id,se.current_revision_id,se.deployed_revision_id FROM services se JOIN namespaces n ON se.namespace_id=n.id WHERE n.environment_id=$1 AND se.deleted_at IS NULL AND n.deleted_at IS NULL ORDER BY se.id", q.ID())
		if e != nil {
			return nil, e
		}
		out := []store.Row{}
		for _, r := range rows {
			if !q.User.In("namespace", store.Int(r["namespace_id"]), "namespace.view") {
				continue
			}
			r["can_deploy"] = q.User.In("namespace", store.Int(r["namespace_id"]), "service.deploy")
			out = append(out, r)
		}
		return page(q, out), nil
	})
	s.Handle("GET", "/api/environments/{id}/config-releases", "authenticated", false, true, func(q *Request) (any, error) {
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT id,environment_id,status,remark,created_by,created_at,finished_at FROM config_releases WHERE environment_id=$1 ORDER BY id DESC", q.ID())
		return page(q, rows), e
	})
	s.Handle("GET", "/api/environments/{id}/config-releases/preview", "authenticated", false, true, s.configImpactList)
	s.Handle("POST", "/api/environments/{id}/config-releases", "environment.config", false, true, s.createConfigBatch)
	s.Handle("GET", "/api/config-releases/{id}", "authenticated", false, true, func(q *Request) (any, error) {
		r, e := s.DB.One(q.Context(), "SELECT * FROM config_releases WHERE id=$1", q.ID())
		if e != nil {
			return nil, e
		}
		if !s.envVisible(q.Context(), q.User, store.Int(r["environment_id"])) {
			return nil, missing()
		}
		items, e := s.DB.Query(q.Context(), "SELECT i.id,i.seq,i.service_id,i.release_id,i.status,i.message,i.finished_at,i.started_at,i.deployment_id,se.namespace_id,se.name AS service_name,d.status AS deployment_status FROM config_release_items i JOIN services se ON i.service_id=se.id LEFT JOIN deployments d ON i.deployment_id=d.id WHERE release_id=$1 ORDER BY seq", q.ID())
		if e != nil {
			return nil, e
		}
		visible := []store.Row{}
		for _, item := range items {
			if q.User.Can("environment.config") || q.User.In("namespace", store.Int(item["namespace_id"]), "namespace.view") {
				visible = append(visible, item)
			}
		}
		delete(r, "request_hash")
		delete(r, "request_key")
		r["items"] = visible
		return r, nil
	})
	s.Handle("POST", "/api/config-releases/{id}/cancel", "environment.config", false, true, func(q *Request) (any, error) {
		if !q.User.Can("environment.config") {
			return nil, forbidden()
		}
		e := s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			batch, err := store.One(q.Context(), tx, "SELECT status,environment_id FROM config_releases WHERE id=$1 FOR UPDATE", q.ID())
			if err != nil {
				return err
			}
			if !q.User.In("environment", store.Int(batch["environment_id"]), "environment.config") {
				return forbidden()
			}
			switch batch["status"] {
			case "cancelled":
				return nil
			case "running":
			default:
				return conflict("批次已结束，不能取消")
			}
			if _, err = tx.ExecContext(q.Context(), "UPDATE config_releases SET status='cancelled',finished_at=CURRENT_TIMESTAMP WHERE id=$1", q.ID()); err != nil {
				return err
			}
			if _, err = tx.ExecContext(q.Context(), "UPDATE config_release_items SET status='skipped',message='批次已取消',finished_at=CURRENT_TIMESTAMP WHERE release_id=$1 AND status='waiting'", q.ID()); err != nil {
				return err
			}
			return insertAudit(q.Context(), tx, q.User, "config_release.cancel", store.String(q.ID()), q.ClientIP(), nil)
		})
		if e != nil {
			return nil, e
		}
		return store.Row{"ok": true, "message": "后续服务已停止，已经下发的服务继续执行"}, nil
	})
}
func (s *Server) advanceConfigReleases(ctx context.Context) {
	batches, e := s.DB.Query(ctx, "SELECT b.* FROM config_releases b WHERE b.status='running' OR (b.status='cancelled' AND EXISTS(SELECT 1 FROM config_release_items i WHERE i.release_id=b.id AND i.status='deploying')) ORDER BY b.id")
	if e != nil {
		if ctx.Err() == nil {
			slog.Error("查询配置发布批次失败", "error", e)
		}
		return
	}
	for _, batch := range batches {
		items, e := s.DB.Query(ctx, "SELECT i.*,d.status AS deployment_status FROM config_release_items i LEFT JOIN deployments d ON i.deployment_id=d.id WHERE release_id=$1 ORDER BY seq", batch["id"])
		if e != nil {
			if ctx.Err() == nil {
				slog.Error("查询配置发布明细失败", "release_id", batch["id"], "error", e)
			}
			continue
		}
		active := false
		waiting := store.Row(nil)
		for _, item := range items {
			if item["status"] == "deploying" {
				status := store.String(item["deployment_status"])
				if status == "success" || status == "failed" || status == "rejected" || status == "cancelled" {
					result := "success"
					if status != "success" {
						result = "failed"
					}
					message := map[string]string{"success": "已生效", "failed": "发布失败", "rejected": "审批被拒绝", "cancelled": "发布已取消"}[status]
					s.DB.Exec(ctx, "UPDATE config_release_items i SET status=$1,message=$4,finished_at=CURRENT_TIMESTAMP WHERE i.id=$3 AND i.status='deploying' AND EXISTS(SELECT 1 FROM deployments d WHERE d.id=i.deployment_id AND d.status=$2)", result, status, item["id"], message)
				} else {
					active = true
					if status == "unknown" {
						s.DB.Exec(ctx, "UPDATE config_release_items i SET message='发布结果待核对' WHERE i.id=$1 AND i.status='deploying' AND i.message<>'发布结果待核对' AND EXISTS(SELECT 1 FROM deployments d WHERE d.id=i.deployment_id AND d.status='unknown')", item["id"])
					}
				}
			}
			if item["status"] == "waiting" && waiting == nil {
				waiting = item
			}
		}
		if active || batch["status"] == "cancelled" {
			continue
		}
		if !s.current().General.DeployEnabled && waiting != nil {
			s.DB.Tx(ctx, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, "UPDATE config_releases SET status='cancelled',finished_at=CURRENT_TIMESTAMP WHERE id=$1 AND status='running'", batch["id"]); err != nil {
					return err
				}
				_, err := tx.ExecContext(ctx, "UPDATE config_release_items SET status='skipped',message='发布已关闭',finished_at=CURRENT_TIMESTAMP WHERE release_id=$1 AND status='waiting'", batch["id"])
				return err
			})
			continue
		}
		if waiting == nil {
			s.DB.Tx(ctx, func(tx *sql.Tx) error {
				if _, err := store.One(ctx, tx, "SELECT id FROM config_releases WHERE id=$1 FOR UPDATE", batch["id"]); err != nil {
					return err
				}
				_, err := tx.ExecContext(ctx, `UPDATE config_releases
					SET status=CASE WHEN EXISTS(SELECT 1 FROM config_release_items WHERE release_id=$1 AND status='failed') THEN 'failed' ELSE 'success' END,
						finished_at=CURRENT_TIMESTAMP
					WHERE id=$1 AND status='running' AND NOT EXISTS(SELECT 1 FROM config_release_items WHERE release_id=$1 AND status IN ('waiting','deploying'))`, batch["id"])
				return err
			})
			continue
		}
		svc, e := s.service(ctx, store.Int(waiting["service_id"]))
		if e != nil {
			s.DB.Exec(ctx, "UPDATE config_release_items SET status='failed',message=$1,finished_at=CURRENT_TIMESTAMP WHERE id=$2 AND status='waiting'", "服务不可用", waiting["id"])
			continue
		}
		u, e := s.get(ctx, "users", store.Int(batch["created_by"]))
		if errors.Is(e, sql.ErrNoRows) {
			s.DB.Exec(ctx, "UPDATE config_release_items SET status='failed',message='发起人账号已失效',finished_at=CURRENT_TIMESTAMP WHERE release_id=$1 AND status='waiting'", batch["id"])
			continue
		}
		if e != nil {
			continue
		}
		if !store.Bool(u["enabled"]) {
			s.DB.Exec(ctx, "UPDATE config_release_items SET status='failed',message='发起人账号已停用',finished_at=CURRENT_TIMESTAMP WHERE release_id=$1 AND status='waiting'", batch["id"])
			continue
		}
		p, e := access.Load(ctx, s.DB, u)
		if e != nil {
			continue
		}
		if !p.In("environment", store.Int(batch["environment_id"]), "environment.config") || store.Int(svc["environment_id"]) != store.Int(batch["environment_id"]) || !p.In("namespace", store.Int(svc["namespace_id"]), "service.deploy") {
			s.DB.Exec(ctx, "UPDATE config_release_items SET status='failed',message=$1,finished_at=CURRENT_TIMESTAMP WHERE id=$2 AND status='waiting'", "发起人权限已变化", waiting["id"])
			continue
		}
		req, _ := http.NewRequestWithContext(ctx, "POST", "http://localhost/api/config-releases", nil)
		req.Header.Set("Idempotency-Key", fmt.Sprintf("config-release-%v-%v", batch["id"], waiting["service_id"]))
		q := &Request{R: req, User: p, Server: s}
		_, e = s.submitPinnedDeployment(q, svc, "config", store.Row{"remark": store.String(batch["remark"])}, store.Object(waiting["snapshot"]), waiting)
		if e != nil {
			var problem *APIError
			if errors.As(e, &problem) {
				switch problem.Code {
				case "RELEASE_BUSY":
					s.DB.Exec(ctx, "UPDATE config_release_items SET message='等待同目标的在途发布结束' WHERE id=$1 AND status='waiting' AND message<>'等待同目标的在途发布结束'", waiting["id"])
					continue
				case "CONFIG_RELEASE_WAITING":
					continue
				}
			}
			// Only a business refusal ends the item. A database or lock hiccup keeps it waiting for the next round.
			if !errors.As(e, &problem) && configItemRetries.retry(store.Int(waiting["id"])) {
				if ctx.Err() == nil {
					slog.Warn("配置生效暂时无法提交，稍后重试", "release_id", batch["id"], "item_id", waiting["id"], "error", e)
				}
				continue
			}
			if !errors.As(e, &problem) {
				slog.Error("配置生效多次提交失败", "release_id", batch["id"], "item_id", waiting["id"], "error", e)
			}
			s.DB.Exec(ctx, "UPDATE config_release_items SET status='failed',message=$1,finished_at=CURRENT_TIMESTAMP WHERE id=$2 AND status='waiting'", impactError(e), waiting["id"])
		}
	}
}

// configItemRetries bounds how often a configuration item is retried after non-business errors (database or lock
// hiccups) before it is failed, so a persistent fault does not retry forever.
var configItemRetries = &retryBudget{limit: 30, seen: map[int64]int{}}

type retryBudget struct {
	mu    sync.Mutex
	limit int
	seen  map[int64]int
}

func (b *retryBudget) retry(id int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seen[id]++
	if b.seen[id] > b.limit {
		delete(b.seen, id)
		return false
	}
	return true
}
