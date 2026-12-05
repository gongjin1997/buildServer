// Package delivery 提供不访问数据库的配置解析与 Kubernetes 渲染规则。
package delivery

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"swr.local/swr-builder/internal/store"
)

//go:embed parameters.json
var parameterJSON []byte

//go:embed resource-types.json
var resourcesJSON []byte

//go:embed defaults.json
var defaultsJSON []byte
var Parameters []store.Row
var ResourceTypes map[string]store.Row
var Defaults struct {
	Spec    store.Row `json:"spec"`
	Profile store.Row `json:"profile"`
	// Standard holds what a unit created with the standard layout adds to the specification and to its namespace's
	// profile.
	Standard struct {
		Spec    store.Row `json:"spec"`
		Profile store.Row `json:"profile"`
	} `json:"standard"`
}

func init() {
	if e := json.Unmarshal(parameterJSON, &Parameters); e != nil {
		panic(e)
	}
	if e := json.Unmarshal(resourcesJSON, &ResourceTypes); e != nil {
		panic(e)
	}
	if e := json.Unmarshal(defaultsJSON, &Defaults); e != nil {
		panic(e)
	}
}

// RetiredResourceType reports a resource type the deployment configuration no longer uses (Kafka, Kafka 应用 and Nginx
// since 2026-12-04): new resources of the type are refused, existing records stay readable and removable.
func RetiredResourceType(typ string) bool { return store.Bool(ResourceTypes[typ]["retired"]) }

// ConfigPolicy names the configuration precedence rules (部署单元显式值 > 环境基础值; no lock since 2026-12-03) that environments and
// release records follow; an environment whose older overrides still need review carries "review-required".
const ConfigPolicy = "levels-v1"

var ScopeOrder = map[string]int{"platform": 0, "project": 1, "environment": 2, "project_override": 3, "namespace": 3, "service": 5, "binding": 4, "application": 4}

// Resolve 的输入只含当前实体可见的配置集；global 总在 service 与 default 后覆盖。
func Resolve(sets []store.Row, legacy bool) (store.Row, error) {
	layers := append([]store.Row{}, sets...)
	rank := func(r store.Row) int {
		n := ScopeOrder[store.String(r["scope_type"])]
		if !legacy {
			switch store.String(r["level"]) {
			case "service":
				n += 100
			case "global":
				n += 200
			}
		}
		return n
	}
	sort.SliceStable(layers, func(i, j int) bool {
		if rank(layers[i]) == rank(layers[j]) {
			pi, pj := store.Int(layers[i]["source_priority"]), store.Int(layers[j]["source_priority"])
			if pi != pj {
				return pi < pj
			}
			ci, cj := store.Int(layers[i]["catalog_id"]), store.Int(layers[j]["catalog_id"])
			if ci > 0 && cj > 0 {
				return ci < cj
			}
			return store.Int(layers[i]["id"]) < store.Int(layers[j]["id"])
		}
		return rank(layers[i]) < rank(layers[j])
	})
	env, secret, files := map[string]store.Row{}, map[string]store.Row{}, map[string]store.Row{}
	warnings := []string{}
	for _, set := range layers {
		kind := store.String(set["kind"])
		origin := store.Row{"scope_type": set["scope_type"], "scope_id": set["scope_id"], "level": set["level"], "config_set_id": set["id"], "version": set["version"]}
		if label := store.String(set["source_label"]); label != "" {
			origin["source_label"] = label
		}
		if kind == "files" || kind == "secret_files" {
			name := store.String(set["name"])
			if prev := files[name]; prev != nil && store.String(prev["kind"]) != kind {
				return nil, fmt.Errorf("文件 %s 同时被声明为普通与敏感文件", name)
			}
			files[name] = store.Row{"name": name, "kind": kind, "origin": origin, "entries": set["entries"]}
			continue
		}
		target := env
		if kind == "secret_env" {
			target = secret
		}
		for _, raw := range store.Array(set["entries"]) {
			entry := store.Clone(store.Object(raw))
			key := store.String(entry["key"])
			old := target[key]
			if legacy && old != nil && store.Bool(old["locked"]) {
				warnings = append(warnings, key+" 被上层锁定")
				continue
			}
			entry["origin"] = origin
			overridden := []any{}
			if old != nil {
				overridden = append(overridden, old["origin"])
				overridden = append(overridden, store.Array(old["overrides"])...)
			}
			entry["overrides"] = overridden
			target[key] = entry
		}
	}
	for k := range env {
		if secret[k] != nil {
			return nil, fmt.Errorf("%s 同时存在普通与敏感配置，请先解决冲突", k)
		}
	}
	flatten := func(m map[string]store.Row) []any {
		keys := []string{}
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := []any{}
		for _, k := range keys {
			out = append(out, m[k])
		}
		return out
	}
	return store.Row{"env": flatten(env), "secret_env": flatten(secret), "files": flatten(files), "warnings": warnings, "policy": ConfigPolicy}, nil
}
func PublicEntry(e store.Row) store.Row {
	out := store.Clone(e)
	if _, ok := out["binding_ref"]; ok {
		delete(out, "binding_ref")
		out["has_value"] = true
	}
	if _, ok := out["ciphertext"]; ok {
		out["has_value"] = true
		delete(out, "ciphertext")
		delete(out, "value")
	}
	if _, ok := out["resource_ref"]; ok {
		delete(out, "resource_ref")
		out["has_value"] = true
	}
	return out
}
func PublicEffective(r store.Row) store.Row {
	out := store.Clone(r)
	for _, kind := range []string{"env", "secret_env"} {
		entries := []any{}
		for _, raw := range store.Array(out[kind]) {
			entries = append(entries, PublicEntry(store.Object(raw)))
		}
		out[kind] = entries
	}
	files := []any{}
	for _, raw := range store.Array(out["files"]) {
		f := store.Object(raw)
		entries := []any{}
		for _, v := range store.Array(f["entries"]) {
			entries = append(entries, PublicEntry(store.Object(v)))
		}
		f["entries"] = entries
		files = append(files, f)
	}
	out["files"] = files
	return out
}
