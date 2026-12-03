package server

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Map the SWR deployment dictionary to the native fields it governs.
// Defaults can be customized in a template. Locked values and explicit unit overrides keep precedence.
func templatePaths(target string, kind string) []string {
	target = strings.TrimPrefix(strings.TrimPrefix(target, "profile:"), "spec:")
	container := "spec.template.spec.containers.0."
	pod := "spec.template.spec."
	if delivery.IsWorkload(kind) {
		switch target {
		case "replicas":
			if kind == "Deployment" {
				return []string{"spec.replicas"}
			}
		case "container.image_pull_policy":
			return []string{container + "imagePullPolicy"}
		case "image_pull_secret":
			return []string{pod + "imagePullSecrets"}
		case "workload.termination_grace_period_seconds":
			return []string{pod + "terminationGracePeriodSeconds"}
		case "workload.pre_stop_seconds":
			return []string{container + "lifecycle"}
		case "scheduling.anti_affinity":
			return []string{pod + "affinity"}
		case "scheduling.zone_spread":
			return []string{pod + "topologySpreadConstraints"}
		case "scheduling.node_pool_label", "scheduling.node_pool":
			return []string{pod + "nodeSelector"}
		case "log.enabled", "log.host_path", "log.mount_path", "log.sub_path_expr":
			return []string{pod + "volumes", container + "volumeMounts"}
		}
		if s, ok := strings.CutPrefix(target, "resources."); ok {
			r, scope, _ := strings.Cut(s, "_")
			return []string{container + "resources." + scope + "s." + r}
		}
		if s, ok := strings.CutPrefix(target, "probes."); ok {
			return []string{container + s}
		}
		if strings.HasPrefix(target, "probe.") {
			paths := []string{}
			for _, p := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
				paths = append(paths, container+p)
			}
			return paths
		}
	}
	if kind == "Service" {
		switch target {
		case "service.type":
			return []string{"spec.type"}
		case "service.ports.0.port":
			return []string{"spec.ports.0.port"}
		case "service.ports.0.target_port":
			return []string{"spec.ports.0.targetPort"}
		}
	}
	if kind == "Ingress" {
		switch target {
		case "host", "ingress.host":
			return []string{"spec.rules.0.host"}
		case "ingress.path":
			return []string{"spec.rules.0.http.paths.0.path"}
		}
	}
	if kind == "HorizontalPodAutoscaler" {
		switch target {
		case "hpa.min_replicas":
			return []string{"spec.minReplicas"}
		case "hpa.max_replicas":
			return []string{"spec.maxReplicas"}
		}
		if strings.HasPrefix(target, "hpa.metrics") || target == "hpa.cpu_utilization" {
			return []string{"spec.metrics"}
		}
	}
	return nil
}
func nativeField(node any, path []string) (any, bool) {
	if len(path) == 0 {
		return node, true
	}
	if index, e := strconv.Atoi(path[0]); e == nil {
		a := store.Array(node)
		if index < 0 || index >= len(a) {
			return nil, false
		}
		return nativeField(a[index], path[1:])
	}
	v, ok := store.Object(node)[path[0]]
	if !ok {
		return nil, false
	}
	return nativeField(v, path[1:])
}
func applyNativeField(node any, path []string, value any, exists bool) any {
	if len(path) == 0 {
		return value
	}
	if idx, e := strconv.Atoi(path[0]); e == nil {
		a := store.Array(node)
		if idx < 0 {
			return a
		}
		if !exists && idx >= len(a) {
			return a
		}
		for len(a) <= idx {
			a = append(a, nil)
		}
		a[idx] = applyNativeField(a[idx], path[1:], value, exists)
		return a
	}
	m := store.Object(node)
	if !exists && len(path) == 1 {
		delete(m, path[0])
		return m
	}
	if !exists && m[path[0]] == nil {
		return m
	}
	m[path[0]] = applyNativeField(m[path[0]], path[1:], value, exists)
	return m
}
func (s *Server) templateFieldSources(ctx context.Context, env int64, i delivery.RenderInput, generated, out []store.Row, trace delivery.WorkloadSources, version store.Row) error {
	lookup := map[string]store.Row{}
	for _, o := range generated {
		lookup[objectKey(o)] = o
	}
	active := baseObjectSwitches(i, out)
	byRole := map[string]string{"service.enabled": "Service", "hpa.enabled": "HorizontalPodAutoscaler", "ingress.enabled": "Ingress"}
	for _, category := range []string{"structure", "deployment"} {
		rows, e := s.resolvedFields(ctx, env, i.ServiceID, category)
		if e != nil {
			return e
		}
		for _, r := range rows {
			key := store.String(r["key_name"])
			targets := store.Strings(store.Object(r["definition"])["targets"])
			if f, ok := delivery.StructuralFields[key]; ok {
				if !f.Applies(key, delivery.WorkloadKind(i.Spec)) {
					continue
				}
				targets = []string{"spec:" + f.Path}
			}
			forced := store.Bool(r["locked"]) || store.Bool(r["overridden"])
			for _, target := range targets {
				if kind := byRole[strings.TrimPrefix(target, "spec:")]; forced && kind != "" && store.Bool(r["value_text"]) != active[kind] {
					return invalid("对象组成与配置项 " + key + " 的管控或单元覆盖冲突")
				}
				for _, o := range out {
					object := objectKey(o)
					original := lookup[object]
					if original == nil {
						continue
					}
					for _, p := range templatePaths(target, store.String(o["kind"])) {
						parts := strings.Split(p, ".")
						actualPath := append([]string{}, parts...)
						if len(parts) > 5 && parts[3] == "containers" && parts[4] == "0" {
							container := store.String(delivery.ObjectNames(i)["container"])
							for index, row := range store.Array(podSpec(o)["containers"]) {
								if store.Object(row)["name"] == container {
									actualPath[4] = strconv.Itoa(index)
									break
								}
							}
						}
						v, set := nativeField(original, parts)
						if forced {
							if strings.HasPrefix(strings.TrimPrefix(target, "profile:"), "log.") {
								prior, _ := nativeField(o, actualPath)
								logs := reconcileLogEntry(prior, v)
								applyNativeField(o, actualPath, logs, len(logs) > 0)
							} else {
								applyNativeField(o, actualPath, v, set)
							}
						}
						actual, exists := nativeField(o, actualPath)
						if trace != nil && exists && set && store.Digest(actual) == store.Digest(v) {
							source := store.Row{"key": key, "source": r["source"], "version": r["version"], "path": strings.Join(actualPath, ".")}
							setRuntimeFieldSource(trace, object, source)
						}
					}
				}
			}
		}
	}
	if trace != nil {
		for _, o := range out {
			k := objectKey(o)
			trace[k] = append(trace[k], store.Row{"path": "$", "key": version["name"], "source": "工作负载模板", "version": version["number"]})
			sort.SliceStable(trace[k], func(a, b int) bool { return store.String(trace[k][a]["path"]) < store.String(trace[k][b]["path"]) })
		}
	}
	return nil
}

func enforcedRuntime(entry store.Row) bool {
	origin := store.Object(entry["origin"])
	return store.Bool(entry["locked"]) || origin["level"] == "global" || (origin["scope_type"] == "service" && store.Int(origin["scope_id"]) > 0)
}

func runtimeFieldSource(entry store.Row, path string) store.Row {
	return store.Row{"key": entry["key"], "path": path, "source": artifactEntrySource(entry), "version": store.Object(entry["origin"])["version"]}
}

func setRuntimeFieldSource(trace delivery.WorkloadSources, object string, source store.Row) {
	if trace == nil {
		return
	}
	rows := trace[object]
	keep := rows[:0]
	for _, existing := range rows {
		if existing["path"] != source["path"] {
			keep = append(keep, existing)
		}
	}
	trace[object] = append(keep, source)
}

// Enforce the same precedence at the final container, after YAML and native object overlays.
func enforceRuntimeConfiguration(i delivery.RenderInput, objects []store.Row, trace delivery.WorkloadSources) error {
	names := delivery.ObjectNames(i)
	containerName := store.String(names["container"])
	objectIndex := map[string]store.Row{}
	var workload store.Row
	for _, obj := range objects {
		objectIndex[objectKey(obj)] = obj
		if delivery.IsWorkload(obj["kind"]) {
			workload = obj
		}
	}
	enforced := map[string]store.Row{}
	for _, projection := range []struct{ input, object, field, ref string }{
		{"env", "ConfigMap/" + store.String(names["configmap"]), "data", "configMapKeyRef"},
		{"secret_env", "Secret/" + store.String(names["secret"]), "x-swr-secret-entries", "secretKeyRef"},
	} {
		for _, raw := range store.Array(i.Config[projection.input]) {
			entry := store.Object(raw)
			if !enforcedRuntime(entry) {
				continue
			}
			key := store.String(entry["key"])
			obj := objectIndex[projection.object]
			if obj == nil {
				return invalid("对象模板缺少管控配置 " + key + " 的发布容器")
			}
			values := store.Object(obj[projection.field])
			value := any(store.String(entry["value"]))
			if projection.input == "secret_env" {
				value = entry
			}
			values[key] = value
			obj[projection.field] = values
			setRuntimeFieldSource(trace, projection.object, runtimeFieldSource(entry, "data."+key))
			enforced[key] = store.Row{"name": key, "valueFrom": store.Row{projection.ref: store.Row{
				"name": store.Object(obj["metadata"])["name"], "key": key,
			}}}
		}
	}
	if len(enforced) == 0 || workload == nil {
		return nil
	}
	container := targetContainer(workload, containerName)
	if container == nil {
		return invalid("发布清单缺少配置指定的目标容器")
	}
	env := store.Array(container["env"])
	filtered := make([]any, 0, len(env)+len(enforced))
	present := map[string]bool{}
	for _, v := range env {
		key := store.String(store.Object(v)["name"])
		if desired := enforced[key]; desired != nil {
			if present[key] {
				continue
			}
			v = desired
			present[key] = true
		}
		filtered = append(filtered, v)
	}
	var missing []string
	for key := range enforced {
		if !present[key] {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	prefix := make([]any, 0, len(missing))
	for _, key := range missing {
		prefix = append(prefix, enforced[key])
	}
	container["env"] = append(prefix, filtered...)
	for key, desired := range enforced {
		valueFrom := store.Object(desired["valueFrom"])
		for kind, objectKind := range map[string]string{"configMapKeyRef": "ConfigMap", "secretKeyRef": "Secret"} {
			if ref := store.Object(valueFrom[kind]); ref["name"] != nil {
				rows := trace[objectKind+"/"+store.String(ref["name"])]
				for _, row := range rows {
					if row["path"] == "data."+key {
						source := store.Clone(row)
						source["path"] = "spec.template.spec.containers[" + containerName + "].env[" + key + "]"
						setRuntimeFieldSource(trace, objectKey(workload), source)
					}
				}
			}
		}
	}
	return nil
}

func reconcileLogEntry(current, generated any) []any {
	result := []any{}
	for _, raw := range store.Array(current) {
		if !platformLogVolume(store.Object(raw)["name"]) {
			result = append(result, raw)
		}
	}
	for _, raw := range store.Array(generated) {
		if platformLogVolume(store.Object(raw)["name"]) {
			result = append(result, raw)
		}
	}
	return result
}

func addArtifactSources(trace delivery.WorkloadSources, generated, final []store.Row, artifacts delivery.WorkloadSources) {
	base := map[string]store.Row{}
	for _, obj := range generated {
		base[objectKey(obj)] = obj
	}
	for _, obj := range final {
		key := objectKey(obj)
		group := artifacts[key]
		paths := map[string]bool{}
		add := []store.Row{}
		for _, row := range group {
			path := store.String(row["path"])
			if entry, ok := strings.CutPrefix(path, "data."); ok {
				field := "data"
				if obj["kind"] == "Secret" {
					field = "x-swr-secret-entries"
				}
				before, exists := store.Object(base[key][field])[entry]
				after, actual := store.Object(obj[field])[entry]
				if !exists || !actual || store.Digest(before) != store.Digest(after) {
					continue
				}
			}
			paths[path] = true
			add = append(add, row)
		}
		if len(add) == 0 {
			continue
		}
		keep := trace[key][:0]
		for _, row := range trace[key] {
			if !paths[store.String(row["path"])] {
				keep = append(keep, row)
			}
		}
		trace[key] = append(keep, add...)
	}
}

func finalizeFieldSources(trace delivery.WorkloadSources, objects []store.Row) {
	if trace == nil {
		return
	}
	exists := map[string]bool{}
	for _, obj := range objects {
		exists[objectKey(obj)] = true
	}
	for key, rows := range trace {
		if !exists[key] {
			delete(trace, key)
			continue
		}
		sort.Slice(rows, func(i, j int) bool {
			a, b := rows[i], rows[j]
			if a["path"] != b["path"] {
				return store.String(a["path"]) < store.String(b["path"])
			}
			if a["key"] != b["key"] {
				return store.String(a["key"]) < store.String(b["key"])
			}
			return store.JSON(a) < store.JSON(b)
		})
	}
}

// baseObjectSwitches reports which base objects a rendering contains. The service, HPA and ingress switches govern
// the objects named by the profile only; extra objects a template declares, such as a headless Service, do not count.
func baseObjectSwitches(i delivery.RenderInput, out []store.Row) map[string]bool {
	active := map[string]bool{}
	names := delivery.ObjectNames(i)
	roles := map[string]string{"Service": "service", "HorizontalPodAutoscaler": "hpa", "Ingress": "ingress"}
	for _, o := range out {
		kind := store.String(o["kind"])
		if role := roles[kind]; role != "" && store.String(store.Object(o["metadata"])["name"]) == store.String(names[role]) {
			active[kind] = true
		}
	}
	return active
}

// platformLogVolume names the log directory volume: ekslog for a standard-layout unit, logs for a unit created earlier.
func platformLogVolume(name any) bool { return name == delivery.LogVolume || name == "logs" }
