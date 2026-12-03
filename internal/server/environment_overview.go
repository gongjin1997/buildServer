package server

import (
	"context"
	"fmt"
	"slices"
	"time"

	"swr.local/swr-builder/internal/delivery"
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
	state, namespaces, err := s.overviewState(q)
	if err != nil {
		return nil, err
	}
	readiness := []store.Row{}
	for _, raw := range store.Array(state["items"]) {
		readiness = append(readiness, overviewRequirement(store.Object(raw), namespaces))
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
	// "enabled" counts what the 全局配置 list shows with the same filter: environment-level,
	// non-sensitive rows. Application presets and unit overrides are not environment configuration.
	config, err := s.DB.One(ctx, `SELECT
		COUNT(CASE WHEN enabled=TRUE AND app_id=0 AND project_id=0 AND definition NOT LIKE '%"secret":true%' THEN 1 END) AS enabled,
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
		"config":          store.Row{"enabled": store.Int(config["enabled"]), "sensitive": store.Int(config["sensitive"]), "sensitive_pending": store.Int(config["sensitive_pending"])},
		"resources":       store.Row{"total": store.Int(resources["total"]), "failed": store.Int(resources["failed"]), "unchecked": store.Int(resources["unchecked"])},
		"certificates":    store.Row{"total": store.Int(certificates["total"]), "pending_common": store.Int(certificates["pending_common"]), "expiring": store.Int(certificates["expiring"])},
		"config_releases": releases, "deployments": deployments,
	}, nil
}

// architectureSummary measures the 部署架构 of the environment's units: how many have their identity
// attributes (项目ID, OP账号) and every deploy architecture resource type bound, and which types are most often missing.
func (s *Server) architectureSummary(ctx context.Context, env int64, units []store.Row) (store.Row, error) {
	missing := store.Row{}
	for _, typ := range deployArchTypes {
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
		for _, key := range deployArchAttributes {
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
		for _, typ := range deployArchTypes {
			if !bound[typ] {
				all = false
				missing[typ] = store.Int(missing[typ]) + 1
			}
		}
		if all {
			resourcesComplete++
		}
	}
	// Bound resources whose latest check failed, as the reference platform shows a bound resource's own status.
	row, err := s.DB.One(ctx, `SELECT COUNT(DISTINCT r.id) AS n FROM service_resource_bindings b JOIN resources r ON r.id=b.resource_id AND r.deleted_at IS NULL
		JOIN services sv ON sv.id=b.service_id AND sv.deleted_at IS NULL JOIN namespaces n ON n.id=sv.namespace_id AND n.deleted_at IS NULL
		WHERE n.environment_id=$1 AND r.check_status='failed'`, env)
	if err != nil {
		return nil, err
	}
	failed = int(store.Int(row["n"]))
	return store.Row{"units": len(units), "info_complete": infoComplete, "resources_complete": resourcesComplete,
		"missing": missing, "types": deployArchTypes, "failed_resources": failed}, nil
}

// overviewState loads what the overview and the resource slots describe: the requirement states and the environment's
// visible namespaces, each with its latest check and release approval summary.
func (s *Server) overviewState(q *Request) (store.Row, []store.Row, error) {
	state, err := s.requestState(q)
	if err != nil {
		return nil, nil, err
	}
	namespaces, err := s.visibleOverviewNamespaces(q)
	if err != nil {
		return nil, nil, err
	}
	for _, raw := range store.Array(state["items"]) {
		if item := store.Object(raw); item["key"] == "namespace" {
			mergeDefaultNamespaceCheck(namespaces, item)
		}
	}
	return state, namespaces, nil
}

func (s *Server) visibleOverviewNamespaces(q *Request) ([]store.Row, error) {
	namespaces, err := s.DB.Query(q.Context(), `SELECT n.id,n.name,CASE WHEN e.tier='prod' THEN e.tier ELSE n.tier END AS tier,n.cluster_id,n.policy_json,
		c.name AS cluster_name,c.version AS cluster_version,(SELECT COUNT(*) FROM project_namespaces pn WHERE pn.namespace_id=n.id) AS projects
		FROM namespaces n JOIN clusters c ON c.id=n.cluster_id LEFT JOIN environments e ON e.id=n.environment_id
		WHERE n.environment_id=$1 AND n.deleted_at IS NULL ORDER BY n.name`, q.ID())
	if err != nil {
		return nil, err
	}
	namespaces = slices.DeleteFunc(namespaces, func(n store.Row) bool {
		return !q.User.Can("environment.config") && !q.User.In("namespace", store.Int(n["id"]), "namespace.view")
	})
	checks, err := s.DB.Query(q.Context(), `SELECT requirement,target_id,target_version,status,message,checked_at FROM environment_checks
		WHERE id IN (SELECT MAX(id) FROM environment_checks WHERE environment_id=$1 AND requirement LIKE 'namespace:%' GROUP BY requirement)`, q.ID())
	if err != nil {
		return nil, err
	}
	latest := map[string]store.Row{}
	for _, c := range checks {
		latest[store.String(c["requirement"])] = c
	}
	for _, n := range namespaces {
		id := store.Int(n["id"])
		n["check_status"] = "untested"
		if c := latest[namespaceCheckKey(id)]; c != nil && store.Int(c["target_id"]) == id && store.String(c["target_version"]) == namespaceCheckVersion(n) {
			n["check_status"], n["check_message"], n["checked_at"] = c["status"], c["message"], c["checked_at"]
		}
		// What a release into the namespace needs: production always asks for approval (see delivery.RequiredApprovals);
		// elsewhere approval may apply only within the namespace's 工作时间 (approval_hours).
		policy := delivery.Policy(store.Object(n["policy_json"]))
		n["approvals"] = delivery.RequiredApprovals(policy, store.String(n["tier"]))
		n["admin_approval"] = store.Bool(policy["require_admin_approval"])
		if hours := delivery.ApprovalHours(policy, store.String(n["tier"])); hours != nil {
			n["approval_hours"] = hours
		}
		delete(n, "policy_json")
		delete(n, "cluster_version")
	}
	return namespaces, nil
}

// mergeDefaultNamespaceCheck lets the latest check of the default namespace requirement (the resource ledger checks
// that one namespace) count for its namespace when it is newer than the namespace's own check.
func mergeDefaultNamespaceCheck(namespaces []store.Row, item store.Row) {
	check, target := store.Object(item["check"]), store.Int(store.Object(item["target"])["id"])
	if len(check) == 0 || target == 0 {
		return
	}
	for _, n := range namespaces {
		// Check times are RFC 3339 UTC texts and compare in order.
		if store.Int(n["id"]) == target && store.String(n["checked_at"]) <= store.String(check["checked_at"]) {
			n["check_status"], n["check_message"], n["checked_at"] = check["status"], check["message"], check["checked_at"]
		}
	}
}

// overviewRequirement describes a requirement for the overview and the resource ledger. The namespace requirement covers
// every associated namespace and counts as checked only when each namespace's latest check succeeded; the cluster
// requirement also takes the connection test of 集群连接 when no environment check is newer.
func overviewRequirement(item store.Row, namespaces []store.Row) store.Row {
	namespaceCount := len(namespaces)
	target := store.Object(item["target"])
	row := store.Row{"key": item["key"], "type": item["type"], "label": item["label"], "required": item["required"],
		"status": item["status"], "reason": item["reason"], "check_status": item["check_status"], "target": target["name"]}
	if check := store.Object(item["check"]); len(check) > 0 {
		row["check_message"], row["checked_at"] = check["message"], check["checked_at"]
	}
	switch item["key"] {
	case "namespace":
		row["label"], row["target"], row["check_status"] = "环境命名空间", nil, "untested"
		delete(row, "check_message")
		delete(row, "checked_at")
		row["namespace_count"] = namespaceCount
		if namespaceCount == 0 {
			row["status"], row["reason"] = "missing", "尚未关联命名空间"
			break
		}
		row["status"] = "configured"
		if target["name"] != nil {
			row["default_target"], row["default_check_status"] = target["name"], item["check_status"]
		}
		checked, failed := 0, 0
		for _, n := range namespaces {
			switch n["check_status"] {
			case "success":
				checked++
			case "failed":
				if failed == 0 {
					row["check_message"], row["checked_at"] = store.String(n["name"])+"："+store.String(n["check_message"]), n["checked_at"]
				}
				failed++
			}
		}
		row["checked_namespace_count"], row["failed_namespace_count"] = checked, failed
		switch {
		case failed > 0:
			row["check_status"] = "failed"
			row["reason"] = fmt.Sprintf("已关联 %d 个，%d 个检测失败", namespaceCount, failed)
		case checked == namespaceCount:
			row["check_status"] = "success"
			row["reason"] = fmt.Sprintf("已关联 %d 个，均已检测通过", namespaceCount)
		default:
			row["reason"] = fmt.Sprintf("已关联 %d 个，%d / %d 已检测", namespaceCount, checked, namespaceCount)
		}
	case "cluster":
		if row["status"] == "configured" {
			clusterConnectionCheck(row, item, target)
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

// clusterConnectionCheck lets the connection test of 基础设施 → 集群连接 stand for the cluster requirement's check when no
// environment check of the current connection is newer: a connected test counts as passed, a failed one as failed.
func clusterConnectionCheck(row, item, target store.Row) {
	check := store.Object(item["check"])
	if len(check) > 0 {
		row["check_source"] = "environment"
	}
	tested, testedAt := store.String(target["status"]), store.String(target["last_test_at"])
	if (tested != "connected" && tested != "error") || testedAt == "" || len(check) > 0 && store.String(check["checked_at"]) >= testedAt {
		return
	}
	row["check_status"], row["check_source"] = "failed", "connection"
	if tested == "connected" {
		row["check_status"] = "success"
	}
	row["checked_at"], row["check_message"] = target["last_test_at"], target["last_test_message"]
}
