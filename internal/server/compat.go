package server

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var resourcePlaceholder = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// resourceLayers 将绑定版本固定到解析结果；敏感导出只保存密文引用，不在快照中保存明文。
func (s *Server) resourceLayers(ctx context.Context, serviceID int64, pins []any) ([]store.Row, error) {
	rows := []store.Row{}
	if pins == nil {
		var e error
		rows, e = s.serviceBindingPins(ctx, serviceID)
		if e != nil {
			return nil, e
		}
	} else {
		for _, p := range pins {
			rows = append(rows, store.Object(p))
		}
	}
	layers := []store.Row{}
	for _, pin := range rows {
		id := store.Int(pin["resource_id"])
		chain := []store.Row{}
		seen := map[int64]bool{}
		version := store.Int(pin["version"])
		parentVersions := map[int64]int64{}
		for _, x := range store.Array(pin["chain"]) {
			p := store.Object(x)
			parentVersions[store.Int(p["resource_id"])] = store.Int(p["version"])
		}
		queue := []struct{ id, ver int64 }{{id, version}}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if cur.id <= 0 || seen[cur.id] {
				continue
			}
			seen[cur.id] = true
			query := "SELECT r.*,v.attributes,v.number AS version FROM resources r JOIN resource_versions v ON v.resource_id=r.id WHERE r.id=$1"
			args := []any{cur.id}
			if cur.ver > 0 {
				query += " AND v.number=$2"
				args = append(args, cur.ver)
			} else {
				query += " AND v.id=r.current_version_id"
			}
			r, e := s.DB.One(ctx, query, args...)
			if e != nil {
				return nil, e
			}
			chain = append(chain, r)
			if pid := store.Int(r["parent_id"]); pid > 0 && !seen[pid] {
				queue = append(queue, struct{ id, ver int64 }{pid, parentVersions[pid]})
			}
			if deps, depErr := s.DB.Query(ctx, "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1 ORDER BY dependency_id", cur.id); depErr == nil {
				for _, dep := range deps {
					if did := store.Int(dep["dependency_id"]); did > 0 && !seen[did] {
						queue = append(queue, struct{ id, ver int64 }{did, parentVersions[did]})
					}
				}
			}
		}
		attrs := store.Row{}
		secretKeys := map[string]bool{}
		for i := len(chain) - 1; i >= 0; i-- {
			r := chain[i]
			defs := store.Object(delivery.ResourceTypes[store.String(r["type"])]["attributes"])
			for k, v := range store.Object(r["attributes"]) {
				attrs[k] = v
				secretKeys[k] = store.Bool(store.Object(defs[k])["secret"])
			}
		}
		entries := map[string][]any{"env": {}, "secret_env": {}}
		for _, r := range chain {
			for _, raw := range store.Array(delivery.ResourceTypes[store.String(r["type"])]["exports"]) {
				ex := store.Object(raw)
				kind := store.String(ex["kind"])
				if kind != "env" && kind != "secret_env" {
					continue
				}
				key := store.String(ex["key"])
				pattern := store.String(ex["value"])
				all := key + pattern
				missing := false
				for _, match := range resourcePlaceholder.FindAllStringSubmatch(all, -1) {
					if _, ok := attrs[match[1]]; !ok {
						missing = true
					}
					if kind == "env" && secretKeys[match[1]] {
						return nil, invalid("普通导出不能引用敏感属性")
					}
				}
				if missing {
					continue
				}
				sub := func(pattern string) string {
					return resourcePlaceholder.ReplaceAllStringFunc(pattern, func(m string) string { return store.String(attrs[m[1:len(m)-1]]) })
				}
				key = sub(key)
				if alias := store.String(pin["alias"]); alias != "" {
					key = alias + "_" + key
				}
				entry := store.Row{"key": key}
				if kind == "secret_env" {
					secretNames := []any{}
					for k := range secretKeys {
						if secretKeys[k] {
							secretNames = append(secretNames, k)
						}
					}
					sort.Slice(secretNames, func(i, j int) bool { return store.String(secretNames[i]) < store.String(secretNames[j]) })
					entry["resource_ref"] = store.Row{"attributes": attrs, "secret_keys": secretNames, "template": pattern}
				} else {
					entry["value"] = sub(pattern)
				}
				entries[kind] = append(entries[kind], entry)
			}
		}
		for kind, items := range entries {
			if len(items) > 0 {
				layers = append(layers, store.Row{"id": pin["resource_id"], "scope_type": "binding", "scope_id": serviceID, "level": "default", "kind": kind, "version": pin["version"], "entries": items})
			}
		}
	}
	return layers, nil
}

// levelsSnapshot reports whether a release record was rendered under the configuration levels. Every record written
// since Schema 10 names the policy it followed (the name changed in 2026-12, so any name counts); only older records
// need restoreLegacySnapshot.
func levelsSnapshot(inputs store.Row) bool { return store.String(inputs["config_policy"]) != "" }

// restoreLegacySnapshot 只读取历史版本，沿用原对象布局，不读取新默认配置。
func (s *Server) restoreLegacySnapshot(ctx context.Context, objects []store.Row, inputs store.Row) ([]store.Row, error) {
	sets := []store.Row{}
	for _, raw := range store.Array(inputs["config"]) {
		pin := store.Object(raw)
		r, e := s.DB.One(ctx, "SELECT c.id,c.scope_type,c.scope_id,c.kind,c.name,v.entries,v.number AS version FROM config_sets c JOIN config_set_versions v ON v.config_set_id=c.id WHERE c.id=$1 AND v.number=$2", pin["set_id"], pin["version"])
		if e != nil {
			return nil, conflict("历史快照引用的配置版本不存在")
		}
		sets = append(sets, r)
	}
	resources, e := s.resourceLayers(ctx, 0, store.Array(inputs["resources"]))
	if e != nil {
		return nil, e
	}
	sets = append(sets, resources...)
	effective, e := delivery.Resolve(sets, true)
	if e != nil {
		return nil, invalid(e.Error())
	}
	if e = s.resolveReferences(ctx, 0, store.Array(inputs["resources"]), effective); e != nil {
		return nil, e
	}
	secretVars := store.Row{}
	for _, v := range store.Array(effective["secret_env"]) {
		entry := store.Object(v)
		secretVars[store.String(entry["key"])] = entry
	}
	files := map[string]store.Row{}
	for _, raw := range store.Array(effective["files"]) {
		f := store.Object(raw)
		if f["kind"] != "secret_files" {
			continue
		}
		data := store.Row{}
		for _, v := range store.Array(f["entries"]) {
			entry := store.Object(v)
			data[store.String(entry["key"])] = entry
		}
		files[store.String(f["name"])] = data
	}
	out := []store.Row{}
	for _, raw := range objects {
		obj := store.Clone(raw)
		if obj["kind"] == "Secret" {
			meta := store.Object(obj["metadata"])
			name := store.String(meta["name"])
			data := files[name]
			if data == nil {
				data = secretVars
			}
			for key := range store.Object(obj["data"]) {
				if data[key] == nil {
					return nil, conflict("历史敏感配置无法按版本恢复，请核对历史证书与配置引用")
				}
			}
			obj["x-swr-secret-entries"] = data
			delete(obj, "data")
		}
		out = append(out, obj)
	}
	return out, nil
}
func checkNamespaceSpec(spec, profile, policy store.Row, nsNames ...string) error {
	defaults := store.Row{"service_types": []any{"ClusterIP"}, "max_replicas": 10, "hpa_enabled": false, "require_readiness_probe": true, "resources": store.Row{"require_limits": true}, "ingress": store.Row{"enabled": false, "host_suffixes": []any{}}}
	policy = delivery.Merge(defaults, standardPolicy(spec, policy))
	service := store.Object(spec["service"])
	if store.Bool(service["enabled"]) {
		found := false
		for _, v := range store.Strings(policy["service_types"]) {
			found = found || v == store.String(service["type"])
		}
		if !found {
			return invalid("Service 类型不符合命名空间策略")
		}
	}
	hpa := store.Object(spec["hpa"])
	if store.Bool(hpa["enabled"]) && !store.Bool(policy["hpa_enabled"]) {
		return invalid("命名空间策略不允许 HPA")
	}
	replicas := spec["replicas"]
	if replicas == nil {
		replicas = store.Object(profile["defaults"])["replicas"]
	}
	max := store.Int(policy["max_replicas"])
	if store.Bool(hpa["enabled"]) {
		replicas = hpa["max_replicas"]
	}
	if store.Int(replicas) > max {
		return invalid("副本数超过命名空间策略上限")
	}
	readiness := delivery.Merge(store.Object(spec["probe"]), store.Object(store.Object(spec["probes"])["readinessProbe"]))
	if store.Bool(policy["require_readiness_probe"]) && readiness["type"] == "none" {
		return invalid("命名空间策略要求就绪检查")
	}
	resources := delivery.Merge(store.Object(profile["defaults"]), store.Object(spec["resources"]))
	if store.Bool(store.Object(policy["resources"])["require_limits"]) {
		for _, key := range []string{"cpu_limit", "memory_limit"} {
			if store.String(resources[key]) == "" {
				return invalid("命名空间策略要求 CPU 和内存上限")
			}
		}
	}
	ingress := store.Object(spec["ingress"])
	if store.Bool(ingress["enabled"]) {
		p := store.Object(policy["ingress"])
		if !store.Bool(p["enabled"]) {
			return invalid("命名空间策略不允许 Ingress")
		}
		suffixes := store.Strings(p["host_suffixes"])
		if len(suffixes) > 0 {
			host := strings.TrimSpace(store.String(ingress["host"]))
			if host == "" {
				baseName := store.String(spec["base"])
				if baseName == "" {
					baseName = "service"
				}
				nsName := "namespace"
				if len(nsNames) > 0 && strings.TrimSpace(nsNames[0]) != "" {
					nsName = strings.TrimSpace(nsNames[0])
				}
				host = strings.NewReplacer("{base}", baseName, "{namespace}", nsName).Replace(store.String(profile["host"]))
			}
			ok := false
			for _, suffix := range suffixes {
				ok = ok || hostWithinSuffix(host, suffix)
			}
			if !ok {
				return invalid("Ingress 域名不在策略允许的后缀范围内")
			}
		}
	}
	return nil
}

// hostWithinSuffix matches on label boundaries: example.com admits api.example.com but not evilexample.com.
func hostWithinSuffix(host, suffix string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	s := strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(suffix), "."), "."))
	return s != "" && (h == s || strings.HasSuffix(h, "."+s))
}
func templateValue(attrs store.Row, pattern string) string {
	return resourcePlaceholder.ReplaceAllStringFunc(pattern, func(m string) string { return store.String(attrs[m[1:len(m)-1]]) })
}

var _ = fmt.Sprint

// standardPolicy admits what the standard image package renders for a standard-layout unit, a NodePort Service, an ELB Ingress and an
// HPA, in a namespace whose policy says nothing about them. Settings the namespace policy states still decide.
func standardPolicy(spec, policy store.Row) store.Row {
	if !delivery.IsStandardLayout(spec) {
		return policy
	}
	return delivery.Merge(store.Row{"service_types": []any{"ClusterIP", "NodePort"}, "hpa_enabled": true, "ingress": store.Row{"enabled": true}}, policy)
}
