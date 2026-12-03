package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
	"time"
)

var errDeployDisabled = errors.New("发布已关闭，任务尚未下发")

func (s *Server) deploymentRoutes() {
	s.Handle("GET", "/api/services/{id}/release-target", "service.deploy", false, false, s.releaseTargetPreview)
	s.Handle("GET", "/api/services/{id}/rollback-preview", "service.rollback", false, false, s.rollbackPreview)
	for endpoint, kind := range map[string]string{"deployments": "deploy", "rollback": "rollback", "restart": "restart", "adopt": "adopt"} {
		endpoint, kind := endpoint, kind
		permission := "service.deploy"
		if kind == "rollback" {
			permission = "service.rollback"
		}
		if kind == "restart" {
			permission = "service.operate"
		}
		s.Handle("POST", "/api/services/{id}/"+endpoint, permission, false, true, func(q *Request) (any, error) {
			svc, e := s.service(q.Context(), q.ID())
			if e != nil {
				return nil, e
			}
			if !s.serviceAllowed(q, svc, permission) {
				return nil, forbidden()
			}
			if kind == "adopt" && (!q.User.In("namespace", store.Int(svc["namespace_id"]), "service.create") || !q.User.In("project", store.Int(svc["project_id"]), "app.view")) {
				return nil, forbidden()
			}
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			row, err := s.submitDeployment(q, svc, kind, m)
			if err == nil && !q.User.Can("platform.admin") {
				return selectFields(store.Object(row), "id", "service_id", "status", "kind", "image", "digest"), nil
			}
			return row, err
		})
	}
	s.Handle("GET", "/api/deployments", "deploy.view", false, true, func(q *Request) (any, error) {
		rows, total, e := s.visibleDeployments(q, true)
		return store.Row{"items": rows, "total": total}, e
	})
	s.Handle("GET", "/api/deployments/{id}", "deploy.view", false, true, func(q *Request) (any, error) {
		r, e := s.DB.One(q.Context(), deploymentSelect+" WHERE d.id=$2", q.User.ID(), q.ID())
		if e != nil {
			return nil, e
		}
		if !releaseVisible(q, r) {
			return nil, missing()
		}
		a, e := s.DB.Query(q.Context(), "SELECT a.*,u.display_name FROM approvals a JOIN users u ON u.id=a.approver_id WHERE a.deployment_id=$1 ORDER BY a.id", q.ID())
		if e != nil {
			return nil, e
		}
		r["approvals"] = a
		plans, err := s.DB.Query(q.Context(), "SELECT inputs FROM deployment_manifests WHERE deployment_id=$1", q.ID())
		if err != nil {
			return nil, err
		}
		removals := []string{}
		if len(plans) > 0 {
			r["config_artifact"] = store.Object(plans[0]["inputs"])["config_artifact"]
			for _, raw := range store.Array(store.Object(plans[0]["inputs"])["removals"]) {
				removals = append(removals, objectKey(store.Object(raw)))
			}
		}
		r["removed_objects"] = removals
		r["release_plan"], err = s.fixedDeploymentPlan(q, r)
		if err != nil {
			return nil, err
		}
		r["can_resume"] = s.canResumeDeployment(q, r)
		r["can_resolve"] = s.canResolveDeployment(q, r)
		r["can_abort_rollout"] = s.canAbortDeploymentRollout(q, r)
		return s.deploymentView(q, r), nil
	})
	s.Handle("GET", "/api/deployments/{id}/log", "deploy.view", false, true, func(q *Request) (any, error) {
		r, e := s.DB.One(q.Context(), "SELECT * FROM deployments WHERE id=$1", q.ID())
		if e != nil {
			return nil, e
		}
		if !releaseVisible(q, r) {
			return nil, missing()
		}
		return readLog(filepath.Join(s.Config.DataDir, "deployments", fmt.Sprint(q.ID())+".log"), q.Int("offset"))
	})
	for _, decision := range []string{"approve", "reject"} {
		decision := decision
		s.Handle("POST", "/api/deployments/{id}/"+decision, "deploy.approve", false, true, func(q *Request) (any, error) {
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			comment := strings.TrimSpace(store.String(m["comment"]))
			if len([]rune(comment)) > 2000 {
				return nil, invalid("审批意见不能超过 2000 字")
			}
			if decision == "reject" && comment == "" {
				return nil, invalid("拒绝发布时请填写原因")
			}
			m["comment"] = comment
			e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
				r, e := store.One(q.Context(), tx, "SELECT * FROM deployments WHERE id=$1 FOR UPDATE", q.ID())
				if e != nil {
					return e
				}
				if r["status"] != "pending_approval" {
					return conflict("发布单不处于待审批状态")
				}
				if store.Int(r["created_by"]) == q.User.ID() {
					return forbidden()
				}
				previous, err := store.One(q.Context(), tx, "SELECT COUNT(*) AS n FROM approvals WHERE deployment_id=$1 AND approver_id=$2", q.ID(), q.User.ID())
				if err != nil {
					return err
				}
				if store.Int(previous["n"]) > 0 {
					return conflict("你已审批此发布")
				}
				nid := store.Int(r["namespace_id"])
				if !q.User.ForApp(nid, store.Int(r["app_id"]), store.Int(r["project_id"]), "deploy.approve", r["environment"]) {
					return forbidden()
				}
				ns, e := store.One(q.Context(), tx, "SELECT id,tier,environment_id,policy_json FROM namespaces WHERE id=$1 AND deleted_at IS NULL", nid)
				if e != nil {
					return e
				}
				policy := delivery.Policy(store.Object(ns["policy_json"]))
				snapshot := store.Object(r["policy_snapshot"])
				adminRequired := store.Bool(policy["require_admin_approval"]) || store.Bool(snapshot["require_admin_approval"])
				if decision == "approve" && adminRequired && !q.User.Can("platform.admin") {
					return fail(403, "ADMIN_APPROVAL_REQUIRED", "此发布需要平台管理员审批")
				}
				value := "approved"
				status := "pending_approval"
				if decision == "reject" {
					value = "rejected"
					status = "rejected"
				}
				if _, e = store.Insert(q.Context(), tx, "approvals", store.Row{"deployment_id": q.ID(), "approver_id": q.User.ID(), "decision": value, "comment": store.String(m["comment"]), "created_at": now()}); e != nil {
					return e
				}
				if decision == "approve" {
					ok, err := s.validApprovalsWith(q.Context(), tx, r, ns)
					if err != nil {
						return err
					}
					if ok {
						status = "queued"
					}
				}
				update := store.Row{"status": status}
				if decision == "reject" {
					update["finished_at"] = now()
				}
				return store.Update(q.Context(), tx, "deployments", q.ID(), update)
			})
			if e != nil {
				return nil, e
			}
			q.Audit("deployment."+decision, q.ID())
			return store.Row{"ok": true}, nil
		})
	}
	s.Handle("POST", "/api/deployments/{id}/resume", "deploy.view", false, true, s.resumeDeployment)
	s.Handle("POST", "/api/deployments/{id}/resolve", "deploy.view", false, true, s.resolveDeployment)
	s.Handle("POST", "/api/deployments/{id}/abort-rollout", "service.operate", false, true, s.abortDeploymentRollout)
	s.Handle("POST", "/api/deployments/{id}/cancel", "deploy.view", false, true, s.cancelDeployment)
}
func (s *Server) submitDeployment(q *Request, svc store.Row, kind string, m store.Row) (any, error) {
	return s.submitPinnedDeployment(q, svc, kind, m, nil, nil)
}
func (s *Server) submitPinnedDeployment(q *Request, svc store.Row, kind string, m, pinned, batchItem store.Row) (any, error) {
	key := q.R.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 {
		return nil, invalid("发布需要 8–128 位 Idempotency-Key")
	}
	hash := store.Digest(store.Row{"kind": kind, "payload": m})
	existing, e := s.DB.Query(q.Context(), "SELECT * FROM deployments WHERE created_by=$1 AND service_id=$2 AND idempotency_key=$3", q.User.ID(), svc["id"], key)
	if e != nil {
		return nil, e
	}
	if len(existing) > 0 {
		if existing[0]["request_hash"] != hash {
			return nil, conflict("幂等键已用于其他请求")
		}
		return existing[0], nil
	}
	if e := unitReleaseBlock(svc); e != nil {
		return nil, e
	}
	var plan *imageReleasePlan
	if kind == "rollback" && store.String(m["preview_token"]) == "" {
		return nil, fail(409, "RELEASE_PREVIEW_REQUIRED", "请先预览并确认回滚计划")
	}
	if kind == "deploy" {
		token := store.String(m["preview_token"])
		if token == "" {
			return nil, fail(409, "RELEASE_PREVIEW_REQUIRED", "请先预览并确认此发布计划")
		}
		plan, e = s.prepareImageRelease(q.Context(), store.Int(svc["id"]), store.Int(m["job_id"]), store.String(m["location"]))
		if e != nil {
			var problem *APIError
			if errors.As(e, &problem) && problem.Status < 500 {
				return nil, releaseDrift()
			}
			return nil, e
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.imageReleaseToken(q.User.ID(), plan))) != 1 {
			return nil, releaseDrift()
		}
		svc = plan.service
	}
	ns, e := s.get(q.Context(), "namespaces", store.Int(svc["namespace_id"]))
	if e != nil {
		return nil, e
	}
	releaseTier := store.String(ns["tier"])
	if eid := store.Int(ns["environment_id"]); eid > 0 {
		env, e := s.get(q.Context(), "environments", eid)
		if e != nil {
			return nil, e
		}
		if env["tier"] == "prod" {
			releaseTier = "prod"
		}
		if env["config_policy"] != delivery.ConfigPolicy {
			return nil, conflict("环境尚未完成配置迁移确认")
		}
	}
	policy := delivery.Policy(store.Object(ns["policy_json"]))
	if e = delivery.PolicyBlock(policy, time.Now()); e != nil {
		return nil, fail(403, "POLICY_BLOCKED", e.Error())
	}
	if !q.User.ForApp(store.Int(ns["id"]), store.Int(svc["app_id"]), store.Int(svc["project_id"]), deploymentPermission(kind), releaseTier) {
		return nil, forbidden()
	}
	artifact := store.Row{}
	var objects []store.Row
	inputs := store.Row{}
	historyHash := ""
	revision := store.Int(svc["current_revision_id"])
	if kind == "deploy" {
		if v, ok := m["config_artifact_version_id"]; ok && store.Int(v) != store.Int(svc["config_artifact_version_id"]) {
			return nil, conflict("服务配置制品已变化，请重新核对")
		}
		artifact = plan.artifact
		objects = plan.objects
		inputs = plan.inputs
	} else if kind == "config" && len(pinned) > 0 {
		if store.Int(pinned["service_id"]) != store.Int(svc["id"]) || store.Int(pinned["namespace_id"]) != store.Int(ns["id"]) || pinned["namespace_name"] != ns["name"] || store.Int(pinned["cluster_id"]) != store.Int(ns["cluster_id"]) {
			return nil, conflict("发布目标已变更，请重新预览")
		}
		artifact = pinned
		revision = store.Int(pinned["revision_id"])
		objects = rowsFromArray(store.Array(pinned["objects"]))
		inputs = store.Object(pinned["inputs"])
	} else if kind == "config" {
		previous, err := appliedDeployment(q.Context(), s.DB.Reader(q.Context()), svc["id"], "d.*", "")
		if err != nil {
			return nil, conflict("服务尚无成功发布，请先发布镜像")
		}
		artifact = previous
	} else if kind == "adopt" {
		stage, err := s.DB.One(q.Context(), "SELECT * FROM service_takeovers WHERE service_id=$1", svc["id"])
		if err != nil {
			return nil, conflict("请先预览并确认接管方案")
		}
		if store.Int(stage["base_revision"]) != revision || stage["plan_hash"] != m["plan_hash"] {
			return nil, conflict("接管方案已变化")
		}
		clear, err := s.Box.Decrypt(store.String(stage["objects"]))
		if err != nil || len(store.Array(store.Object(clear)["original"])) == 0 {
			return nil, conflict("接管缺少固定清单，请重新分析")
		}
		revision = store.Int(stage["candidate_revision"])
		pins := store.Object(stage["live_pins"])
		artifact = store.Row{"image": stage["target_image"], "digest": stage["digest"], "app_name": svc["app_name"], "registry_id": store.Object(pins["_takeover"])["registry_id"], "registry_version": store.Object(pins["_takeover"])["registry_version"]}
		objects, _ = takeoverObjects(store.Array(store.Object(clear)["original"]), svc["id"])
		inputs = store.Row{"takeover_pins": pins, "base_revision": stage["base_revision"], "takeover_hash": stage["plan_hash"], "config_policy": delivery.ConfigPolicy, "service_id": svc["id"], "revision_id": revision}

	} else {
		var previous store.Row
		if kind == "rollback" {
			previous, e = s.DB.One(q.Context(), "SELECT * FROM deployments WHERE service_id=$1 AND status='success' AND id=$2", svc["id"], store.Int(m["target_deployment_id"]))
		} else {
			previous, e = appliedDeployment(q.Context(), s.DB.Reader(q.Context()), svc["id"], "d.*", "")
		}
		if e != nil {
			return nil, conflict("没有可用的成功发布记录")
		}
		artifact = previous
		revision = store.Int(previous["revision_id"])
		rev, e := s.DB.One(q.Context(), "SELECT spec_json FROM service_revisions WHERE id=$1 AND service_id=$2", revision, svc["id"])
		if e != nil {
			return nil, e
		}
		historicalSpec := store.Object(rev["spec_json"])
		if kind == "rollback" && historicalSpec["mode"] != store.Object(svc["spec"])["mode"] {
			return nil, conflict("此记录属于不同的纳管模式，请选择当前模式下的成功发布")
		}
		svc = store.Clone(svc)
		svc["spec"] = historicalSpec
		svc["current_revision_id"] = revision
		objects, inputs, e = s.historicalReleaseObjects(q.Context(), svc, ns, previous, historicalSpec)
		if e != nil {
			return nil, e
		}
		historyHash = store.Digest([]any{objects, inputs})
	}
	jobID := artifact["job_id"]
	if kind == "deploy" {
		jobID = artifact["id"]
	}
	image := store.String(artifact["image"])
	digest := store.String(artifact["digest"])
	if !imageSHA256.MatchString(digest) {
		return nil, invalid("镜像缺少有效摘要")
	}
	registryVersion := artifact["registry_version"]
	if registryVersion == nil {
		registryVersion = s.current().Version
	}
	actual, e := s.artifactDigest(q.Context(), image, artifact["registry_id"], registryVersion)
	if e != nil {
		return nil, e
	}
	if actual != digest {
		return nil, conflict(versionMovedMessage(image, digest))
	}
	parts := strings.Split(image, "/")
	if len(parts) < 3 {
		return nil, invalid("镜像地址无效")
	}
	allowed := store.Strings(policy["allowed_registry_orgs"])
	if len(allowed) > 0 {
		ok := false
		for _, org := range allowed {
			ok = ok || org == parts[1]
		}
		if !ok {
			return nil, orgNotAllowed(parts[1])
		}
	}
	if store.Object(svc["spec"])["mode"] == "managed" && objects == nil {
		objects, inputs, e = s.render(q.Context(), svc, image, 0)
		if e != nil {
			return nil, e
		}
	}
	if objects == nil && store.Object(svc["spec"])["mode"] == "image_only" {
		objects = []store.Row{imageOnlyObject(svc, ns, store.Object(store.Object(svc["spec"])["target"]), image)}
	}
	if len(objects) == 0 {
		return nil, invalid("固定发布计划未生成对象")
	}
	orderReleaseObjects(objects)
	inputs["config_policy"] = delivery.ConfigPolicy
	inputs["release_plan_version"] = releasePlanVersion
	inputs["dependencies"] = releaseDependencies(objects)
	if inputs["object_fingerprints"] == nil || kind == "adopt" {
		inputs["object_fingerprints"] = s.objectFingerprints(objects)
	}
	// Approval is judged at the time the release is requested: outside the namespace's 工作时间 a non-production
	// release needs none (delivery.ApprovalWaived), and its policy snapshot records that.
	requestedAt := s.releaseNow()
	status := "queued"
	if delivery.RequiredApprovalsAt(policy, releaseTier, requestedAt) > 0 {
		status = "pending_approval"
	} else if delivery.ApprovalWaived(policy, releaseTier, requestedAt) {
		policy["approval_waived"] = true
	}
	var id int64
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if batchItem != nil {
			// Cancellation and dispatch take the batch lock before the item lock.
			batch, err := store.One(q.Context(), tx, "SELECT status FROM config_releases WHERE id=$1 FOR UPDATE", batchItem["release_id"])
			if err != nil {
				return err
			}
			item, err := store.One(q.Context(), tx, "SELECT status,deployment_id FROM config_release_items WHERE id=$1 AND release_id=$2 FOR UPDATE", batchItem["id"], batchItem["release_id"])
			if err != nil {
				return err
			}
			if item["deployment_id"] != nil {
				id = store.Int(item["deployment_id"])
				return nil
			}
			if batch["status"] != "running" || item["status"] != "waiting" {
				return conflict("批次已停止下发")
			}
			active, err := store.One(q.Context(), tx, "SELECT EXISTS(SELECT 1 FROM config_release_items WHERE release_id=$1 AND status='deploying') AS active", batchItem["release_id"])
			if err != nil {
				return err
			}
			if store.Bool(active["active"]) {
				return fail(http.StatusConflict, "CONFIG_RELEASE_WAITING", "等待批次中的在途发布结束")
			}
		}
		if _, e := tx.ExecContext(q.Context(), "SELECT pg_advisory_xact_lock($1)", advisoryLockKey("deploy:svc", fmt.Sprint(store.Int(svc["id"])))); e != nil {
			return e
		}
		found, e := store.Query(q.Context(), tx, "SELECT id,request_hash FROM deployments WHERE created_by=$1 AND service_id=$2 AND idempotency_key=$3", q.User.ID(), svc["id"], key)
		if e != nil {
			return e
		}
		if len(found) > 0 {
			if found[0]["request_hash"] != hash {
				return conflict("幂等键已用于其他请求")
			}
			id = store.Int(found[0]["id"])
			return nil
		}
		latestNamespace, err := store.One(q.Context(), tx, "SELECT * FROM namespaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", ns["id"])
		if err != nil {
			return err
		}
		if !q.User.ForApp(store.Int(ns["id"]), store.Int(svc["app_id"]), store.Int(svc["project_id"]), deploymentPermission(kind), latestNamespace["tier"]) {
			return forbidden()
		}
		for _, key := range []string{"name", "cluster_id", "environment_id", "tier", "policy_json"} {
			if store.Digest(latestNamespace[key]) != store.Digest(ns[key]) {
				return releaseDrift()
			}
		}
		current, e := store.One(q.Context(), tx, "SELECT current_revision_id,config_artifact_version_id,unit_version FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", svc["id"])
		if e != nil {
			return e
		}
		if plan != nil && (store.Int(current["current_revision_id"]) != revision ||
			store.Int(current["config_artifact_version_id"]) != store.Int(svc["config_artifact_version_id"]) ||
			store.Int(current["unit_version"]) != store.Int(svc["unit_version"])) {
			return releaseDrift()
		}
		active, err := appliedDeploymentID(q.Context(), tx, svc["id"])
		if err != nil {
			return err
		}
		if pinned["previous_id"] != nil && active != store.Int(pinned["previous_id"]) {
			return conflict("服务已发布新版本，请重新预览配置")
		}
		var previous any
		if kind != "deploy" && kind != "adopt" {
			previous = artifact["id"]
			if pinned["previous_id"] != nil {
				previous = pinned["previous_id"]
			}
		}
		var takeover store.Row
		if kind == "adopt" {
			takeover = store.Object(store.Object(inputs["takeover_pins"])["_takeover"])
		}
		cluster, err := s.chooseDeploymentCluster(q.Context(), tx, ns, previous, takeover, true)
		if err != nil {
			return err
		}
		targetKey, err := s.actualReleaseTarget(cluster, objects)
		if err != nil {
			return err
		}
		if targetKey != "" {
			if _, e := tx.ExecContext(q.Context(), "SELECT pg_advisory_xact_lock($1)", advisoryLockKey("deploy:target", targetKey)); e != nil {
				return e
			}
		}
		targetBaseline, err := s.appliedDeploymentForTarget(q.Context(), tx, svc, ns, targetKey)
		if err != nil {
			return err
		}
		if plan != nil && plan.baseline != targetBaseline {
			return releaseDrift()
		}
		if kind == "rollback" &&
			subtle.ConstantTimeCompare([]byte(store.String(m["preview_token"])), []byte(s.rollbackToken(q.User.ID(), svc, ns, artifact, targetBaseline, cluster, historyHash))) != 1 {
			return releaseDrift()
		}
		if plan != nil && (store.Digest(cluster) != store.Digest(plan.cluster) || targetKey != plan.targetKey ||
			ns["policy_json"] != plan.namespace["policy_json"] || ns["tier"] != plan.namespace["tier"]) {
			return releaseDrift()
		}
		busy, err := store.One(q.Context(), tx, "SELECT COUNT(*) AS n FROM deployments WHERE (service_id=$1 OR release_target_key=$2) AND status IN ('pending_approval','queued','applying','verifying','unknown')", svc["id"], targetKey)
		if err != nil {
			return err
		}
		if store.Int(busy["n"]) > 0 {
			return releaseBusy()
		}
		if kind == "adopt" {
			stage, err := store.One(q.Context(), tx, "SELECT candidate_revision,plan_hash FROM service_takeovers WHERE service_id=$1", svc["id"])
			if err != nil || store.Int(current["current_revision_id"]) != store.Int(inputs["base_revision"]) || stage["plan_hash"] != inputs["takeover_hash"] || store.Int(stage["candidate_revision"]) != revision {
				return conflict("接管方案已变化，请重新分析")
			}
			for _, obj := range objects {
				if delivery.IsWorkload(obj["kind"]) {
					meta := store.Object(obj["metadata"])
					if err := s.reserveTakeoverWorkload(q.Context(), tx, svc["id"], ns["id"], obj["kind"], meta["name"]); err != nil {
						return err
					}
				}
			}
		}
		if kind != "adopt" && store.Object(svc["spec"])["mode"] == "managed" {
			base := targetBaseline
			retired, err := s.retiredReleaseTargets(q.Context(), tx, svc["id"], cluster, targetKey)
			if err != nil {
				return err
			}
			remove, err := releaseRemovalPlan(q.Context(), tx, svc["id"], base, retired, objects)
			if err != nil {
				return err
			}
			inputs = store.Clone(inputs)
			inputs["removals"] = remove
			inputs["removal_baseline"] = base
			inputs["retired_targets"] = retired
			var previousTemplate bool
			if len(remove) > 0 && base > 0 {
				history, err := store.One(q.Context(), tx, "SELECT inputs FROM deployment_manifests WHERE deployment_id=$1", base)
				if err != nil {
					return err
				}
				previousTemplate = store.Int(store.Object(history["inputs"])["workload_template_version_id"]) > 1
			}
			for _, obj := range remove {
				if obj["kind"] != "HorizontalPodAutoscaler" || previousTemplate || store.Int(inputs["workload_template_version_id"]) > 1 || store.Int(svc["workload_template_version_id"]) > 1 {
					// Removing objects always needs approval, inside or outside the 工作时间.
					policy["require_approval"] = true
					delete(policy, "approval_hours")
					delete(policy, "approval_waived")
					if store.Int(policy["min_approvals"]) < 1 {
						policy["min_approvals"] = 1
					}
					status = "pending_approval"
					break
				}
			}
		}
		if kind == "deploy" && store.Int(ns["environment_id"]) > 0 {
			// Re-check the authorized target after the external digest read and before committing the request.
			if _, err := store.One(q.Context(), tx, "SELECT id FROM environments WHERE id=$1 FOR UPDATE", ns["environment_id"]); err != nil {
				return err
			}
			if err := checkBoundCluster(q.Context(), tx, ns["environment_id"], ns["cluster_id"]); err != nil {
				return err
			}
			r, err := store.One(q.Context(), tx, targetRegistryQuery+" FOR UPDATE OF e,r", ns["environment_id"])
			if err != nil || store.Int(r["target_id"]) != store.Int(artifact["registry_id"]) || store.Int(r["target_version"]) != store.Int(registryVersion) || store.String(r["target_organization"]) != store.String(artifact["target_organization"]) || (r["enabled"] != nil && !store.Bool(r["enabled"])) {
				return conflict("环境目标仓库已变更，请重新提交")
			}
			if r["scope_type"] == "platform" && r["enabled"] != nil {
				grant, err := store.One(q.Context(), tx, "SELECT base_prefixes_json FROM project_registry_orgs WHERE project_id=$1 AND registry_id=$2 AND namespace=$3 FOR UPDATE", svc["project_id"], r["target_id"], parts[1])
				repository, _, refErr := imageReference(parts[0], image)
				_, path, _ := strings.Cut(repository, "/")
				if err != nil || refErr != nil || !repositoryAllowed(path, grant["base_prefixes_json"]) {
					return forbiddenOrg(parts[1])
				}
			}
		}
		if plan != nil {
			fresh, err := s.prepareImageRelease(store.ReadTransaction(q.Context(), tx), store.Int(svc["id"]), store.Int(m["job_id"]), store.String(m["location"]))
			if err != nil {
				var problem *APIError
				if errors.As(err, &problem) && problem.Status < 500 || errors.Is(err, sql.ErrNoRows) {
					return releaseDrift()
				}
				return err
			}
			if subtle.ConstantTimeCompare([]byte(store.String(m["preview_token"])), []byte(s.imageReleaseToken(q.User.ID(), fresh))) != 1 {
				return releaseDrift()
			}
		}
		id, e = store.Insert(q.Context(), tx, "deployments", store.Row{"release_target_key": targetKey, "release_baseline_id": nullable(targetBaseline), "release_phase": "planned", "approval_requested_at": requestedAt.UTC().Format(time.RFC3339), "project_id": svc["project_id"], "service_id": svc["id"], "namespace_id": ns["id"], "app_id": svc["app_id"], "job_id": nullable(jobID), "app_name": artifact["app_name"], "target_name": svc["name"], "target_type": "kubernetes", "environment": releaseTier, "revision_id": revision, "kind": kind, "image": image, "digest": digest, "registry_version": registryVersion, "registry_id": nullable(artifact["registry_id"]), "source_registry_id": nullable(artifact["source_registry_id"]), "source_registry_version": artifact["source_registry_version"], "source_image": artifact["source_image"], "idempotency_key": key, "request_hash": hash, "policy_snapshot": store.JSON(policy), "status": status, "created_by": q.User.ID(), "operator": q.User.User["username"], "remark": store.String(m["remark"]), "created_at": requestedAt.UTC().Format(time.RFC3339)})
		if e != nil {
			return e
		}
		if e = pinDeploymentCluster(q.Context(), tx, id, cluster); e != nil {
			return e
		}
		if objects != nil {
			objects, e = s.sealArtifactObjects(objects)
			if e != nil {
				return e
			}
			_, e = tx.ExecContext(q.Context(), "INSERT INTO deployment_manifests(deployment_id,service_id,inputs,objects,checksum,created_at) VALUES($1,$2,$3,$4,$5,CURRENT_TIMESTAMP)", id, svc["id"], store.JSON(inputs), store.JSON(objects), releaseChecksum(objects, inputs))
		}
		if e == nil && batchItem != nil {
			_, e = tx.ExecContext(q.Context(), "UPDATE config_release_items SET status='deploying',deployment_id=$1,started_at=CURRENT_TIMESTAMP WHERE id=$2", id, batchItem["id"])
		}
		if e != nil {
			return e
		}
		fields := store.Row{"object_name": svc["name"], "scope_type": "namespace", "scope_id": ns["id"], "scope_name": ns["name"], "build_id": jobID, "deployment_id": id}
		return insertAudit(q.Context(), tx, q.User, "deployment.submit", store.String(id), q.ClientIP(), auditContext(fields))
	})
	if e != nil {
		return nil, e
	}
	return s.DB.One(q.Context(), "SELECT * FROM deployments WHERE id=$1", id)
}
func (s *Server) releaseSubmitterAuthorized(ctx context.Context, d store.Row) error {
	user, err := s.get(ctx, "users", store.Int(d["created_by"]))
	if err != nil || !store.Bool(user["enabled"]) || store.Bool(user["must_change_password"]) {
		return fmt.Errorf("发布账号已失效")
	}
	p, err := access.Load(ctx, s.DB, user)
	if err != nil {
		return err
	}
	nid := store.Int(d["namespace_id"])
	if !p.ForApp(nid, store.Int(d["app_id"]), store.Int(d["project_id"]), deploymentPermission(d["kind"]), d["environment"]) ||
		(d["kind"] == "adopt" && (!p.InTier("namespace", nid, "service.create", d["environment"]) || !p.In("project", store.Int(d["project_id"]), "app.view"))) {
		return fmt.Errorf("发布账号权限已变化")
	}
	return nil
}

func (s *Server) validApprovals(ctx context.Context, d, ns store.Row) (bool, error) {
	return s.validApprovalsWith(ctx, s.DB.Reader(ctx), d, ns)
}

// releaseRequestedAt is when a release was submitted; the namespace's 工作时间 are judged at that moment, so a release
// submitted outside them is not sent back for approval when it runs later, and one submitted inside them keeps needing
// approval when it is asked for again after the work hours.
func releaseRequestedAt(d store.Row) time.Time {
	for _, key := range []string{"created_at", "approval_requested_at"} {
		if at, err := time.Parse(time.RFC3339, store.String(d[key])); err == nil {
			return at
		}
	}
	return time.Now()
}
func (s *Server) validApprovalsWith(ctx context.Context, db store.Queryer, d, ns store.Row) (bool, error) {
	if store.Int(ns["id"]) == 0 || store.Int(ns["id"]) != store.Int(d["namespace_id"]) {
		return false, fmt.Errorf("审批复核缺少发布命名空间")
	}
	policy := delivery.Policy(store.Object(ns["policy_json"]))
	snapshot := store.Object(d["policy_snapshot"])
	tier := store.String(ns["tier"])
	if tier != "prod" && store.Int(ns["environment_id"]) > 0 {
		env, err := store.One(ctx, db, "SELECT tier FROM environments WHERE id=$1 AND deleted_at IS NULL", ns["environment_id"])
		if err != nil {
			return false, err
		}
		if env["tier"] == "prod" {
			tier = "prod"
		}
	}
	at := releaseRequestedAt(d)
	required := delivery.RequiredApprovalsAt(policy, tier, at)
	if n := delivery.RequiredApprovalsAt(snapshot, store.String(d["environment"]), at); n > required {
		required = n
	}
	if required == 0 {
		return true, nil
	}
	rows, e := store.Query(ctx, db, "SELECT u.* FROM approvals a JOIN users u ON u.id=a.approver_id WHERE a.deployment_id=$1 AND a.decision='approved' AND u.enabled=TRUE AND u.must_change_password=FALSE AND u.deleted_at IS NULL", d["id"])
	if e != nil {
		return false, e
	}
	count := int64(0)
	for _, u := range rows {
		if store.Int(u["id"]) == store.Int(d["created_by"]) {
			continue
		}
		p, e := access.LoadFrom(ctx, db, u)
		if e != nil {
			return false, e
		}
		if !p.ForApp(store.Int(ns["id"]), store.Int(d["app_id"]), store.Int(d["project_id"]), "deploy.approve", d["environment"]) {
			continue
		}
		if (store.Bool(policy["require_admin_approval"]) || store.Bool(snapshot["require_admin_approval"])) && !p.Can("platform.admin") {
			continue
		}
		count++
	}
	return count >= required, nil
}
func (s *Server) configReleaseWorker(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.advanceConfigReleases(ctx)
		}
	}
}
func (s *Server) deploymentWorker(ctx context.Context) {
	const maxConcurrentDeployments = 6
	sem := make(chan struct{}, maxConcurrentDeployments)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	lastPrune := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if time.Since(lastPrune) >= 10*time.Minute {
				lastPrune = time.Now()
				if _, err := s.DB.Exec(ctx, "DELETE FROM sessions WHERE expires_at<=CURRENT_TIMESTAMP"); err != nil && ctx.Err() == nil {
					slog.Error("清理过期会话失败", "error", err)
				}
			}
			s.expirePendingApprovals(ctx)
			s.reclaimExpiredReleaseLeases(ctx)
			if !s.current().General.DeployEnabled {
				if _, err := s.DB.Exec(ctx, "UPDATE deployments d SET status=CASE WHEN "+releaseNeedsReconciliation+" THEN 'unknown' ELSE 'cancelled' END,"+
					"error=CASE WHEN "+releaseNeedsReconciliation+" THEN '发布已关闭，待恢复' ELSE '发布已关闭' END,"+
					"finished_at=CURRENT_TIMESTAMP,lease_owner=NULL,lease_until=NULL WHERE status='queued'"); err != nil && ctx.Err() == nil {
					slog.Error("关闭排队发布任务失败", "error", err)
				}
				continue
			}
			queued, qErr := s.DB.Query(ctx, "SELECT 1 FROM deployments WHERE status='queued' LIMIT 1")
			if qErr != nil {
				if ctx.Err() == nil {
					slog.Error("检查排队发布任务失败", "error", qErr)
				}
				continue
			}
			if len(queued) == 0 {
				continue
			}
			for len(sem) < cap(sem) {
				var d store.Row
				e := s.DB.Tx(ctx, func(tx *sql.Tx) error {
					if _, e := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", advisoryLockKey("deploy:claim")); e != nil {
						return e
					}
					rows, e := store.Query(ctx, tx, releaseCandidates)
					if e != nil || len(rows) == 0 {
						return e
					}
					d = rows[0]
					token := store.Int(d["fencing_token"]) + 1
					d["fencing_token"] = token
					_, e = tx.ExecContext(ctx, "UPDATE deployments SET status='applying',lease_owner=$2,lease_until=CURRENT_TIMESTAMP + INTERVAL '90 seconds',fencing_token=$3,started_at=CURRENT_TIMESTAMP WHERE id=$1", d["id"], s.WorkerID, token)
					return e
				})
				if e != nil {
					if ctx.Err() == nil {
						slog.Error("领取发布任务失败", "error", e)
					}
					break
				}
				if d == nil {
					break
				}
				sem <- struct{}{}
				s.workerWG.Add(1)
				go func(dep store.Row) {
					defer s.workerWG.Done()
					defer func() { <-sem }()
					s.executeDeployment(ctx, dep)
				}(d)
			}
		}
	}
}
func (s *Server) executeDeployment(parent context.Context, d store.Row) {
	ctx, cancel := context.WithTimeout(parent, time.Hour)
	id, token := store.Int(d["id"]), store.Int(d["fencing_token"])
	s.mu.Lock()
	if s.cancelDeploy == nil {
		s.cancelDeploy = map[int64]context.CancelFunc{}
	}
	s.cancelDeploy[id] = cancel
	s.mu.Unlock()
	path := filepath.Join(s.Config.DataDir, "deployments")
	_ = os.MkdirAll(path, 0700)
	log, logErr := os.OpenFile(filepath.Join(path, fmt.Sprint(id)+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if logErr != nil {
		slog.Warn("无法打开发布日志文件", "deployment_id", id, "error", logErr)
	}
	if log != nil {
		defer log.Close()
	}
	note := func(t string) {
		if log != nil {
			log.WriteString(now() + " " + t + "\n")
		}
	}
	done := make(chan struct{})
	hbDone := make(chan struct{})
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.cancelDeploy, id)
		s.mu.Unlock()
		close(done)
		<-hbDone
	}()
	go func() {
		defer close(hbDone)
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		renewed := time.Now()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				hbCtx, hbCancel := context.WithTimeout(ctx, 4*time.Second)
				r, e := s.DB.Exec(hbCtx, "UPDATE deployments SET lease_until=CURRENT_TIMESTAMP + INTERVAL '90 seconds' WHERE "+releaseLeasePredicate, id, s.WorkerID, token)
				hbCancel()
				if e != nil {
					// A database hiccup does not end a healthy release: the 90-second lease outlasts a few failed
					// renewals, so give up only once the lease is close to running out.
					if ctx.Err() == nil {
						slog.Warn("续期发布租约失败，稍后重试", "deployment_id", id, "error", e)
					}
					if time.Since(renewed) >= 60*time.Second {
						slog.Error("发布租约持续无法续期，停止执行", "deployment_id", id)
						cancel()
						return
					}
					continue
				}
				if n, _ := r.RowsAffected(); n == 0 {
					cancel()
					return
				}
				renewed = time.Now()
			}
		}
	}()
	journal, err := s.releaseJournal(ctx, id, token)
	finish := func(status, message string) {
		if (d["release_phase"] == "recovering" || journal != nil && journal.progress()) && (status == "failed" || status == "cancelled" || status == "pending_approval") {
			// Objects were already written: the cluster is half way, so the release is reconciled first
			// instead of being failed, cancelled or sent back for approval as if nothing had happened.
			if status == "pending_approval" {
				message = "审批策略或审批人权限已变化，且已有对象下发：请先核对集群状态再重新提交"
			}
			status = "unknown"
		}
		note(message)
		finCtx, finCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer finCancel()
		// Returning to approval restarts the 24-hour approval clock.
		if _, err := s.DB.Exec(finCtx, "UPDATE deployments SET status=$4,error=$5,finished_at=CASE WHEN $4='pending_approval' THEN NULL ELSE CURRENT_TIMESTAMP END,approval_requested_at=CASE WHEN $4='pending_approval' THEN CURRENT_TIMESTAMP ELSE approval_requested_at END,lease_owner=NULL,lease_until=NULL WHERE "+releaseLeasePredicate, id, s.WorkerID, token, status, message); err != nil {
			slog.Error("保存发布终态失败", "deployment_id", id, "status", status, "error", err)
		}
	}
	if err != nil {
		finish("unknown", "无法读取发布回执")
		return
	}
	leaseGuard := func() error {
		r, e := s.DB.One(ctx, "SELECT id FROM deployments WHERE "+releaseLeasePredicate, id, s.WorkerID, token)
		if e != nil || r == nil {
			return fmt.Errorf("发布租约已失效")
		}
		return nil
	}
	guard := func() error {
		if err := leaseGuard(); err != nil {
			return err
		}
		ns, e := s.get(ctx, "namespaces", store.Int(d["namespace_id"]))
		if e != nil {
			return e
		}
		return delivery.PolicyBlock(delivery.Policy(store.Object(ns["policy_json"])), time.Now())
	}
	mutate := func(first bool, apply func() error) error {
		if first {
			s.settingsMu.Lock()
			enabled := s.current().General.DeployEnabled
			s.settingsMu.Unlock()
			if !enabled {
				return errDeployDisabled
			}
		}
		if err := guard(); err != nil {
			return err
		}
		return apply()
	}
	ns, e := s.get(ctx, "namespaces", store.Int(d["namespace_id"]))
	if e != nil {
		finish("failed", e.Error())
		return
	}
	if ok, e := s.validApprovals(ctx, d, ns); e != nil || !ok {
		finish("pending_approval", "审批策略或审批人权限已变化，需要重新审批")
		return
	}
	if err := s.releaseSubmitterAuthorized(ctx, d); err != nil {
		finish("failed", err.Error())
		return
	}
	if allowed := store.Strings(delivery.Policy(store.Object(ns["policy_json"]))["allowed_registry_orgs"]); len(allowed) > 0 && d["kind"] != "restart" {
		img := strings.TrimSpace(store.String(d["image"]))
		if _, rest, ok := strings.Cut(img, "/"); ok {
			org, _, _ := strings.Cut(rest, "/")
			org, _, _ = strings.Cut(org, ":")
			org, _, _ = strings.Cut(org, "@")
			if org != "" && !slices.Contains(allowed, org) {
				finish("failed", "命名空间策略已更新，当前镜像组织不在允许范围内")
				return
			}
		}
	}
	actual, e := s.artifactDigest(ctx, store.String(d["image"]), d["registry_id"], d["registry_version"])
	if e != nil {
		finish("failed", "无法验证镜像摘要："+e.Error())
		return
	}
	if actual != store.String(d["digest"]) {
		finish("failed", versionMovedMessage(store.String(d["image"]), store.String(d["digest"])))
		return
	}
	k, e := s.deploymentKube(ctx, ns, id)
	if e != nil {
		finish("failed", e.Error())
		return
	}
	frozen, inputs, e := s.readReleaseManifest(ctx, id)
	hasManifest := e == nil
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		finish("failed", e.Error())
		return
	}
	if d["release_target_key"] != "" {
		active, err := s.appliedDeploymentForTarget(ctx, s.DB.Reader(ctx), store.Row{"id": d["service_id"]}, ns, store.String(d["release_target_key"]))
		if err != nil || active != store.Int(d["release_baseline_id"]) {
			finish("failed", "服务生效版本已变化，请重新预览")
			return
		}
		if !hasManifest {
			finish("failed", "发布缺少固定清单")
			return
		}
	}
	objects := []store.Row{}
	if hasManifest {
		for _, v := range frozen {
			obj, err := s.materialize(ctx, v)
			if err != nil {
				finish("failed", err.Error())
				return
			}
			objects = append(objects, obj)
		}
	} else {
		rev, e := s.DB.One(ctx, "SELECT spec_json FROM service_revisions WHERE id=$1", d["revision_id"])
		if e != nil {
			finish("failed", e.Error())
			return
		}
		spec := store.Object(rev["spec_json"])
		if spec["mode"] != "image_only" {
			finish("failed", "托管发布缺少固定清单")
			return
		}
		objects = []store.Row{imageOnlyObject(store.Row{"id": d["service_id"]}, ns, store.Object(spec["target"]), store.String(d["image"]))}
	}
	orderReleaseObjects(objects)
	obsolete := rowsFromArray(store.Array(inputs["removals"]))
	var observation releaseObservation
	if (d["kind"] == "deploy" || d["kind"] == "config") && !journal.progress() {
		var inspectErr error
		observation, inspectErr = s.observeImageRelease(ctx, k, objects, store.String(d["image"]), len(obsolete) > 0)
		if inspectErr != nil {
			note("未能确认集群无需更新，继续检查固定发布清单")
		}
	}
	unchanged := observation.effect == releaseEffectNoChange
	deploymentPath := ""
	adopt := d["kind"] == "adopt"
	pins := store.Row{}
	if adopt {
		if !hasManifest {
			finish("failed", "接管缺少固定清单")
			return
		}
		pins = store.Object(inputs["takeover_pins"])
		current, err := s.service(ctx, store.Int(d["service_id"]))
		if err != nil || store.Int(current["current_revision_id"]) != store.Int(inputs["base_revision"]) {
			finish("failed", "服务修订已变化，请重新分析")
			return
		}
	}
	var workload store.Row
	for _, obj := range objects {
		if delivery.IsWorkload(obj["kind"]) {
			workload = obj
			deploymentPath, _ = delivery.ObjectPath(obj)
			if !unchanged && !adopt && (!store.Bool(obj["x-swr-image-only"]) || d["kind"] == "restart") {
				setWorkloadReleaseID(obj, fmt.Sprint(id))
			}
		}
	}
	if workload == nil || deploymentPath == "" {
		finish("failed", "发布计划缺少工作负载")
		return
	}
	completed := map[string]string{}
	pending := []store.Row{}
	for _, obj := range objects {
		if unchanged {
			break
		}
		uid, found, err := journal.reconcileApply(ctx, k, obj, adopt)
		if err != nil {
			finish("unknown", err.Error())
			return
		}
		if found {
			completed[objectKey(obj)] = uid
			continue
		}
		pending = append(pending, obj)
	}
	if adopt {
		if err := s.checkTakeoverPins(ctx, k, ns, objects, pins, store.String(d["image"]), completed); err != nil {
			finish("failed", err.Error())
			return
		}
	}
	if e = guard(); e != nil {
		finish("failed", e.Error())
		return
	}
	deps, diagnostics, err := s.validateReleaseObjects(ctx, k, pending, objects, adopt)
	for _, dep := range deps {
		if dep["status"] != "available" {
			note(fmt.Sprintf("外部依赖 %s/%s %s", dep["kind"], dep["name"], dep["status"]))
		}
	}
	for _, diagnostic := range diagnostics {
		note(fmt.Sprintf("集群预检 %s %s %s", diagnostic["object"], diagnostic["code"], store.String(diagnostic["field"])))
	}
	if err != nil {
		finish("failed", err.Error())
		return
	}
	if managed := !adopt && hasManifest && !store.Bool(workload["x-swr-image-only"]); managed {
		base := store.Int(d["release_baseline_id"])
		if d["release_target_key"] == "" {
			base = store.Int(inputs["removal_baseline"])
		}
		currentPlan, err := releaseRemovalPlan(ctx, s.DB.Reader(ctx), d["service_id"], base, rowsFromArray(store.Array(inputs["retired_targets"])), objects)
		if err != nil || store.Digest(currentPlan) != store.Digest(obsolete) {
			finish("failed", "待删除对象与已提交的清单发生变化，请重新预览")
			return
		}
	}
	preflight := withKubeListCache(ctx)
	for _, obj := range obsolete {
		if e = guard(); e == nil {
			e = s.deletePlanObject(preflight, k, obj, objects, obsolete, true)
		}
		if e != nil {
			finish("failed", objectKey(obj)+" 删除预检失败："+e.Error())
			return
		}
	}
	if adopt {
		if err := s.checkTakeoverPins(ctx, k, ns, objects, pins, store.String(d["image"]), completed); err != nil {
			finish("failed", err.Error())
			return
		}
		app, err := s.get(ctx, "apps", store.Int(d["app_id"]))
		if err != nil || store.Int(app["project_id"]) != store.Int(d["project_id"]) {
			finish("failed", "接管应用的归属已变化")
			return
		}
		cfg, err := s.connectionAt(ctx, d["registry_id"], d["registry_version"], registryPull)
		if err != nil {
			finish("failed", "接管仓库版本已失效")
			return
		}
		if store.Int(d["registry_id"]) > 0 {
			repo, _, parseErr := imageReference(cfg.Registry.Server, store.String(d["image"]))
			if parseErr != nil {
				finish("failed", parseErr.Error())
				return
			}
			org, _, _ := strings.Cut(repo, "/")
			data := store.Clone(store.Object(app["data"]))
			data["organization"] = org
			app = store.Clone(app)
			app["data"] = data
		}
		actual, err := s.verifyTakeoverImage(ctx, store.String(d["image"]), store.String(store.Object(pins["_takeover"])["running_digest"]), cfg, app)
		if err != nil || actual != d["digest"] {
			finish("failed", "接管镜像摘要已改变或无法验证")
			return
		}
	}
	latest, err := s.get(ctx, "namespaces", store.Int(d["namespace_id"]))
	if err != nil {
		finish("failed", "发布命名空间已失效")
		return
	}
	if err := s.releaseSubmitterAuthorized(ctx, d); err != nil {
		finish("failed", err.Error())
		return
	}
	if ok, err := s.validApprovals(ctx, d, latest); err != nil || !ok {
		finish("pending_approval", "审批策略或审批人权限已变化，需要重新审批")
		return
	}
	if !s.current().General.DeployEnabled {
		finish("cancelled", "发布已关闭，任务尚未下发")
		return
	}
	if unchanged {
		note("镜像与发布对象已符合计划，核对现有工作负载")
	} else {
		note("所有对象预检通过，开始下发")
	}
	receipts := map[string]string{}
	wrote := journal.progress()
	uid := ""
	remove := func(obj store.Row, finalizing bool) error {
		run := mutate
		if finalizing {
			// The workload is already healthy: deleting retired objects finishes an approved release, so a
			// deploy window that closed meanwhile must not turn it into a result awaiting reconciliation.
			run = func(_ bool, apply func() error) error {
				if err := leaseGuard(); err != nil {
					return err
				}
				return apply()
			}
		}
		return run(!wrote, func() error {
			done, err := journal.reconcileDelete(ctx, k, obj)
			if err != nil {
				return err
			}
			uid := store.String(store.Object(obj["metadata"])["uid"])
			if done {
				if journal.step(obj, "delete")["state"] != "deleted" {
					return journal.write(obj, "delete", "deleted", uid)
				}
				return nil
			}
			if err = journal.write(obj, "delete", "writing", uid); err != nil {
				return err
			}
			if err = s.deletePlanObject(ctx, k, obj, objects, obsolete, false); err != nil {
				return err
			}
			accepted, err := journal.waitForDeletion(k, obj, uid)
			if err != nil {
				return err
			}
			wrote = true
			if accepted {
				note("已提交删除 " + objectKey(obj) + "，集群仍在执行清理（finalizer）")
			} else {
				note("已删除 " + objectKey(obj))
			}
			return journal.write(obj, "delete", "deleted", uid)
		})
	}
	// Release fixed replica ownership before applying the new Deployment.
	for _, obj := range obsolete {
		if obj["kind"] == "HorizontalPodAutoscaler" && store.Object(workload["spec"])["replicas"] != nil {
			if e = remove(obj, false); e != nil {
				finish("failed", objectKey(obj)+" 缩放控制权切换未完成："+e.Error())
				return
			}
		}
	}
	for _, obj := range objects {
		key := objectKey(obj)
		actualUID := completed[key]
		if unchanged {
			actualUID = observation.objects[key].uid
		} else if actualUID == "" {
			e = mutate(!wrote, func() error {
				prev, err := journal.current(ctx, k, obj)
				if err != nil {
					return err
				}
				previousUID := store.String(store.Object(prev["metadata"])["uid"])
				if err = journal.write(obj, "apply", "writing", previousUID); err != nil {
					return err
				}
				live, err := k.Apply(ctx, obj, false, adopt)
				if err != nil {
					var reject *delivery.KubeError
					if !wrote && errors.As(err, &reject) && reject.Status >= 400 && reject.Status < 500 && reject.Status != 408 && reject.Status != 429 {
						if saveErr := journal.write(obj, "apply", "rejected", previousUID); saveErr != nil {
							return saveErr
						}
					}
					return err
				}
				actualUID = store.String(store.Object(live["metadata"])["uid"])
				if actualUID == "" {
					return fmt.Errorf("目标未返回对象 UID")
				}
				return journal.write(obj, "apply", "applied", actualUID)
			})
			if e != nil {
				if errors.Is(e, errDeployDisabled) {
					finish("cancelled", e.Error())
				} else {
					finish("failed", key+" 下发未完成："+e.Error())
				}
				return
			}
		} else if e = journal.write(obj, "apply", "applied", actualUID); e != nil {
			finish("unknown", "无法保存集群对账回执")
			return
		}
		wrote = wrote || !unchanged
		receipts[key] = actualUID
		if delivery.IsWorkload(obj["kind"]) {
			uid = actualUID
		}
		note("对象已核对 " + key)
	}
	result, err := s.DB.Exec(ctx, "UPDATE deployments SET status='verifying',release_phase='rollout' WHERE "+releaseLeasePredicate, id, s.WorkerID, token)
	if err != nil {
		finish("unknown", "无法保存发布校验状态")
		return
	}
	if affected, err := result.RowsAffected(); err != nil || affected == 0 {
		return
	}
	// The timeout approved with the release applies, clamped to the release context.
	policy := store.Object(d["policy_snapshot"])
	if len(policy) == 0 {
		policy = store.Object(ns["policy_json"])
	}
	deadline := time.Now().Add(time.Duration(delivery.RolloutTimeout(policy)) * time.Second)
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	lastDiag := ""
	lastDiagAt := time.Time{}
	lastStatus, lastErr := "", ""
	missing := 0
	for time.Now().Before(deadline) {
		// Post-write rollout polling checks lease/cancel only (not deploy window), so a closing window cannot abort an active healthy rollout.
		if e = leaseGuard(); e != nil {
			finish("unknown", e.Error())
			return
		}
		live, e := k.Do(ctx, "GET", deploymentPath, nil)
		var readErr *delivery.KubeError
		if errors.As(e, &readErr) {
			switch {
			case readErr.Status == http.StatusUnauthorized || readErr.Status == http.StatusForbidden:
				finish("unknown", "无法读取工作负载状态：集群凭据已失效或缺少读取权限，请核对集群状态")
				return
			case readErr.Status == http.StatusNotFound:
				if missing++; missing >= 3 {
					finish("unknown", "工作负载在滚动期间被删除，请核对集群状态")
					return
				}
			}
		}
		if e != nil && e.Error() != lastErr {
			lastErr = e.Error()
			note("读取工作负载状态失败，继续重试：" + lastErr)
		}
		if e == nil {
			missing = 0
			if summary := delivery.RolloutSummary(live); summary != lastStatus {
				lastStatus = summary
				note("滚动进度：" + summary)
			}
			if unchanged && observedObjectState(live, workload) != observation.objects[objectKey(workload)].state {
				finish("failed", objectKey(workload)+" 在发布核对期间发生变化，请重新预览")
				return
			}
			meta, spec := store.Object(live["metadata"]), store.Object(live["spec"])
			ann := store.Object(store.Object(store.Object(spec["template"])["metadata"])["annotations"])
			if uid != "" && store.String(meta["uid"]) != "" && store.String(meta["uid"]) != uid {
				finish("unknown", "工作负载在滚动期间被重建或替换，请核对集群状态")
				return
			}
			ready := unchanged || store.String(ann["swr-builder/deployment-id"]) == fmt.Sprint(id)
			if !unchanged && !adopt && !store.Bool(workload["x-swr-image-only"]) && store.String(ann["swr-builder/deployment-id"]) != "" && store.String(ann["swr-builder/deployment-id"]) != fmt.Sprint(id) {
				finish("unknown", "工作负载已被更新的发布覆盖，请核对集群状态")
				return
			}
			if adopt {
				ready = false
				pin := store.Object(pins["_takeover"])
				pods, err := workloadPods(ctx, k, store.String(ns["name"]), live)
				if err == nil {
					image, digest, err := liveContainerDigest(live, pods, store.String(pin["container"]))
					ready = err == nil && image == d["image"] && digest == pin["running_digest"]
				}
			} else if !unchanged && store.Bool(workload["x-swr-image-only"]) && d["kind"] != "restart" {
				containers := store.Array(podSpec(workload)["containers"])
				if len(containers) == 0 {
					finish("failed", "发布工作负载缺少目标容器定义")
					return
				}
				name := store.String(store.Object(containers[0])["name"])
				ready = targetContainer(live, name)["image"] == d["image"]
			}
			if uid != "" && store.String(meta["uid"]) == uid && ready && !unchanged && !adopt {
				if reason := delivery.RolloutFailure(live); reason != "" {
					if diag := s.rolloutDiagnosticSummary(ctx, k, store.String(ns["name"]), live); diag != "" {
						reason += "；" + diag
					}
					finish("failed", "工作负载发布失败："+reason)
					return
				}
			}
			if uid != "" && store.String(meta["uid"]) == uid && ready && delivery.RolloutReady(live) {
				if unchanged {
					if err := observation.recheck(ctx, k, objects, live); err != nil {
						finish("failed", err.Error())
						return
					}
				}
				for _, obj := range obsolete {
					if e = remove(obj, true); e != nil {
						finish("unknown", objectKey(obj)+" 清理未完成："+e.Error())
						return
					}
				}
				e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
					res, e := tx.ExecContext(ctx, "UPDATE deployments SET status='success',release_phase='complete',finished_at=CURRENT_TIMESTAMP,error='',lease_owner=NULL,lease_until=NULL WHERE "+releaseLeasePredicate, id, s.WorkerID, token)
					if e != nil {
						return e
					}
					n, _ := res.RowsAffected()
					if n == 0 {
						return fmt.Errorf("租约失效")
					}
					for k, v := range receipts {
						if _, err := tx.ExecContext(ctx, "INSERT INTO deployment_object_receipts(deployment_id,object_key,uid) VALUES($1,$2,$3)", id, k, v); err != nil {
							return err
						}
						if unchanged {
							if _, err := tx.ExecContext(ctx, "INSERT INTO deployment_execution_steps(deployment_id,object_key,action,state,uid,updated_at) VALUES($1,$2,'observe','unchanged',$3,CURRENT_TIMESTAMP)", id, k, v); err != nil {
								return err
							}
						}
					}
					fields := store.Row{"deployed_revision_id": d["revision_id"], "active_deployment_id": id, "updated_at": now()}
					if adopt {
						current, err := store.One(ctx, tx, "SELECT current_revision_id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", d["service_id"])
						if err != nil || store.Int(current["current_revision_id"]) != store.Int(inputs["base_revision"]) {
							return conflict("服务修订已变化")
						}
						// The staged plan must still be the one this adopt was submitted with.
						stage, err := store.One(ctx, tx, "SELECT candidate_revision,plan_hash FROM service_takeovers WHERE service_id=$1 FOR UPDATE", d["service_id"])
						if err != nil || store.Int(stage["candidate_revision"]) != store.Int(d["revision_id"]) || store.String(stage["plan_hash"]) != store.String(inputs["takeover_hash"]) {
							return conflict("接管计划已被重新生成，请核对后重新提交")
						}
						fields["current_revision_id"] = d["revision_id"]
						if store.Int(ns["environment_id"]) > 0 {
							fields["environment_bound"] = true
						}
						if err := s.reserveTarget(ctx, tx, store.Int(d["service_id"]), store.Int(ns["id"]), store.String(workload["kind"]), store.String(meta["name"]), store.String(store.Object(pins["_takeover"])["container"]), uid, "managed"); err != nil {
							return err
						}
					}
					if key := store.String(d["release_target_key"]); key != "" {
						if err := advanceReleaseTarget(ctx, tx, d["service_id"], key, id); err != nil {
							return err
						}
					}
					// The renamed workload's earlier targets were removed with this release.
					for _, r := range rowsFromArray(store.Array(inputs["retired_targets"])) {
						if _, err := tx.ExecContext(ctx, "DELETE FROM deployment_active_targets WHERE service_id=$1 AND target_key=$2 AND deployment_id=$3", d["service_id"], r["target_key"], r["baseline"]); err != nil {
							return err
						}
					}
					return store.Update(ctx, tx, "services", store.Int(d["service_id"]), fields)
				})
				if e != nil {
					finish("unknown", "发布结果未能保存，请核对集群")
					return
				}
				note("工作负载已就绪")
				return
			}
			if !adopt && time.Since(lastDiagAt) >= 12*time.Second {
				lastDiagAt = time.Now()
				if diag := s.rolloutDiagnosticSummary(ctx, k, store.String(ns["name"]), live); diag != "" && diag != lastDiag {
					lastDiag = diag
					note("滚动诊断：" + diag)
				}
			}
		}
		select {
		case <-ctx.Done():
			finish("unknown", "发布被中断，请核对集群实际状态")
			return
		case <-ticker.C:
		}
	}
	timeoutMsg := "等待工作负载就绪超时，请检查 Pod、事件与健康检查"
	if lastStatus != "" {
		timeoutMsg += "（最近状态：" + lastStatus + "）"
	}
	if lastDiag != "" {
		timeoutMsg += "（最近诊断：" + lastDiag + "）"
	}
	finish("failed", timeoutMsg)
}

func advisoryLockKey(parts ...string) int64 {
	h := fnv.New64a()
	for i, part := range parts {
		if i > 0 {
			_, _ = h.Write([]byte{0})
		}
		_, _ = h.Write([]byte(part))
	}
	return int64(h.Sum64())
}

// clipRunes shortens kubelet and scheduler messages without splitting a multi-byte character.
func clipRunes(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}

func (s *Server) rolloutDiagnosticSummary(ctx context.Context, k *delivery.KubeClient, nsName string, live store.Row) string {
	pods, err := workloadPods(ctx, k, nsName, live)
	if err != nil || len(pods) == 0 {
		return ""
	}
	var findings []string
	seen := map[string]bool{}
	add := func(msg string) {
		msg = strings.TrimSpace(msg)
		if msg == "" || seen[msg] || len(findings) >= 4 {
			return
		}
		seen[msg] = true
		findings = append(findings, msg)
	}
	for _, raw := range pods {
		pod := store.Object(raw)
		podName := store.String(store.Object(pod["metadata"])["name"])
		st := store.Object(pod["status"])
		for _, csRaw := range append(store.Array(st["initContainerStatuses"]), store.Array(st["containerStatuses"])...) {
			cs := store.Object(csRaw)
			cname := store.String(cs["name"])
			state := store.Object(cs["state"])
			if w := store.Object(state["waiting"]); len(w) > 0 {
				reason := store.String(w["reason"])
				if reason != "" && reason != "ContainerCreating" && reason != "PodInitializing" {
					msg := clipRunes(store.String(w["message"]), 160)
					if msg != "" {
						add(fmt.Sprintf("%s/%s: %s (%s)", podName, cname, reason, msg))
					} else {
						add(fmt.Sprintf("%s/%s: %s", podName, cname, reason))
					}
				}
			}
			if t := store.Object(state["terminated"]); len(t) > 0 && store.Int(t["exitCode"]) != 0 {
				add(fmt.Sprintf("%s/%s: Terminated(%s, exit=%d)", podName, cname, store.String(t["reason"]), store.Int(t["exitCode"])))
			}
		}
		for _, condRaw := range store.Array(st["conditions"]) {
			cond := store.Object(condRaw)
			if cond["type"] == "PodScheduled" && cond["status"] == "False" {
				msg := clipRunes(store.String(cond["message"]), 160)
				add(fmt.Sprintf("%s: %s (%s)", podName, store.String(cond["reason"]), msg))
			}
		}
	}
	return strings.Join(findings, "; ")
}

var _ = url.PathEscape

// expirePendingApprovals ends approvals left unhandled for 24 hours since they were last requested, so a forgotten
// approval does not lock a service forever. A release that already wrote objects is reconciled (unknown) rather
// than cancelled. Each expiry is written to the release log and audited.
func (s *Server) expirePendingApprovals(ctx context.Context) {
	rows, err := s.DB.Query(ctx, "UPDATE deployments d SET status=CASE WHEN "+releaseNeedsReconciliation+" THEN 'unknown' ELSE 'cancelled' END,"+
		"error=CASE WHEN "+releaseNeedsReconciliation+" THEN '审批超过 24 小时未处理，且已有对象下发，请核对集群状态' ELSE '审批超过 24 小时未处理，已自动取消' END,"+
		"finished_at=CURRENT_TIMESTAMP WHERE status='pending_approval' AND COALESCE(approval_requested_at,created_at)<=CURRENT_TIMESTAMP - INTERVAL '24 hours' RETURNING id,status,error")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("清理超时待审批发布失败", "error", err)
		}
		return
	}
	if len(rows) > 0 {
		_ = os.MkdirAll(filepath.Join(s.Config.DataDir, "deployments"), 0700)
	}
	for _, r := range rows {
		id := store.Int(r["id"])
		logPath := filepath.Join(s.Config.DataDir, "deployments", fmt.Sprint(id)+".log")
		if f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); openErr == nil {
			_, _ = f.WriteString(now() + " " + store.String(r["error"]) + "\n")
			_ = f.Close()
		}
		s.writeAudit(ctx, nil, "deployment.expire", fmt.Sprint(id), "", store.Row{"deployment_id": id, "mode": store.String(r["status"])})
	}
}

// reclaimExpiredReleaseLeases handles releases whose executor stopped renewing its lease — the process restarted or
// lost the database. Each release is recovered automatically once: it is queued again as recovering, so the next
// executor reconciles the steps already written (and re-checks approvals) before it continues. A release whose
// recovery also loses its lease, or that belongs to a configuration batch or a recycled unit, waits for a person.
func (s *Server) reclaimExpiredReleaseLeases(ctx context.Context) {
	expired := "status IN ('applying','verifying') AND (lease_until IS NULL OR lease_until<=CURRENT_TIMESTAMP)"
	if s.current().General.DeployEnabled {
		rows, err := s.DB.Query(ctx, "UPDATE deployments d SET status='queued',release_phase='recovering',error='',finished_at=NULL,lease_owner=NULL,lease_until=NULL,lease_recoveries=lease_recoveries+1 WHERE "+expired+
			" AND lease_recoveries=0 AND NOT EXISTS (SELECT 1 FROM config_release_items i WHERE i.deployment_id=d.id)"+
			" AND EXISTS (SELECT 1 FROM services sv WHERE sv.id=d.service_id AND sv.deleted_at IS NULL) RETURNING id")
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("自动恢复过期发布失败", "error", err)
			}
		} else if len(rows) > 0 {
			_ = os.MkdirAll(filepath.Join(s.Config.DataDir, "deployments"), 0700)
			for _, r := range rows {
				logPath := filepath.Join(s.Config.DataDir, "deployments", fmt.Sprint(store.Int(r["id"]))+".log")
				if f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); openErr == nil {
					_, _ = f.WriteString(now() + " 执行租约过期（进程重启或与数据库失联），已重新排队，先核对已下发的对象再继续\n")
					_ = f.Close()
				}
				slog.Info("过期发布已自动重新排队", "deployment_id", r["id"])
			}
		}
	}
	if _, err := s.DB.Exec(ctx, "UPDATE deployments SET status='unknown',error='发布租约过期，请核对集群实际状态',finished_at=CURRENT_TIMESTAMP,lease_owner=NULL,lease_until=NULL WHERE "+expired); err != nil && ctx.Err() == nil {
		slog.Error("回收过期发布租约失败", "error", err)
	}
}
