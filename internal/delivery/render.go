package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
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
	if layout := Layout(spec); layout != "" && layout != LayoutStandard {
		return nil, fmt.Errorf("配置布局无效")
	} else if layout != "" {
		spec["layout"] = layout
	}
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
	// AppID is the unit's appId; a standard-layout unit's workload carries it as the hisappid label.
	AppID string
	// TLS mirrors the TLS_ENABLE switch of a standard-layout unit: HTTPS probes, the https Service port and the ELB
	// listener on 443.
	TLS                   bool
	Spec, Profile, Config store.Row
}

// LayoutStandard marks a unit created with the standard workload's k8s packages (1.6.4: pkg/image/k8s, pkg/global/k8s,
// pkg/secret/k8s).
// A specification without the marker, such as that of a unit created before the layout existed, a service of a
// namespace profile or a taken-over workload, renders the earlier layout unchanged.
const LayoutStandard = "standard"

// legacyLayoutDigest is the SHA-256 of the name the standard layout had before 2026-12. Migration 48 rewrites the
// stored specifications; a specification restored or imported from an older record is still read as standard.
const legacyLayoutDigest = "a00725d436f6420d594c88c94a3bcc1fa2c1806da9d5d6f578a065fd1e5e142f"

// Layout returns a specification's layout marker ("" for the earlier layout), reading the standard layout's former
// name as LayoutStandard.
func Layout(spec store.Row) string {
	layout := store.String(spec["layout"])
	if layout != "" && layout != LayoutStandard {
		if sum := sha256.Sum256([]byte(layout)); hex.EncodeToString(sum[:]) == legacyLayoutDigest {
			return LayoutStandard
		}
	}
	return layout
}

// Volume names of the standard deployment template.
const (
	ProductionVolume = "production-deploy-v"
	PropertiesVolume = "app-configmap"
	CertsVolume      = "certs-secret"
	LogVolume        = "ekslog"
	legacyLogVolume  = "logs"
)

// IsStandardLayout reports whether a unit renders the standard layout.
func IsStandardLayout(spec store.Row) bool { return Layout(spec) == LayoutStandard }

// StandardSpec is the specification of a new unit: the platform defaults with the standard
// layout's deployment settings on top.
func StandardSpec(raw store.Row) store.Row { return Merge(Defaults.Standard.Spec, raw) }

// StandardProfile is the deployment profile of a namespace that hosts standard-layout units.
func StandardProfile() store.Row { return Merge(Defaults.Profile, Defaults.Standard.Profile) }

// ProfileFor returns the profile a standard-layout unit renders with. A profile saved before such units existed holds
// the earlier platform defaults (naming {base}-app, a preferred spread, no log directory …); every value that still
// equals such a default takes the standard layout's value, while a value an administrator changed is kept. Other
// units use the profile as it is.
func ProfileFor(spec, profile store.Row) store.Row {
	if !IsStandardLayout(spec) {
		return profile
	}
	return upgradeProfile(Merge(Defaults.Profile, profile), Defaults.Standard.Profile, Defaults.Profile)
}

func upgradeProfile(profile, standard, legacy store.Row) store.Row {
	out := store.Clone(profile)
	for k, v := range standard {
		current, present := out[k]
		if m, ok := v.(map[string]any); ok {
			out[k] = upgradeProfile(store.Object(current), store.Row(m), store.Object(legacy[k]))
			continue
		}
		if !present || current == nil || store.JSON(current) == store.JSON(legacy[k]) {
			out[k] = v
		}
	}
	return out
}

func ObjectNames(i RenderInput) store.Row {
	base := store.String(i.Spec["base"])
	if base == "" {
		base = i.Name
	}
	names := store.Row{}
	profile := i.Profile
	if IsStandardLayout(i.Spec) {
		profile = ProfileFor(i.Spec, profile)
	}
	rules := store.Object(profile["naming"])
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
	standard := IsStandardLayout(spec)
	i.Profile = Merge(Defaults.Profile, i.Profile)
	if standard {
		i.Profile = ProfileFor(spec, i.Profile)
	}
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
	containerSpec := store.Object(spec["container"])
	vars := store.Array(containerSpec["env"])
	if standard {
		// A variable the standard template writes on the container itself (ADS_GRAY) takes its value from the effective configuration
		// and is not repeated in the ConfigMap.
		literal := make([]any, 0, len(vars))
		for _, raw := range vars {
			entry := store.Clone(store.Object(raw))
			if _, ok := entry["value"]; ok {
				if v, found := env[store.String(entry["name"])]; found {
					entry["value"] = v
					delete(env, store.String(entry["name"]))
				}
			}
			literal = append(literal, entry)
		}
		vars = literal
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
	// The standard config packages are the unit's own objects: <unit>-properties, <unit>-production-config and
	// <unit>-certs-secret, named by the profile's rules. A file refers to one by its role or by its name; each is
	// mounted through the standard template's volume for that role.
	unitFiles, unitVolumes := map[string]string{}, map[string]string{}
	if standard {
		for role, volume := range map[string]string{"properties": PropertiesVolume, "production": ProductionVolume, "certs": CertsVolume} {
			resolved := store.String(names[role])
			unitFiles[role], unitFiles[resolved] = resolved, resolved
			unitVolumes[role], unitVolumes[resolved] = volume, volume
		}
	}
	for _, raw := range store.Array(i.Config["files"]) {
		file := store.Object(raw)
		rawName := store.String(file["name"])
		name := rawName
		if standard && unitFiles[rawName] != "" {
			name = unitFiles[rawName]
		} else if name == "properties" {
			name = store.String(names["properties"])
		}
		kind := "ConfigMap"
		if file["kind"] == "secret_files" {
			kind = "Secret"
		}
		obj := object("v1", kind, name)
		originScope := store.String(store.Object(file["origin"])["scope_type"])
		if originScope != "" && originScope != "service" && rawName != "properties" && unitFiles[rawName] == "" {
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
	// The standard layout adds an https port when TLS_ENABLE is on.
	if tlsPort := store.Int(service["tls_port"]); standard && i.TLS && tlsPort > 0 && len(ports) > 0 {
		taken := false
		for _, raw := range ports {
			p := store.Object(raw)
			taken = taken || store.Int(p["port"]) == tlsPort || p["name"] == "https"
		}
		if !taken {
			ports = append(ports, store.Row{"name": "https", "port": tlsPort, "targetPort": tlsPort, "protocol": "TCP"})
		}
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
	container := store.Row{"name": names["container"], "image": i.Image, "imagePullPolicy": containerSpec["image_pull_policy"], "resources": store.Row{"requests": requests, "limits": limits}, "securityContext": store.Row{"runAsUser": 65532, "runAsGroup": 65532, "runAsNonRoot": true, "allowPrivilegeEscalation": false}, "envFrom": []any{store.Row{"configMapRef": store.Row{"name": names["configmap"]}}, store.Row{"secretRef": store.Row{"name": names["secret"]}}}}
	if standard {
		for _, flag := range []string{"stdin", "tty"} {
			if store.Bool(containerSpec[flag]) {
				container[flag] = true
			}
		}
	}
	if store.Bool(containerSpec["downward_api"]) {
		for _, field := range downwardFields {
			k, path := field.name, field.path
			vars = append(vars, store.Row{"name": k, "valueFrom": store.Row{"fieldRef": store.Row{"apiVersion": "v1", "fieldPath": path}}})
		}
	}
	container["env"] = vars
	if e := renderProbes(spec, container, i.TLS, standard); e != nil {
		return nil, e
	}
	if seconds := store.Int(store.Object(spec["workload"])["pre_stop_seconds"]); seconds > 0 {
		hook := store.Row{"sleep": store.Row{"seconds": seconds}}
		if i.PreStopAction == "exec" {
			shell := "/bin/sh"
			if standard {
				shell = "/bin/bash"
			}
			hook = store.Row{"exec": store.Row{"command": []any{shell, "-c", "sleep " + strconv.FormatInt(seconds, 10)}}}
		}
		container["lifecycle"] = store.Row{"preStop": hook}
	}
	volumes, mounts := []any{}, []any{}
	if standard {
		var err error
		if volumes, mounts, err = standardVolumes(spec, fileObjects, unitVolumes); err != nil {
			return nil, err
		}
	} else {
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
	}
	logConfig := store.Object(i.Profile["log"])
	if store.Bool(store.Object(spec["log"])["enabled"]) && store.Bool(logConfig["enabled"]) {
		hostPath := store.String(logConfig["host_path"])
		if !strings.HasPrefix(hostPath, "/") || strings.Contains(hostPath, "..") {
			return nil, fmt.Errorf("日志主机路径无效")
		}
		volume, hostSource := legacyLogVolume, store.Row{"path": hostPath, "type": "DirectoryOrCreate"}
		if standard {
			volume, hostSource = LogVolume, store.Row{"path": hostPath}
		}
		volumes = append(volumes, store.Row{"name": volume, "hostPath": hostSource})
		m := store.Row{"name": volume, "mountPath": logConfig["mount_path"]}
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
	if standard && kind != "DaemonSet" {
		standardScheduling(pod, schedule, selector)
	}
	if !standard && kind != "DaemonSet" {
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
	if standard {
		// deployment.mustache: the workload carries app and hisappid labels and surges by a quarter.
		strategy["rollingUpdate"] = store.Row{"maxSurge": "25%", "maxUnavailable": "25%"}
		workloadLabels := store.Object(store.Object(dep["metadata"])["labels"])
		for k, v := range selector {
			workloadLabels[k] = v
		}
		if i.AppID != "" {
			workloadLabels["hisappid"] = i.AppID
		}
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
			ep := store.String(entry["port"])
			if standard && (store.Bool(entry["default_port"]) || ep == "") {
				// ingress.mustache: the listener is 443 with TLS_ENABLE and 80 without.
				ep = "80"
				if i.TLS {
					ep = "443"
				}
			}
			if ep != "" {
				annotations["kubernetes.io/elb.port"] = ep
			}
			if certs := store.Strings(entry["certificate_ids"]); len(certs) > 0 && (!standard || i.TLS || ep != "80") {
				annotations["kubernetes.io/elb.tls-certificate-ids"] = strings.Join(certs, ",")
			}
			// 与平台主 Ingress 共用同一 ELB 监听（CCE 现状快照中三套环境均如此）。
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

// standardVolumes mounts each configuration object through one volume, its files one by one with subPath and without
// readOnly, as the standard deployment template does: production-deploy-v, app-configmap and certs-secret.
func standardVolumes(spec store.Row, fileObjects map[string]store.Row, roles map[string]string) ([]any, []any, error) {
	volumes, mounts := []any{}, []any{}
	volumeOf := map[string]string{}
	used := map[string]bool{LogVolume: true}
	for _, v := range store.Array(spec["mounts"]) {
		m := store.Object(v)
		config := store.String(m["config"])
		obj := fileObjects[config]
		if obj == nil {
			return nil, nil, fmt.Errorf("挂载配置 %s 不存在", m["config"])
		}
		name := volumeOf[config]
		if name == "" {
			if name = store.String(m["volume"]); name == "" {
				name = roles[config]
			}
			for n := len(volumes); name == "" || used[name]; n++ {
				name = "config-" + strconv.Itoa(n)
			}
			used[name], volumeOf[config] = true, name
			source := store.Row{"name": name}
			objName := store.Object(obj["metadata"])["name"]
			if obj["kind"] == "Secret" {
				source["secret"] = store.Row{"secretName": objName, "defaultMode": 420}
			} else {
				source["configMap"] = store.Row{"name": objName}
			}
			volumes = append(volumes, source)
		}
		items := store.Strings(m["items"])
		if key := store.String(m["file_key"]); key != "" {
			mounts = append(mounts, store.Row{"name": name, "mountPath": m["path"], "subPath": key})
		} else if len(items) == 0 {
			mounts = append(mounts, store.Row{"name": name, "mountPath": m["path"]})
		} else {
			for _, item := range items {
				if strings.ContainsAny(item, "/\\") || item == ".." {
					return nil, nil, fmt.Errorf("挂载文件名无效")
				}
				mounts = append(mounts, store.Row{"name": name, "mountPath": strings.TrimRight(store.String(m["path"]), "/") + "/" + item, "subPath": item})
			}
		}
	}
	return volumes, mounts, nil
}

// standardScheduling writes the standard template's rules: instances on different nodes and an even spread over zones. A profile can turn
// either rule off or make it a preference for a cluster that cannot satisfy it (a single node or zone).
func standardScheduling(pod, schedule, selector store.Row) {
	if store.Bool(schedule["anti_affinity"]) {
		expressions := []any{}
		keys := make([]string, 0, len(selector))
		for k := range selector {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			expressions = append(expressions, store.Row{"key": k, "operator": "In", "values": []any{selector[k]}})
		}
		term := store.Row{"labelSelector": store.Row{"matchExpressions": expressions}, "topologyKey": "kubernetes.io/hostname"}
		if store.String(schedule["anti_affinity_mode"]) == "preferred" {
			pod["affinity"] = store.Row{"podAntiAffinity": store.Row{"preferredDuringSchedulingIgnoredDuringExecution": []any{store.Row{"weight": 100, "podAffinityTerm": term}}}}
		} else {
			pod["affinity"] = store.Row{"podAntiAffinity": store.Row{"requiredDuringSchedulingIgnoredDuringExecution": []any{term}}}
		}
	}
	if store.Bool(schedule["zone_spread"]) {
		when := "DoNotSchedule"
		if store.String(schedule["zone_spread_mode"]) == "preferred" {
			when = "ScheduleAnyway"
		}
		pod["topologySpreadConstraints"] = []any{store.Row{"maxSkew": 1, "topologyKey": "topology.kubernetes.io/zone", "whenUnsatisfiable": when, "labelSelector": store.Row{"matchLabels": selector}}}
	}
}
