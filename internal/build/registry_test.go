package build

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"swr.local/swr-builder/internal/store"
	"sync/atomic"
	"testing"
	"time"

	"swr.local/swr-builder/internal/config"
)

func TestVersionIncrement(t *testing.T) {
	for _, c := range []struct {
		from  string
		carry bool
		want  string
	}{{"1.0.9", true, "1.1.0"}, {"1.0.9", false, "1.0.10"}, {"v01.02.03", false, "v01.02.04"}, {"1.0.9-arm64", true, "1.1.0-arm64"}, {"1.0.9-arm64", false, "1.0.10-arm64"}, {"build20.9", true, "build20.10"}} {
		if got := NextTag(c.from, c.carry); got != c.want {
			t.Fatalf("%s: %s != %s", c.from, got, c.want)
		}
	}
	if !VersionLess("1.9.0", "1.10.0") {
		t.Fatal("版本比较不能按字符串排序")
	}
	// A letter suffix marks a pre-release or variant of the same core version; numeric suffixes stay newer.
	if !VersionLess("1.0.0-rc1", "1.0.0") || VersionLess("1.0.0", "1.0.0-rc1") || !VersionLess("1.0.0-arm64", "1.0.0") ||
		!VersionLess("1.0.0-rc1", "1.0.0-rc2") || !VersionLess("1.0.0", "1.0.0-1") || !VersionLess("1.0.0-rc1", "1.0.1") {
		t.Fatal("pre-release ordering")
	}
}

func TestTemplateDate(t *testing.T) {
	got, e := TemplateTag("release-{date}.{seq}", []string{"release-20261115.9", "release-20261114.99"}, "20261115")
	if e != nil || got != "release-20261115.10" {
		t.Fatal(got, e)
	}
	// 01:30 in Beijing is still the previous day in UTC; {date} follows the platform time zone.
	if got := TemplateDate(time.Date(2026, 11, 27, 17, 30, 0, 0, time.UTC)); got != "20261128" {
		t.Fatalf("{date} must use Asia/Shanghai: %s", got)
	}
}

func TestRegistryPagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("last") == "" {
			w.Header().Set("Link", `</v2/team/app/tags/list?n=2&last=2>; rel="next"`)
			fmt.Fprint(w, `{"tags":["1","2"]}`)
		} else {
			fmt.Fprint(w, `{"tags":["2","3"]}`)
		}
	}))
	defer server.Close()
	tags, e := NewRegistry(config.RegistryConfig{Server: server.URL}).Tags(context.Background(), "team/app")
	if e != nil || strings.Join(tags, ",") != "1,2,3" {
		t.Fatal(tags, e)
	}
}

func TestRegistryRejectsForeignPagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `<https://other.invalid/v2/team/app/tags/list>; rel="next"`)
		fmt.Fprint(w, `{"tags":["1"]}`)
	}))
	defer server.Close()
	if _, e := NewRegistry(config.RegistryConfig{Server: server.URL, Username: "private-user", Password: "private-password"}).Tags(context.Background(), "team/app"); e == nil {
		t.Fatal("跨源分页不能携带仓库凭据")
	}
}

func TestRegistryMultiPlatform(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/app/manifests/1":
			fmt.Fprint(w, `{"manifests":[{"digest":"sha256:amd","platform":{"os":"linux","architecture":"amd64"}},{"digest":"sha256:arm","platform":{"os":"linux","architecture":"arm64"}}]}`)
		case "/v2/team/app/manifests/sha256:arm":
			fmt.Fprint(w, `{"config":{"digest":"sha256:config"},"layers":[]}`)
		case "/v2/team/app/blobs/sha256:config":
			fmt.Fprint(w, `{"os":"linux","architecture":"arm64"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	registry := NewRegistry(config.RegistryConfig{Server: server.URL})
	info, e := registry.Info(context.Background(), "team/app", "1", "linux/arm64")
	if e != nil || info["architecture"] != "arm64" || !strings.HasPrefix(fmt.Sprint(info["digest"]), "sha256:") {
		t.Fatal(info, e)
	}
	if _, e := registry.Info(context.Background(), "team/app", "1", "linux/s390x"); e == nil {
		t.Fatal("不能返回不匹配架构")
	}
}

func TestVersionCatalogDefersCreationTimesAndPreviewKeepsOrdering(t *testing.T) {
	var pages, reads, active, peak atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/tags/list"):
			pages.Add(1)
			fmt.Fprint(w, `{"tags":["1","2","3","4","5","6","7","8"]}`)
		case strings.Contains(req.URL.Path, "/manifests/"):
			reads.Add(1)
			n := active.Add(1)
			for old := peak.Load(); old < n && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			time.Sleep(8 * time.Millisecond)
			active.Add(-1)
			ref := strings.TrimPrefix(req.URL.Path, "/v2/team/orders/manifests/")
			fmt.Fprintf(w, `{"config":{"digest":%q},"layers":[]}`, ref)
		default:
			date := "2026-05-01T00:00:00Z"
			if strings.HasSuffix(req.URL.Path, "/3") || strings.HasSuffix(req.URL.Path, "/6") {
				date = "2026-06-01T00:00:00Z"
			}
			fmt.Fprintf(w, `{"os":"linux","architecture":"arm64","created":%q}`, date)
		}
	}))
	defer server.Close()
	client := NewRegistry(config.RegistryConfig{Server: server.URL})
	app := store.Row{"repository": "orders", "platform": "linux/arm64", "latest_strategy": "time"}
	catalog, err := VersionCatalog(t.Context(), client, app, "team", nil)
	if err != nil || len(store.Strings(catalog["tags"])) != 8 || catalog["preview_required"] != true || reads.Load() != 0 || pages.Load() != 1 {
		t.Fatalf("catalog=%v pages=%d manifests=%d error=%v", catalog, pages.Load(), reads.Load(), err)
	}
	plan, err := PlanVersion(t.Context(), client, app, "team", "full", "9", nil)
	if err != nil || plan["latest"] != "3" || reads.Load() != 8 || peak.Load() > 6 {
		t.Fatalf("preview=%v manifests=%d peak=%d error=%v", plan, reads.Load(), peak.Load(), err)
	}
}

func TestV2TagListRetriesUnsupportedPageSize(t *testing.T) {
	const path = "/v2/team/app/tags/list"
	var calls int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.RequestURI() {
		case path + "?n=1000":
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"errors":[{"code":"NAME_UNKNOWN"}]}`)
		case path:
			w.Header().Set("Link", "<"+path+"?last=1.0.0>; rel=\"next\"")
			json.NewEncoder(w).Encode(map[string][]string{"tags": {"1.0.0"}})
		case path + "?last=1.0.0":
			json.NewEncoder(w).Encode(map[string][]string{"tags": {"1.0.0", "1.0.1"}})
		default:
			t.Errorf("unexpected registry request %s", req.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	registry := NewRegistry(config.RegistryConfig{Server: srv.URL})
	registry.HTTP.Transport = srv.Client().Transport
	tags, err := registry.Tags(context.Background(), "team/app")
	if err != nil || !reflect.DeepEqual(tags, []string{"1.0.0", "1.0.1"}) || atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("tags=%v err=%v requests=%d", tags, err, atomic.LoadInt32(&calls))
	}
}

func TestV2TagListPreservesRegistryErrors(t *testing.T) {
	const path = "/v2/team/app/tags/list"
	for _, tc := range []struct {
		name      string
		status    int
		laterPage bool
		wantCalls int32
	}{
		{"permission denied", http.StatusForbidden, false, 1},
		{"rejected without page size", http.StatusBadRequest, false, 2},
		{"bad pagination cursor", http.StatusBadRequest, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				n := atomic.AddInt32(&calls, 1)
				if tc.laterPage && n == 1 {
					w.Header().Set("Link", "<"+path+"?last=1>; rel=\"next\"")
					json.NewEncoder(w).Encode(map[string][]string{"tags": {"1"}})
					return
				}
				if n == 2 && tc.laterPage && req.URL.Query().Get("last") != "1" {
					t.Errorf("lost pagination cursor in %s", req.URL.RequestURI())
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			registry := NewRegistry(config.RegistryConfig{Server: srv.URL})
			registry.HTTP.Transport = srv.Client().Transport
			tags, err := registry.Tags(context.Background(), "team/app")
			if err == nil || len(tags) != 0 || atomic.LoadInt32(&calls) != tc.wantCalls {
				t.Fatalf("tags=%v err=%v requests=%d, want error and %d requests", tags, err, atomic.LoadInt32(&calls), tc.wantCalls)
			}
		})
	}
}

func TestTagPageTimeoutRecovery(t *testing.T) {
	const path = "/v2/team/app/tags/list"
	for _, tc := range []struct {
		name  string
		calls int32
		stage string
	}{
		{"first request stalls", 3, ""},
		{"gateway timeout", 3, ""},
		{"default page stalls", 2, "第 1 页（仓库默认分页）"},
		{"continuation stalls", 2, "第 2 页"},
		{"authentication stalls", 2, registryAuth},
		{"caller deadline", 1, "第 1 页"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			var gateway *httptest.Server
			gateway = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/auth" {
					<-r.Context().Done()
					return
				}
				if r.URL.Path != path {
					t.Errorf("unexpected request path %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				q := r.URL.Query()
				switch {
				case tc.name == "authentication stalls":
					w.Header().Set("WWW-Authenticate", `Bearer realm="`+gateway.URL+`/auth"`)
					w.WriteHeader(http.StatusUnauthorized)
				case tc.name == "caller deadline", tc.name == "first request stalls" && q.Has("n"),
					tc.name == "default page stalls" && !q.Has("n"), tc.name == "continuation stalls" && q.Has("last"):
					<-r.Context().Done()
				case q.Has("n") && tc.name != "continuation stalls":
					w.WriteHeader(http.StatusGatewayTimeout)
				case !q.Has("last"):
					w.Header().Set("Link", `<?last=private-cursor>; rel="next"`)
					fmt.Fprint(w, `{"tags":["1"]}`)
				default:
					fmt.Fprint(w, `{"tags":["2","1"]}`)
				}
			}))
			defer gateway.Close()
			c := NewRegistry(config.RegistryConfig{Server: gateway.URL, TimeoutSeconds: 0.3})
			ctx := t.Context()
			if tc.name == "caller deadline" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			tags, err := c.Tags(ctx, "team/app")
			if calls.Load() != tc.calls {
				t.Fatalf("requests=%d want=%d, error=%v", calls.Load(), tc.calls, err)
			}
			if tc.stage == "" {
				if err != nil || strings.Join(tags, ",") != "1,2" {
					t.Fatalf("tags=%v error=%v", tags, err)
				}
				return
			}
			registryCode(t, err, "REGISTRY_TIMEOUT")
			if tags != nil || !strings.Contains(err.Error(), tc.stage) || !strings.Contains(err.Error(), "等待响应头") || strings.Contains(err.Error(), "private-cursor") {
				t.Fatalf("tags=%v error=%v", tags, err)
			}
		})
	}
}

func TestPlanVersionAvoidsReservedConcurrentTags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tags":["1.0.0","1.0.1"]}`)
	}))
	defer srv.Close()
	client := NewRegistry(config.RegistryConfig{Server: srv.URL})
	app := store.Row{"repository": "orders", "platform": "linux/arm64", "latest_strategy": "version", "version_increment": "carry"}
	plan, err := PlanVersion(t.Context(), client, app, "team", "full", "", []string{"1.0.2", "1.0.3"})
	if err != nil {
		t.Fatal(err)
	}
	if plan["latest"] != "1.0.1" || plan["new_tag"] != "1.0.4" {
		t.Fatalf("expected reserved tags 1.0.2 & 1.0.3 to be skipped -> 1.0.4, got %+v", plan)
	}
	if _, err := PlanVersion(t.Context(), client, app, "team", "full", "1.0.2", []string{"1.0.2"}); err == nil {
		t.Fatal("explicitly requesting an in-flight reserved tag must fail")
	}
}

func TestTimeStrategyReadsOnlyRecentVersions(t *testing.T) {
	var reads atomic.Int64
	tags := make([]string, 0, 260)
	for i := 1; i <= 260; i++ {
		tags = append(tags, fmt.Sprintf("1.0.%d", i))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/tags/list"):
			fmt.Fprintf(w, `{"tags":%s}`, store.JSON(tags))
		case strings.Contains(req.URL.Path, "/manifests/"):
			reads.Add(1)
			ref := strings.TrimPrefix(req.URL.Path, "/v2/team/orders/manifests/")
			fmt.Fprintf(w, `{"config":{"digest":%q},"layers":[]}`, ref)
		default:
			fmt.Fprint(w, `{"os":"linux","architecture":"arm64","created":"2026-05-01T00:00:00Z"}`)
		}
	}))
	defer server.Close()
	app := store.Row{"repository": "orders", "platform": "linux/arm64", "latest_strategy": "time"}
	if _, err := PlanVersion(t.Context(), NewRegistry(config.RegistryConfig{Server: server.URL}), app, "team", "full", "2.0.0", nil); err != nil {
		t.Fatal(err)
	}
	if reads.Load() > maxCreationTimeReads {
		t.Fatalf("a long tag history must not be read in full on every preview: %d manifest reads", reads.Load())
	}
}
