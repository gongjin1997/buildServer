package ccebaseline

import (
	"strconv"
	"strings"
)

// 证书关系仅来自 Ingress 的显式证书注解/TLS 和可唯一解析的后端。
// namespace_ingress_inventory 是库存，不是 DU 绑定，不能广播给命名空间的应用。
func (a *analyzer) ingressRelations(namespaces []namespace) {
	units := map[string]*Unit{}
	for _, s := range a.states {
		units[s.unit.Key] = &s.unit
		s.unit.Observed["ingresses"] = []object{}
		s.unit.Observed["namespace_ingress_inventory"] = []object{}
	}
	for _, ns := range namespaces {
		inventory := []object{}
		for _, ing := range ns.Ingresses {
			src := source(ns.Name, "Ingress", ing.Name)
			base := object{"namespace": ns.Name, "name": ing.Name, "source": src}
			if ingressClass.MatchString(ing.IngressClassName) {
				base["ingress_class"] = ing.IngressClassName
			}
			elb := object{}
			if id := str(ing.ELB["kubernetes.io/elb.id"]); cloudID.MatchString(id) {
				elb["instance_id"] = id
			}
			if class := str(ing.ELB["kubernetes.io/elb.class"]); elbClass.MatchString(class) {
				elb["elb_class"] = class
			}
			if port, ok := portIdentity(ing.ELB["kubernetes.io/elb.port"]); ok {
				if n, e := strconv.Atoi(port); e == nil {
					elb["port"] = n
				}
			}
			if master := str(ing.ELB["kubernetes.io/elb.listener-master-ingress"]); listenerMaster.MatchString(master) {
				elb["listener_master_ingress"] = master
			}
			base["elb"] = elb
			certRefs := []string{}
			for _, id := range strings.Split(str(ing.ELB["kubernetes.io/elb.tls-certificate-ids"]), ",") {
				id = strings.TrimSpace(id)
				if cloudID.MatchString(id) && !unsafeValue(id) {
					certRefs = append(certRefs, "elb_certificate/"+id)
				}
			}
			certRefs = unique(certRefs)
			tls := []object{}
			for _, entry := range ing.TLS {
				name := str(entry["secretName"])
				if !identifier.MatchString(name) {
					continue
				}
				hosts := []string{}
				for _, h := range array(entry["hosts"]) {
					if safeHost(str(h)) {
						hosts = append(hosts, str(h))
					}
				}
				tls = append(tls, object{"secret_ref": source(ns.Name, "Secret", name), "hosts": unique(hosts)})
			}
			base["tls"] = sortedObjects(tls)
			base["certificate_refs"] = certRefs
			backends := []object{}
			targets := map[string][]object{}
			unresolved := false
			tlsUsed := map[string]bool{}
			for _, rule := range ing.Rules {
				host := str(rule["host"])
				for _, raw := range array(obj(rule["http"])["paths"]) {
					p := obj(raw)
					native := obj(p["backend"])
					svc := obj(native["service"])
					name := str(svc["name"])
					port := obj(svc["port"])["number"]
					if port == nil {
						port = obj(svc["port"])["name"]
					}
					if name == "" {
						name = str(native["serviceName"])
						port = native["servicePort"]
					}
					b := object{}
					if identifier.MatchString(name) {
						b["service"] = name
					}
					if _, ok := portIdentity(port); ok {
						b["port"] = port
					}
					if host != "" && safeHost(host) {
						b["host"] = host
					}
					if v := str(p["path"]); strings.HasPrefix(v, "/") && !unsafeValue(v) && !truncated(v) {
						b["path"] = v
					}
					if v := str(p["pathType"]); v == "Exact" || v == "Prefix" || v == "ImplementationSpecific" {
						b["path_type"] = v
					}
					refs := append([]string{}, certRefs...)
					for _, t := range tls {
						hosts := t["hosts"].([]string)
						for _, h := range hosts {
							if h == host && host != "" {
								ref := str(t["secret_ref"])
								refs = append(refs, ref)
								tlsUsed[ref] = true
								break
							}
						}
					}
					b["certificate_refs"] = unique(refs)
					target := ""
					if b["service"] != nil && b["port"] != nil && (host == "" || safeHost(host)) {
						target = ingressTarget(ns, name, port)
					}
					if u := units[target]; u != nil {
						b["unit"] = target
						targets[target] = append(targets[target], b)
					} else {
						unresolved = true
					}
					backends = append(backends, b)
				}
			}
			if len(backends) == 0 {
				unresolved = true
			}
			for _, t := range tls {
				if !tlsUsed[str(t["secret_ref"])] {
					unresolved = true
				}
			}
			base["backends"] = sortedObjects(backends)
			for _, target := range keys(targets) {
				entry := object{}
				for k, v := range base {
					entry[k] = v
				}
				entry["backends"] = sortedObjects(targets[target])
				refs := []string{}
				for _, b := range targets[target] {
					refs = append(refs, b["certificate_refs"].([]string)...)
				}
				entry["certificate_refs"] = unique(refs)
				entry["association"] = "unique"
				// TLS 列表也限制到该 DU 后端的证书，避免旁路广播其他域名证书。
				unitTLS := []object{}
				for _, t := range tls {
					for _, ref := range refs {
						if str(t["secret_ref"]) == ref {
							unitTLS = append(unitTLS, t)
							break
						}
					}
				}
				entry["tls"] = sortedObjects(unitTLS)
				appendObserved(units[target], "ingresses", entry)
				units[target].CertificateRefs = append(units[target].CertificateRefs, refs...)
			}
			if unresolved {
				base["association"] = "unresolved"
				inventory = append(inventory, base)
				a.warn(src + ": 无法唯一关联全部 Ingress 后端或 TLS 证书，未解析部分仅留命名空间库存，禁止广播证书")
			}
		}
		inventory = sortedObjects(inventory)
		for _, s := range a.states {
			if s.unit.Namespace == ns.Name {
				s.unit.Observed["namespace_ingress_inventory"] = inventory
				items, _ := s.unit.Observed["ingresses"].([]object)
				s.unit.Observed["ingresses"] = sortedObjects(items)
			}
		}
	}
}

func portIdentity(v any) (string, bool) {
	s, ok := scalar(v)
	if !ok || s == "" {
		return "", false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return strconv.Itoa(n), n > 0 && n <= 65535
	}
	return s, identifier.MatchString(s)
}

func safeHost(s string) bool {
	if s == "" || len(s) > 253 || unsafeValue(s) || truncated(s) {
		return false
	}
	s = strings.TrimPrefix(s, "*.")
	for _, p := range strings.Split(s, ".") {
		if !identifier.MatchString(p) {
			return false
		}
	}
	return true
}

func ingressTarget(ns namespace, serviceName string, backendPort any) string {
	var svc *service
	for i := range ns.Services {
		if ns.Services[i].Name == serviceName {
			svc = &ns.Services[i]
			break
		}
	}
	if svc == nil || len(svc.Selector) == 0 {
		return ""
	}
	backend, ok := portIdentity(backendPort)
	if !ok {
		return ""
	}
	selected := []object{}
	for _, p := range svc.Ports {
		number, _ := portIdentity(p["port"])
		if str(p["name"]) == backend || number == backend {
			selected = append(selected, p)
		}
	}
	if len(selected) != 1 {
		return ""
	}
	target, ok := portIdentity(selected[0]["targetPort"])
	if !ok {
		return ""
	}
	workloads := []workload{}
	for _, w := range ns.Workloads {
		if selects(svc.Selector, w.Labels) {
			workloads = append(workloads, w)
		}
	}
	if len(workloads) != 1 {
		return ""
	}
	w := workloads[0]
	candidates := []string{}
	_, numericErr := strconv.Atoi(target)
	for _, c := range w.Containers {
		matches := numericErr == nil && len(w.Containers) == 1
		for _, p := range c.Ports {
			number, _ := portIdentity(p["containerPort"])
			if (numericErr != nil && str(p["name"]) == target) || (numericErr == nil && number == target) {
				matches = true
			}
		}
		if matches {
			candidates = append(candidates, source(ns.Name, w.Kind, w.Name)+"/"+c.Name)
		}
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	return ""
}
