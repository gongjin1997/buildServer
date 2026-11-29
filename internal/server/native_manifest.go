package server

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func adoptedSpec(work store.Row, objects []store.Row, container string) (store.Row, error) {
	w := store.Object(work["spec"])
	meta := store.Object(work["metadata"])
	c := targetContainer(work, container)
	if c == nil {
		return nil, invalid("没有目标容器")
	}
	names := store.Row{"deployment": meta["name"]}
	spec := store.Row{"mode": "managed", "names": names, "selector": store.Object(store.Object(w["selector"])["matchLabels"]), "container": store.Row{"name": container}, "workload": store.Row{"kind": work["kind"]}, "probe": store.Row{"type": "none"}, "service": store.Row{"enabled": false}, "hpa": store.Row{"enabled": false}}
	if len(store.Object(spec["selector"])) == 0 || len(store.Array(store.Object(w["selector"])["matchExpressions"])) > 0 {
		return nil, invalid("工作负载选择器使用 matchExpressions 或为空，不能无损映射到托管规格，请继续使用镜像纳管")
	}
	if work["kind"] == "Deployment" {
		spec["replicas"] = w["replicas"]
	} else if store.Object(w["updateStrategy"])["type"] == "OnDelete" {
		return nil, invalid("OnDelete 工作负载需要人工更新 Pod，请保留镜像纳管或使用 RollingUpdate")
	}
	probes := store.Row{}
	for _, k := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
		p := store.Object(c[k])
		if len(p) == 0 {
			continue
		}
		entry := store.Row{}
		if http := store.Object(p["httpGet"]); len(http) > 0 {
			entry = store.Row{"type": "http", "path": http["path"], "scheme": http["scheme"], "port": http["port"]}
		} else if tcp := store.Object(p["tcpSocket"]); len(tcp) > 0 {
			entry = store.Row{"type": "tcp", "port": tcp["port"]}
		} else if execProbe := store.Object(p["exec"]); len(execProbe) > 0 && len(store.Strings(execProbe["command"])) > 0 {
			entry = store.Row{"type": "exec", "command": store.Strings(execProbe["command"])}
		} else {
			return nil, invalid(fmt.Sprintf("容器 %s 的 %s 不是 HTTP、TCP 或 exec 命令探针（例如 gRPC），暂不能无损映射，请继续使用镜像纳管", container, k))
		}
		for _, key := range []string{"periodSeconds", "timeoutSeconds", "failureThreshold", "initialDelaySeconds", "successThreshold"} {
			if p[key] != nil {
				entry[key] = p[key]
			}
		}
		probes[k] = entry
	}
	spec["probes"] = probes
	res := store.Row{}
	for _, side := range []string{"requests", "limits"} {
		for _, key := range []string{"cpu", "memory"} {
			if v := store.Object(store.Object(c["resources"])[side])[key]; v != nil {
				res[key+"_"+strings.TrimSuffix(side, "s")] = v
			}
		}
	}
	spec["resources"] = res
	for _, r := range store.Array(c["envFrom"]) {
		v := store.Object(r)
		for role, key := range map[string]string{"configmap": "configMapRef", "secret": "secretRef"} {
			if n := store.Object(v[key])["name"]; n != nil && names[role] == nil && v["prefix"] == nil {
				names[role] = n
			}
		}
	}
	for _, o := range objects {
		n := store.Object(o["metadata"])["name"]
		v := store.Object(o["spec"])
		switch o["kind"] {
		case "Service":
			if names["service"] == nil {
				names["service"] = n
				ports := []any{}
				for _, raw := range store.Array(v["ports"]) {
					p := store.Object(raw)
					// Keep the protocol and the allocated node port: external entries (ELB back ends, firewall
					// rules) point at the node port, and an unnamed port is matched by port and protocol.
					port := store.Row{"name": p["name"], "port": p["port"], "target_port": p["targetPort"], "protocol": p["protocol"]}
					if store.Int(p["nodePort"]) > 0 {
						port["node_port"] = p["nodePort"]
					}
					ports = append(ports, port)
				}
				spec["service"] = store.Row{"enabled": true, "type": v["type"], "ports": ports}
			}
		case "Ingress":
			if names["ingress"] == nil {
				names["ingress"] = n
			}
		case "HorizontalPodAutoscaler":
			names["hpa"] = n
			metrics := store.Row{}
			for _, key := range []string{"cpu", "memory", "jvmMemory", "qps", "businessCustomMax", "businessCustomRate"} {
				metrics[key] = store.Row{"enabled": false}
			}
			for _, raw := range store.Array(v["metrics"]) {
				m := store.Object(raw)
				key := ""
				var value any
				switch m["type"] {
				case "Resource":
					resource := store.Object(m["resource"])
					t := store.Object(resource["target"])
					if (resource["name"] == "cpu" || resource["name"] == "memory") && t["type"] == "Utilization" {
						key, value = store.String(resource["name"]), t["averageUtilization"]
					}
				case "Pods":
					pods := store.Object(m["pods"])
					t := store.Object(pods["target"])
					key = map[string]string{
						"jvm_memory":                   "jvmMemory",
						"http_requests_per_second":     "qps",
						"business_custom_metrics_max":  "businessCustomMax",
						"business_custom_metrics_rate": "businessCustomRate",
					}[store.String(store.Object(pods["metric"])["name"])]
					if t["type"] == "AverageValue" {
						value = t["averageValue"]
					}
				}
				if key == "" || value == nil {
					metric := store.String(m["type"])
					for _, section := range []string{"resource", "pods", "object", "external", "containerResource"} {
						if name := store.String(store.Object(store.Object(m[section])["metric"])["name"]); name != "" {
							metric += "/" + name
						} else if name := store.String(store.Object(m[section])["name"]); name != "" {
							metric += "/" + name
						}
					}
					return nil, invalid("线上 HPA 指标 " + metric + " 无法映射到平台的 HPA 规格（仅支持 CPU、内存利用率与约定的 Pod 指标），请先调整 HPA 或继续使用镜像纳管")
				}
				metrics[key] = store.Row{"enabled": true, "target": value}
			}
			spec["hpa"] = store.Row{"enabled": true, "min_replicas": v["minReplicas"], "max_replicas": v["maxReplicas"], "metrics": metrics}
		}
	}
	return delivery.NormalizeSpec(spec)
}

// Persist imported literals in ciphertext and retain their original encodings.
func (s *Server) protectNative(o store.Row) error {
	if o["kind"] == "Secret" {
		entries := store.Row{}
		for k, v := range store.Object(o["data"]) {
			cipher, e := s.Box.Encrypt(store.String(v))
			if e != nil {
				return e
			}
			entries[k] = store.Row{"ciphertext": cipher, "encoding": "base64"}
		}
		o["x-swr-secret-entries"] = entries
		delete(o, "data")
		delete(o, "stringData")
	}
	if o["kind"] == "ConfigMap" {
		fields := store.Row{}
		for _, field := range []string{"data", "binaryData"} {
			values := store.Row{}
			for k, v := range store.Object(o[field]) {
				encrypted, err := s.Box.Encrypt(store.String(v))
				if err != nil {
					return err
				}
				values[k] = encrypted
			}
			if len(values) > 0 {
				fields[field] = values
			}
			delete(o, field)
		}
		o["x-swr-native-config"] = fields
	}
	if delivery.IsWorkload(o["kind"]) {
		for _, group := range []string{"containers", "initContainers"} {
			for _, r := range store.Array(podSpec(o)[group]) {
				for _, raw := range store.Array(store.Object(r)["env"]) {
					v := store.Object(raw)
					if clear, ok := v["value"].(string); ok {
						cipher, e := s.Box.Encrypt(clear)
						if e != nil {
							return e
						}
						delete(v, "value")
						v["x-swr-literal"] = cipher
					}
				}
			}
		}
	}
	return nil
}

func (s *Server) expandNativeConfig(o store.Row, redact bool) error {
	for field, raw := range store.Object(o["x-swr-native-config"]) {
		values := store.Row{}
		for key, encrypted := range store.Object(raw) {
			value := "〈已隐藏〉"
			if !redact {
				var err error
				value, err = s.Box.Decrypt(store.String(encrypted))
				if err != nil {
					return err
				}
			}
			values[key] = value
		}
		o[field] = delivery.Merge(values, store.Object(o[field]))
	}
	for key := range store.Object(o["data"]) {
		delete(store.Object(o["binaryData"]), key)
	}
	delete(o, "x-swr-native-config")
	return nil
}
func (s *Server) expandNativeEnv(o store.Row, redact bool) error {
	if !delivery.IsWorkload(o["kind"]) {
		return nil
	}
	for _, group := range []string{"containers", "initContainers"} {
		for _, r := range store.Array(podSpec(o)[group]) {
			for _, raw := range store.Array(store.Object(r)["env"]) {
				v := store.Object(raw)
				if cipher, ok := v["x-swr-literal"].(string); ok {
					var err error
					value := "〈已隐藏〉"
					if !redact {
						value, err = s.Box.Decrypt(cipher)
						if err != nil {
							return err
						}
					}
					v["value"] = value
					delete(v, "x-swr-literal")
				}
			}
		}
	}
	return nil
}

// dropRemovedNativeConfig applies key deletions to a taken-over ConfigMap. Its imported values live encrypted in
// x-swr-native-config, so a key the takeover baseline had and the current rendering no longer has must be removed
// there too; otherwise the imported value would be merged back when the object is materialized.
func dropRemovedNativeConfig(live, prev, gen store.Row) {
	if gen["kind"] != "ConfigMap" {
		return
	}
	native := store.Object(live["x-swr-native-config"])
	for _, field := range []string{"data", "binaryData"} {
		values := store.Object(native[field])
		kept := store.Object(gen[field])
		for k := range store.Object(prev[field]) {
			if _, keep := kept[k]; !keep {
				delete(values, k)
			}
		}
	}
}

// Apply only modeled changes. Named Kubernetes list members retain unrelated entries and ordering.
func nativeDelta(original, before, after any) any {
	if reflect.DeepEqual(before, after) {
		return original
	}
	bm, bok := before.(map[string]any)
	am, aok := after.(map[string]any)
	if bok && aok {
		out := store.Object(original)
		for k := range bm {
			if _, ok := am[k]; !ok {
				delete(out, k)
			}
		}
		for k, v := range am {
			if !reflect.DeepEqual(bm[k], v) {
				out[k] = nativeDelta(out[k], bm[k], v)
			}
		}
		return out
	}
	ba, bok := before.([]any)
	aa, aok := after.([]any)
	if bok && aok {
		prev := map[string]any{}
		next := map[string]any{}
		for _, v := range ba {
			n := listMemberKey(v)
			if _, dup := prev[n]; n == "" || dup {
				return after
			}
			prev[n] = v
		}
		for _, v := range aa {
			n := listMemberKey(v)
			if _, dup := next[n]; n == "" || dup {
				return after
			}
			next[n] = v
		}
		out := []any{}
		consumed := map[string]bool{}
		for _, v := range store.Array(original) {
			n := listMemberKey(v)
			if a, ok := next[n]; ok && !consumed[n] {
				out = append(out, nativeDelta(v, prev[n], a))
				consumed[n] = true
			} else if _, known := prev[n]; !known || consumed[n] {
				// 平台模型之外的成员（以及原对象中同键的重复成员）原样保留。
				out = append(out, v)
			}
		}
		for _, v := range aa {
			if n := listMemberKey(v); !consumed[n] {
				out = append(out, v)
			}
		}
		return out
	}
	return after
}

// listMemberKey 返回 Kubernetes 列表成员的合并主键：同一卷按 subPath 挂多个文件时
// volumeMounts 只有 name 相同，必须连同挂载路径区分（SVC-02）；无名端口按端口号与协议区分。
func listMemberKey(v any) string {
	m := store.Object(v)
	name := store.String(m["name"])
	protocol := store.String(m["protocol"])
	if protocol == "" {
		protocol = "TCP"
	}
	switch {
	case m["mountPath"] != nil:
		return "mount|" + name + "|" + store.String(m["mountPath"])
	case m["devicePath"] != nil:
		return "device|" + name + "|" + store.String(m["devicePath"])
	case name != "":
		return name
	case m["containerPort"] != nil:
		return fmt.Sprintf("containerPort|%d/%s", store.Int(m["containerPort"]), protocol)
	case m["port"] != nil:
		return fmt.Sprintf("port|%d/%s", store.Int(m["port"]), protocol)
	}
	return ""
}
func (s *Server) nativeObjects(ctx context.Context, svc store.Row, generated []store.Row, image string) ([]store.Row, error) {
	r, e := s.DB.One(ctx, "SELECT objects FROM service_takeovers WHERE service_id=$1", svc["id"])
	if e != nil {
		return nil, e
	}
	clear, e := s.Box.Decrypt(store.String(r["objects"]))
	if e != nil {
		return nil, e
	}
	bundle := store.Object(clear)
	baseline := map[string]store.Row{}
	for _, raw := range store.Array(bundle["base"]) {
		o := store.Object(raw)
		baseline[objectKey(o)] = o
	}
	original := map[string]store.Row{}
	for _, raw := range store.Array(bundle["original"]) {
		o := store.Object(raw)
		original[objectKey(o)] = o
	}
	out := []store.Row{}
	var workload store.Row
	container := store.String(store.Object(store.Object(svc["spec"])["container"])["name"])
	envRefs := map[string]any{}
	for _, obj := range generated {
		if !delivery.IsWorkload(obj["kind"]) {
			continue
		}
		for _, raw := range store.Array(targetContainer(obj, container)["envFrom"]) {
			ref := store.Object(raw)
			for _, pair := range [][2]string{{"ConfigMap", "configMapRef"}, {"Secret", "secretRef"}} {
				if name := store.String(store.Object(ref[pair[1]])["name"]); name != "" {
					envRefs[pair[0]+"/"+name] = raw
				}
			}
		}
	}
	refs := []any{}
	for _, g := range generated {
		// Using a JSON roundtrip gives delta comparison the same concrete types on every path.
		gen := store.Clone(g)
		key := objectKey(gen)
		live, had := original[key]
		delete(original, key)
		if !had {
			if gen["kind"] == "ConfigMap" && len(store.Object(gen["data"])) == 0 || gen["kind"] == "Secret" && len(store.Object(gen["x-swr-secret-entries"])) == 0 {
				continue
			}
			live = gen
		} else {
			prev := baseline[key]
			if prev != nil {
				live = store.Object(nativeDelta(map[string]any(live), map[string]any(prev), map[string]any(gen)))
				dropRemovedNativeConfig(live, prev, gen)
			}
			if gen["kind"] == "ConfigMap" || gen["kind"] == "Secret" {
				for _, field := range []string{"data", "x-swr-secret-entries"} {
					if v := store.Object(gen[field]); len(v) > 0 {
						live[field] = delivery.Merge(store.Object(live[field]), v)
					}
				}
			}
		}
		if delivery.IsWorkload(live["kind"]) {
			workload = live
			c := targetContainer(live, container)
			if c == nil {
				return nil, invalid("原工作负载没有目标容器")
			}
			c["image"] = image
			tmpl := store.Object(store.Object(live["spec"])["template"])
			md := store.Object(tmpl["metadata"])
			ann := store.Object(md["annotations"])
			for k, v := range store.Object(store.Object(store.Object(store.Object(gen["spec"])["template"])["metadata"])["annotations"]) {
				if strings.HasPrefix(k, "swr-builder/") {
					ann[k] = v
				}
			}
			md["annotations"] = ann
			tmpl["metadata"] = md
		} else if ref := envRefs[key]; !had && ref != nil {
			refs = append(refs, ref)
		}
		out = append(out, live)
	}
	// Unmodeled associated objects are preserved exactly on subsequent releases.
	keys := make([]string, 0, len(original))
	for key := range original {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if baseline[key] != nil && (original[key]["kind"] == "HorizontalPodAutoscaler" || store.Int(svc["workload_template_version_id"]) > 1) {
			continue
		}
		out = append(out, original[key])
	}
	if len(refs) > 0 && workload != nil {
		c := targetContainer(workload, container)
		c["envFrom"] = append(store.Array(c["envFrom"]), refs...)
	}
	for _, o := range out {
		o["x-swr-native-object"] = true
		md := store.Object(o["metadata"])
		labels := store.Object(md["labels"])
		labels["app.kubernetes.io/managed-by"] = "swr-builder"
		labels["swr-builder/service"] = fmt.Sprint(svc["id"])
		md["labels"] = labels
	}
	return out, nil
}
