package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

// Local candidates keep their IDs. A name without an ID must still exist on the target cluster.
func (s *Server) bindEnvironmentNamespaces(q *Request) (any, error) {
	if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	raw, err := q.Body()
	if err != nil {
		return nil, err
	}
	var batch contracts.EnvironmentNamespaceBatch
	decoder := json.NewDecoder(strings.NewReader(store.JSON(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil || batch.ClusterID <= 0 || len(batch.Items) == 0 {
		return nil, invalid("请选择集群和至少一个命名空间")
	}
	names := map[string]bool{}
	discover := map[string]bool{}
	for _, item := range batch.Items {
		if item.Name == "" || item.NamespaceID < 0 || names[item.Name] || (item.NamespaceID == 0 && !kubeNamespaceName.MatchString(item.Name)) {
			return nil, invalid("命名空间候选无效或重复，请刷新后重试")
		}
		names[item.Name] = true
		if item.NamespaceID == 0 {
			if !q.User.In("environment", q.ID(), "cluster.manage") {
				return nil, forbidden()
			}
			discover[item.Name] = true
		}
	}

	ctx, env := q.Context(), q.ID()
	if len(discover) > 0 {
		environment, err := s.get(ctx, "environments", env)
		if err != nil {
			return nil, err
		}
		if _, err = environmentNamespaceCluster(ctx, s.DB.SQL, env, batch.ClusterID); err != nil {
			return nil, err
		}
		if err = clusterTier(ctx, s.DB.SQL, batch.ClusterID, store.String(environment["tier"])); err != nil {
			return nil, err
		}
		// Replaying a committed batch needs no live discovery for its existing associations.
		existing, err := s.DB.Query(ctx, "SELECT name FROM namespaces WHERE cluster_id=$1 AND environment_id=$2 AND deleted_at IS NULL", batch.ClusterID, env)
		if err != nil {
			return nil, err
		}
		for _, row := range existing {
			delete(discover, store.String(row["name"]))
		}
		if len(discover) > 0 {
			if err := s.confirmNamespaceChoices(ctx, env, batch.ClusterID, discover); err != nil {
				return nil, err
			}
		}
	}

	// Lock parents first, then take namespace locks in stable order across overlapping requests.
	slices.SortFunc(batch.Items, func(a, b contracts.NamespaceBindingTarget) int { return strings.Compare(a.Name, b.Name) })
	added := 0
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		environment, err := store.One(ctx, tx, "SELECT tier FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env)
		if err != nil {
			return err
		}
		if _, err = environmentNamespaceCluster(ctx, tx, env, batch.ClusterID); err != nil {
			return err
		}
		if _, err = store.One(ctx, tx, "SELECT id FROM clusters WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", batch.ClusterID); err != nil {
			return err
		}
		tier := store.String(environment["tier"])
		if !q.User.InTier("environment", env, "environment.config", tier) {
			return forbidden()
		}
		if err = clusterTier(ctx, tx, batch.ClusterID, tier); err != nil {
			return err
		}
		for _, item := range batch.Items {
			row, err := store.One(ctx, tx, "SELECT id,environment_id FROM namespaces WHERE cluster_id=$1 AND name=$2 AND deleted_at IS NULL FOR UPDATE", batch.ClusterID, item.Name)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if item.NamespaceID > 0 && item.NamespaceID != store.Int(row["id"]) {
				return conflict("命名空间 " + item.Name + " 的登记已变化，请刷新候选")
			}
			if row != nil {
				if store.Int(row["environment_id"]) == env {
					continue
				}
				if item.NamespaceID == 0 {
					return conflict("命名空间 " + item.Name + " 已被登记，请刷新候选")
				}
				if !q.User.InTier("namespace", item.NamespaceID, "environment.config", row["tier"]) {
					return forbidden()
				}
				if err := attachNamespace(ctx, tx, env, item.NamespaceID, tier, row); err != nil {
					return err
				}
			} else {
				if !discover[item.Name] {
					return conflict("命名空间 " + item.Name + " 的归属已变化，请刷新候选")
				}
				stamp := now()
				if _, err := store.Insert(ctx, tx, "namespaces", store.Row{"name": item.Name, "cluster_id": batch.ClusterID,
					"environment_id": env, "tier": tier, "policy_json": "{}", "created_at": stamp, "updated_at": stamp}); err != nil {
					return err
				}
			}
			added++
		}
		if added > 0 {
			return q.AuditTx(tx, "environment.namespace.add", env, store.Row{"count": added})
		}
		return nil
	})
	return contracts.EnvironmentNamespaceBatchResult{Associated: added}, err
}

func (s *Server) confirmNamespaceChoices(ctx context.Context, env, cluster int64, names map[string]bool) error {
	ctx, cancel := context.WithTimeout(ctx, namespaceDiscoveryTimeout)
	defer cancel()
	client, err := s.namespaceDiscoveryClient(ctx, env, cluster)
	if err != nil {
		return fail(502, "NAMESPACE_DISCOVERY_FAILED", namespaceDiscoveryMessage(ctx, err))
	}
	live, err := listLiveNamespaces(ctx, client)
	if err != nil {
		return fail(502, "NAMESPACE_DISCOVERY_FAILED", namespaceDiscoveryMessage(ctx, err))
	}
	for name := range names {
		if ns, ok := live[name]; !ok || ns.terminating {
			return conflict("命名空间 " + name + " 已不存在或正在终止，请刷新候选")
		}
	}
	return nil
}

func attachNamespace(ctx context.Context, tx *sql.Tx, environment, namespace int64, tier string, row store.Row) error {
	if owner := store.Int(row["environment_id"]); owner != 0 && owner != environment {
		return conflict("命名空间已属于其他环境，请先解除关联")
	}
	return store.Update(ctx, tx, "namespaces", namespace, store.Row{"environment_id": environment, "tier": tier, "updated_at": now()})
}
