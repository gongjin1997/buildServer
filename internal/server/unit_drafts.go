package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/store"
)

// Draft units: workloads observed in an offline CCE snapshot are registered as units of the environment, so the
// unit list matches what runs in the cluster before anyone can reach it online. A draft reserves its workload
// (nobody can register it twice), cannot be released, taken over or configured, and becomes an image-only unit
// once an online check confirms the workload: same UID, container present, not owned by another service.
const lifecycleDraft = "draft"

func (s *Server) unitDraftRoutes() {
	root := "/api/environments/{id}"
	s.Handle("GET", root+"/snapshot-units", "authenticated", false, false, func(q *Request) (any, error) { return s.snapshotUnits(q, false) })
	s.Handle("POST", root+"/snapshot-units", "service.create", false, false, func(q *Request) (any, error) { return s.snapshotUnits(q, true) })
	s.Handle("POST", root+"/units/{unit}/verify", "service.create", false, false, s.verifyDraftUnit)
}

// snapshotWorkload is one workload observed in a snapshot, resolved to this environment's projects and namespaces.
type snapshotWorkload struct {
	Namespace, Kind, Name, Container, UID, Image string
	NamespaceID, ProjectID, AppID                int64
	AppName                                      string
}

// unitDraftDecision reports whether a snapshot workload can become a draft unit. Workloads already registered,
// by unit name or by workload target, are kept; the caller decides from the reason why the rest are skipped.
func unitDraftDecision(w snapshotWorkload, assigned map[string]bool, existing []store.Row) (string, string) {
	if w.Kind != "Deployment" && w.Kind != "DaemonSet" {
		return "pending", "工作负载类型需逐单元确认"
	}
	if w.NamespaceID == 0 {
		return "pending", "命名空间不属于当前环境"
	}
	if w.AppID == 0 || w.ProjectID == 0 {
		return "pending", "应用尚未登记"
	}
	if w.Container == "" || !dnsName.MatchString(w.Name) || len(w.Name) > 63 {
		return "pending", "快照缺少可识别的工作负载或容器"
	}
	for _, r := range existing {
		if store.Int(r["namespace_id"]) != w.NamespaceID {
			continue
		}
		held := store.String(r["target_kind"]) == w.Kind && store.String(r["target_name"]) == w.Name
		if store.Bool(r["recycled"]) {
			// A unit in the recycle bin keeps its workload until it is restored or purged; registering would be refused.
			if held {
				return "pending", "原部署单元在回收站，恢复或彻底删除后可登记"
			}
			continue
		}
		if store.String(r["name"]) == w.Name || held {
			return "keep", "已登记为部署单元"
		}
	}
	if !assigned[fmt.Sprint(w.ProjectID, "/", w.NamespaceID)] {
		return "pending", "项目尚未分配该命名空间"
	}
	return "create", "登记为待核验部署单元；在线核验后可发布镜像"
}

// environmentUnitTargets lists the units of an environment with their workload targets, for duplicate checks.
func environmentUnitTargets(ctx context.Context, db store.Queryer, env int64) ([]store.Row, error) {
	return store.Query(ctx, db, `SELECT s.id,s.name,s.namespace_id,t.kind AS target_kind,t.name AS target_name
		FROM services s JOIN namespaces n ON n.id=s.namespace_id LEFT JOIN workload_targets t ON t.service_id=s.id
		WHERE n.environment_id=$1 AND s.deleted_at IS NULL ORDER BY s.id`, env)
}

// recycledUnitTargets lists the workloads still held by units of the environment that sit in the recycle bin.
// reserveTarget refuses them, so the plan must not offer them for registration.
func recycledUnitTargets(ctx context.Context, db store.Queryer, env int64) ([]store.Row, error) {
	return store.Query(ctx, db, `SELECT s.id,s.name,t.namespace_id,t.kind AS target_kind,t.name AS target_name,TRUE AS recycled
		FROM workload_targets t JOIN services s ON s.id=t.service_id JOIN namespaces n ON n.id=t.namespace_id
		WHERE n.environment_id=$1 AND s.deleted_at IS NOT NULL ORDER BY s.id`, env)
}

// insertDraftUnit registers one snapshot workload as a draft unit and reserves its workload target.
func (s *Server) insertDraftUnit(ctx context.Context, tx *sql.Tx, actor, env int64, w snapshotWorkload) (int64, error) {
	if err := lockServiceParents(ctx, tx, w.ProjectID, w.AppID, w.NamespaceID); err != nil {
		return 0, err
	}
	target := store.Row{"kind": w.Kind, "name": w.Name, "container": w.Container, "uid": w.UID}
	if image := strings.TrimSpace(w.Image); image != "" {
		target["image"] = image
		host, org, repo, _ := parseContainerImage(image)
		if host != "" {
			target["registry_host"] = host
		}
		if org != "" && registryOrganization.MatchString(org) {
			target["organization"] = org
		}
		if repo != "" {
			target["repository"] = repo
		}
	}
	id, err := store.Insert(ctx, tx, "services", store.Row{"name": w.Name, "project_id": w.ProjectID, "app_id": w.AppID, "namespace_id": w.NamespaceID,
		"environment_id": env, "environment_bound": true, "lifecycle_mode": lifecycleDraft, "created_at": now(), "updated_at": now()})
	if err != nil {
		return 0, err
	}
	if err = s.reserveTarget(ctx, tx, id, w.NamespaceID, w.Kind, w.Name, w.Container, w.UID, "image_only"); err != nil {
		return 0, err
	}
	if err = followAppArtifact(ctx, tx, id); err != nil {
		return 0, err
	}
	rev, err := store.Insert(ctx, tx, "service_revisions", store.Row{"service_id": id, "number": 1, "spec_json": store.JSON(store.Row{"mode": "image_only", "target": target}), "created_by": actor, "created_at": now()})
	if err != nil {
		return 0, err
	}
	return id, store.Update(ctx, tx, "services", id, store.Row{"current_revision_id": rev})
}

// templateSnapshotWorkloads reads the workloads recorded by earlier baselines in the application templates.
func templateSnapshotWorkloads(ctx context.Context, db store.Queryer, env int64) ([]snapshotWorkload, error) {
	rows, err := store.Query(ctx, db, `SELECT t.app_id,t.spec,a.name AS app_name,a.project_id FROM environment_app_templates t
		JOIN apps a ON a.id=t.app_id AND a.deleted_at IS NULL JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL
		WHERE t.environment_id=$1 ORDER BY a.name,t.app_id`, env)
	if err != nil {
		return nil, err
	}
	namespaces, err := store.Query(ctx, db, "SELECT id,name FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL", env)
	if err != nil {
		return nil, err
	}
	nsID := map[string]int64{}
	for _, n := range namespaces {
		nsID[store.String(n["name"])] = store.Int(n["id"])
	}
	out := []snapshotWorkload{}
	for _, r := range rows {
		spec := store.Object(r["spec"])
		observed := store.Object(spec["snapshot_observations"])
		for _, raw := range store.Array(observed["units"]) {
			u := store.Object(raw)
			// unit_key is namespace/Kind/name/container; fall back to the template's workload kind.
			kind := store.String(spec["workload_kind"])
			if parts := strings.Split(store.String(u["unit_key"]), "/"); len(parts) >= 3 {
				kind = parts[1]
			}
			ns := store.String(u["namespace"])
			out = append(out, snapshotWorkload{Namespace: ns, Kind: kind, Name: store.String(u["name"]), Container: store.String(u["container"]),
				UID: store.String(u["uid"]), Image: store.String(u["image"]), NamespaceID: nsID[ns], ProjectID: store.Int(r["project_id"]),
				AppID: store.Int(r["app_id"]), AppName: store.String(r["app_name"])})
		}
	}
	return out, nil
}

// snapshotUnitPlan decides, for every workload recorded by the environment's baselines, whether it becomes a draft.
func (s *Server) snapshotUnitPlan(ctx context.Context, db store.Queryer, env int64) ([]store.Row, []snapshotWorkload, error) {
	workloads, err := templateSnapshotWorkloads(ctx, db, env)
	if err != nil {
		return nil, nil, err
	}
	existing, err := environmentUnitTargets(ctx, db, env)
	if err != nil {
		return nil, nil, err
	}
	recycled, err := recycledUnitTargets(ctx, db, env)
	if err != nil {
		return nil, nil, err
	}
	existing = append(existing, recycled...)
	links, err := store.Query(ctx, db, "SELECT pn.project_id,pn.namespace_id FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE n.environment_id=$1", env)
	if err != nil {
		return nil, nil, err
	}
	assigned := map[string]bool{}
	for _, l := range links {
		assigned[fmt.Sprint(l["project_id"], "/", l["namespace_id"])] = true
	}
	items, create := []store.Row{}, []snapshotWorkload{}
	seen := map[string]bool{}
	for _, w := range workloads {
		key := w.Namespace + "/" + w.Kind + "/" + w.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		action, reason := unitDraftDecision(w, assigned, existing)
		if action == "create" {
			create = append(create, w)
		}
		items = append(items, store.Row{"namespace": w.Namespace, "kind": w.Kind, "name": w.Name, "container": w.Container, "app_id": w.AppID,
			"app_name": w.AppName, "project_id": w.ProjectID, "action": action, "reason": reason})
	}
	return items, create, nil
}

func (s *Server) snapshotUnits(q *Request, apply bool) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	ctx := q.Context()
	items, create, err := s.snapshotUnitPlan(ctx, s.DB.Reader(ctx), q.ID())
	if err != nil {
		return nil, err
	}
	allowed := func(w snapshotWorkload) bool {
		return q.User.In("namespace", w.NamespaceID, "service.create") && q.User.In("project", w.ProjectID, "app.view")
	}
	visible := []store.Row{}
	for _, item := range items {
		if q.User.In("project", store.Int(item["project_id"]), "app.view") || q.User.In("project", store.Int(item["project_id"]), "project.view") {
			visible = append(visible, item)
		}
	}
	creatable := 0
	for _, w := range create {
		if allowed(w) {
			creatable++
		}
	}
	planHash := store.Digest(create)
	if !apply {
		return store.Row{"items": visible, "create": len(create), "creatable": creatable, "plan_hash": planHash}, nil
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if store.String(m["plan_hash"]) == "" || m["plan_hash"] != planHash {
		return nil, conflict("快照工作负载或部署单元已变化，请刷新后重试")
	}
	ids := []int64{}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, e := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, "LOCK TABLE environment_app_templates,project_namespaces IN SHARE MODE"); e != nil {
			return e
		}
		_, fresh, e := s.snapshotUnitPlan(ctx, tx, q.ID())
		if e != nil {
			return e
		}
		if store.Digest(fresh) != planHash {
			return conflict("快照工作负载或部署单元已变化，请刷新后重试")
		}
		for _, w := range fresh {
			if !allowed(w) {
				continue
			}
			id, e := s.insertDraftUnit(ctx, tx, q.User.ID(), q.ID(), w)
			if e != nil {
				return e
			}
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			return forbidden()
		}
		return insertAudit(ctx, tx, q.User, "environment.units.register", store.String(q.ID()), q.ClientIP(), store.Row{"environment_id": q.ID(), "count": len(ids)})
	})
	if err != nil {
		return nil, err
	}
	return store.Row{"created": len(ids), "service_ids": ids}, nil
}

// verifyDraftUnit confirms a draft unit's workload online and turns it into an image-only unit.
func (s *Server) verifyDraftUnit(q *Request) (any, error) {
	ctx := q.Context()
	id := routeID(q, "unit")
	svc, err := s.workspaceUnit(q, id, false)
	if err != nil {
		return nil, err
	}
	nid := store.Int(svc["namespace_id"])
	if !q.User.In("namespace", nid, "service.create") || !q.User.In("project", store.Int(svc["project_id"]), "app.view") {
		return nil, forbidden()
	}
	if serviceLifecycleMode(svc) != lifecycleDraft {
		return nil, conflict("只有待核验的部署单元需要在线核验")
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	ns, err := s.get(ctx, "namespaces", nid)
	if err != nil {
		return nil, err
	}
	snapshot := store.Object(store.Object(svc["spec"])["target"])
	request := store.Row{"kind": snapshot["kind"], "name": snapshot["name"], "container": snapshot["container"], "uid": snapshot["uid"]}
	if store.String(request["name"]) == "" {
		// Earlier ledger entries reserved a CCE target before storing online observations.
		target, err := s.DB.One(ctx, "SELECT kind,name,container,uid FROM workload_targets WHERE namespace_id=$1 AND service_id=$2", nid, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, conflict("未登记 CCE 工作负载目标，请在纳管入口重新选择")
		}
		if err != nil {
			return nil, err
		}
		request = target
	}
	if store.Bool(m["accept_replaced"]) {
		// The workload was recreated after the snapshot; the operator accepts the live object instead.
		request["uid"] = ""
	}
	live, err := s.bindLiveTarget(ctx, ns, request)
	if err != nil {
		var problem *APIError
		if !store.Bool(m["accept_replaced"]) && errors.As(err, &problem) && problem.Code == "WORKLOAD_REPLACED" {
			return nil, fail(409, "UNIT_WORKLOAD_REPLACED", "线上工作负载已重建或正在删除，与快照记录的对象不一致；确认无误后可按线上对象核验")
		}
		return nil, err
	}
	image := strings.TrimSpace(store.String(live["image"]))
	host, org, repo, _ := parseContainerImage(image)
	validOrg := org != "" && registryOrganization.MatchString(org)
	matched, _ := s.matchImportRegistry(ctx, s.DB.SQL, ns, host)
	if host != "" {
		live["registry_host"] = host
	}
	if validOrg {
		live["organization"] = org
	}
	if repo != "" {
		live["repository"] = repo
	}
	if matched != nil {
		live["registry_id"] = matched["id"]
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		r, e := store.One(ctx, tx, "SELECT unit_version,lifecycle_mode,current_revision_id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
		if e != nil {
			return e
		}
		if store.String(r["lifecycle_mode"]) != lifecycleDraft || store.Int(r["current_revision_id"]) != store.Int(svc["current_revision_id"]) {
			return conflict("部署单元已更新，请刷新")
		}
		if v, ok := m["base_version"]; ok && store.Int(v) != store.Int(r["unit_version"]) {
			return conflict("部署单元已更新，请刷新")
		}
		if e = s.reserveTarget(ctx, tx, id, nid, store.String(live["kind"]), store.String(live["name"]), store.String(live["container"]), store.String(live["uid"]), "image_only"); e != nil {
			return e
		}
		number, e := store.One(ctx, tx, "SELECT COALESCE(MAX(number),0)+1 AS n FROM service_revisions WHERE service_id=$1", id)
		if e != nil {
			return e
		}
		rev, e := store.Insert(ctx, tx, "service_revisions", store.Row{"service_id": id, "number": number["n"], "spec_json": store.JSON(store.Row{"mode": "image_only", "target": live}), "created_by": q.User.ID(), "created_at": now()})
		if e != nil {
			return e
		}
		if e = store.Update(ctx, tx, "services", id, store.Row{"current_revision_id": rev, "lifecycle_mode": "managed"}); e != nil {
			return e
		}
		return bumpUnit(ctx, tx, id)
	})
	if err != nil {
		return nil, err
	}
	q.Audit("environment.unit.verify", id)
	out, err := s.unitRecord(q, id)
	if err != nil {
		return nil, err
	}
	if app, e := s.get(ctx, "apps", store.Int(svc["app_id"])); e == nil {
		out["suggestions"] = s.importSuggestions(q, app, ns, org, repo, matched)
	}
	return out, nil
}

// unitReleaseBlock explains why a unit cannot be released, or returns nil.
func unitReleaseBlock(svc store.Row) error {
	if serviceLifecycleMode(svc) == lifecycleDraft {
		return fail(409, "UNIT_DRAFT", "请先在线核验 CCE 工作负载")
	}
	return nil
}
