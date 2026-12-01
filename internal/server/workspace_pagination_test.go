package server

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

type workspaceListActor struct {
	cookie *http.Cookie
	id     int64
}

type workspaceListFixture struct {
	t      *testing.T
	s      *Server
	admin  workspaceListActor
	serial int
}

type workspaceListScope struct {
	project, app, environment, cluster, namespace, service int64
}

func newWorkspaceListFixture(t *testing.T) *workspaceListFixture {
	t.Helper()
	s := testServer(t) // isolatedTestDB creates and cleans a random swr_v4_test_* DB.
	db, err := s.DB.One(t.Context(), "SELECT current_database() AS name")
	if err != nil || !strings.HasPrefix(store.String(db["name"]), "swr_v4_test_") {
		t.Fatal("workspace pagination fixtures require an isolated test database")
	}
	f := &workspaceListFixture{t: t, s: s}
	f.admin = f.actor(loginTest(t, s))
	return f
}

func (f *workspaceListFixture) actor(cookie *http.Cookie) workspaceListActor {
	f.t.Helper()
	code, user, _ := call(f.t, f.s, "GET", "/api/auth/me", nil, cookie, false)
	if code != 200 {
		f.t.Fatal(code, user)
	}
	return workspaceListActor{cookie, store.Int(user["id"])}
}

func (f *workspaceListFixture) user(name string) workspaceListActor {
	f.t.Helper()
	return f.actor(workspaceUser(f.t, f.s, f.admin.cookie, name, false))
}

func (f *workspaceListFixture) insert(table string, row store.Row) int64 {
	f.t.Helper()
	if table != "custom_roles" {
		row["created_at"] = now()
	}
	switch table {
	case "projects", "apps", "environments", "clusters", "namespaces", "services", "custom_roles":
		row["updated_at"] = now()
	}
	id, err := store.Insert(f.t.Context(), f.s.DB.SQL, table, row)
	if err != nil {
		f.t.Fatalf("insert %s: %v", table, err)
	}
	return id
}

func (f *workspaceListFixture) update(table string, id int64, row store.Row) {
	f.t.Helper()
	if err := store.Update(f.t.Context(), f.s.DB.SQL, table, id, row); err != nil {
		f.t.Fatalf("update %s: %v", table, err)
	}
}

func (f *workspaceListFixture) grant(actor workspaceListActor, scope string, id int64, permissions ...string) {
	f.t.Helper()
	f.serial++
	code := fmt.Sprintf("pagination-role-%d", f.serial)
	role := f.insert("custom_roles", store.Row{"code": code, "name": code, "scope_type": scope, "permissions": store.JSON(permissions)})
	f.insert("role_bindings", store.Row{"subject_type": "user", "subject_id": actor.id, "role": code, "custom_role_id": role, "scope_type": scope, "scope_id": id})
}

func (f *workspaceListFixture) scope(name string) workspaceListScope {
	f.t.Helper()
	var c workspaceListScope
	c.project = f.insert("projects", store.Row{"slug": "project-" + name, "name": "Project-" + name})
	c.app = f.insert("apps", store.Row{"project_id": c.project, "name": "App-" + name, "data": "{}"})
	c.environment = f.insert("environments", store.Row{"code": "env-" + name, "name": "Env-" + name, "tier": "test"})
	c.cluster = f.insert("clusters", store.Row{"name": "cluster-" + name, "auth_type": "sa_token", "server": "https://127.0.0.1", "credential_encrypted": ""})
	c.namespace = f.insert("namespaces", store.Row{"cluster_id": c.cluster, "environment_id": c.environment, "name": "Namespace-" + name, "tier": "test", "policy_json": "{}"})
	c.service = f.service("Service-"+name, c.project, c.app, c.namespace)
	return c
}

func (f *workspaceListFixture) service(name string, project, app, namespace int64) int64 {
	f.t.Helper()
	return f.insert("services", store.Row{"name": name, "project_id": project, "app_id": app, "namespace_id": namespace})
}

func (f *workspaceListFixture) job(c workspaceListScope, fields store.Row) int64 {
	f.t.Helper()
	row := store.Row{"project_id": c.project, "app_id": c.app, "app_name": "App", "status": "success", "created_by": f.admin.id}
	for k, v := range fields {
		row[k] = v
	}
	return f.insert("jobs", row)
}

func (f *workspaceListFixture) deployment(c workspaceListScope, fields store.Row) int64 {
	f.t.Helper()
	row := store.Row{"project_id": c.project, "app_id": c.app, "app_name": "App", "service_id": c.service, "namespace_id": c.namespace, "image": "registry/team/app:1", "status": "success", "created_by": f.admin.id}
	for k, v := range fields {
		row[k] = v
	}
	return f.insert("deployments", row)
}

func (f *workspaceListFixture) page(actor workspaceListActor, path string, total int, want ...int64) []store.Row {
	f.t.Helper()
	code, body, _ := call(f.t, f.s, "GET", path, nil, actor.cookie, false)
	raw, array := body["items"].([]any)
	if code != 200 || !array || len(body) != 2 || store.Int(body["total"]) != int64(total) {
		f.t.Fatalf("%s: HTTP %d, total=%v, items array=%v; want total=%d: %v", path, code, body["total"], array, total, body)
	}
	rows := rowsFromArray(raw)
	ids := []int64{}
	for _, row := range rows {
		ids = append(ids, store.Int(row["id"]))
	}
	if !slices.Equal(ids, want) {
		f.t.Fatalf("%s: IDs %v, want %v", path, ids, want)
	}
	return rows
}

func (f *workspaceListFixture) pages(actor workspaceListActor, path string, want ...int64) {
	f.t.Helper()
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	for _, limit := range []int{1, 2, 3} {
		for offset := 0; offset <= len(want)+1; offset++ {
			start, end := min(offset, len(want)), min(offset+limit, len(want))
			f.page(actor, path+separator+fmt.Sprintf("limit=%d&offset=%d", limit, offset), len(want), want[start:end]...)
		}
	}
}

func TestWorkspaceSQLPaginationScopes(t *testing.T) {
	f := newWorkspaceListFixture(t)
	a, b, c := f.scope("A"), f.scope("B"), f.scope("C")
	ab, ba := a, b
	ab.namespace, ab.service = b.namespace, f.service("A-in-B", a.project, a.app, b.namespace)
	ba.namespace, ba.service = a.namespace, f.service("B-in-A", b.project, b.app, a.namespace)
	ja := f.job(a, nil)
	jb := f.job(b, nil)
	jc := f.job(c, nil)
	daa := f.deployment(a, nil)
	dab := f.deployment(ab, nil)
	dbb := f.deployment(b, nil)
	f.deployment(ba, nil) // Newer but outside both grants.
	dcc := f.deployment(c, nil)

	user := f.user("pagination-scoped")
	f.grant(user, "project", a.project, "job.view", "app.view", "deploy.view")
	f.grant(user, "namespace", b.namespace, "deploy.view")
	f.grant(user, "project", c.project, "project.view")
	f.grant(user, "namespace", c.namespace, "namespace.view")
	f.pages(user, "/api/jobs", ja)
	f.pages(user, "/api/jobs?namespace_id="+store.String(b.namespace), ja)
	f.pages(user, "/api/jobs?project_id="+store.String(b.project))
	f.pages(user, "/api/deployments", dbb, dab, daa)
	f.pages(user, "/api/deployments?project_id="+store.String(b.project), dbb)
	f.pages(user, "/api/deployments?namespace_id="+store.String(a.namespace), daa)
	f.pages(user, "/api/deployments?namespace_id="+store.String(c.namespace))

	namespaceOnly := f.user("pagination-namespace")
	f.grant(namespaceOnly, "namespace", b.namespace, "deploy.view")
	f.pages(namespaceOnly, "/api/deployments", dbb, dab)
	if code, _, _ := call(t, f.s, "GET", "/api/jobs", nil, namespaceOnly.cookie, false); code != 403 {
		t.Fatalf("namespace visibility must not grant job.view: HTTP %d", code)
	}
	global := f.user("pagination-global")
	f.grant(global, "global", 0, "job.view", "deploy.view") // No platform.admin or scope maps.
	f.pages(global, "/api/jobs", jc, jb, ja)
	f.page(global, "/api/deployments?limit=1", 5, dcc)
	noGrants := f.user("pagination-no-grants")
	for _, path := range []string{"/api/jobs", "/api/deployments"} {
		if code, _, _ := call(t, f.s, "GET", path, nil, noGrants.cookie, false); code != 403 {
			t.Fatalf("unscoped %s: HTTP %d", path, code)
		}
	}
}

func TestWorkspaceSQLPaginationJobContext(t *testing.T) {
	f := newWorkspaceListFixture(t)
	a, b := f.scope("A"), f.scope("B")
	f.service("A-duplicate", a.project, a.app, a.namespace)
	ab := f.service("A-in-B", a.project, a.app, b.namespace)
	legacy := f.job(a, store.Row{"environment_id": b.environment}) // Legacy membership follows services, not this field.
	erpA := f.job(a, store.Row{"build_profile": "erp", "environment_id": a.environment})
	erpB := f.job(a, store.Row{"build_profile": "erp", "environment_id": b.environment})
	f.job(b, nil)
	query := "/api/jobs?environment_id=" + store.String(a.environment)
	f.pages(f.admin, query, erpA, legacy)
	f.pages(f.admin, query+"&service_id="+store.String(a.service), erpA, legacy)
	f.pages(f.admin, query+"&namespace_id="+store.String(b.namespace))
	f.pages(f.admin, "/api/jobs?service_id="+store.String(ab), erpB, legacy)
	f.pages(f.admin, query+"&project_id="+store.String(b.project))
	f.pages(f.admin, query+"&app_id="+store.String(b.app))

	reader := f.user("pagination-job-reader")
	f.grant(reader, "global", 0, "job.view")
	f.pages(reader, query, erpA) // ERP snapshot does not require service visibility.
	f.pages(reader, "/api/jobs?service_id="+store.String(a.service))
	f.grant(reader, "namespace", a.namespace, "namespace.view")
	f.pages(reader, query, erpA, legacy)
	f.pages(reader, "/api/jobs?service_id="+store.String(ab))

	projectReader := f.user("pagination-project-app")
	f.grant(projectReader, "project", a.project, "job.view", "app.view")
	f.pages(projectReader, "/api/jobs?service_id="+store.String(ab), erpB, legacy)
	globalApp := f.user("pagination-global-app")
	f.grant(globalApp, "global", 0, "job.view", "app.view")
	f.pages(globalApp, query, erpA, legacy)
	globalNS := f.user("pagination-global-namespace")
	f.grant(globalNS, "global", 0, "job.view", "namespace.view")
	f.pages(globalNS, query, erpA, legacy)

	unbound := f.scope("unbound")
	f.update("namespaces", unbound.namespace, store.Row{"environment_id": nil})
	unboundERP := f.job(unbound, store.Row{"build_profile": "erp", "environment_id": nil})
	f.pages(f.admin, "/api/jobs?service_id="+store.String(unbound.service), unboundERP)
	// Historical jobs with no app remain visible without relationship filters.
	orphan := f.job(a, store.Row{"app_id": nil})
	f.page(f.admin, "/api/jobs?limit=1", 6, orphan)
	f.pages(f.admin, query, erpA, legacy)
}

func TestWorkspaceSQLPaginationFiltersAndBounds(t *testing.T) {
	f := newWorkspaceListFixture(t)
	a, hidden := f.scope("A"), f.scope("hidden")
	user := f.user("pagination-filtered")
	f.grant(user, "project", a.project, "job.view", "app.view", "deploy.view")
	jobs, deployments := []int64{}, []int64{}
	for i := range 105 {
		status := []string{"uploading", "queued", "running"}[i%3]
		job := f.job(a, store.Row{"status": status, "created_by": user.id, "remark": `MiXeD 100%_\Tail`, "app_name": "Alpha", "environment_name": nil, "new_tag": "Tag"})
		jobs = append(jobs, job)
		service := f.service(fmt.Sprintf("active-%d", i), a.project, a.app, a.namespace)
		deployments = append(deployments, f.deployment(a, store.Row{"service_id": service, "status": []string{"queued", "applying", "verifying"}[i%3], "created_by": user.id, "job_id": job, "operator": `MiXeD 100%_\Tail`, "app_name": "Alpha"}))
	}
	// The newest rows each fail a different predicate and must not consume a page.
	for _, c := range []workspaceListScope{a, hidden} {
		f.job(c, store.Row{"status": "failed", "created_by": user.id, "remark": `MiXeD 100%_\Tail`})
		f.deployment(c, store.Row{"status": "failed", "created_by": user.id, "operator": `MiXeD 100%_\Tail`})
		f.job(c, store.Row{"status": "queued", "created_by": f.admin.id, "remark": `MiXeD 100%_\Tail`})
		f.deployment(c, store.Row{"status": "queued", "created_by": f.admin.id, "operator": `MiXeD 100%_\Tail`})
		f.job(c, store.Row{"status": "queued", "created_by": user.id, "remark": "miss"})
		f.deployment(c, store.Row{"status": "queued", "created_by": user.id, "operator": "miss"})
		f.job(c, store.Row{"status": "queued", "created_by": user.id, "remark": "100XX-tail"})
		f.deployment(c, store.Row{"status": "queued", "created_by": user.id, "operator": "100XX-tail"})
	}
	slices.Reverse(jobs)
	slices.Reverse(deployments)
	for _, list := range []struct {
		path string
		ids  []int64
	}{
		{"/api/jobs?status=active&mine=true", jobs},
		{"/api/deployments?status=active&attention=mine", deployments},
	} {
		base := list.path + "&q=" + url.QueryEscape(`　mIxEd 100%_\tail `)
		for _, bounds := range []struct {
			query      string
			start, end int
		}{
			{"", 0, 20}, {"&limit=0&offset=-2", 0, 20}, {"&limit=-1", 0, 20},
			{"&limit=invalid&offset=invalid", 0, 20}, {"&limit=1000", 0, 100},
			{"&limit=3&offset=99", 99, 102}, {"&limit=20&offset=104", 104, 105},
			{"&limit=20&offset=105", 105, 105}, {"&offset=9223372036854775807", 105, 105},
		} {
			f.page(user, base+bounds.query, 105, list.ids[bounds.start:bounds.end]...)
		}
		for _, keyword := range []string{"%_", `\tail`, "MIXED"} {
			f.page(user, list.path+"&limit=2&q="+url.QueryEscape(keyword), 105, list.ids[:2]...)
		}
		f.page(user, list.path+"&q="+url.QueryEscape("' OR TRUE --"), 0)
		f.page(user, list.path+"&q=%00", 0)
	}
	// Cross-field search preserves spaces for a NULL environment name.
	f.page(user, "/api/jobs?status=active&mine=true&limit=1&q="+url.QueryEscape("ALPHA Project-A  TAG"), 105, jobs[0])
	f.page(user, "/api/jobs?status=active&mine=true&limit=1&q="+url.QueryEscape("Project-A TAG"), 0)
	f.page(user, "/api/deployments?limit=1&job_id="+store.String(jobs[0]), 1, deployments[0])
	f.page(user, "/api/deployments?limit=1&service_id="+store.String(a.service)+"&app_id="+store.String(hidden.app), 0)
	// Exact status, context and search are still intersected.
	f.page(user, "/api/jobs?status=running&mine=true&limit=1&q=MiXeD&app_id="+store.String(a.app), 35, jobs[0])
	f.page(user, "/api/deployments?status=verifying&attention=mine&limit=1&q=MiXeD&environment_id="+store.String(a.environment), 35, deployments[0])
	code, overview, _ := call(t, f.s, "GET", "/api/workspace/overview?status=active&limit=1&offset=9999&q=MiXeD", nil, user.cookie, false)
	counts := store.Object(overview["counts"])
	if code != 200 || store.Int(counts["active_builds"]) != 106 || store.Int(counts["active_releases"]) != 106 || len(store.Array(overview["jobs"])) != 6 || len(store.Array(overview["deployments"])) != 6 {
		t.Fatalf("overview must keep unpaged counts/recent rows: HTTP %d %v", code, overview)
	}
}

func TestWorkspaceSQLPaginationApprovals(t *testing.T) {
	f := newWorkspaceListFixture(t)
	a, b := f.scope("A"), f.scope("B")
	reviewer := f.user("pagination-reviewer")
	other := f.user("pagination-other-reviewer")
	f.grant(reviewer, "namespace", a.namespace, "deploy.approve")
	f.grant(reviewer, "project", b.project, "deploy.view")
	regular := f.deployment(a, store.Row{"status": "pending_approval", "policy_snapshot": `{"require_approval":true,"min_approvals":3}`})
	adminOnly := f.deployment(a, store.Row{"status": "pending_approval", "policy_snapshot": `{"require_admin_approval":true}`})
	reviewed := f.deployment(a, store.Row{"status": "pending_approval"})
	rejected := f.deployment(a, store.Row{"status": "rejected"})
	for _, review := range []struct {
		id       int64
		decision string
	}{{reviewed, "approved"}, {rejected, "rejected"}} {
		f.insert("approvals", store.Row{"deployment_id": review.id, "approver_id": reviewer.id, "decision": review.decision})
	}
	f.insert("approvals", store.Row{"deployment_id": regular, "approver_id": other.id, "decision": "approved"})
	self := f.deployment(a, store.Row{"status": "pending_approval", "created_by": reviewer.id})
	f.deployment(b, store.Row{"status": "pending_approval"})                    // Visible but cannot approve this namespace.
	f.deployment(a, store.Row{"status": "pending_approval", "created_by": nil}) // Existing inbox excludes NULL submitters.
	failed := f.deployment(a, store.Row{"status": "failed"})
	unknown := f.deployment(a, store.Row{"status": "unknown"})
	f.pages(reviewer, "/api/deployments?attention=approvals", adminOnly, regular)
	f.pages(reviewer, "/api/deployments?attention=reviewed", rejected, reviewed)
	f.pages(reviewer, "/api/deployments?attention=mine", self)
	f.pages(reviewer, "/api/deployments?attention=exceptions", unknown, failed, rejected)
	f.pages(reviewer, "/api/deployments?attention=approvals&status=active")
	rows := f.page(reviewer, "/api/deployments?attention=approvals&limit=1", 2, adminOnly)
	if store.Bool(rows[0]["can_approve"]) || !store.Bool(rows[0]["can_reject"]) || !store.Bool(rows[0]["require_admin_approval"]) || rows[0]["review_reason"] != "需要平台管理员批准；你可以拒绝" {
		t.Fatal("admin-only records must remain rejectable", rows)
	}
	rows = f.page(reviewer, "/api/deployments?attention=approvals&limit=1&offset=1", 2, regular)
	if !store.Bool(rows[0]["can_approve"]) || store.Int(rows[0]["approval_count"]) != 1 || store.Int(rows[0]["required_approvals"]) != 3 {
		t.Fatal("approval projection changed", rows)
	}
	for _, key := range []string{"namespace_policy", "needs_reconciliation"} {
		if _, exposed := rows[0][key]; exposed {
			t.Fatal("internal field exposed", key)
		}
	}
	f.update("users", other.id, store.Row{"enabled": false})
	rows = f.page(reviewer, "/api/deployments?attention=approvals&limit=1&offset=1", 2, regular)
	if store.Int(rows[0]["approval_count"]) != 0 {
		t.Fatal("disabled approver must not count", rows)
	}
	f.update("namespaces", a.namespace, store.Row{"tier": "prod"})
	f.page(reviewer, "/api/deployments?attention=approvals", 0)
	f.grant(reviewer, "namespace", a.namespace, "production.approve")
	f.pages(reviewer, "/api/deployments?attention=approvals", adminOnly, regular)
}

func TestWorkspaceSQLPaginationHistoricalRelationships(t *testing.T) {
	f := newWorkspaceListFixture(t)
	for _, table := range []string{"services", "apps", "projects", "namespaces", "clusters", "environments"} {
		t.Run(table, func(t *testing.T) {
			sub := *f
			sub.t = t
			f := &sub
			c := f.scope(table)
			legacy := f.job(c, nil)
			erp := f.job(c, store.Row{"build_profile": "erp", "environment_id": c.environment})
			deployment := f.deployment(c, nil)
			id := map[string]int64{"services": c.service, "apps": c.app, "projects": c.project, "namespaces": c.namespace, "clusters": c.cluster, "environments": c.environment}[table]
			f.update(table, id, store.Row{"deleted_at": now()})
			project := "project_id=" + store.String(c.project)
			environment := "environment_id=" + store.String(c.environment)
			f.pages(f.admin, "/api/jobs?"+project, erp, legacy)
			f.pages(f.admin, "/api/jobs?"+environment, erp)
			f.pages(f.admin, "/api/jobs?service_id="+store.String(c.service))
			f.pages(f.admin, "/api/deployments?"+project+"&"+environment, deployment)
		})
	}
	c := f.scope("orphan")
	legacy := f.deployment(c, store.Row{"service_id": nil, "namespace_id": nil, "app_id": nil, "created_by": nil, "app_name": "Historical-Snapshot"})
	missing := f.deployment(c, store.Row{"service_id": 999999, "namespace_id": 999999})
	projectReader := f.user("pagination-history-reader")
	f.grant(projectReader, "project", c.project, "deploy.view")
	f.pages(projectReader, "/api/deployments", missing, legacy)
	f.pages(projectReader, "/api/deployments?q=historical-snapshot", legacy)
	f.pages(projectReader, "/api/deployments?environment_id="+store.String(c.environment))
	f.pages(projectReader, "/api/deployments?attention=mine")
}
