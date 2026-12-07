package server

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// “进行中”的状态集合：列表筛选与工作台计数共用，须与 DESIGN §7.3、§8.3 的状态机一致。
var (
	activeJobStatuses        = []string{"uploading", "queued", "running"}
	activeDeploymentStatuses = []string{"queued", "applying", "verifying"}
)

func sqlStatusList(statuses []string) string {
	return "('" + strings.Join(statuses, "','") + "')"
}

// Read models share exactly the same scope and search rules across lists and the
// workbench. Authorization is applied before filtering, counting or pagination.
const serviceSelect = `SELECT s.*,ac.version AS config_artifact_version,ac.digest AS config_artifact_digest,r.spec_json,r.workload_template_version_id,r.workload_parameters,r.number AS revision,dr.number AS deployed_revision,
 p.name AS project_name,a.name AS app_name,a.origin_du AS app_origin_du,a.real_du_name AS app_real_du_name,n.name AS namespace_name,
 COALESCE(n.environment_id,s.environment_id) AS environment_id,n.cluster_id,n.tier,c.name AS cluster_name,e.name AS environment_name,
 e.config_delivery_profile AS env_config_delivery_profile,e.arch AS env_arch,e.slice AS env_slice,e.docker_env AS env_docker_env,
 d.id AS latest_deployment_id,d.status AS deployment_status,d.image AS latest_image
 FROM services s LEFT JOIN app_config_artifacts ac ON ac.id=s.config_artifact_version_id LEFT JOIN service_revisions r ON r.id=s.current_revision_id
 LEFT JOIN service_revisions dr ON dr.id=s.deployed_revision_id
 JOIN projects p ON p.id=s.project_id AND p.deleted_at IS NULL JOIN apps a ON a.id=s.app_id AND a.project_id=p.id AND a.deleted_at IS NULL
 JOIN namespaces n ON n.id=s.namespace_id AND n.deleted_at IS NULL
  AND (n.environment_id IS NULL OR EXISTS(SELECT 1 FROM environments active_env WHERE active_env.id=n.environment_id AND active_env.deleted_at IS NULL))
 JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
 LEFT JOIN environments e ON e.id=COALESCE(n.environment_id,s.environment_id) AND e.deleted_at IS NULL
 LEFT JOIN deployments d ON d.id=(SELECT MAX(x.id) FROM deployments x WHERE x.service_id=s.id)`

const deploymentSelect = `SELECT d.*,se.name AS service_name,p.name AS project_name,
 n.name AS namespace_name,n.environment_id,CASE WHEN e.tier='prod' THEN e.tier ELSE n.tier END AS tier,n.policy_json AS namespace_policy,
 e.name AS environment_name,c.name AS cluster_name,rg.name AS registry_name,cp.version AS cluster_version,
 (SELECT COUNT(*) FROM approvals x JOIN users u ON u.id=x.approver_id WHERE x.deployment_id=d.id AND x.decision='approved' AND u.enabled=TRUE AND u.must_change_password=FALSE AND u.deleted_at IS NULL) AS approval_count,
 (SELECT COUNT(*) FROM approvals x WHERE x.deployment_id=d.id AND x.approver_id=$1) AS reviewed_by_me,
 ` + releaseNeedsReconciliation + ` AS needs_reconciliation
 FROM deployments d LEFT JOIN services se ON se.id=d.service_id
 LEFT JOIN projects p ON p.id=d.project_id LEFT JOIN namespaces n ON n.id=d.namespace_id
 LEFT JOIN environments e ON e.id=n.environment_id LEFT JOIN clusters c ON c.id=n.cluster_id LEFT JOIN resources rg ON rg.id=d.registry_id LEFT JOIN deployment_cluster_snapshots cp ON cp.deployment_id=d.id`

// Keep only relationship predicates when resolving cross-entity membership.
func contextRequest(q *Request) *Request {
	copyQ := *q
	copyQ.R = q.R.Clone(q.Context())
	values := copyQ.R.URL.Query()
	for key := range values {
		if key != "project_id" && key != "app_id" && key != "service_id" && key != "namespace_id" && key != "environment_id" {
			values.Del(key)
		}
	}
	copyQ.R.URL.RawQuery = values.Encode()
	return &copyQ
}
func matchContext(q *Request, r store.Row, keys ...string) bool {
	for _, key := range keys {
		if id := q.Int(key); id > 0 && id != store.Int(r[key]) {
			return false
		}
	}
	return true
}
func matchSearch(q *Request, r store.Row, keys ...string) bool {
	needle := strings.ToLower(strings.TrimSpace(q.R.URL.Query().Get("q")))
	if needle == "" {
		return true
	}
	parts := []string{}
	for _, key := range keys {
		parts = append(parts, store.String(r[key]))
	}
	return strings.Contains(strings.ToLower(strings.Join(parts, " ")), needle)
}
func (s *Server) visibleServices(q *Request) ([]store.Row, error) {
	where := []string{"s.deleted_at IS NULL"}
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + fmt.Sprint(len(args))
	}
	if id := q.Int("project_id"); id > 0 {
		where = append(where, "s.project_id="+arg(id))
	}
	if id := q.Int("app_id"); id > 0 {
		where = append(where, "s.app_id="+arg(id))
	}
	if id := q.Int("namespace_id"); id > 0 {
		where = append(where, "s.namespace_id="+arg(id))
	}
	if id := q.Int("environment_id"); id > 0 {
		where = append(where, "n.environment_id="+arg(id))
	}
	if id := q.Int("service_id"); id > 0 {
		where = append(where, "s.id="+arg(id))
	}
	order := "s.id DESC"
	if q.R.URL.Query().Get("order") == "hierarchy" {
		order = "p.name,p.id,a.name,a.id,s.name,s.id"
	}
	rows, err := s.DB.Query(q.Context(), serviceSelect+" WHERE "+strings.Join(where, " AND ")+" ORDER BY "+order, args...)
	if err != nil {
		return nil, err
	}
	displayNames, err := s.appDisplayNames(q.Context())
	if err != nil {
		return nil, err
	}
	out := []store.Row{}
	for _, r := range rows {
		if name := displayNames[store.Int(r["app_id"])]; name != "" {
			r["app_display_name"] = name
		}
		if !s.serviceAllowed(q, r, "view") || !matchContext(q, r, "project_id", "app_id", "namespace_id", "environment_id") || !matchSearch(q, r, "name", "project_name", "app_name", "app_display_name", "namespace_name", "environment_name") {
			continue
		}
		if id := q.Int("service_id"); id > 0 && id != store.Int(r["id"]) {
			continue
		}
		r["spec"] = store.Object(r["spec_json"])
		delete(r, "spec_json")
		// Only a released unit can have unreleased changes; a unit never released simply has no release yet.
		r["config_pending"] = store.Int(r["deployed_revision_id"]) > 0 && store.Int(r["current_revision_id"]) != store.Int(r["deployed_revision_id"])
		out = append(out, s.serviceView(q, r))
	}
	return out, nil
}

const jobListSelect = `SELECT j.id,j.project_id,j.app_id,j.app_name,j.repository,j.requested_mode,j.requested_tag,j.requested_base_tag,
 j.mode,j.prev_tag,j.base_tag,j.base_image,j.new_tag,j.image,j.digest,j.status,j.step,j.operator,j.remark,j.files,j.notes,
 j.error,j.created_by,j.created_at,j.started_at,j.finished_at,j.registry_version,j.registry_id,j.build_profile,
 j.environment_id,j.environment_name,j.environment_version,j.platform,j.destination_repo,j.root_base_image,j.root_base_digest,
 j.base_job_id,j.base_registry_id,j.base_registry_version,j.base_registry_name,j.target_registry_name,j.cancel_requested,
 p.name AS project_name FROM jobs j LEFT JOIN projects p ON p.id=j.project_id`

// workspaceScopeSQL mirrors Principal.In: only the requested permission grants
// global access; otherwise check that permission in the specified scope map.
func workspaceScopeSQL(q *Request, scope, column, permission string, arg func(any) string) string {
	if q.User.Can(permission) {
		return "TRUE"
	}
	grants := q.User.Projects
	if scope == "namespace" {
		grants = q.User.Namespaces
	}
	ids := []int64{}
	for id, permissions := range grants {
		if permissions[permission] {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return "FALSE"
	}
	slices.Sort(ids)
	params := make([]string, 0, len(ids))
	for _, id := range ids {
		params = append(params, arg(id))
	}
	return column + " IN (" + strings.Join(params, ",") + ")"
}

// productionVisibleSQL keeps out the rows of production namespaces (or environments) the account may not see; a row
// without a namespace (or environment) stays.
func productionVisibleSQL(q *Request, scope, column string, arg func(any) string) string {
	hidden := q.User.HiddenProduction(scope)
	if len(hidden) == 0 {
		return "TRUE"
	}
	params := make([]string, 0, len(hidden))
	for _, id := range hidden {
		params = append(params, arg(id))
	}
	return "(" + column + " IS NULL OR " + column + " NOT IN (" + strings.Join(params, ",") + "))"
}

// releaseVisible reports whether an account may see one release: a release view grant on its namespace or project,
// and the namespace is not a production one the account may not see.
func releaseVisible(q *Request, r store.Row) bool {
	nid := store.Int(r["namespace_id"])
	return q.User.SeesProduction("namespace", nid) &&
		(q.User.In("namespace", nid, "deploy.view") || q.User.In("project", store.Int(r["project_id"]), "deploy.view"))
}

// releaseScopeSQL extends workspaceScopeSQL over the releases themselves: a grant limited to some applications or
// projects in a namespace covers that namespace's releases of those applications only (Principal.ForApp).
func releaseScopeSQL(q *Request, permission string, arg func(any) string) string {
	clause := workspaceScopeSQL(q, "namespace", "d.namespace_id", permission, arg)
	if clause == "TRUE" {
		return clause
	}
	limited := q.User.LimitedApps(permission)
	namespaces := make([]int64, 0, len(limited))
	for nid := range limited {
		namespaces = append(namespaces, nid)
	}
	slices.Sort(namespaces)
	parts := []string{clause}
	list := func(column string, ids []int64) string {
		params := make([]string, 0, len(ids))
		for _, id := range ids {
			params = append(params, arg(id))
		}
		return column + " IN (" + strings.Join(params, ",") + ")"
	}
	for _, nid := range namespaces {
		pair := limited[nid]
		var match []string
		if len(pair[0]) > 0 {
			match = append(match, list("d.app_id", pair[0]))
		}
		if len(pair[1]) > 0 {
			match = append(match, list("d.project_id", pair[1]))
		}
		if len(match) > 0 {
			parts = append(parts, "(d.namespace_id="+arg(nid)+" AND ("+strings.Join(match, " OR ")+"))")
		}
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// Match the joined text used by matchSearch, including spaces for NULL fields
// and literal %, _ and backslashes. All expressions are server-owned SQL.
func workspaceSearchSQL(q *Request, arg func(any) string, columns ...string) string {
	needle := strings.ToLower(strings.TrimSpace(q.R.URL.Query().Get("q")))
	if needle == "" {
		return "TRUE"
	}
	if !utf8.ValidString(needle) || strings.ContainsRune(needle, 0) {
		return "FALSE" // Database text cannot contain these search strings.
	}
	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		parts = append(parts, "COALESCE(CAST("+column+" AS TEXT),'')")
	}
	return "POSITION(" + arg(needle) + " IN LOWER(" + strings.Join(parts, " || ' ' || ") + "))>0"
}

// The API pages in SQL; the overview still consumes all matching rows for its
// counts. COUNT uses the exact same relation and predicates as the page, even
// when the requested offset is past the last row.
func (s *Server) workspaceList(q *Request, query, order string, args []any, paginated bool) ([]store.Row, int64, error) {
	var total int64
	if paginated {
		count, err := s.DB.One(q.Context(), "SELECT COUNT(*) AS n FROM ("+query+") visible", args...)
		if err != nil {
			return nil, 0, err
		}
		total = store.Int(count["n"])
	}
	query += " ORDER BY " + order
	if paginated {
		limit, offset := pagination(q)
		query += fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
		args = append(args, limit, offset)
	}
	rows, err := s.DB.Query(q.Context(), query, args...)
	if !paginated {
		total = int64(len(rows))
	}
	return rows, total, err
}

func (s *Server) visibleJobs(q *Request, paginated bool) ([]store.Row, int64, error) {
	where := []string{}
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + fmt.Sprint(len(args))
	}
	where = append(where, workspaceScopeSQL(q, "project", "j.project_id", "job.view", arg))
	// Builds for a production environment the account may not see stay hidden, except from those who build production
	// images for the project.
	if clause := productionVisibleSQL(q, "environment", "j.environment_id", arg); clause != "TRUE" {
		where = append(where, "("+clause+" OR "+workspaceScopeSQL(q, "project", "j.project_id", "production.build", arg)+")")
	}
	if id := q.Int("project_id"); id > 0 {
		where = append(where, "j.project_id="+arg(id))
	}
	if id := q.Int("app_id"); id > 0 {
		where = append(where, "j.app_id="+arg(id))
	}
	if st := q.R.URL.Query().Get("status"); st != "" {
		if st == "active" {
			where = append(where, "j.status IN "+sqlStatusList(activeJobStatuses))
		} else {
			where = append(where, "j.status="+arg(st))
		}
	}
	if q.R.URL.Query().Get("mine") == "true" {
		where = append(where, "j.created_by="+arg(q.User.ID()))
	}
	where = append(where, workspaceSearchSQL(q, arg, "j.id", "j.app_name", "p.name", "j.environment_name", "j.new_tag", "j.image", "j.operator", "j.remark"))
	env := q.Int("environment_id")
	hasServiceScope := q.Int("namespace_id") > 0 || q.Int("service_id") > 0
	if env > 0 || hasServiceScope {
		erp := arg(buildengine.ERPProfile)
		if env > 0 {
			where = append(where, "(j.build_profile<>"+erp+" OR j.environment_id="+arg(env)+")")
		}
		// Same active relationships as serviceSelect, and the same OR as
		// serviceAllowed(view). EXISTS avoids duplicates for apps with many services.
		serviceWhere := []string{"s.deleted_at IS NULL", "s.app_id=j.app_id",
			"(" + workspaceScopeSQL(q, "namespace", "s.namespace_id", "namespace.view", arg) + " OR " + workspaceScopeSQL(q, "project", "s.project_id", "app.view", arg) + ")",
			productionVisibleSQL(q, "namespace", "s.namespace_id", arg)}
		for _, filter := range []struct{ key, column string }{
			{"project_id", "s.project_id"}, {"app_id", "s.app_id"}, {"namespace_id", "s.namespace_id"}, {"service_id", "s.id"}, {"environment_id", "n.environment_id"},
		} {
			if id := q.Int(filter.key); id > 0 {
				serviceWhere = append(serviceWhere, filter.column+"="+arg(id))
			}
		}
		if hasServiceScope {
			// Historical unbound jobs/services both use environment 0 in Go.
			serviceWhere = append(serviceWhere, "(j.build_profile<>"+erp+" OR COALESCE(n.environment_id,0)=COALESCE(j.environment_id,0))")
		}
		membership := `EXISTS(SELECT 1 FROM services s
			JOIN projects p ON p.id=s.project_id AND p.deleted_at IS NULL
			JOIN apps a ON a.id=s.app_id AND a.project_id=p.id AND a.deleted_at IS NULL
			JOIN namespaces n ON n.id=s.namespace_id AND n.deleted_at IS NULL
			 AND (n.environment_id IS NULL OR EXISTS(SELECT 1 FROM environments active_env WHERE active_env.id=n.environment_id AND active_env.deleted_at IS NULL))
			JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
			WHERE ` + strings.Join(serviceWhere, " AND ") + ")"
		if !hasServiceScope {
			// ERP environment snapshots remain searchable without a live service.
			membership = "(j.build_profile=" + erp + " OR " + membership + ")"
		}
		where = append(where, membership)
	}
	rows, total, err := s.workspaceList(q, jobListSelect+" WHERE "+strings.Join(where, " AND "), "j.id DESC", args, paginated)
	for _, r := range rows {
		hideBuildInputs(q, r)
	}
	return rows, total, err
}
func (s *Server) deploymentView(q *Request, r store.Row) store.Row {
	policy := delivery.Policy(store.Object(r["namespace_policy"]))
	snapshot := store.Object(r["policy_snapshot"])
	at := releaseRequestedAt(r)
	required := delivery.RequiredApprovalsAt(policy, store.String(r["tier"]), at)
	if n := delivery.RequiredApprovalsAt(snapshot, store.String(r["environment"]), at); n > required {
		required = n
	}
	admin := store.Bool(policy["require_admin_approval"]) || store.Bool(snapshot["require_admin_approval"])
	reason := ""
	switch {
	case r["status"] != "pending_approval":
		reason = "此发布已不处于待审批状态"
	case store.Int(r["created_by"]) == q.User.ID():
		reason = "提交人不能审批自己的发布"
	case (r["tier"] == "prod" || r["environment"] == "prod" || q.User.ProductionNamespaces[store.Int(r["namespace_id"])]) && !q.User.ForApp(store.Int(r["namespace_id"]), store.Int(r["app_id"]), store.Int(r["project_id"]), "production.approve", ""):
		reason = "需要此命名空间（或此应用）的生产发布审批权限"
	case !q.User.ForApp(store.Int(r["namespace_id"]), store.Int(r["app_id"]), store.Int(r["project_id"]), "deploy.approve", r["environment"]):
		reason = "没有此命名空间或此应用的审批权限"
	case store.Int(r["reviewed_by_me"]) > 0:
		reason = "你已处理此发布，等待其他审批人"
	}
	r["can_reject"] = reason == ""
	r["can_approve"] = reason == "" && (!admin || q.User.Can("platform.admin"))
	if reason == "" && admin && !q.User.Can("platform.admin") {
		reason = "需要平台管理员批准；你可以拒绝"
	}
	r["review_reason"] = reason
	r["require_admin_approval"] = admin
	r["required_approvals"] = required
	r["approval_waived"] = store.Bool(snapshot["approval_waived"])
	r["can_cancel"] = deploymentCancelOwner(q, r) && deploymentCanCancel(r)
	delete(r, "needs_reconciliation")
	delete(r, "namespace_policy")
	if !q.User.Can("platform.admin") {
		delete(r, "policy_snapshot")
		delete(r, "config_artifact")
	}
	return r
}
func (s *Server) visibleDeployments(q *Request, paginated bool) ([]store.Row, int64, error) {
	if !s.current().General.DeployEnabled {
		return []store.Row{}, 0, nil
	}
	where := []string{}
	args := []any{q.User.ID()}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + fmt.Sprint(len(args))
	}
	where = append(where, "("+workspaceScopeSQL(q, "namespace", "d.namespace_id", "deploy.view", arg)+" OR "+workspaceScopeSQL(q, "project", "d.project_id", "deploy.view", arg)+")",
		productionVisibleSQL(q, "namespace", "d.namespace_id", arg))
	if id := q.Int("project_id"); id > 0 {
		where = append(where, "d.project_id="+arg(id))
	}
	if id := q.Int("app_id"); id > 0 {
		where = append(where, "d.app_id="+arg(id))
	}
	if id := q.Int("service_id"); id > 0 {
		where = append(where, "d.service_id="+arg(id))
	}
	if id := q.Int("namespace_id"); id > 0 {
		where = append(where, "d.namespace_id="+arg(id))
	}
	if id := q.Int("environment_id"); id > 0 {
		where = append(where, "n.environment_id="+arg(id))
	}
	if id := q.Int("job_id"); id > 0 {
		where = append(where, "d.job_id="+arg(id))
	}
	if st := q.R.URL.Query().Get("status"); st != "" {
		if st == "active" {
			where = append(where, "d.status IN "+sqlStatusList(activeDeploymentStatuses))
		} else {
			where = append(where, "d.status="+arg(st))
		}
	}
	where = append(where, workspaceSearchSQL(q, arg, "d.id", "se.name", "p.name", "d.app_name", "n.name", "e.name", "d.image", "d.operator"))
	switch q.R.URL.Query().Get("attention") {
	case "approvals":
		// Admin-only approval still permits rejection by namespace approvers,
		// so this is the union of deploymentView's can_approve and can_reject.
		where = append(where, "d.status='pending_approval'", "d.created_by<>$1",
			releaseScopeSQL(q, "deploy.approve", arg),
			"(COALESCE(d.environment,'')<>'prod' AND COALESCE(n.tier,'')<>'prod' AND COALESCE(e.tier,'')<>'prod' OR "+releaseScopeSQL(q, "production.approve", arg)+")",
			"NOT EXISTS(SELECT 1 FROM approvals x WHERE x.deployment_id=d.id AND x.approver_id=$1)")
	case "mine":
		where = append(where, "d.created_by=$1")
	case "reviewed":
		where = append(where, "EXISTS(SELECT 1 FROM approvals x WHERE x.deployment_id=d.id AND x.approver_id=$1)")
	case "exceptions":
		where = append(where, "d.status IN ('failed','unknown','rejected')")
	}
	order := "d.id DESC"
	if q.R.URL.Query().Get("order") == "hierarchy" {
		order = "p.name,d.project_id,d.app_name,d.app_id,COALESCE(se.name,d.target_name),d.service_id,d.id DESC"
	}
	rows, total, err := s.workspaceList(q, deploymentSelect+" WHERE "+strings.Join(where, " AND "), order, args, paginated)
	for _, r := range rows {
		s.deploymentView(q, r)
	}
	return rows, total, err
}

// Context contains only identifiers and display names, never credentials,
// configuration values or unrelated entities outside the principal's scope.
func (s *Server) workspaceContext(q *Request) (store.Row, error) {
	out := store.Row{}
	envHasVisibleNamespace := map[int64]bool{}
	for _, kind := range []string{"projects", "apps", "namespaces", "environments"} {
		query := "SELECT id,name FROM " + kind + " WHERE deleted_at IS NULL ORDER BY name,id"
		if kind == "environments" {
			query = "SELECT id,name,tier FROM environments WHERE deleted_at IS NULL ORDER BY name,id"
		}
		if kind == "apps" {
			query = "SELECT id,name,project_id,data FROM apps WHERE deleted_at IS NULL ORDER BY name,id"
		}
		if kind == "namespaces" {
			query = "SELECT n.id,n.name,n.environment_id,n.cluster_id,n.tier,c.name AS cluster_name FROM namespaces n JOIN clusters c ON c.id=n.cluster_id WHERE n.deleted_at IS NULL ORDER BY n.name,n.id"
		}
		rows, e := s.DB.Query(q.Context(), query)
		if e != nil {
			return nil, e
		}
		items := []store.Row{}
		for _, r := range rows {
			visible := false
			switch kind {
			case "projects":
				visible = q.User.In("project", store.Int(r["id"]), "project.view")
			case "apps":
				visible = q.User.In("project", store.Int(r["project_id"]), "app.view")
			case "namespaces":
				visible = q.User.In("namespace", store.Int(r["id"]), "namespace.view")
				if visible && store.Int(r["environment_id"]) > 0 {
					envHasVisibleNamespace[store.Int(r["environment_id"])] = true
				}
			case "environments":
				id := store.Int(r["id"])
				visible = q.User.SeesProduction("environment", id) && (globalEnvironmentVisible(q.User, r["tier"]) || envHasVisibleNamespace[id])
				delete(r, "tier")
			}
			if visible {
				if kind == "apps" {
					if name := appDisplayName(store.Object(r["data"])); name != "" {
						r["display_name"] = name
					}
					delete(r, "data")
				}
				items = append(items, r)
			}
		}
		out[kind] = items
	}
	links, e := s.DB.Query(q.Context(), "SELECT project_id,namespace_id FROM project_namespaces")
	if e != nil {
		return nil, e
	}
	allowed := []store.Row{}
	for _, r := range links {
		if q.User.In("project", store.Int(r["project_id"]), "project.view") && q.User.In("namespace", store.Int(r["namespace_id"]), "namespace.view") {
			allowed = append(allowed, r)
		}
	}
	out["project_namespaces"] = allowed
	services, e := s.visibleServices(q)
	if e != nil {
		return nil, e
	}
	items := []store.Row{}
	for _, r := range services {
		item := store.Row{}
		for _, key := range []string{"id", "name", "project_id", "app_id", "namespace_id", "environment_id", "project_name", "app_name", "namespace_name", "environment_name", "permissions"} {
			item[key] = r[key]
		}
		items = append(items, item)
	}
	out["services"] = items
	addIdentity := func(kind string, id int64, name any, extra store.Row) {
		if id < 1 {
			return
		}
		rows := out[kind].([]store.Row)
		for _, r := range rows {
			if store.Int(r["id"]) == id {
				return
			}
		}
		r := store.Row{"id": id, "name": name}
		for k, v := range extra {
			r[k] = v
		}
		out[kind] = append(rows, r)
	}
	for _, svc := range items {
		addIdentity("projects", store.Int(svc["project_id"]), svc["project_name"], nil)
		addIdentity("apps", store.Int(svc["app_id"]), svc["app_name"], store.Row{"project_id": svc["project_id"]})
		addIdentity("environments", store.Int(svc["environment_id"]), svc["environment_name"], nil)
	}
	return out, nil
}
func (s *Server) workspaceRoutes() {
	s.Handle("GET", "/api/product-tree", "authenticated", false, false, s.productTree)
	s.Handle("GET", "/api/workspace/context", "authenticated", false, false, func(q *Request) (any, error) { return s.workspaceContext(q) })
	s.Handle("GET", "/api/workspace/search", "authenticated", false, false, s.workspaceSearch)
	s.Handle("GET", "/api/workspace/overview", "authenticated", false, false, func(q *Request) (any, error) {
		ctx, e := s.workspaceContext(q)
		if e != nil {
			return nil, e
		}
		jobs, _, e := s.visibleJobs(q, false)
		if e != nil {
			return nil, e
		}
		deployments, _, e := s.visibleDeployments(q, false)
		if e != nil {
			return nil, e
		}
		counts := store.Row{"projects": 0, "apps": 0, "services": len(ctx["services"].([]store.Row)), "active_builds": 0, "failed_builds": 0, "pending_approvals": 0, "active_releases": 0, "failed_releases": 0}
		projectSet, appSet := map[int64]bool{}, map[int64]bool{}
		for _, svc := range ctx["services"].([]store.Row) {
			projectSet[store.Int(svc["project_id"])] = true
			appSet[store.Int(svc["app_id"])] = true
		}
		if eid := q.Int("environment_id"); eid > 0 {
			namespaces := map[int64]bool{}
			for _, n := range ctx["namespaces"].([]store.Row) {
				if store.Int(n["environment_id"]) == eid {
					namespaces[store.Int(n["id"])] = true
				}
			}
			for _, link := range ctx["project_namespaces"].([]store.Row) {
				if namespaces[store.Int(link["namespace_id"])] {
					projectSet[store.Int(link["project_id"])] = true
				}
			}
		}
		for _, p := range ctx["projects"].([]store.Row) {
			if (q.Int("project_id") == 0 || q.Int("project_id") == store.Int(p["id"])) && (q.Int("environment_id") == 0 || projectSet[store.Int(p["id"])]) {
				counts["projects"] = store.Int(counts["projects"]) + 1
			}
		}
		for _, a := range ctx["apps"].([]store.Row) {
			if matchContext(q, a, "project_id") && (q.Int("app_id") == 0 || q.Int("app_id") == store.Int(a["id"])) && (q.Int("environment_id") == 0 || appSet[store.Int(a["id"])]) {
				counts["apps"] = store.Int(counts["apps"]) + 1
			}
		}
		approvals := []store.Row{}
		for _, j := range jobs {
			if slices.Contains(activeJobStatuses, store.String(j["status"])) {
				counts["active_builds"] = store.Int(counts["active_builds"]) + 1
			}
			if j["status"] == "failed" {
				counts["failed_builds"] = store.Int(counts["failed_builds"]) + 1
			}
		}
		for _, d := range deployments {
			if store.Bool(d["can_approve"]) || store.Bool(d["can_reject"]) {
				approvals = append(approvals, d)
			}
			switch status := store.String(d["status"]); {
			case slices.Contains(activeDeploymentStatuses, status):
				counts["active_releases"] = store.Int(counts["active_releases"]) + 1
			case status == "failed" || status == "unknown" || status == "rejected":
				counts["failed_releases"] = store.Int(counts["failed_releases"]) + 1
			}
		}
		counts["pending_approvals"] = len(approvals)
		recent := func(rows []store.Row) []store.Row {
			if len(rows) > 6 {
				return rows[:6]
			}
			return rows
		}
		return store.Row{"counts": counts, "jobs": recent(jobs), "deployments": recent(deployments), "approvals": recent(approvals), "deploy_enabled": s.current().General.DeployEnabled}, nil
	})
}

func (s *Server) visibleResources(q *Request) ([]store.Row, error) {
	rows, e := s.DB.Query(q.Context(), "SELECT r.*,v.attributes,v.number AS version,e.name AS environment_name,n.name AS namespace_name,n.environment_id AS namespace_environment_id FROM resources r LEFT JOIN resource_versions v ON r.current_version_id=v.id LEFT JOIN environments e ON r.scope_type='environment' AND e.id=r.scope_id LEFT JOIN namespaces n ON r.scope_type='namespace' AND n.id=r.scope_id WHERE r.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM registry_connections rc WHERE rc.resource_id=r.id AND (rc.status='draft' OR rc.enabled=FALSE)) ORDER BY r.id DESC")
	if e != nil {
		return nil, e
	}
	services, e := s.visibleServices(contextRequest(q))
	if e != nil {
		return nil, e
	}
	serviceIndex := map[int64]store.Row{}
	for _, svc := range services {
		serviceIndex[store.Int(svc["id"])] = svc
	}
	bindings, e := s.DB.Query(q.Context(), "SELECT service_id,resource_id FROM service_resource_bindings")
	if e != nil {
		return nil, e
	}
	usage := map[int64][]store.Row{}
	for _, b := range bindings {
		if svc := serviceIndex[store.Int(b["service_id"])]; svc != nil {
			usage[store.Int(b["resource_id"])] = append(usage[store.Int(b["resource_id"])], store.Row{"id": svc["id"], "name": svc["name"], "app_id": svc["app_id"], "app_name": svc["app_name"], "project_id": svc["project_id"], "project_name": svc["project_name"], "environment_name": svc["environment_name"], "environment_id": svc["environment_id"], "namespace_name": svc["namespace_name"]})
		}
	}
	appUsage := map[int64][]store.Row{}
	if env := q.Int("environment_id"); env > 0 && q.Int("service_id") == 0 {
		links, err := s.DB.Query(q.Context(), `SELECT c.bindings,a.id AS app_id,a.name AS app_name,p.id AS project_id,p.name AS project_name
			FROM environment_catalog c JOIN apps a ON a.id=c.app_id AND a.deleted_at IS NULL JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL
			WHERE c.environment_id=$1 AND c.category='architecture' AND c.enabled=TRUE AND c.deleted_at IS NULL AND c.bindings<>'[]' ORDER BY p.name,a.name,c.id`, env)
		if err != nil {
			return nil, err
		}
		seen := map[[2]int64]bool{}
		for _, app := range links {
			if !q.User.In("project", store.Int(app["project_id"]), "app.view") || !matchContext(q, app, "project_id", "app_id") {
				continue
			}
			for _, raw := range store.Array(app["bindings"]) {
				pin := store.Object(raw)
				id := store.Int(pin["id"])
				pair := [2]int64{id, store.Int(app["app_id"])}
				if delivery.ResourceTypes[store.String(pin["type"])] == nil || seen[pair] {
					continue
				}
				seen[pair] = true
				appUsage[id] = append(appUsage[id], store.Row{"project_id": app["project_id"], "project_name": app["project_name"], "app_id": app["app_id"], "app_name": app["app_name"]})
			}
		}
	}
	var target store.Row
	if id := q.Int("available_for_service_id"); id > 0 {
		target, e = s.service(q.Context(), id)
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, target, "view") {
			return nil, missing()
		}
	}
	out := []store.Row{}
	for _, r := range rows {
		// Kafka and Nginx resources registered before 2026-12-07 are not part of the 资源台账 (and its exports).
		if delivery.RetiredResourceType(store.String(r["type"])) {
			continue
		}
		if !s.resourceAllowed(q, r, false) || !matchSearch(q, r, "name", "description", "type", "environment_name", "namespace_name") {
			continue
		}
		if t := q.R.URL.Query().Get("type"); t != "" && t != store.String(r["type"]) {
			continue
		}
		if sc := q.R.URL.Query().Get("scope_type"); sc != "" && (sc != store.String(r["scope_type"]) || q.Int("scope_id") != store.Int(r["scope_id"])) {
			continue
		}
		scoped := func(nid, eid int64) bool {
			return r["scope_type"] == "platform" || (r["scope_type"] == "namespace" && store.Int(r["scope_id"]) == nid) || (r["scope_type"] == "environment" && store.Int(r["scope_id"]) == eid)
		}
		if target != nil && !scoped(store.Int(target["namespace_id"]), store.Int(target["environment_id"])) {
			continue
		}
		if eid := q.Int("environment_id"); eid > 0 && r["scope_type"] != "platform" && !(r["scope_type"] == "environment" && store.Int(r["scope_id"]) == eid) && !(r["scope_type"] == "namespace" && store.Int(r["namespace_environment_id"]) == eid) {
			continue
		}
		users := usage[store.Int(r["id"])]
		if users == nil {
			users = []store.Row{}
		}
		if (q.Int("project_id") > 0 || q.Int("app_id") > 0 || q.Int("service_id") > 0) && len(users) == 0 && len(appUsage[store.Int(r["id"])]) == 0 {
			continue
		}
		r = publicResource(r)
		r["bound_services"] = users
		r["bound_apps"] = appUsage[store.Int(r["id"])]
		switch r["scope_type"] {
		case "platform":
			r["scope_name"] = "平台共享"
		case "environment":
			r["scope_name"] = r["environment_name"]
		case "namespace":
			r["scope_name"] = r["namespace_name"]
		}
		out = append(out, r)
	}
	return out, nil
}
