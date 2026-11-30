package server

import (
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/store"
)

// Show versioned configuration sets and frozen imports in the same view without making a second writable copy.
func (s *Server) configSourceFields(q *Request, t unitTarget, unit store.Row, needle string, sensitive bool) ([]store.Row, error) {
	ctx := q.Context()
	var sets []store.Row
	var err error

	if unit != nil {
		sets, _, err = s.environmentLayers(ctx, "config", store.Int(unit["namespace_id"]), store.Int(unit["project_id"]), t.Service)
		if err != nil {
			return nil, err
		}
		bindings, e := s.resourceLayers(ctx, t.Service, nil)
		if e != nil {
			return nil, e
		}
		sets = append(sets, bindings...)
	} else {
		sets, err = s.DB.Query(ctx, configLayersSQL+" AND c.scope_type='environment' AND c.scope_id=$1 ORDER BY c.id", t.Environment)
		if err != nil {
			return nil, err
		}
		snapshots, e := s.DB.Query(ctx, "SELECT payload FROM environment_inherited WHERE environment_id=$1 AND family='config' AND project_id=0 ORDER BY source_id", t.Environment)
		if e != nil {
			return nil, e
		}
		for _, raw := range snapshots {
			r := store.Object(raw["payload"])
			sets = append(sets, r)
		}
	}
	out := []store.Row{}
	scopeName := map[string]string{"platform": "环境快照", "project": "项目来源快照", "environment": "环境配置集", "service": "部署单元配置集", "namespace": "命名空间配置集", "binding": "绑定资源"}
	for _, r := range sets {
		kind := store.String(r["kind"])
		secret := kind == "secret_env" || kind == "secret_files"
		if sensitive != secret {
			continue
		}
		scope := store.String(r["scope_type"])
		if unit != nil && !sensitive && scope != "service" && scope != "binding" {
			continue
		}

		source := scopeName[scope]
		name := store.String(r["name"])
		if name != "" {
			source += " · " + name
		}
		link := fmt.Sprintf("/configs/%d?environment_id=%d", store.Int(r["id"]), t.Environment)
		if scope == "platform" || scope == "project" {
			link = ""
		}
		if scope == "binding" {
			link = fmt.Sprintf("/environments/%d?tab=bindings&unit_id=%d", t.Environment, t.Service)
		}
		for i, v := range store.Array(r["entries"]) {
			entry := store.Object(v)
			key := store.String(entry["key"])
			if needle != "" && !strings.Contains(strings.ToLower(key+" "+source), needle) {
				continue
			}
			publicKind := kind
			if kind == "files" {
				publicKind = "file"
			} else if kind == "secret_files" {
				publicKind = "secret_file"
			}
			active := !store.Bool(entry["placeholder"])
			used := true
			if t.Bound && secret && scope != "binding" && scope != "service" {
				used = requiredKeys(t.Profile, t.App, "secret_refs")[key] || requiredKeys(t.Profile, t.App, "required_params")[key] || requiredKeys(t.Profile, t.App, "required_params")[name]
				active = active && used
			}
			item := store.Row{"id": fmt.Sprintf("source-%s-%v-%s-%d", scope, r["id"], kind, i), "key": key, "category": "runtime", "kind": publicKind, "secret": secret, "enabled": active, "locked": r["level"] == "global", "has_value": !store.Bool(entry["placeholder"]), "source": source, "version": r["version"], "read_only_source": true, "source_url": link, "groups": []string{name}, "referenced": used}
			if !secret {
				item["value"] = entry["value"]
			}
			out = append(out, item)
		}
	}
	if unit != nil {
		snapshot, err := s.unitSnapshotFields(ctx, t.Environment, unit, sensitive)
		if err != nil {
			return nil, err
		}
		for _, row := range snapshot {
			if needle == "" || strings.Contains(strings.ToLower(store.String(row["key"])+" "+store.String(row["description"])+" 集群快照"), needle) {
				out = append(out, row)
			}
		}
	}
	return out, nil
}
