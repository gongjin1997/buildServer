package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

const buildLeasePredicate = "id=$1 AND lease_owner=$2 AND fencing_token=$3 AND status IN ('uploading','running')"
const buildLeaseLive = buildLeasePredicate + " AND lease_until>CURRENT_TIMESTAMP"
const buildLeaseDurationSQL = "CURRENT_TIMESTAMP + INTERVAL '90 seconds'"

// errBuildLeaseLost means another path ended or took over the job; any other update error is transient.
var errBuildLeaseLost = errors.New("构建执行权已变化")

type buildLease struct {
	server    *Server
	id, token int64
}

func (l buildLease) args() []any { return []any{l.id, l.server.WorkerID, l.token} }

func (l buildLease) update(ctx context.Context, set, condition string, extra ...any) error {
	args := append(l.args(), extra...)
	result, err := l.server.DB.Exec(ctx, "UPDATE jobs SET "+set+" WHERE "+buildLeaseLive+condition, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errBuildLeaseLost
	}
	return err
}

// A cancelled or expired owner must stop its Docker process even when another instance accepted cancellation.
func (l buildLease) watch(ctx context.Context, cancel context.CancelFunc) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		renewed := time.Now()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				check, end := context.WithTimeout(ctx, 4*time.Second)
				err := l.update(check, "lease_until="+buildLeaseDurationSQL, " AND cancel_requested=FALSE")
				end()
				switch {
				case err == nil:
					renewed = time.Now()
				// Stop on a lost lease, or 20 s before the 90 s lease would expire; a database blip is retried.
				case errors.Is(err, errBuildLeaseLost) || time.Since(renewed) > 70*time.Second:
					cancel()
					return
				default:
					slog.Warn("构建租约续期暂时失败，将在下个周期重试", "job_id", l.id, "error", err)
				}
			}
		}
	}()
	return func() { close(stop); <-done }
}

func (s *Server) recoverExpiredBuilds(ctx context.Context) error {
	expired, err := s.DB.Query(ctx, `SELECT id FROM jobs
		WHERE status IN ('running','uploading') AND (lease_until IS NULL OR lease_until<=CURRENT_TIMESTAMP)`)
	if err != nil || len(expired) == 0 {
		return err
	}
	_, err = s.DB.Exec(ctx, `UPDATE jobs SET status=CASE WHEN step IN ('push','push_latest') THEN 'unknown'
		 WHEN cancel_requested THEN 'cancelled' ELSE 'failed' END,
		error=CASE WHEN step IN ('push','push_latest') THEN '构建执行者离线，请核对仓库中的版本与摘要'
		 WHEN cancel_requested THEN NULL ELSE '构建执行者离线，任务已结束，可重新提交' END,
		finished_at=CURRENT_TIMESTAMP, lease_owner=NULL, lease_until=NULL
		WHERE status IN ('running','uploading') AND (lease_until IS NULL OR lease_until<=CURRENT_TIMESTAMP)`)
	if err != nil {
		return err
	}
	keepContext := s.current().Build.KeepContext
	for _, row := range expired {
		jobDir := filepath.Join(s.Config.DataDir, "jobs", fmt.Sprint(store.Int(row["id"])))
		_ = os.RemoveAll(filepath.Join(jobDir, "docker-config"))
		_ = os.RemoveAll(filepath.Join(jobDir, "docker-pull-config"))
		if !keepContext {
			_ = os.RemoveAll(filepath.Join(jobDir, "files"))
		}
	}
	return nil
}

func (l buildLease) failed(message string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Once the version image is pushed, only reconciliation against the registry can decide the result.
	err := l.update(ctx, `status=CASE WHEN step IN ('push','push_latest') THEN 'unknown' WHEN cancel_requested THEN 'cancelled' ELSE 'failed' END,
		error=$4,finished_at=CURRENT_TIMESTAMP,lease_owner=NULL,lease_until=NULL`, "", message)
	if err == nil {
		return
	}
	// A cancelled upload is ended by the cancel request itself; losing the lease then is expected.
	if r, qerr := l.server.DB.One(ctx, "SELECT status FROM jobs WHERE id=$1", l.id); qerr == nil && r["status"] != "running" && r["status"] != "uploading" {
		slog.Info("构建已由其他路径结束", "job_id", l.id, "status", r["status"])
		return
	}
	slog.Error("记录构建结束状态失败", "job_id", l.id, "error", err)
}

func (s *Server) authorizeBuildExecution(ctx context.Context, job store.Row) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		u, err := store.One(ctx, tx, "SELECT * FROM users WHERE id=$1 AND enabled=TRUE AND deleted_at IS NULL", job["created_by"])
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("构建发起账号已停用或移入回收站")
		}
		if err != nil {
			return err
		}
		principal, err := access.LoadFrom(ctx, tx, u)
		if err != nil {
			return err
		}
		if !principal.In("project", store.Int(job["project_id"]), "build.run") {
			return fmt.Errorf("发起人已失去此项目的构建权限")
		}
		_, err = store.One(ctx, tx, `SELECT a.id FROM apps a JOIN projects p ON p.id=a.project_id
			WHERE a.id=$1 AND p.id=$2 AND a.deleted_at IS NULL AND p.deleted_at IS NULL`, job["app_id"], job["project_id"])
		if err != nil {
			return fmt.Errorf("项目或应用不可用: %w", err)
		}
		org, repo, _ := strings.Cut(store.String(job["repository"]), "/")
		grant, err := store.One(ctx, tx, "SELECT base_prefixes_json FROM project_registry_orgs WHERE project_id=$1 AND registry_id=$2 AND namespace=$3", job["project_id"], store.Int(job["registry_id"]), org)
		if err != nil || !repositoryAllowed(repo, grant["base_prefixes_json"]) {
			return fmt.Errorf("项目已失去目标仓库组织或路径的推送授权")
		}
		if job["build_profile"] != "erp" {
			host, _, _ := strings.Cut(store.String(job["image"]), "/")
			if err := validateLegacySources(ctx, tx, job["project_id"], job["registry_id"], host, store.Object(job["app_snapshot"])); err != nil {
				return err
			}
		}
		if env := store.Int(job["environment_id"]); env > 0 {
			if _, err = store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL", env); err != nil {
				return fmt.Errorf("构建环境不可用")
			}
		}
		for _, key := range []string{"registry_id", "base_registry_id"} {
			if id := store.Int(job[key]); id > 0 {
				if _, err = store.One(ctx, tx, `SELECT r.id FROM resources r LEFT JOIN registry_connections c ON c.resource_id=r.id
					WHERE r.id=$1 AND r.deleted_at IS NULL AND COALESCE(c.enabled,TRUE)=TRUE`, id); err != nil {
					return fmt.Errorf("构建所用镜像仓库已停用或移入回收站")
				}
			}
		}
		return nil
	})
}
