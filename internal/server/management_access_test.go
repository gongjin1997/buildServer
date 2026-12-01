package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

func TestRuntimeSummaryKeepsStatusWithoutContainerConfiguration(t *testing.T) {
	config := []store.Row{{"name": "private-setting", "value": "private-setting"}}
	result := operationalRuntime(store.Row{
		"deployment": store.Row{"kind": "Deployment", "spec": store.Row{"replicas": 2, "template": config}, "status": store.Row{"readyReplicas": 1}},
		"pods": []store.Row{{"metadata": store.Row{"name": "orders", "annotations": config},
			"spec":   store.Row{"nodeName": "node-a", "containers": []store.Row{{"name": "worker", "image": "orders:v1", "env": config}}},
			"status": store.Row{"phase": "Running", "containerStatuses": []store.Row{{"name": "worker", "ready": true, "restartCount": 2, "volumeMounts": config}}}}},
		"events": []store.Row{{"reason": "Started", "metadata": store.Row{"annotations": config}}},
	})
	if strings.Contains(store.JSON(result), "private-setting") {
		t.Fatal("application configuration in runtime status")
	}
	pod := store.Object(store.Array(result["pods"])[0])
	containers := store.Array(store.Object(pod["status"])["containerStatuses"])
	if store.Object(store.Object(result["deployment"])["spec"])["replicas"] != 2 || store.Object(containers[0])["restartCount"] != 2 || store.Object(pod["spec"])["nodeName"] != "node-a" {
		t.Fatal("runtime summary lost deployment or pod status")
	}
}

// Existing grants, including custom roles created before the administrator-only policy,
// still authorize business operations but never authorize management or return its data.
func TestPlatformAdministratorVisibilityAndScopedRelease(t *testing.T) {
	s, unit, job, admin, _ := deploymentFixture(t, false)
	f := &workspaceListFixture{t: t, s: s}
	f.admin = f.actor(admin)
	service, err := s.service(t.Context(), unit)
	if err != nil {
		t.Fatal(err)
	}
	project, app, ns := store.Int(service["project_id"]), store.Int(service["app_id"]), store.Int(service["namespace_id"])
	user := f.user("configuration-limited-operator")
	f.grant(user, "global", 0, "settings.manage", "environment.config", "audit.view", "resource.view", "cluster.manage", "certificate.view", "platform.admin", "*")
	f.grant(user, "project", project, "app.manage", "build.run", "config.manage", "project.member.manage")
	f.grant(user, "namespace", ns, "service.deploy", "service.config", "secret.view", "service.create", "deploy.view")

	hit := func(cookie *http.Cookie, method, path string, body any, want int) store.Row {
		t.Helper()
		code, out, _ := call(t, s, method, path, body, cookie, true)
		if code != want {
			t.Fatalf("%s %s status %d, want %d: %v", method, path, code, want, out["code"])
		}
		return out
	}
	me := hit(user.cookie, "GET", "/api/auth/me", nil, 200)
	if store.Bool(me["platform_admin"]) {
		t.Fatal("custom grant was treated as administrator identity")
	}
	for _, code := range store.Strings(me["permissions"]) {
		if access.Catalog.Permissions[code].AdminOnly {
			t.Errorf("protected code in projected session: %s", code)
		}
	}
	if !slices.Contains(store.Strings(me["permissions"]), "build.run") {
		t.Fatal("scoped builder lost build permission")
	}
	appURL, serviceURL := "/api/apps/"+store.String(app), "/api/services/"+store.String(unit)
	for _, path := range []string{"/api/environments", "/api/environments/1", "/api/environments/1/catalog", "/api/namespaces",
		"/api/workload-templates", "/api/services/templates", "/api/system/settings", "/api/users", "/api/roles", "/api/bindings", "/api/audit", "/api/recycle",
		"/api/clusters", "/api/registries", "/api/resources", "/api/certificates", "/api/config-sets", "/api/parameters", appURL + "/config-artifact-draft",
		serviceURL + "/manifest", serviceURL + "/live-config", serviceURL + "/effective-config", serviceURL + "/revisions"} {
		hit(user.cookie, "GET", path, nil, 403)
	}
	hit(user.cookie, "PUT", appURL, store.Row{"name": "changed"}, 403)
	for _, path := range []string{"/api/environments", "/api/workload-templates", "/api/system/settings", "/api/clusters", appURL + "/config-artifact-draft"} {
		hit(admin, "GET", path, nil, 200)
	}
	if out := hit(admin, "GET", appURL, nil, 200); out["repository"] != "orders" {
		t.Fatal("administrator application configuration missing")
	}
	for _, path := range []string{appURL, "/api/apps", "/api/product-tree", serviceURL, "/api/services", "/api/workspace/context"} {
		out := hit(user.cookie, "GET", path, nil, 200)
		for _, key := range []string{"repository", "data", "spec", "full_template", "workload_parameters", "unit_attributes"} {
			if strings.Contains(store.JSON(out), `"`+key+`":`) {
				t.Errorf("protected field %s in %s", key, path)
			}
		}
	}
	hit(user.cookie, "GET", appURL+"/build-targets", nil, 200)
	adminPlan := snapshotTestPlan(t, s, unit, job, admin)
	plan := snapshotTestPlan(t, s, unit, job, user.cookie)
	objects := store.Array(plan["resources"])
	if len(objects) == 0 || len(objects) != len(store.Array(adminPlan["resources"])) || plan["target_image"] != adminPlan["target_image"] {
		t.Fatal("projected preview lost rollout targets")
	}
	for _, raw := range objects {
		row := store.Object(raw)
		if row["kind"] == nil || row["name"] == nil || row["yaml"] != nil || row["sources"] != nil {
			t.Fatal("incorrect resource summary")
		}
	}
	status, created := submitPlanTest(s, unit, job, user.cookie, plan["preview_token"], "scoped-release-visibility")
	if status != 200 || store.Int(created["id"]) == 0 || created["policy_snapshot"] != nil {
		t.Fatal("scoped release submission", status, created["code"])
	}
	item := hit(user.cookie, "GET", "/api/deployments/"+store.String(created["id"]), nil, 200)
	if item["policy_snapshot"] != nil || strings.Contains(store.JSON(item["release_plan"]), `"yaml":`) {
		t.Fatal("configuration in persisted release preview")
	}
	env := hit(admin, "POST", "/api/environments", store.Row{"name": "登记范围", "code": "unit-scope", "tier": "test"}, 200)
	f.update("namespaces", ns, store.Row{"environment_id": env["id"]})
	register := "/api/environments/" + store.String(env["id"]) + "/app-bindings"
	body := store.Row{"app_id": app, "namespace_id": ns, "project_id": project, "name": "inherited-unit"}
	for _, field := range []string{"bindings", "workload_kind"} {
		override := store.Clone(body)
		override[field] = "override"
		hit(user.cookie, "POST", register+"/preview", override, 403)
	}
	preview := hit(user.cookie, "POST", register+"/preview", body, 200)
	if preview["objects"] != nil || preview["bindings"] != nil || preview["ready"] == nil {
		t.Fatal("inherited preview exposed configuration or lost readiness")
	}
	body["preview_token"] = preview["preview_token"]
	createdUnit := recycleOK(t, s, user.cookie, "POST", register, 200, body, "register-inherited-once")
	if store.Int(createdUnit["service_id"]) == 0 || createdUnit["spec"] != nil || createdUnit["ready"] != preview["ready"] {
		t.Fatal("invalid registration receipt")
	}
	accountURL := "/api/users/" + store.String(user.id)
	hit(admin, "PUT", accountURL, store.Row{"platform_admin": true}, 200)
	hit(user.cookie, "GET", "/api/workload-templates", nil, 200)
	hit(admin, "PUT", accountURL, store.Row{"platform_admin": false}, 200)
	hit(user.cookie, "GET", "/api/workload-templates", nil, 403)
}
