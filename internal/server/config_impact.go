package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
	"sync"
	"time"
)

func normalizeImpactObject(obj store.Row) store.Row {
	obj = store.Clone(obj)
	if delivery.IsWorkload(obj["kind"]) {
		delivery.NormalizeDownwardOrder(obj)
		ann := store.Object(store.Object(store.Object(store.Object(obj["spec"])["template"])["metadata"])["annotations"])
		for _, key := range []string{"swr-builder/config-hash", "swr-builder/revision", "swr-builder/deployment-id"} {
			delete(ann, key)
		}
	}
	return obj
}

// The opaque fingerprint skips materialization when pinned inputs and their projection are identical.
func (s *Server) objectFingerprints(objects []store.Row) store.Row {
	out := store.Row{}
	for _, obj := range objects {
		out[objectKey(obj)] = s.Box.ReleasePlanToken(store.JSON(normalizeImpactObject(obj)))
	}
	return out
}

// Hash the values consumed by the workload; a change to an overridden value alone does not require a rollout.
func (s *Server) objectDigests(ctx context.Context, objects []any) (map[string]string, error) {
	out := map[string]string{}
	for _, raw := range objects {
		obj, e := s.materialize(ctx, store.Object(raw))
		if e != nil {
			return nil, e
		}
		out[objectKey(obj)] = store.Digest(normalizeImpactObject(obj))
	}
	return out, nil
}

func impactObjectSubset(objects []any, skip map[string]bool) []any {
	pending := []any{}
	for _, raw := range objects {
		if !skip[objectKey(store.Object(raw))] {
			pending = append(pending, raw)
		}
	}
	return pending
}

func (s *Server) configImpact(ctx context.Context, svc store.Row, actor int64) (store.Row, store.Row, error) {
	row := store.Row{"id": svc["id"], "name": svc["name"], "namespace_id": svc["namespace_id"], "namespace_name": svc["namespace_name"], "project_name": svc["project_name"], "app_name": svc["app_name"], "affected": false}
	if store.Object(svc["spec"])["mode"] == "image_only" {
		row["reason"] = "仅更新镜像"
		return row, nil, nil
	}
	last, e := appliedDeployment(ctx, s.DB.Reader(ctx), svc["id"], "d.id,d.image,d.digest,d.registry_version,d.registry_id,d.source_registry_id,d.source_registry_version,d.source_image,d.job_id,d.app_name,m.objects,m.inputs", "LEFT JOIN deployment_manifests m ON m.deployment_id=d.id")
	if errors.Is(e, sql.ErrNoRows) {
		row["reason"] = "尚无成功的镜像发布"
		return row, nil, nil
	}
	if e != nil {
		return nil, nil, e
	}
	if last["objects"] == nil {
		row["reason"] = "历史发布缺少可对照的清单"
		return row, nil, nil
	}
	trace := delivery.WorkloadSources{}
	objs, inputs, e := s.render(context.WithValue(ctx, manifestSourceKey{}, trace), svc, store.String(last["image"]), 0)
	if e != nil {
		row["reason"] = impactError(e)
		return row, nil, nil
	}
	orderReleaseObjects(objs)
	inputs["field_sources"] = trace
	inputs["dependencies"] = releaseDependencies(objs)
	previous := store.Array(last["objects"])
	oldInputs := store.Object(last["inputs"])
	fingerprints := s.objectFingerprints(objs)
	inputs["object_fingerprints"] = fingerprints
	unchanged := map[string]bool{}
	for key, value := range store.Object(oldInputs["object_fingerprints"]) {
		if value == fingerprints[key] {
			unchanged[key] = true
		}
	}
	if !levelsSnapshot(oldInputs) {
		old, e := s.restoreLegacySnapshot(ctx, rowsFromArray(previous), oldInputs)
		if e != nil {
			row["reason"] = "历史清单尚未完成迁移核对"
			return row, nil, nil
		}
		previous = asArray(old)
	}
	old, e := s.objectDigests(ctx, impactObjectSubset(previous, unchanged))
	if e != nil {
		row["reason"] = "历史清单的固定引用不可用"
		return row, nil, nil
	}
	objects := asArray(objs)
	next, e := s.objectDigests(ctx, impactObjectSubset(objects, unchanged))
	if e != nil {
		row["reason"] = impactError(e)
		return row, nil, nil
	}
	changed := []string{}
	for k, v := range next {
		if old[k] != v {
			changed = append(changed, k)
		}
		delete(old, k)
	}
	for k := range old {
		changed = append(changed, k)
	}
	sort.Strings(changed)
	// Snapshots contain only persisted secret references or encrypted entries.
	snap := store.Row{"service_id": svc["id"], "revision_id": svc["current_revision_id"], "namespace_id": svc["namespace_id"], "cluster_id": svc["cluster_id"], "namespace_name": svc["namespace_name"], "previous_id": last["id"], "image": last["image"], "registry_version": last["registry_version"], "registry_id": last["registry_id"], "source_registry_id": last["source_registry_id"], "source_registry_version": last["source_registry_version"], "source_image": last["source_image"], "digest": last["digest"], "job_id": last["job_id"], "app_name": last["app_name"], "objects": objects, "inputs": inputs}
	row["preview_token"] = s.Box.ReleasePlanToken(store.JSON([]any{"config", actor, snap}))
	row["changed_objects"] = changed
	row["affected"] = len(changed) > 0
	row["reason"] = "有效配置与已发布版本相同"
	if len(changed) > 0 {
		row["reason"] = strings.Join(changed, "、") + " 有变更"
	}
	return row, snap, nil
}
func asArray(rows []store.Row) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}
func rowsFromArray(rows []any) []store.Row {
	out := make([]store.Row, len(rows))
	for i, r := range rows {
		out[i] = store.Object(r)
	}
	return out
}
func impactError(e error) string {
	var a *APIError
	if errors.As(e, &a) {
		return a.Detail
	}
	return "配置或固定引用尚未就绪"
}
func (s *Server) configImpactList(q *Request) (any, error) {
	if !s.envVisible(q.Context(), q.User, q.ID()) {
		return nil, missing()
	}
	env, e := s.get(q.Context(), "environments", q.ID())
	if e != nil {
		return nil, e
	}
	onlyAffected := q.R.URL.Query().Get("affected") == "true"
	query := serviceSelect + " WHERE n.environment_id=$1 AND s.deleted_at IS NULL AND n.deleted_at IS NULL"
	if onlyAffected {
		query += " AND EXISTS(SELECT 1 FROM deployments d WHERE d.service_id=s.id AND d.status='success')"
	}
	rows, e := s.DB.Query(q.Context(), query+" ORDER BY s.id", q.ID())
	if e != nil {
		return nil, e
	}
	visible := rows[:0]
	for _, svc := range rows {
		if q.User.In("namespace", store.Int(svc["namespace_id"]), "namespace.view") && matchSearch(q, svc, "name", "project_name", "app_name", "namespace_name") {
			visible = append(visible, svc)
		}
	}
	response := store.Row{}
	if !onlyAffected {
		response = page(q, visible)
		visible = response["items"].([]store.Row)
	}
	// Units are evaluated four at a time; a unit that cannot be rendered is listed with its reason instead of
	// failing the whole list.
	impacts := make([]store.Row, len(visible))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, svc := range visible {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			svc["spec"] = store.Object(svc["spec_json"])
			row, _, err := s.configImpact(q.Context(), svc, q.User.ID())
			if err != nil {
				row = store.Row{"id": svc["id"], "name": svc["name"], "namespace_id": svc["namespace_id"], "namespace_name": svc["namespace_name"], "project_name": svc["project_name"], "app_name": svc["app_name"],
					"affected": false, "error": impactError(err), "reason": "无法评估：" + impactError(err)}
			}
			impacts[i] = row
		})
	}
	wg.Wait()
	result := []store.Row{}
	for i, svc := range visible {
		row := impacts[i]
		// Creating a configuration batch needs the global environment.config grant, so the list only offers what can be submitted.
		row["can_deploy"] = store.Bool(row["affected"]) && q.User.In("environment", q.ID(), "environment.config") && q.User.In("namespace", store.Int(svc["namespace_id"]), "service.deploy") && env["config_policy"] == delivery.ConfigPolicy
		if env["config_policy"] != delivery.ConfigPolicy {
			row["migration_required"] = true
			if store.Bool(row["affected"]) {
				row["reason"] = "环境配置迁移待确认 · " + store.String(row["reason"])
			}
		}
		if !onlyAffected || store.Bool(row["affected"]) {
			result = append(result, row)
		}
	}
	if onlyAffected {
		return page(q, result), nil
	}
	response["items"] = result
	return response, nil
}

func (s *Server) createConfigBatch(q *Request) (any, error) {
	if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	ids := store.Array(m["service_ids"])
	if len(ids) == 0 || len(ids) > 100 {
		return nil, invalid("每个批次请选择 1–100 个服务")
	}
	tokens := store.Object(m["preview_tokens"])
	key := q.R.Header.Get("Idempotency-Key")
	if key != "" && (len(key) < 8 || len(key) > 128) {
		return nil, invalid("幂等键长度无效")
	}
	hash := store.Digest(m)
	existing := func(db store.Queryer) (store.Row, error) {
		if key == "" {
			return nil, nil
		}
		rows, err := store.Query(q.Context(), db, "SELECT id,status,request_hash FROM config_releases WHERE environment_id=$1 AND created_by=$2 AND request_key=$3", q.ID(), q.User.ID(), key)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		if rows[0]["request_hash"] != hash {
			return nil, conflict("幂等键已用于其他发布批次")
		}
		delete(rows[0], "request_hash")
		return rows[0], nil
	}
	if r, err := existing(s.DB.SQL); r != nil || err != nil {
		return r, err
	}
	for _, id := range ids {
		if store.String(tokens[fmt.Sprint(store.Int(id))]) == "" {
			return nil, fail(409, "RELEASE_PREVIEW_REQUIRED", "请选择并确认每个部署单元的影响预览")
		}
	}
	env, e := s.get(q.Context(), "environments", q.ID())
	if e != nil {
		return nil, e
	}
	if env["config_policy"] != delivery.ConfigPolicy {
		return nil, conflict("环境配置迁移待确认")
	}
	snaps := map[int64]store.Row{}
	for _, v := range ids {
		id := store.Int(v)
		if _, ok := snaps[id]; ok {
			return nil, invalid("不能重复选择服务")
		}
		svc, err := s.service(q.Context(), id)
		if err != nil {
			return nil, err
		}
		if store.Int(svc["environment_id"]) != q.ID() || !q.User.In("namespace", store.Int(svc["namespace_id"]), "service.deploy") {
			return nil, forbidden()
		}
		if nsRow, nsErr := s.get(q.Context(), "namespaces", store.Int(svc["namespace_id"])); nsErr == nil {
			if blockErr := delivery.PolicyBlock(delivery.Policy(store.Object(nsRow["policy_json"])), time.Now()); blockErr != nil {
				return nil, conflict(store.String(svc["name"]) + "：" + blockErr.Error())
			}
		}
		impact, snap, err := s.configImpact(q.Context(), svc, q.User.ID())
		if err != nil {
			return nil, err
		}
		if snap == nil {
			return nil, conflict(store.String(impact["reason"]))
		}
		if !store.Bool(impact["affected"]) || tokens[fmt.Sprint(id)] != impact["preview_token"] {
			return nil, conflict(store.String(svc["name"]) + " 的预览已变化，请重新选择")
		}
		snaps[id] = snap
	}
	var result store.Row
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if _, err := store.One(q.Context(), tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return err
		}
		prior, err := existing(tx)
		if err != nil {
			return err
		}
		if prior != nil {
			result = prior
			return nil
		}
		fields := store.Row{"environment_id": q.ID(), "status": "running", "remark": store.String(m["remark"]), "created_by": q.User.ID(), "created_at": now()}
		if key != "" {
			fields["request_key"] = key
			fields["request_hash"] = hash
		}
		batch, err := store.Insert(q.Context(), tx, "config_releases", fields)
		if err != nil {
			return err
		}
		for i, v := range ids {
			id := store.Int(v)
			sealed, sealErr := s.sealArtifactObjects(rowsFromArray(store.Array(snaps[id]["objects"])))
			if sealErr != nil {
				return sealErr
			}
			snaps[id]["objects"] = sealed
			if _, err = store.Insert(q.Context(), tx, "config_release_items", store.Row{"release_id": batch, "seq": i + 1, "service_id": id, "status": "waiting", "snapshot": store.JSON(snaps[id])}); err != nil {
				return err
			}
		}
		result = store.Row{"id": batch, "status": "running"}
		return nil
	})
	if e != nil {
		return nil, e
	}
	q.Audit("config_release.create", result["id"])
	return result, nil
}
