package server

import (
	"context"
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
	units, err := s.DB.Query(ctx, `SELECT s.id,s.app_id,s.lifecycle_mode,s.active_deployment_id,r.spec_json,
		(SELECT d.status FROM deployments d WHERE d.service_id=s.id ORDER BY d.id DESC LIMIT 1) AS last_status
		FROM services s JOIN namespaces n ON n.id=s.namespace_id LEFT JOIN service_revisions r ON r.id=s.current_revision_id
		WHERE n.environment_id=$1 AND s.deleted_at IS NULL AND n.deleted_at IS NULL`, env)
	if err != nil {
		return nil, err
	}
	unitSummary := store.Row{"total": len(units), "managed": 0, "image_only": 0, "draft": 0, "deployed": 0, "in_flight": 0, "attention": 0}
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
	architecture, err := s.architectureSummary(ctx, env, units)
	if err != nil {
		return nil, err
	}
	// "enabled" and "locked" count what the 全局配置 list shows with the same filter: environment-level,
	// non-sensitive rows. Application presets and unit overrides are not environment configuration.
	config, err := s.DB.One(ctx, `SELECT
		COUNT(CASE WHEN enabled=TRUE AND app_id=0 AND project_id=0 AND definition NOT LIKE '%"secret":true%' THEN 1 END) AS enabled,
		COUNT(CASE WHEN enabled=TRUE AND locked=TRUE AND app_id=0 AND project_id=0 AND definition NOT LIKE '%"secret":true%' THEN 1 END) AS locked,
		COUNT(CASE WHEN category='runtime' AND definition LIKE '%"secret":true%' THEN 1 END) AS sensitive,
		COUNT(CASE WHEN category='runtime' AND enabled=TRUE AND definition LIKE '%"secret":true%' AND (ciphertext IS NULL OR ciphertext='') THEN 1 END) AS sensitive_pending
		FROM environment_catalog WHERE environment_id=$1 AND deleted_at IS NULL AND category IN ('runtime','structure','deployment')`, env)
	if err != nil {
		return nil, err
	}
	// Count what the ledger lists. A selection's target_id is only a resource ID when its type is a resource
	// type: cluster and namespace selections have their own ID spaces.
	resources, err := s.DB.One(ctx, `SELECT COUNT(*) AS total,
		COUNT(CASE WHEN r.check_status='failed' THEN 1 END) AS failed,
		COUNT(CASE WHEN r.check_status='' OR r.check_status IS NULL THEN 1 END) AS unchecked
		FROM resources r WHERE r.deleted_at IS NULL AND ((r.scope_type='environment' AND r.scope_id=$1)
		OR (r.scope_type='namespace' AND EXISTS (SELECT 1 FROM namespaces n WHERE n.id=r.scope_id AND n.environment_id=$1 AND n.deleted_at IS NULL))
		OR (r.scope_type='platform' AND (EXISTS (SELECT 1 FROM environment_selections es WHERE es.environment_id=$1 AND es.target_type=r.type AND es.target_id=r.id)
			OR EXISTS (SELECT 1 FROM service_resource_bindings b JOIN services sv ON sv.id=b.service_id AND sv.deleted_at IS NULL
				JOIN namespaces n ON n.id=sv.namespace_id AND n.deleted_at IS NULL WHERE b.resource_id=r.id AND n.environment_id=$1))))`, env)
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
		"readiness": readiness, "namespaces": namespaces, "units": unitSummary, "architecture": architecture,
		"config":          store.Row{"enabled": store.Int(config["enabled"]), "locked": store.Int(config["locked"]), "sensitive": store.Int(config["sensitive"]), "sensitive_pending": store.Int(config["sensitive_pending"])},
		"resources":       store.Row{"total": store.Int(resources["total"]), "failed": store.Int(resources["failed"]), "unchecked": store.Int(resources["unchecked"])},
		"certificates":    store.Row{"total": store.Int(certificates["total"]), "pending_common": store.Int(certificates["pending_common"]), "expiring": store.Int(certificates["expiring"])},
		"config_releases": releases, "deployments": deployments,
	}, nil
}

// architectureSummary measures the XAC 部署架构 of the environment's units: how many have their identity
// attributes (项目ID, OP账号, 模板租户) and every XAC resource type bound, and which types are most often missing.
func (s *Server) architectureSummary(ctx context.Context, env int64, units []store.Row) (store.Row, error) {
	missing := store.Row{}
	for _, typ := range xacArchitectureTypes {
		missing[typ] = 0
	}
	infoComplete, resourcesComplete, failed := 0, 0, 0
	// A bound application resource brings its parents along (gauss_user → gauss_schema → gauss_db, kafka_app → kafka),
	// as the 资源绑定 page shows them.
	parents := map[int64]store.Row{}
	if len(units) > 0 {
		rows, err := s.DB.Query(ctx, `SELECT id,type,parent_id FROM resources WHERE deleted_at IS NULL
			AND (parent_id IS NOT NULL OR id IN (SELECT parent_id FROM resources WHERE deleted_at IS NULL AND parent_id IS NOT NULL))`)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			parents[store.Int(r["id"])] = r
		}
	}
	for _, u := range units {
		id := store.Int(u["id"])
		attrs, err := s.deploymentAttributes(ctx, unitTarget{Environment: env, App: store.Int(u["app_id"]), Service: id})
		if err != nil {
			return nil, err
		}
		complete := true
		for _, key := range xacArchitectureAttributes {
			complete = complete && store.String(attrs[key]) != ""
		}
		if complete {
			infoComplete++
		}
		pins, err := s.serviceBindingPins(ctx, id)
		if err != nil {
			return nil, err
		}
		bound := map[string]bool{}
		for _, p := range pins {
			bound[store.String(p["type"])] = true
			seen := map[int64]bool{}
			for pid := store.Int(parents[store.Int(p["resource_id"])]["parent_id"]); pid > 0 && !seen[pid] && parents[pid] != nil; pid = store.Int(parents[pid]["parent_id"]) {
				seen[pid] = true
				bound[store.String(parents[pid]["type"])] = true
			}
		}
		all := true
		for _, typ := range xacArchitectureTypes {
			if !bound[typ] {
				all = false
				missing[typ] = store.Int(missing[typ]) + 1
			}
		}
		if all {
			resourcesComplete++
		}
	}
	// Bound resources whose latest check failed, as XAC shows a bound resource's own status.
	row, err := s.DB.One(ctx, `SELECT COUNT(DISTINCT r.id) AS n FROM service_resource_bindings b JOIN resources r ON r.id=b.resource_id AND r.deleted_at IS NULL
		JOIN services sv ON sv.id=b.service_id AND sv.deleted_at IS NULL JOIN namespaces n ON n.id=sv.namespace_id AND n.deleted_at IS NULL
		WHERE n.environment_id=$1 AND r.check_status='failed'`, env)
	if err != nil {
		return nil, err
	}
	failed = int(store.Int(row["n"]))
	return store.Row{"units": len(units), "info_complete": infoComplete, "resources_complete": resourcesComplete,
		"missing": missing, "types": xacArchitectureTypes, "failed_resources": failed}, nil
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
