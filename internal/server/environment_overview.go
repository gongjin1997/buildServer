package server

import (
	"fmt"
	"slices"
	"time"

	"swr.local/swr-builder/internal/store"
)

// environmentOverview summarizes one environment along the delivery main line — infrastructure readiness,
// deployment units, configuration, resources, certificates and recent changes — so the overview tab shows
// what is missing before a release without visiting every sub-page.
func (s *Server) environmentOverview(q *Request) (any, error) {
	if !s.envVisible(q.Context(), q.User, q.ID()) {
		return nil, missing()
	}
	ctx := q.Context()
	env := q.ID()
	state, err := s.requestState(q)
	if err != nil {
		return nil, err
	}
	namespaces, err := s.visibleOverviewNamespaces(q)
	if err != nil {
		return nil, err
	}
	readiness := []store.Row{}
	for _, raw := range store.Array(state["items"]) {
		readiness = append(readiness, overviewRequirement(store.Object(raw), len(namespaces)))
	}
	units, err := s.DB.Query(ctx, `SELECT s.id,s.lifecycle_mode,s.active_deployment_id,r.spec_json,
		(SELECT d.status FROM deployments d WHERE d.service_id=s.id ORDER BY d.id DESC LIMIT 1) AS last_status
		FROM services s JOIN namespaces n ON n.id=s.namespace_id LEFT JOIN service_revisions r ON r.id=s.current_revision_id
		WHERE n.environment_id=$1 AND s.deleted_at IS NULL AND n.deleted_at IS NULL`, env)
	if err != nil {
		return nil, err
	}
	unitSummary := store.Row{"total": len(units), "managed": 0, "image_only": 0, "inventory": 0, "draft": 0, "deployed": 0, "in_flight": 0, "attention": 0}
	bump := func(key string) { unitSummary[key] = store.Int(unitSummary[key]) + 1 }
	for _, u := range units {
		u["spec"] = store.Object(u["spec_json"])
		bump(serviceLifecycleMode(u))
		if store.Int(u["active_deployment_id"]) > 0 {
			bump("deployed")
		}
		switch status := store.String(u["last_status"]); {
		case slices.Contains([]string{"pending_approval", "queued", "applying", "verifying"}, status):
			bump("in_flight")
		case status == "unknown" || status == "failed":
			bump("attention")
		}
	}
	config, err := s.DB.One(ctx, `SELECT
		COUNT(CASE WHEN enabled=TRUE THEN 1 END) AS enabled,
		COUNT(CASE WHEN enabled=TRUE AND locked=TRUE THEN 1 END) AS locked,
		COUNT(CASE WHEN definition LIKE '%"secret":true%' THEN 1 END) AS sensitive,
		COUNT(CASE WHEN enabled=TRUE AND definition LIKE '%"secret":true%' AND (ciphertext IS NULL OR ciphertext='') THEN 1 END) AS sensitive_pending
		FROM environment_catalog WHERE environment_id=$1 AND deleted_at IS NULL AND category='runtime'`, env)
	if err != nil {
		return nil, err
	}
	resources, err := s.DB.One(ctx, `SELECT COUNT(*) AS total,
		COUNT(CASE WHEN check_status='failed' THEN 1 END) AS failed,
		COUNT(CASE WHEN check_status='' OR check_status IS NULL THEN 1 END) AS unchecked
		FROM resources WHERE deleted_at IS NULL AND (scope_type='environment' AND scope_id=$1
		OR scope_type='platform' AND id IN (SELECT target_id FROM environment_selections WHERE environment_id=$1))`, env)
	if err != nil {
		return nil, err
	}
	certificates, err := s.DB.One(ctx, `SELECT COUNT(*) AS total,
		COUNT(CASE WHEN v.not_after IS NOT NULL AND v.not_after<$2 THEN 1 END) AS expiring,
		(SELECT COUNT(*) FROM common_certificate_keys k WHERE NOT EXISTS (SELECT 1 FROM certificates stored
		 WHERE stored.environment_id=$1 AND stored.deleted_at IS NULL AND stored.common_key=k.key_name)) AS pending_common
		FROM certificates c LEFT JOIN certificate_versions v ON v.id=c.current_version_id
		WHERE c.environment_id=$1 AND c.deleted_at IS NULL`, env, time.Now().Add(30*24*time.Hour).UTC())
	if err != nil {
		return nil, err
	}
	releases, err := s.DB.Query(ctx, "SELECT id,status,remark,created_at,finished_at FROM config_releases WHERE environment_id=$1 ORDER BY id DESC LIMIT 5", env)
	if err != nil {
		return nil, err
	}
	recent, err := s.DB.Query(ctx, `SELECT d.id,d.kind,d.status,d.created_at,d.namespace_id,s.id AS service_id,s.name AS service_name
		FROM deployments d JOIN services s ON s.id=d.service_id JOIN namespaces n ON n.id=d.namespace_id
		WHERE n.environment_id=$1 ORDER BY d.id DESC LIMIT 20`, env)
	if err != nil {
		return nil, err
	}
	deployments := []store.Row{}
	for _, d := range recent {
		if len(deployments) < 5 && q.User.In("namespace", store.Int(d["namespace_id"]), "deploy.view") {
			delete(d, "namespace_id")
			deployments = append(deployments, d)
		}
	}
	return store.Row{
		"readiness": readiness, "namespaces": namespaces, "units": unitSummary,
		"config":          store.Row{"enabled": store.Int(config["enabled"]), "locked": store.Int(config["locked"]), "sensitive": store.Int(config["sensitive"]), "sensitive_pending": store.Int(config["sensitive_pending"])},
		"resources":       store.Row{"total": store.Int(resources["total"]), "failed": store.Int(resources["failed"]), "unchecked": store.Int(resources["unchecked"])},
		"certificates":    store.Row{"total": store.Int(certificates["total"]), "pending_common": store.Int(certificates["pending_common"]), "expiring": store.Int(certificates["expiring"])},
		"config_releases": releases, "deployments": deployments,
	}, nil
}

func (s *Server) visibleOverviewNamespaces(q *Request) ([]store.Row, error) {
	namespaces, err := s.DB.Query(q.Context(), `SELECT n.id,n.name,c.name AS cluster_name,
		(SELECT COUNT(*) FROM project_namespaces pn WHERE pn.namespace_id=n.id) AS projects
		FROM namespaces n JOIN clusters c ON c.id=n.cluster_id WHERE n.environment_id=$1 AND n.deleted_at IS NULL ORDER BY n.name`, q.ID())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(namespaces, func(n store.Row) bool {
		return !q.User.Can("environment.config") && !q.User.In("namespace", store.Int(n["id"]), "namespace.view")
	}), nil
}

// The resource editor checks one default namespace. The overview describes the environment's entire association list.
func overviewRequirement(item store.Row, namespaceCount int) store.Row {
	target := store.Object(item["target"])
	row := store.Row{"key": item["key"], "type": item["type"], "label": item["label"], "required": item["required"],
		"status": item["status"], "reason": item["reason"], "check_status": item["check_status"], "target": target["name"]}
	switch item["key"] {
	case "namespace":
		row["label"], row["target"], row["check_status"] = "环境命名空间", nil, "untested"
		row["namespace_count"] = namespaceCount
		if namespaceCount == 0 {
			row["status"], row["reason"] = "missing", "尚未关联命名空间"
			break
		}
		row["status"], row["reason"] = "configured", fmt.Sprintf("已关联 %d 个", namespaceCount)
		if target["name"] != nil {
			row["default_target"], row["default_check_status"] = target["name"], item["check_status"]
			// Never present a single successful check as verification of every associated namespace.
			if namespaceCount == 1 || item["check_status"] == "failed" {
				row["check_status"] = item["check_status"]
			}
		}
	case "image_secret":
		if namespaceCount > 1 {
			count := store.Int(item["prepared_namespace_count"])
			row["prepared_namespace_count"] = count
			row["target"] = nil
			row["reason"] = fmt.Sprintf("%d / %d 个命名空间已有有效准备回执", count, namespaceCount)
			if count < int64(namespaceCount) {
				row["status"] = "missing"
			} else {
				row["status"] = "configured"
			}
			if row["check_status"] != "failed" {
				row["check_status"] = "untested"
			}
		}
	}
	return row
}
