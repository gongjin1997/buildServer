package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

type manifestSourceKey struct{}

func (s *Server) unitVersion(ctx context.Context, svc store.Row, env int64) (store.Row, error) {
	if override, ok := ctx.Value(draftWorkloadDefinition{}).(store.Row); ok {
		return override, nil
	}
	id := store.Int(svc["workload_template_version_id"])
	if id == 0 && store.Int(svc["id"]) == 0 {
		var err error
		id, err = s.defaultWorkloadVersion(ctx, env, store.Int(svc["app_id"]))
		if err != nil {
			return nil, err
		}
	}
	return s.workloadVersion(ctx, env, id)
}
func (s *Server) environmentManifest(q *Request) (any, error) {
	tx, e := s.DB.SQL.BeginTx(q.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	ctx := store.ReadTransaction(q.Context(), tx)
	scoped := *q
	scoped.R = q.R.WithContext(ctx)
	svc, e := s.workspaceUnit(&scoped, routeID(q, "unit"), false)
	if e != nil {
		return nil, e
	}
	return s.unitManifest(ctx, &scoped, svc, q.R.URL.Query().Get("image"))
}
func (s *Server) unitManifest(ctx context.Context, q *Request, svc store.Row, image string) (store.Row, error) {
	ns := store.Int(svc["namespace_id"])
	mode := store.Object(svc["spec"])["mode"]
	id := store.Int(svc["id"])
	result := store.Row{"mode": mode, "name": svc["name"], "version": svc["unit_version"], "namespace": svc["namespace_name"], "cluster": svc["cluster_name"], "permissions": s.serviceView(q, svc)["permissions"], "parameters": store.Object(svc["workload_parameters"]), "ready": true, "missing": []string{}, "objects": []store.Row{}, "resources": []store.Row{}}
	if mode == "image_only" {
		result["target"] = store.Object(svc["spec"])["target"]
		history, err := appliedDeployment(ctx, s.DB.Reader(ctx), id, "d.image,d.id", "")
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if history != nil {
			result["previous_image"] = history["image"]
			result["previous_deployment_id"] = history["id"]
		}
		result["can_observe"] = q.User.In("namespace", ns, "namespace.view")
		return result, nil
	}
	ver, e := s.unitVersion(ctx, svc, q.ID())
	if e != nil {
		return nil, e
	}
	result["template_version_id"] = ver["id"]
	metadata := store.Clone(ver)
	delete(metadata, "definition")
	result["template"] = metadata
	last, e := appliedDeployment(ctx, s.DB.Reader(ctx), id, "d.id,d.image", "")
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	before := []store.Row{}
	if last != nil {
		if image == "" {
			image = store.String(last["image"])
		}
		result["previous_deployment_id"] = last["id"]
		before, _, e = s.readReleaseManifest(ctx, store.Int(last["id"]))
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
	}
	if image == "" {
		image = "registry.invalid/preview/app:preview"
		result["placeholder"] = true
	} else {
		result["placeholder"] = false
	}
	result["image"] = image
	trace := delivery.WorkloadSources{}
	var conditions []contracts.WorkloadObjectCondition
	ctx = context.WithValue(ctx, manifestConditionsKey{}, &conditions)
	ctx = context.WithValue(ctx, manifestSourceKey{}, trace)
	objs, inputs, e := s.render(ctx, svc, image, 0)
	if e != nil {
		var problem *APIError
		if !errors.As(e, &problem) || problem.Status != 400 {
			return nil, e
		}
		gaps := store.Strings(inputs["missing"])
		if len(gaps) == 0 {
			gaps = []string{problem.Detail}
			result["render_error"] = problem.Detail
		}
		result["ready"] = false
		result["missing"] = gaps
		result["missing_fields"] = inputs["missing_fields"]
		return result, nil
	}
	result["input_version"] = s.Box.ReleasePlanToken(store.JSON([]any{inputs, objs}))
	result["objects"] = redactObjects(objs)
	result["config_artifact"] = inputs["config_artifact"]
	result["object_conditions"] = conditions
	result["dependencies"] = releaseDependencies(objs)
	result["can_validate"] = q.User.In("namespace", ns, "service.config")
	result["resources"], e = s.manifestResources(ctx, before, objs, trace)
	return result, e
}

func (s *Server) manifestResources(ctx context.Context, before, objs []store.Row, trace delivery.WorkloadSources) ([]store.Row, error) {
	oldHash, e := s.objectDigests(ctx, asArray(before))
	if e != nil {
		return nil, e
	}
	newHash, e := s.objectDigests(ctx, asArray(objs))
	if e != nil {
		return nil, e
	}
	oldData := map[string]string{}
	oldObjects := map[string]store.Row{}
	for _, o := range redactObjects(before) {
		y, err := yaml.Marshal(o)
		if err != nil {
			return nil, err
		}
		oldData[objectKey(o)] = string(y)
		oldObjects[objectKey(o)] = o
	}
	output := []store.Row{}
	for _, o := range redactObjects(objs) {
		key := objectKey(o)
		change := "added"
		if prev, ok := oldHash[key]; ok {
			change = "unchanged"
			if prev != newHash[key] {
				change = "changed"
			}
		}
		y, err := yaml.Marshal(o)
		if err != nil {
			return nil, err
		}
		m := store.Object(o["metadata"])
		sources := trace[key]
		if sources == nil {
			sources = []store.Row{}
		}
		output = append(output, store.Row{"kind": o["kind"], "name": m["name"], "namespace": m["namespace"], "change": change, "yaml": string(y), "previous_yaml": oldData[key], "sources": sources})
		delete(oldData, key)
	}
	keys := []string{}
	for k := range oldData {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		kind, name, _ := strings.Cut(k, "/")
		output = append(output, store.Row{"kind": kind, "name": name, "namespace": store.Object(oldObjects[k]["metadata"])["namespace"], "change": "removed", "yaml": "", "previous_yaml": oldData[k], "sources": []store.Row{}})
	}
	return output, nil
}
func (s *Server) applyWorkloadDefinition(ctx context.Context, env int64, v store.Row, tpl *delivery.WorkloadTemplate, i delivery.RenderInput, sv store.Row, generated []store.Row, policy store.Row) ([]store.Row, error) {
	trace, collect := ctx.Value(manifestSourceKey{}).(delivery.WorkloadSources)
	builtin := legacyBuiltin(v)
	if builtin && !collect {
		return generated, nil
	}
	if tpl == nil {
		var err error
		tpl, err = delivery.DecodeWorkloadTemplate(v["definition"])
		if err != nil {
			return nil, invalid(err.Error())
		}
	}
	objects, sources, e := tpl.Apply(i, generated, store.Object(sv["workload_parameters"]))
	if e != nil {
		return nil, invalid(e.Error())
	}
	if collect {
		for k, rows := range sources {
			trace[k] = rows
		}
	}
	if err := s.templateFieldSources(ctx, env, i, generated, objects, trace, v); err != nil {
		return nil, err
	}
	if builtin {
		return generated, nil
	}
	if err := validateTemplateOutput(i, generated, objects, policy); err != nil {
		return nil, err
	}
	return objects, nil
}
func validateTemplateOutput(i delivery.RenderInput, generated, objects []store.Row, policy store.Row) error {
	old := map[string]store.Row{}
	for _, o := range generated {
		old[objectKey(o)] = o
	}
	seen := map[string]bool{}
	hasHPA := false
	for _, o := range objects {
		seen[objectKey(o)] = true
		hasHPA = hasHPA || o["kind"] == "HorizontalPodAutoscaler"
	}
	p := delivery.Merge(store.Row{"service_types": []any{"ClusterIP"}, "max_replicas": 10, "require_readiness_probe": true, "resources": store.Row{"require_limits": true}}, standardPolicy(i.Spec, policy))
	for _, o := range objects {
		sp := store.Object(o["spec"])
		key := objectKey(o)
		switch o["kind"] {
		case "Deployment", "DaemonSet":
			original := old[key]
			if original == nil {
				return invalid("工作负载须使用登记的类型与名称")
			}
			meta := store.Object(store.Object(sp["template"])["metadata"])
			origSpec := store.Object(original["spec"])
			origMeta := store.Object(store.Object(origSpec["template"])["metadata"])
			labels := store.Object(meta["labels"])
			if !selectorMatches(store.Object(store.Object(sp["selector"])["matchLabels"]), labels) || store.Digest(sp["selector"]) != store.Digest(origSpec["selector"]) {
				return invalid("工作负载选择器与登记信息不一致")
			}
			for k, v := range store.Object(origMeta["annotations"]) {
				if strings.HasPrefix(k, "swr-builder/") {
					ann := store.Object(meta["annotations"])
					ann[k] = v
					meta["annotations"] = ann
				}
			}
			for k, v := range store.Object(origMeta["labels"]) {
				if k == "swr-builder/service" || k == "app.kubernetes.io/managed-by" {
					labels[k] = v
				}
			}
			meta["labels"] = labels
			if !hasHPA && store.Int(sp["replicas"]) > store.Int(p["max_replicas"]) {
				return invalid("副本数超过命名空间策略上限")
			}
			targetName := store.String(delivery.ObjectNames(i)["container"])
			target := targetContainer(o, targetName)
			if target == nil || target["image"] != i.Image {
				return invalid("目标容器和镜像由服务发布维护")
			}
			if store.Bool(p["require_readiness_probe"]) && len(store.Object(target["readinessProbe"])) == 0 {
				return invalid("命名空间策略要求就绪检查")
			}
			if store.Bool(store.Object(p["resources"])["require_limits"]) {
				for _, raw := range store.Array(podSpec(o)["containers"]) {
					limits := store.Object(store.Object(store.Object(raw)["resources"])["limits"])
					if limits["cpu"] == nil || limits["memory"] == nil {
						return invalid("命名空间策略要求每个容器声明 CPU 与内存上限")
					}
				}
			}
			for ref := range podReferences(podSpec(o)) {
				if old[ref] != nil && !seen[ref] {
					return invalid("工作负载仍引用已移除的 " + ref)
				}
			}
		case "Service":
			typ := store.String(sp["type"])
			if typ == "" {
				typ = "ClusterIP"
			}
			ok := false
			for _, v := range store.Strings(p["service_types"]) {
				ok = ok || v == typ
			}
			if !ok {
				return invalid("Service 类型不符合命名空间策略")
			}
		case "Ingress":
			pol := store.Object(p["ingress"])
			if !store.Bool(pol["enabled"]) {
				return invalid("命名空间策略不允许 Ingress")
			}
			for _, raw := range store.Array(sp["rules"]) {
				suffixes := store.Strings(pol["host_suffixes"])
				if len(suffixes) > 0 {
					ok := false
					for _, s := range suffixes {
						ok = ok || strings.HasSuffix(store.String(store.Object(raw)["host"]), s)
					}
					if !ok {
						return invalid("Ingress 域名不符合命名空间策略")
					}
				}
			}
		case "HorizontalPodAutoscaler":
			if !store.Bool(p["hpa_enabled"]) || store.Int(sp["maxReplicas"]) > store.Int(p["max_replicas"]) {
				return invalid("HPA 开关或副本数不符合命名空间策略")
			}
		}
	}
	return nil
}
func addIngressSources(sources delivery.WorkloadSources, objects []store.Row, pins []any) {
	for _, o := range objects {
		if o["kind"] != "Ingress" {
			continue
		}
		key := objectKey(o)
		for _, raw := range pins {
			r := store.Object(raw)
			typ := store.String(r["type"])
			paths := []string{"kubernetes.io/elb.id", "kubernetes.io/elb.class"}
			if typ == "elb_certificate" {
				paths = []string{"kubernetes.io/elb.tls-certificate-ids"}
			}
			for _, p := range paths {
				if store.Object(store.Object(o["metadata"])["annotations"])[p] != nil {
					sources[key] = append(sources[key], store.Row{"path": "metadata.annotations." + p, "key": fmt.Sprint(r["resource_id"]), "resource_id": r["resource_id"], "source": "绑定资源 · " + typ, "version": r["version"]})
				}
			}
		}
	}
}
