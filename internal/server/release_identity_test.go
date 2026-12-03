package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// Releases reference the build's version (registry/org/repo:tag), as the site workloads and the reference platform do. The digest stays
// on the record: preview, submission and execution refuse a version that now resolves to other content.
func TestReleaseImageIdentityManaged(t *testing.T) {
	originalDigest := "sha256:" + strings.Repeat("a", 64)
	updatedDigest := "sha256:" + strings.Repeat("b", 64)
	// Tag 1.0.1 and the updated digest resolve to the updated content; every other reference to the original.
	versions := map[string]string{"1.0.1": updatedDigest, updatedDigest: updatedDigest}
	handleVersion := func(w http.ResponseWriter, r *http.Request) bool {
		i := strings.LastIndex(r.URL.Path, "/manifests/")
		if i < 0 {
			return false
		}
		digest, ok := versions[r.URL.Path[i+len("/manifests/"):]]
		if !ok {
			return false
		}
		w.Header().Set("Docker-Content-Digest", digest)
		write(w, 200, store.Row{"config": store.Row{"digest": "sha256:config"}, "layers": []any{}})
		return true
	}
	s, svc, job, cookie, writes := deploymentFixtureOnRegistry(t, false, handleVersion)
	ctx := t.Context()
	artifact, err := s.DB.One(ctx, "SELECT app_id,image,digest FROM jobs WHERE id=$1", job)
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := immutableImageReference(store.String(artifact["image"]))
	newBuild := func(tag, digest string) int64 {
		t.Helper()
		id, err := store.Insert(ctx, s.DB.SQL, "jobs", store.Row{
			"project_id": 1, "app_id": artifact["app_id"], "status": "success",
			"image": repo + ":" + tag, "new_tag": tag, "digest": digest, "created_at": now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	deploy := func(job int64, key, effect string, imageChanged *bool) store.Row {
		t.Helper()
		plan := snapshotTestPlan(t, s, svc, job, cookie)
		if plan["release_effect"] != effect || imageChanged != nil && plan["image_changed"] != *imageChanged {
			t.Fatalf("%s 预览现场镜像和对象判断有误：%v", key, plan)
		}
		status, submission := submitPlanTest(s, svc, job, cookie, plan["preview_token"], key)
		if status != 200 {
			t.Fatal(status, submission)
		}
		d := executeTest(t, s, store.Int(submission["id"]))
		if d["status"] != "success" {
			t.Fatal(d["status"], d["error"])
		}
		return d
	}
	changed, same := true, false
	first := deploy(job, "identity-initial", releaseEffectUpdate, nil)
	if first["image"] != artifact["image"] || first["digest"] != originalDigest || strings.Contains(store.String(first["image"]), "@") {
		t.Fatal("发布应写入镜像版本并记录摘要", first["image"], first["digest"])
	}

	before := writes()
	again := deploy(job, "identity-same-version", releaseEffectNoChange, &same)
	if writes() != before {
		t.Fatalf("同一版本重复发布写入了 %d 个对象", writes()-before)
	}
	status, detail, _ := call(t, s, "GET", fmt.Sprintf("/api/deployments/%d", store.Int(again["id"])), nil, cookie, false)
	plan := store.Object(detail["release_plan"])
	steps := store.Array(plan["steps"])
	if status != 200 || plan["release_effect"] != releaseEffectNoChange || len(steps) != 4 {
		t.Fatal(status, plan)
	}
	for _, raw := range steps {
		step := store.Object(raw)
		if step["action"] != "observe" || step["state"] != "unchanged" || step["uid"] == "" {
			t.Fatal(step)
		}
	}

	newer := newBuild("1.0.1", updatedDigest)
	second := deploy(newer, "identity-new-version", releaseEffectUpdate, &changed)
	if second["image"] != repo+":1.0.1" || second["digest"] != updatedDigest {
		t.Fatal(second["image"], second["digest"])
	}

	// A record whose version now resolves to other content (the tag was pushed again) cannot be released.
	repushed := newBuild("1.0.0", updatedDigest)
	code, stale, _ := call(t, s, "GET", fmt.Sprintf("/api/services/%d/release-target?job_id=%d", svc, repushed), nil, cookie, false)
	if code != 200 || stale["ready"] == true || !strings.Contains(store.String(stale["message"]), "已指向其他镜像") {
		t.Fatal("版本被覆盖的构建不应通过预检", code, stale)
	}
	if status, result := submitPlanTest(s, svc, repushed, cookie, "", "identity-repushed"); status < 400 {
		t.Fatal("版本被覆盖的构建不应提交成功", status, result)
	}

	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	spec := delivery.Merge(delivery.Defaults.Spec, store.Row{"container": store.Row{"env": []any{store.Row{"name": "USER_FLAG", "value": "yes"}}}})
	if err := store.Update(ctx, s.DB.SQL, "service_revisions", store.Int(service["current_revision_id"]), store.Row{"spec_json": store.JSON(spec)}); err != nil {
		t.Fatal(err)
	}
	before = writes()
	fourth := deploy(newer, "identity-same-image-new-config", releaseEffectUpdate, &same)
	if writes() <= before {
		t.Fatal("有效配置发生变化，但没有更新集群")
	}
	objects, _, err := s.readReleaseManifest(ctx, store.Int(fourth["id"]))
	if err != nil || !strings.Contains(store.JSON(objects), "USER_FLAG") {
		t.Fatal("发布清单缺少配置更新", err)
	}

	ns, err := s.get(ctx, "namespaces", store.Int(service["namespace_id"]))
	if err != nil {
		t.Fatal(err)
	}
	k, err := s.kubeForNamespace(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	var workload store.Row
	for _, obj := range objects {
		if delivery.IsWorkload(obj["kind"]) {
			workload = obj
		}
	}
	preview := snapshotTestPlan(t, s, svc, newer, cookie)
	if preview["release_effect"] != releaseEffectNoChange || workload == nil {
		t.Fatal(preview)
	}
	status, submission := submitPlanTest(s, svc, newer, cookie, preview["preview_token"], "identity-drift-after-submit")
	if status != 200 {
		t.Fatal(status, submission)
	}
	live, err := k.ReadObject(ctx, workload)
	if err != nil {
		t.Fatal(err)
	}
	targetContainer(live, "orders")["env"] = []any{}
	path, err := delivery.ObjectPath(live)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Do(ctx, http.MethodPatch, path, live); err != nil {
		t.Fatal(err)
	}
	before = writes()
	fifth := executeTest(t, s, store.Int(submission["id"]))
	if fifth["status"] != "success" || writes() <= before {
		t.Fatal(fifth["status"], fifth["error"], writes()-before)
	}
	live, err = k.ReadObject(ctx, workload)
	if err != nil || !strings.Contains(store.JSON(live), "USER_FLAG") {
		t.Fatal("提交后发生的漂移未恢复", err)
	}
}

func TestReleaseImageIdentityImageOnly(t *testing.T) {
	s, svc, job, cookie, writes := deploymentFixture(t, false)
	ctx := t.Context()
	service, err := s.service(ctx, svc)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := s.DB.One(ctx, "SELECT app_id,image,digest FROM jobs WHERE id=$1", job)
	if err != nil {
		t.Fatal(err)
	}
	repo, _ := immutableImageReference(store.String(artifact["image"]))
	ns, err := s.get(ctx, "namespaces", store.Int(service["namespace_id"]))
	if err != nil {
		t.Fatal(err)
	}
	k, err := s.kubeForNamespace(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	target := store.Row{"kind": "Deployment", "name": "existing", "container": "unit", "uid": "external-uid"}
	spec := store.Row{"mode": "image_only", "target": target}
	if err := store.Update(ctx, s.DB.SQL, "service_revisions", store.Int(service["current_revision_id"]), store.Row{"spec_json": store.JSON(spec)}); err != nil {
		t.Fatal(err)
	}
	image := store.String(artifact["image"])
	obj := imageOnlyObject(service, ns, target, repo+":0.9.0")
	delete(obj, "x-swr-image-only")
	delete(store.Object(obj["metadata"]), "labels")
	podSpec(obj)["containers"] = []any{store.Row{"name": "unit", "image": repo + ":0.9.0"}, store.Row{"name": "sidecar", "image": "images.test/team/sidecar:keep"}}
	store.Object(obj["spec"])["replicas"] = 1
	path, err := delivery.ObjectPath(obj)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Do(ctx, http.MethodPatch, path, obj); err != nil {
		t.Fatal(err)
	}
	deploy := func(job int64, key, effect string) store.Row {
		t.Helper()
		plan := snapshotTestPlan(t, s, svc, job, cookie)
		if plan["release_effect"] != effect {
			t.Fatalf("%s 预览现场镜像和对象判断有误：%v", key, plan)
		}
		status, result := submitPlanTest(s, svc, job, cookie, plan["preview_token"], key)
		if status != 200 {
			t.Fatal(status, result)
		}
		current := executeTest(t, s, store.Int(result["id"]))
		if current["status"] != "success" {
			t.Fatal(current["status"], current["error"])
		}
		return current
	}
	first := deploy(job, "identity-external-version", releaseEffectUpdate)
	live, err := k.ReadObject(ctx, obj)
	if err != nil || targetContainer(live, "unit")["image"] != image ||
		targetContainer(live, "sidecar")["image"] != "images.test/team/sidecar:keep" ||
		store.Object(live["metadata"])["uid"] != target["uid"] || writes() != 2 {
		t.Fatal(live, writes(), err)
	}
	second := deploy(job, "identity-external-same-version", releaseEffectNoChange)
	if first["image"] != second["image"] || second["id"] == first["id"] || writes() != 2 {
		t.Fatal(first["image"], second["image"], writes())
	}
}
