package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
	"sync"
	"testing"
	"time"
)

func TestEnvironmentConfigBatch(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	env, e := store.Insert(ctx, s.DB.SQL, "environments", store.Row{"code": "TEST", "name": "测试环境", "tier": "test", "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1", env); e != nil {
		t.Fatal(e)
	}
	fixtureEnvironmentRegistry(t, s, c, env)
	status, first := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(status, first)
	}
	if d := executeTest(t, s, store.Int(first["id"])); d["status"] != "success" {
		t.Fatal(d)
	}
	path := "/api/environments/" + store.String(env) + "/config-releases"
	if code, blocked, _ := call(t, s, "POST", path, store.Row{"service_ids": []any{svc}}, c, true); code != 409 || blocked["code"] != "RELEASE_PREVIEW_REQUIRED" {
		t.Fatal(code, blocked)
	}
	status, config, _ := call(t, s, "POST", "/api/config-sets", store.Row{"scope_type": "environment", "scope_id": env, "kind": "env", "name": "batch", "entries": []any{store.Row{"key": "BATCH", "value": "enabled"}}}, c, true)
	if status != 200 {
		t.Fatal(status, config)
	}
	status, preview, _ := call(t, s, "GET", path+"/preview?affected=true", nil, c, false)
	items := store.Array(preview["items"])
	if status != 200 || len(items) != 1 {
		t.Fatal(status, preview)
	}
	tokens := store.Row{store.String(svc): store.Object(items[0])["preview_token"]}
	status, batch, _ := call(t, s, "POST", path, store.Row{"service_ids": []any{svc}, "preview_tokens": tokens}, c, true)
	if status != 200 {
		t.Fatal(status, batch)
	}
	s.advanceConfigReleases(ctx)
	item, e := s.DB.One(ctx, "SELECT * FROM config_release_items WHERE release_id=$1", batch["id"])
	if e != nil || item["status"] != "deploying" {
		t.Fatal(item, e)
	}
	if d := executeTest(t, s, store.Int(item["deployment_id"])); d["status"] != "success" {
		t.Fatal(d)
	}
	s.advanceConfigReleases(ctx)
	r, e := s.DB.One(ctx, "SELECT status FROM config_releases WHERE id=$1", batch["id"])
	if e != nil || r["status"] != "success" {
		t.Fatal(r, e)
	}
}

func TestLegacySecretSnapshotUsesPinnedVersion(t *testing.T) {
	s := testServer(t)
	ctx := context.Background()
	cipherA, _ := s.Box.Encrypt("old-value")
	cipherB, _ := s.Box.Encrypt("new-value")
	id, e := store.Insert(ctx, s.DB.SQL, "config_sets", store.Row{"scope_type": "platform", "scope_id": 0, "kind": "secret_env", "name": "secret-env", "created_at": now(), "updated_at": now()})
	if e != nil {
		t.Fatal(e)
	}
	for i, cipher := range []string{cipherA, cipherB} {
		vid, e := store.Insert(ctx, s.DB.SQL, "config_set_versions", store.Row{"config_set_id": id, "number": i + 1, "entries": store.JSON([]any{store.Row{"key": "PASSWORD", "ciphertext": cipher}}), "checksum": "test", "created_at": now()})
		if e != nil {
			t.Fatal(e)
		}
		store.Update(ctx, s.DB.SQL, "config_sets", id, store.Row{"current_version_id": vid})
	}
	objects, e := s.restoreLegacySnapshot(ctx, []store.Row{{"apiVersion": "v1", "kind": "Secret", "metadata": store.Row{"name": "orders-secrets"}, "data": store.Row{"PASSWORD": "masked"}}}, store.Row{"config": []any{store.Row{"set_id": id, "version": 1}}})
	if e != nil {
		t.Fatal(e)
	}
	actual, e := s.materialize(ctx, objects[0])
	if e != nil {
		t.Fatal(e)
	}
	raw, e := base64.StdEncoding.DecodeString(store.String(store.Object(actual["data"])["PASSWORD"]))
	if e != nil || string(raw) != "old-value" {
		t.Fatal("历史快照读入了新配置", string(raw), e)
	}
}

func TestBuildUploadAndWorker(t *testing.T) {
	s, _, _, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	_, e := s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,namespace) VALUES(1,'team')")
	if e != nil {
		t.Fatal(e)
	}
	fake := filepath.Join(t.TempDir(), "docker")
	if e = os.WriteFile(fake, []byte("#!/bin/sh\ncase \"$DOCKER_CONFIG\" in \"$PWD\"/*) exit 4;; esac\ntest -f \"$DOCKER_CONFIG/config.json\" || exit 5\ncase \"$1\" in login) read -r password;; build) test -f Dockerfile && test -f files/orders.jar;; image) echo linux/amd64;; tag) true;; push) echo digest: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa;; *) exit 2;; esac\n"), 0755); e != nil {
		t.Fatal(e)
	}
	s.Config.Build.DockerBinary = fake
	s.Config.Build.TimeoutSeconds = 30
	s.Config.Build.MaxUploadMB = 1
	s.Config.Build.MaxConcurrent = 1
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	writer.WriteField("app_id", "1")
	writer.WriteField("mode", "incremental")
	file, _ := writer.CreateFormFile("files", "orders.jar")
	file.Write([]byte("test build artifact"))
	writer.Close()
	r := httptest.NewRequest("POST", "/api/builds", &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var result store.Row
	json.Unmarshal(w.Body.Bytes(), &result)
	id := store.Int(result["id"])
	job, e := s.claimBuild(ctx)
	if e != nil || job == nil || store.Int(job["id"]) != id {
		t.Fatal("未领取上传任务", e)
	}
	appSnapshot := store.Object(job["app_snapshot"])
	appSnapshot["push_latest"] = true
	job["app_snapshot"] = store.JSON(appSnapshot)
	s.executeBuild(ctx, job)
	done, e := s.DB.One(ctx, "SELECT * FROM jobs WHERE id=$1", id)
	if e != nil || done["status"] != "success" {
		t.Fatal(done, e)
	}
	if _, e = os.Stat(filepath.Join(s.Config.DataDir, "jobs", store.String(id), "docker-config")); !os.IsNotExist(e) {
		t.Fatal("构建临时认证目录没有清除")
	}
}

func deploymentFixture(t *testing.T, rejectDryRun bool, interceptors ...func(http.ResponseWriter, *http.Request) bool) (*Server, int64, int64, *http.Cookie, func() int) {
	t.Helper()
	return deploymentFixtureOnRegistry(t, rejectDryRun, nil, interceptors...)
}

func deploymentFixtureOnRegistry(t *testing.T, rejectDryRun bool, registryOverride func(http.ResponseWriter, *http.Request) bool, interceptors ...func(http.ResponseWriter, *http.Request) bool) (*Server, int64, int64, *http.Cookie, func() int) {
	t.Helper()
	s := testServer(t)
	ctx := context.Background()
	digest := "sha256:" + strings.Repeat("a", 64)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if registryOverride != nil && registryOverride(w, r) {
			return
		}
		w.Header().Set("Docker-Content-Digest", digest)
		if strings.Contains(r.URL.Path, "/manifests/") {
			write(w, 200, store.Row{"config": store.Row{"digest": "sha256:config"}, "layers": []any{}})
		} else if strings.Contains(r.URL.Path, "/blobs/") {
			write(w, 200, store.Row{"architecture": "amd64", "os": "linux"})
		} else {
			write(w, 200, store.Row{"tags": []any{"1.0.0"}})
		}
	}))
	t.Cleanup(registry.Close)
	s.Config.Registry.Server = registry.URL
	s.Config.Registry.Insecure = true
	var mu sync.Mutex
	objects := map[string]store.Row{}
	writes := 0
	kube := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		for _, intercept := range interceptors {
			if intercept(w, r) {
				return
			}
		}
		if r.Method == "GET" {
			if r.URL.Path == "/apis/metrics.k8s.io" {
				write(w, 200, store.Row{"preferredVersion": store.Row{"groupVersion": "metrics.k8s.io/v1beta1"}})
				return
			}
			if r.URL.Path == "/apis/metrics.k8s.io/v1beta1" {
				write(w, 200, store.Row{"resources": []any{store.Row{"name": "pods"}}})
				return
			}
			if strings.HasSuffix(r.URL.Path, "/secrets/default-secret") {
				write(w, 200, store.Row{"kind": "Secret", "type": "kubernetes.io/dockerconfigjson", "data": store.Row{".dockerconfigjson": "e30="}})
				return
			}
			if obj := objects[r.URL.Path]; obj != nil {
				write(w, 200, obj)
			} else {
				write(w, 404, store.Row{"reason": "NotFound"})
			}
			return
		}
		if r.Method == "PATCH" {
			var obj store.Row
			if e := json.NewDecoder(r.Body).Decode(&obj); e != nil {
				t.Error(e)
				return
			}
			if rejectDryRun && r.URL.Query().Get("dryRun") == "All" && obj["kind"] == "Service" {
				write(w, 422, store.Row{"reason": "Invalid"})
				return
			}
			if strings.Contains(store.JSON(obj), "enc:v2:") || obj["x-swr-secret-entries"] != nil {
				t.Error("密文或内部引用不能发送到集群")
			}
			previous := objects[r.URL.Path]
			meta := store.Object(obj["metadata"])
			oldMeta := store.Object(previous["metadata"])
			if rv := store.String(meta["resourceVersion"]); rv != "" && rv != store.String(oldMeta["resourceVersion"]) {
				write(w, 409, store.Row{"reason": "Conflict"})
				return
			}
			if previous != nil && r.Header.Get("Content-Type") == "application/strategic-merge-patch+json" {
				desired := obj
				obj = store.Clone(previous)
				patchTemplate := store.Object(store.Object(desired["spec"])["template"])
				template := store.Object(store.Object(obj["spec"])["template"])
				template["metadata"] = delivery.Merge(store.Object(template["metadata"]), store.Object(patchTemplate["metadata"]))
				for _, raw := range store.Array(podSpec(desired)["containers"]) {
					patch := store.Object(raw)
					c := targetContainer(obj, store.String(patch["name"]))
					c["image"] = patch["image"]
				}
				meta = store.Object(obj["metadata"])
			}
			if uid := store.String(oldMeta["uid"]); uid != "" {
				meta["uid"] = uid
			} else if meta["uid"] == nil {
				meta["uid"] = "test-uid"
			}
			generation := store.Int(oldMeta["generation"])
			if store.Digest(previous["spec"]) != store.Digest(obj["spec"]) {
				generation++
			}
			meta["generation"] = generation
			meta["resourceVersion"] = fmt.Sprint(writes + 1)
			obj["metadata"] = meta
			if obj["kind"] == "Deployment" {
				obj["status"] = store.Row{"observedGeneration": generation, "updatedReplicas": 1, "availableReplicas": 1}
			}
			if r.URL.Query().Get("dryRun") != "All" {
				writes++
				objects[r.URL.Path] = obj
			}
			write(w, 200, obj)
			return
		}
		if r.Method == "DELETE" {
			if r.URL.Query().Get("dryRun") != "All" {
				writes++
				delete(objects, r.URL.Path)
			}
			write(w, 200, store.Row{"kind": "Status", "status": "Success"})
			return
		}
		write(w, 200, store.Row{})
	}))
	t.Cleanup(kube.Close)
	insert := func(table string, row store.Row) int64 {
		id, e := store.Insert(ctx, s.DB.SQL, table, row)
		if e != nil {
			t.Fatal(table, e)
		}
		return id
	}
	cipher, e := s.Box.Encrypt(store.JSON(store.Row{"token": "test-token", "insecure_skip_tls_verify": true}))
	if e != nil {
		t.Fatal(e)
	}
	cluster := insert("clusters", store.Row{"name": "test-cluster", "auth_type": "sa_token", "server": kube.URL, "credential_encrypted": cipher, "created_at": now(), "updated_at": now()})
	ns := insert("namespaces", store.Row{"name": "orders-test", "cluster_id": cluster, "tier": "test", "policy_json": `{"require_approval":false}`, "created_at": now(), "updated_at": now()})
	_, e = s.DB.Exec(ctx, "INSERT INTO environment_profiles(namespace_id,profile,updated_at) VALUES($1,$2,CURRENT_TIMESTAMP)", ns, store.JSON(delivery.Defaults.Profile))
	if e != nil {
		t.Fatal(e)
	}
	app := insert("apps", store.Row{"name": "orders", "project_id": 1, "data": `{"repository":"orders","organization":"team"}`, "created_at": now(), "updated_at": now()})
	_, e = s.DB.Exec(ctx, "INSERT INTO project_namespaces(project_id,namespace_id,created_at) VALUES(1,$1,CURRENT_TIMESTAMP)", ns)
	if e != nil {
		t.Fatal(e)
	}
	svc := insert("services", store.Row{"name": "orders", "project_id": 1, "namespace_id": ns, "app_id": app, "created_at": now(), "updated_at": now()})
	revision := insert("service_revisions", store.Row{"service_id": svc, "number": 1, "spec_json": store.JSON(delivery.Defaults.Spec), "created_at": now()})
	if e = store.Update(ctx, s.DB.SQL, "services", svc, store.Row{"current_revision_id": revision}); e != nil {
		t.Fatal(e)
	}
	job := insert("jobs", store.Row{"project_id": 1, "app_id": app, "status": "success", "image": strings.TrimPrefix(registry.URL, "http://") + "/team/orders:1.0.0", "digest": digest, "created_at": now()})
	return s, svc, job, loginTest(t, s), func() int { mu.Lock(); defer mu.Unlock(); return writes }
}

func TestDisablingHPARemovesOnlyOwnedScaler(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	ctx := context.Background()
	service, e := s.service(ctx, svc)
	if e != nil {
		t.Fatal(e)
	}
	nid := store.Int(service["namespace_id"])
	if _, e = s.DB.Exec(ctx, "UPDATE namespaces SET policy_json=$1 WHERE id=$2", `{"require_approval":false,"hpa_enabled":true}`, nid); e != nil {
		t.Fatal(e)
	}
	revision := store.Int(service["current_revision_id"])
	spec := delivery.Merge(delivery.Defaults.Spec, store.Row{"hpa": store.Row{"enabled": true}})
	if e = store.Update(ctx, s.DB.SQL, "service_revisions", revision, store.Row{"spec_json": store.JSON(spec)}); e != nil {
		t.Fatal(e)
	}
	status, first := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(status, first)
	}
	if d := executeTest(t, s, store.Int(first["id"])); d["status"] != "success" {
		t.Fatal(d)
	}
	if e = store.Update(ctx, s.DB.SQL, "service_revisions", revision, store.Row{"spec_json": store.JSON(delivery.Defaults.Spec)}); e != nil {
		t.Fatal(e)
	}
	plan := snapshotTestPlan(t, s, svc, job, c)
	code, second := submitPlanTest(s, svc, job, c, plan["preview_token"], "disable-hpa")
	if code != 200 {
		t.Fatal(code, second)
	}
	if d := executeTest(t, s, store.Int(second["id"])); d["status"] != "success" {
		t.Fatal(d)
	}
	ns, e := s.get(ctx, "namespaces", nid)
	if e != nil {
		t.Fatal(e)
	}
	k, e := s.kubeForCluster(ctx, store.Int(ns["cluster_id"]))
	if e != nil {
		t.Fatal(e)
	}
	_, e = k.Do(ctx, "GET", "/apis/autoscaling/v2/namespaces/orders-test/horizontalpodautoscalers/orders-app", nil)
	if ke, ok := e.(*delivery.KubeError); !ok || ke.Status != 404 {
		t.Fatal("停用后 HPA 应已删除", e)
	}
}
func snapshotTestPlan(t *testing.T, s *Server, svc, job int64, cookie *http.Cookie) store.Row {
	t.Helper()
	code, plan, _ := call(t, s, "GET", "/api/services/"+store.String(svc)+"/release-target?job_id="+store.String(job), nil, cookie, false)
	if code != 200 || !store.Bool(plan["ready"]) {
		t.Fatalf("预览失败 %d %v", code, plan)
	}
	return plan
}

func submitTest(t *testing.T, s *Server, svc, job int64, c *http.Cookie) (int, store.Row) {
	t.Helper()
	plan := snapshotTestPlan(t, s, svc, job, c)
	return submitPlanTest(s, svc, job, c, plan["preview_token"], "test-operation-001")
}

func submitPlanTest(s *Server, svc, job int64, c *http.Cookie, token any, key string) (int, store.Row) {
	body := store.Row{"job_id": job}
	if token != nil {
		body["preview_token"] = token
	}
	r := httptest.NewRequest("POST", "/api/services/"+store.String(svc)+"/deployments", strings.NewReader(store.JSON(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Header.Set("Idempotency-Key", key)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var result store.Row
	json.Unmarshal(w.Body.Bytes(), &result)
	return w.Code, result
}
func executeTest(t *testing.T, s *Server, id int64) store.Row {
	t.Helper()
	ctx := context.Background()
	if _, e := s.DB.Exec(ctx, "UPDATE deployments SET status='applying',lease_owner=$1,fencing_token=COALESCE(fencing_token,0)+1,lease_until=$2 WHERE id=$3", s.WorkerID, time.Now().Add(time.Minute), id); e != nil {
		t.Fatal(e)
	}
	d, e := s.DB.One(ctx, "SELECT * FROM deployments WHERE id=$1", id)
	if e != nil {
		t.Fatal(e)
	}
	s.executeDeployment(ctx, d)
	d, e = s.DB.One(ctx, "SELECT * FROM deployments WHERE id=$1", id)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func TestManagedReleaseAndIdempotency(t *testing.T) {
	s, svc, job, c, writes := deploymentFixture(t, false)
	status, result := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(status, result)
	}
	status, again := submitTest(t, s, svc, job, c)
	if status != 200 || again["id"] != result["id"] {
		t.Fatal("幂等请求创建了不同任务", status, again)
	}
	d := executeTest(t, s, store.Int(result["id"]))
	if d["status"] != "success" {
		t.Fatal(d["status"], d["error"])
	}
	if writes() < 3 {
		t.Fatal("未执行真实对象下发流程")
	}
}
func TestDryRunFailureWritesNothing(t *testing.T) {
	s, svc, job, c, writes := deploymentFixture(t, true)
	status, result := submitTest(t, s, svc, job, c)
	if status != 200 {
		t.Fatal(status, result)
	}
	d := executeTest(t, s, store.Int(result["id"]))
	if d["status"] != "failed" || writes() != 0 {
		t.Fatal("预检失败不能写入任何对象", d["status"], writes())
	}
}
func TestRequesterCannotApproveOwnRelease(t *testing.T) {
	s, svc, job, c, _ := deploymentFixture(t, false)
	_, e := s.DB.Exec(context.Background(), "UPDATE namespaces SET policy_json=$1", `{"require_approval":true}`)
	if e != nil {
		t.Fatal(e)
	}
	status, result := submitTest(t, s, svc, job, c)
	if status != 200 || result["status"] != "pending_approval" {
		t.Fatal(status, result)
	}
	status, _, _ = call(t, s, "POST", "/api/deployments/"+store.String(result["id"])+"/approve", store.Row{}, c, true)
	if status != 403 {
		t.Fatal("发起人审批自己未被拒绝", status)
	}
}
