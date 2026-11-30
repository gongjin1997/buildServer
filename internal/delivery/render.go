package delivery

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/store"
)

func Merge(base, override store.Row) store.Row {
	out := store.Clone(base)
	for k, v := range override {
		if m, ok := v.(map[string]any); ok {
			out[k] = Merge(store.Object(out[k]), m)
		} else if m, ok := v.(store.Row); ok {
			out[k] = Merge(store.Object(out[k]), m)
		} else {
			out[k] = v
		}
	}
	return out
}

var objectName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)
var quantity = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:m|Ki|Mi|Gi|Ti|Pi|Ei|K|M|G|T|P|E)?$`)

func NormalizeSpec(raw store.Row) (store.Row, error) {
	if raw["mode"] == "image_only" {
		target := store.Object(raw["target"])
		if !IsWorkload(target["kind"]) || !objectName.MatchString(store.String(target["name"])) || !objectName.MatchString(store.String(target["container"])) {
			return nil, fmt.Errorf("纳管模式必须指定工作负载和容器名称")
		}
		return store.Row{"mode": "image_only", "target": target}, nil
	}
	for k := range raw {
		if _, ok := Defaults.Spec[k]; !ok {
			return nil, fmt.Errorf("不支持的服务规格字段: %s", k)
		}
	}
	spec := Merge(Defaults.Spec, raw)
	spec["mode"] = "managed"
	work := store.Object(spec["workload"])
	if kind := work["kind"]; kind != nil && !IsWorkload(kind) {
		return nil, fmt.Errorf("工作负载类型无效")
	}
	if WorkloadKind(spec) == "DaemonSet" && (raw["replicas"] != nil || store.Bool(store.Object(spec["hpa"])["enabled"])) {
		return nil, fmt.Errorf("DaemonSet 由节点调度，不能设置副本或 HPA")
	}
	if n := store.Int(work["pre_stop_seconds"]); n < 0 || n > store.Int(work["termination_grace_period_seconds"]) {
		return nil, fmt.Errorf("退出等待须在终止宽限期内")
	}
	if raw["replicas"] != nil && (store.Int(raw["replicas"]) < 0 || store.Int(raw["replicas"]) > 1000) {
		return nil, fmt.Errorf("副本数必须在 0–1000 之间")
	}
	hpa := store.Object(spec["hpa"])
	if store.Bool(hpa["enabled"]) {
		if _, e := hpaMetrics(hpa); e != nil {
			return nil, e
		}
		min, max := store.Int(hpa["min_replicas"]), store.Int(hpa["max_replicas"])
		if min < 1 || max < min || max > 1000 {
			return nil, fmt.Errorf("HPA 副本范围或 CPU 指标无效")
		}
	}
	svc := store.Object(spec["service"])
	typ := store.String(svc["type"])
	if typ != "ClusterIP" && typ != "NodePort" && typ != "LoadBalancer" {
		return nil, fmt.Errorf("Service 类型无效")
	}
	ports := store.Array(svc["ports"])
	if len(ports) > 10 || store.Bool(svc["enabled"]) && len(ports) == 0 {
		return nil, fmt.Errorf("Service 需要 1–10 个端口")
	}
	for _, v := range ports {
		p := store.Object(v)
		if n := store.Int(p["port"]); n < 1 || n > 65535 {
			return nil, fmt.Errorf("端口范围为 1–65535")
		}
		switch store.String(p["protocol"]) {
		case "", "TCP", "UDP", "SCTP":
		default:
			return nil, fmt.Errorf("端口协议仅支持 TCP、UDP 或 SCTP")
		}
		if n := store.Int(p["node_port"]); p["node_port"] != nil && (n < 1 || n > 65535) {
			return nil, fmt.Errorf("节点端口范围为 1–65535")
		}
	}
	for k, v := range store.Object(spec["resources"]) {
		if v == "" {
			delete(store.Object(spec["resources"]), k)
			continue
		}
		if v != nil && v != "" && !quantity.MatchString(store.String(v)) {
			return nil, fmt.Errorf("资源数量 %s 无效", k)
		}
	}
	for k := range store.Object(spec["pod_annotations"]) {
		if strings.HasPrefix(k, "swr-builder/") {
			return nil, fmt.Errorf("不能覆盖平台维护的 Pod 注解")
		}
	}
	for _, v := range store.Array(spec["mounts"]) {
		m := store.Object(v)
		path := store.String(m["path"])
		if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsRune(path, 0) {
			return nil, fmt.Errorf("挂载路径必须是安全的绝对路径")
		}
	}
	return spec, nil
}

type RenderInput struct {
	ServiceID, RevisionID, DeploymentID int64
	Name, Namespace, Image              string
	PreStopAction                       string
	Spec, Profile, Config               store.Row
}

func ObjectNames(i RenderInput) store.Row {
	base := store.String(i.Spec["base"])
	if base == "" {
		base = i.Name
	}
	names := store.Row{}
	rules := store.Object(i.Profile["naming"])
	for role, v := range rules {
		names[role] = strings.NewReplacer("{base}", base, "{namespace}", i.Namespace).Replace(store.String(v))
	}
	for k, v := range store.Object(i.Spec["names"]) {
		names[k] = v
	}
	if names["hpa"] == nil {
		names["hpa"] = names["deployment"]
	}
	c := store.String(store.Object(i.Spec["container"])["name"])
	if c == "" {
		c = base
	}
	names["container"] = c
	return names
}

var downwardFields = []struct{ name, path string }{{"HOST_IP", "status.hostIP"}, {"POD_NAME", "metadata.name"}, {"POD_NAMESPACE", "metadata.namespace"}, {"POD_IP", "status.podIP"}}

// Normalize only the four generated trailing fields. User-defined EnvVar order can affect expansion.
func NormalizeDownwardOrder(deployment store.Row) {
	pod := store.Object(store.Object(store.Object(deployment["spec"])["template"])["spec"])
	for _, raw := range store.Array(pod["containers"]) {
		container := store.Object(raw)
		vars := store.Array(container["env"])
		n := len(vars) - len(downwardFields)
		if n < 0 {
			continue
		}
		byName := map[string]any{}
		for _, v := range vars[n:] {
			entry := store.Object(v)
			byName[store.String(entry["name"])] = v
		}
		matched := true
		for _, f := range downwardFields {
			entry := store.Object(byName[f.name])
			if store.Object(store.Object(entry["valueFrom"])["fieldRef"])["fieldPath"] != f.path {
				matched = false
				break
			}
		}
		if matched {
			for i, f := range downwardFields {
				vars[n+i] = byName[f.name]
			}
			container["env"] = vars
		}
	}
}
func Render(i RenderInput) ([]store.Row, error) {
	spec, e := NormalizeSpec(i.Spec)
	if e != nil {
		return nil, e
	}
	i.Spec = spec
	i.Profile = Merge(Defaults.Profile, i.Profile)
	names := ObjectNames(i)
	for _, v := range names {
		if !objectName.MatchString(store.String(v)) {
			return nil, fmt.Errorf("渲染后的对象名称无效")
		}
	}
	selector := store.Object(spec["selector"])
	if len(selector) == 0 {
		selector = store.Row{"app": names["deployment"]}
	}
	labels := store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/service": fmt.Sprint(i.ServiceID)}
	object := func(api, kind, name string) store.Row {
		return store.Row{"apiVersion": api, "kind": kind, "metadata": store.Row{"name": name, "namespace": i.Namespace, "labels": store.Clone(labels)}}
	}
	env, secret := store.Row{}, store.Row{}
	for _, raw := range store.Array(i.Config["env"]) {
		entry := store.Object(raw)
		env[store.String(entry["key"])] = store.String(entry["value"])
	}
	for _, raw := range store.Array(i.Config["secret_env"]) {
		entry := store.Object(raw)
		if store.Bool(entry["placeholder"]) {
			return nil, fmt.Errorf("敏感配置 %s 尚未补齐", entry["key"])
		}
		secret[store.String(entry["key"])] = entry
	}
	cm := object("v1", "ConfigMap", store.String(names["configmap"]))
	cm["data"] = env
	cm["x-swr-role"] = "configmap"
	sec := object("v1", "Secret", store.String(names["secret"]))
	sec["type"] = "Opaque"
	sec["x-swr-secret-entries"] = secret
	sec["x-swr-role"] = "secret"
	objects := []store.Row{cm, sec}
	fileObjects := map[string]store.Row{}
	for _, raw := range store.Array(i.Config["files"]) {
		file := store.Object(raw)
		rawName := store.String(file["name"])
		name := rawName
		if name == "properties" {
			name = store.String(names["properties"])
		}
		kind := "ConfigMap"
		if file["kind"] == "secret_files" {
			kind = "Secret"
		}
		obj := object("v1", kind, name)
		originScope := store.String(store.Object(file["origin"])["scope_type"])
		if originScope != "" && originScope != "service" && rawName != "properties" {
			objLabels := store.Object(store.Object(obj["metadata"])["labels"])
			delete(objLabels, "swr-builder/service")
			objLabels["swr-builder/shared"] = "true"
		}
		data := store.Row{}
		for _, v := range store.Array(file["entries"]) {
			entry := store.Object(v)
			if store.Bool(entry["placeholder"]) {
				return nil, fmt.Errorf("文件 %s 尚未补齐", entry["key"])
			}
			if kind == "Secret" {
				data[store.String(entry["key"])] = entry
			} else {
				data[store.String(entry["key"])] = store.String(entry["value"])
			}
		}
		if kind == "Secret" {
			obj["x-swr-secret-entries"] = data
			obj["type"] = "Opaque"
		} else {
			obj["data"] = data
		}
		fileObjects[store.String(file["name"])] = obj
		if !store.Bool(file["external"]) {
			objects = append(objects, obj)
		}
	}
	service := store.Object(spec["service"])
	ports := []any{}
	for _, v := range store.Array(service["ports"]) {
		p := store.Object(v)
		protocol := store.String(p["protocol"])
		if protocol == "" {
			protocol = "TCP"
		}
		port := store.Row{"port": p["port"], "targetPort": p["target_port"], "protocol": protocol}
		if port["targetPort"] == nil {
			port["targetPort"] = p["port"]
		}
		if p["name"] != nil {
			port["name"] = p["name"]
		}
		if store.Int(p["node_port"]) > 0 {
			port["nodePort"] = p["node_port"]
		}
		ports = append(ports, port)
	}
	if store.Bool(service["enabled"]) {
		svc := object("v1", "Service", store.String(names["service"]))
		if store.String(service["type"]) == "LoadBalancer" {
			entry := store.Object(i.Profile["ingress_entry"])
			ann := store.Clone(store.Object(service["annotations"]))
			if ann == nil {
				ann = store.Row{}
			}
			if cls := store.String(entry["elb_class"]); cls != "" && ann["kubernetes.io/elb.class"] == nil {
				ann["kubernetes.io/elb.class"] = cls
			}
			if id := store.String(entry["elb_id"]); id != "" && ann["kubernetes.io/elb.id"] == nil {
				ann["kubernetes.io/elb.id"] = id
			}
			if len(ann) > 0 {
				store.Object(svc["metadata"])["annotations"] = ann
			}
		}
		svc["spec"] = store.Row{"type": service["type"], "selector": selector, "ports": ports}
		objects = append(objects, svc)
	}
	res := Merge(store.Object(i.Profile["defaults"]), store.Object(spec["resources"]))
	requests, limits := store.Row{}, store.Row{}
	for _, k := range []string{"cpu", "memory"} {
		if res[k+"_request"] != nil {
			requests[k] = res[k+"_request"]
		}
		if res[k+"_limit"] != nil {
			limits[k] = res[k+"_limit"]
		}
	}
	containerSpec := store.Object(spec["container"])
	container := store.Row{"name": names["container"], "image": i.Image, "imagePullPolicy": containerSpec["image_pull_policy"], "resources": store.Row{"requests": requests, "limits": limits}, "securityContext": store.Row{"runAsUser": 65532, "runAsGroup": 65532, "runAsNonRoot": true, "allowPrivilegeEscalation": false}, "envFrom": []any{store.Row{"configMapRef": store.Row{"name": names["configmap"]}}, store.Row{"secretRef": store.Row{"name": names["secret"]}}}}
	vars := store.Array(containerSpec["env"])
	if store.Bool(containerSpec["downward_api"]) {
		for _, field := range downwardFields {
			k, path := field.name, field.path
			vars = append(vars, store.Row{"name": k, "valueFrom": store.Row{"fieldRef": store.Row{"apiVersion": "v1", "fieldPath": path}}})
		}
	}
	container["env"] = vars
	if e := renderProbes(spec, container); e != nil {
		return nil, e
	}
	if seconds := store.Int(store.Object(spec["workload"])["pre_stop_seconds"]); seconds > 0 {
		hook := store.Row{"sleep": store.Row{"seconds": seconds}}
		if i.PreStopAction == "exec" {
			hook = store.Row{"exec": store.Row{"command": []any{"/bin/sh", "-c", "sleep " + strconv.FormatInt(seconds, 10)}}}
		}
		container["lifecycle"] = store.Row{"preStop": hook}
	}
	volumes, mounts := []any{}, []any{}
	for _, v := range store.Array(spec["mounts"]) {
		m := store.Object(v)
		obj := fileObjects[store.String(m["config"])]
		if obj == nil {
			return nil, fmt.Errorf("挂载配置 %s 不存在", m["config"])
		}
		name := store.String(m["volume"])
		if name == "" {
			name = "config-" + strconv.Itoa(len(volumes))
		}
		source := store.Row{"name": name}
		objName := store.Object(obj["metadata"])["name"]
		if obj["kind"] == "Secret" {
			source["secret"] = store.Row{"secretName": objName}
		} else {
			source["configMap"] = store.Row{"name": objName}
		}
		volumes = append(volumes, source)
		items := store.Strings(m["items"])
		if key := store.String(m["file_key"]); key != "" {
			mounts = append(mounts, store.Row{"name": name, "mountPath": m["path"], "subPath": key, "readOnly": true})
		} else if len(items) == 0 {
			mounts = append(mounts, store.Row{"name": name, "mountPath": m["path"], "readOnly": true})
		} else {
			for _, item := range items {
				if strings.ContainsAny(item, "/\\") || item == ".." {
					return nil, fmt.Errorf("挂载文件名无效")
				}
				mounts = append(mounts, store.Row{"name": name, "mountPath": strings.TrimRight(store.String(m["path"]), "/") + "/" + item, "subPath": item, "readOnly": true})
			}
		}
	}
	logConfig := store.Object(i.Profile["log"])
	if store.Bool(store.Object(spec["log"])["enabled"]) && store.Bool(logConfig["enabled"]) {
		hostPath := store.String(logConfig["host_path"])
		if !strings.HasPrefix(hostPath, "/") || strings.Contains(hostPath, "..") {
			return nil, fmt.Errorf("日志主机路径无效")
		}
		volumes = append(volumes, store.Row{"name": "logs", "hostPath": store.Row{"path": hostPath, "type": "DirectoryOrCreate"}})
		m := store.Row{"name": "logs", "mountPath": logConfig["mount_path"]}
		if logConfig["sub_path_expr"] != "" {
			m["subPathExpr"] = logConfig["sub_path_expr"]
		}
		mounts = append(mounts, m)
	}
	if len(mounts) > 0 {
		container["volumeMounts"] = mounts
	}
	pod := store.Row{"containers": []any{container}, "automountServiceAccountToken": false, "terminationGracePeriodSeconds": store.Object(spec["workload"])["termination_grace_period_seconds"]}
	if len(volumes) > 0 {
		pod["volumes"] = volumes
	}
	if pull := store.String(i.Profile["image_pull_secret"]); pull != "" {
		pod["imagePullSecrets"] = []any{store.Row{"name": pull}}
	}
	kind := WorkloadKind(spec)
	schedule := store.Object(i.Profile["scheduling"])
	if pool, poolLabel := store.String(schedule["node_pool"]), store.String(schedule["node_pool_label"]); pool != "" && poolLabel != "" {
		pod["nodeSelector"] = store.Row{poolLabel: pool}
	}
	// Instances spread across nodes and zones when they can. Hard rules are explicit opt-ins: with required
	// anti-affinity on a pool that has no spare node, a surge Pod has nowhere to go and the rollout never ends,
	// so a required rule replaces one instance at a time instead.
	requiredAntiAffinity := false
	if kind != "DaemonSet" {
		if store.Bool(schedule["anti_affinity"]) {
			term := store.Row{"labelSelector": store.Row{"matchLabels": selector}, "topologyKey": "kubernetes.io/hostname"}
			if store.String(schedule["anti_affinity_mode"]) == "required" {
				requiredAntiAffinity = true
				pod["affinity"] = store.Row{"podAntiAffinity": store.Row{"requiredDuringSchedulingIgnoredDuringExecution": []any{term}}}
			} else {
				pod["affinity"] = store.Row{"podAntiAffinity": store.Row{"preferredDuringSchedulingIgnoredDuringExecution": []any{store.Row{"weight": 100, "podAffinityTerm": term}}}}
			}
		}
		if store.Bool(schedule["zone_spread"]) {
			when := "ScheduleAnyway"
			if store.String(schedule["zone_spread_mode"]) == "required" {
				when = "DoNotSchedule"
			}
			pod["topologySpreadConstraints"] = []any{store.Row{"maxSkew": 1, "topologyKey": "topology.kubernetes.io/zone", "whenUnsatisfiable": when, "labelSelector": store.Row{"matchLabels": selector}}}
		}
	}
	annotations := store.Object(spec["pod_annotations"])
	monitoring := Merge(store.Object(i.Profile["monitoring"]), store.Object(spec["monitoring"]))
	if store.Bool(monitoring["prometheus_scrape"]) {
		annotations["prometheus.io/scrape"] = "true"
		if p := store.String(monitoring["prometheus_port"]); p != "" {
			annotations["prometheus.io/port"] = p
		}
		if p := store.String(monitoring["prometheus_path"]); p != "" {
			annotations["prometheus.io/path"] = p
		}
	}
	annotations["swr-builder/config-hash"] = store.Digest(i.Config)
	if a := store.Object(i.Config["artifact"]); len(a) > 0 {
		annotations["swr-builder/config-artifact"] = store.String(a["digest"])
	}
	if i.RevisionID > 0 {
		annotations["swr-builder/revision"] = fmt.Sprint(i.RevisionID)
	}
	if i.DeploymentID > 0 {
		annotations["swr-builder/deployment-id"] = fmt.Sprint(i.DeploymentID)
	}
	dep := object("apps/v1", kind, store.String(names["deployment"]))
	strategy := store.Row{"type": "RollingUpdate"}
	if requiredAntiAffinity {
		strategy["rollingUpdate"] = store.Row{"maxSurge": 0, "maxUnavailable": 1}
	}
	depSpec := store.Row{"selector": store.Row{"matchLabels": selector}, "strategy": strategy, "template": store.Row{"metadata": store.Row{"labels": Merge(labels, selector), "annotations": annotations}, "spec": pod}}
	hpa := store.Object(spec["hpa"])
	if kind == "DaemonSet" {
		delete(depSpec, "strategy")
		depSpec["updateStrategy"] = store.Row{"type": "RollingUpdate"}
	} else if !store.Bool(hpa["enabled"]) {
		replicas := spec["replicas"]
		if replicas == nil {
			replicas = store.Object(i.Profile["defaults"])["replicas"]
		}
		depSpec["replicas"] = replicas
	}
	dep["spec"] = depSpec
	objects = append(objects, dep)
	ingress := store.Object(spec["ingress"])
	if store.Bool(ingress["enabled"]) {
		if !store.Bool(service["enabled"]) {
			return nil, fmt.Errorf("Ingress 需要启用 Service")
		}
		host := store.String(ingress["host"])
		if host == "" {
			baseName := store.String(spec["base"])
			if baseName == "" {
				baseName = i.Name
			}
			host = strings.NewReplacer("{base}", baseName, "{namespace}", i.Namespace).Replace(store.String(i.Profile["host"]))
		}
		port := ingress["port"]
		if port == nil && len(ports) > 0 {
			port = store.Object(ports[0])["port"]
		}
		obj := object("networking.k8s.io/v1", "Ingress", store.String(names["ingress"]))
		entry := store.Object(i.Profile["ingress_entry"])
		if len(entry) > 0 {
			annotations := store.Clone(store.Object(entry["annotations"]))
			if annotations == nil {
				annotations = store.Row{}
			}
			if cls := store.String(entry["elb_class"]); cls != "" {
				annotations["kubernetes.io/elb.class"] = cls
			}
			if eid := store.String(entry["elb_id"]); eid != "" {
				annotations["kubernetes.io/elb.id"] = eid
			}
			if ep := store.String(entry["port"]); ep != "" {
				annotations["kubernetes.io/elb.port"] = ep
			}
			if certs := store.Strings(entry["certificate_ids"]); len(certs) > 0 {
				annotations["kubernetes.io/elb.tls-certificate-ids"] = strings.Join(certs, ",")
			}
			// 与 XAC 管理的主 Ingress 共用同一 ELB 监听（CCE 现状快照中三套环境均如此）。
			if master := store.String(entry["listener_master_ingress"]); master != "" {
				annotations["kubernetes.io/elb.listener-master-ingress"] = master
			}
			if len(annotations) > 0 {
				store.Object(obj["metadata"])["annotations"] = annotations
			}
		}
		rule := store.Row{"http": store.Row{"paths": []any{store.Row{"path": ingress["path"], "pathType": "Prefix", "backend": store.Row{"service": store.Row{"name": names["service"], "port": store.Row{"number": port}}}}}}}
		if host != "" {
			rule["host"] = host
		}
		is := store.Row{"rules": []any{rule}}
		if cl := store.String(i.Profile["ingress_class"]); cl != "" {
			is["ingressClassName"] = cl
		}
		if cl := store.String(entry["ingress_class"]); cl != "" {
			is["ingressClassName"] = cl
		}
		mode := store.String(ingress["url_match_mode"])
		if mode == "" {
			mode = store.String(entry["url_match_mode"])
		}
		if mode != "" {
			rule := store.Object(store.Array(is["rules"])[0])
			path := store.Object(store.Array(store.Object(rule["http"])["paths"])[0])
			path["property"] = store.Row{"ingress.beta.kubernetes.io/url-match-mode": mode}
		}
		if tls := store.Array(i.Profile["tls"]); len(tls) > 0 {
			is["tls"] = tls
		}
		obj["spec"] = is
		objects = append(objects, obj)
	}
	if store.Bool(hpa["enabled"]) {
		obj := object("autoscaling/v2", "HorizontalPodAutoscaler", store.String(names["hpa"]))
		metrics, err := hpaMetrics(hpa)
		if err != nil {
			return nil, err
		}
		hpaSpec := store.Row{"scaleTargetRef": store.Row{"apiVersion": "apps/v1", "kind": "Deployment", "name": names["deployment"]}, "minReplicas": hpa["min_replicas"], "maxReplicas": hpa["max_replicas"], "metrics": metrics}
		if beh := store.Object(hpa["behavior"]); len(beh) > 0 {
			hpaSpec["behavior"] = beh
		}
		obj["spec"] = hpaSpec
		objects = append(objects, obj)
	}
	return objects, nil
}
