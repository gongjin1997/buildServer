package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var sensitiveKeyPattern = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|apikey|api_key|access_key|accesskey|private_key|privatekey|signkey|sign_key|credential|auth_key|keystore|truststore|masterkey|encrypt_key|client_secret|(^|[._-])(ak|sk)($|[._-]))`)

func isSensitiveConfigKey(key string) bool {
	k := strings.TrimSpace(key)
	if k == "" {
		return false
	}
	if sensitiveCatalogKeys[k] {
		return true
	}
	return sensitiveKeyPattern.MatchString(k)
}

// urlCredential 匹配 scheme://user:password@ 形式的内嵌口令。
var urlCredential = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^/\s:@]+):[^@\s/]+@`)

func maskURLCredentials(value string) string {
	return urlCredential.ReplaceAllString(value, "${1}:〈已隐藏〉@")
}

// sanitizePropertiesOrText 按行扫描 properties / yaml / env 文本，对疑似敏感键脱敏，并规范非法 UTF-8 字节。
func sanitizePropertiesOrText(keyName, raw string, maxBytes int) string {
	clean := maskURLCredentials(strings.ToValidUTF8(raw, ""))
	if isSensitiveConfigKey(keyName) {
		return "〈敏感值已隐藏〉"
	}
	truncated := false
	if maxBytes > 0 && len(clean) > maxBytes {
		clean = clean[:maxBytes]
		truncated = true
	}
	lines := strings.Split(clean, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if eq := strings.IndexByte(line, '='); eq > 0 {
			lhs := strings.TrimSpace(line[:eq])
			rhs := strings.TrimSpace(line[eq+1:])
			// 保留占位符引用 ${j2c.*} 或环境变量引用，仅脱敏直接硬编码的敏感值
			if isSensitiveConfigKey(lhs) && rhs != "" && !strings.HasPrefix(rhs, "${") {
				lines[i] = line[:eq+1] + "〈敏感值已隐藏〉"
			}
			continue
		}
		if colon := strings.IndexByte(line, ':'); colon > 0 && !strings.Contains(line[:colon], "://") {
			lhs := strings.TrimSpace(strings.TrimLeft(line[:colon], "- "))
			rhs := strings.TrimSpace(line[colon+1:])
			if isSensitiveConfigKey(lhs) && rhs != "" && !strings.HasPrefix(rhs, "${") && !strings.HasPrefix(rhs, "#") {
				lines[i] = line[:colon+1] + " 〈敏感值已隐藏〉"
			}
		}
	}
	out := strings.Join(lines, "\n")
	if truncated {
		out += "\n...（内容已截断）"
	}
	return out
}

func safeAnnotations(raw any) store.Row {
	src := store.Object(raw)
	if len(src) == 0 {
		return store.Row{}
	}
	out := store.Row{}
	for k, v := range src {
		if k == "kubectl.kubernetes.io/last-applied-configuration" {
			continue
		}
		if isSensitiveConfigKey(k) {
			out[k] = "〈敏感值已隐藏〉"
			continue
		}
		out[k] = v
	}
	return out
}

func extractELBAnnotations(raw any) store.Row {
	src := store.Object(raw)
	if len(src) == 0 {
		return store.Row{}
	}
	out := store.Row{}
	for k, v := range src {
		if strings.HasPrefix(k, "kubernetes.io/elb.") || strings.HasPrefix(k, "ingress.beta.kubernetes.io/") || k == "property" {
			out[k] = v
		}
	}
	return out
}

func summarizeProbe(raw any) store.Row {
	p := store.Object(raw)
	if len(p) == 0 {
		return nil
	}
	out := store.Row{}
	for _, k := range []string{"initialDelaySeconds", "periodSeconds", "timeoutSeconds", "successThreshold", "failureThreshold"} {
		if p[k] != nil {
			out[k] = p[k]
		}
	}
	if httpGet := store.Object(p["httpGet"]); len(httpGet) > 0 {
		out["type"] = "httpGet"
		out["scheme"] = httpGet["scheme"]
		out["path"] = httpGet["path"]
		out["port"] = httpGet["port"]
	} else if tcp := store.Object(p["tcpSocket"]); len(tcp) > 0 {
		out["type"] = "tcpSocket"
		out["port"] = tcp["port"]
	} else if execProbe := store.Object(p["exec"]); len(execProbe) > 0 {
		out["type"] = "exec"
		out["command_args_count"] = len(store.Array(execProbe["command"]))
	}
	return out
}

func summarizeContainers(raw any) []store.Row {
	out := []store.Row{}
	for _, item := range store.Array(raw) {
		c := store.Object(item)
		image := store.String(c["image"])
		host, org, repo, tag := parseContainerImage(image)
		envList := []store.Row{}
		for _, rawEnv := range store.Array(c["env"]) {
			e := store.Object(rawEnv)
			name := store.String(e["name"])
			entry := store.Row{"name": name}
			if vf := store.Object(e["valueFrom"]); len(vf) > 0 {
				entry["value_from"] = vf
			} else if _, hasVal := e["value"]; hasVal {
				val := store.String(e["value"])
				if isSensitiveConfigKey(name) && val != "" && !strings.HasPrefix(val, "${") {
					entry["value"] = "〈敏感值已隐藏〉"
					entry["redacted"] = true
				} else {
					entry["value"] = maskURLCredentials(strings.ToValidUTF8(val, ""))
				}
			}
			envList = append(envList, entry)
		}
		envFromList := []store.Row{}
		for _, rawRef := range store.Array(c["envFrom"]) {
			r := store.Object(rawRef)
			if cm := store.Object(r["configMapRef"]); len(cm) > 0 {
				envFromList = append(envFromList, store.Row{"kind": "ConfigMap", "name": cm["name"], "optional": cm["optional"]})
			}
			if sec := store.Object(r["secretRef"]); len(sec) > 0 {
				envFromList = append(envFromList, store.Row{"kind": "Secret", "name": sec["name"], "optional": sec["optional"]})
			}
		}
		mounts := []store.Row{}
		for _, rawMount := range store.Array(c["volumeMounts"]) {
			vm := store.Object(rawMount)
			mounts = append(mounts, store.Row{
				"name":        vm["name"],
				"mountPath":   vm["mountPath"],
				"subPath":     vm["subPath"],
				"subPathExpr": vm["subPathExpr"],
				"readOnly":    vm["readOnly"],
			})
		}
		row := store.Row{
			"name":            c["name"],
			"image":           image,
			"registry_host":   host,
			"organization":    org,
			"repository":      repo,
			"tag":             tag,
			"imagePullPolicy": c["imagePullPolicy"],
			"ports":           store.Array(c["ports"]),
			"resources":       store.Object(c["resources"]),
			"env":             envList,
			"envFrom":         envFromList,
			"volumeMounts":    mounts,
			"securityContext": store.Object(c["securityContext"]),
		}
		if lp := summarizeProbe(c["livenessProbe"]); lp != nil {
			row["livenessProbe"] = lp
		}
		if rp := summarizeProbe(c["readinessProbe"]); rp != nil {
			row["readinessProbe"] = rp
		}
		if sp := summarizeProbe(c["startupProbe"]); sp != nil {
			row["startupProbe"] = sp
		}
		out = append(out, row)
	}
	return out
}

func summarizeVolumes(raw any) []store.Row {
	out := []store.Row{}
	for _, item := range store.Array(raw) {
		v := store.Object(item)
		row := store.Row{"name": v["name"]}
		switch {
		case v["configMap"] != nil:
			cm := store.Object(v["configMap"])
			row["type"] = "ConfigMap"
			row["source"] = cm["name"]
			row["items"] = store.Array(cm["items"])
		case v["secret"] != nil:
			sec := store.Object(v["secret"])
			row["type"] = "Secret"
			row["source"] = sec["secretName"]
			row["items"] = store.Array(sec["items"])
		case v["hostPath"] != nil:
			hp := store.Object(v["hostPath"])
			row["type"] = "hostPath"
			row["source"] = hp["path"]
		case v["persistentVolumeClaim"] != nil:
			pvc := store.Object(v["persistentVolumeClaim"])
			row["type"] = "PVC"
			row["source"] = pvc["claimName"]
		case v["emptyDir"] != nil:
			row["type"] = "emptyDir"
		case v["projected"] != nil:
			row["type"] = "projected"
			row["sources"] = store.Array(store.Object(v["projected"])["sources"])
		default:
			row["type"] = "other"
		}
		out = append(out, row)
	}
	return out
}

func summarizeConfigMap(cm store.Row, includeData bool, maxValueBytes int) store.Row {
	meta := store.Object(cm["metadata"])
	dataObj := store.Object(cm["data"])
	binObj := store.Object(cm["binaryData"])
	keys := make([]string, 0, len(dataObj)+len(binObj))
	for k := range dataObj {
		keys = append(keys, k)
	}
	for k := range binObj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := store.Row{
		"name":      meta["name"],
		"namespace": meta["namespace"],
		"labels":    store.Object(meta["labels"]),
		"keys":      keys,
		"key_count": len(keys),
	}
	if includeData {
		sanitized := store.Row{}
		for _, k := range keys {
			if _, isBin := binObj[k]; isBin {
				sanitized[k] = "〈二进制内容已省略〉"
				continue
			}
			sanitized[k] = sanitizePropertiesOrText(k, store.String(dataObj[k]), maxValueBytes)
		}
		out["data"] = sanitized
	}
	return out
}

// summarizeSecret 严格仅返回 Secret 元数据与键名列表，永不返回 .data / .stringData 明文或密文。
func summarizeSecret(sec store.Row) store.Row {
	meta := store.Object(sec["metadata"])
	keys := []string{}
	seen := map[string]bool{}
	for _, field := range []string{"data", "stringData"} {
		for k := range store.Object(sec[field]) {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	return store.Row{
		"name":      meta["name"],
		"namespace": meta["namespace"],
		"type":      sec["type"],
		"labels":    store.Object(meta["labels"]),
		"keys":      keys,
		"key_count": len(keys),
	}
}

func summarizeService(o store.Row) store.Row {
	meta := store.Object(o["metadata"])
	spec := store.Object(o["spec"])
	return store.Row{
		"name":      meta["name"],
		"namespace": meta["namespace"],
		"type":      spec["type"],
		"clusterIP": spec["clusterIP"],
		"ports":     store.Array(spec["ports"]),
		"selector":  store.Object(spec["selector"]),
		"labels":    store.Object(meta["labels"]),
	}
}

func summarizeIngress(o store.Row) store.Row {
	meta := store.Object(o["metadata"])
	spec := store.Object(o["spec"])
	ann := store.Object(meta["annotations"])
	className := store.String(spec["ingressClassName"])
	if className == "" {
		className = store.String(ann["kubernetes.io/ingress.class"])
	}
	return store.Row{
		"name":             meta["name"],
		"namespace":        meta["namespace"],
		"ingressClassName": className,
		"elb":              extractELBAnnotations(ann),
		"rules":            store.Array(spec["rules"]),
		"tls":              store.Array(spec["tls"]),
		"labels":           store.Object(meta["labels"]),
	}
}

func summarizeHPA(o store.Row) store.Row {
	meta := store.Object(o["metadata"])
	spec := store.Object(o["spec"])
	status := store.Object(o["status"])
	return store.Row{
		"name":            meta["name"],
		"namespace":       meta["namespace"],
		"scaleTargetRef":  store.Object(spec["scaleTargetRef"]),
		"minReplicas":     spec["minReplicas"],
		"maxReplicas":     spec["maxReplicas"],
		"metrics":         store.Array(spec["metrics"]),
		"currentReplicas": status["currentReplicas"],
		"desiredReplicas": status["desiredReplicas"],
	}
}

func (s *Server) resolveServiceWorkloadTarget(ctx context.Context, svc, ns store.Row) (kind, name, container string, err error) {
	spec := store.Object(svc["spec"])
	kind = delivery.WorkloadKind(spec)
	if spec["mode"] == "image_only" {
		target := store.Object(spec["target"])
		return kind, store.String(target["name"]), store.String(target["container"]), nil
	}
	name = store.String(svc["name"]) + "-app"
	p, e := s.DB.One(ctx, "SELECT profile FROM environment_profiles WHERE namespace_id=$1", ns["id"])
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return "", "", "", e
	}
	names := delivery.ObjectNames(delivery.RenderInput{
		Name:      store.String(svc["name"]),
		Namespace: store.String(ns["name"]),
		Spec:      spec,
		Profile:   delivery.Merge(delivery.Defaults.Profile, store.Object(p["profile"])),
	})
	name = store.String(names["deployment"])
	container = store.String(names["container"])
	var rows []store.Row
	if activeID := store.Int(svc["active_deployment_id"]); activeID > 0 {
		rows, e = s.DB.Query(ctx, "SELECT objects FROM deployment_manifests WHERE deployment_id=$1 LIMIT 1", activeID)
	}
	if e == nil && len(rows) == 0 {
		rows, e = s.DB.Query(ctx, "SELECT m.objects FROM deployment_manifests m JOIN deployments d ON d.id=m.deployment_id WHERE d.service_id=$1 AND d.status='success' ORDER BY d.id DESC LIMIT 1", svc["id"])
	}
	if e == nil && len(rows) > 0 {
		for _, v := range store.Array(rows[0]["objects"]) {
			o := store.Object(v)
			if delivery.IsWorkload(o["kind"]) {
				kind = store.String(o["kind"])
				name = store.String(store.Object(o["metadata"])["name"])
				break
			}
		}
	}
	return kind, name, container, nil
}

func (s *Server) serviceLiveConfigRoutes() {
	s.Handle("GET", "/api/services/{id}/live-config", "authenticated", false, false, func(q *Request) (any, error) {
		ctx := q.Context()
		svc, err := s.service(ctx, q.ID())
		if err != nil {
			return nil, err
		}
		if !s.serviceAllowed(q, svc, "view") || !q.User.In("namespace", store.Int(svc["namespace_id"]), "namespace.view") {
			return nil, missing()
		}
		// ConfigMap 正文可能夹带口令，仅向具备敏感配置查看权限的用户展示（问题清单 P1-3）。
		canViewConfigData := q.User.In("namespace", store.Int(svc["namespace_id"]), "secret.view") || q.User.In("project", store.Int(svc["project_id"]), "secret.view")
		ns, err := s.get(ctx, "namespaces", store.Int(svc["namespace_id"]))
		if err != nil {
			return nil, err
		}
		k, err := s.kubeForNamespace(ctx, ns)
		if err != nil {
			return nil, runtimeReadError("集群连接", err)
		}
		kind, name, targetContainerName, err := s.resolveServiceWorkloadTarget(ctx, svc, ns)
		if err != nil {
			return nil, err
		}
		path, err := delivery.ObjectPath(store.Row{"kind": kind, "metadata": store.Row{"namespace": ns["name"], "name": name}})
		if err != nil {
			return nil, err
		}
		work, err := k.Do(ctx, "GET", path, nil)
		if err != nil {
			var upstream *delivery.KubeError
			if errors.As(err, &upstream) && upstream.Status == 404 {
				return nil, fail(404, "RUNTIME_NOT_FOUND", fmt.Sprintf("命名空间 %s 中未找到 %s/%s", ns["name"], kind, name))
			}
			return nil, runtimeReadError("工作负载", err)
		}
		meta := store.Object(work["metadata"])
		workSpec := store.Object(work["spec"])
		workStatus := store.Object(work["status"])
		pod := podSpec(work)
		podLabels := store.Object(store.Object(store.Object(workSpec["template"])["metadata"])["labels"])

		refs := podReferences(pod)
		pullSecrets := []string{}
		for _, raw := range store.Array(pod["imagePullSecrets"]) {
			if n := store.String(store.Object(raw)["name"]); n != "" {
				pullSecrets = append(pullSecrets, n)
				refs["Secret/"+n] = true
			}
		}

		nsEsc := url.PathEscape(store.String(ns["name"]))
		var (
			mu         sync.Mutex
			warnings   []string
			configMaps []store.Row
			secrets    []store.Row
			services   []store.Row
			ingresses  []store.Row
			hpas       []store.Row
		)
		addWarn := func(msg string) {
			mu.Lock()
			warnings = append(warnings, msg)
			mu.Unlock()
		}

		var wg sync.WaitGroup
		for ref := range refs {
			parts := strings.SplitN(ref, "/", 2)
			if len(parts) != 2 {
				continue
			}
			refKind, refName := parts[0], parts[1]
			wg.Go(func() {
				objPath, pathErr := delivery.ObjectPath(store.Row{"kind": refKind, "metadata": store.Row{"namespace": ns["name"], "name": refName}})
				if pathErr != nil {
					return
				}
				liveObj, fetchErr := k.Do(ctx, "GET", objPath, nil)
				if fetchErr != nil {
					addWarn(fmt.Sprintf("无法读取引用的 %s/%s：%s", refKind, refName, runtimeReadError(refKind, fetchErr).Error()))
					return
				}
				mu.Lock()
				defer mu.Unlock()
				if refKind == "ConfigMap" {
					configMaps = append(configMaps, summarizeConfigMap(liveObj, canViewConfigData, 32*1024))
				} else if refKind == "Secret" {
					secrets = append(secrets, summarizeSecret(liveObj))
				}
			})
		}

		var allServices, allIngresses, allHPAs []any
		wg.Go(func() {
			r, e := k.Do(ctx, "GET", "/api/v1/namespaces/"+nsEsc+"/services", nil)
			if e != nil {
				addWarn("无法读取 Service 列表：" + runtimeReadError("Service", e).Error())
				return
			}
			allServices = store.Array(r["items"])
		})
		wg.Go(func() {
			r, e := k.Do(ctx, "GET", "/apis/networking.k8s.io/v1/namespaces/"+nsEsc+"/ingresses", nil)
			if e != nil {
				addWarn("无法读取 Ingress 列表：" + runtimeReadError("Ingress", e).Error())
				return
			}
			allIngresses = store.Array(r["items"])
		})
		wg.Go(func() {
			r, e := k.Do(ctx, "GET", "/apis/autoscaling/v2/namespaces/"+nsEsc+"/horizontalpodautoscalers", nil)
			if e != nil {
				// 部分集群权限或版本未开放 autoscaling/v2，降级为提示
				return
			}
			allHPAs = store.Array(r["items"])
		})
		wg.Wait()

		svcNames := map[string]bool{}
		for _, raw := range allServices {
			o := store.Object(raw)
			if selectorMatches(store.Object(store.Object(o["spec"])["selector"]), podLabels) {
				services = append(services, summarizeService(o))
				svcNames[store.String(store.Object(o["metadata"])["name"])] = true
			}
		}
		for _, raw := range allIngresses {
			o := store.Object(raw)
			if ingressReferencesServices(o, svcNames) {
				ingresses = append(ingresses, summarizeIngress(o))
			}
		}
		for _, raw := range allHPAs {
			o := store.Object(raw)
			target := store.Object(store.Object(o["spec"])["scaleTargetRef"])
			if target["kind"] == kind && target["name"] == name {
				hpas = append(hpas, summarizeHPA(o))
			}
		}

		sort.Slice(configMaps, func(i, j int) bool { return store.String(configMaps[i]["name"]) < store.String(configMaps[j]["name"]) })
		sort.Slice(secrets, func(i, j int) bool { return store.String(secrets[i]["name"]) < store.String(secrets[j]["name"]) })
		sort.Slice(services, func(i, j int) bool { return store.String(services[i]["name"]) < store.String(services[j]["name"]) })
		sort.Slice(ingresses, func(i, j int) bool { return store.String(ingresses[i]["name"]) < store.String(ingresses[j]["name"]) })
		sort.Slice(hpas, func(i, j int) bool { return store.String(hpas[i]["name"]) < store.String(hpas[j]["name"]) })
		if configMaps == nil {
			configMaps = []store.Row{}
		}
		if secrets == nil {
			secrets = []store.Row{}
		}
		if services == nil {
			services = []store.Row{}
		}
		if ingresses == nil {
			ingresses = []store.Row{}
		}
		if hpas == nil {
			hpas = []store.Row{}
		}
		if warnings == nil {
			warnings = []string{}
		}

		return store.Row{
			"service_id":       svc["id"],
			"service_name":     svc["name"],
			"mode":             store.Object(svc["spec"])["mode"],
			"namespace":        ns["name"],
			"cluster_name":     svc["cluster_name"],
			"target_container": targetContainerName,
			"workload": store.Row{
				"kind":                      kind,
				"name":                      meta["name"],
				"uid":                       meta["uid"],
				"replicas":                  workSpec["replicas"],
				"readyReplicas":             workStatus["readyReplicas"],
				"availableReplicas":         workStatus["availableReplicas"],
				"strategy":                  store.Object(workSpec["strategy"]),
				"labels":                    store.Object(meta["labels"]),
				"annotations":               safeAnnotations(meta["annotations"]),
				"podLabels":                 podLabels,
				"serviceAccountName":        pod["serviceAccountName"],
				"automountServiceAccount":   pod["automountServiceAccountToken"],
				"imagePullSecrets":          pullSecrets,
				"securityContext":           store.Object(pod["securityContext"]),
				"nodeSelector":              store.Object(pod["nodeSelector"]),
				"affinity":                  store.Object(pod["affinity"]),
				"topologySpreadConstraints": store.Array(pod["topologySpreadConstraints"]),
			},
			"containers":            summarizeContainers(pod["containers"]),
			"init_containers":       summarizeContainers(pod["initContainers"]),
			"volumes":               summarizeVolumes(pod["volumes"]),
			"config_maps":           configMaps,
			"configmap_data_hidden": !canViewConfigData,
			"secrets":               secrets,
			"services":              services,
			"ingresses":             ingresses,
			"hpas":                  hpas,
			"warnings":              warnings,
		}, nil
	})
	s.Handle("GET", "/api/services/{id}/live-drift", "authenticated", false, false, s.serviceLiveDrift)
}

func (s *Server) serviceLiveDrift(q *Request) (any, error) {
	ctx, cancel := context.WithTimeout(q.Context(), 30*time.Second)
	defer cancel()
	svc, err := s.service(ctx, q.ID())
	if err != nil {
		return nil, err
	}
	if !s.serviceAllowed(q, svc, "view") {
		return nil, missing()
	}
	spec := store.Object(svc["spec"])
	if spec["mode"] == "image_only" {
		return store.Row{"service_id": svc["id"], "mode": "image_only", "in_sync": true, "drifted_count": 0, "diffs": []any{}, "warnings": []string{"仅镜像纳管服务不维护平台渲染清单，请先接管为托管模式"}}, nil
	}
	ns, err := s.get(ctx, "namespaces", store.Int(svc["namespace_id"]))
	if err != nil {
		return nil, err
	}
	image := store.String(svc["latest_image"])
	if image == "" {
		image = "swr.example/drift/check:current"
	}
	desiredObjects, _, err := s.render(ctx, svc, image, 0)
	if err != nil {
		return nil, err
	}
	k, err := s.kubeForNamespace(ctx, ns)
	if err != nil {
		return nil, runtimeReadError("集群连接", err)
	}
	diffs := []store.Row{}
	warnings := []string{}
	addDiff := func(objKey, field string, desiredVal, liveVal any, severity string) {
		diffs = append(diffs, store.Row{
			"object":   objKey,
			"field":    field,
			"desired":  desiredVal,
			"live":     liveVal,
			"severity": severity,
		})
	}
	for _, desired := range desiredObjects {
		key := objectKey(desired)
		objPath, pathErr := delivery.ObjectPath(desired)
		if pathErr != nil {
			continue
		}
		live, fetchErr := k.Do(ctx, "GET", objPath, nil)
		if fetchErr != nil {
			var ke *delivery.KubeError
			if errors.As(fetchErr, &ke) && ke.Status == 404 {
				addDiff(key, "existence", "present", "missing", "high")
			} else {
				warnings = append(warnings, fmt.Sprintf("读取线上对象 %s 失败：%s", key, fetchErr.Error()))
			}
			continue
		}
		switch store.String(desired["kind"]) {
		case "Deployment", "DaemonSet", "StatefulSet":
			dSpec, lSpec := store.Object(desired["spec"]), store.Object(live["spec"])
			if desired["kind"] != "DaemonSet" && dSpec["replicas"] != nil && store.Int(dSpec["replicas"]) != store.Int(lSpec["replicas"]) {
				addDiff(key, "spec.replicas", store.Int(dSpec["replicas"]), store.Int(lSpec["replicas"]), "medium")
			}
			dContainers := store.Array(podSpec(desired)["containers"])
			if len(dContainers) > 0 {
				dc := store.Object(dContainers[0])
				cname := store.String(dc["name"])
				lc := targetContainer(live, cname)
				if lc == nil {
					addDiff(key, "containers."+cname, "present", "missing", "high")
				} else {
					if svc["latest_image"] != nil && store.String(dc["image"]) != store.String(lc["image"]) {
						addDiff(key, "container.image", dc["image"], lc["image"], "high")
					}
					if resourcesDrifted(store.Object(dc["resources"]), store.Object(lc["resources"])) {
						addDiff(key, "container.resources", dc["resources"], lc["resources"], "medium")
					}
					for _, pk := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
						if (dc[pk] == nil) != (lc[pk] == nil) {
							addDiff(key, "container."+pk, dc[pk] != nil, lc[pk] != nil, "medium")
						}
					}
				}
			}
		case "Service":
			dSpec, lSpec := store.Object(desired["spec"]), store.Object(live["spec"])
			if store.String(dSpec["type"]) != store.String(lSpec["type"]) {
				addDiff(key, "spec.type", dSpec["type"], lSpec["type"], "high")
			}
		case "ConfigMap":
			dData, lData := store.Object(desired["data"]), store.Object(live["data"])
			for kName, dv := range dData {
				lv, ok := lData[kName]
				if !ok {
					addDiff(key, "data."+kName, "present", "missing", "medium")
				} else if store.String(dv) != store.String(lv) {
					addDiff(key, "data."+kName, "updated", "drifted", "medium")
				}
			}
			for kName := range lData {
				if _, ok := dData[kName]; !ok {
					addDiff(key, "data."+kName, "absent", "extra_on_cluster", "low")
				}
			}
		case "Secret":
			dEntries := store.Object(desired["x-swr-secret-entries"])
			if len(dEntries) == 0 {
				dEntries = store.Object(desired["data"])
			}
			lData := store.Object(live["data"])
			for kName := range dEntries {
				if _, ok := lData[kName]; !ok {
					addDiff(key, "data."+kName, "present", "missing", "high")
				}
			}
		case "HorizontalPodAutoscaler":
			dSpec, lSpec := store.Object(desired["spec"]), store.Object(live["spec"])
			if store.Int(dSpec["minReplicas"]) != store.Int(lSpec["minReplicas"]) || store.Int(dSpec["maxReplicas"]) != store.Int(lSpec["maxReplicas"]) {
				addDiff(key, "spec.replicas_range", fmt.Sprintf("%d..%d", store.Int(dSpec["minReplicas"]), store.Int(dSpec["maxReplicas"])), fmt.Sprintf("%d..%d", store.Int(lSpec["minReplicas"]), store.Int(lSpec["maxReplicas"])), "medium")
			}
		}
	}
	return store.Row{
		"service_id":      svc["id"],
		"service_name":    svc["name"],
		"namespace":       ns["name"],
		"in_sync":         len(diffs) == 0 && len(warnings) == 0,
		"drifted_count":   len(diffs),
		"checked_objects": len(desiredObjects),
		"diffs":           diffs,
		"warnings":        warnings,
	}, nil
}

// resourcesDrifted compares only the quantities the platform declares. The API server rewrites
// quantities (0.5 -> 500m) and copies limits into missing requests, so neither counts as drift.
func resourcesDrifted(desired, live store.Row) bool {
	for _, group := range []string{"limits", "requests"} {
		want, got := store.Object(desired[group]), store.Object(live[group])
		for name, raw := range want {
			w, okW := parseKubeQuantityValue(store.String(raw))
			g, okG := parseKubeQuantityValue(store.String(got[name]))
			if !okW || !okG {
				if store.String(raw) != store.String(got[name]) {
					return true
				}
				continue
			}
			if diff := w - g; diff > 1e-9*max(1, w) || diff < -1e-9*max(1, w) {
				return true
			}
		}
	}
	return false
}
