package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var imageSHA256 = regexp.MustCompile("^sha256:[a-f0-9]{64}$")

func imageReference(server, image string) (string, string, error) {
	host, rest, ok := strings.Cut(strings.TrimSpace(image), "/")
	if !ok || !strings.EqualFold(host, registryHost(server)) {
		return "", "", invalid("镜像不属于已配置的仓库")
	}
	repo, digest, pinned := strings.Cut(rest, "@")
	ref := "latest"
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		ref, repo = repo[i+1:], repo[:i]
	}
	if !buildengine.ValidRepository(repo) || !buildengine.ValidTag(ref) {
		return "", "", invalid("镜像路径或版本格式无效")
	}
	if pinned {
		if !imageSHA256.MatchString(digest) {
			return "", "", invalid("镜像摘要格式错误")
		}
		ref = digest
	}
	return repo, ref, nil
}

// CRI runtimes may report the manifest list, platform manifest, or image configuration.
func (s *Server) verifyTakeoverImage(ctx context.Context, image, running string, cfg liveSettings, app store.Row) (string, error) {
	repo, ref, err := imageReference(cfg.Registry.Server, image)
	if expected := appRepo(store.Object(app["data"]), cfg.Registry.Organization); err != nil || repo != expected {
		return "", invalid("线上镜像 " + image + " 与应用在该环境级别的镜像位置 " + expected + " 不一致，请在应用中配置分环境组织或仓库路径")
	}
	r := s.registryClient(cfg)
	path := "/v2/" + repo + "/manifests/"
	manifest, headers, err := r.Fetch(ctx, path+url.PathEscape(ref))
	if err != nil {
		return "", buildReadError("接管镜像清单", err, fail(502, "REGISTRY_UNAVAILABLE", "线上镜像清单无法验证"))
	}
	if manifest == nil {
		return "", fail(502, "REGISTRY_UNAVAILABLE", "线上镜像清单无法验证")
	}
	root := headers.Get("Docker-Content-Digest")
	if !imageSHA256.MatchString(root) || (imageSHA256.MatchString(ref) && ref != root) {
		return "", conflict("线上镜像清单摘要无效")
	}
	if root == running || store.Object(manifest["config"])["digest"] == running {
		return root, nil
	}
	var walk func(entries []any, depth int) (bool, error)
	walk = func(entries []any, depth int) (bool, error) {
		if depth > 4 {
			return false, nil
		}
		for _, raw := range entries {
			entry := store.Object(raw)
			platform := store.Object(entry["platform"])
			digest := store.String(entry["digest"])
			if !imageSHA256.MatchString(digest) || platform["os"] == "unknown" || platform["architecture"] == "unknown" {
				continue
			}
			if digest == running {
				return true, nil
			}
			child, headers, err := r.Fetch(ctx, path+url.PathEscape(digest))
			if err != nil {
				return false, buildReadError("接管镜像平台清单", err, fail(502, "REGISTRY_UNAVAILABLE", "线上镜像平台清单无法验证"))
			}
			if child == nil {
				// 允许部分镜像仓库仅同步了部分架构清单。
				continue
			}
			if headers.Get("Docker-Content-Digest") != digest {
				return false, conflict("线上镜像平台清单摘要不符")
			}
			if store.Object(child["config"])["digest"] == running {
				return true, nil
			}
			if nested := store.Array(child["manifests"]); len(nested) > 0 {
				if matched, err := walk(nested, depth+1); err != nil || matched {
					return matched, err
				}
			}
		}
		return false, nil
	}
	if matched, err := walk(store.Array(manifest["manifests"]), 1); err != nil {
		return "", err
	} else if matched {
		return root, nil
	}
	return "", conflict("仓库版本与线上容器运行摘要不一致")
}

func objectKey(o store.Row) string {
	return store.String(o["kind"]) + "/" + store.String(store.Object(o["metadata"])["name"])
}

func takeoverObjects(original []any, serviceID any) ([]store.Row, []any) {
	out := make([]store.Row, 0, len(original))
	changes := make([]any, 0, len(original))
	for _, raw := range original {
		obj := store.Clone(store.Object(raw))
		obj["x-swr-native-object"] = true
		meta := store.Object(obj["metadata"])
		labels := store.Object(meta["labels"])
		diff := []any{}
		for _, item := range [][2]string{{"app.kubernetes.io/managed-by", "swr-builder"}, {"swr-builder/service", fmt.Sprint(serviceID)}} {
			key, to := item[0], item[1]
			if labels[key] != to {
				diff = append(diff, store.Row{"path": "metadata.labels." + key, "to": to})
			}
			labels[key] = to
		}
		meta["labels"] = labels
		out = append(out, obj)
		changes = append(changes, diff)
	}
	return out, changes
}
func nativeDocument(o store.Row) store.Row {
	n := store.Clone(o)
	delete(n, "status")
	meta := store.Object(n["metadata"])
	for _, key := range []string{"uid", "resourceVersion", "managedFields", "creationTimestamp", "generation", "selfLink"} {
		delete(meta, key)
	}
	annotations := store.Object(meta["annotations"])
	delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
	if len(annotations) == 0 {
		delete(meta, "annotations")
	}
	return n
}
func selectorMatches(selector, labels store.Row) bool {
	if len(selector) == 0 {
		return false
	}
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}
func podReferences(pod store.Row) map[string]bool {
	refs := map[string]bool{}
	add := func(kind string, v any, key string) {
		name := store.String(store.Object(v)[key])
		if name != "" {
			refs[kind+"/"+name] = true
		}
	}
	for _, group := range []string{"initContainers", "containers"} {
		for _, raw := range store.Array(pod[group]) {
			c := store.Object(raw)
			for _, raw := range store.Array(c["envFrom"]) {
				r := store.Object(raw)
				add("ConfigMap", r["configMapRef"], "name")
				add("Secret", r["secretRef"], "name")
			}
			for _, raw := range store.Array(c["env"]) {
				r := store.Object(store.Object(raw)["valueFrom"])
				add("ConfigMap", r["configMapKeyRef"], "name")
				add("Secret", r["secretKeyRef"], "name")
			}
		}
	}
	for _, raw := range store.Array(pod["volumes"]) {
		v := store.Object(raw)
		add("ConfigMap", v["configMap"], "name")
		add("Secret", v["secret"], "secretName")
		for _, raw := range store.Array(store.Object(v["projected"])["sources"]) {
			r := store.Object(raw)
			add("ConfigMap", r["configMap"], "name")
			add("Secret", r["secret"], "name")
		}
	}
	return refs
}

// optionalPodReferences returns the ConfigMaps and Secrets a Pod references only with optional: true; Kubernetes
// runs the Pod even when such an object does not exist.
func optionalPodReferences(pod store.Row) map[string]bool {
	optional, required := map[string]bool{}, map[string]bool{}
	note := func(kind string, v any, key string) {
		ref := store.Object(v)
		name := store.String(ref[key])
		if name == "" {
			return
		}
		if store.Bool(ref["optional"]) {
			optional[kind+"/"+name] = true
		} else {
			required[kind+"/"+name] = true
		}
	}
	for _, group := range []string{"initContainers", "containers"} {
		for _, raw := range store.Array(pod[group]) {
			c := store.Object(raw)
			for _, raw := range store.Array(c["envFrom"]) {
				r := store.Object(raw)
				note("ConfigMap", r["configMapRef"], "name")
				note("Secret", r["secretRef"], "name")
			}
			for _, raw := range store.Array(c["env"]) {
				r := store.Object(store.Object(raw)["valueFrom"])
				note("ConfigMap", r["configMapKeyRef"], "name")
				note("Secret", r["secretKeyRef"], "name")
			}
		}
	}
	for _, raw := range store.Array(pod["volumes"]) {
		v := store.Object(raw)
		note("ConfigMap", v["configMap"], "name")
		note("Secret", v["secret"], "secretName")
		for _, raw := range store.Array(store.Object(v["projected"])["sources"]) {
			r := store.Object(raw)
			note("ConfigMap", r["configMap"], "name")
			note("Secret", r["secret"], "name")
		}
	}
	for key := range required {
		delete(optional, key)
	}
	return optional
}

// Site secrets are mounted by every workload of a site and are not owned by one unit: the CNNC clusters share
// certificate-secret (root certificates) and paas.elb (CCE ELB credentials). The reference platform also names per-DU secrets
// <du>-configcenter, <du>-key, <du>-env-secret and <du>-certs-secret; those count only when the prefix is this
// workload's own name, so business secrets such as api-key or tls-key stay with the unit.
var siteSecretNames = map[string]bool{"certificate-secret": true, "paas.elb": true}
var unitSecretSuffixes = []string{"-configcenter", "-key", "-env-secret", "-certs-secret"}

func siteSecretReference(key string, units ...string) bool {
	name, ok := strings.CutPrefix(key, "Secret/")
	if !ok {
		return false
	}
	if siteSecretNames[name] {
		return true
	}
	for _, suffix := range unitSecretSuffixes {
		if du, found := strings.CutSuffix(name, suffix); found && du != "" && slices.Contains(units, du) {
			return true
		}
	}
	return false
}

// unitPrefixNames are the names the reference platform may use as a workload's DU prefix: the workload name, without the CNNC "-app"
// suffix, and the service's DU identity.
func unitPrefixNames(work, svc store.Row) []string {
	name := store.String(store.Object(work["metadata"])["name"])
	names := []string{name, strings.TrimSuffix(name, "-app")}
	if svc != nil {
		names = append(names, store.String(svc["name"]), store.String(svc["origin_du"]), store.String(svc["real_du_name"]))
	}
	return slices.DeleteFunc(names, func(n string) bool { return n == "" })
}

func sharedConfigReference(key string, units ...string) bool {
	return key == "ConfigMap/production-deploy-config" || siteSecretReference(key, units...)
}

func (s *Server) takeoverInventory(ctx context.Context, k *delivery.KubeClient, ns string, work store.Row, includePriorManaged ...bool) ([]store.Row, error) {
	objects, _, err := s.takeoverInventoryWithShared(ctx, k, ns, work, includePriorManaged...)
	return objects, err
}

func (s *Server) takeoverInventoryWithShared(ctx context.Context, k *delivery.KubeClient, ns string, work store.Row, includePriorManaged ...bool) ([]store.Row, []store.Row, error) {
	list := func(group, plural, kind string) ([]store.Row, error) {
		r, e := k.Do(ctx, "GET", group+"/namespaces/"+ns+"/"+plural, nil)
		if e != nil {
			return nil, e
		}
		out := rowsFromArray(store.Array(r["items"]))
		for _, o := range out {
			o["kind"] = kind
			o["apiVersion"] = strings.TrimPrefix(strings.TrimPrefix(group, "/apis/"), "/api/")
		}
		return out, nil
	}
	objects := []store.Row{work}
	sharedRefs := []store.Row{}
	seenShared := map[string]bool{}
	addShared := func(objKey, purpose, action string) {
		if seenShared[objKey] {
			return
		}
		seenShared[objKey] = true
		sharedRefs = append(sharedRefs, store.Row{
			"object":  objKey,
			"kind":    "external_shared_ref",
			"purpose": purpose,
			"action":  action,
		})
	}
	priorManaged := len(includePriorManaged) > 0 && includePriorManaged[0]
	refs := podReferences(podSpec(work))
	units := unitPrefixNames(work, nil)
	if !priorManaged {
		for key := range refs {
			if siteSecretReference(key, units...) {
				delete(refs, key)
			} else if key == "ConfigMap/production-deploy-config" {
				delete(refs, key)
				addShared(key, "环境共享配置包（production-deploy-config）", "作为外部共享引用沿用，不纳入单一服务独占接管")
			}
		}
	}
	labels := store.Object(store.Object(store.Object(store.Object(work["spec"])["template"])["metadata"])["labels"])
	svcNames := map[string]bool{}
	services, err := list("/api/v1", "services", "Service")
	if err != nil {
		return nil, nil, err
	}
	for _, o := range services {
		if selectorMatches(store.Object(store.Object(o["spec"])["selector"]), labels) {
			objects = append(objects, o)
			svcNames[store.String(store.Object(o["metadata"])["name"])] = true
		}
	}
	ing, err := list("/apis/networking.k8s.io/v1", "ingresses", "Ingress")
	if err != nil {
		return nil, nil, err
	}
	for _, o := range ing {
		matched := 0
		targets := ingressTargets(o)
		for _, n := range targets {
			if svcNames[n] {
				matched++
			}
		}
		if matched > 0 && matched != len(targets) {
			// REC-14: 多服务共享 Ingress 归类为 external_shared_ref，避免阻断单服务纳管。
			addShared(objectKey(o), "多服务共享 Ingress 入口", "保留共享入口不纳入单一服务独占接管")
			continue
		}
		if matched > 0 {
			objects = append(objects, o)
		}
	}
	hpas, err := list("/apis/autoscaling/v2", "horizontalpodautoscalers", "HorizontalPodAutoscaler")
	if err != nil {
		return nil, nil, err
	}
	for _, o := range hpas {
		t := store.Object(store.Object(o["spec"])["scaleTargetRef"])
		if t["kind"] == work["kind"] && t["name"] == store.Object(work["metadata"])["name"] {
			objects = append(objects, o)
		}
	}
	for _, pair := range [][2]string{{"deployments", "Deployment"}, {"daemonsets", "DaemonSet"}, {"statefulsets", "StatefulSet"}} {
		others, e := list("/apis/apps/v1", pair[0], pair[1])
		if e != nil {
			return nil, nil, e
		}
		for _, o := range others {
			if objectKey(o) == objectKey(work) {
				continue
			}
			for name := range podReferences(podSpec(o)) {
				if refs[name] {
					// REC-14: 跨工作负载共享 ConfigMap/Secret 归类为 external_shared_ref 而非硬拒绝。
					delete(refs, name)
					addShared(name, "跨工作负载共享配置", "作为外部共享引用沿用，不纳入单一服务独占接管")
				}
			}
			otherLabels := store.Object(store.Object(store.Object(store.Object(o["spec"])["template"])["metadata"])["labels"])
			for _, svc := range objects {
				if svc["kind"] == "Service" && selectorMatches(store.Object(store.Object(svc["spec"])["selector"]), otherLabels) {
					return nil, nil, conflict("Service 选择器同时匹配其他工作负载")
				}
			}
		}
	}
	optional := optionalPodReferences(podSpec(work))
	for name := range refs {
		parts := strings.SplitN(name, "/", 2)
		obj := store.Row{"kind": parts[0], "metadata": store.Row{"namespace": ns, "name": parts[1]}}
		path, e := delivery.ObjectPath(obj)
		if e != nil {
			return nil, nil, e
		}
		live, e := k.Do(ctx, "GET", path, nil)
		var missing *delivery.KubeError
		if errors.As(e, &missing) && missing.Status == http.StatusNotFound {
			if optional[name] {
				addShared(name, "可选引用（optional），当前不存在", "不纳入接管；对象出现后请重新分析接管")
				continue
			}
			return nil, nil, conflict("工作负载引用的 " + name + " 不存在，请先修复工作负载的配置引用")
		}
		if e != nil {
			return nil, nil, e
		}
		objects = append(objects, live)
	}
	sort.Slice(objects, func(i, j int) bool { return objectKey(objects[i]) < objectKey(objects[j]) })
	sort.Slice(sharedRefs, func(i, j int) bool {
		return store.String(sharedRefs[i]["object"]) < store.String(sharedRefs[j]["object"])
	})
	return objects, sharedRefs, nil
}

func (s *Server) checkTakeoverPins(ctx context.Context, k *delivery.KubeClient, ns store.Row, objects []store.Row, pins store.Row, image string, completed ...map[string]string) error {
	isComplete := func(key string) bool { return len(completed) > 0 && completed[0][key] != "" }
	spec := store.Object(pins["_takeover"])
	if spec["cluster"] != store.Digest(k.URL) || spec["namespace"] != ns["name"] || store.String(spec["cce_target"]) != k.CCETarget {
		return conflict("接管命名空间或集群已变化")
	}
	var work store.Row
	for _, obj := range objects {
		key := objectKey(obj)
		pin := store.Object(pins[key])
		path, err := delivery.ObjectPath(obj)
		if err != nil {
			return err
		}
		if len(pin) == 0 {
			return conflict("接管缺少对象固定版本 " + key)
		}
		live, err := k.Do(ctx, "GET", path, nil)
		if err != nil {
			return conflict("无法复核接管对象 " + key)
		}
		md := store.Object(live["metadata"])
		owner := store.String(store.Object(md["labels"])["swr-builder/service"])
		wanted := store.Object(store.Object(obj["metadata"])["labels"])
		if md["uid"] != pin["uid"] || (!isComplete(key) && md["resourceVersion"] != pin["resourceVersion"]) || (owner != "" && owner != store.String(wanted["swr-builder/service"])) || md["deletionTimestamp"] != nil || len(store.Array(md["ownerReferences"])) > 0 {
			return conflict(key + " 已变化，请重新分析")
		}
		store.Object(obj["metadata"])["resourceVersion"] = pin["resourceVersion"]
		store.Object(obj["metadata"])["uid"] = pin["uid"]
		if delivery.IsWorkload(obj["kind"]) {
			work = live
		}
	}
	if work == nil {
		return conflict("接管工作负载已消失")
	}
	namespace := store.String(ns["name"])
	pods, err := workloadPods(ctx, k, namespace, work)
	if err != nil {
		return err
	}
	liveImage, digest, err := liveContainerDigest(work, pods, store.String(spec["container"]))
	if err != nil || liveImage != image || digest != spec["running_digest"] {
		return conflict("线上容器镜像或运行摘要已变化")
	}
	includePriorManaged := false
	for _, object := range objects {
		includePriorManaged = includePriorManaged || sharedConfigReference(objectKey(object), unitPrefixNames(work, nil)...)
	}
	inventory, err := s.takeoverInventory(ctx, k, namespace, work, includePriorManaged)
	if err != nil {
		return err
	}
	if len(inventory) != len(objects) {
		return conflict("关联对象范围已变化，请重新分析")
	}
	for _, live := range inventory {
		key := objectKey(live)
		pin, md := store.Object(pins[key]), store.Object(live["metadata"])
		if md["uid"] != pin["uid"] || (!isComplete(key) && md["resourceVersion"] != pin["resourceVersion"]) {
			return conflict(key + " 已变化，请重新分析")
		}
	}
	return nil
}

type adoptionContext struct{}

// takeoverCandidate 返回接管基线的渲染对象。接管完成后环境内服务会转为环境绑定（见 executeDeployment 的 adopt 分支），
// 基线必须在同一上下文中渲染，否则首次常规发布会把预览之外的环境配置差异整体写入原生对象（SVC-01）。
// takeoverRevision builds the candidate revision. The baseline was rendered with the service's current
// template version and parameters, so the candidate keeps them instead of falling back to the v1 default.
func takeoverRevision(svc store.Row, serviceID, number int64, spec store.Row, actor int64) store.Row {
	revision := store.Row{"service_id": serviceID, "number": number, "spec_json": store.JSON(spec), "created_by": actor, "created_at": now()}
	if v := store.Int(svc["workload_template_version_id"]); v > 0 {
		revision["workload_template_version_id"] = v
		revision["workload_parameters"] = store.JSON(store.Object(svc["workload_parameters"]))
	}
	return revision
}

func takeoverCandidate(svc, ns, spec store.Row) (store.Row, bool) {
	candidate := store.Clone(svc)
	candidate["spec"] = spec
	bound := store.Bool(svc["environment_bound"]) || store.Int(ns["environment_id"]) > 0
	candidate["environment_bound"] = bound
	return candidate, bound
}

func (s *Server) prepareTakeover(q *Request, stage bool) (any, error) {
	ctx := q.Context()
	svc, e := s.service(ctx, q.ID())
	if e != nil {
		return nil, e
	}
	nid := store.Int(svc["namespace_id"])
	if !q.User.In("namespace", nid, "service.create") || !q.User.In("project", store.Int(svc["project_id"]), "app.view") {
		return nil, forbidden()
	}
	var planHash string
	if stage {
		m, err := q.Body()
		if err != nil {
			return nil, err
		}
		planHash = store.String(m["plan_hash"])
	}
	old := store.Object(svc["spec"])
	if store.Bool(old["native_origin"]) {
		return nil, conflict("服务已经完成整套接管")
	}
	if serviceLifecycleMode(svc) == lifecycleDraft {
		return nil, fail(409, "UNIT_DRAFT", "部署单元来自离线快照，请先在线核验工作负载，再发起整套接管")
	}
	target := store.Object(old["target"])
	t, e := s.DB.Query(ctx, "SELECT name,container,uid FROM workload_targets WHERE service_id=$1", q.ID())
	if e != nil {
		return nil, e
	}
	if len(t) > 0 {
		target = t[0]
	}
	rt, e := s.runtime(ctx, svc, false)
	if e != nil {
		return nil, e
	}
	work := store.Object(rt["deployment"])
	meta := store.Object(work["metadata"])
	container := store.String(target["container"])
	if container == "" {
		container = store.String(store.Object(old["container"])["name"])
	}
	if container == "" {
		return nil, invalid("请选择具体容器后再接管")
	}
	if uid := store.String(target["uid"]); uid != "" && uid != meta["uid"] {
		return nil, conflict("登记的工作负载已被替换")
	}
	app, e := s.get(ctx, "apps", store.Int(svc["app_id"]))
	if e != nil {
		return nil, e
	}
	ns, e := s.get(ctx, "namespaces", nid)
	if e != nil {
		return nil, e
	}
	k, e := s.kubeForNamespace(ctx, ns)
	if e != nil {
		return nil, e
	}
	pods, e := workloadPods(ctx, k, store.String(ns["name"]), work)
	if e != nil {
		return nil, e
	}
	image, running, e := liveContainerDigest(work, pods, container)
	if e != nil {
		return nil, e
	}
	cfg := s.current()
	var rid any
	envOrg := ""
	if target, err := s.releaseRegistry(ctx, ns); err != nil {
		return nil, err
	} else if target != nil {
		rid = target["target_id"]
		cfg, err = s.connectionAt(ctx, rid, target["target_version"], registryBuildRead)
		if err != nil {
			return nil, err
		}
		envOrg = store.String(target["target_organization"])
	}
	app, e = s.takeoverAppTarget(ctx, app, ns, old, image, envOrg, rid, cfg)
	if e != nil {
		return nil, e
	}
	verifyCtx := buildengine.WithRegistryLog(ctx, "registry_id", rid, "registry_version", cfg.Version, "credential_purpose", "takeover_verify")
	digest, e := s.verifyTakeoverImage(verifyCtx, image, running, cfg, app)
	if e != nil {
		return nil, e
	}
	live, sharedRefs, e := s.takeoverInventoryWithShared(ctx, k, store.String(ns["name"]), work)
	if e != nil {
		return nil, e
	}
	pins, details := store.Row{"_takeover": store.Row{"running_digest": running, "registry_id": rid, "registry_version": cfg.Version, "container": container, "namespace": ns["name"], "cluster": store.Digest(k.URL)}}, []any{}
	if k.CCETarget != "" {
		store.Object(pins["_takeover"])["cce_target"] = k.CCETarget
	}
	original := []any{}
	for _, o := range live {
		key := objectKey(o)
		md := store.Object(o["metadata"])
		owner := store.String(store.Object(md["labels"])["swr-builder/service"])
		if owner != "" && owner != fmt.Sprint(q.ID()) {
			return nil, conflict(key + " 已属于其他服务")
		}
		if len(store.Array(md["ownerReferences"])) > 0 || md["deletionTimestamp"] != nil {
			return nil, conflict(key + " 受其他控制器管理或正在删除")
		}
		if md["uid"] == nil || md["resourceVersion"] == nil {
			return nil, invalid("缺少线上对象版本")
		}
		pins[key] = store.Row{"uid": md["uid"], "resourceVersion": md["resourceVersion"]}
		keys := []string{}
		for _, field := range []string{"data", "binaryData"} {
			for key := range store.Object(o[field]) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		details = append(details, store.Row{"object": key, "uid": md["uid"], "version": md["resourceVersion"], "keys": keys, "action": "登记平台归属"})
		n := nativeDocument(o)
		if err := s.protectNative(n); err != nil {
			return nil, err
		}
		original = append(original, n)
	}
	_, changes := takeoverObjects(original, q.ID())
	for i, diff := range changes {
		details[i].(store.Row)["changes"] = diff
	}
	spec, err := adoptedSpec(work, live, container)
	if err != nil {
		return nil, err
	}
	candidate, bound := takeoverCandidate(svc, ns, spec)
	base, _, e := s.render(context.WithValue(ctx, adoptionContext{}, true), candidate, image, 0)
	if e != nil {
		return nil, e
	}
	hash := store.Digest([]any{pins, svc["current_revision_id"], digest, image, spec, base, bound, svc["workload_template_version_id"]})
	dependencies := []store.Row{}
	for _, raw := range store.Array(podSpec(work)["imagePullSecrets"]) {
		if n := store.String(store.Object(raw)["name"]); n != "" {
			dependencies = append(dependencies, store.Row{"object": "Secret/" + n, "purpose": "镜像拉取凭据", "action": "沿用命名空间引用"})
		}
	}
	for ref := range podReferences(podSpec(work)) {
		if siteSecretReference(ref, unitPrefixNames(work, nil)...) {
			dependencies = append(dependencies, store.Row{"object": ref, "kind": "external_shared_ref", "purpose": "配置中心、证书或根密钥挂载", "action": "首次接管沿用原挂载。改用原生敏感制品前请确认应用支持 Secret 文件。"})
		}
	}
	dependencies = append(dependencies, sharedRefs...)
	sort.Slice(dependencies, func(i, j int) bool {
		return store.String(dependencies[i]["object"]) < store.String(dependencies[j]["object"])
	})
	report := store.Row{"external_dependencies": dependencies, "external_shared_refs": sharedRefs, "plan_hash": hash, "objects": details, "workload": work["kind"], "container": container, "image": image, "digest": running, "manifest_digest": digest, "base_revision": svc["current_revision_id"], "environment_bound": bound}
	if !stage {
		return report, nil
	}
	if hash != planHash {
		return nil, conflict("线上对象或环境配置已变化，请重新预览")
	}
	bundle, err := s.Box.Encrypt(store.JSON(store.Row{"original": original, "base": base}))
	if err != nil {
		return nil, err
	}
	spec["native_origin"] = true
	e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		lock, e := store.One(ctx, tx, "SELECT current_revision_id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
		if errors.Is(e, sql.ErrNoRows) {
			return conflict("服务已移入回收站")
		}
		if e != nil {
			return e
		}
		if store.Int(lock["current_revision_id"]) != store.Int(svc["current_revision_id"]) {
			return conflict("服务修订已变化")
		}
		pending, e := store.One(ctx, tx, "SELECT COUNT(*) AS n FROM deployments WHERE service_id=$1 AND status IN ('pending_approval','queued','applying','verifying','unknown')", q.ID())
		if e != nil {
			return e
		}
		if store.Int(pending["n"]) > 0 {
			return conflict("请等待在途发布结束")
		}
		if e := s.reserveTakeoverWorkload(ctx, tx, q.ID(), nid, work["kind"], meta["name"]); e != nil {
			return e
		}
		saved, e := store.Query(ctx, tx, "SELECT candidate_revision FROM service_takeovers WHERE service_id=$1 AND plan_hash=$2", q.ID(), hash)
		if e != nil {
			return e
		}
		if len(saved) > 0 {
			report["candidate_revision"] = saved[0]["candidate_revision"]
			return nil
		}
		last, e := store.One(ctx, tx, "SELECT MAX(number) AS n FROM service_revisions WHERE service_id=$1", q.ID())
		if e != nil {
			return e
		}
		rid, e := store.Insert(ctx, tx, "service_revisions", takeoverRevision(svc, q.ID(), store.Int(last["n"])+1, spec, q.User.ID()))
		if e != nil {
			return e
		}
		if e = dropSupersededTakeover(ctx, tx, q.ID(), store.Int(lock["current_revision_id"])); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "INSERT INTO service_takeovers(service_id,base_revision,candidate_revision,spec,objects,live_pins,target_image,digest,plan_hash,created_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,CURRENT_TIMESTAMP)", q.ID(), svc["current_revision_id"], rid, store.JSON(spec), bundle, store.JSON(pins), image, digest, hash, q.User.ID())
		report["candidate_revision"] = rid
		return e
	})
	if e != nil {
		return nil, e
	}
	q.Audit("service.takeover.prepare", q.ID())
	return report, nil
}

// takeoverAppTarget 按 DESIGN §4 的口径确定接管校验使用的组织与仓库路径：
// 优先采用与线上镜像一致的已配置位置（应用分环境组织 > 环境默认组织 > 应用默认组织），
// 其次在项目已授权时接受线上镜像组织；都不满足时保留配置值，由校验给出明确的不一致提示。
func (s *Server) takeoverAppTarget(ctx context.Context, app, ns, old store.Row, image, envOrg string, rid any, cfg liveSettings) (store.Row, error) {
	tier := store.String(ns["tier"])
	data := appDataForTier(store.Object(app["data"]), tier)
	repo := store.String(data["repository"])
	host, liveOrg, liveRepo, _ := parseContainerImage(image)
	configured := []string{appTierOnlyOrganization(data, tier), envOrg, strings.TrimSpace(store.String(data["organization"]))}
	chosen := ""
	if liveRepo == repo {
		for _, org := range configured {
			if org != "" && org == liveOrg {
				chosen = org
				break
			}
		}
	}
	if chosen == "" && liveRepo == repo && registryOrganization.MatchString(liveOrg) && strings.EqualFold(host, registryHost(cfg.Registry.Server)) {
		if hinted := strings.TrimSpace(store.String(store.Object(old["target"])["organization"])); hinted == "" || hinted == liveOrg {
			if rid == nil {
				chosen = liveOrg
			} else {
				grants, err := s.DB.Query(ctx, "SELECT base_prefixes_json FROM project_registry_orgs WHERE project_id=$1 AND registry_id=$2 AND namespace=$3", app["project_id"], rid, liveOrg)
				if err != nil {
					return nil, err
				}
				if len(grants) > 0 && repositoryAllowed(repo, grants[0]["base_prefixes_json"]) {
					chosen = liveOrg
				}
			}
		}
	}
	if chosen == "" {
		chosen = firstNonEmpty(configured...)
	}
	out := store.Clone(app)
	if chosen != "" {
		data["organization"] = chosen
	}
	out["data"] = data
	return out, nil
}

// dropSupersededTakeover removes a service's staged takeover plan before a new one is staged. The old plan's
// candidate revision never took effect; it is deleted too so the revision history only shows revisions that were
// current or released.
func dropSupersededTakeover(ctx context.Context, tx *sql.Tx, service, current int64) error {
	superseded, err := store.Query(ctx, tx, "SELECT candidate_revision FROM service_takeovers WHERE service_id=$1", service)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM service_takeovers WHERE service_id=$1", service); err != nil {
		return err
	}
	for _, old := range superseded {
		if _, err = tx.ExecContext(ctx, `DELETE FROM service_revisions WHERE id=$1 AND service_id=$2 AND id<>$3
			AND NOT EXISTS (SELECT 1 FROM deployments d WHERE d.revision_id=service_revisions.id)
			AND NOT EXISTS (SELECT 1 FROM services sv WHERE sv.current_revision_id=service_revisions.id OR sv.deployed_revision_id=service_revisions.id)`,
			old["candidate_revision"], service, current); err != nil {
			return err
		}
	}
	return nil
}
