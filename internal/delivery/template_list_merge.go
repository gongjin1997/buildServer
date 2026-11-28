package delivery

import (
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/store"
)

func listIdentity(field string, item store.Row) string {
	switch field {
	case "containers", "initContainers", "ephemeralContainers", "volumeDevices", "volumes", "env", "imagePullSecrets":
		return store.String(item["name"])
	case "volumeMounts":
		return store.String(item["mountPath"])
	case "ports":
		if name := store.String(item["name"]); name != "" {
			return name
		}
		port := item["port"]
		if port == nil {
			port = item["containerPort"]
		}
		if port != nil {
			protocol := store.String(item["protocol"])
			if protocol == "" {
				protocol = "TCP"
			}
			return store.String(port) + "/" + protocol
		}
	case "envFrom":
		for _, key := range []string{"configMapRef", "secretRef"} {
			if name := store.String(store.Object(item[key])["name"]); name != "" {
				return key + "/" + store.String(item["prefix"]) + "/" + name
			}
		}
	case "tolerations":
		return store.String(item["key"]) + "/" + store.String(item["operator"]) + "/" + store.String(item["value"]) + "/" + store.String(item["effect"])
	case "topologySpreadConstraints":
		return store.String(item["topologyKey"]) + "/" + store.String(item["whenUnsatisfiable"])
	case "hostAliases":
		return store.String(item["ip"])
	case "rules":
		return store.String(item["host"])
	case "tls":
		if sn := store.String(item["secretName"]); sn != "" {
			return sn
		}
		return strings.Join(store.Strings(item["hosts"]), ",")
	case "metrics":
		t := store.String(item["type"])
		switch t {
		case "Resource":
			return t + "/" + store.String(store.Object(item["resource"])["name"])
		case "Pods":
			return t + "/" + store.String(store.Object(store.Object(item["pods"])["metric"])["name"])
		case "Object":
			return t + "/" + store.String(store.Object(store.Object(item["object"])["metric"])["name"])
		case "External":
			return t + "/" + store.String(store.Object(store.Object(item["external"])["metric"])["name"])
		}
	}
	return ""
}

func identityList(key string) bool {
	switch key {
	case "containers", "initContainers", "ephemeralContainers", "volumeDevices", "volumes", "env", "imagePullSecrets", "volumeMounts", "ports", "envFrom",
		"tolerations", "topologySpreadConstraints", "hostAliases", "rules", "tls", "metrics":
		return true
	default:
		return false
	}
}

func childPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func mergeTemplateIdentity(base, patch any, sourcePath, actualPath string, paths map[string]string, symbolic bool) (any, error) {
	switch value := patch.(type) {
	case map[string]any:
		result := store.Object(base)
		for k, v := range value {
			if k == "$patch" {
				return nil, fmt.Errorf("%s 的删除指令需要列表元素标识", sourcePath)
			}
			if v == nil {
				delete(result, k)
				continue
			}
			merged, err := mergeTemplateIdentity(result[k], v, childPath(sourcePath, k), childPath(actualPath, k), paths, symbolic)
			if err != nil {
				return nil, err
			}
			result[k] = merged
		}
		return result, nil
	case []any:
		field := sourcePath[strings.LastIndex(sourcePath, ".")+1:]
		if len(value) == 0 || !identityList(field) {
			paths[sourcePath] = actualPath
			return value, nil
		}
		out := append([]any(nil), store.Array(base)...)
		seen := map[string]bool{}
		for i, raw := range value {
			item := store.Object(raw)
			identity := listIdentity(field, item)
			index := -1
			for pos, current := range out {
				if identity != "" && listIdentity(field, store.Object(current)) == identity {
					index = pos
					break
				}
			}
			if identity == "" {
				if len(out) != 1 || item["$patch"] != nil {
					return nil, fmt.Errorf("%s[%d] 需要可唯一识别的列表元素", sourcePath, i)
				}
				index = 0
				identity = listIdentity(field, store.Object(out[0]))
			}
			if seen[identity] {
				return nil, fmt.Errorf("%s 含重复列表元素 %s", sourcePath, identity)
			}
			seen[identity] = true
			if action := item["$patch"]; action != nil {
				if action != "delete" || index < 0 && !symbolic {
					return nil, fmt.Errorf("%s[%d] 的删除目标不存在或指令无效", sourcePath, i)
				}
				if index < 0 {
					continue // Unit-specific list entries may be absent from the template structure.
				}
				out = append(out[:index], out[index+1:]...)
				reindexTemplatePaths(paths, actualPath, index)
				continue
			}
			if index < 0 {
				index = len(out)
				out = append(out, nil)
			}
			merged, err := mergeTemplateIdentity(out[index], map[string]any(item), fmt.Sprintf("%s[%d]", sourcePath, i), fmt.Sprintf("%s[%d]", actualPath, index), paths, symbolic)
			if err != nil {
				return nil, err
			}
			out[index] = merged
		}
		return out, nil
	default:
		paths[sourcePath] = actualPath
		return patch, nil
	}
}

func reindexTemplatePaths(paths map[string]string, list string, removed int) {
	prefix := list + "["
	for key, target := range paths {
		if !strings.HasPrefix(target, prefix) {
			continue
		}
		var index int
		if _, err := fmt.Sscanf(target[len(prefix):], "%d]", &index); err != nil {
			continue
		}
		if index == removed {
			delete(paths, key)
		} else if index > removed {
			end := strings.IndexByte(target[len(prefix):], ']') + len(prefix)
			paths[key] = fmt.Sprintf("%s%d%s", prefix, index-1, target[end:])
		}
	}
}
