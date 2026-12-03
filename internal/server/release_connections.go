package server

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const targetRegistryQuery = `SELECT e.target_id,v.number AS target_version,e.target_organization,r.scope_type,r.scope_id,r.name,p.enabled,p.tiers,p.status
	FROM environment_selections e JOIN resources r ON r.id=e.target_id AND r.type='swr' AND r.deleted_at IS NULL
	JOIN resource_versions v ON v.id=r.current_version_id
	LEFT JOIN registry_connections p ON p.resource_id=r.id WHERE e.environment_id=$1 AND e.requirement='swr'`

func (s *Server) releaseRegistry(ctx context.Context, ns store.Row) (store.Row, error) {
	eid := store.Int(ns["environment_id"])
	if eid == 0 {
		return nil, nil
	}
	if err := checkBoundCluster(ctx, s.DB.Reader(ctx), eid, ns["cluster_id"]); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, targetRegistryQuery, eid)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, conflict("请在当前环境的预制资源中绑定目标镜像仓库")
	}
	r := rows[0]
	if !resourceWithin(r, eid, store.Int(ns["id"])) || (r["enabled"] != nil && !store.Bool(r["enabled"])) || r["status"] == "draft" || !usableInTier(r["tiers"], store.String(ns["tier"])) {
		return nil, conflict("环境目标仓库已停用或与命名空间不匹配")
	}
	return r, nil
}
func checkBoundCluster(ctx context.Context, db store.Queryer, env, cluster any) error {
	r, err := store.Query(ctx, db, "SELECT 1 FROM environment_selections WHERE environment_id=$1 AND target_type='cluster' AND target_id=$2", env, cluster)
	if err != nil {
		return err
	}
	if len(r) == 0 {
		return conflict("请在当前环境的预制资源中绑定命名空间所属的集群")
	}
	return nil
}

// releaseImage 解析本次发布在目标环境仓库中的镜像位置（DESIGN §4.4）。
// 返回值即使出错也携带候选位置，供发布预检展示原因与可选位置。
func (s *Server) releaseImage(ctx context.Context, svc, ns, job store.Row, location string) (store.Row, error) {
	target, err := s.releaseRegistry(ctx, ns)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return job, nil
	} // Standalone namespaces retain their original build registry.
	out := store.Clone(job)
	out["source_registry_id"] = job["registry_id"]
	out["source_registry_version"] = job["registry_version"]
	out["source_image"] = job["image"]
	cfg, err := s.connectionAt(ctx, target["target_id"], target["target_version"], registryPull)
	if err != nil {
		return nil, err
	}
	buildHost, buildOrg, buildRepo, _ := parseContainerImage(store.String(job["image"]))
	if buildOrg == "" || buildRepo == "" {
		return nil, invalid("构建镜像缺少组织或仓库名")
	}
	digest := store.String(job["digest"])
	if !imageSHA256.MatchString(digest) {
		return nil, invalid("构建产物缺少有效镜像摘要")
	}
	appData := store.Row{}
	if appID := store.Int(svc["app_id"]); appID > 0 {
		if appRow, appErr := s.get(ctx, "apps", appID); appErr == nil {
			appData = store.Object(appRow["data"])
		}
	}
	host := registryHost(cfg.Registry.Server)
	reachable := strings.EqualFold(buildHost, host) || store.Int(job["registry_id"]) == store.Int(target["target_id"])
	candidates := releaseLocationCandidates(appData, store.Object(svc["spec"]), store.String(ns["tier"]),
		store.String(target["target_organization"]), buildOrg, buildRepo, reachable)
	enforceGrant := target["scope_type"] == "platform" && target["enabled"] != nil
	allowed := store.Strings(store.Object(ns["policy_json"])["allowed_registry_orgs"])
	rows := make([]store.Row, 0, len(candidates))
	for i := range candidates {
		c := &candidates[i]
		c.Image = releaseLocationImage(host, c.Organization, c.Repository, store.String(job["new_tag"]), digest)
		c.PolicyOK = len(allowed) == 0 || slices.Contains(allowed, c.Organization)
		c.GrantOK = true
		if enforceGrant {
			grants, err := s.DB.Query(ctx, "SELECT base_prefixes_json FROM project_registry_orgs WHERE project_id=$1 AND namespace=$2 AND registry_id=$3", svc["project_id"], c.Organization, target["target_id"])
			if err != nil {
				return nil, err
			}
			c.GrantOK = len(grants) > 0 && repositoryAllowed(c.Repository, grants[0]["base_prefixes_json"])
		}
		rows = append(rows, c.row())
	}
	chosen, err := pickReleaseLocation(candidates, location)
	if err != nil {
		return nil, err
	}
	out["image"] = chosen.Image
	out["registry_id"] = target["target_id"]
	out["registry_version"] = target["target_version"]
	out["target_organization"] = target["target_organization"]
	out["target_registry_name"] = target["name"]
	out["target_location"] = chosen.Key
	out["target_candidates"] = rows
	if !chosen.PolicyOK {
		return out, orgNotAllowed(chosen.Organization)
	}
	if !chosen.GrantOK {
		return out, forbiddenOrgAt(chosen.Organization, store.String(target["name"]))
	}
	return out, nil
}

// releaseLocationImage references the build by its version; a build without a version keeps its digest.
func releaseLocationImage(host, organization, repository, tag, digest string) string {
	if tag == "" {
		return host + "/" + organization + "/" + repository + "@" + digest
	}
	return versionImage(host, organization, repository, tag)
}

func forbiddenOrg(org string) error {
	return forbiddenOrgAt(org, "")
}
func forbiddenOrgAt(org, registry string) error {
	where := "目标仓库"
	if registry != "" {
		where = "目标仓库「" + registry + "」"
	}
	return fail(403, "REGISTRY_ORGANIZATION_DENIED", "项目尚未获准使用"+where+"的组织 "+org+"，请在项目详情「允许的镜像组织」中授权，或选择其他发布位置")
}
func (s *Server) artifactDigest(ctx context.Context, image string, id, version any) (string, error) {
	cfg, err := s.connectionAt(ctx, id, version, registryPull)
	if err != nil {
		return "", err
	}
	repo, ref, err := imageReference(cfg.Registry.Server, image)
	if err != nil {
		return "", err
	}
	readCtx := buildengine.WithRegistryLog(ctx, "registry_id", id, "registry_version", version, "credential_purpose", "release_verify")
	digest, err := s.registryClient(cfg).ManifestDigest(readCtx, repo, ref)
	if errors.Is(err, buildengine.ErrManifestDigestMismatch) {
		return "", conflict("目标镜像摘要不符")
	}
	if err != nil {
		return "", buildReadError("目标仓库镜像清单", err, fail(502, "REGISTRY_UNAVAILABLE", "目标仓库无法校验镜像 "+image+"，请检查连接及拉取权限"))
	}
	if digest == "" {
		return "", imageNotInTarget(image)
	}
	return digest, nil
}

func (s *Server) chooseDeploymentCluster(ctx context.Context, db store.Queryer, ns store.Row, previous any, takeover store.Row, lock bool) (store.Row, error) {
	var r store.Row
	var err error
	if store.Int(previous) > 0 {
		rows, e := store.Query(ctx, db, "SELECT cluster_id,version,server,credential,namespace_name FROM deployment_cluster_snapshots WHERE deployment_id=$1", previous)
		if e != nil {
			return nil, e
		}
		if len(rows) > 0 {
			r = rows[0]
			if store.Int(r["cluster_id"]) != store.Int(ns["cluster_id"]) || r["namespace_name"] != ns["name"] {
				return nil, conflict("命名空间与历史发布目标不匹配")
			}
		}
	}
	if r == nil {
		query := effectiveClusterConnection + " AND c.enabled=TRUE AND c.status<>'draft'"
		if lock {
			query += " FOR UPDATE OF c"
		}
		r, err = store.One(ctx, db, query, ns["cluster_id"])
		if err != nil {
			return nil, conflict("目标集群连接不可用")
		}
		if store.Int(previous) > 0 {
			_, cce, err := s.openClusterCredential(store.String(r["credential"]))
			if err != nil {
				return nil, err
			}
			if cce.Provider == clusterCCE {
				return nil, conflict("历史发布缺少原始集群快照，请新建发布")
			}
		}
		r["namespace_name"] = ns["name"]
	}
	if takeover != nil {
		_, cce, err := s.openClusterCredential(store.String(r["credential"]))
		if err != nil {
			return nil, err
		}
		if takeover["cluster"] != store.Digest(r["server"]) || store.String(takeover["cce_target"]) != cce.targetDigest(store.String(r["server"])) {
			return nil, conflict("接管的集群连接目标已变更，请重新分析")
		}
	}
	return r, nil
}

func pinDeploymentCluster(ctx context.Context, tx *sql.Tx, id int64, r store.Row) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO deployment_cluster_snapshots(deployment_id,cluster_id,version,server,credential,namespace_name) VALUES($1,$2,$3,$4,$5,$6)", id, r["cluster_id"], r["version"], r["server"], r["credential"], r["namespace_name"])
	return err
}
func (s *Server) pinDeploymentCluster(ctx context.Context, tx *sql.Tx, id int64, ns store.Row, previous any, takeover store.Row) error {
	row, err := s.chooseDeploymentCluster(ctx, tx, ns, previous, takeover, true)
	if err != nil {
		return err
	}
	return pinDeploymentCluster(ctx, tx, id, row)
}

func (s *Server) deploymentKube(ctx context.Context, ns store.Row, id int64) (*delivery.KubeClient, error) {
	rows, err := s.DB.Query(ctx, "SELECT server,credential,namespace_name,cluster_id FROM deployment_cluster_snapshots WHERE deployment_id=$1", id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return s.kubeForNamespaceCredential(ctx, ns, true)
	}
	r := rows[0]
	if r["namespace_name"] != ns["name"] || store.Int(r["cluster_id"]) != store.Int(ns["cluster_id"]) {
		return nil, conflict("发布命名空间已变更")
	}
	return s.kubeForClusterCredential(ctx, store.String(r["server"]), store.String(r["credential"]), false)
}

func (s *Server) releaseTargetPreview(q *Request) (any, error) {
	ctx := q.Context()
	svc, err := s.service(ctx, q.ID())
	if err != nil {
		return nil, err
	}
	if !s.serviceAllowed(q, svc, "service.deploy") {
		return nil, missing()
	}
	plan, err := s.prepareImageRelease(ctx, q.ID(), q.Int("job_id"), q.R.URL.Query().Get("location"))
	if plan == nil {
		return nil, err
	}
	artifact, ns := plan.artifact, plan.namespace
	image := store.String(artifact["image"])
	source := store.String(artifact["source_image"])
	if source == "" {
		source = image
	}
	result := store.Row{"source_image": source, "target_image": image, "registry_id": artifact["registry_id"],
		"registry_version": artifact["registry_version"], "registry_name": artifact["target_registry_name"], "cluster_id": ns["cluster_id"], "namespace": ns["name"],
		"digest": artifact["digest"], "ready": false, "resources": []store.Row{}, "dependencies": []store.Row{}, "release_effect": releaseEffectUnknown,
		"target_location": artifact["target_location"], "candidates": artifact["target_candidates"]}
	if warnings := plan.inputs["config_warnings"]; warnings != nil {
		result["config_warnings"] = warnings
	}
	if err != nil {
		var problem *APIError
		if !errors.As(err, &problem) || problem.Status >= 500 {
			return nil, err
		}
		result["message"] = problem.Detail
		result["message_code"] = problem.Code
		result["missing_fields"] = plan.inputs["missing_fields"]
		if problem.Code == "REGISTRY_ORGANIZATION_DENIED" || problem.Code == "REGISTRY_ORGANIZATION_NOT_ALLOWED" {
			s.probeReleaseLocations(ctx, artifact, result, "")
		}
		return visibleReleasePlan(q, result), nil
	}
	digest, err := s.artifactDigest(ctx, image, artifact["registry_id"], artifact["registry_version"])
	if err != nil {
		result["message"] = impactError(err)
		var problem *APIError
		if errors.As(err, &problem) {
			result["message_code"] = problem.Code
			if problem.Code == "IMAGE_NOT_IN_TARGET" {
				s.markReleaseLocation(result, store.String(artifact["target_location"]), false)
				s.probeReleaseLocations(ctx, artifact, result, store.String(artifact["target_location"]))
			}
		}
		return visibleReleasePlan(q, result), nil
	}
	if digest != store.String(artifact["digest"]) {
		result["message"] = versionMovedMessage(image, store.String(artifact["digest"]))
		return visibleReleasePlan(q, result), nil
	}
	s.markReleaseLocation(result, store.String(artifact["target_location"]), true)
	resources, err := s.releasePlanResources(ctx, plan.objects, plan.inputs, plan.baseline)
	if err != nil {
		return nil, err
	}
	result["resources"] = resources
	result["baseline_id"] = nullable(plan.baseline)
	result["config_artifact"] = plan.inputs["config_artifact"]
	result["dependencies"] = plan.inputs["dependencies"]
	hasRemovals := false
	for _, resource := range resources {
		hasRemovals = hasRemovals || resource["change"] == "removed"
	}
	k, kubeErr := s.kubeForClusterCredential(ctx, store.String(plan.cluster["server"]), store.String(plan.cluster["credential"]), false)
	if kubeErr == nil {
		observed, observeErr := s.observeImageRelease(ctx, k, plan.objects, image, hasRemovals)
		if observed.imageChanged != nil {
			result["image_changed"] = *observed.imageChanged
		}
		if observeErr == nil {
			result["release_effect"] = observed.effect
		}
	}
	if q.R.URL.Query().Get("validate") == "true" {
		if kubeErr != nil {
			return nil, kubeErr
		}
		pending := plan.objects
		if result["release_effect"] == releaseEffectNoChange {
			pending = nil
		}
		deps, diagnostics, err := s.validateReleaseObjects(ctx, k, pending, plan.objects, false)
		result["dependencies"], result["diagnostics"] = deps, diagnostics
		if err != nil {
			result["message"] = err.Error()
			return visibleReleasePlan(q, result), nil
		}
		result["validated"] = true
	}
	result["preview_token"] = s.imageReleaseToken(q.User.ID(), plan)
	result["ready"] = true
	return visibleReleasePlan(q, result), nil
}

// markReleaseLocation 记录某个候选位置是否已存在本次构建的镜像摘要。
func (s *Server) markReleaseLocation(result store.Row, location string, present bool) {
	for _, raw := range store.Array(result["candidates"]) {
		if c := store.Object(raw); store.String(c["location"]) == location {
			c["digest_present"] = present
		}
	}
}

// probeReleaseLocations 在当前位置不可用时探测其他候选位置是否已有同一摘要，并给出推荐位置。
// 探测仅读取镜像清单，不改变发布计划；用户确认后以 location 参数重新预检。
func (s *Server) probeReleaseLocations(ctx context.Context, artifact, result store.Row, skip string) {
	want := store.String(artifact["digest"])
	for _, raw := range store.Array(result["candidates"]) {
		c := store.Object(raw)
		if store.String(c["location"]) == skip {
			continue
		}
		digest, err := s.artifactDigest(ctx, store.String(c["image"]), artifact["registry_id"], artifact["registry_version"])
		var problem *APIError
		switch {
		case err == nil:
			c["digest_present"] = digest == want
		case errors.As(err, &problem) && problem.Code == "IMAGE_NOT_IN_TARGET":
			c["digest_present"] = false
		}
	}
	for _, raw := range store.Array(result["candidates"]) {
		c := store.Object(raw)
		if store.Bool(c["digest_present"]) && store.Bool(c["grant_ok"]) && store.Bool(c["policy_ok"]) {
			result["recommended_location"] = c["location"]
			return
		}
	}
}
