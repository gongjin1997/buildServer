package server

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"swr.local/swr-builder/internal/access"
	"time"
	"unicode/utf8"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) buildPlan(q *Request, app store.Row, m store.Row) (store.Row, error) {
	cfg, target, err := s.resolveBuildConnection(q, app, m)
	if err != nil {
		return nil, err
	}
	return s.buildPlanWith(q.Context(), app, m, cfg, target)
}
func (s *Server) buildPlanWith(ctx context.Context, app, m store.Row, c liveSettings, target store.Row) (store.Row, error) {
	ctx = buildengine.WithRegistryLog(ctx, "registry_id", target["id"], "registry_version", target["version"], "credential_purpose", "version_read")
	ctx, cancel := context.WithTimeout(ctx, max(buildPreviewTimeout, 3*c.Registry.RequestTimeout()))
	defer cancel()
	data := store.Clone(store.Object(app["data"]))
	data["organization"] = target["organization"]
	destRepo := registryHost(c.Registry.Server) + "/" + strings.Trim(store.String(target["organization"]), "/") + "/" + strings.Trim(store.String(data["repository"]), "/")
	reserved, err := s.reservedBuildTags(ctx, destRepo)
	if err != nil {
		return nil, err
	}
	plan, err := buildengine.PlanWithReserved(ctx, s.registryClient(c), data, c.Registry.Organization, store.String(m["mode"]), store.String(m["tag"]), store.String(m["base_tag"]), reserved)
	if err != nil {
		return nil, buildReadError("应用镜像", err, invalid(err.Error()))
	}
	if df, dfErr := buildengine.RenderDockerfile(data, store.Row{
		"mode":       plan["mode"],
		"base_image": plan["base_image"],
		"new_tag":    plan["new_tag"],
		"prev_tag":   plan["latest"],
		"image":      plan["image"],
		"app_name":   app["name"],
	}); dfErr == nil {
		plan["dockerfile"] = df
	}
	plan["registry_id"] = target["id"]
	plan["registry_version"] = target["version"]
	plan["registry_name"] = target["name"]
	plan["organization"] = target["organization"]
	return plan, nil
}
func (s *Server) buildRoutes() {
	s.erpAppMigrationRoutes()
	s.Handle("GET", "/api/apps/{id}/build-versions", "build.run", false, false, func(q *Request) (any, error) {
		return s.appVersions(q, false)
	})
	s.Handle("POST", "/api/apps/{id}/preview", "build.run", false, false, func(q *Request) (any, error) {
		app, e := s.get(q.Context(), "apps", q.ID())
		if e != nil {
			return nil, e
		}
		if !q.User.In("project", store.Int(app["project_id"]), "build.run") {
			return nil, missing()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		if app["build_profile"] == buildengine.ERPProfile {
			scope, err := s.erpBuildScope(q, app, m)
			if err != nil {
				return nil, err
			}
			plan, err := s.erpBuildPlan(q, app, m, scope)
			return visibleBuildPlan(q, plan), err
		}
		plan, err := s.buildPlan(q, app, m)
		return visibleBuildPlan(q, plan), err
	})
	s.Handle("GET", "/api/apps/{id}/versions", "app.view", false, false, func(q *Request) (any, error) {
		return s.appVersions(q, true)
	})
	s.Handle("POST", "/api/builds", "build.run", false, false, s.enqueueBuild)
	s.Handle("GET", "/api/jobs", "job.view", false, false, func(q *Request) (any, error) {
		rows, total, e := s.visibleJobs(q, true)
		return store.Row{"items": rows, "total": total}, e
	})
	s.Handle("GET", "/api/jobs/{id}", "job.view", false, false, func(q *Request) (any, error) {
		r, e := s.DB.One(q.Context(), "SELECT j.*,p.name AS project_name,COALESCE(j.target_registry_name,r.name) AS registry_name FROM jobs j LEFT JOIN projects p ON p.id=j.project_id LEFT JOIN resources r ON r.id=j.registry_id WHERE j.id=$1", q.ID())
		if e != nil {
			return nil, e
		}
		if !q.User.In("project", store.Int(r["project_id"]), "job.view") {
			return nil, missing()
		}
		// A build for a production environment the account may not see stays hidden, as in the list.
		if env := store.Int(r["environment_id"]); env > 0 && !q.User.SeesProduction("environment", env) && !q.User.In("project", store.Int(r["project_id"]), "production.build") {
			return nil, missing()
		}
		r["can_cancel"] = buildPermission(q.User, r, "job.cancel") || (q.User.ID() == store.Int(r["created_by"]) && buildPermission(q.User, r, "job.cancel.own"))
		r["can_reconcile"] = buildPermission(q.User, r, "build.run")
		r["files"] = store.Array(r["files"])
		r["notes"] = store.Array(r["notes"])
		hideBuildInputs(q, r)
		return r, nil
	})
	s.Handle("GET", "/api/jobs/{id}/log", "job.view", false, false, func(q *Request) (any, error) {
		r, e := s.DB.One(q.Context(), "SELECT project_id,status FROM jobs WHERE id=$1", q.ID())
		if e != nil {
			return nil, e
		}
		if !q.User.In("project", store.Int(r["project_id"]), "job.view") {
			return nil, missing()
		}
		return readLog(filepath.Join(s.Config.DataDir, "jobs", fmt.Sprint(q.ID()), "build.log"), q.Int("offset"))
	})
	s.Handle("POST", "/api/jobs/{id}/cancel", "job.cancel.own", false, false, func(q *Request) (any, error) {
		r, e := s.DB.One(q.Context(), "SELECT * FROM jobs WHERE id=$1", q.ID())
		if e != nil {
			return nil, e
		}
		if !buildPermission(q.User, r, "job.cancel") && !(buildPermission(q.User, r, "job.cancel.own") && store.Int(r["created_by"]) == q.User.ID()) {
			return nil, forbidden()
		}
		if r["status"] == "cancelled" {
			return store.Row{"ok": true}, nil
		}
		if r["status"] != "queued" && r["status"] != "running" && r["status"] != "uploading" {
			return nil, conflict("构建任务已结束，无法取消")
		}
		result, e := s.DB.Exec(q.Context(), `UPDATE jobs SET cancel_requested=TRUE,
			status=CASE WHEN status='running' THEN status ELSE 'cancelled' END,
			finished_at=CASE WHEN status='running' THEN finished_at ELSE CURRENT_TIMESTAMP END
			WHERE id=$1 AND status IN ('queued','running','uploading')`, q.ID())
		if e != nil {
			return nil, e
		}
		if n, _ := result.RowsAffected(); n != 0 {
			s.mu.Lock()
			if cancel := s.cancelBuild[q.ID()]; cancel != nil {
				cancel()
			}
			s.mu.Unlock()
			if r["status"] == "queued" && !s.current().Build.KeepContext {
				_ = os.RemoveAll(filepath.Join(s.Config.DataDir, "jobs", fmt.Sprint(q.ID()), "files"))
			}
			q.Audit("build.cancel", q.ID())
		}
		return store.Row{"ok": true}, nil
	})
	s.Handle("POST", "/api/jobs/{id}/reconcile", "job.view", false, false, s.reconcileBuildJob)
}

// Check both the submitted target and the current classification when acting on a queued or historical job.
func buildPermission(p *access.Principal, job store.Row, code string) bool {
	tier := ""
	if store.Bool(store.Object(job["app_snapshot"])["production_target"]) || p.ProductionEnvironments[store.Int(job["environment_id"])] || p.ProductionRegistries[store.Int(job["registry_id"])] {
		tier = "prod"
	}
	return p.InTier("project", store.Int(job["project_id"]), code, tier)
}

func (s *Server) reconcileBuildJob(q *Request) (any, error) {
	ctx := q.Context()
	job, err := s.DB.One(ctx, "SELECT * FROM jobs WHERE id=$1", q.ID())
	if err != nil {
		return nil, err
	}
	if !buildPermission(q.User, job, "build.run") && !q.User.Can("platform.admin") {
		return nil, forbidden()
	}
	if job["status"] != "unknown" {
		return nil, conflict("仅处于“结果待核对”状态的构建任务需要核对")
	}
	readSettings, err := s.connectionAt(ctx, job["registry_id"], job["registry_version"], registryBuildRead)
	if err != nil {
		return nil, fail(502, "REGISTRY_READ_FAILED", "无法读取构建目标仓库凭据："+err.Error())
	}
	reader := s.registryClient(readSettings)
	readCtx := buildengine.WithRegistryLog(ctx, "job_id", job["id"], "registry_id", job["registry_id"], "registry_version", job["registry_version"], "build_role", "reconcile")
	platform := buildJobPlatform(job)
	info, err := reader.Info(readCtx, store.String(job["repository"]), store.String(job["new_tag"]), platform)
	reason := ""
	if err != nil {
		switch {
		case errors.Is(err, buildengine.ErrImageNotFound):
			info = nil
		case errors.Is(err, buildengine.ErrPlatformNotFound):
			reason = "镜像平台与任务目标平台不一致"
		default:
			return nil, buildReadError("核对仓库镜像", err, fail(502, "REGISTRY_READ_FAILED", err.Error()))
		}
	}
	if reason == "" && (info == nil || !imageSHA256.MatchString(store.String(info["digest"]))) {
		if _, err := s.DB.Exec(ctx, "UPDATE jobs SET status='failed',error='核对确认目标标签未成功推送至仓库',finished_at=COALESCE(finished_at,CURRENT_TIMESTAMP) WHERE id=$1 AND status='unknown'", q.ID()); err != nil {
			return nil, err
		}
		q.Audit("build.reconcile", q.ID())
		return store.Row{"status": "failed", "found": false}, nil
	}
	if reason == "" {
		reason = s.reconcileMismatch(job, info, platform)
	}
	if reason != "" {
		// 标签存在但不是本任务的产物（外部同名推送、回执不符或平台不符），不能确认为成功，否则发布与累加构建会以它为基线（BLD-01）。
		if _, err := s.DB.Exec(ctx, "UPDATE jobs SET status='failed',error=$2,finished_at=COALESCE(finished_at,CURRENT_TIMESTAMP) WHERE id=$1 AND status='unknown'", q.ID(), "核对未通过："+reason); err != nil {
			return nil, err
		}
		q.Audit("build.reconcile", q.ID())
		return store.Row{"status": "failed", "found": true, "reason": reason}, nil
	}
	digest := store.String(info["digest"])
	if _, err := s.DB.Exec(ctx, "UPDATE jobs SET status='success',step='done',digest=$2,error='',finished_at=COALESCE(finished_at,CURRENT_TIMESTAMP) WHERE id=$1 AND status='unknown'", q.ID(), digest); err != nil {
		return nil, err
	}
	q.Audit("build.reconcile", q.ID())
	return store.Row{"status": "success", "found": true, "digest": digest}, nil
}

// buildJobPlatform 返回任务构建时的目标平台：ERP 固定在任务上，其余取入队时的应用快照。
func buildJobPlatform(job store.Row) string {
	if platform := store.String(job["platform"]); platform != "" {
		return platform
	}
	return store.String(store.Object(job["app_snapshot"])["platform"])
}

// buildJobMarker 是写入镜像标签 swr-builder.job-marker 的本平台私有标记。
func (s *Server) buildJobMarker(job store.Row) string {
	return s.Box.BuildMarker(fmt.Sprintf("%d|%s|%s", store.Int(job["id"]), store.String(job["image"]), store.String(job["new_tag"])))
}

// reconcileMismatch 返回仓库镜像不能确认为本任务产物的原因；为空表示核对通过。
func (s *Server) reconcileMismatch(job, info store.Row, platform string) string {
	digest := store.String(info["digest"])
	if recorded := store.String(job["digest"]); recorded != "" && recorded != digest {
		return "目标标签当前摘要与任务已记录的摘要不一致"
	}
	labels := store.Object(info["labels"])
	if store.String(labels["swr-builder.job"]) != fmt.Sprint(store.Int(job["id"])) {
		return "镜像缺少本任务的 swr-builder.job 标记，可能为外部推送"
	}
	marker := store.String(labels["swr-builder.job-marker"])
	if (marker != "" || store.Bool(store.Object(job["app_snapshot"])["build_marker"])) && marker != s.buildJobMarker(job) {
		return "镜像构建标记与本平台任务不符"
	}
	if platform != "" && !buildengine.PlatformMatches(platform, store.String(info["os"]), store.String(info["architecture"]), store.String(info["variant"])) {
		return "镜像平台与任务目标平台不一致"
	}
	return ""
}

func hideBuildInputs(q *Request, r store.Row) {
	if !q.User.Can("platform.admin") {
		for _, key := range []string{"dockerfile", "root_base_image", "root_base_digest", "base_registry_id", "base_registry_name", "base_registry_version"} {
			delete(r, key)
		}
	}
	delete(r, "app_snapshot")
	delete(r, "request_key")
	delete(r, "request_hash")
	delete(r, "lease_owner")
	delete(r, "lease_until")
	delete(r, "fencing_token")
}
func readLog(path string, offset int64) (store.Row, error) {
	if offset < 0 {
		offset = 0
	}
	f, e := os.Open(path)
	if os.IsNotExist(e) {
		return store.Row{"text": "", "offset": int64(0), "size": int64(0), "has_more": false}, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	var totalSize int64
	if info, statErr := f.Stat(); statErr == nil {
		totalSize = info.Size()
	}
	if offset > totalSize && totalSize > 0 {
		offset = totalSize
	}
	if _, e = f.Seek(offset, 0); e != nil {
		return nil, e
	}
	const maxChunk = 256 << 10
	b, e := io.ReadAll(io.LimitReader(f, maxChunk))
	// 到达 256 KiB 分块上限时避免截断多字节 UTF-8 字符导致前端出现乱码。
	if len(b) == maxChunk {
		i := len(b) - 1
		for back := 0; i > 0 && back < utf8.UTFMax-1 && !utf8.RuneStart(b[i]); back++ {
			i--
		}
		if !utf8.FullRune(b[i:]) {
			b = b[:i]
		}
	}
	nextOffset := offset + int64(len(b))
	return store.Row{"text": string(b), "offset": nextOffset, "size": totalSize, "has_more": nextOffset < totalSize}, e
}
func (s *Server) StartWorkers(ctx context.Context) {
	s.workerWG.Add(5)
	go func() { defer s.workerWG.Done(); s.buildWorker(ctx) }()
	go func() { defer s.workerWG.Done(); s.preparationWorker(ctx) }()
	go func() { defer s.workerWG.Done(); s.deploymentWorker(ctx) }()
	go func() { defer s.workerWG.Done(); s.configReleaseWorker(ctx) }()
	go func() { defer s.workerWG.Done(); s.settingsWorker(ctx) }()
}
func (s *Server) buildWorker(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	swept := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if time.Since(swept) >= 10*time.Minute {
				swept = time.Now()
				if err := s.sweepWorkDirs(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("清理过期构建与发布目录失败", "error", err)
				}
				if err := s.sweepAuditLogs(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("清理过期审计记录失败", "error", err)
				}
			}
			if err := s.recoverExpiredBuilds(ctx); err != nil {
				slog.Error("核对构建租约失败", "error", err)
				continue
			}
			for {
				job, e := s.claimBuild(ctx)
				if e != nil || job == nil {
					break
				}
				s.workerWG.Add(1)
				go func(j store.Row) { defer s.workerWG.Done(); s.executeBuild(ctx, j) }(job)
			}
		}
	}
}

// sweepWorkDirs removes the files of builds and releases that ended more than build.log_retention_days
// ago (default 180, 0 keeps everything), so data_dir does not grow with every run. Rows stay for history;
// a build awaiting reconciliation keeps its directory.
func (s *Server) sweepWorkDirs(ctx context.Context) error {
	days := s.current().Build.LogRetentionDays
	if days <= 0 {
		return nil
	}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour).UTC()
	jobs, err := s.DB.Query(ctx, "SELECT id FROM jobs WHERE status IN ('success','failed','cancelled') AND finished_at<$1 ORDER BY id LIMIT 500", cutoff)
	if err != nil {
		return err
	}
	for _, row := range jobs {
		if err := os.RemoveAll(filepath.Join(s.Config.DataDir, "jobs", fmt.Sprint(store.Int(row["id"])))); err != nil {
			return err
		}
	}
	releases, err := s.DB.Query(ctx, "SELECT id FROM deployments WHERE status IN ('success','failed','cancelled','rejected') AND finished_at<$1 ORDER BY id LIMIT 500", cutoff)
	if err != nil {
		return err
	}
	for _, row := range releases {
		if err := os.Remove(filepath.Join(s.Config.DataDir, "deployments", fmt.Sprint(store.Int(row["id"]))+".log")); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	// Multipart spill files left by uploads that a crash interrupted (only in the platform's own TMPDIR).
	tmp := filepath.Join(s.Config.DataDir, "tmp")
	if entries, err := os.ReadDir(tmp); err == nil {
		for _, entry := range entries {
			if info, err := entry.Info(); err == nil && strings.HasPrefix(entry.Name(), "multipart-") && time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(tmp, entry.Name()))
			}
		}
	}
	return nil
}

// sweepAuditLogs removes audit records older than security.audit_retention_days. The default 0 keeps them all;
// a configured period is never shorter than 180 days. Each run deletes in bounded batches and leaves one
// audit.purge record behind (OLD-SEC-06).
func (s *Server) sweepAuditLogs(ctx context.Context) error {
	days := s.current().Security.AuditRetentionDays
	if days <= 0 {
		return nil
	}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour).UTC()
	var removed int64
	for range 20 {
		result, err := s.DB.Exec(ctx, "DELETE FROM audit_logs WHERE id IN (SELECT id FROM audit_logs WHERE created_at<$1 ORDER BY id LIMIT 5000)", cutoff)
		if err != nil {
			return err
		}
		n, _ := result.RowsAffected()
		removed += n
		if n < 5000 {
			break
		}
	}
	if removed > 0 {
		slog.Info("已清理过期审计记录", "count", removed, "retention_days", days)
		s.writeAudit(ctx, nil, "audit.purge", "", "", store.Row{"count": removed, "retention_days": days})
	}
	return nil
}

func (s *Server) claimBuild(ctx context.Context) (store.Row, error) {
	// 空闲队列先做轻量只读探查，避免每秒无意义地获取表级排他锁阻塞心跳和入队。
	queued, err := s.DB.Query(ctx, "SELECT 1 FROM jobs WHERE status='queued' AND cancel_requested=FALSE LIMIT 1")
	if err != nil || len(queued) == 0 {
		return nil, err
	}
	var job store.Row
	e := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "LOCK TABLE jobs IN EXCLUSIVE MODE"); e != nil {
			return e
		}
		rows, e := store.Query(ctx, tx, `SELECT * FROM jobs j WHERE status='queued' AND cancel_requested=FALSE
			AND (SELECT COUNT(*) FROM jobs WHERE status='running')<$1 AND NOT EXISTS (
				SELECT 1 FROM jobs a WHERE a.status='running' AND
				COALESCE(a.destination_repo,regexp_replace(a.image, ':[^/:]+$', ''),a.repository)=COALESCE(j.destination_repo,regexp_replace(j.image, ':[^/:]+$', ''),j.repository))
			ORDER BY id LIMIT 1 FOR UPDATE`, s.current().Build.MaxConcurrent)
		if e != nil || len(rows) == 0 {
			return e
		}
		job = rows[0]
		job["fencing_token"] = store.Int(job["fencing_token"]) + 1
		_, e = tx.ExecContext(ctx, "UPDATE jobs SET status='running',started_at=CURRENT_TIMESTAMP,step='build',lease_owner=$2,lease_until="+buildLeaseDurationSQL+",fencing_token=$3 WHERE id=$1", job["id"], s.WorkerID, job["fencing_token"])
		return e
	})
	return job, e
}
func (s *Server) executeBuild(parent context.Context, job store.Row) {
	parent = buildengine.WithRegistryLog(parent, "job_id", job["id"], "app_id", job["app_id"])
	id := store.Int(job["id"])
	start := time.Now()
	logger := slog.With("job_id", id, "app_id", job["app_id"], "registry_id", job["registry_id"])
	logger.Info("构建任务开始", "stage", "build")
	ctx, cancel := context.WithTimeout(parent, time.Duration(s.current().Build.TimeoutSeconds)*time.Second)
	lease := buildLease{s, id, store.Int(job["fencing_token"])}
	if err := lease.update(ctx, "lease_until="+buildLeaseDurationSQL, " AND cancel_requested=FALSE"); err != nil {
		cancel()
		lease.failed("构建已取消或执行权已变化")
		return
	}
	stopHeartbeat := lease.watch(ctx, cancel)
	defer stopHeartbeat()
	s.mu.Lock()
	s.cancelBuild[id] = cancel
	s.mu.Unlock()
	defer func() { cancel(); s.mu.Lock(); delete(s.cancelBuild, id); s.mu.Unlock() }()
	dir := filepath.Join(s.Config.DataDir, "jobs", fmt.Sprint(id))
	log, e := os.OpenFile(filepath.Join(dir, "build.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		logger.Error("无法创建构建日志", "stage", "build")
		lease.failed("无法创建构建日志")
		return
	}
	defer log.Close()
	stage := "build"
	failBuild := func(err error) {
		diagnostic := logger.With("stage", stage, "elapsed_ms", time.Since(start).Milliseconds(), "job_log", fmt.Sprintf("jobs/%d/build.log", id))
		var problem *buildengine.RegistryError
		if errors.As(err, &problem) {
			diagnostic = diagnostic.With("code", problem.Code, "diagnostic", problem.Error())
		}
		var commandError *buildengine.DockerCommandError
		if errors.As(err, &commandError) {
			diagnostic = diagnostic.With("code", commandError.Code, "command", commandError.Command, "exit_code", commandError.ExitCode)
		}
		diagnostic.Warn("构建任务未完成")
		log.WriteString("\n构建失败：" + err.Error() + "\n")
		lease.failed(err.Error())
	}
	if err := s.authorizeBuildExecution(ctx, job); err != nil {
		failBuild(err)
		return
	}
	settings, err := s.connectionAt(ctx, job["registry_id"], job["registry_version"], registryPush)
	if err != nil {
		failBuild(fmt.Errorf("推送仓库凭据版本不可用"))
		return
	}
	app := store.Object(job["app_snapshot"])
	app["build_profile"] = job["build_profile"]
	pulling := settings
	erp := job["build_profile"] == buildengine.ERPProfile
	if erp {
		app["platform"] = job["platform"]
		pulling, err = s.connectionAt(ctx, job["base_registry_id"], job["base_registry_version"], registryBuildRead)
		host, _, _, refErr := buildengine.ERPImageReference(store.String(job["base_image"]))
		pushHost, _, _, pushErr := buildengine.ERPImageReference(store.String(job["image"]))
		if err != nil || refErr != nil || pushErr != nil || !strings.EqualFold(host, registryHost(pulling.Registry.Server)) || !strings.EqualFold(pushHost, registryHost(settings.Registry.Server)) {
			failBuild(fmt.Errorf("任务锁定的拉取或推送仓库版本不可用"))
			return
		}
	} else {
		if readCfg, readErr := s.connectionAt(ctx, job["registry_id"], job["registry_version"], registryBuildRead); readErr == nil {
			pulling = readCfg
		}
	}
	if !settings.Build.KeepContext {
		defer os.RemoveAll(filepath.Join(dir, "files"))
	}
	limit := settings.Build.MaxExtractMB
	if limit < 1 {
		limit = 4096
	}
	contextDir, e := buildengine.PrepareContext(dir, app, store.Array(job["files"]), limit<<20)
	if e != nil {
		failBuild(e)
		return
	}
	if !settings.Build.KeepContext {
		defer os.RemoveAll(contextDir)
	}
	if erp {
		if e = s.verifyERPBase(ctx, job, pulling); e != nil {
			failBuild(e)
			return
		}
	}
	dockerfile, e := buildengine.RenderDockerfile(app, job)
	if e != nil {
		failBuild(e)
		return
	}
	if erp && dockerfile != store.String(job["dockerfile"]) {
		failBuild(fmt.Errorf("Dockerfile 与预览记录不一致"))
		return
	}
	if e = os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte(dockerfile), 0600); e != nil {
		failBuild(e)
		return
	}
	if e = lease.update(ctx, "dockerfile=$4", " AND cancel_requested=FALSE", dockerfile); e != nil {
		failBuild(e)
		return
	}
	dockerConfig := filepath.Join(dir, "docker-config")
	defer os.RemoveAll(dockerConfig)
	if e = buildDockerAuth(dockerConfig, settings); e != nil {
		failBuild(e)
		return
	}
	pullConfig := dockerConfig
	if pulling.Registry != settings.Registry {
		pullConfig = filepath.Join(dir, "docker-pull-config")
		defer os.RemoveAll(pullConfig)
		if e = buildDockerAuth(pullConfig, pulling); e != nil {
			failBuild(e)
			return
		}
	}
	runner := buildengine.NewDockerRunner(settings.Build.DockerBinary, contextDir, log, logger, settings.Registry, pulling.Registry)
	runWithTimeout := func(stepTimeout time.Duration, config string, args ...string) (string, error) {
		stepCtx, stepCancel := ctx, func() {}
		if stepTimeout > 0 {
			stepCtx, stepCancel = context.WithTimeout(ctx, stepTimeout)
		}
		defer stepCancel()
		delegate := len(args) > 0 && args[0] == "build" && (pulling.Registry.Insecure || pulling.Registry.InsecureSkipTLSVerify || pulling.Registry.CAPEM != "")
		return runner.Run(stepCtx, config, "", delegate, args...)
	}
	run := func(config string, args ...string) error {
		_, err := runWithTimeout(0, config, args...)
		return err
	}
	login := func(dir string, c liveSettings) error {
		if c.Registry.Username == "" && c.Registry.Password == "" {
			return nil
		}
		if c.Registry.Username == "" || c.Registry.Password == "" {
			return fmt.Errorf("仓库登录凭据不完整")
		}
		loginCtx, loginCancel := context.WithTimeout(ctx, 120*time.Second)
		defer loginCancel()
		_, err := runner.Run(loginCtx, dir, c.Registry.Password+"\n", false, "login", "--username", c.Registry.Username, "--password-stdin", registryHost(c.Registry.Server))
		return err
	}
	stage = "login"
	if err = lease.update(ctx, "step='login'", " AND cancel_requested=FALSE"); err != nil {
		failBuild(err)
		return
	}
	if err = login(dockerConfig, settings); err != nil {
		failBuild(err)
		return
	}
	if pulling.Registry != settings.Registry {
		if err = login(pullConfig, pulling); err != nil {
			failBuild(err)
			return
		}
	}
	stage = "build"
	if err = lease.update(ctx, "step='build'", " AND cancel_requested=FALSE"); err != nil {
		failBuild(err)
		return
	}
	args := []string{"build", "--pull", "-t", store.String(job["image"])}
	if platform := store.String(app["platform"]); platform != "" {
		args = append(args, "--platform", platform)
	}
	for key, value := range map[string]string{"org.opencontainers.image.created": time.Now().UTC().Format(time.RFC3339), "swr-builder.base-image": store.String(job["base_image"]), "swr-builder.operator": store.String(job["operator"]), "org.opencontainers.image.version": store.String(job["new_tag"]), "swr-builder.job": fmt.Sprint(id), "swr-builder.job-marker": s.buildJobMarker(job), "swr-builder.mode": store.String(job["mode"])} {
		args = append(args, "--label", key+"="+value)
	}
	args = append(args, settings.Build.ExtraBuildArgs...)
	args = append(args, ".")
	if e = run(pullConfig, args...); e != nil {
		failBuild(e)
		return
	}
	builtLocal := true
	succeeded := false
	defer func() {
		if !succeeded && builtLocal && settings.Build.CleanupLocalImages {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanCancel()
			_, _ = runner.Run(cleanCtx, dockerConfig, "", false, "image", "rm", store.String(job["image"]))
		}
	}()
	stage = "verify_platform"
	platform := store.String(app["platform"])
	expectedArch := store.String(app["expected_arch"])
	if platform != "" || expectedArch != "" {
		raw, err := runWithTimeout(60*time.Second, pullConfig, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", store.String(job["image"]))
		if err != nil {
			failBuild(err)
			return
		}
		osName, arch, ok := strings.Cut(buildengine.DockerLastLine(raw), "/")
		if !ok || (platform != "" && !buildengine.PlatformMatches(platform, osName, arch, "")) || (expectedArch != "" && buildengine.NormalizeArch(arch) != expectedArch) {
			failBuild(fmt.Errorf("构建产物平台无法确认或与目标架构不一致，已停止推送"))
			return
		}
	}
	stage = "verify_tag"
	readSettings, e := s.connectionAt(ctx, job["registry_id"], job["registry_version"], registryBuildRead)
	if e != nil {
		failBuild(e)
		return
	}
	reader := s.registryClient(readSettings)
	readContext := buildengine.WithRegistryLog(ctx, "registry_id", job["registry_id"], "registry_version", job["registry_version"], "build_role", "verify_output", "credential_purpose", "build_read")
	tags, e := reader.Tags(readContext, store.String(job["repository"]))
	if e != nil {
		failBuild(e)
		return
	}
	if slices.Contains(tags, store.String(job["new_tag"])) {
		failBuild(fmt.Errorf("推送前发现版本已存在，停止覆盖"))
		return
	}
	if e = s.authorizeBuildExecution(ctx, job); e != nil {
		failBuild(e)
		return
	}
	if e = lease.update(ctx, "step='push'", " AND cancel_requested=FALSE"); e != nil {
		failBuild(e)
		return
	}
	stage = "push"
	logger.Info("开始推送构建镜像", "stage", stage)
	pushLogStart, e := log.Seek(0, io.SeekEnd)
	if e != nil {
		failBuild(e)
		return
	}
	pushOutput, e := runWithTimeout(0, dockerConfig, "push", store.String(job["image"]))
	if e != nil {
		failBuild(e)
		return
	}
	stage = "verify_digest"
	var info store.Row
	if erp {
		info, e = verifiedERPImage(readContext, reader, store.String(job["repository"]), store.String(job["new_tag"]), store.String(app["platform"]))
	} else {
		info, e = reader.Info(readContext, store.String(job["repository"]), store.String(job["new_tag"]), store.String(app["platform"]))
	}
	if e != nil {
		failBuild(e)
		return
	}
	digest := store.String(info["digest"])
	published := pushedDigestFromText(pushOutput)
	if published == "" {
		var err error
		published, err = pushedDigest(log.Name(), pushLogStart)
		if err != nil {
			failBuild(err)
			return
		}
	}
	if published == "" {
		raw, err := runWithTimeout(60*time.Second, dockerConfig, "image", "inspect", "--format", "{{json .RepoDigests}}", store.String(job["image"]))
		var refs []string
		if err == nil && json.Unmarshal([]byte(buildengine.DockerLastLine(raw)), &refs) == nil {
			repo := strings.TrimSuffix(store.String(job["image"]), ":"+store.String(job["new_tag"]))
			for _, ref := range refs {
				if ref == repo+"@"+digest {
					published = digest
					break
				}
			}
		}
	}
	if !imageSHA256.MatchString(digest) || published != digest {
		failBuild(fmt.Errorf("推送回执与仓库当前镜像摘要无法核对，请检查目标标签是否已变更"))
		return
	}
	if platform != "" && !buildengine.PlatformMatches(platform, store.String(info["os"]), store.String(info["architecture"]), store.String(info["variant"])) {
		failBuild(fmt.Errorf("仓库镜像与目标平台不一致"))
		return
	}
	pushLatest := !erp && store.String(job["new_tag"]) != "latest" && store.Bool(app["push_latest"])
	if pushLatest {
		if e = s.authorizeBuildExecution(ctx, job); e != nil {
			failBuild(e)
			return
		}
		stage = "push_latest"
		if e = lease.update(ctx, "step='push_latest',digest=$4,lease_until="+buildLeaseDurationSQL, " AND cancel_requested=FALSE", digest); e != nil {
			failBuild(e)
			return
		}
		latest := strings.TrimSuffix(store.String(job["image"]), ":"+store.String(job["new_tag"])) + ":latest"
		if e = run(dockerConfig, "tag", store.String(job["image"]), latest); e == nil {
			e = run(dockerConfig, "push", latest)
		}
		if e != nil {
			failBuild(fmt.Errorf("版本镜像已推送，但 latest 标签推送失败"))
			return
		}
		current, err := reader.ManifestDigest(readContext, store.String(job["repository"]), "latest")
		if err != nil || current != digest {
			failBuild(fmt.Errorf("版本镜像已推送，但 latest 的仓库摘要未能与其核对"))
			return
		}
	}
	if settings.Build.CleanupLocalImages {
		var images []string
		if store.String(job["mode"]) == "incremental" && store.String(job["base_image"]) != "" && store.String(job["base_image"]) != store.String(job["image"]) {
			// 增量构建优先清理旧基线引用，保留刚构建的新镜像层缓存以加速下次累加。
			images = []string{"image", "rm", store.String(job["base_image"])}
		} else {
			images = []string{"image", "rm", store.String(job["image"])}
		}
		if pushLatest {
			images = append(images, strings.TrimSuffix(store.String(job["image"]), ":"+store.String(job["new_tag"]))+":latest")
		}
		if _, e := runWithTimeout(60*time.Second, dockerConfig, images...); e != nil {
			log.WriteString("本地镜像清理失败，已推送镜像不受影响\n")
		}
	}
	succeeded = true
	resultCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	e = lease.update(resultCtx, "status='success',step='done',digest=$4,finished_at=CURRENT_TIMESTAMP,lease_owner=NULL,lease_until=NULL", "", info["digest"])
	if errors.Is(e, errBuildLeaseLost) {
		// The lease expired after the push was verified and recovery marked the job for reconciliation;
		// this executor holds the same fencing token and has already checked the digest.
		var res sql.Result
		if res, e = s.DB.Exec(resultCtx, "UPDATE jobs SET status='success',step='done',digest=$3,error='',finished_at=CURRENT_TIMESTAMP WHERE id=$1 AND fencing_token=$2 AND status='unknown'", id, lease.token, info["digest"]); e == nil {
			if n, _ := res.RowsAffected(); n != 1 {
				e = errBuildLeaseLost
			}
		}
	}
	if e != nil {
		slog.Error("记录构建推送结果失败", "job_id", id, "error", e)
	} else {
		logger.Info("构建任务完成", "stage", "done", "elapsed_ms", time.Since(start).Milliseconds())
	}
}

var pushDigestPattern = regexp.MustCompile(`(?i)\bdigest:\s*(sha256:[a-f0-9]{64})\b`)

func pushedDigestFromText(text string) string {
	var digest string
	for _, match := range pushDigestPattern.FindAllStringSubmatch(text, -1) {
		if len(match) > 1 {
			digest = match[1]
		}
	}
	return digest
}

// Docker 的推送回执是清单或多架构索引的摘要，不能用配置 blob 的摘要代替。
func pushedDigest(path string, start int64) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err = file.Seek(start, io.SeekStart); err != nil {
		return "", err
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var digest string
	for scanner.Scan() {
		if match := pushDigestPattern.FindStringSubmatch(scanner.Text()); match != nil {
			digest = match[1]
		}
	}
	return digest, scanner.Err()
}

func buildDockerAuth(dir string, settings liveSettings) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	auths := store.Row{}
	if settings.Registry.Username != "" || settings.Registry.Password != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(settings.Registry.Username + ":" + settings.Registry.Password))
		auths[registryHost(settings.Registry.Server)] = store.Row{"auth": auth}
	}
	return os.WriteFile(filepath.Join(dir, "config.json"), []byte(store.JSON(store.Row{"auths": auths})), 0600)
}

func (s *Server) WaitWorkers(ctx context.Context) error {
	done := make(chan struct{})
	go func() { s.workerWG.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
