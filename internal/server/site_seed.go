package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/siteseed"
	"swr.local/swr-builder/internal/store"
)

const siteSeedActor = "现场铺底"

// applySiteSeed applies the site seed bundle found in the seed directory. Each environment of a bundle is seeded
// once: a receipt records it, so an environment an administrator later deletes or edits is never seeded again.
// A step that fails leaves no receipt and is retried at the next start; every step is safe to repeat.
// The result maps environment codes to what happened; a bundle problem never stops the platform from starting.
func (s *Server) applySiteSeed(ctx context.Context) (store.Row, error) {
	bundle, err := siteseed.Load(s.Config.SeedDir)
	if err != nil || bundle == nil {
		return nil, err
	}
	// One replica seeds at a time; the others wait here and then find the receipts.
	guard, err := s.DB.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer guard.Rollback()
	if _, err = guard.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", advisoryLockKey("site-seed")); err != nil {
		return nil, err
	}
	summary := store.Row{}
	var actor *access.Principal
	for _, env := range bundle.Environments {
		if _, e := s.DB.One(ctx, "SELECT id FROM site_seed_receipts WHERE bundle_name=$1 AND LOWER(environment_code)=LOWER($2)", bundle.Name, env.Code); e == nil {
			continue
		} else if !errors.Is(e, sql.ErrNoRows) {
			return summary, e
		}
		if actor == nil {
			if actor, err = s.systemPrincipal(ctx, siteSeedActor); err != nil {
				return summary, err
			}
		}
		result, e := s.seedEnvironment(ctx, actor, bundle, env)
		if e != nil {
			if ctx.Err() != nil {
				return summary, e
			}
			slog.Error("环境铺底未完成，下次启动时重试", "bundle", bundle.Name, "environment", env.Code, "error", e)
			summary[env.Code] = store.Row{"error": e.Error()}
			continue
		}
		id := store.Int(result["environment_id"])
		e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			if _, err := store.Insert(ctx, tx, "site_seed_receipts", store.Row{"bundle_name": bundle.Name, "environment_code": env.Code, "environment_id": id,
				"bundle_digest": bundle.Digest, "result_json": store.JSON(result)}); err != nil {
				return err
			}
			return insertAudit(ctx, tx, actor, "environment.site_seed.apply", store.String(id), "", store.Row{"bundle": bundle.Name, "bundle_digest": bundle.Digest, "environment": env.Code, "result": result})
		})
		if e != nil {
			return summary, e
		}
		slog.Info("环境铺底完成", "bundle", bundle.Name, "environment", env.Code, "environment_id", id)
		summary[env.Code] = result
	}
	return summary, guard.Commit()
}

func (s *Server) seedEnvironment(ctx context.Context, actor *access.Principal, bundle *siteseed.Bundle, env siteseed.Environment) (store.Row, error) {
	result := store.Row{}
	id, err := s.seedEnvironmentRecord(ctx, actor, bundle, env, result)
	if err != nil {
		return nil, err
	}
	result["environment_id"] = id
	path := map[string]string{"id": strconv.FormatInt(id, 10)}
	if input, e := bundle.BaselineInput(env); e != nil {
		return nil, e
	} else if input != nil {
		if result["baseline"], err = s.seedBaseline(ctx, actor, id, env, input); err != nil {
			return nil, fmt.Errorf("集群快照铺底：%w", err)
		}
		if result["units"], err = s.seedDraftUnits(ctx, actor, path); err != nil {
			return nil, fmt.Errorf("登记快照工作负载：%w", err)
		}
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if _, e := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id); e != nil {
			return e
		}
		// Shared values the snapshot proved for the whole environment arrive first as candidates;
		// the bundle then confirms the ones the site's workloads use.
		if e := backfillSnapshotGlobals(ctx, tx, id); e != nil {
			return e
		}
		shared, e := seedSharedValues(ctx, tx, id, 0, env.Shared)
		if e != nil {
			return e
		}
		result["shared"] = shared
		projects := store.Row{}
		for _, p := range env.Projects {
			row, e := store.One(ctx, tx, "SELECT id FROM projects WHERE slug=$1 AND deleted_at IS NULL", p.Project)
			if errors.Is(e, sql.ErrNoRows) {
				projects[p.Project] = store.Row{"skipped": "项目不存在"}
				continue
			}
			if e != nil {
				return e
			}
			if projects[p.Project], e = seedSharedValues(ctx, tx, id, store.Int(row["id"]), p.Shared); e != nil {
				return e
			}
		}
		result["projects"] = projects
		slots, e := seedSlotNames(ctx, tx, id, env.Slots)
		result["slots"] = slots
		return e
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// seedEnvironmentRecord returns the environment for a bundle entry, creating it when its code is free. An existing
// environment is adopted as it is. Only an environment that nothing depends on yet takes the bundle's tier.
func (s *Server) seedEnvironmentRecord(ctx context.Context, actor *access.Principal, bundle *siteseed.Bundle, env siteseed.Environment, result store.Row) (int64, error) {
	row, err := s.DB.One(ctx, "SELECT id,tier FROM environments WHERE LOWER(code)=LOWER($1) AND deleted_at IS NULL", env.Code)
	if errors.Is(err, sql.ErrNoRows) {
		body := store.Row{"code": env.Code, "name": env.Name, "tier": env.Tier, "description": env.Description, "platform": "cce", "region": env.Region}
		for key, value := range map[string]string{"arch": env.Arch, "slice": env.Slice, "docker_env": env.DockerEnv} {
			if value != "" {
				body[key] = value
			}
		}
		created, e := s.internalCall(ctx, actor, "POST", "/api/environments", nil, body, map[string]string{"Idempotency-Key": "site-seed/" + bundle.Name + "/" + strings.ToLower(env.Code)})
		if e != nil {
			return 0, fmt.Errorf("创建环境：%w", e)
		}
		result["environment"] = "created"
		return store.Int(store.Object(created)["id"]), nil
	}
	if err != nil {
		return 0, err
	}
	id := store.Int(row["id"])
	result["environment"] = "adopted"
	if row["tier"] == env.Tier {
		return id, nil
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		used, e := store.One(ctx, tx, `SELECT (SELECT COUNT(*) FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL)
 + (SELECT COUNT(*) FROM environment_selections WHERE environment_id=$1) + (SELECT COUNT(*) FROM services WHERE environment_id=$1 AND deleted_at IS NULL) AS n`, id)
		if e != nil {
			return e
		}
		if store.Int(used["n"]) > 0 {
			return fmt.Errorf("环境 %s 已在使用且级别为 %s，与铺底包的 %s 不一致", env.Code, row["tier"], env.Tier)
		}
		if _, e = tx.ExecContext(ctx, "UPDATE environments SET tier=$1,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$2", env.Tier, id); e != nil {
			return e
		}
		return insertAudit(ctx, tx, actor, "environment.site_seed.tier", store.String(id), "", store.Row{"from": row["tier"], "to": env.Tier, "bundle": bundle.Name})
	})
	if err == nil {
		result["tier_aligned"] = store.Row{"from": row["tier"], "to": env.Tier}
	}
	return id, err
}

// seedBaseline runs the cluster snapshot baseline the way an administrator does: preview, then confirm.
func (s *Server) seedBaseline(ctx context.Context, actor *access.Principal, id int64, env siteseed.Environment, input []byte) (store.Row, error) {
	var body store.Row
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return nil, fmt.Errorf("集群快照不是有效的 JSON")
	}
	if env.Cluster != "" {
		clusters, err := s.DB.Query(ctx, "SELECT id FROM clusters WHERE name=$1 AND deleted_at IS NULL", env.Cluster)
		if err != nil {
			return nil, err
		}
		if len(clusters) != 1 {
			return nil, fmt.Errorf("没有找到唯一的集群连接「%s」", env.Cluster)
		}
		body["cluster_id"] = clusters[0]["id"]
	}
	path := map[string]string{"id": strconv.FormatInt(id, 10)}
	call := func(action string) (store.Row, error) {
		q, err := s.internalRequest(ctx, actor, "POST", "/api/environments/"+path["id"]+"/cce-baseline/"+action, path, body)
		if err != nil {
			return nil, err
		}
		out, err := s.cceBaseline(q, action == "apply")
		return store.Object(out), err
	}
	preview, err := call("preview")
	if err != nil {
		return nil, err
	}
	if store.Bool(preview["already_applied"]) {
		return store.Row{"already_applied": true, "counts": preview["counts"]}, nil
	}
	body["preview_token"] = preview["preview_token"]
	applied, err := call("apply")
	if err != nil {
		return nil, err
	}
	return store.Row{"id": applied["id"], "counts": applied["counts"]}, nil
}

// seedDraftUnits registers the snapshot's workloads as units that wait for online verification.
func (s *Server) seedDraftUnits(ctx context.Context, actor *access.Principal, path map[string]string) (store.Row, error) {
	target := "/api/environments/" + path["id"] + "/snapshot-units"
	q, err := s.internalRequest(ctx, actor, "GET", target, path, nil)
	if err != nil {
		return nil, err
	}
	plan, err := s.snapshotUnits(q, false)
	if err != nil {
		return nil, err
	}
	if store.Int(store.Object(plan)["create"]) == 0 {
		return store.Row{"created": 0}, nil
	}
	if q, err = s.internalRequest(ctx, actor, "POST", target, path, store.Row{"plan_hash": store.Object(plan)["plan_hash"]}); err != nil {
		return nil, err
	}
	created, err := s.snapshotUnits(q, true)
	if err != nil {
		return nil, err
	}
	return store.Row{"created": store.Object(created)["created"]}, nil
}

// seedSharedValues writes the bundle's values for the environment (project 0) or as the overrides of one project.
// It fills only rows nobody has decided yet: a key without a value, a value inherited from the common library,
// a value the cluster snapshot proposed, or a platform default that was never edited. Locked rows, rows an
// administrator gave a value and sensitive keys stay as they are. A key can exist in more than one category (the
// structure parameters do); every undecided environment-level row of the key receives the value, so no older
// proposal outranks it.
func seedSharedValues(ctx context.Context, tx *sql.Tx, env, project int64, values []siteseed.Value) (store.Row, error) {
	counts := store.Row{"create": 0, "update": 0, "keep": 0}
	bump := func(key string) { counts[key] = store.Int(counts[key]) + 1 }
	rows, err := store.Query(ctx, tx, `SELECT c.id,c.key_name,c.category,c.level,c.app_id,c.project_id,c.version,c.definition,c.value_text,c.ciphertext,c.enabled,c.locked,
 k.output_file AS common_file FROM environment_catalog c LEFT JOIN common_render_keys k ON k.key_name=c.key_name AND k.category=c.category AND k.level=c.level AND c.project_id=0
 WHERE c.environment_id=$1 AND c.category IN ('runtime','structure') AND c.app_id=0 AND c.project_id IN (0,$2) AND c.deleted_at IS NULL ORDER BY c.id`, env, project)
	if err != nil {
		return nil, err
	}
	base, own := map[string][]store.Row{}, map[string]store.Row{}
	for _, r := range rows {
		if store.Int(store.Object(r["definition"])["owner_unit"]) > 0 || strings.HasPrefix(store.String(r["level"]), "unit-") {
			continue
		}
		key := store.String(r["key_name"])
		if store.Int(r["project_id"]) == 0 {
			base[key] = append(base[key], r)
		} else if r["category"] == "runtime" {
			own[key] = r
		}
	}
	// Undecided: no value yet, a value the cluster snapshot proposed, or a platform default nobody has edited.
	undecided := func(r store.Row) bool {
		d := store.Object(r["definition"])
		return !store.Bool(r["locked"]) && r["ciphertext"] == nil && !store.Bool(d["secret"]) &&
			(r["value_text"] == nil || d["baseline_source"] != nil || baselineUntouchedDefault(r))
	}
	definition := func(v siteseed.Value, from store.Row) store.Row {
		d := store.Clone(store.Object(from["definition"]))
		if len(d) == 0 {
			group := v.Group
			if group == "" {
				group = "CCE 共享配置"
			}
			d = store.Row{"category": "runtime", "kind": "env", "secret": false, "groups": []string{group}, "key": v.Key, "level": "default"}
			if v.Secret {
				d["kind"], d["secret"] = "secret_env", true
			}
		}
		if store.String(d["description"]) == "" && v.Description != "" {
			d["description"] = v.Description
		}
		if v.File != "" && store.String(from["common_file"]) == "" && store.String(d["output_file"]) == "" {
			d["output_file"] = v.File
		}
		return d
	}
	write := func(r store.Row, v siteseed.Value) error {
		if r["value_text"] != nil && store.String(r["value_text"]) == *v.Value && store.Bool(r["enabled"]) {
			bump("keep")
			return nil
		}
		_, e := tx.ExecContext(ctx, "UPDATE environment_catalog SET definition=$1,value_text=$2,enabled=TRUE,inherit_common=FALSE,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$3",
			store.JSON(definition(v, r)), *v.Value, r["id"])
		if e == nil {
			bump("update")
		}
		return e
	}
	for _, v := range values {
		found := base[v.Key]
		if len(found) == 0 {
			// The environment keeps the definition even when only projects carry a value.
			fields := store.Row{"environment_id": env, "category": "runtime", "key_name": v.Key, "level": "default", "definition": store.JSON(definition(v, nil)),
				"usage_scoped": true, "enabled": v.Secret}
			if project == 0 && !v.Secret {
				fields["value_text"], fields["enabled"] = *v.Value, true
			}
			id, e := store.Insert(ctx, tx, "environment_catalog", fields)
			if e != nil {
				return nil, e
			}
			bump("create")
			found = []store.Row{{"id": id, "key_name": v.Key, "category": "runtime", "level": "default", "definition": fields["definition"], "value_text": fields["value_text"], "enabled": fields["enabled"]}}
			base[v.Key] = found
			if project == 0 {
				continue
			}
		}
		if v.Secret {
			// A sensitive key gets its value from an administrator, never from a bundle.
			bump("keep")
			continue
		}
		if project == 0 {
			for _, r := range found {
				if !undecided(r) {
					bump("keep")
					continue
				}
				if e := write(r, v); e != nil {
					return nil, e
				}
			}
			continue
		}
		// Projects differ here, so a value the snapshot proposed for the whole environment does not hold.
		for _, r := range found {
			if r["category"] == "runtime" && !store.Bool(r["enabled"]) && r["value_text"] != nil && store.Object(r["definition"])["baseline_source"] != nil {
				if _, e := tx.ExecContext(ctx, "UPDATE environment_catalog SET value_text=NULL,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$1", r["id"]); e != nil {
					return nil, e
				}
				r["value_text"] = nil
			}
		}
		if store.Bool(store.Object(found[0]["definition"])["secret"]) {
			bump("keep")
			continue
		}
		target := own[v.Key]
		if target == nil {
			d := definition(v, found[0])
			d["level"] = "project"
			if _, e := store.Insert(ctx, tx, "environment_catalog", store.Row{"environment_id": env, "category": "runtime", "key_name": v.Key, "level": "project", "project_id": project,
				"definition": store.JSON(d), "value_text": *v.Value, "enabled": true}); e != nil {
				return nil, e
			}
			bump("create")
			continue
		}
		if !undecided(target) {
			bump("keep")
			continue
		}
		if e := write(target, v); e != nil {
			return nil, e
		}
	}
	return counts, nil
}

// seedSlotNames gives the environment's resource items the instance names the site uses. A name an administrator
// chose, or an item the environment does not have, is left alone.
func seedSlotNames(ctx context.Context, tx *sql.Tx, env int64, slots map[string]string) (store.Row, error) {
	renamed := store.Row{}
	if len(slots) == 0 {
		return renamed, nil
	}
	row, err := store.One(ctx, tx, "SELECT code FROM environments WHERE id=$1", env)
	if err != nil {
		return nil, err
	}
	for requirement, name := range slots {
		initial := store.String(row["code"]) + "-" + strings.ReplaceAll(requirement, "_", "-")
		done, e := tx.ExecContext(ctx, "UPDATE environment_resource_slots SET name=$1 WHERE environment_id=$2 AND requirement=$3 AND name=$4", name, env, requirement, initial)
		if e != nil {
			return nil, e
		}
		if n, _ := done.RowsAffected(); n > 0 {
			renamed[requirement] = name
		}
	}
	return renamed, nil
}
