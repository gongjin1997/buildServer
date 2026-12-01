package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var kubeNamespaceName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

const namespaceDiscoveryTimeout = 8 * time.Second

func (s *Server) environmentNamespaceRoutes() {
	s.Handle("GET", "/api/environments/{id}/namespace-candidates", "environment.config", false, false, s.environmentNamespaceCandidates)
	s.Handle("POST", "/api/environments/{id}/namespaces/batch", "environment.config", false, false, s.bindEnvironmentNamespaces)
	s.Handle("POST", "/api/environments/{id}/namespace-registrations", "cluster.manage", false, false, s.registerEnvironmentNamespace)
}

// Match an explicitly selected cluster when the environment already has a target.
// Registration and association call this while holding the environment row lock.
func environmentNamespaceCluster(ctx context.Context, db store.Queryer, environment, requested int64) (int64, error) {
	rows, err := store.Query(ctx, db, `SELECT target_id FROM environment_selections
		WHERE environment_id=$1 AND requirement='cluster' AND target_type='cluster'`, environment)
	if err != nil {
		return 0, err
	}
	if len(rows) > 0 {
		selected := store.Int(rows[0]["target_id"])
		if requested != 0 && selected != requested {
			return 0, conflict("目标集群与环境已选择的集群不一致，请刷新后重试")
		}
		return selected, nil
	}
	if requested <= 0 {
		return 0, invalid("请选择集群")
	}
	return requested, nil
}

func (s *Server) environmentNamespaceCandidates(q *Request) (any, error) {
	if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	ctx, environmentID := q.Context(), q.ID()
	environment, err := s.get(ctx, "environments", environmentID)
	if err != nil {
		return nil, err
	}
	clusterID, err := environmentNamespaceCluster(ctx, s.DB.SQL, environmentID, q.Int("cluster_id"))
	if err != nil {
		return nil, err
	}
	if err = clusterTier(ctx, s.DB.SQL, clusterID, store.String(environment["tier"])); err != nil {
		return nil, err
	}
	result := contracts.EnvironmentNamespaceCandidates{ClusterID: clusterID, Items: []contracts.NamespaceCandidate{}}
	var live map[string]liveNamespace
	if q.User.In("environment", q.ID(), "cluster.manage") {
		discoveryCtx, cancel := context.WithTimeout(ctx, namespaceDiscoveryTimeout)
		defer cancel()
		client, err := s.namespaceDiscoveryClient(discoveryCtx, environmentID, clusterID)
		if err == nil {
			live, err = listLiveNamespaces(discoveryCtx, client)
		}
		if err != nil {
			result.DiscoveryError = namespaceDiscoveryMessage(discoveryCtx, err)
		}
	}
	// Read local ownership after discovery so slow cluster responses do not mask newer registrations.
	rows, err := s.DB.Query(ctx, "SELECT id,name,environment_id FROM namespaces WHERE cluster_id=$1 AND deleted_at IS NULL", clusterID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		name := store.String(row["name"])
		remote := live[name]
		delete(live, name)
		if remote.terminating {
			continue
		}
		var kind string
		switch store.Int(row["environment_id"]) {
		case environmentID:
			kind = "associated"
		case 0:
			kind = "associate"
		default:
			continue
		}
		result.Items = append(result.Items, contracts.NamespaceCandidate{Name: name, Kind: kind, NamespaceID: store.Int(row["id"]), Phase: remote.phase})
	}
	for name, remote := range live {
		if !remote.terminating {
			result.Items = append(result.Items, contracts.NamespaceCandidate{Name: name, Kind: "register", Phase: remote.phase})
		}
	}
	slices.SortFunc(result.Items, func(a, b contracts.NamespaceCandidate) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}

func (s *Server) registerEnvironmentNamespace(q *Request) (any, error) {
	if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if err = only(m, "cluster_id", "name", "mode"); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(store.String(m["name"]))
	if _, ok := m["name"].(string); !ok || !kubeNamespaceName.MatchString(name) {
		return nil, invalid("命名空间名称须为 1–63 位小写字母、数字或连字符，并以字母或数字开头和结尾")
	}
	mode := store.String(m["mode"])
	if mode != "discover" && mode != "manual" {
		return nil, invalid("请选择从集群登记或手工预登记")
	}
	ctx, environmentID := q.Context(), q.ID()
	environment, err := s.get(ctx, "environments", environmentID)
	if err != nil {
		return nil, err
	}
	clusterID := store.Int(m["cluster_id"])
	if clusterID <= 0 {
		return nil, invalid("请选择集群")
	}
	if _, err = environmentNamespaceCluster(ctx, s.DB.SQL, environmentID, clusterID); err != nil {
		return nil, err
	}
	if err = clusterTier(ctx, s.DB.SQL, clusterID, store.String(environment["tier"])); err != nil {
		return nil, err
	}
	if mode == "discover" {
		if err = s.confirmLiveNamespace(ctx, environmentID, clusterID, name); err != nil {
			return nil, err
		}
	}
	timestamp := now()
	fields := store.Row{"name": name, "cluster_id": clusterID, "environment_id": environmentID,
		"policy_json": "{}", "created_at": timestamp, "updated_at": timestamp}
	id, err := s.saveNamespaceRegistration(q, http.MethodPost, nil, fields)
	if err != nil {
		return nil, err
	}
	q.Audit("namespaces.save", id)
	return contracts.EnvironmentNamespaceRegistration{ID: id, Name: name, EnvironmentID: environmentID, ClusterID: clusterID, Tier: store.String(fields["tier"])}, nil
}

func (s *Server) namespaceDiscoveryClient(ctx context.Context, environment, cluster int64) (*delivery.KubeClient, error) {
	connection, err := s.DB.One(ctx, effectiveClusterConnection+" AND c.enabled=TRUE AND c.status<>'draft'", cluster)
	if err != nil {
		return nil, err
	}
	return s.kubeForClusterCredential(ctx, store.String(connection["server"]), store.String(connection["credential"]), false)
}

type liveNamespace struct {
	phase       string
	terminating bool
}

func readLiveNamespace(row store.Row) (string, liveNamespace) {
	metadata := store.Object(row["metadata"])
	phase := store.String(store.Object(row["status"])["phase"])
	return store.String(metadata["name"]), liveNamespace{phase: phase,
		terminating: phase == "Terminating" || store.String(metadata["deletionTimestamp"]) != ""}
}

func listLiveNamespaces(ctx context.Context, client *delivery.KubeClient) (map[string]liveNamespace, error) {
	items := map[string]liveNamespace{}
	query := url.Values{"limit": {"500"}}
	for range 100 {
		page, err := client.Do(ctx, "GET", "/api/v1/namespaces?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		rows, ok := page["items"].([]any)
		if !ok {
			return nil, errors.New("集群命名空间列表响应格式无效")
		}
		for _, row := range rows {
			name, namespace := readLiveNamespace(store.Object(row))
			if !kubeNamespaceName.MatchString(name) {
				return nil, errors.New("集群命名空间列表包含无效名称")
			}
			items[name] = namespace
		}
		next := store.String(store.Object(page["metadata"])["continue"])
		if next == "" {
			return items, nil
		}
		if next == query.Get("continue") {
			return nil, errors.New("集群命名空间分页标记重复")
		}
		query.Set("continue", next)
	}
	return nil, errors.New("集群命名空间列表超出查询上限")
}

func (s *Server) confirmLiveNamespace(ctx context.Context, environment, cluster int64, name string) error {
	ctx, cancel := context.WithTimeout(ctx, namespaceDiscoveryTimeout)
	defer cancel()
	client, err := s.namespaceDiscoveryClient(ctx, environment, cluster)
	if err != nil {
		return fail(502, "NAMESPACE_DISCOVERY_FAILED", namespaceDiscoveryMessage(ctx, err))
	}
	row, err := client.Do(ctx, "GET", "/api/v1/namespaces/"+url.PathEscape(name), nil)
	if err != nil {
		var kubeError *delivery.KubeError
		if errors.As(err, &kubeError) && kubeError.Status == http.StatusNotFound {
			return conflict("集群中的命名空间已不存在，请刷新候选")
		}
		return fail(502, "NAMESPACE_DISCOVERY_FAILED", namespaceDiscoveryMessage(ctx, err))
	}
	actual, namespace := readLiveNamespace(row)
	if actual != name || namespace.terminating {
		return conflict("集群中的命名空间已变化或正在终止，请刷新候选")
	}
	return nil
}

func namespaceDiscoveryMessage(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "读取集群命名空间超时，请重试"
	}
	var kubeError *delivery.KubeError
	if errors.As(err, &kubeError) && (kubeError.Status == http.StatusUnauthorized || kubeError.Status == http.StatusForbidden) {
		return "集群凭据缺少读取命名空间的权限，请检查连接配置"
	}
	return "读取集群命名空间失败，请检查集群连接后重试"
}
