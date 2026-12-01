package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const releasePlanVersion = 2

const appliedOrder = " ORDER BY CASE WHEN d.finished_at IS NULL THEN 1 ELSE 0 END,d.finished_at DESC,d.id DESC LIMIT 1"

// New executions advance this pointer in the same transaction as their success receipt.
// Pre-migration rows retain their historical baseline using the recorded revision and completion.
func appliedDeployment(ctx context.Context, db store.Queryer, service any, columns, joins string) (store.Row, error) {
	return store.One(ctx, db, "SELECT "+columns+" FROM deployments d JOIN services s ON s.id=d.service_id "+joins+
		" WHERE d.service_id=$1 AND d.status='success' AND (d.id=s.active_deployment_id OR (s.active_deployment_id IS NULL AND (s.deployed_revision_id IS NULL OR d.revision_id=s.deployed_revision_id)))"+appliedOrder, service)
}

func appliedDeploymentID(ctx context.Context, db store.Queryer, service any) (int64, error) {
	row, err := appliedDeployment(ctx, db, service, "d.id", "")
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return store.Int(row["id"]), err
}

func (s *Server) appliedDeploymentForTarget(ctx context.Context, db store.Queryer, svc, ns store.Row, targetKey string) (int64, error) {
	service := svc["id"]
	pointer, err := store.One(ctx, db, "SELECT deployment_id FROM deployment_active_targets WHERE service_id=$1 AND target_key=$2", service, targetKey)
	if err == nil {
		return store.Int(pointer["deployment_id"]), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	// Only records from before target pointers were available need historical inference.
	last, err := appliedDeployment(ctx, db, service, "d.id,d.image,d.release_target_key,d.revision_id,m.objects", "LEFT JOIN deployment_manifests m ON m.deployment_id=d.id")
	if errors.Is(err, sql.ErrNoRows) || store.String(last["release_target_key"]) != "" {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cluster, err := s.chooseDeploymentCluster(ctx, db, ns, last["id"], nil, false)
	var problem *APIError
	if errors.As(err, &problem) && problem.Status == 409 {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	objects := rowsFromArray(store.Array(last["objects"]))
	if len(objects) == 0 {
		revision, err := store.One(ctx, db, "SELECT spec_json FROM service_revisions WHERE id=$1 AND service_id=$2", last["revision_id"], service)
		if err != nil {
			return 0, err
		}
		spec := store.Object(revision["spec_json"])
		if spec["mode"] != "image_only" {
			return 0, nil
		}
		objects = []store.Row{imageOnlyObject(svc, ns, store.Object(spec["target"]), store.String(last["image"]))}
	}
	key, err := s.actualReleaseTarget(cluster, objects)
	if key != targetKey {
		return 0, err
	}
	return store.Int(last["id"]), err
}

func advanceReleaseTarget(ctx context.Context, tx *sql.Tx, svc any, key string, id int64) error {
	result, err := tx.ExecContext(ctx, "UPDATE deployment_active_targets SET deployment_id=$1 WHERE service_id=$2 AND target_key=$3", id, svc, key)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n > 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO deployment_active_targets(service_id,target_key,deployment_id) VALUES($1,$2,$3)", svc, key, id)
	return err
}

type imageReleasePlan struct {
	service, namespace, artifact, cluster, inputs store.Row
	objects                                       []store.Row
	baseline                                      int64
	targetKey                                     string
}

func (s *Server) currentReleaseCluster(ctx context.Context, ns store.Row) (store.Row, error) {
	r, err := s.DB.One(ctx, effectiveClusterConnection+" AND c.enabled=TRUE AND c.status<>'draft'", ns["cluster_id"])
	if errors.Is(err, sql.ErrNoRows) {
		return nil, conflict("目标集群连接不可用")
	}
	if err != nil {
		return nil, err
	}
	r["namespace_name"] = ns["name"]
	return r, nil
}

func (s *Server) actualReleaseTarget(cluster store.Row, objects []store.Row) (string, error) {
	_, cce, err := s.openClusterCredential(store.String(cluster["credential"]))
	if err != nil {
		return "", err
	}
	identity := []string{strings.TrimRight(strings.ToLower(store.String(cluster["server"])), "/")}
	if cce.Provider == clusterCCE {
		identity = []string{strings.TrimRight(strings.ToLower(cce.Endpoint), "/"), cce.ProjectID, cce.ClusterID}
	}
	for _, object := range objects {
		if delivery.IsWorkload(object["kind"]) {
			return store.Digest([]any{identity, cluster["namespace_name"], objectKey(object)}), nil
		}
	}
	return "", invalid("发布计划缺少工作负载")
}

func imageOnlyObject(svc, ns, target store.Row, image string) store.Row {
	return store.Row{
		"x-swr-image-only": true, "apiVersion": "apps/v1", "kind": target["kind"],
		"metadata": store.Row{"name": target["name"], "namespace": ns["name"], "uid": target["uid"], "labels": store.Row{
			"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/service": store.String(svc["id"]),
		}},
		"spec": store.Row{"template": store.Row{"spec": store.Row{"containers": []any{
			store.Row{"name": target["container"], "image": image},
		}}}},
	}
}

func (s *Server) prepareImageRelease(ctx context.Context, service, jobID int64, location string) (*imageReleasePlan, error) {
	db := s.DB.Reader(ctx)
	if db == s.DB.SQL {
		tx, err := s.DB.SQL.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		return s.prepareImageRelease(store.ReadTransaction(ctx, tx), service, jobID, location)
	}
	svc, err := s.service(ctx, service)
	if err != nil {
		return nil, err
	}
	if err = unitReleaseBlock(svc); err != nil {
		return nil, err
	}
	ns, err := s.get(ctx, "namespaces", store.Int(svc["namespace_id"]))
	if err != nil {
		return nil, err
	}
	job, err := s.DB.One(ctx, "SELECT * FROM jobs WHERE id=$1 AND app_id=$2 AND status='success'", jobID, svc["app_id"])
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("请选择当前应用的成功构建")
	}
	if err != nil {
		return nil, err
	}
	artifact, err := s.releaseImage(ctx, svc, ns, job, location)
	if err != nil {
		if artifact != nil {
			// 位置解析失败时仍返回候选位置，供预检展示原因。
			return &imageReleasePlan{service: svc, namespace: ns, artifact: artifact, inputs: store.Row{}}, err
		}
		return nil, err
	}
	artifact = store.Clone(artifact)
	if artifact["registry_version"] == nil {
		artifact["registry_version"] = s.current().Version
	}
	spec := store.Object(svc["spec"])
	image := store.String(artifact["image"])
	if store.Int(ns["environment_id"]) == 0 {
		if !imageSHA256.MatchString(store.String(artifact["digest"])) {
			return nil, invalid("镜像缺少有效摘要")
		}
		artifact["source_image"] = image
		repo, _ := immutableImageReference(image)
		image = repo + "@" + store.String(artifact["digest"])
		artifact["image"] = image
	}
	var objects []store.Row
	inputs := store.Row{"config_policy": "xac-v1", "service_id": svc["id"], "revision_id": svc["current_revision_id"]}
	if spec["mode"] == "image_only" {
		objects = []store.Row{imageOnlyObject(svc, ns, store.Object(spec["target"]), image)}
	} else {
		trace := delivery.WorkloadSources{}
		objects, inputs, err = s.render(context.WithValue(ctx, manifestSourceKey{}, trace), svc, image, 0)
		if err != nil {
			return &imageReleasePlan{service: svc, namespace: ns, artifact: artifact, inputs: inputs}, err
		}
		inputs["field_sources"] = trace
	}
	orderReleaseObjects(objects)
	cluster, err := s.currentReleaseCluster(ctx, ns)
	if err != nil {
		return nil, err
	}
	key, err := s.actualReleaseTarget(cluster, objects)
	if err != nil {
		return nil, err
	}
	baseline, err := s.appliedDeploymentForTarget(ctx, db, svc, ns, key)
	if err != nil {
		return nil, err
	}
	inputs["dependencies"] = releaseDependencies(objects)
	inputs["object_fingerprints"] = s.objectFingerprints(objects)
	inputs["release_plan_version"] = releasePlanVersion
	return &imageReleasePlan{svc, ns, artifact, cluster, inputs, objects, baseline, key}, nil
}

func (s *Server) imageReleaseToken(actor int64, plan *imageReleasePlan) string {
	return s.Box.ReleasePlanToken(store.JSON([]any{
		actor, plan.service["id"], plan.namespace["id"], plan.namespace["policy_json"], plan.namespace["tier"],
		plan.artifact["id"], plan.artifact["image"], plan.artifact["digest"], plan.artifact["registry_id"], plan.artifact["registry_version"],
		plan.artifact["target_organization"], plan.cluster["version"], store.Digest(plan.cluster["credential"]),
		plan.targetKey, plan.baseline, plan.inputs, plan.objects,
	}))
}

func releaseChecksum(objects []store.Row, inputs store.Row) string {
	if store.Int(inputs["release_plan_version"]) >= 2 {
		return store.Digest([]any{objects, inputs})
	}
	return store.Digest(objects)
}

func (s *Server) readReleaseManifest(ctx context.Context, deployment int64) ([]store.Row, store.Row, error) {
	r, err := s.DB.One(ctx, "SELECT objects,inputs,checksum FROM deployment_manifests WHERE deployment_id=$1", deployment)
	if err != nil {
		return nil, nil, err
	}
	objects := rowsFromArray(store.Array(r["objects"]))
	inputs := store.Object(r["inputs"])
	if store.Int(inputs["release_plan_version"]) > 0 && r["checksum"] != releaseChecksum(objects, inputs) {
		return nil, nil, conflict("固定发布快照校验失败")
	}
	if inputs["config_policy"] != "xac-v1" {
		objects, err = s.restoreLegacySnapshot(ctx, objects, inputs)
	}
	return objects, inputs, err
}

func (s *Server) releasePlanResources(ctx context.Context, current []store.Row, inputs store.Row, previous int64) ([]store.Row, error) {
	before := []store.Row{}
	if previous > 0 {
		var err error
		before, _, err = s.readReleaseManifest(ctx, previous)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	trace := delivery.WorkloadSources{}
	for key, rows := range store.Object(inputs["field_sources"]) {
		trace[key] = rowsFromArray(store.Array(rows))
	}
	return s.manifestResources(ctx, before, current, trace)
}

func (s *Server) fixedDeploymentPlan(q *Request, deployment store.Row) (store.Row, error) {
	id := store.Int(deployment["id"])
	objects, inputs, err := s.readReleaseManifest(q.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Row{"resources": []store.Row{}, "dependencies": []store.Row{}}, nil
	}
	if err != nil {
		return nil, err
	}
	resources, err := s.releasePlanResources(q.Context(), objects, inputs, store.Int(deployment["release_baseline_id"]))
	if err != nil {
		return nil, err
	}
	steps, err := s.DB.Query(q.Context(), "SELECT object_key,action,state,uid,updated_at FROM deployment_execution_steps WHERE deployment_id=$1 ORDER BY action,object_key", id)
	if err != nil {
		return nil, err
	}
	result := store.Row{
		"baseline_id": deployment["release_baseline_id"], "resources": resources,
		"dependencies": inputs["dependencies"], "steps": steps,
	}
	if deployment["status"] == "success" {
		for _, step := range steps {
			switch step["action"] {
			case "observe":
				result["release_effect"] = releaseEffectNoChange
			case "apply", "delete":
				result["release_effect"] = releaseEffectUpdate
			}
		}
	}
	return visibleReleasePlan(q, result), nil
}

func releaseBusy() error {
	return fail(409, "RELEASE_BUSY", "同一服务或工作负载有在途发布，请处理后重新预览")
}

func releaseDrift() error {
	return fail(409, "RELEASE_PLAN_CHANGED", "发布目标或有效配置已变化，请重新预览")
}

func releaseObjectKey(object store.Row) string {
	meta := store.Object(object["metadata"])
	return fmt.Sprintf("%s/%s", store.String(meta["namespace"]), objectKey(object))
}

func (s *Server) historicalReleaseObjects(ctx context.Context, svc, ns, artifact, spec store.Row) ([]store.Row, store.Row, error) {
	objects, inputs, err := s.readReleaseManifest(ctx, store.Int(artifact["id"]))
	if errors.Is(err, sql.ErrNoRows) {
		if spec["mode"] != "image_only" {
			return nil, nil, conflict("历史发布缺少快照")
		}
		objects = []store.Row{imageOnlyObject(svc, ns, store.Object(spec["target"]), store.String(artifact["image"]))}
		return objects, store.Row{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if len(store.Object(inputs["takeover_pins"])) > 0 {
		delete(inputs, "takeover_pins")
		for _, object := range objects {
			meta := store.Object(object["metadata"])
			delete(meta, "uid")
			delete(meta, "resourceVersion")
			object["x-swr-native-object"] = true
		}
	}
	orderReleaseObjects(objects)
	return objects, inputs, nil
}

func (s *Server) rollbackToken(actor int64, svc, ns store.Row, artifact store.Row, baseline int64, cluster store.Row, historyHash string) string {
	return s.Box.ReleasePlanToken(store.JSON([]any{"rollback", actor, svc["id"], ns["id"], ns["policy_json"], ns["tier"], artifact["id"], artifact["digest"], artifact["image"], baseline, historyHash,
		cluster["version"], store.Digest(cluster["credential"]), store.Digest(cluster["server"])}))
}

func (s *Server) rollbackPreview(q *Request) (any, error) {
	ctx := q.Context()
	svc, err := s.service(ctx, q.ID())
	if err != nil {
		return nil, err
	}
	if !s.serviceAllowed(q, svc, "service.rollback") {
		return nil, missing()
	}
	sourceID := q.Int("target_deployment_id")
	artifact, err := s.DB.One(ctx, "SELECT id,image,digest,revision_id FROM deployments WHERE id=$1 AND service_id=$2 AND status='success'", sourceID, svc["id"])
	if err != nil {
		return nil, err
	}
	ns, err := s.get(ctx, "namespaces", store.Int(svc["namespace_id"]))
	if err != nil {
		return nil, err
	}
	revision, err := s.DB.One(ctx, "SELECT spec_json FROM service_revisions WHERE id=$1 AND service_id=$2", artifact["revision_id"], svc["id"])
	if err != nil {
		return nil, err
	}
	spec := store.Object(revision["spec_json"])
	if spec["mode"] != store.Object(svc["spec"])["mode"] {
		return nil, conflict("此记录属于不同的纳管模式，请选择当前模式下的成功发布")
	}
	objects, inputs, err := s.historicalReleaseObjects(ctx, svc, ns, artifact, spec)
	if err != nil {
		return nil, err
	}
	cluster, err := s.chooseDeploymentCluster(ctx, s.DB.Reader(ctx), ns, sourceID, nil, false)
	if err != nil {
		return nil, err
	}
	key, err := s.actualReleaseTarget(cluster, objects)
	if err != nil {
		return nil, err
	}
	baseline, err := s.appliedDeploymentForTarget(ctx, s.DB.Reader(ctx), svc, ns, key)
	if err != nil {
		return nil, err
	}
	resources, err := s.releasePlanResources(ctx, objects, inputs, baseline)
	if err != nil {
		return nil, err
	}
	return visibleReleasePlan(q, store.Row{"ready": true, "baseline_id": nullable(baseline), "source_deployment_id": sourceID, "target_image": artifact["image"],
		"digest": artifact["digest"], "namespace": ns["name"], "resources": resources, "dependencies": releaseDependencies(objects),
		"preview_token": s.rollbackToken(q.User.ID(), svc, ns, artifact, baseline, cluster, store.Digest([]any{objects, inputs}))}), nil
}
