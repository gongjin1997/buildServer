package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"sync"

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

// retiredReleaseTargets finds the service's earlier workload targets in the same cluster and namespace that this
// release no longer renders — the workload was renamed or changed kind. Their objects are removed with this release
// so the old workload does not keep running beside the new one. Targets in another cluster or namespace are left
// alone: the objects there are not reachable through this release's connection.
func (s *Server) retiredReleaseTargets(ctx context.Context, db store.Queryer, service any, cluster store.Row, targetKey string) ([]store.Row, error) {
	pointers, err := store.Query(ctx, db, "SELECT target_key,deployment_id FROM deployment_active_targets WHERE service_id=$1 AND target_key<>$2 ORDER BY target_key", service, targetKey)
	if err != nil {
		return nil, err
	}
	retired := []store.Row{}
	for _, p := range pointers {
		manifest, err := store.One(ctx, db, "SELECT m.objects FROM deployment_manifests m JOIN deployments d ON d.id=m.deployment_id WHERE m.deployment_id=$1 AND d.service_id=$2 AND d.status='success'", p["deployment_id"], service)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		key, err := s.actualReleaseTarget(cluster, rowsFromArray(store.Array(manifest["objects"])))
		if err != nil || key != store.String(p["target_key"]) {
			continue
		}
		retired = append(retired, store.Row{"target_key": p["target_key"], "baseline": store.Int(p["deployment_id"])})
	}
	return retired, nil
}

// releaseRemovalPlan unions the removals from the release target's own baseline and from retired targets.
func releaseRemovalPlan(ctx context.Context, db store.Queryer, service any, base int64, retired []store.Row, objects []store.Row) ([]store.Row, error) {
	plan, err := removalPlan(ctx, db, service, base, objects)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, o := range plan {
		seen[objectKey(o)] = true
	}
	for _, r := range retired {
		extra, err := removalPlan(ctx, db, service, store.Int(r["baseline"]), objects)
		if err != nil {
			return nil, err
		}
		for _, o := range extra {
			if k := objectKey(o); !seen[k] {
				seen[k] = true
				plan = append(plan, o)
			}
		}
	}
	sort.Slice(plan, func(i, j int) bool { return objectKey(plan[i]) < objectKey(plan[j]) })
	return plan, nil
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

// Cleanup checks list the namespace's controllers and Pods to find other references to an object before it is
// deleted. Lists are paged (500 items per request, so a busy namespace never exceeds the response size limit) and
// shared by the checks of one release phase.
type kubeListCache struct {
	mu    sync.Mutex
	items map[string][]any
}
type kubeListCacheKey struct{}

func withKubeListCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, kubeListCacheKey{}, &kubeListCache{items: map[string][]any{}})
}

const maxCleanupListItems = 50000

func listNamespaced(ctx context.Context, k *delivery.KubeClient, path string) ([]any, error) {
	cache, _ := ctx.Value(kubeListCacheKey{}).(*kubeListCache)
	if cache != nil {
		cache.mu.Lock()
		cached, ok := cache.items[path]
		cache.mu.Unlock()
		if ok {
			return cached, nil
		}
	}
	items := []any{}
	next := ""
	for {
		query := "?limit=500"
		if next != "" {
			query += "&continue=" + url.QueryEscape(next)
		}
		page, err := k.Do(ctx, "GET", path+query, nil)
		if err != nil {
			return nil, err
		}
		items = append(items, store.Array(page["items"])...)
		if len(items) > maxCleanupListItems {
			return nil, fmt.Errorf("命名空间中的对象超过 %d 个，无法完成清理前的引用检查", maxCleanupListItems)
		}
		if next = store.String(store.Object(page["metadata"])["continue"]); next == "" {
			break
		}
	}
	if cache != nil {
		cache.mu.Lock()
		cache.items[path] = items
		cache.mu.Unlock()
	}
	return items, nil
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
	rs, err := listNamespaced(ctx, k, "/apis/apps/v1/namespaces/"+ns+"/replicasets")
	if err != nil {
		return err
	}
	for _, raw := range rs {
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
		list, e := listNamespaced(ctx, k, "/apis/networking.k8s.io/v1/namespaces/"+ns+"/ingresses")
		if e != nil {
			return e
		}
		for _, x := range list {
			ing := store.Clone(store.Object(x))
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
		sas, err := listNamespaced(ctx, k, "/api/v1/namespaces/"+ns+"/serviceaccounts")
		if err != nil {
			return err
		}
		for _, raw := range sas {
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
		list, e := listNamespaced(ctx, k, group.url)
		if e != nil {
			return e
		}
		for _, x := range list {
			o := store.Clone(store.Object(x))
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
