package server

import (
	"context"
	"fmt"
	"net/url"
	"sort"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Freeze the removed identities beside the desired manifest for approval and for rechecking immediately before execution.
func removalPlan(ctx context.Context, db store.Queryer, service any, prev int64, objects []store.Row) ([]store.Row, error) {
	if prev == 0 {
		return []store.Row{}, nil
	}
	last, err := store.One(ctx, db, "SELECT d.id,m.objects FROM deployments d LEFT JOIN deployment_manifests m ON m.deployment_id=d.id WHERE d.id=$1 AND d.service_id=$2 AND d.status='success'", prev, service)
	if err != nil {
		return nil, err
	}
	desired := map[string]bool{}
	for _, obj := range objects {
		desired[objectKey(obj)] = true
	}
	receipts, err := store.Query(ctx, db, "SELECT object_key,uid FROM deployment_object_receipts WHERE deployment_id=$1", prev)
	if err != nil {
		return nil, err
	}
	uids := map[string]string{}
	for _, r := range receipts {
		uids[store.String(r["object_key"])] = store.String(r["uid"])
	}
	removed := []store.Row{}
	for _, raw := range store.Array(last["objects"]) {
		o := store.Object(raw)
		if store.Bool(o["x-swr-image-only"]) {
			continue
		}
		key := objectKey(o)
		if desired[key] {
			continue
		}
		meta := store.Object(o["metadata"])
		removed = append(removed, store.Row{"kind": o["kind"], "apiVersion": o["apiVersion"], "relation": removedRelation(o), "metadata": store.Row{"name": meta["name"], "namespace": meta["namespace"], "uid": uids[key], "labels": store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/service": store.String(service)}}})
	}
	sort.Slice(removed, func(i, j int) bool { return objectKey(removed[i]) < objectKey(removed[j]) })
	return removed, nil
}
func removalReferences(pod store.Row) map[string]bool {
	refs := podReferences(pod)
	for _, v := range store.Array(pod["imagePullSecrets"]) {
		if n := store.String(store.Object(v)["name"]); n != "" {
			refs["Secret/"+n] = true
		}
	}
	return refs
}
func removedRelation(o store.Row) string {
	switch o["kind"] {
	case "Ingress":
		names := ingressTargets(o)
		sort.Strings(names)
		return store.Digest(names)
	case "HorizontalPodAutoscaler":
		return store.Digest(store.Object(o["spec"])["scaleTargetRef"])
	case "Service":
		return store.Digest(store.Object(o["spec"])["selector"])
	}
	return ""
}
func (s *Server) checkSharedRemoval(ctx context.Context, k *delivery.KubeClient, obj store.Row, desired, removed []store.Row) error {
	kind := store.String(obj["kind"])
	if kind != "Secret" && kind != "ConfigMap" && kind != "Service" {
		return nil
	}
	key := objectKey(obj)
	meta := store.Object(obj["metadata"])
	ns := url.PathEscape(store.String(meta["namespace"]))
	name := store.String(meta["name"])
	replaced := map[string]bool{}
	owners := map[string]bool{}
	for _, o := range desired {
		if delivery.IsWorkload(o["kind"]) {
			if removalReferences(podSpec(o))[key] {
				return fmt.Errorf("%s 仍然被本次工作负载引用", key)
			}
			path, err := delivery.ObjectPath(o)
			if err != nil {
				return err
			}
			w, err := k.Do(ctx, "GET", path, nil)
			if ke, ok := err.(*delivery.KubeError); ok && ke.Status == 404 {
				continue
			}
			if err != nil {
				return err
			}
			if uid := store.String(store.Object(w["metadata"])["uid"]); uid != "" {
				owners[uid] = true
			}
		}
		if o["kind"] == "Ingress" && kind == "Service" {
			for _, backend := range ingressTargets(o) {
				if backend == name {
					return fmt.Errorf("%s 仍然被本次入口引用", key)
				}
			}
		}
	}
	rs, err := k.Do(ctx, "GET", "/apis/apps/v1/namespaces/"+ns+"/replicasets", nil)
	if err != nil {
		return err
	}
	for _, raw := range store.Array(rs["items"]) {
		row := store.Object(raw)
		if controlledBy(row, owners) {
			owners[store.String(store.Object(row["metadata"])["uid"])] = true
		} else if kind != "Service" && removalReferences(podSpec(row))[key] {
			return fmt.Errorf("%s 被其他 ReplicaSet 引用", key)
		}
	}
	for _, o := range append(append([]store.Row{}, desired...), removed...) {
		replaced[objectKey(o)] = true
	}
	if kind == "Service" || kind == "Secret" {
		list, e := k.Do(ctx, "GET", "/apis/networking.k8s.io/v1/namespaces/"+ns+"/ingresses", nil)
		if e != nil {
			return e
		}
		for _, x := range store.Array(list["items"]) {
			ing := store.Object(x)
			ing["kind"] = "Ingress"
			if replaced[objectKey(ing)] {
				continue
			}
			if kind == "Secret" {
				for _, tls := range store.Array(store.Object(ing["spec"])["tls"]) {
					if store.Object(tls)["secretName"] == name {
						return fmt.Errorf("%s 被 %s 的 TLS 配置引用", key, objectKey(ing))
					}
				}
				continue
			}
			for _, target := range ingressTargets(ing) {
				if target == name {
					return fmt.Errorf("%s 被 %s 引用", key, objectKey(ing))
				}
			}
		}
	}
	if kind == "Secret" {
		sas, err := k.Do(ctx, "GET", "/api/v1/namespaces/"+ns+"/serviceaccounts", nil)
		if err != nil {
			return err
		}
		for _, raw := range store.Array(sas["items"]) {
			sa := store.Object(raw)
			for _, field := range []string{"imagePullSecrets", "secrets"} {
				for _, ref := range store.Array(sa[field]) {
					if store.Object(ref)["name"] == name {
						return fmt.Errorf("%s 被 ServiceAccount/%s 引用", key, store.Object(sa["metadata"])["name"])
					}
				}
			}
		}
	}
	for _, group := range []struct{ url, kind string }{{"/apis/apps/v1/namespaces/" + ns + "/deployments", "Deployment"}, {"/apis/apps/v1/namespaces/" + ns + "/daemonsets", "DaemonSet"}, {"/apis/apps/v1/namespaces/" + ns + "/statefulsets", "StatefulSet"}, {"/apis/batch/v1/namespaces/" + ns + "/jobs", "Job"}, {"/apis/batch/v1/namespaces/" + ns + "/cronjobs", "CronJob"}, {"/api/v1/namespaces/" + ns + "/pods", "Pod"}} {
		list, e := k.Do(ctx, "GET", group.url, nil)
		if e != nil {
			return e
		}
		for _, x := range store.Array(list["items"]) {
			o := store.Object(x)
			o["kind"] = group.kind
			if replaced[objectKey(o)] {
				continue
			}
			pod := podSpec(o)
			labels := store.Object(store.Object(store.Object(store.Object(o["spec"])["template"])["metadata"])["labels"])
			if group.kind == "CronJob" {
				j := store.Object(store.Object(o["spec"])["jobTemplate"])
				pod = podSpec(j)
				labels = store.Object(store.Object(store.Object(store.Object(j["spec"])["template"])["metadata"])["labels"])
			}
			if group.kind == "Pod" {
				pod = store.Object(o["spec"])
				labels = store.Object(store.Object(o["metadata"])["labels"])
				if controlledBy(o, owners) {
					continue
				}
			}
			if kind != "Service" && removalReferences(pod)[key] {
				return fmt.Errorf("%s 被 %s 引用", key, objectKey(o))
			}
			if kind == "Service" {
				// Service selectors come from the live object, not from a guessed unit label.
				if selectorMatches(store.Object(obj["selector"]), labels) {
					return fmt.Errorf("%s 同时匹配 %s", key, objectKey(o))
				}
			}
		}
	}
	return nil
}
func (s *Server) deletePlanObject(ctx context.Context, k *delivery.KubeClient, obj store.Row, desired, removed []store.Row, dry bool) error {
	path, e := delivery.ObjectPath(obj)
	if e != nil {
		return e
	}
	live, e := k.Do(ctx, "GET", path, nil)
	if ke, ok := e.(*delivery.KubeError); ok && ke.Status == 404 {
		return nil
	}
	if e != nil {
		return e
	}
	want := store.String(store.Object(obj["metadata"])["uid"])
	if want == "" {
		return fmt.Errorf("%s 缺少上次成功发布的 UID 回执，请人工核对", objectKey(obj))
	}
	if store.String(store.Object(live["metadata"])["uid"]) != want {
		return fmt.Errorf("%s 已被同名对象替换", objectKey(obj))
	}
	if desiredRelation := store.String(obj["relation"]); desiredRelation != "" && desiredRelation != removedRelation(live) {
		return fmt.Errorf("%s 的关联对象已变化，请核对", objectKey(obj))
	}
	check := store.Clone(obj)
	store.Object(check["metadata"])["resourceVersion"] = store.Object(live["metadata"])["resourceVersion"]
	check["selector"] = store.Object(live["spec"])["selector"]
	if e = s.checkSharedRemoval(ctx, k, check, desired, removed); e != nil {
		return e
	}
	return k.DeleteOwned(ctx, check, dry)
}
