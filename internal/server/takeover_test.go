package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestTakeoverImageMatchesContainerRuntimeConfigDigest(t *testing.T) {
	index := "sha256:" + strings.Repeat("a", 64)
	platform := "sha256:" + strings.Repeat("b", 64)
	runtime := "sha256:" + strings.Repeat("c", 64)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/app/manifests/1.0.0", "/v2/team/app/manifests/" + index:
			w.Header().Set("Docker-Content-Digest", index)
			write(w, 200, store.Row{"manifests": []any{store.Row{"digest": platform, "platform": store.Row{"os": "linux", "architecture": "amd64"}}}})
		case "/v2/team/app/manifests/" + platform:
			w.Header().Set("Docker-Content-Digest", platform)
			write(w, 200, store.Row{"config": store.Row{"digest": runtime}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer registry.Close()
	cfg := liveSettings{}
	cfg.Registry.Server = registry.URL
	server := Server{}
	repo := strings.TrimPrefix(registry.URL, "http://") + "/team/app"
	app := store.Row{"data": store.Row{"repository": "app", "organization": "team"}}
	for _, image := range []string{repo + ":1.0.0", repo + ":1.0.0@" + index} {
		for _, id := range []string{index, platform, runtime} {
			got, err := server.verifyTakeoverImage(context.Background(), image, id, cfg, app)
			if err != nil || got != index {
				t.Fatalf("running image digest %q: got %q, %v", id, got, err)
			}
		}
	}
	if _, err := server.verifyTakeoverImage(context.Background(), repo+":1.0.0", "sha256:"+strings.Repeat("f", 64), cfg, app); err == nil {
		t.Fatal("accepted an unrelated runtime image")
	}
	if _, err := server.verifyTakeoverImage(context.Background(), repo+"-other:1.0.0", runtime, cfg, app); err == nil {
		t.Fatal("accepted a different project repository")
	}
}

func TestTakeoverChecksRunningImageEvenForDigestPinnedTemplate(t *testing.T) {
	manifest := "sha256:" + strings.Repeat("a", 64)
	runtime := "sha256:" + strings.Repeat("b", 64)
	image := "registry.invalid/team/app@" + manifest
	work := store.Row{"spec": store.Row{"template": store.Row{"spec": store.Row{"containers": []any{store.Row{"name": "selected", "image": image}}}}}}
	pod := store.Row{"status": store.Row{"containerStatuses": []any{store.Row{"name": "selected", "imageID": "containerd://" + runtime, "state": store.Row{"running": store.Row{}}}}}}
	gotImage, gotRuntime, err := liveContainerDigest(work, []any{pod}, "selected")
	if err != nil || gotImage != image || gotRuntime != runtime {
		t.Fatalf("got %q %q %v", gotImage, gotRuntime, err)
	}
	for _, pods := range [][]any{nil, {pod, store.Row{}}} {
		if _, _, err := liveContainerDigest(work, pods, "selected"); err == nil {
			t.Fatal("accepted rollout without a running image in every active Pod")
		}
	}
}

func TestTakeoverChangesOnlyObjectOwnership(t *testing.T) {
	original := store.Row{"kind": "Deployment", "metadata": store.Row{"name": "sample", "labels": store.Row{"existing": "preserved"}}, "spec": store.Row{"template": store.Row{"metadata": store.Row{"labels": store.Row{"app": "sample"}}}}}
	objects, changes := takeoverObjects([]any{original}, int64(22))
	if !reflect.DeepEqual(store.Object(objects[0]["spec"]), store.Object(store.Clone(original)["spec"])) {
		t.Fatal("takeover modifies the Pod template")
	}
	if len(store.Array(changes[0])) != 2 || len(store.Object(store.Object(original["metadata"])["labels"])) != 1 {
		t.Fatalf("expected two ownership changes without mutating the source, got %v", changes)
	}
	_, unchanged := takeoverObjects([]any{objects[0]}, int64(22))
	if len(store.Array(unchanged[0])) != 0 {
		t.Fatalf("expected no changes for the same owner, got %v", unchanged)
	}
}

func TestTakeoverBaselineUsesPostAdoptionBinding(t *testing.T) {
	spec := store.Row{"container": store.Row{"name": "app"}}
	svc := store.Row{"id": 7, "environment_bound": false, "spec": store.Row{}}
	candidate, bound := takeoverCandidate(svc, store.Row{"environment_id": 3}, spec)
	if !bound || !store.Bool(candidate["environment_bound"]) || !reflect.DeepEqual(candidate["spec"], spec) {
		t.Fatal("namespace in an environment must render the baseline as environment-bound", candidate)
	}
	if store.Bool(svc["environment_bound"]) || len(store.Object(svc["spec"])) != 0 {
		t.Fatal("source service row must not be mutated", svc)
	}
	if _, bound = takeoverCandidate(svc, store.Row{}, spec); bound {
		t.Fatal("namespace outside environments keeps the service setting")
	}
	if _, bound = takeoverCandidate(store.Row{"environment_bound": true}, store.Row{}, spec); !bound {
		t.Fatal("already bound service stays bound")
	}
}

func TestNativeDeltaKeepsSameVolumeSubPathMounts(t *testing.T) {
	mount := func(name, path string, extra ...any) any {
		m := map[string]any{"name": name, "mountPath": path}
		for i := 0; i+1 < len(extra); i += 2 {
			m[extra[i].(string)] = extra[i+1]
		}
		return m
	}
	original := []any{mount("cfg", "/app/application.properties", "subPath", "application.properties"), mount("cfg", "/app/logback.xml", "subPath", "logback.xml"), mount("data", "/data")}
	before := []any{mount("cfg", "/app/application.properties", "subPath", "application.properties")}
	after := []any{mount("cfg", "/app/application.properties", "subPath", "application.properties", "readOnly", true), mount("logs", "/logs")}
	got := nativeDelta(original, before, after)
	want := []any{mount("cfg", "/app/application.properties", "subPath", "application.properties", "readOnly", true), mount("cfg", "/app/logback.xml", "subPath", "logback.xml"), mount("data", "/data"), mount("logs", "/logs")}
	if store.JSON(got) != store.JSON(want) {
		t.Fatalf("subPath mounts of the same volume must survive: %v", got)
	}
	// 无名 Service 端口按端口号与协议合并，原对象中的 nodePort 与平台未建模的端口保留。
	ports := nativeDelta(
		[]any{map[string]any{"port": 80, "targetPort": 8080, "nodePort": 30080}, map[string]any{"port": 443, "targetPort": 8443}},
		[]any{map[string]any{"port": 80, "targetPort": 8080}},
		[]any{map[string]any{"port": 80, "targetPort": 9090}},
	)
	wantPorts := []any{map[string]any{"port": 80, "targetPort": 9090, "nodePort": 30080}, map[string]any{"port": 443, "targetPort": 8443}}
	if store.JSON(ports) != store.JSON(wantPorts) {
		t.Fatalf("unnamed ports must merge by number: %v", ports)
	}
	// 平台模型内部出现重复主键时无法安全合并，退回整表替换。
	dup := []any{mount("cfg", "/a"), mount("cfg", "/a", "readOnly", true)}
	if got := nativeDelta(original, before, dup); store.JSON(got) != store.JSON(dup) {
		t.Fatalf("duplicate keys must fall back to the generated list: %v", got)
	}
}
