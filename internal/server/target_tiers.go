package server

import (
	"context"
	"database/sql"
	"swr.local/swr-builder/internal/store"
)

func clusterTier(ctx context.Context, db store.Queryer, id any, tier string) error {
	c, err := store.One(ctx, db, "SELECT enabled,status,tiers FROM clusters WHERE id=$1 AND deleted_at IS NULL", id)
	if err != nil {
		return err
	}
	if !store.Bool(c["enabled"]) || c["status"] == "draft" {
		return conflict("集群连接尚未配置或已停用")
	}
	if !usableInTier(c["tiers"], tier) {
		return conflict("集群的适用级别与环境不匹配")
	}
	return nil
}
func (s *Server) validateEnvironmentTargets(ctx context.Context, tx *sql.Tx, id int64, tier string) error {
	rows, err := store.Query(ctx, tx, `SELECT DISTINCT c.tiers FROM clusters c JOIN namespaces n ON c.id=n.cluster_id WHERE n.environment_id=$1 AND n.deleted_at IS NULL
		UNION SELECT c.tiers FROM clusters c JOIN environment_selections e ON c.id=e.target_id WHERE e.environment_id=$1 AND e.target_type='cluster'
		UNION SELECT p.tiers FROM registry_connections p JOIN environment_selections e ON p.resource_id=e.target_id WHERE e.environment_id=$1 AND e.target_type='swr'`, id)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !usableInTier(r["tiers"], tier) {
			return conflict("已绑定连接不适用所选级别，请先调整连接标签或绑定")
		}
	}
	return nil
}
