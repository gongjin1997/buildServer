package server

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) checkRestoreWorkload(ctx context.Context, db store.Queryer, object recycleObject) (contracts.RestoreTargetCheck, string, error) {
	check := contracts.RestoreTargetCheck{Target: object.RecycleTarget}
	status := func(state, message string) contracts.RestoreTargetCheck {
		check.State, check.Message = state, message
		return check
	}
	target, err := store.One(ctx, db, `SELECT w.*,n.name AS namespace,n.environment_id,n.cluster_id
		FROM workload_targets w JOIN namespaces n ON n.id=w.namespace_id WHERE w.service_id=$1`, object.ID)
	deployed := store.Int(object.row["deployed_revision_id"]) > 0
	if errors.Is(err, sql.ErrNoRows) && !deployed {
		return status("unpublished", "服务尚无线上发布记录"), "", nil
	}
	if err != nil {
		return check, "", err
	}
	desired := store.Row{"kind": target["kind"], "metadata": store.Row{"name": target["name"], "namespace": target["namespace"]}}
	expected := store.String(target["uid"])
	deployments, err := store.Query(ctx, db, `SELECT d.id,r.uid,s.server,s.credential,s.cluster_id,s.version,s.namespace_name
		FROM deployments d LEFT JOIN deployment_object_receipts r ON d.id=r.deployment_id AND r.object_key=$2
		LEFT JOIN deployment_cluster_snapshots s ON d.id=s.deployment_id
		WHERE d.service_id=$1 AND d.status='success' ORDER BY d.id DESC LIMIT 1`, object.ID, objectKey(desired))
	if err != nil {
		return check, "", err
	}
	connection := store.Row{}
	if len(deployments) > 0 {
		connection = deployments[0]
		if connection["namespace_name"] != nil && connection["namespace_name"] != target["namespace"] {
			return status("changed", "原发布记录中的命名空间已变化"), "", nil
		}
		if uid := store.String(connection["uid"]); uid != "" {
			expected = uid
		}
	}
	if expected == "" {
		if !deployed && target["ownership"] == "managed" {
			return status("unpublished", "服务尚无线上发布记录，原目标登记将保留"), store.Digest(desired), nil
		}
		return status("unavailable", "原工作负载缺少可核验的 UID"), "", nil
	}
	if connection["credential"] == nil {
		connection, err = store.One(ctx, db, `SELECT c.id AS cluster_id,COALESCE(p.server,c.server) AS server,
			COALESCE(p.credential,c.credential_encrypted) AS credential,COALESCE(p.version,c.version) AS version FROM clusters c
			LEFT JOIN environment_cluster_connections p ON p.cluster_id=c.id AND p.environment_id=$2 WHERE c.id=$1`, target["cluster_id"], target["environment_id"])
		if errors.Is(err, sql.ErrNoRows) {
			return status("unavailable", "原 Kubernetes 连接不可用，无法核验工作负载"), "", nil
		}
		if err != nil {
			return check, "", err
		}
	}
	evidence := store.Digest([]any{desired, expected, connection["cluster_id"], connection["version"], connection["server"]})
	if connection["cluster_id"] != target["cluster_id"] {
		return status("changed", "原发布记录与当前命名空间的集群不同"), evidence, nil
	}
	readCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client, err := s.kubeForClusterCredential(readCtx, store.String(connection["server"]), store.String(connection["credential"]), false)
	if err != nil {
		return status("unavailable", "原 Kubernetes 连接不可用，无法核验工作负载"), evidence, nil
	}
	path, err := delivery.ObjectPath(desired)
	if err != nil {
		return status("unavailable", "原工作负载登记不完整"), evidence, nil
	}
	live, err := client.Do(readCtx, "GET", path, nil)
	var kubeErr *delivery.KubeError
	if errors.As(err, &kubeErr) && kubeErr.Status == 404 {
		return status("changed", "原工作负载已不存在"), evidence, nil
	}
	if err != nil {
		return status("unavailable", "无法读取原 Kubernetes 工作负载，请恢复连接后重新预览"), evidence, nil
	}
	meta := store.Object(store.Object(live)["metadata"])
	owner := store.String(store.Object(meta["labels"])["swr-builder/service"])
	if meta["uid"] != expected || meta["deletionTimestamp"] != nil || (owner != "" || target["ownership"] == "managed") && owner != store.String(object.ID) {
		return status("changed", "原工作负载已被替换、转交或正在删除"), evidence, nil
	}
	if target["ownership"] == "image_only" && targetContainer(store.Object(live), store.String(target["container"])) == nil {
		return status("changed", "原工作负载已移除纳管容器"), evidence, nil
	}
	return status("verified", "已核验原工作负载 UID 与归属"), evidence, nil
}
