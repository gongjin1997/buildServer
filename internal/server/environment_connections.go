package server

import (
	"context"
	"database/sql"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const effectiveClusterConnection = `SELECT c.id AS cluster_id,c.version AS version,
	c.server AS server,c.credential_encrypted AS credential FROM clusters c
	WHERE c.id=$1 AND c.deleted_at IS NULL`

func pinCluster(ctx context.Context, tx *sql.Tx, env, cluster int64, refresh bool) error {
	if env == 0 || cluster == 0 {
		return nil
	}
	if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env); err != nil {
		return err
	}
	old, err := store.Query(ctx, tx, "SELECT cluster_id FROM environment_cluster_connections WHERE environment_id=$1 AND cluster_id=$2", env, cluster)
	if err != nil {
		return err
	}
	if len(old) > 0 && !refresh {
		return nil
	}
	r, err := store.One(ctx, tx, "SELECT server,credential_encrypted,updated_at,version FROM clusters WHERE id=$1 AND deleted_at IS NULL", cluster)
	if err != nil {
		return err
	}
	if len(old) > 0 {
		_, err = tx.ExecContext(ctx, "UPDATE environment_cluster_connections SET server=$1,credential=$2,pinned_at=$3,version=$6 WHERE environment_id=$4 AND cluster_id=$5", r["server"], r["credential_encrypted"], r["updated_at"], env, cluster, r["version"])
	} else {
		_, err = tx.ExecContext(ctx, "INSERT INTO environment_cluster_connections(environment_id,cluster_id,server,credential,pinned_at,version) VALUES($1,$2,$3,$4,$5,$6)", env, cluster, r["server"], r["credential_encrypted"], r["updated_at"], r["version"])
	}
	return err
}
func (s *Server) kubeForNamespace(ctx context.Context, ns store.Row) (*delivery.KubeClient, error) {
	return s.kubeForNamespaceCredential(ctx, ns, false)
}

func (s *Server) kubeForNamespaceCredential(ctx context.Context, ns store.Row, genericOnly bool) (*delivery.KubeClient, error) {
	cid := store.Int(ns["cluster_id"])
	row, err := s.get(ctx, "clusters", cid)
	if err != nil {
		return nil, err
	}
	return s.kubeForClusterCredential(ctx, store.String(row["server"]), store.String(row["credential_encrypted"]), genericOnly)
}
