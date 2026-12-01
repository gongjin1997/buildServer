package server

import (
	"context"
	"database/sql"
	"log/slog"

	"net/url"
	"regexp"
	"strings"
	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
	"time"
)

var namespaceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func validRegistryHost(host string) bool {
	u, e := url.Parse("https://" + host)
	return e == nil && u.Host == host && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(host, "/?#@ ")
}
func preparationPublic(row store.Row) store.Row {
	out := store.Clone(row)
	for _, k := range []string{"request_hash", "request_key", "cluster_server", "cluster_credential"} {
		delete(out, k)
	}
	return out
}
func (s *Server) preparationRoutes() {
	const path = "/api/environments/{id}/preparations"
	s.Handle("GET", path, "authenticated", false, false, func(q *Request) (any, error) {
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM environment_preparations WHERE environment_id=$1 ORDER BY id DESC", q.ID())
		if e != nil {
			return nil, e
		}
		out := []store.Row{}
		for _, r := range rows {
			if q.User.In("environment", q.ID(), "environment.config") || q.User.In("namespace", store.Int(r["namespace_id"]), "namespace.view") {
				out = append(out, preparationPublic(r))
			}
		}
		return page(q, out), nil
	})
	s.Handle("GET", path+"/{task}", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.DB.One(q.Context(), "SELECT * FROM environment_preparations WHERE environment_id=$1 AND id=$2", q.ID(), store.Int(q.R.PathValue("task")))
		if e != nil {
			return nil, e
		}
		if !s.envVisible(q.Context(), q.User, q.ID()) || !q.User.In("environment", q.ID(), "environment.config") && !q.User.In("namespace", store.Int(r["namespace_id"]), "namespace.view") {
			return nil, missing()
		}
		return preparationPublic(r), nil
	})
	s.Handle("POST", path, "environment.config", false, true, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") || !q.User.In("environment", q.ID(), "cluster.manage") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		return s.queuePreparation(q, m)
	})
	s.Handle("POST", path+"/{task}/retry", "environment.config", false, true, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") || !q.User.In("environment", q.ID(), "cluster.manage") {
			return nil, forbidden()
		}
		id := store.Int(q.R.PathValue("task"))
		e := s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			r, e := store.One(q.Context(), tx, "SELECT * FROM environment_preparations WHERE id=$1 AND environment_id=$2 FOR UPDATE", id, q.ID())
			if e != nil {
				return e
			}
			if r["status"] != "failed" {
				return conflict("仅失败的任务可重试")
			}
			if store.Int(r["created_by"]) != q.User.ID() && !q.User.Can("platform.admin") {
				return forbidden()
			}
			if _, e = store.One(q.Context(), tx, "SELECT id FROM namespaces WHERE id=$1 AND environment_id=$2 AND deleted_at IS NULL FOR UPDATE", r["namespace_id"], q.ID()); e != nil {
				return e
			}
			later, e := store.Query(q.Context(), tx, "SELECT id FROM environment_preparations WHERE namespace_id=$1 AND id>$2 LIMIT 1", r["namespace_id"], id)
			if e != nil {
				return e
			}
			if len(later) > 0 {
				return conflict("已有更新的准备任务，请按当前目标重新确认")
			}
			return store.Update(q.Context(), tx, "environment_preparations", id, store.Row{"status": "queued", "message": "", "updated_at": now()})
		})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.prepare.retry", id)
		return store.Row{"id": id, "status": "queued"}, nil
	})
}
func (s *Server) queuePreparation(q *Request, m store.Row) (store.Row, error) {
	ctx := q.Context()
	key := q.R.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 {
		return nil, invalid("资源准备需要有效的幂等键")
	}
	// Preparations write to clusters and only run while releases are enabled; say so instead of queueing silently.
	if !s.current().General.DeployEnabled {
		return nil, conflict("发布开关已关闭，环境准备不会执行；请在参数设置中开启发布后再提交")
	}
	mode := store.String(m["secret_mode"])
	secret := store.String(m["secret_name"])
	if mode != "reference" && mode != "manage" && mode != "namespace" {
		return nil, invalid("请选择资源准备模式")
	}
	if mode == "namespace" {
		secret = ""
	} else if !dnsName.MatchString(secret) || len(secret) > 253 {
		return nil, invalid("拉取 Secret 名称无效")
	}
	nid := store.Int(m["namespace_id"])
	rid := store.Int(m["registry_id"])
	if mode != "manage" {
		rid = 0
	}
	hash := store.Digest([]any{nid, mode, secret, rid, store.Int(m["registry_version"])})
	var result store.Row
	e := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		rows, err := store.Query(ctx, tx, "SELECT * FROM environment_preparations WHERE environment_id=$1 AND created_by=$2 AND request_key=$3", q.ID(), q.User.ID(), key)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			if rows[0]["request_hash"] != hash {
				return conflict("幂等键已用于其他准备请求")
			}
			result = rows[0]
			return nil
		}
		ns, err := store.One(ctx, tx, "SELECT n.name,n.cluster_id,c.server FROM namespaces n JOIN clusters c ON n.cluster_id=c.id AND c.deleted_at IS NULL AND c.enabled=TRUE AND c.status<>'draft' WHERE n.id=$1 AND n.environment_id=$2 AND n.deleted_at IS NULL FOR UPDATE OF n", nid, q.ID())
		if err != nil {
			return err
		}
		if !namespaceName.MatchString(store.String(ns["name"])) {
			return invalid("命名空间名称不符合 Kubernetes 规则")
		}
		active, err := store.Query(ctx, tx, "SELECT id FROM environment_preparations WHERE namespace_id=$1 AND status IN ('queued','running') LIMIT 1", nid)
		if err != nil {
			return err
		}
		if len(active) > 0 {
			return conflict("此命名空间已有进行中的准备任务")
		}
		var version any
		if mode == "manage" {
			r, err := store.One(ctx, tx, "SELECT r.*,v.number AS version FROM resources r JOIN resource_versions v ON v.id=r.current_version_id WHERE r.id=$1 AND r.type='swr' AND r.deleted_at IS NULL FOR UPDATE OF r", rid)
			if err != nil {
				return err
			}
			if !s.resourceAllowed(q, r, false) || !resourceWithin(r, q.ID(), nid) {
				return forbidden()
			}
			selections, err := store.Query(ctx, tx, "SELECT target_id FROM environment_selections WHERE environment_id=$1 AND requirement='swr'", q.ID())
			if err != nil {
				return err
			}
			version = r["version"]
			if len(selections) > 0 {
				if store.Int(selections[0]["target_id"]) != rid {
					return conflict("请选择当前环境关联的拉取仓库")
				}
			}
			if v := store.Int(m["registry_version"]); v > 0 && v != store.Int(version) {
				return conflict("仓库配置已变更，请重新确认")
			}
			rec, err := store.One(ctx, tx, "SELECT attributes FROM resource_versions WHERE resource_id=$1 AND number=$2", rid, version)
			if err != nil {
				return err
			}
			if store.String(store.Object(rec["attributes"])["password"]) == "" {
				return invalid("此仓库尚未配置拉取凭据，可先选择仅准备命名空间或引用已有 Secret")
			}

		}
		if e := pinCluster(ctx, tx, q.ID(), store.Int(ns["cluster_id"]), false); e != nil {
			return e
		}
		connection, e := store.One(ctx, tx, effectiveClusterConnection+" FOR UPDATE", ns["cluster_id"])
		if e != nil {
			return e
		}
		id, err := store.Insert(ctx, tx, "environment_preparations", store.Row{"environment_id": q.ID(), "namespace_id": nid, "cluster_id": ns["cluster_id"], "cluster_server": connection["server"], "cluster_credential": connection["credential"], "namespace_name": ns["name"], "secret_name": secret, "secret_mode": mode, "registry_id": nullable(rid), "registry_version": version, "created_by": q.User.ID(), "created_at": now(), "updated_at": now(), "status": "queued", "request_key": key, "request_hash": hash})
		if err != nil {
			return err
		}
		result, err = store.One(ctx, tx, "SELECT * FROM environment_preparations WHERE id=$1", id)
		return err
	})
	if e != nil {
		return nil, e
	}
	q.Audit("environment.prepare", result["id"])
	return preparationPublic(result), nil
}
func resourceWithin(r store.Row, env, ns int64) bool {
	return r["scope_type"] == "platform" || r["scope_type"] == "environment" && store.Int(r["scope_id"]) == env || r["scope_type"] == "namespace" && store.Int(r["scope_id"]) == ns
}
func (s *Server) preparationWorker(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s.current().General.DeployEnabled {
				// Up to four steps per tick, so one environment's queue does not hold the others back.
				for range 4 {
					if e := s.advancePreparation(ctx); e != nil && ctx.Err() == nil {
						slog.Error("资源准备调度失败", "error", e)
					}
				}
			}
		}
	}
}

// Each step validates in a short DB transaction, executes Kubernetes I/O outside any DB transaction,
// and commits its single receipt in a second short transaction.
func (s *Server) advancePreparation(ctx context.Context) error {
	type prepStep struct {
		ready           bool
		id              int64
		envID           int64
		nsID            int64
		createdBy       int64
		nsName          string
		secretMode      string
		secretName      string
		namespaceResult string
		clusterServer   string
		credential      string
		legacy          bool
		auth            store.Row
	}
	var step prepStep
	var picked int64
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		rows, e := store.Query(ctx, tx, "SELECT * FROM environment_preparations WHERE status='queued' OR (status='running' AND (lease_until IS NULL OR lease_until<=CURRENT_TIMESTAMP)) ORDER BY updated_at,id LIMIT 1 FOR UPDATE SKIP LOCKED")
		if e != nil || len(rows) == 0 {
			return e
		}
		r := rows[0]
		id := store.Int(r["id"])
		picked = id
		ns, e := store.One(ctx, tx, "SELECT n.id,coalesce(pin.server,c.server) AS server,coalesce(pin.credential,c.credential_encrypted) AS credential_encrypted FROM namespaces n JOIN clusters c ON c.id=n.cluster_id LEFT JOIN environment_cluster_connections pin ON pin.environment_id=n.environment_id AND pin.cluster_id=n.cluster_id JOIN environments env ON env.id=n.environment_id WHERE n.id=$1 AND n.environment_id=$2 AND n.cluster_id=$3 AND n.name=$4 AND n.deleted_at IS NULL AND c.deleted_at IS NULL AND c.enabled=TRUE AND c.status<>'draft' AND env.deleted_at IS NULL", r["namespace_id"], r["environment_id"], r["cluster_id"], r["namespace_name"])
		failRow := func(msg string) error {
			return store.Update(ctx, tx, "environment_preparations", id, store.Row{"status": "failed", "message": msg, "lease_owner": "", "lease_until": nil, "updated_at": now()})
		}
		legacy := r["cluster_credential"] == nil
		if e == sql.ErrNoRows || (e == nil && legacy && ns["server"] != r["cluster_server"]) {
			return failRow("目标集群或命名空间已变更")
		}
		if e != nil {
			return e
		}
		u, e := store.One(ctx, tx, "SELECT * FROM users WHERE id=$1 AND deleted_at IS NULL", r["created_by"])
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if e == sql.ErrNoRows || !store.Bool(u["enabled"]) {
			return failRow("发起人已不可用")
		}
		user, e := access.LoadFrom(ctx, tx, u)
		if e != nil {
			return e
		}
		if !user.Can("cluster.manage") || !user.In("environment", store.Int(r["environment_id"]), "environment.config") {
			return failRow("准备权限已变化")
		}
		credential := store.String(r["cluster_credential"])
		if legacy {
			credential = store.String(ns["credential_encrypted"])
		}
		var auth store.Row
		nsResult := store.String(r["namespace_result"])
		if nsResult != "" && r["secret_mode"] == "manage" {
			row, err := store.One(ctx, tx, "SELECT res.scope_type,res.scope_id,v.attributes FROM resource_versions v JOIN resources res ON res.id=v.resource_id AND res.deleted_at IS NULL WHERE v.resource_id=$1 AND v.number=$2", r["registry_id"], r["registry_version"])
			if err == sql.ErrNoRows {
				return failRow("固定的拉取仓库版本不可用")
			}
			if err != nil {
				return err
			}
			if !resourceWithin(row, store.Int(r["environment_id"]), store.Int(r["namespace_id"])) || !s.canAccessResource(ctx, user, row, false) {
				return failRow("拉取仓库访问权限已变化")
			}
			auth = store.Object(row["attributes"])
			if !validRegistryHost(store.String(auth["server"])) {
				return failRow("拉取仓库需要有效的主机名和可选端口")
			}
			p, err := s.Box.Decrypt(store.String(auth["password"]))
			if err != nil {
				return failRow("拉取仓库凭据不可用")
			}
			auth["password"] = p
		}
		if _, err := tx.ExecContext(ctx, "UPDATE environment_preparations SET status='running',lease_owner=$2,lease_until=CURRENT_TIMESTAMP + INTERVAL '90 seconds',updated_at=CURRENT_TIMESTAMP WHERE id=$1", id, s.WorkerID); err != nil {
			return err
		}
		step = prepStep{
			ready:           true,
			id:              id,
			envID:           store.Int(r["environment_id"]),
			nsID:            store.Int(r["namespace_id"]),
			createdBy:       store.Int(r["created_by"]),
			nsName:          store.String(r["namespace_name"]),
			secretMode:      store.String(r["secret_mode"]),
			secretName:      store.String(r["secret_name"]),
			namespaceResult: nsResult,
			clusterServer:   store.String(r["cluster_server"]),
			credential:      credential,
			legacy:          legacy,
			auth:            auth,
		}
		return nil
	})
	if err != nil && picked > 0 {
		// A database hiccup while checking a task moves it to the back of the queue instead of blocking the head.
		_, _ = s.DB.Exec(ctx, "UPDATE environment_preparations SET message=$2,updated_at=CURRENT_TIMESTAMP WHERE id=$1 AND status IN ('queued','running')", picked, "暂时无法检查，稍后重试")
	}
	if err != nil || !step.ready {
		return err
	}
	id := step.id

	// Execute Kubernetes API I/O outside any database transaction.
	var receipt string
	var opErr error
	opCtx, opCancel := context.WithTimeout(ctx, 20*time.Second)
	client, opErr := s.kubeForClusterCredential(opCtx, step.clusterServer, step.credential, step.legacy)
	if opErr == nil {
		if step.namespaceResult == "" {
			receipt, opErr = client.EnsureNamespace(opCtx, step.nsName)
		} else {
			receipt, opErr = client.EnsurePullSecret(opCtx, step.nsName, step.secretName, store.String(step.envID), step.auth)
		}
	}
	opCancel()

	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		r, e := store.One(ctx, tx, "SELECT status,namespace_result,lease_owner FROM environment_preparations WHERE id=$1 FOR UPDATE", id)
		if e != nil || r["status"] != "running" || store.String(r["lease_owner"]) != s.WorkerID || store.String(r["namespace_result"]) != step.namespaceResult {
			return e
		}
		fields := store.Row{"status": "failed", "lease_owner": "", "lease_until": nil, "updated_at": now()}
		if opErr != nil {
			fields["message"] = opErr.Error()
			return store.Update(ctx, tx, "environment_preparations", id, fields)
		}
		if step.namespaceResult == "" {
			fields["namespace_result"] = receipt
			fields["status"] = "queued"
			if step.secretMode == "namespace" {
				fields["status"] = "success"
			}
			fields["message"] = ""
			return store.Update(ctx, tx, "environment_preparations", id, fields)
		}
		fields["secret_result"] = receipt
		profiles, e := store.Query(ctx, tx, "SELECT profile FROM environment_profiles WHERE namespace_id=$1 FOR UPDATE", step.nsID)
		if e != nil {
			return e
		}
		if len(profiles) == 0 {
			profile, err := initialProfileFrom(ctx, tx, step.nsID)
			if err != nil {
				return err
			}
			profile["image_pull_secret"] = step.secretName
			_, e = tx.ExecContext(ctx, "INSERT INTO environment_profiles(namespace_id,profile,version,updated_by,updated_at) VALUES($1,$2,1,$3,CURRENT_TIMESTAMP)", step.nsID, store.JSON(profile), step.createdBy)
		} else {
			profile := store.Object(profiles[0]["profile"])
			if profile["image_pull_secret"] != step.secretName {
				profile["image_pull_secret"] = step.secretName
				_, e = tx.ExecContext(ctx, "UPDATE environment_profiles SET profile=$1,version=version+1,updated_by=$2,updated_at=CURRENT_TIMESTAMP WHERE namespace_id=$3", store.JSON(profile), step.createdBy, step.nsID)
			}
		}
		if e != nil {
			return e
		}
		fields["status"] = "success"
		fields["message"] = ""
		return store.Update(ctx, tx, "environment_preparations", id, fields)
	})
}
