package server

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

type manifestDependency struct {
	kind, namespace, name, key, consumer, path, purpose string
	optional                                            bool
}

func releaseDependencies(objects []store.Row) []store.Row {
	return manifestDependencies(objects, false)
}

func manifestDependencies(objects []store.Row, managed bool) []store.Row {
	owned := make(map[string]bool, len(objects))
	for _, obj := range objects {
		owned[releaseObjectKey(obj)] = true
	}
	dependencies := []store.Row{}
	add := func(d manifestDependency) {
		if d.name == "" {
			return
		}
		if owned[d.namespace+"/"+d.kind+"/"+d.name] != managed {
			return
		}
		dependencies = append(dependencies, store.Row{
			"kind": d.kind, "namespace": d.namespace, "name": d.name, "key": d.key,
			"consumer": d.consumer, "path": d.path, "purpose": d.purpose, "optional": d.optional,
		})
	}
	for _, obj := range objects {
		ns := store.String(store.Object(obj["metadata"])["namespace"])
		consumer := objectKey(obj)
		addReference := func(kind, path, purpose string, ref store.Row, nameKey string) {
			add(manifestDependency{kind, ns, store.String(ref[nameKey]), store.String(ref["key"]), consumer, path, purpose, store.Bool(ref["optional"])})
		}
		addVolume := func(kind, path string, ref store.Row, nameKey string) {
			if len(store.Array(ref["items"])) == 0 {
				addReference(kind, path, "文件挂载", ref, nameKey)
				return
			}
			for _, raw := range store.Array(ref["items"]) {
				add(manifestDependency{kind, ns, store.String(ref[nameKey]), store.String(store.Object(raw)["key"]), consumer, path, "文件挂载", store.Bool(ref["optional"])})
			}
		}
		if obj["kind"] == "Ingress" {
			for n, raw := range store.Array(store.Object(obj["spec"])["tls"]) {
				addReference("Secret", fmt.Sprintf("spec.tls[%d].secretName", n), "Ingress TLS", store.Object(raw), "secretName")
			}
		}
		if !delivery.IsWorkload(obj["kind"]) || store.Bool(obj["x-swr-image-only"]) {
			continue
		}
		pod := podSpec(obj)
		for n, raw := range store.Array(pod["imagePullSecrets"]) {
			addReference("Secret", fmt.Sprintf("spec.template.spec.imagePullSecrets[%d]", n), "镜像拉取", store.Object(raw), "name")
		}
		for _, group := range []string{"containers", "initContainers"} {
			for _, raw := range store.Array(pod[group]) {
				c := store.Object(raw)
				path := "spec.template.spec." + group + "[" + store.String(c["name"]) + "]"
				for n, item := range store.Array(c["envFrom"]) {
					ref := store.Object(item)
					addReference("ConfigMap", fmt.Sprintf("%s.envFrom[%d]", path, n), "容器环境", store.Object(ref["configMapRef"]), "name")
					addReference("Secret", fmt.Sprintf("%s.envFrom[%d]", path, n), "容器环境", store.Object(ref["secretRef"]), "name")
				}
				for _, item := range store.Array(c["env"]) {
					field := store.Object(item)
					valueFrom := store.Object(field["valueFrom"])
					refPath := path + ".env[" + store.String(field["name"]) + "].valueFrom"
					addReference("ConfigMap", refPath, "容器环境", store.Object(valueFrom["configMapKeyRef"]), "name")
					addReference("Secret", refPath, "容器环境", store.Object(valueFrom["secretKeyRef"]), "name")
				}
			}
		}
		for _, raw := range store.Array(pod["volumes"]) {
			v := store.Object(raw)
			path := "spec.template.spec.volumes[" + store.String(v["name"]) + "]"
			addVolume("ConfigMap", path, store.Object(v["configMap"]), "name")
			addVolume("Secret", path, store.Object(v["secret"]), "secretName")
			for n, src := range store.Array(store.Object(v["projected"])["sources"]) {
				r := store.Object(src)
				location := fmt.Sprintf("%s.projected.sources[%d]", path, n)
				addVolume("ConfigMap", location, store.Object(r["configMap"]), "name")
				addVolume("Secret", location, store.Object(r["secret"]), "name")
			}
		}
	}
	sort.Slice(dependencies, func(i, j int) bool {
		a, b := dependencies[i], dependencies[j]
		return dependencySortKey(a) < dependencySortKey(b)
	})
	return dependencies
}

func dependencySortKey(r store.Row) string {
	return strings.Join([]string{store.String(r["namespace"]), store.String(r["kind"]), store.String(r["name"]), store.String(r["key"]), store.String(r["consumer"]), store.String(r["path"])}, "/")
}

func (s *Server) checkReleaseDependencies(ctx context.Context, k *delivery.KubeClient, dependencies []store.Row) ([]store.Row, bool) {
	type lookup struct {
		resource store.Row
		err      error
	}
	lookups := map[string]lookup{}
	diagnostics := []store.Row{}
	ready := true
	for _, dep := range dependencies {
		object := store.Row{"kind": dep["kind"], "metadata": store.Row{"name": dep["name"], "namespace": dep["namespace"]}}
		diagnostic := store.Clone(dep)
		diagnostic["status"] = "available"
		path, err := delivery.ObjectPath(object)
		if err != nil {
			diagnostic["status"] = "invalid_reference"
		} else {
			r, ok := lookups[path]
			if !ok {
				r.resource, r.err = k.Do(ctx, "GET", path, nil)
				lookups[path] = r
			}
			switch e := r.err.(type) {
			case nil:
				if key := store.String(dep["key"]); key != "" && !resourceHasKey(r.resource, key) {
					diagnostic["status"] = "missing_key"
				}
				if dep["purpose"] == "镜像拉取" && !pullSecretAvailable(r.resource) {
					diagnostic["status"] = "invalid_secret_type"
				}
				if dep["purpose"] == "Ingress TLS" && (!resourceHasKey(r.resource, "tls.crt") || !resourceHasKey(r.resource, "tls.key")) {
					diagnostic["status"] = "missing_key"
				}
			case *delivery.KubeError:
				if e.Status == 404 {
					diagnostic["status"] = "missing"
				} else {
					diagnostic["status"] = "unavailable"
				}
			default:
				diagnostic["status"] = "unavailable"
			}
		}
		if diagnostic["status"] != "available" && !store.Bool(dep["optional"]) {
			ready = false
		}
		diagnostics = append(diagnostics, diagnostic)
	}
	return diagnostics, ready
}

func resourceHasKey(obj store.Row, key string) bool {
	for _, field := range []string{"data", "binaryData", "stringData", "x-swr-secret-entries"} {
		if _, ok := store.Object(obj[field])[key]; ok {
			return true
		}
	}
	for _, raw := range store.Object(obj["x-swr-native-config"]) {
		if _, ok := store.Object(raw)[key]; ok {
			return true
		}
	}
	return false
}

func pullSecretAvailable(obj store.Row) bool {
	switch obj["type"] {
	case "kubernetes.io/dockerconfigjson":
		return resourceHasKey(obj, ".dockerconfigjson")
	case "kubernetes.io/dockercfg":
		return resourceHasKey(obj, ".dockercfg")
	default:
		return false
	}
}

func (s *Server) validateReleaseObjects(ctx context.Context, k *delivery.KubeClient, objects, dependencyObjects []store.Row, adopt bool) ([]store.Row, []store.Row, error) {
	deps, ready := s.checkReleaseDependencies(ctx, k, releaseDependencies(dependencyObjects))
	diagnostics := []store.Row{}
	var failed error
	if !ready {
		failed = invalid("目标命名空间缺少必需依赖，请查看依赖诊断")
	}
	owned := map[string]store.Row{}
	for _, obj := range dependencyObjects {
		key := releaseObjectKey(obj)
		if owned[key] != nil {
			return deps, diagnostics, invalid("固定发布计划含重复对象 " + objectKey(obj))
		}
		owned[key] = obj
	}
	for _, dep := range manifestDependencies(dependencyObjects, true) {
		key := store.String(dep["key"])
		if key == "" || store.Bool(dep["optional"]) {
			continue
		}
		obj := owned[store.String(dep["namespace"])+"/"+store.String(dep["kind"])+"/"+store.String(dep["name"])]
		if !resourceHasKey(obj, key) {
			message := "计划中的 " + objectKey(obj) + " 缺少键 " + key
			diagnostics = append(diagnostics, store.Row{"object": dep["consumer"], "field": dep["path"], "level": "error", "code": "DEPENDENCY_KEY_MISSING", "message": message})
			if failed == nil {
				failed = invalid(message)
			}
		}
	}
	for _, obj := range objects {
		name := objectKey(obj)
		if obj["kind"] == "HorizontalPodAutoscaler" {
			if e := k.CheckMetrics(ctx, obj); e != nil {
				diagnostics = append(diagnostics, store.Row{"object": name, "level": "error", "code": "METRICS_UNAVAILABLE", "message": e.Error()})
				if failed == nil {
					failed = fmt.Errorf("%s 指标 API 预检失败", name)
				}
				continue
			}
		}
		actual, err := s.materialize(ctx, obj)
		if err != nil {
			diagnostics = append(diagnostics, store.Row{"object": name, "level": "error", "code": "INPUT_UNAVAILABLE", "message": "固定配置引用不可用"})
			if failed == nil {
				failed = fmt.Errorf("%s 固定配置引用不可用", name)
			}
			continue
		}
		report, err := k.DryRunDiagnostics(ctx, actual, adopt)
		for _, d := range report {
			diagnostics = append(diagnostics, store.Row{"object": name, "field": d.Field, "level": d.Level, "code": d.Code})
		}
		if err != nil {
			diagnostics = append(diagnostics, store.Row{"object": name, "level": "error", "code": "DRY_RUN_FAILED", "message": err.Error()})
			if failed == nil {
				failed = err
			}
		}
	}
	return deps, diagnostics, failed
}
