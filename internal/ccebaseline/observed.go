package ccebaseline

import (
	"encoding/json"
	"path"
	"strings"
)

// mountSelection 返回真实卷路径对应的键。nil 表示整个卷；动态 subPathExpr
// 无法离线确定，返回空集而不是把整包错误地当作已挂载。
func mountSelection(volume, mount object) (map[string]bool, bool) {
	if str(mount["subPathExpr"]) != "" {
		return map[string]bool{}, false
	}
	sub := str(mount["subPath"])
	items := array(volume["items"])
	if len(items) == 0 {
		if sub != "" {
			return map[string]bool{sub: true}, true
		}
		return nil, true
	}
	only := map[string]bool{}
	for _, raw := range items {
		it := obj(raw)
		p := str(it["path"])
		if sub == "" || p == sub || strings.HasPrefix(p, strings.TrimSuffix(sub, "/")+"/") {
			only[str(it["key"])] = true
		}
	}
	return only, true
}

func securityContext(raw object) object {
	out := object{}
	for _, k := range []string{"runAsNonRoot", "allowPrivilegeEscalation", "readOnlyRootFilesystem", "privileged"} {
		if v, ok := raw[k].(bool); ok {
			out[k] = v
		}
	}
	for _, k := range []string{"runAsUser", "runAsGroup"} {
		if n, ok := raw[k].(json.Number); ok {
			if v, err := n.Int64(); err == nil && v >= 0 {
				out[k] = n
			}
		}
	}
	if p := str(raw["procMount"]); p == "Default" || p == "Unmasked" {
		out["procMount"] = p
	}
	capabilities := object{}
	for _, k := range []string{"add", "drop"} {
		values := []string{}
		for _, v := range array(obj(raw["capabilities"])[k]) {
			if s := str(v); identifier.MatchString(s) && strings.ToUpper(s) == s {
				values = append(values, s)
			}
		}
		if len(values) > 0 {
			capabilities[k] = unique(values)
		}
	}
	if len(capabilities) > 0 {
		out["capabilities"] = capabilities
	}
	for _, k := range []string{"seccompProfile", "appArmorProfile"} {
		m := obj(raw[k])
		typ := str(m["type"])
		if typ != "RuntimeDefault" && typ != "Unconfined" && typ != "Localhost" {
			continue
		}
		p := object{"type": typ}
		if local := str(m["localhostProfile"]); local != "" && !unsafeValue(local) && !truncated(local) {
			p["localhostProfile"] = local
		}
		out[k] = p
	}
	return out
}

func (a *analyzer) observeReferences(s *unitState, ns *namespace, w workload, c container, cms map[string]*configMap, secs map[string]*secret) {
	s.unit.Observed["security_context"] = securityContext(c.SecurityContext)
	nodeSelector := object{}
	for _, k := range keys(w.NodeSelector) {
		v := w.NodeSelector[k]
		if validRepository(k) && !sensitiveKey(k) && (v == "" || identifier.MatchString(v)) && !unsafeValue(v) {
			nodeSelector[k] = v
		}
	}
	s.unit.Observed["node_selector"] = nodeSelector
	scheduling := object{"node_selector": nodeSelector}
	if w.AntiAffinity != nil {
		scheduling["anti_affinity"] = *w.AntiAffinity
	}
	if w.TopologySpread != nil {
		scheduling["zone_spread"] = *w.TopologySpread
	}
	// Snapshots taken since .19 record whether each rule is hard (required) or soft (preferred).
	for key, mode := range map[string]string{"anti_affinity_mode": w.AntiAffinityMode, "zone_spread_mode": w.TopologyMode} {
		if mode == "required" || mode == "preferred" {
			scheduling[key] = mode
		}
	}
	s.unit.Observed["scheduling"] = scheduling
	files, secretKeys, cmEnv := []object{}, []object{}, []object{}
	for _, m := range c.VolumeMounts {
		for _, v := range w.Volumes {
			if str(v["name"]) != str(m["name"]) {
				continue
			}
			name, kind := str(v["source"]), str(v["type"])
			if kind != "ConfigMap" && kind != "Secret" {
				continue
			}
			only, known := mountSelection(v, m)
			if !known {
				a.warn(s.unit.Key + ": 动态 subPathExpr 无法确定挂载文件，保留挂载结构待确认")
			}
			available := []string{}
			if kind == "ConfigMap" {
				if cm := cms[name]; cm != nil {
					available = cmKeys(cm)
				}
			} else if sec := secs[name]; sec != nil {
				available = unique(sec.Keys)
			}
			selected := []string{}
			for _, k := range available {
				if validKey(k) && (only == nil || only[k]) {
					selected = append(selected, k)
				}
			}
			mountMeta := safeScalars(m, "mountPath", "subPath", "subPathExpr", "readOnly")
			if kind == "Secret" {
				entry := object{"namespace": ns.Name, "secret": name, "keys": selected, "usage": "volume", "source": source(ns.Name, "Secret", name), "volume": str(v["name"]), "mount": mountMeta, "pending": !known || secs[name] == nil}
				secretKeys = append(secretKeys, entry)
				continue
			}
			for _, k := range selected {
				entry := object{"namespace": ns.Name, "configmap": name, "filename": k, "volume": str(v["name"]), "source": source(ns.Name, "ConfigMap", name) + "#" + k, "pending": !known}
				if parsed, ok := a.files[source(ns.Name, "ConfigMap", name)+"#"+k]; ok && (parsed.incomplete || parsed.invalid) {
					entry["pending"] = true
				}
				if cm := cms[name]; cm != nil && cm.Truncated {
					entry["pending"] = true
				}
				for from, to := range map[string]string{"mountPath": "mount_path", "subPath": "sub_path", "subPathExpr": "sub_path_expr"} {
					if val, ok := mountMeta[from]; ok {
						entry[to] = val
					}
				}
				filePath := k
				for _, raw := range array(v["items"]) {
					it := obj(raw)
					if str(it["key"]) == k {
						filePath = str(it["path"])
					}
				}
				if mountPath := str(mountMeta["mountPath"]); strings.HasPrefix(mountPath, "/") && !unsafeValue(filePath) {
					sub := str(m["subPath"])
					if sub != "" && sub == filePath {
						entry["file_path"] = mountPath
					} else {
						entry["file_path"] = path.Join(mountPath, strings.TrimPrefix(filePath, sub+"/"))
					}
				}
				files = append(files, entry)
			}
		}
	}
	for _, r := range c.EnvFrom {
		if r.Kind == "Secret" {
			ks := []string{}
			if sec := secs[r.Name]; sec != nil {
				ks = unique(sec.Keys)
			}
			secretKeys = append(secretKeys, object{"namespace": ns.Name, "secret": r.Name, "keys": ks, "prefix": r.Prefix, "usage": "env_from", "source": source(ns.Name, "Secret", r.Name), "pending": secs[r.Name] == nil})
		} else {
			ks := []string{}
			if cm := cms[r.Name]; cm != nil {
				ks = cmKeys(cm)
			}
			cmEnv = append(cmEnv, object{"namespace": ns.Name, "configmap": r.Name, "keys": ks, "prefix": r.Prefix, "source": source(ns.Name, "ConfigMap", r.Name), "pending": cms[r.Name] == nil})
		}
	}
	for _, e := range c.Env {
		vf := e.ValueFrom
		if len(vf) == 0 {
			vf = e.KubeValueFrom
		}
		if ref := obj(vf["secretKeyRef"]); len(ref) > 0 {
			name := str(ref["name"])
			secretKeys = append(secretKeys, object{"namespace": ns.Name, "secret": name, "keys": []string{str(ref["key"])}, "env": e.Name, "usage": "env", "source": source(ns.Name, "Secret", name), "pending": secs[name] == nil})
		}
	}
	s.unit.Observed["configmap_files"] = sortedObjects(files)
	s.unit.Observed["secret_keys"] = sortedObjects(secretKeys)
	s.unit.Observed["configmap_env_refs"] = sortedObjects(cmEnv)
}

func sortedObjects(items []object) []object {
	byJSON := map[string]object{}
	for _, item := range items {
		b, _ := json.Marshal(item)
		byJSON[string(b)] = item
	}
	out := make([]object, 0, len(byJSON))
	for _, k := range keys(byJSON) {
		out = append(out, byJSON[k])
	}
	return out
}

func appendObserved(u *Unit, key string, entry object) {
	items, _ := u.Observed[key].([]object)
	items = append(items, entry)
	u.Observed[key] = items
}
