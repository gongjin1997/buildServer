package server

import (
	"fmt"
	"slices"

	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

type ingressBackend struct {
	path    string
	service store.Row
}

func ingressServiceBackends(o store.Row) []ingressBackend {
	var result []ingressBackend
	add := func(path string, backend any) {
		if service := store.Object(backend)["service"]; service != nil {
			result = append(result, ingressBackend{path + ".service", store.Object(service)})
		}
	}
	spec := store.Object(o["spec"])
	add("spec.defaultBackend", spec["defaultBackend"])
	for i, rule := range store.Array(spec["rules"]) {
		for j, path := range store.Array(store.Object(store.Object(rule)["http"])["paths"]) {
			add(fmt.Sprintf("spec.rules[%d].http.paths[%d].backend", i, j), store.Object(path)["backend"])
		}
	}
	return result
}

func ingressTargets(o store.Row) []string {
	var names []string
	for _, target := range ingressServiceBackends(o) {
		if name := store.String(target.service["name"]); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func validateIngressPorts(o store.Row, services map[string]store.Row) error {
	for _, backend := range ingressServiceBackends(o) {
		name := store.String(backend.service["name"])
		svc := services[name]
		if svc == nil {
			return invalid(fmt.Sprintf("%s 的 %s.name 引用的 Service/%s 未包含在本单元清单中", objectKey(o), backend.path, name))
		}
		port := store.Object(backend.service["port"])
		label, _ := port["name"].(string)
		number := store.Int(port["number"])
		numeric := number > 0 && number <= 65535 && store.String(port["number"]) == fmt.Sprint(number)
		if _, quoted := port["number"].(string); quoted {
			numeric = false
		}
		found := slices.ContainsFunc(store.Array(store.Object(svc["spec"])["ports"]), func(raw any) bool {
			p := store.Object(raw)
			return (label != "" && port["number"] == nil && p["name"] == label) || (port["name"] == nil && numeric && number == store.Int(p["port"]))
		})
		if !found {
			if label == "" {
				label = store.String(port["number"])
			}
			return invalid(fmt.Sprintf("%s 的 %s.port 无法匹配 Service/%s 对外提供的端口 %q", objectKey(o), backend.path, name, label))
		}
	}
	return nil
}

func transport(port store.Row) string {
	if protocol := store.String(port["protocol"]); protocol != "" {
		return protocol
	}
	return "TCP"
}

func namedPodPorts(workload store.Row) map[string]bool {
	ports := map[string]bool{}
	pod := podSpec(workload)
	for _, group := range []string{"containers", "initContainers"} {
		for _, item := range store.Array(pod[group]) {
			c := store.Object(item)
			if group == "initContainers" && c["restartPolicy"] != "Always" {
				continue
			}
			for _, raw := range store.Array(c["ports"]) {
				p := store.Object(raw)
				ports[transport(p)+"/"+store.String(p["name"])] = true
			}
		}
	}
	return ports
}

// Check relationships after overlays and native takeover fields have reached their final values.
// Kubernetes admits a Service or Ingress even when its selector or a referenced port has no match.
func reconcileWorkloadLinks(input delivery.RenderInput, objects []store.Row, trace delivery.WorkloadSources) error {
	names := delivery.ObjectNames(input)
	services := map[string]store.Row{}
	var workload store.Row
	for _, o := range objects {
		switch o["kind"] {
		case "Service":
			services[store.String(store.Object(o["metadata"])["name"])] = o
		case "Deployment", "DaemonSet":
			workload = o
		}
	}
	if workload == nil {
		return invalid("部署单元清单缺少主工作负载")
	}
	template := store.Object(store.Object(workload["spec"])["template"])
	labels := store.Object(store.Object(template["metadata"])["labels"])
	podPorts := namedPodPorts(workload)
	var autoscaler string
	for _, o := range objects {
		spec := store.Object(o["spec"])
		switch o["kind"] {
		case "Service":
			if !selectorMatches(store.Object(spec["selector"]), labels) {
				if store.Bool(store.Object(input.Spec["service"])["enabled"]) && store.Object(o["metadata"])["name"] == names["service"] {
					return invalid(objectKey(o) + " 的 spec.selector 与 " + objectKey(workload) + " 的 Pod 标签不匹配")
				}
				// An additional Service may intentionally route to a different application or external endpoints.
				continue
			}
			if spec["clusterIP"] == "None" {
				continue // Headless Services route directly to Pod IPs.
			}
			for n, raw := range store.Array(spec["ports"]) {
				p := store.Object(raw)
				if target, ok := p["targetPort"].(string); ok && !podPorts[transport(p)+"/"+target] {
					return invalid(fmt.Sprintf("%s 的 spec.ports[%d].targetPort 引用 %q，%s 的 Pod 未声明此 %s 命名端口", objectKey(o), n, target, objectKey(workload), transport(p)))
				}
			}
		case "Ingress":
			if err := validateIngressPorts(o, services); err != nil {
				return err
			}
		case "HorizontalPodAutoscaler":
			ref := store.Object(spec["scaleTargetRef"])
			if ref["apiVersion"] != "apps/v1" || ref["kind"] != "Deployment" || workload["kind"] != ref["kind"] || store.Object(workload["metadata"])["name"] != ref["name"] {
				return invalid(objectKey(o) + " 的 spec.scaleTargetRef 必须指向本单元的 apps/v1 Deployment")
			}
			if autoscaler != "" {
				return invalid(objectKey(o) + " 与 " + autoscaler + " 同时控制 " + objectKey(workload) + " 的副本数")
			}
			min := int64(1)
			if spec["minReplicas"] != nil {
				min = store.Int(spec["minReplicas"])
			}
			max := store.Int(spec["maxReplicas"])
			if min < 0 || max < 1 || max < min {
				return invalid(objectKey(o) + " 的 spec.minReplicas 与 spec.maxReplicas 副本范围无效")
			}
			autoscaler = objectKey(o)
		}
	}
	if autoscaler != "" {
		delete(store.Object(workload["spec"]), "replicas")
		if trace != nil {
			key := objectKey(workload)
			trace[key] = slices.DeleteFunc(trace[key], func(row store.Row) bool { return row["path"] == "spec.replicas" })
		}
	}
	return nil
}

type manifestConditionsKey struct{}

func workloadObjectConditions(input delivery.RenderInput, template *delivery.WorkloadTemplate, objects []store.Row) []contracts.WorkloadObjectCondition {
	names := delivery.ObjectNames(input)
	var result []contracts.WorkloadObjectCondition
	for _, role := range []struct{ base, kind string }{{"service", "Service"}, {"ingress", "Ingress"}, {"hpa", "HorizontalPodAutoscaler"}} {
		name := store.String(names[role.base])
		reason := "部署单元生效配置"
		if template != nil {
			reason = "模板未声明此基础对象"
			for _, part := range template.Objects {
				if part.Base != role.base {
					continue
				}
				switch {
				case part.When != "":
					reason = "模板条件参数 · " + part.When
				case part.Enabled != nil:
					reason = "模板固定开关"
				default:
					reason = "部署单元生效配置"
				}
				break
			}
		}
		initial := len(result)
		for _, o := range objects {
			if o["kind"] != role.kind {
				continue
			}
			objectName := store.String(store.Object(o["metadata"])["name"])
			source := reason
			if store.Bool(input.Spec["native_origin"]) {
				source = "接管后生效清单"
			} else if objectName != name || reason == "模板未声明此基础对象" {
				source = "模板自定义对象"
			}
			result = append(result, contracts.WorkloadObjectCondition{Kind: role.kind, Name: objectName, Enabled: true, Source: source})
		}
		if initial == len(result) {
			result = append(result, contracts.WorkloadObjectCondition{Kind: role.kind, Enabled: false, Source: reason})
		}
	}
	return result
}
