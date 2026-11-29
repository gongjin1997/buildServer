package server

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// bindingReference matches ${ALIAS.attribute} with an optional Spring default (${ALIAS.attribute:fallback}).
// Attribute names may contain hyphens so ${DB.jdbc-url} is checked instead of slipping through unresolved.
var bindingReference = regexp.MustCompile(`\$\{([A-Za-z][A-Za-z0-9_]*)\.([A-Za-z_][A-Za-z0-9_-]*)(:[^}]*)?\}`)
var upperAlias = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func (s *Server) bindingIndex(ctx context.Context, sid int64, pins []any) (store.Row, error) {
	rows := []store.Row{}
	if pins == nil {
		var e error
		rows, e = s.serviceBindingPins(ctx, sid)
		if e != nil {
			return nil, e
		}
	} else {
		for _, pin := range pins {
			rows = append(rows, store.Object(pin))
		}
	}
	aliases, types := store.Row{}, store.Row{}
	for _, pin := range rows {
		versions := map[int64]int64{store.Int(pin["resource_id"]): store.Int(pin["version"])}
		for _, raw := range store.Array(pin["chain"]) {
			r := store.Object(raw)
			versions[store.Int(r["resource_id"])] = store.Int(r["version"])
		}
		seen := map[int64]bool{}
		merged := store.Row{}
		queue := []int64{store.Int(pin["resource_id"])}
		// A pin with a recorded chain resolves the graph it was bound with (OLD-ENV-02): resources linked later are
		// ignored, and resources whose link was removed later are still read at their pinned version.
		chain := store.Array(pin["chain"])
		frozen := len(chain) > 0
		follow := func(next int64) bool { return next > 0 && !seen[next] && (!frozen || versions[next] > 0) }
		for len(queue) > 0 || frozen {
			if len(queue) == 0 {
				for _, raw := range chain {
					if id := store.Int(store.Object(raw)["resource_id"]); id > 0 && !seen[id] {
						queue = append(queue, id)
					}
				}
				frozen = frozen && len(queue) > 0
				if len(queue) == 0 {
					break
				}
			}
			id := queue[0]
			queue = queue[1:]
			if id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			query := "SELECT r.*,v.attributes FROM resources r JOIN resource_versions v ON v.resource_id=r.id WHERE r.id=$1"
			args := []any{id}
			if versions[id] > 0 {
				query += " AND v.number=$2"
				args = append(args, versions[id])
			} else {
				query += " AND v.id=r.current_version_id"
			}
			r, e := s.DB.One(ctx, query, args...)
			if e != nil {
				return nil, e
			}
			kind := store.String(r["type"])
			defs := store.Object(delivery.ResourceTypes[kind]["attributes"])
			attrs := store.Row{}
			for key, value := range store.Object(r["attributes"]) {
				// Prevent application workloads from reading gauss_cluster DBA admin credentials via ${...} references.
				if kind == "gauss_cluster" && (key == "user" || key == "password" || key == "dba_user" || key == "dba_password") {
					continue
				}
				entry := store.Row{"value": value, "secret": store.Bool(store.Object(defs[key])["secret"])}
				attrs[key] = entry
				if _, ok := merged[key]; !ok {
					merged[key] = entry
				}
			}
			group := store.Object(types[kind])
			group[fmt.Sprint(id)] = attrs
			types[kind] = group
			if pid := store.Int(r["parent_id"]); follow(pid) {
				queue = append(queue, pid)
			}
			if deps, depErr := s.DB.Query(ctx, "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1 ORDER BY dependency_id", id); depErr == nil {
				for _, dep := range deps {
					if did := store.Int(dep["dependency_id"]); follow(did) {
						queue = append(queue, did)
					}
				}
			}
		}
		if alias := store.String(pin["alias"]); alias != "" {
			aliases[alias] = merged
		}
	}
	return store.Row{"aliases": aliases, "types": types}, nil
}

var nonBindingPlaceholderPrefixes = map[string]bool{
	"SPRING": true, "JAVA": true, "JVM": true, "APP": true, "ENV": true, "SERVER": true,
	"POD": true, "K8S": true, "KUBERNETES": true, "META": true, "HOST": true, "SYSTEM": true,
	"LOGGING": true, "MANAGEMENT": true, "NACOS": true, "CONFIG": true, "SERVICE": true,
}

func (s *Server) referenceString(value string, index store.Row, secret bool) (string, error) {
	var err error
	out := bindingReference.ReplaceAllStringFunc(value, func(match string) string {
		parts := bindingReference.FindStringSubmatch(match)
		target, key, fallback := parts[1], parts[2], parts[3] != ""
		attrs, ok := store.Object(index["aliases"])[target]
		if !ok && fallback {
			// An unknown alias with a default is left for Spring to resolve, as the artifact path does.
			return match
		}
		if !ok {
			if _, known := delivery.ResourceTypes[strings.ToLower(target)]; known {
				group := store.Object(store.Object(index["types"])[strings.ToLower(target)])
				if len(group) != 1 {
					err = invalid("资源引用缺失或存在歧义，请指定绑定别名: " + target)
					return ""
				}
				for _, v := range group {
					attrs = v
				}
			} else if upperAlias.MatchString(target) && !nonBindingPlaceholderPrefixes[target] {
				err = invalid("绑定别名不存在: " + target)
				return ""
			} else {
				return match
			}
		}
		raw, ok := store.Object(attrs)[key]
		if !ok && fallback {
			return match
		}
		if !ok {
			err = invalid("资源属性不存在: " + target + "." + key)
			return ""
		}
		entry := store.Object(raw)
		if store.Bool(entry["secret"]) {
			if !secret {
				err = invalid("普通配置不能引用敏感属性: " + target + "." + key)
				return ""
			}
			clear, e := s.Box.Decrypt(store.String(entry["value"]))
			if e != nil {
				err = invalid("引用的敏感属性无法解密")
				return ""
			}
			return clear
		}
		switch entry["value"].(type) {
		case map[string]any, store.Row, []any:
			err = invalid("配置不能引用对象类型属性")
			return ""
		}
		return store.String(entry["value"])
	})
	return out, err
}

func (s *Server) resolveReferences(ctx context.Context, sid int64, pins []any, effective store.Row) error {
	index, e := s.bindingIndex(ctx, sid, pins)
	if e != nil {
		return e
	}
	resolve := func(entries []any, secret bool) error {
		for _, raw := range entries {
			entry := store.Object(raw)
			if store.Bool(entry["placeholder"]) || entry["resource_ref"] != nil || store.Int(entry["certificate_id"]) > 0 {
				continue
			}
			value := store.String(entry["value"])
			if secret {
				var e error
				value, e = s.Box.Decrypt(store.String(entry["ciphertext"]))
				if e != nil {
					return e
				}
			}
			if !bindingReference.MatchString(value) {
				continue
			}
			resolved, e := s.referenceString(value, index, secret)
			if e != nil {
				return e
			}
			if secret {
				entry["binding_ref"] = store.Row{"ciphertext": entry["ciphertext"], "index": referencedIndex(value, index)}
				delete(entry, "ciphertext")
			} else {
				entry["value"] = resolved
			}
		}
		return nil
	}
	if e = resolve(store.Array(effective["env"]), false); e != nil {
		return e
	}
	if e = resolve(store.Array(effective["secret_env"]), true); e != nil {
		return e
	}
	for _, raw := range store.Array(effective["files"]) {
		f := store.Object(raw)
		if e = resolve(store.Array(f["entries"]), f["kind"] == "secret_files"); e != nil {
			return e
		}
	}
	return nil
}

// referencedIndex keeps only the binding attributes a value actually references, so a sensitive entry carries
// those attributes (not every bound resource and secret) into manifests and snapshots.
func referencedIndex(value string, index store.Row) store.Row {
	aliases, types := store.Row{}, store.Row{}
	allAliases, allTypes := store.Object(index["aliases"]), store.Object(index["types"])
	for _, m := range bindingReference.FindAllStringSubmatch(value, -1) {
		target, key := m[1], m[2]
		if attrs, ok := allAliases[target]; ok {
			kept := store.Object(aliases[target])
			if kept == nil {
				kept = store.Row{}
			}
			if v, ok := store.Object(attrs)[key]; ok {
				kept[key] = v
			}
			aliases[target] = kept
			continue
		}
		lower := strings.ToLower(target)
		if group, ok := allTypes[lower]; ok {
			kept := store.Object(types[lower])
			if kept == nil {
				kept = store.Row{}
			}
			for name, attrs := range store.Object(group) {
				row := store.Object(kept[name])
				if row == nil {
					row = store.Row{}
				}
				if v, ok := store.Object(attrs)[key]; ok {
					row[key] = v
				}
				kept[name] = row
			}
			types[lower] = kept
		}
	}
	return store.Row{"aliases": aliases, "types": types}
}
