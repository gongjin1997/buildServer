package server

import (
	"context"
	"database/sql"

	"swr.local/swr-builder/internal/store"
)

// Existing definitions (including edited or recycled ones) belong to the environment.
func seedInfrastructureParameters(ctx context.Context, tx *sql.Tx, env int64) error {
	rows, err := store.Query(ctx, tx, `SELECT k.key_name,k.source_fields,k.description FROM infrastructure_config_keys k
 WHERE k.resource_type='environment' AND NOT EXISTS (SELECT 1 FROM environment_catalog c WHERE c.environment_id=$1 AND c.category='request'
 AND c.level='global' AND c.project_id=0 AND c.app_id=0 AND c.key_name=k.key_name) ORDER BY k.key_name`, env)
	if err != nil {
		return err
	}
	for _, r := range rows {
		d := store.Row{"category": "request", "key": r["key_name"], "level": "global", "groups": []string{store.String(r["source_fields"])}, "description": r["description"], "secret": false}
		if _, err = tx.ExecContext(ctx, "INSERT INTO environment_catalog(environment_id,category,key_name,level,definition) VALUES($1,'request',$2,'global',$3)", env, r["key_name"], store.JSON(d)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) infrastructureKeyDefinitions(ctx context.Context) (map[string][]store.Row, error) {
	rows, e := s.DB.Query(ctx, "SELECT resource_type,key_name,source_fields,output_file,description,sensitive FROM infrastructure_config_keys WHERE resource_type<>'environment' ORDER BY resource_type,output_file,key_name")
	out := map[string][]store.Row{}
	for _, r := range rows {
		typ := store.String(r["resource_type"])
		out[typ] = append(out[typ], r)
	}
	return out, e
}
