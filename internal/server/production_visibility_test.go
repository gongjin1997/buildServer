package server

import (
	"fmt"
	"slices"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// 2026-12-03：没有生产权限的账号看不到生产环境、生产命名空间中的部署单元、发布与构建记录；绑定在生产环境上的授权、
// 生产角色与「全局只读（含生产）」才能看到。
func TestProductionStaysHiddenWithoutProductionGrant(t *testing.T) {
	f := newWorkspaceListFixture(t)
	dev, prod := f.scope("vis-dev"), f.scope("vis-prod")
	f.update("environments", prod.environment, store.Row{"tier": "prod"})
	f.update("namespaces", prod.namespace, store.Row{"tier": "prod"})
	// The development project also runs in production.
	prodUnit := f.service("Service-dev-in-prod", dev.project, dev.app, prod.namespace)
	devRelease := f.deployment(dev, store.Row{})
	prodRelease := f.deployment(dev, store.Row{"service_id": prodUnit, "namespace_id": prod.namespace})
	devJob := f.job(dev, store.Row{"environment_id": dev.environment})
	prodJob := f.job(dev, store.Row{"environment_id": prod.environment})

	ids := func(actor workspaceListActor, path string) []int64 {
		t.Helper()
		code, body, _ := call(t, f.s, "GET", path, nil, actor.cookie, false)
		if code != 200 {
			t.Fatalf("%s: %d %v", path, code, body)
		}
		out := []int64{}
		for _, row := range rowsFromArray(store.Array(body["items"])) {
			out = append(out, store.Int(row["id"]))
		}
		slices.Sort(out)
		return out
	}
	status := func(actor workspaceListActor, path string) int {
		t.Helper()
		code, _, _ := call(t, f.s, "GET", path, nil, actor.cookie, false)
		return code
	}
	sees := func(name string, actor workspaceListActor, production bool) {
		t.Helper()
		wantEnvs, wantUnits, wantReleases, wantJobs := []int64{dev.environment}, []int64{dev.service}, []int64{devRelease}, []int64{devJob}
		if production {
			wantEnvs, wantUnits, wantReleases, wantJobs = []int64{dev.environment, prod.environment}, []int64{dev.service, prodUnit}, []int64{devRelease, prodRelease}, []int64{devJob, prodJob}
		}
		code, context, _ := call(t, f.s, "GET", "/api/workspace/context", nil, actor.cookie, false)
		envs := []int64{}
		for _, row := range rowsFromArray(store.Array(context["environments"])) {
			envs = append(envs, store.Int(row["id"]))
		}
		slices.Sort(envs)
		if code != 200 || !slices.Equal(envs, wantEnvs) {
			t.Fatalf("%s environments %d %v, want %v", name, code, envs, wantEnvs)
		}
		if got := ids(actor, fmt.Sprintf("/api/services?project_id=%d", dev.project)); !slices.Equal(got, wantUnits) {
			t.Fatalf("%s units %v, want %v", name, got, wantUnits)
		}
		if got := ids(actor, fmt.Sprintf("/api/deployments?project_id=%d", dev.project)); !slices.Equal(got, wantReleases) {
			t.Fatalf("%s releases %v, want %v", name, got, wantReleases)
		}
		if got := ids(actor, fmt.Sprintf("/api/jobs?project_id=%d", dev.project)); !slices.Equal(got, wantJobs) {
			t.Fatalf("%s builds %v, want %v", name, got, wantJobs)
		}
		hidden := 404
		if production {
			hidden = 200
		}
		for _, path := range []string{fmt.Sprintf("/api/services/%d", prodUnit),
			fmt.Sprintf("/api/deployments/%d", prodRelease), fmt.Sprintf("/api/jobs/%d", prodJob)} {
			if code := status(actor, path); code != hidden {
				t.Fatalf("%s %s: %d, want %d", name, path, code, hidden)
			}
		}
		code, me, _ := call(t, f.s, "GET", "/api/auth/me", nil, actor.cookie, false)
		if code != 200 || slices.Contains(store.Array(me["production_environments"]), any(float64(prod.environment))) != production {
			t.Fatalf("%s session production environments: %v", name, me["production_environments"])
		}
		code, found, _ := call(t, f.s, "GET", "/api/workspace/search?q=Service-dev-in-prod", nil, actor.cookie, false)
		if code != 200 || (len(store.Array(found["items"])) > 0) != production {
			t.Fatalf("%s search: %d %v", name, code, found)
		}
	}

	// A developer of the project: application view, releases and builds at project level.
	developer := f.user("vis-developer")
	f.grant(developer, "project", dev.project, "app.view", "deploy.view", "job.view")
	f.grant(developer, "namespace", dev.namespace, "namespace.view")
	sees("developer", developer, false)

	// Platform-wide read-only accounts see production only with the production variant of the role.
	auditor := f.user("vis-auditor")
	f.insert("role_bindings", store.Row{"subject_type": "user", "subject_id": auditor.id, "role": "auditor", "scope_type": "global", "scope_id": 0})
	sees("global read-only", auditor, false)
	productionAuditor := f.user("vis-prod-auditor")
	f.insert("role_bindings", store.Row{"subject_type": "user", "subject_id": productionAuditor.id, "role": "production_auditor", "scope_type": "global", "scope_id": 0})
	sees("global read-only with production", productionAuditor, true)

	// Any grant bound on the production environment shows it, together with the project grants.
	viewer := f.user("vis-prod-viewer")
	f.grant(viewer, "project", dev.project, "app.view", "deploy.view", "job.view")
	f.insert("role_bindings", store.Row{"subject_type": "user", "subject_id": viewer.id, "role": "namespace_viewer", "scope_type": "environment", "scope_id": prod.environment})
	f.insert("role_bindings", store.Row{"subject_type": "user", "subject_id": viewer.id, "role": "namespace_viewer", "scope_type": "environment", "scope_id": dev.environment})
	sees("production environment viewer", viewer, true)

	// A production role grants the view of its namespace.
	deployer := f.user("vis-prod-deployer")
	f.grant(deployer, "project", dev.project, "app.view", "deploy.view", "job.view")
	f.grant(deployer, "namespace", dev.namespace, "namespace.view")
	f.insert("role_bindings", store.Row{"subject_type": "user", "subject_id": deployer.id, "role": "production_deployer", "scope_type": "namespace", "scope_id": prod.namespace})
	sees("production deployer", deployer, true)

	// Building production images for the project shows those builds, not the production environment itself.
	builder := f.user("vis-prod-builder")
	f.grant(builder, "project", dev.project, "app.view", "job.view", "build.run", "production.build")
	if got := ids(builder, fmt.Sprintf("/api/jobs?project_id=%d", dev.project)); !slices.Equal(got, []int64{devJob, prodJob}) {
		t.Fatalf("production builder builds %v", got)
	}
	if code := status(builder, fmt.Sprintf("/api/services/%d", prodUnit)); code != 404 {
		t.Fatalf("production builder unit: %d", code)
	}
	// The administrator still sees the production environment in the directory.
	if got := ids(f.admin, "/api/environments"); !slices.Equal(got, []int64{dev.environment, prod.environment}) {
		t.Fatalf("administrator environments %v", got)
	}
}
