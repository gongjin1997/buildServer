package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func (s *Server) reserveTarget(ctx context.Context, tx *sql.Tx, id, nid int64, kind, name, container, uid, ownership string) error {
	if _, err := tx.ExecContext(ctx, "LOCK TABLE workload_targets IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	existing, err := store.Query(ctx, tx, `SELECT t.*,s.deleted_at FROM workload_targets t JOIN services s ON s.id=t.service_id
		JOIN namespaces n ON n.id=t.namespace_id JOIN namespaces requested ON requested.id=$1 AND n.cluster_id=requested.cluster_id AND n.name=requested.name
		WHERE t.kind=$2 AND t.name=$3 AND s.id<>$4`, nid, kind, name, id)
	if err != nil {
		return err
	}
	for _, r := range existing {
		if ownership == "managed" || r["ownership"] == "managed" || r["container"] == container {
			if r["deleted_at"] != nil {
				return conflict("此工作负载仍保留原服务的归属，请选择其他目标或恢复原服务")
			}
			return conflict("工作负载或目标容器已登记")
		}
		inFlight, err := store.Query(ctx, tx, "SELECT id FROM deployments WHERE service_id=$1 AND kind='adopt' AND status IN ('pending_approval','queued','applying','verifying','unknown')", r["service_id"])
		if err != nil {
			return err
		}
		if len(inFlight) > 0 {
			return conflict("工作负载正在接管")
		}
	}
	if err := s.checkUnregisteredTargets(ctx, tx, id, nid, kind, name); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM workload_targets WHERE service_id=$1", id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO workload_targets(service_id,namespace_id,kind,name,container,uid,ownership) VALUES($1,$2,$3,$4,$5,$6,$7)", id, nid, kind, name, container, uid, ownership)
	return err
}

func (s *Server) checkUnregisteredTargets(ctx context.Context, tx *sql.Tx, id, namespace, kind, name any) error {
	rows, err := store.Query(ctx, tx, `SELECT s.name,r.spec_json,p.profile,n.name AS namespace
		FROM services s JOIN service_revisions r ON r.id=s.current_revision_id JOIN namespaces n ON n.id=s.namespace_id
		LEFT JOIN environment_profiles p ON p.namespace_id=s.namespace_id LEFT JOIN workload_targets t ON t.service_id=s.id
		WHERE s.namespace_id=$1 AND s.deleted_at IS NULL AND s.id<>$2 AND t.service_id IS NULL`, namespace, id)
	if err != nil {
		return err
	}
	for _, row := range rows {
		spec := store.Object(row["spec_json"])
		if delivery.WorkloadKind(spec) != kind {
			continue
		}
		workloadName := store.Object(spec["target"])["name"]
		if spec["mode"] != "image_only" {
			profile := delivery.Merge(delivery.Defaults.Profile, store.Object(row["profile"]))
			names := delivery.ObjectNames(delivery.RenderInput{Name: store.String(row["name"]), Namespace: store.String(row["namespace"]), Spec: spec, Profile: profile})
			workloadName = names["deployment"]
		}
		if workloadName == name {
			return conflict("工作负载已经由现有服务登记")
		}
	}
	return nil
}

func (s *Server) reserveTakeoverWorkload(ctx context.Context, tx *sql.Tx, id, namespace, kind, name any) error {
	if _, err := tx.ExecContext(ctx, "LOCK TABLE workload_targets IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	rows, err := store.Query(ctx, tx, `SELECT t.service_id FROM workload_targets t JOIN namespaces n ON n.id=t.namespace_id
		JOIN namespaces requested ON requested.id=$1 AND n.cluster_id=requested.cluster_id AND n.name=requested.name
		WHERE t.kind=$2 AND t.name=$3 AND t.service_id<>$4`, namespace, kind, name, id)
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		return conflict("其他服务已登记此工作负载")
	}
	return s.checkUnregisteredTargets(ctx, tx, id, namespace, kind, name)
}
func (s *Server) reserveSpecTarget(ctx context.Context, tx *sql.Tx, id, nid int64, name string, spec store.Row) error {
	t := store.Object(spec["target"])
	if spec["mode"] == "image_only" {
		return s.reserveTarget(ctx, tx, id, nid, delivery.WorkloadKind(spec), store.String(t["name"]), store.String(t["container"]), store.String(t["uid"]), "image_only")
	}
	r, e := store.One(ctx, tx, "SELECT profile FROM environment_profiles WHERE namespace_id=$1", nid)
	if e != nil {
		return e
	}
	ns, e := store.One(ctx, tx, "SELECT name FROM namespaces WHERE id=$1", nid)
	if e != nil {
		return e
	}
	names := delivery.ObjectNames(delivery.RenderInput{Name: name, Namespace: store.String(ns["name"]), Spec: spec, Profile: delivery.Merge(delivery.Defaults.Profile, store.Object(r["profile"]))})
	return s.reserveTarget(ctx, tx, id, nid, delivery.WorkloadKind(spec), store.String(names["deployment"]), store.String(names["container"]), "", "managed")
}
func parseContainerImage(image string) (host, org, repo, tag string) {
	raw := strings.TrimSpace(image)
	if raw == "" {
		return "", "", "", ""
	}
	ref, digest, hasDigest := strings.Cut(raw, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		tag = ref[i+1:]
		ref = ref[:i]
	} else if hasDigest {
		tag = digest
	}
	parts := strings.Split(ref, "/")
	if len(parts) >= 3 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		return parts[0], parts[1], strings.Join(parts[2:], "/"), tag
	}
	if len(parts) == 2 {
		if strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost" {
			return parts[0], "", parts[1], tag
		}
		return "", parts[0], parts[1], tag
	}
	return "", "", ref, tag
}

func (s *Server) importRegistryRows(ctx context.Context, db store.Queryer, ns store.Row) ([]store.Row, error) {
	return store.Query(ctx, db, `SELECT r.id,r.name,r.scope_type,r.scope_id,v.number AS version,v.attributes,p.enabled,p.tiers,p.status
		FROM resources r
		JOIN resource_versions v ON v.id=r.current_version_id
		JOIN registry_connections p ON p.resource_id=r.id
		WHERE r.type='swr' AND r.deleted_at IS NULL AND p.enabled=TRUE AND p.status<>'draft'
			AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$1))
		ORDER BY CASE WHEN r.scope_type='environment' THEN 0 ELSE 1 END, r.id`, store.Int(ns["environment_id"]))
}

func selectRegistryForHost(rows []store.Row, ns store.Row, host string) store.Row {
	if host == "" {
		return nil
	}
	envTier := store.String(ns["tier"])
	var fallback store.Row
	for _, r := range rows {
		server := store.String(store.Object(r["attributes"])["server"])
		if !strings.EqualFold(registryHost(server), host) {
			continue
		}
		tierOK := store.Int(ns["environment_id"]) == 0 || usableInTier(r["tiers"], envTier)
		cloned := store.Clone(r)
		cloned["tier_compatible"] = tierOK
		if tierOK {
			return cloned
		}
		if fallback == nil {
			fallback = cloned
		}
	}
	return fallback
}

func (s *Server) matchImportRegistry(ctx context.Context, db store.Queryer, ns store.Row, host string) (store.Row, error) {
	if host == "" {
		return nil, nil
	}
	rows, err := s.importRegistryRows(ctx, db, ns)
	if err != nil {
		return nil, err
	}
	return selectRegistryForHost(rows, ns, host), nil
}

func (s *Server) enrichImportCandidates(q *Request, ns store.Row, items []store.Row) {
	if len(items) == 0 {
		return
	}
	regRows, _ := s.importRegistryRows(q.Context(), s.DB.SQL, ns)
	appRows, _ := s.DB.Query(q.Context(), `SELECT a.id,a.name,a.project_id,a.data FROM apps a
		JOIN project_namespaces pn ON pn.project_id=a.project_id
		WHERE pn.namespace_id=$1 AND a.deleted_at IS NULL ORDER BY a.id`, ns["id"])
	visibleApps := make([]store.Row, 0, len(appRows))
	for _, a := range appRows {
		if q.User.In("project", store.Int(a["project_id"]), "app.view") {
			visibleApps = append(visibleApps, a)
		}
	}
	matchApp := func(org, repo string) store.Row {
		if repo == "" {
			return nil
		}
		var exact, byRepo []store.Row
		for _, a := range visibleApps {
			data := store.Object(a["data"])
			tier := store.String(ns["tier"])
			if store.String(data["repository"]) != repo && appRepositoryFor(data, tier) != repo {
				continue
			}
			appOrg := firstNonEmpty(appTierOnlyOrganization(data, tier), store.String(data["organization"]))
			if org != "" && appOrg == org {
				exact = append(exact, a)
			}
			byRepo = append(byRepo, a)
		}
		if len(exact) == 1 {
			return exact[0]
		}
		if len(byRepo) == 1 {
			return byRepo[0]
		}
		return nil
	}
	for _, item := range items {
		for _, raw := range store.Array(item["containers"]) {
			c := store.Object(raw)
			if c == nil {
				continue
			}
			host, org, repo, tag := parseContainerImage(store.String(c["image"]))
			if host != "" {
				c["registry_host"] = host
			}
			if org != "" && registryOrganization.MatchString(org) {
				c["organization"] = org
			}
			if repo != "" {
				c["repository"] = repo
			}
			if tag != "" {
				c["tag"] = tag
			}
			if reg := selectRegistryForHost(regRows, ns, host); reg != nil {
				c["registry_id"] = reg["id"]
				c["registry_name"] = reg["name"]
			}
			if matched := matchApp(org, repo); matched != nil {
				c["matched_app_id"] = matched["id"]
				c["matched_app_name"] = matched["name"]
				c["matched_project_id"] = matched["project_id"]
				if name := appDisplayName(store.Object(matched["data"])); name != "" {
					c["matched_app_display_name"] = name
				}
			}
		}
	}
}

func (s *Server) importCandidates(q *Request, ns, m store.Row) ([]store.Row, string, error) {
	if m["source"] != "cluster" {
		rows, hash, err := parseImport(store.String(m["source"]), store.String(ns["name"]))
		if err != nil {
			return nil, "", err
		}
		s.enrichImportCandidates(q, ns, rows)
		return rows, hash, nil
	}
	k, e := s.kubeForNamespace(q.Context(), ns)
	if e != nil {
		return nil, "", e
	}
	rows := []store.Row{}
	for _, pair := range []struct{ kind, path string }{{"Deployment", "deployments"}, {"DaemonSet", "daemonsets"}} {
		list, err := k.Do(q.Context(), "GET", "/apis/apps/v1/namespaces/"+url.PathEscape(store.String(ns["name"]))+"/"+pair.path, nil)
		if err != nil {
			return nil, "", err
		}
		for _, raw := range store.Array(list["items"]) {
			o := store.Object(raw)
			meta := store.Object(o["metadata"])
			pod := podSpec(o)
			choices := []any{}
			for _, c := range store.Array(pod["containers"]) {
				v := store.Object(c)
				choices = append(choices, store.Row{"name": v["name"], "image": v["image"]})
			}
			rows = append(rows, store.Row{"kind": pair.kind, "uid": meta["uid"], "name": meta["name"], "containers": choices, "mode": "image_only"})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		return fmt.Sprint(rows[i]["kind"], rows[i]["name"]) < fmt.Sprint(rows[j]["kind"], rows[j]["name"])
	})
	hash := store.Digest(rows)
	s.enrichImportCandidates(q, ns, rows)
	return rows, hash, nil
}
func podSpec(o store.Row) store.Row {
	return store.Object(store.Object(store.Object(o["spec"])["template"])["spec"])
}
func targetContainer(o store.Row, name string) store.Row {
	for _, r := range store.Array(podSpec(o)["containers"]) {
		c := store.Object(r)
		if c["name"] == name {
			return c
		}
	}
	return nil
}

func controlledBy(obj store.Row, ownerUIDs map[string]bool) bool {
	for _, raw := range store.Array(store.Object(obj["metadata"])["ownerReferences"]) {
		owner := store.Object(raw)
		if store.Bool(owner["controller"]) && ownerUIDs[store.String(owner["uid"])] {
			return true
		}
	}
	return false
}

func workloadPods(ctx context.Context, k *delivery.KubeClient, namespace string, work store.Row) ([]any, error) {
	uid := store.String(store.Object(work["metadata"])["uid"])
	if uid == "" {
		return nil, conflict("线上工作负载缺少 UID")
	}
	owners := map[string]bool{uid: true}
	// Narrow both lists by the workload's selector; ownership is still confirmed through ownerReferences.
	query := ""
	if selector := runtimeSelector(store.Object(store.Object(work["spec"])["selector"])); selector != "" {
		query = "?labelSelector=" + url.QueryEscape(selector)
	}
	if work["kind"] == "Deployment" {
		r, err := k.Do(ctx, "GET", "/apis/apps/v1/namespaces/"+url.PathEscape(namespace)+"/replicasets"+query, nil)
		if err != nil {
			return nil, err
		}
		for _, raw := range store.Array(r["items"]) {
			replicaSet := store.Object(raw)
			if controlledBy(replicaSet, map[string]bool{uid: true}) {
				owners[store.String(store.Object(replicaSet["metadata"])["uid"])] = true
			}
		}
	}
	r, err := k.Do(ctx, "GET", "/api/v1/namespaces/"+url.PathEscape(namespace)+"/pods"+query, nil)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, raw := range store.Array(r["items"]) {
		if controlledBy(store.Object(raw), owners) {
			out = append(out, raw)
		}
	}
	return out, nil
}

func (s *Server) bindLiveTarget(ctx context.Context, ns, target store.Row) (store.Row, error) {
	k, err := s.kubeForNamespace(ctx, ns)
	if err != nil {
		return nil, err
	}
	path, err := delivery.ObjectPath(store.Row{"kind": target["kind"], "metadata": store.Row{"namespace": ns["name"], "name": target["name"]}})
	if err != nil {
		return nil, invalid(err.Error())
	}
	live, err := k.Do(ctx, "GET", path, nil)
	if err != nil {
		return nil, conflict("无法读取线上选定工作负载")
	}
	meta := store.Object(live["metadata"])
	uid := store.String(meta["uid"])
	if uid == "" || meta["deletionTimestamp"] != nil || (store.String(target["uid"]) != "" && target["uid"] != uid) {
		return nil, fail(409, "WORKLOAD_REPLACED", "工作负载已替换或正在删除，请重新分析")
	}
	liveContainer := targetContainer(live, store.String(target["container"]))
	if liveContainer == nil {
		return nil, conflict("线上工作负载缺少选定容器")
	}
	if owner := store.String(store.Object(meta["labels"])["swr-builder/service"]); owner != "" {
		return nil, conflict("线上对象已归其他服务管理")
	}
	out := store.Row{"kind": target["kind"], "name": target["name"], "container": target["container"], "uid": uid}
	if img := strings.TrimSpace(store.String(liveContainer["image"])); img != "" {
		out["image"] = img
	}
	return out, nil
}
func appRepo(data store.Row, defaultOrg string) string {
	org := store.String(data["organization"])
	if org == "" {
		org = defaultOrg
	}
	return org + "/" + store.String(data["repository"])
}
func (s *Server) onboardingRoutes() {
	s.Handle("POST", "/api/services/preview", "service.create", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		nid, pid := store.Int(m["namespace_id"]), store.Int(m["project_id"])
		if !q.User.In("namespace", nid, "service.create") || !q.User.In("project", pid, "app.view") {
			return nil, forbidden()
		}
		if _, e = s.DB.One(q.Context(), "SELECT a.id FROM apps a JOIN project_namespaces p ON p.project_id=a.project_id WHERE a.id=$1 AND p.project_id=$2 AND p.namespace_id=$3 AND a.deleted_at IS NULL", m["app_id"], pid, nid); e != nil {
			return nil, missing()
		}
		spec, e := delivery.NormalizeSpec(store.Object(m["spec"]))
		if e != nil || spec["mode"] != "managed" || store.Bool(spec["native_origin"]) {
			return nil, invalid("托管服务规格无效")
		}
		ns, e := s.get(q.Context(), "namespaces", nid)
		if e != nil {
			return nil, e
		}
		if store.Int(ns["environment_id"]) > 0 {
			return nil, conflict("该命名空间属于环境，请在环境的部署单元中预览托管单元")
		}
		// Only the fields a caller may choose reach the renderer; internal columns (environment binding,
		// pinned artifact or template versions) come from the platform, never from the request.
		name := strings.TrimSpace(store.String(m["name"]))
		if name == "" || len(name) > 63 || !dnsName.MatchString(name) {
			return nil, invalid("请填写 1–63 位小写 DNS 服务名")
		}
		svc := store.Row{"id": 0, "current_revision_id": 0, "name": name, "project_id": pid, "app_id": store.Int(m["app_id"]), "namespace_id": nid, "spec": spec}
		objects, _, e := s.render(q.Context(), svc, "registry.invalid/preview/app:preview", 0)
		if e != nil {
			return nil, e
		}
		return store.Row{"objects": redactObjects(objects)}, nil
	})
	s.Handle("POST", "/api/services/{id}/takeover/preview", "service.create", false, false, func(q *Request) (any, error) { return s.prepareTakeover(q, false) })
	s.Handle("POST", "/api/services/{id}/takeover", "service.create", false, false, func(q *Request) (any, error) { return s.prepareTakeover(q, true) })
}
func liveContainerDigest(o store.Row, pods []any, name string) (string, string, error) {
	c := targetContainer(o, name)
	if c == nil {
		return "", "", invalid("线上目标容器不存在")
	}
	image := store.String(c["image"])
	digests := map[string]bool{}
	for _, raw := range pods {
		p := store.Object(raw)
		if store.Object(p["metadata"])["deletionTimestamp"] != nil {
			continue
		}
		var digest string
		for _, raw := range store.Array(store.Object(p["status"])["containerStatuses"]) {
			cs := store.Object(raw)
			if cs["name"] != name || store.Object(cs["state"])["running"] == nil {
				continue
			}
			id := store.String(cs["imageID"])
			if pos := strings.LastIndex(id, "sha256:"); pos >= 0 && imageSHA256.MatchString(id[pos:]) {
				digest = id[pos:]
			}
		}
		if digest == "" {
			return "", "", conflict("线上目标容器尚未运行，请等待滚动完成后重新预览")
		}
		digests[digest] = true
	}
	if len(digests) == 0 {
		return "", "", conflict("工作负载当前没有运行中的 Pod，无法核验运行摘要，请先扩容至少 1 个副本后重新预览")
	}
	if len(digests) != 1 {
		return "", "", conflict("线上容器在不同 Pod 中运行着不同的镜像摘要，请等待滚动完成后重新预览")
	}
	for d := range digests {
		return image, d, nil
	}
	return "", "", invalid("镜像摘要无效")
}
