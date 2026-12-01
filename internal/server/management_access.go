package server

import (
	"net/http"
	"strings"

	"swr.local/swr-builder/internal/store"
)

// Classify registered API patterns, including compatibility aliases. Mixed business collections
// return summaries to non-administrators; their configuration endpoints stay administrator-only.
func platformManagementRoute(method, path string) bool {
	area, action, _ := strings.Cut(strings.TrimPrefix(path, "/api/"), "/")
	switch area {
	case "system", "users", "roles", "bindings", "audit",
		"clusters", "registries", "resources", "resource-types", "certificates",
		"workload-templates", "presets", "config-artifact-template", "config-sets", "parameters", "common-render-keys", "config-releases":
		return true
	case "recycle":
		// Project/service delete dialogs use scoped preview and confirmation. The recycle bin and restore operations are administrative.
		return !(method == http.MethodPost && (action == "preview" || action == "apply"))
	case "environments":
		// Unit registration with inherited settings and online verification have their own
		// namespace/project checks. Their operational responses exclude configuration.
		return !(method == http.MethodPost && (action == "{id}/app-bindings" || action == "{id}/app-bindings/preview" || action == "{id}/units/{unit}/verify"))
	case "namespaces":
		return !(method == http.MethodPost && (action == "{id}/imports/analyze" || action == "{id}/imports/apply"))
	case "apps":
		switch action {
		case "", "{id}":
			return method != http.MethodGet
		case "{id}/build-targets", "{id}/build-versions", "{id}/preview", "{id}/versions":
			return false
		default:
			return true
		}
	case "projects":
		return action != "" && action != "{id}"
	case "services":
		switch action {
		case "":
			return method != http.MethodGet
		case "{id}":
			return method == http.MethodPut
		case "{id}/builds", "{id}/runtime", "{id}/release-target", "{id}/deployments", "{id}/restart", "{id}/rollback", "{id}/rollback-preview":
			return false
		default:
			return true
		}
	}
	return false
}

func selectFields(row store.Row, keys ...string) store.Row {
	out := store.Row{}
	for _, key := range keys {
		if v, ok := row[key]; ok {
			out[key] = v
		}
	}
	return out
}

func selectRowFields(value any, keys ...string) []store.Row {
	rows := []store.Row{}
	for _, raw := range store.Array(value) {
		rows = append(rows, selectFields(store.Object(raw), keys...))
	}
	return rows
}

// Build selection uses authorized destinations and their pinned versions. Connection settings
// and environment base-image configuration belong to the administration views.
func visibleBuildTargets(q *Request, result store.Row) store.Row {
	if q.User.Can("platform.admin") {
		return result
	}
	for _, key := range []string{"items", "environments"} {
		if _, ok := result[key]; !ok {
			continue
		}
		result[key] = selectRowFields(result[key], "id", "name", "tier", "organization", "version", "default", "timeout", "root_error")
	}
	if env, ok := result["environment"]; ok {
		result["environment"] = selectFields(store.Object(env), "id", "name", "tier")
	}
	return result
}

func visibleBuildPlan(q *Request, plan store.Row) store.Row {
	if plan == nil || q.User.Can("platform.admin") {
		return plan
	}
	return selectFields(plan, "build_profile", "repo_path", "image_repo", "image", "latest", "new_tag", "base_tag", "base_image", "mode", "requested_mode", "platform", "notes", "registry_id", "registry_version", "registry_name", "organization", "environment_id", "environment_name", "artifact", "preview_token")
}

// Release operators need object identities and changes to review the rollout. The actual manifests,
// configuration values, field sources and infrastructure definitions are management data.
func visibleReleasePlan(q *Request, plan store.Row) store.Row {
	if plan == nil || q.User.Can("platform.admin") {
		return plan
	}
	result := selectFields(plan, "ready", "validated", "preview_token", "source_image", "target_image", "digest", "namespace", "baseline_id", "source_deployment_id", "target_location", "candidates", "recommended_location", "registry_name", "release_effect", "release_effect_message", "image_changed", "message_code", "message", "steps")
	if len(store.Array(plan["missing_fields"])) > 0 {
		result["message"] = "发布所需配置尚未就绪，请联系平台管理员"
	}
	result["resources"] = selectRowFields(plan["resources"], "kind", "name", "namespace", "change")
	return result
}

// Keep runtime status useful without exposing pod templates, volumes, environment variables,
// annotations or credential references through Kubernetes objects.
func operationalRuntime(r store.Row) store.Row {
	out := selectFields(r, "mode", "namespace", "workload_name", "workload_kind", "deployment_error", "pods_error", "events_error")
	events := []store.Row{}
	for _, raw := range store.Array(r["events"]) {
		event := store.Object(raw)
		summary := selectFields(event, "type", "reason", "message", "note", "series", "count", "eventTime", "firstTimestamp", "lastTimestamp")
		summary["metadata"] = selectFields(store.Object(event["metadata"]), "uid", "name", "creationTimestamp")
		events = append(events, summary)
	}
	out["events"] = events
	work := store.Object(r["deployment"])
	if len(work) > 0 {
		w := selectFields(work, "kind", "status")
		w["metadata"] = selectFields(store.Object(work["metadata"]), "name", "namespace", "generation", "deletionTimestamp")
		w["spec"] = selectFields(store.Object(work["spec"]), "replicas")
		out["deployment"] = w
	}
	pods := []store.Row{}
	for _, raw := range store.Array(r["pods"]) {
		p := store.Object(raw)
		spec, status := store.Object(p["spec"]), store.Object(p["status"])
		podStatus := selectFields(status, "phase", "reason", "podIP", "conditions")
		for _, key := range []string{"containerStatuses", "initContainerStatuses"} {
			podStatus[key] = selectRowFields(status[key], "name", "image", "ready", "restartCount", "state", "lastState")
		}
		pods = append(pods, store.Row{
			"metadata": selectFields(store.Object(p["metadata"]), "name", "namespace", "creationTimestamp", "deletionTimestamp"),
			"spec":     store.Row{"nodeName": spec["nodeName"], "containers": selectRowFields(spec["containers"], "name", "image")},
			"status":   podStatus,
		})
	}
	out["pods"] = pods
	return out
}
