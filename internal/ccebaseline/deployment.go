package ccebaseline

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var quantity = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?(?:[EPTGMK]i?|[numk])?$`)

func (a *analyzer) parameter(s *unitState, key string, v any, src string) {
	if v == nil {
		return
	}
	text, ok := scalar(v)
	if !ok {
		a.warn(s.unit.Key + ": 部署参数 " + key + " 结构不完整")
		a.add(s, key, CategoryDeployment, nil, src, false, true, false, false)
		return
	}
	a.add(s, key, CategoryDeployment, &text, src, false, false, false, false)
}

func (a *analyzer) integer(s *unitState, key string, v any, src string, min, max int) {
	if v == nil {
		return
	}
	text, ok := scalar(v)
	n, err := strconv.Atoi(text)
	if !ok || err != nil || n < min || (max > 0 && n > max) {
		a.warn(s.unit.Key + ": 部署参数 " + key + " 数值无效")
		a.add(s, key, CategoryDeployment, nil, src, false, true, false, false)
		return
	}
	a.parameter(s, key, strconv.Itoa(n), src)
}

func (a *analyzer) deployment(s *unitState, ns *namespace, w workload, c container) {
	src := source(ns.Name, w.Kind, w.Name)
	s.unit.Observed["ports"] = safeList(c.Ports, "name", "containerPort", "hostPort", "protocol")
	s.unit.Observed["volume_mounts"] = safeList(c.VolumeMounts, "name", "mountPath", "subPath", "subPathExpr", "readOnly")
	volumes := []object{}
	for _, v := range w.Volumes {
		o := safeScalars(v, "name", "type")
		if kind := str(v["type"]); kind == "ConfigMap" || kind == "Secret" || kind == "PVC" {
			if name := str(v["source"]); identifier.MatchString(name) {
				o["source"] = name
			}
		} else if kind == "hostPath" {
			if path := str(v["source"]); strings.HasPrefix(path, "/") && !unsafeValue(path) {
				o["source"] = path
			}
		}
		items := []object{}
		for _, raw := range array(v["items"]) {
			items = append(items, safeScalars(obj(raw), "key", "path"))
		}
		if len(items) > 0 {
			o["items"] = items
		}
		volumes = append(volumes, o)
	}
	s.unit.Observed["volumes"] = volumes
	resources := object{}
	for _, pair := range []struct{ input, suffix string }{{"requests", "request"}, {"limits", "limit"}} {
		m := obj(c.Resources[pair.input])
		safe := object{}
		for _, k := range []string{"cpu", "memory"} {
			if v, ok := m[k]; ok {
				text, isScalar := scalar(v)
				if isScalar && quantity.MatchString(text) {
					safe[k] = v
					a.parameter(s, "resources."+k+"_"+pair.suffix, v, src+"/"+c.Name+"#resources/"+pair.input+"/"+k)
				} else {
					a.warn(s.unit.Key + ": 无效资源数量，未采用")
					a.add(s, "resources."+k+"_"+pair.suffix, CategoryDeployment, nil, src+"/"+c.Name+"#resources", false, true, false, false)
				}
			}
		}
		if len(safe) > 0 {
			resources[pair.input] = safe
		}
	}
	s.unit.Observed["resources"] = resources
	if c.ImagePullPolicy != "" {
		if c.ImagePullPolicy == "Always" || c.ImagePullPolicy == "IfNotPresent" || c.ImagePullPolicy == "Never" {
			a.parameter(s, "image.pull_policy", c.ImagePullPolicy, src+"/"+c.Name+"#imagePullPolicy")
		} else {
			a.warn(s.unit.Key + ": imagePullPolicy 无效")
		}
	}
	for _, name := range unique(w.ImagePullSecrets) {
		if !identifier.MatchString(name) {
			a.warn(s.unit.Key + ": imagePullSecrets 名称无效")
			continue
		}
		s.unit.SecretRefs = append(s.unit.SecretRefs, source(ns.Name, "Secret", name))
		a.parameter(s, "image.pull_secret", name, src+"#imagePullSecrets/"+name)
	}
	if w.Kind != "DaemonSet" {
		a.integer(s, "replicas", w.Replicas, src+"#replicas", 0, 0)
	}
	if w.AntiAffinity != nil {
		a.parameter(s, "scheduling.anti_affinity", *w.AntiAffinity, src+"#has_anti_affinity")
	}
	if w.TopologySpread != nil {
		a.parameter(s, "scheduling.zone_spread", *w.TopologySpread, src+"#has_topology_spread")
	}
	probes := object{}
	for _, p := range []struct {
		name string
		data object
	}{{"livenessProbe", c.LivenessProbe}, {"readinessProbe", c.ReadinessProbe}, {"startupProbe", c.StartupProbe}} {
		if len(p.data) == 0 {
			continue
		}
		observed := safeScalars(p.data, "type", "scheme", "path", "port", "initialDelaySeconds", "periodSeconds", "timeoutSeconds", "successThreshold", "failureThreshold", "command_args_count")
		probes[p.name] = observed
		ps := src + "/" + c.Name + "#" + p.name
		switch str(p.data["type"]) {
		case "httpGet", "http":
			a.parameter(s, "probe.type", "http", ps)
		case "tcpSocket", "tcp":
			a.parameter(s, "probe.type", "tcp", ps)
		case "exec":
			// 原生 exec 只保留脱敏结构，现有 XAC 通用 probe 不支持它。
			a.warn(s.unit.Key + ": exec probe 无法映射通用 probe.type，保留 Observed 待确认")
			a.add(s, "probe.type", CategoryDeployment, nil, ps, false, true, false, false)
		default:
			a.warn(s.unit.Key + ": 无法确定 probe.type")
			a.add(s, "probe.type", CategoryDeployment, nil, ps, false, true, false, false)
		}
		for _, k := range []string{"scheme", "path"} {
			if v, ok := p.data[k]; ok && v != nil {
				a.parameter(s, "probe."+k, v, ps+"/"+k)
			}
		}
		a.port(s, "probe.port", p.data["port"], ps+"/port", c.Ports)
	}
	s.unit.Observed["probes"] = probes
	services := []object{}
	for _, svc := range ns.Services {
		if !selects(svc.Selector, w.Labels) {
			continue
		}
		ss := source(ns.Name, "Service", svc.Name)
		services = append(services, object{"name": svc.Name, "type": svc.Type, "ports": safeList(svc.Ports, "name", "protocol", "port", "targetPort", "nodePort", "appProtocol")})
		if svc.Type != "" {
			a.parameter(s, "service.type", svc.Type, ss+"#type")
		}
		if len(svc.Ports) > 0 {
			a.integer(s, "service.port", svc.Ports[0]["port"], ss+"#ports/0/port", 1, 65535)
			a.port(s, "service.target_port", svc.Ports[0]["targetPort"], ss+"#ports/0/targetPort", c.Ports)
		}
	}
	sort.Slice(services, func(i, j int) bool { return str(services[i]["name"]) < str(services[j]["name"]) })
	s.unit.Observed["services"] = services
	a.hpas(s, ns, w)
	for _, m := range c.VolumeMounts {
		name, path := str(m["name"]), str(m["mountPath"])
		if !logMount(name, path) {
			continue
		}
		ms := src + "/" + c.Name + "#volumeMounts/" + name
		a.parameter(s, "log.enabled", true, ms)
		a.parameter(s, "log.mount_path", path, ms)
		if sub := str(m["subPathExpr"]); sub != "" {
			a.parameter(s, "log.sub_path_expr", sub, ms)
		}
		for _, v := range w.Volumes {
			if str(v["name"]) == name && str(v["type"]) == "hostPath" {
				a.parameter(s, "log.host_path", v["source"], src+"#volumes/"+name)
			}
		}
	}
}

func safeList(list []object, allowed ...string) []object {
	out := make([]object, 0, len(list))
	for _, v := range list {
		out = append(out, safeScalars(v, allowed...))
	}
	return out
}
func selects(selector, labels map[string]string) bool {
	if len(selector) == 0 {
		return false
	}
	for k, v := range selector {
		if x, ok := labels[k]; !ok || x != v {
			return false
		}
	}
	return true
}
func logMount(name, path string) bool {
	nonLogWords := map[string]bool{"catalog": true, "dialog": true, "blog": true, "changelog": true, "backlog": true, "analog": true, "prolog": true, "epilog": true}
	for _, segment := range strings.FieldsFunc(strings.ToLower(name+"/"+path), func(r rune) bool { return r == '/' || r == '-' || r == '_' || r == '.' }) {
		if segment == "log" || segment == "logs" || segment == "applog" || segment == "ekslog" {
			return true
		}
		if len(segment) > 3 && strings.HasSuffix(segment, "log") && !nonLogWords[segment] {
			return true
		}
	}
	return false
}

func (a *analyzer) hpas(s *unitState, ns *namespace, w workload) {
	matched := false
	observed := []object{}
	for _, h := range ns.HPAs {
		if h.ScaleTargetRef.Name != w.Name || h.ScaleTargetRef.Kind != w.Kind {
			continue
		}
		matched = true
		src := source(ns.Name, "HorizontalPodAutoscaler", h.Name)
		a.parameter(s, "hpa.enabled", true, src)
		a.integer(s, "hpa.min_replicas", h.MinReplicas, src+"#minReplicas", 1, 0)
		a.integer(s, "hpa.max_replicas", h.MaxReplicas, src+"#maxReplicas", 1, 0)
		o := object{"name": h.Name}
		metrics := []object{}
		if v, ok := scalar(h.MinReplicas); ok && !unsafeValue(v) {
			o["minReplicas"] = h.MinReplicas
		}
		if v, ok := scalar(h.MaxReplicas); ok && !unsafeValue(v) {
			o["maxReplicas"] = h.MaxReplicas
		}
		for _, metric := range h.Metrics {
			// 不复制对象/外部指标选择器或任意 annotations。
			if str(metric["type"]) != "Resource" {
				continue
			}
			r := obj(metric["resource"])
			name := str(r["name"])
			if name != "cpu" && name != "memory" {
				continue
			}
			t := obj(r["target"])
			target := safeScalars(t, "type", "averageUtilization", "averageValue")
			metrics = append(metrics, object{"type": "Resource", "resource": object{"name": name, "target": target}})
			if str(t["type"]) == "Utilization" && name == "cpu" {
				a.integer(s, "hpa."+name+"_utilization", t["averageUtilization"], src+"#metrics/"+name, 1, 0)
			} else {
				a.warn(s.unit.Key + ": 扩展 HPA 指标只保留在 Observed，未映射为通用部署参数")
			}
		}
		sort.Slice(metrics, func(i, j int) bool {
			a, _ := json.Marshal(metrics[i])
			b, _ := json.Marshal(metrics[j])
			return string(a) < string(b)
		})
		o["metrics"] = metrics
		observed = append(observed, o)
	}
	// 快照采集器会忽略 HPA 读取失败，空数组不足以证明 HPA 已禁用。
	if !matched {
		a.warn(s.unit.Key + ": 未观测到匹配的 HPA，不推断 hpa.enabled=false")
	}
	sort.Slice(observed, func(i, j int) bool { return str(observed[i]["name"]) < str(observed[j]["name"]) })
	s.unit.Observed["hpas"] = observed
}

// 只有唯一匹配的容器端口名称才能转换成 XAC 整数参数；否则保持 pending。
func (a *analyzer) port(s *unitState, key string, v any, src string, ports []object) {
	if v == nil {
		return
	}
	text, ok := scalar(v)
	if _, err := strconv.Atoi(text); ok && err == nil {
		a.integer(s, key, v, src, 1, 65535)
		return
	}
	matched := map[string]bool{}
	for _, p := range ports {
		if str(p["name"]) == text {
			if port, ok := scalar(p["containerPort"]); ok {
				matched[port] = true
			}
		}
	}
	if len(matched) == 1 {
		a.integer(s, key, keys(matched)[0], src, 1, 65535)
		return
	}
	a.warn(s.unit.Key + ": 命名端口无法唯一解析，参数 " + key + " 待确认")
	a.add(s, key, CategoryDeployment, nil, src, false, true, false, false)
}
