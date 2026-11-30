package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/ccebaseline"
	"swr.local/swr-builder/internal/store"
)

// Match a registered target to the baseline that observed its namespace and application.
// Historical baselines may have promoted a workload's custom values to application scope.
// Their original per-workload provenance is still available in Source.
func (s *Server) unitSnapshotFields(ctx context.Context, env int64, unit store.Row, sensitive bool) ([]store.Row, error) {
	targets, err := s.DB.Query(ctx, `SELECT t.kind,t.name,t.container,t.uid,n.name AS namespace_name FROM workload_targets t
	 JOIN namespaces n ON n.id=t.namespace_id WHERE t.service_id=$1 AND n.environment_id=$2 AND n.deleted_at IS NULL`, unit["id"], env)
	if err != nil || len(targets) != 1 {
		return nil, err
	}
	target := targets[0]
	key := strings.Join([]string{store.String(target["namespace_name"]), store.String(target["kind"]), store.String(target["name"]), store.String(target["container"])}, "/")
	receipts, err := s.DB.Query(ctx, "SELECT id,result_json FROM environment_baselines WHERE environment_id=$1 ORDER BY id DESC", env)
	if err != nil {
		return nil, err
	}
	for _, receipt := range receipts {
		ids := store.Object(store.Object(receipt["result_json"])["ids"])
		if store.Int(store.Object(ids["namespaces"])[store.String(target["namespace_name"])]) != store.Int(unit["namespace_id"]) {
			continue
		}
		row, err := s.DB.One(ctx, "SELECT plan_json FROM environment_baselines WHERE id=$1 AND environment_id=$2", receipt["id"], env)
		if err != nil {
			return nil, err
		}
		var plan ccebaseline.Plan
		if err := json.Unmarshal([]byte(store.String(row["plan_json"])), &plan); err != nil {
			return nil, err
		}
		for _, workload := range plan.Units {
			if workload.Key != key || store.Int(store.Object(ids["applications"])[workload.AppKey]) != store.Int(unit["app_id"]) {
				continue
			}
			if uid := store.String(target["uid"]); uid != "" && workload.UID != "" && workload.UID != uid {
				return nil, nil
			}
			return observedUnitRows(plan.Fields, workload, sensitive), nil
		}
		// A newer inventory of the same namespace supersedes its previous workload list.
		return nil, nil
	}
	return nil, nil
}

func observedUnitRows(fields []ccebaseline.Field, unit ccebaseline.Unit, sensitive bool) []store.Row {
	type observation struct {
		value           *string
		pending, secret bool
		origin          string
	}
	selected := map[string]observation{}
	for _, field := range fields {
		if field.Category != ccebaseline.CategoryRuntime {
			continue
		}
		lines := []string{}
		for _, line := range strings.Split(field.Source, "\n") {
			if strings.HasPrefix(line, unit.Key+" <- ") {
				lines = append(lines, line)
			}
		}
		if field.Scope == ccebaseline.ScopeUnit {
			if field.Unit != unit.Key {
				continue
			}
		} else if len(lines) == 0 || (field.Scope != ccebaseline.ScopeApplication && !ccebaseline.WorkloadConfigKey(field.Key) && !ccebaseline.IsCustomPropertySource(strings.Join(lines, "\n"))) {
			continue
		}
		origin := "容器环境变量"
		for _, line := range lines {
			_, suffix, ok := strings.Cut(line, "#")
			if ok && strings.HasSuffix(suffix, ".properties") {
				origin = suffix
				break
			}
		}
		current := observation{field.Value, field.Pending || field.Value == nil, field.Secret, origin}
		if previous, exists := selected[field.Key]; exists {
			current.secret = current.secret || previous.secret
			current.pending = current.pending || previous.pending || current.origin != previous.origin || (previous.value != nil && current.value != nil && *previous.value != *current.value)
		}
		selected[field.Key] = current
	}
	keys := make([]string, 0, len(selected))
	for key := range selected {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := []store.Row{}
	for _, key := range keys {
		o := selected[key]
		if sensitive != o.secret {
			continue
		}
		kind := "env"
		if o.secret {
			kind = "secret_env"
		}
		r := store.Row{"id": fmt.Sprintf("snapshot-%x", sha256.Sum256([]byte(unit.Key+"\x00"+key))), "key": key, "category": "runtime", "kind": kind, "secret": o.secret, "enabled": false, "has_value": !o.pending && !o.secret, "read_only_source": true, "source": "集群快照", "description": o.origin, "groups": []string{"集群快照"}}
		if !o.pending && !o.secret {
			r["value"] = *o.value
		}
		out = append(out, r)
	}
	return out
}
