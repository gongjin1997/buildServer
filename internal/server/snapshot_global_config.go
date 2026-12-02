package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"swr.local/swr-builder/internal/ccebaseline"
	"swr.local/swr-builder/internal/store"
)

func emptySharedSeed(row store.Row) bool {
	return !store.Bool(row["common_has_default"]) && store.Bool(row["inherit_common"]) && store.Int(row["version"]) == 1 && row["value_text"] == nil && row["ciphertext"] == nil &&
		!store.Bool(row["locked"]) && !store.Bool(store.Object(row["definition"])["secret"]) && store.Object(row["definition"])["baseline_source"] == nil
}

func snapshotOutput(source string) string {
	for _, line := range strings.Split(source, "\n") {
		_, name, _ := strings.Cut(line, "#")
		switch name {
		case "application-iac.properties", "iac.properties", "iac":
			return "application-iac.properties"
		case "application-global.properties", "global.properties", "global", "application-custom.properties", "custom.properties":
			return "application-global.properties"
		case "application.properties":
			return "application.properties"
		}
	}
	return "运行变量 ConfigMap"
}

// Record a candidate for review. Existing operator values, overrides, locks and
// recycled definitions keep their identities and values.
func setObservedDefault(ctx context.Context, tx *sql.Tx, row store.Row, f ccebaseline.Field) error {
	d := store.Object(row["definition"])
	d["baseline_source"], d["snapshot_file_property"], d["output_file"] = f.Source, strings.Contains(f.Source, ".properties"), snapshotOutput(f.Source)
	_, err := tx.ExecContext(ctx, "UPDATE environment_catalog SET definition=$1,value_text=$2,enabled=FALSE,inherit_common=FALSE,version=version+1 WHERE id=$3", store.JSON(d), *f.Value, row["id"])
	return err
}

type environmentSnapshot struct {
	fields []ccebaseline.Field
	units  map[string]ccebaseline.Unit
	appIDs map[string]int64
}

func currentSnapshot(ctx context.Context, db store.Queryer, env int64) (environmentSnapshot, error) {
	result := environmentSnapshot{units: map[string]ccebaseline.Unit{}, appIDs: map[string]int64{}}
	spaces, err := store.Query(ctx, db, "SELECT id,name FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL", env)
	if err != nil || len(spaces) == 0 {
		return result, err
	}
	remaining := map[string]int64{}
	for _, n := range spaces {
		remaining[store.String(n["name"])] = store.Int(n["id"])
	}
	receipts, err := store.Query(ctx, db, "SELECT id,result_json FROM environment_baselines WHERE environment_id=$1 ORDER BY id DESC", env)
	if err != nil {
		return result, err
	}
	var fields []ccebaseline.Field
	receiptKeys := map[string]int64{}
	multiple := map[string]bool{}
	var units []ccebaseline.Unit
	for _, receipt := range receipts {
		ids := store.Object(store.Object(receipt["result_json"])["ids"])
		selected := map[string]bool{}
		for ns, rid := range store.Object(ids["namespaces"]) {
			if id, ok := remaining[ns]; ok && id == store.Int(rid) {
				selected[ns] = true
				delete(remaining, ns)
			}
		}
		if len(selected) == 0 {
			continue
		}
		row, err := store.One(ctx, db, "SELECT plan_json FROM environment_baselines WHERE id=$1", receipt["id"])
		if err != nil {
			return result, err
		}
		var plan ccebaseline.Plan
		if err = json.Unmarshal([]byte(store.String(row["plan_json"])), &plan); err != nil {
			return result, err
		}
		workloads := map[string]bool{}
		for _, u := range plan.Units {
			if !selected[u.Namespace] {
				continue
			}
			result.units[u.Key] = u
			result.appIDs[u.Key] = store.Int(store.Object(ids["applications"])[u.AppKey])
			workloads[u.Key] = true
			units = append(units, u)
		}
		for _, f := range plan.Fields {
			if f.Category != ccebaseline.CategoryRuntime {
				continue
			}
			var lines []string
			for _, line := range strings.Split(f.Source, "\n") {
				key, _, ok := strings.Cut(line, " <- ")
				if ok && workloads[key] {
					lines = append(lines, line)
				}
			}
			if len(lines) > 0 {
				receiptID := store.Int(receipt["id"])
				if prior := receiptKeys[f.Key]; prior != 0 && prior != receiptID {
					multiple[f.Key] = true
				}
				receiptKeys[f.Key] = receiptID
				f.Source = strings.Join(lines, "\n")
				fields = append(fields, f)
			}
		}
		if len(remaining) == 0 {
			break
		}
	}
	var scoped []ccebaseline.Field
	for _, f := range fields {
		if !multiple[f.Key] || f.Scope != ccebaseline.ScopeEnvironment {
			scoped = append(scoped, f)
			continue
		}
		for _, line := range strings.Split(f.Source, "\n") {
			target, _, _ := strings.Cut(line, " <- ")
			u := result.units[target]
			local := f
			local.Scope, local.Source, local.Unit, local.AppKey, local.Namespace, local.ProjectKey = ccebaseline.ScopeUnit, line, target, u.AppKey, u.Namespace, u.ProjectKey
			scoped = append(scoped, local)
		}
	}
	result.fields = ccebaseline.SharedRuntimeFields(scoped, units)
	return result, nil
}

func backfillSnapshotGlobals(ctx context.Context, tx *sql.Tx, env int64) error {
	view, err := currentSnapshot(ctx, tx, env)
	if err != nil || len(view.fields) == 0 {
		return err
	}
	rows, err := store.Query(ctx, tx, "SELECT c.*,EXISTS(SELECT 1 FROM common_render_keys k WHERE k.key_name=c.key_name AND k.default_value IS NOT NULL) AS common_has_default FROM environment_catalog c WHERE environment_id=$1 AND category='runtime' AND app_id=0 AND project_id=0 AND level IN ('default','global') ORDER BY id", env)
	if err != nil {
		return err
	}
	existing := map[string]store.Row{}
	for _, r := range rows {
		existing[store.String(r["key_name"])] = r
	}
	// Mixed secret/ordinary historical sources never create a public baseline.
	private := map[string]bool{}
	secretRows, err := store.Query(ctx, tx, "SELECT key_name,definition FROM environment_catalog WHERE environment_id=$1 AND category='runtime'", env)
	if err != nil {
		return err
	}
	for _, r := range secretRows {
		if store.Bool(store.Object(r["definition"])["secret"]) {
			private[store.String(r["key_name"])] = true
		}
	}
	for _, f := range view.fields {
		if f.Secret {
			private[f.Key] = true
		}
	}
	for _, f := range view.fields {
		if f.Scope != ccebaseline.ScopeEnvironment || private[f.Key] || ccebaseline.WorkloadConfigKey(f.Key) || sensitiveCatalogKeys[f.Key] || !requestKey.MatchString(f.Key) {
			continue
		}
		// application.properties only lists the Spring profiles; the platform writes that file itself.
		if snapshotOutput(f.Source) == "application.properties" {
			continue
		}
		if r := existing[f.Key]; r != nil {
			if r["deleted_at"] == nil && f.Value != nil && !f.Pending && emptySharedSeed(r) {
				if err = setObservedDefault(ctx, tx, r, f); err != nil {
					return err
				}
			}
			continue
		}
		_, category, d, err := baselineFieldDefinition(f)
		if err != nil {
			return err
		}
		d["baseline_source"], d["snapshot_file_property"], d["output_file"] = f.Source, strings.Contains(f.Source, ".properties"), snapshotOutput(f.Source)
		if _, err = store.Insert(ctx, tx, "environment_catalog", store.Row{"environment_id": env, "category": category, "key_name": f.Key, "level": "default", "definition": store.JSON(d), "value_text": f.Value, "enabled": false, "usage_scoped": true}); err != nil {
			return err
		}
	}
	return nil
}
