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
