package build

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/store"
)

func TestRegistryTimeAndVersionCandidates(t *testing.T) {
	versions := []string{"release-20250401.8", "release-20250401.9", "z9999", "latest"}
	tags, err := OrderedTags(store.Row{"tag_template": "release-{date}.{seq}"}, versions)
	if err != nil || !slices.Equal(tags, []string{"release-20250401.9", "release-20250401.8", "latest", "z9999"}) {
		t.Fatal(tags, err)
	}
	if !VersionLess("v1-x", "v1.0") || !VersionLess("v99999999999999999999", "v100000000000000000000") || NextTag("v99999999999999999999", false) != "v100000000000000000000" {
		t.Fatal("数字元组或长版本号错误")
	}
	tag, err := TemplateTag("v{seq}", []string{"v999999999999999999999"}, "20261124")
	if err != nil || tag != "v1000000000000000000000" {
		t.Fatal(tag, err)
	}
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/app/tags/list":
			fmt.Fprint(w, `{"tags":["8","9","10","latest"]}`)
		case "/v2/team/app/manifests/8":
			http.NotFound(w, r)
		case "/v2/team/app/manifests/9", "/v2/team/app/manifests/10":
			fmt.Fprintf(w, `{"layers":[],"config":{"digest":%q}}`, strings.TrimPrefix(r.URL.Path, "/v2/team/app/manifests/"))
		case "/v2/team/app/blobs/9":
			fmt.Fprint(w, `{"created":"2026-06-02 08:00:00.123+0900"}`)
		case "/v2/team/app/blobs/10":
			fmt.Fprint(w, `{"created":"2026-06-01T01:00:00"}`)
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer reg.Close()
	client := NewRegistry(config.RegistryConfig{Server: reg.URL})
	plan, err := PlanVersion(t.Context(), client, store.Row{"repository": "app", "latest_strategy": "time"}, "team", "full", "", nil)
	if err != nil || plan["latest"] != "9" || plan["new_tag"] != "11" {
		t.Fatal(plan, err)
	}
	if _, err = Plan(t.Context(), client, store.Row{"repository": "app"}, "team", "full", "12", "absent"); err == nil {
		t.Fatal("显式基线必须存在")
	}
}

func TestRegistryLegacyManifestAndNestedIndex(t *testing.T) {
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/app/manifests/legacy":
			fmt.Fprint(w, `{"schemaVersion":1,"fsLayers":[{},{}],"architecture":"x86_64"}`)
		case "/v2/team/app/manifests/tag":
			fmt.Fprint(w, `{"manifests":[{"digest":"nested","mediaType":"application/vnd.oci.image.index.v1+json"}]}`)
		case "/v2/team/app/manifests/nested":
			fmt.Fprint(w, `{"manifests":[{"digest":"attestation","platform":{"os":"unknown","architecture":"unknown"}},{"digest":"child","platform":{"os":"linux","architecture":"aarch64"}}]}`)
		case "/v2/team/app/manifests/child":
			fmt.Fprint(w, `{"layers":[{"size":4},{"size":7}],"config":{"digest":"cfg"}}`)
		case "/v2/team/app/blobs/cfg":
			fmt.Fprint(w, `{"architecture":"aarch64","os":"linux","config":{"Labels":{"swr-builder.job":"7","ignore":"x"}}}`)
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer reg.Close()
	client := NewRegistry(config.RegistryConfig{Server: reg.URL})
	info, err := client.Info(t.Context(), "team/app", "tag", "linux/arm64/v8")
	if err != nil || info["digest"] == info["platform_digest"] || info["multi_arch"] != true || info["architecture"] != "arm64" || info["size"] != int64(11) || store.JSON(info["labels"]) != `{"swr-builder.job":"7"}` {
		t.Fatal(info, err)
	}
	info, err = client.Info(t.Context(), "team/app", "legacy", "")
	if err != nil || info["layers"] != 2 || info["architecture"] != "amd64" {
		t.Fatal(info, err)
	}
}

func TestRegistryNameUnknownAndPlainOriginBearer(t *testing.T) {
	var reg *httptest.Server
	var tokens atomic.Int32
	reg = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			tokens.Add(1)
			if r.URL.Query().Get("scope") != "repository:team/app:pull" {
				t.Errorf("scope %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"token":"qa"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer qa" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+reg.URL+`/auth"`)
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(400)
		fmt.Fprint(w, `{"errors":[{"code":"NAME_UNKNOWN"}]}`)
	}))
	defer reg.Close()
	tags, err := NewRegistry(config.RegistryConfig{Server: reg.URL}).Tags(context.Background(), "team/app")
	if err != nil || len(tags) != 0 || tokens.Load() != 1 {
		t.Fatal(tags, err)
	}
}
