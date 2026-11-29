package server

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func indexCatalogDefinitions(catalogs ...[]store.Row) map[string]store.Row {
	definitions := map[string]store.Row{}
	for _, catalog := range catalogs {
		for _, d := range catalog {
			definitions[definitionKey(d["category"], d["key"], d["level"])] = d
		}
	}
	return definitions
}

var (
	apSeedDefinitions        = indexCatalogDefinitions(delivery.APSeedCatalog)
	definitionsAfterAP       = indexCatalogDefinitions(delivery.EnvironmentCatalog, delivery.RetiredEnvironmentCatalog, delivery.RetiredAnalyticsCatalog)
	analyticsSeedDefinitions = indexCatalogDefinitions(delivery.RetiredAnalyticsCatalog)
	unusedSeedDefinitions    = indexCatalogDefinitions(delivery.RetiredEnvironmentCatalog)
)

// Earlier releases normalized shared AP/TP definitions in one transaction. Both
// unchanged anchors must still belong to the original batch before treating a
// version-two row as an untouched seed.
func apNormalizationBatch(rows []store.Row) store.Row {
	var batch store.Row
	for _, r := range rows {
		if r["category"] != "runtime" || r["level"] != "global" || store.Int(r["version"]) != 2 || !store.Bool(r["untouched"]) {
			continue
		}
		if r["key_name"] != "GAUSS_PASSWORD" && r["key_name"] != "OBS_BUCKET_NAME_HGC" {
			continue
		}
		std := definitionsAfterAP[definitionKey(r["category"], r["key_name"], r["level"])]
		if store.Digest(store.Object(r["definition"])) != store.Digest(std) {
			continue
		}
		if batch != nil && batch["seed_tx"] == r["seed_tx"] && batch["seed_time"] == r["seed_time"] {
			return batch
		}
		batch = r
	}
	return nil
}

func retiredSeedDefinition(identity string, from int64) store.Row {
	if from < 3 {
		if std := analyticsSeedDefinitions[identity]; std != nil {
			return std
		}
	}
	return unusedSeedDefinitions[identity]
}

// The caller holds the environment lock used by catalog and template writes.
func retireCatalogSeeds(ctx context.Context, tx *sql.Tx, eid, from int64) error {
	rows, err := store.Query(ctx, tx, `SELECT c.id,c.category,c.key_name,c.level,c.definition,c.version,
		CAST(c.xmin AS text) AS seed_tx,CAST(c.updated_at AS text) AS seed_time,
		(c.app_id=0 AND c.value_text IS NULL AND c.ciphertext IS NULL AND c.bindings='[]'
			AND c.enabled=FALSE AND c.locked=FALSE AND c.usage_scoped=FALSE
			AND NOT EXISTS (SELECT 1 FROM unit_config_values u WHERE u.field_id=c.id)) AS untouched
		FROM environment_catalog c WHERE c.environment_id=$1 AND c.deleted_at IS NULL AND c.category IN ('runtime','request','architecture')
		ORDER BY c.id FOR UPDATE OF c`, eid)
	if err != nil || len(rows) == 0 {
		return err
	}
	candidates := make(map[string]bool, len(rows))
	for _, r := range rows {
		candidates[store.String(r["key_name"])] = true
	}
	declared, err := declaredCatalogKeys(ctx, tx, eid, candidates)
	if err != nil {
		return err
	}
	batch := apNormalizationBatch(rows)
	var ids []any
	var placeholders []string
	for _, r := range rows {
		key := store.String(r["key_name"])
		id := store.Int(r["id"])
		d := store.Object(r["definition"])
		identity := definitionKey(r["category"], key, r["level"])
		used := declared.keys[key] || declared.ids[id]
		version := store.Int(r["version"])
		unchangedBatch := batch != nil && apSeedDefinitions[identity] != nil && version == 2 &&
			r["seed_tx"] == batch["seed_tx"] && r["seed_time"] == batch["seed_time"]
		untouched := !used && store.Bool(r["untouched"]) && (version == 1 || unchangedBatch)
		retired := retiredSeedDefinition(identity, from)
		remove := untouched && retired != nil && store.Digest(d) == store.Digest(retired)

		// Application copies can retain the original source level in their definition.
		// Only the original AP flow and group metadata may be normalized.
		if from < 2 && !remove && d["category"] == r["category"] && d["key"] == key {
			sourceIdentity := definitionKey(d["category"], key, d["level"])
			ap := apSeedDefinitions[sourceIdentity]
			if ap != nil && store.Digest(d["flows"]) == store.Digest(ap["flows"]) && store.Digest(d["groups"]) == store.Digest(ap["groups"]) {
				std := definitionsAfterAP[sourceIdentity]
				if untouched && version == 1 && store.Digest(d) == store.Digest(ap) && (std == nil || retired != nil) {
					remove = true
				} else {
					if std == nil {
						d["flows"], d["groups"] = []string{}, []string{"自定义"}
					} else {
						d["flows"], d["groups"] = std["flows"], std["groups"]
					}
					if _, err = tx.ExecContext(ctx, "UPDATE environment_catalog SET definition=$1,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$2", store.JSON(d), id); err != nil {
						return err
					}
				}
			}
		}
		if remove {
			ids = append(ids, id)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(ids)))
		}
	}
	if len(ids) > 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM environment_catalog WHERE id IN ("+strings.Join(placeholders, ",")+")", ids...)
	}
	return err
}

func (s *Server) upgradeEnvironmentCatalogs(ctx context.Context) error {
	// Pending environments are seeded in the same transaction as isolation.
	envs, err := s.DB.Query(ctx, "SELECT id FROM environments WHERE catalog_version<$1 AND isolation_status<>'pending' AND deleted_at IS NULL ORDER BY id", delivery.CatalogVersion)
	if err != nil {
		return err
	}
	for _, row := range envs {
		if err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			env, err := store.One(ctx, tx, "SELECT * FROM environments WHERE id=$1 FOR UPDATE", row["id"])
			if err != nil || store.Int(env["catalog_version"]) >= delivery.CatalogVersion || env["deleted_at"] != nil || env["isolation_status"] == "pending" {
				return err
			}
			return seedCatalog(ctx, tx, env)
		}); err != nil {
			// One environment's catalog upgrade must not stop the whole service; it is retried at the next start.
			if ctx.Err() != nil {
				return err
			}
			slog.Error("环境目录升级失败，下次启动时重试", "environment_id", row["id"], "error", err)
		}
	}
	return nil
}
