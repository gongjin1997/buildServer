package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"time"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Checking a whole environment runs its probes in parallel inside one request, which the page waits for.
const (
	environmentCheckParallel = 4
	environmentCheckDeadline = 60 * time.Second
	environmentProbeTimeout  = 20 * time.Second
)

// namespaceCheckPrefix keys the per-namespace checks of an environment: requirement "namespace:<id>" holds the latest
// cluster API check of one associated namespace, next to the checks of the resource ledger's requirements.
const namespaceCheckPrefix = "namespace:"

func namespaceCheckKey(id int64) string { return namespaceCheckPrefix + strconv.FormatInt(id, 10) }

// namespaceCheckVersion names what a namespace check confirmed: the namespace read through one version of its
// cluster's connection. Renaming the namespace or changing the connection makes the check stale.
func namespaceCheckVersion(ns store.Row) string {
	return fmt.Sprintf("%d.%d/%s", store.Int(ns["cluster_id"]), store.Int(ns["cluster_version"]), store.String(ns["name"]))
}

// requirementProbe is one check of a resolved target and what it found.
type requirementProbe struct {
	key, typ, label string
	target          store.Row
	version         string
	namespace       int64
	status, message string
	skipped         bool
	// Cluster API targets: the cluster and the path read through it.
	cluster int64
	path    string
}

// clusterAPITarget reports whether a requirement type is confirmed through the cluster API rather than by the
// resource's own verification.
func clusterAPITarget(typ string) bool {
	return typ == "cluster" || typ == "namespace" || typ == "image_secret"
}

// resolveClusterProbe finds the cluster and API path that confirm a cluster, namespace or image pull secret target.
func (s *Server) resolveClusterProbe(ctx context.Context, p *requirementProbe) error {
	switch p.typ {
	case "cluster":
		p.cluster, p.path = store.Int(p.target["id"]), "/version"
	case "namespace":
		p.cluster, p.path = store.Int(p.target["cluster_id"]), "/api/v1/namespaces/"+url.PathEscape(store.String(p.target["name"]))
	default:
		ns, err := s.get(ctx, "namespaces", store.Int(p.target["namespace_id"]))
		if err != nil {
			return err
		}
		p.cluster = store.Int(ns["cluster_id"])
		p.path = "/api/v1/namespaces/" + url.PathEscape(store.String(ns["name"])) + "/secrets/" + url.PathEscape(store.String(p.target["name"]))
	}
	return nil
}

// checkClient opens the client a check reads through: the cluster's current connection, configured and enabled.
func (s *Server) checkClient(ctx context.Context, cluster int64) (*delivery.KubeClient, error) {
	connection, err := s.DB.One(ctx, effectiveClusterConnection+" AND c.enabled=TRUE AND c.status<>'draft'", cluster)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New(s.unavailableClusterReason(ctx, cluster))
	}
	if err != nil {
		return nil, err
	}
	return s.kubeForClusterCredential(ctx, store.String(connection["server"]), store.String(connection["credential"]), false)
}

func (s *Server) unavailableClusterReason(ctx context.Context, cluster int64) string {
	c, err := s.DB.One(ctx, "SELECT name,enabled,status FROM clusters WHERE id=$1 AND deleted_at IS NULL", cluster)
	if err != nil {
		return "集群已删除或无法读取"
	}
	name := "集群「" + store.String(c["name"]) + "」"
	if c["status"] == "draft" {
		return name + "的连接尚未配置"
	}
	return name + "已停用"
}

// readThroughCluster confirms a target through the cluster API. A CCE gateway without GET /version confirms the cluster
// through the core API instead; a pull secret must also hold a usable registry configuration.
func readThroughCluster(ctx context.Context, client *delivery.KubeClient, typ, path string) error {
	live, err := client.Do(ctx, "GET", path, nil)
	if err != nil && typ == "cluster" && kubeAPIUnavailable(err) {
		live, err = client.Do(ctx, "GET", "/api/v1", nil)
	}
	if err == nil && typ == "image_secret" && !delivery.PullSecretValid(live) {
		err = errors.New("对象类型或拉取配置不正确")
	}
	return err
}

// runRequirementProbe checks one target and keeps the finding on the probe. Cluster, namespace and pull secret targets
// are read through the cluster API, with a client from open when given; registered resources use their own
// verification, which also keeps the ledger's check status current. Only a failure to read local records is returned.
func (s *Server) runRequirementProbe(ctx context.Context, q *Request, p *requirementProbe, open func(int64) (*delivery.KubeClient, error)) error {
	if !clusterAPITarget(p.typ) {
		ver := store.Int(p.target["version"])
		row, err := s.DB.One(ctx, "SELECT r.*,v.attributes FROM resource_versions v JOIN resources r ON r.id=v.resource_id WHERE r.id=$1 AND v.number=$2 AND r.deleted_at IS NULL", p.target["id"], ver)
		if err != nil {
			return err
		}
		p.status, p.message, _ = s.verifyRegisteredResource(ctx, row, ver, store.Object(row["attributes"]), nil, func(x store.Row) bool { return s.resourceAllowed(q, x, false) })
		_, _ = s.DB.Exec(q.Context(), "UPDATE resources SET check_status=$1 WHERE id=$2 AND deleted_at IS NULL", p.status, p.target["id"])
		return nil
	}
	if p.path == "" {
		if err := s.resolveClusterProbe(ctx, p); err != nil {
			return err
		}
	}
	if open == nil {
		open = func(cluster int64) (*delivery.KubeClient, error) { return s.checkClient(ctx, cluster) }
	}
	client, err := open(p.cluster)
	if err == nil {
		err = readThroughCluster(ctx, client, p.typ, p.path)
	}
	switch {
	case err == nil:
		p.status, p.message = "success", "集群 API 已确认目标"
	case errors.Is(err, context.DeadlineExceeded):
		p.status, p.message = "failed", "集群 API 未在限定时间内响应"
	default:
		p.status, p.message = "failed", err.Error()
	}
	return nil
}

// recordEnvironmentCheck stores a check as the latest of its requirement and keeps the history short.
func (s *Server) recordEnvironmentCheck(q *Request, requirement string, target any, version, status, message string) error {
	ctx := q.Context()
	if _, err := store.Insert(ctx, s.DB.SQL, "environment_checks", store.Row{"environment_id": q.ID(), "requirement": requirement, "target_id": target,
		"target_version": version, "status": status, "message": message, "checked_by": q.User.ID(), "checked_at": now()}); err != nil {
		return err
	}
	s.pruneEnvironmentChecks(ctx, q.ID(), requirement)
	return nil
}

// runEnvironmentChecks checks what the environment needs in one request: each configured required requirement and every
// namespace associated with the environment, with the probes of single checks. Each namespace is read once and the
// default namespace requirement takes the result of its namespace. Each endpoint reached (a cluster API server or a
// registered resource) spends one unit of the user's endpoint check budget; probes beyond the budget are skipped.
func (s *Server) runEnvironmentChecks(q *Request) (any, error) {
	env := q.ID()
	if !q.User.In("environment", env, "environment.config") {
		return nil, forbidden()
	}
	ctx := q.Context()
	state, err := s.requestState(q)
	if err != nil {
		return nil, err
	}
	namespaces, err := s.DB.Query(ctx, `SELECT n.id,n.name,n.cluster_id,c.version AS cluster_version FROM namespaces n
		JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL WHERE n.environment_id=$1 AND n.deleted_at IS NULL ORDER BY n.name,n.id`, env)
	if err != nil {
		return nil, err
	}
	probes := []*requirementProbe{}
	var defaultNamespace store.Row
	for _, raw := range store.Array(state["items"]) {
		item := store.Object(raw)
		target := store.Object(item["target"])
		if !store.Bool(item["required"]) || item["status"] != "configured" || target["id"] == nil {
			continue
		}
		if item["key"] == "namespace" {
			defaultNamespace = item
			continue
		}
		probes = append(probes, &requirementProbe{key: store.String(item["key"]), typ: store.String(item["type"]), label: store.String(item["label"]),
			target: target, version: store.String(target["version"])})
	}
	byNamespace := map[int64]*requirementProbe{}
	for _, n := range namespaces {
		id := store.Int(n["id"])
		p := &requirementProbe{key: namespaceCheckKey(id), typ: "namespace", label: "命名空间", namespace: id,
			target: store.Row{"id": id, "name": n["name"], "cluster_id": n["cluster_id"]}, version: namespaceCheckVersion(n)}
		probes = append(probes, p)
		byNamespace[id] = p
	}
	if defaultNamespace != nil {
		target := store.Object(defaultNamespace["target"])
		if byNamespace[store.Int(target["id"])] == nil {
			probes = append(probes, &requirementProbe{key: "namespace", typ: "namespace", label: store.String(defaultNamespace["label"]), target: target, version: store.String(target["version"])})
			defaultNamespace = nil
		}
	}
	if len(probes) == 0 {
		return nil, invalid("没有可检测的对象，请先关联集群、命名空间或必需资源")
	}
	// Probes that read through the same cluster API server, or verify the same registered resource, reach one endpoint
	// and spend one unit of the endpoint check budget together. Endpoints beyond the budget are skipped.
	for _, p := range probes {
		if clusterAPITarget(p.typ) {
			if err := s.resolveClusterProbe(ctx, p); err != nil {
				return nil, err
			}
		}
	}
	budget := map[string]bool{}
	for i, p := range probes {
		key := "resource/" + store.String(p.target["id"])
		if clusterAPITarget(p.typ) {
			key = "cluster/" + strconv.FormatInt(p.cluster, 10)
		}
		allowed, spent := budget[key]
		if !spent {
			if i == 0 {
				if err := s.allowEndpointCheck(q); err != nil {
					return nil, err
				}
				allowed = true
			} else {
				allowed = s.endpointChecks.allow(q.User.ID(), time.Now())
			}
			budget[key] = allowed
		}
		if !allowed {
			p.status, p.message, p.skipped = "skipped", "资源检测过于频繁，请一分钟后再试", true
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, environmentCheckDeadline)
	defer cancel()
	// Each cluster's client is opened once, before the probes run in parallel.
	type opened struct {
		client *delivery.KubeClient
		err    error
	}
	clients := map[int64]opened{}
	for _, p := range probes {
		if p.skipped || !clusterAPITarget(p.typ) {
			continue
		}
		if _, ok := clients[p.cluster]; !ok {
			client, err := s.checkClient(runCtx, p.cluster)
			clients[p.cluster] = opened{client, err}
		}
	}
	open := func(cluster int64) (*delivery.KubeClient, error) {
		return clients[cluster].client, clients[cluster].err
	}
	if q.resourceAccess == nil {
		// Shared by the parallel probes: resourceAllowed would otherwise create it lazily in each of them.
		q.resourceAccess = &accessCache{items: map[string]bool{}}
	}
	errs := make([]error, len(probes))
	slots := make(chan struct{}, environmentCheckParallel)
	var wg sync.WaitGroup
	for i, p := range probes {
		if p.skipped {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			probeCtx, cancel := context.WithTimeout(runCtx, environmentProbeTimeout)
			defer cancel()
			errs[i] = s.runRequirementProbe(probeCtx, q, p, open)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	out := contracts.EnvironmentCheckRun{Items: []contracts.EnvironmentCheckItem{}}
	for _, p := range probes {
		if !p.skipped {
			if err := s.recordEnvironmentCheck(q, p.key, p.target["id"], p.version, p.status, p.message); err != nil {
				return nil, err
			}
		}
		switch p.status {
		case "success":
			out.Success++
		case "failed":
			out.Failed++
		default:
			out.Skipped++
		}
		out.Items = append(out.Items, contracts.EnvironmentCheckItem{Key: p.key, Type: p.typ, Label: p.label, Target: store.String(p.target["name"]),
			NamespaceID: p.namespace, Status: p.status, Message: p.message})
	}
	if defaultNamespace != nil {
		target := store.Object(defaultNamespace["target"])
		if p := byNamespace[store.Int(target["id"])]; !p.skipped {
			if err := s.recordEnvironmentCheck(q, "namespace", target["id"], store.String(target["version"]), p.status, p.message); err != nil {
				return nil, err
			}
		}
	}
	result := "success"
	if out.Failed > 0 {
		result = "failed"
	}
	q.AuditContext("environment.resource.check", env, store.Row{"scope_type": "environment", "scope_id": env, "mode": "all", "count": out.Success + out.Failed, "result": result})
	return out, nil
}
