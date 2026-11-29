package build

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"swr.local/swr-builder/internal/config"
)

func registryCode(t *testing.T, err error, code string) {
	t.Helper()
	var problem *RegistryError
	if !errors.As(err, &problem) || problem.Code != code {
		t.Fatalf("需要 %s，收到 %v", code, err)
	}
}

func registryTestCA(server *httptest.Server) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
}

func TestRegistryPingTLSAndEmptyResponse(t *testing.T) {
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/" || r.Header.Get("Authorization") != "" {
			t.Error("公开探测应匿名访问 /v2/")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fixture.Close()
	c := config.RegistryConfig{Server: fixture.URL, Username: "fixture-user", Password: "fixture-password"}
	_, err := NewRegistry(c).Ping(t.Context())
	registryCode(t, err, "REGISTRY_TLS")
	c.InsecureSkipTLSVerify = true
	if authenticated, err := NewRegistry(c).Ping(t.Context()); err != nil || authenticated {
		t.Fatalf("显式跳过应支持 HTTPS 空成功响应和匿名访问，收到 %t %v", authenticated, err)
	}
	c.InsecureSkipTLSVerify, c.CAPEM = false, registryTestCA(fixture)
	if authenticated, err := NewRegistry(c).Ping(t.Context()); err != nil || authenticated {
		t.Fatalf("私有 CA 应允许校验服务器，收到 %t %v", authenticated, err)
	}
}

func TestRegistryPingBasicAndSanitizedHTTPFailure(t *testing.T) {
	const username, password = "fixture-user", "fixture-password"
	var advertiseChallenge atomic.Bool
	advertiseChallenge.Store(true)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			if advertiseChallenge.Load() {
				w.Header().Set("WWW-Authenticate", `Basic realm="test realm"`)
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if user, pass, ok := r.BasicAuth(); !ok || user != username || pass != password {
			http.Error(w, "private-fixture-response", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fixture.Close()
	c := config.RegistryConfig{Server: strings.TrimPrefix(fixture.URL, "http://"), Insecure: true, Username: username, Password: password}
	if authenticated, err := NewRegistry(c).Ping(t.Context()); err != nil || !authenticated {
		t.Fatalf("应根据 Basic challenge 验证凭据，收到 %t %v", authenticated, err)
	}
	advertiseChallenge.Store(false)
	if authenticated, err := NewRegistry(c).Ping(t.Context()); err != nil || !authenticated {
		t.Fatalf("未返回挑战的旧仓库也应接受同源 Basic 鉴权，收到 %t %v", authenticated, err)
	}
	c.Password = "different-fixture-password"
	_, err := NewRegistry(c).Ping(t.Context())
	registryCode(t, err, "REGISTRY_AUTH_FAILED")
	for _, secret := range []string{username, password, c.Password, "private-fixture-response", fixture.URL} {
		if strings.Contains(err.Error(), secret) {
			t.Fatal("探测错误泄露登录信息或上游内容")
		}
	}
}

func TestRegistrySWRBearerAccountScopeAndCache(t *testing.T) {
	const username, password = "region_project@fixture-id", "fixture-key"
	var tokens atomic.Int32
	var fixture *httptest.Server
	fixture = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/demo/tags/list":
			if r.Header.Get("Authorization") == "" {
				w.Header().Set("WWW-Authenticate", `Basic realm="test realm", Bearer realm="`+fixture.URL+`/auth?existing=kept",service="dockyard"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Authorization") != "Bearer fixture-token" {
				t.Error("应使用获取的 Bearer token")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("last") == "" {
				w.Header().Set("Link", `</v2/team/demo/tags/list?last=1>; rel="next"`)
				io.WriteString(w, `{"tags":["1"]}`)
				return
			}
			io.WriteString(w, `{"tags":["2"]}`)
		case "/auth":
			tokens.Add(1)
			q := r.URL.Query()
			user, pass, ok := r.BasicAuth()
			if !ok || user != username || pass != password || q.Get("account") != username ||
				q.Get("service") != "dockyard" || q.Get("scope") != "repository:team/demo:pull" || q.Get("existing") != "kept" {
				t.Error("SWR Token 请求缺少账号、认证服务、请求推导的作用域或已有查询项")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			io.WriteString(w, `{"access_token":"fixture-token","expires_in":"180"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	client := NewRegistry(config.RegistryConfig{Server: fixture.URL, Username: username, Password: password, CAPEM: registryTestCA(fixture)})
	tags, err := client.Tags(t.Context(), "team/demo")
	if err != nil || strings.Join(tags, ",") != "1,2" || tokens.Load() != 1 {
		t.Fatalf("同一仓库分页应复用 Bearer token，收到 %v %v", tags, err)
	}
}

func TestRegistryTrustedAuthAndCredentialRedirects(t *testing.T) {
	var tokenRequests, blobRequests, plainRequests atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			tokenRequests.Add(1)
			if user, password, ok := r.BasicAuth(); !ok || user != "fixture-user" || password != "fixture-password" {
				t.Error("显式受信任的认证服务应收到登录凭据")
			}
			io.WriteString(w, `{"token":"fixture-token"}`)
		case "/blob":
			blobRequests.Add(1)
			if r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" {
				t.Error("跨源 blob 不应收到仓库认证头或原请求地址")
			}
			io.WriteString(w, `{"architecture":"arm64"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer target.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainRequests.Add(1)
	}))
	defer plain.Close()
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			http.SetCookie(w, &http.Cookie{Name: "affinity", Value: "fixture", Path: "/", Secure: true})
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+target.URL+`/auth",service="dockyard"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/":
			w.WriteHeader(http.StatusOK)
		case "/v2/team/demo/blobs/ok":
			http.Redirect(w, r, target.URL+"/blob", http.StatusTemporaryRedirect)
		case "/v2/team/demo/blobs/downgrade":
			http.Redirect(w, r, plain.URL, http.StatusTemporaryRedirect)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	c := config.RegistryConfig{Server: fixture.URL, Username: "fixture-user", Password: "fixture-password", CAPEM: registryTestCA(fixture)}
	if auth, err := NewRegistry(c).Ping(t.Context()); err != nil || !auth || tokenRequests.Load() != 1 {
		t.Fatalf("已验证的 HTTPS 仓库可以委托另一个 HTTPS 认证端点，收到 %t %v", auth, err)
	}
	c.InsecureSkipTLSVerify = true
	_, err := NewRegistry(c).Ping(t.Context())
	registryCode(t, err, "REGISTRY_AUTH_ENDPOINT")
	if tokenRequests.Load() != 1 {
		t.Fatal("未经配置的跨源认证服务未被拦截")
	}
	c.AuthServer = fixture.URL
	_, err = NewRegistry(c).Ping(t.Context())
	registryCode(t, err, "REGISTRY_AUTH_ENDPOINT")
	c.AuthServer = target.URL
	client := NewRegistry(c)
	if auth, err := client.Ping(t.Context()); err != nil || !auth {
		t.Fatalf("受信任认证来源应通过验证，收到 %t %v", auth, err)
	}
	if _, _, err := client.Fetch(t.Context(), "/v2/team/demo/blobs/ok"); err != nil || blobRequests.Load() != 1 {
		t.Fatal("HTTPS blob 重定向应可读取", err)
	}
	_, _, err = client.Fetch(t.Context(), "/v2/team/demo/blobs/downgrade")
	registryCode(t, err, "REGISTRY_REDIRECT")
	if plainRequests.Load() != 0 {
		t.Fatal("HTTPS 请求重定向不得降级到 HTTP")
	}
}

func TestRegistryPingOverallBudgetAndEndpointStatus(t *testing.T) {
	var fixture *httptest.Server
	fixture = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/":
			if r.Header.Get("Authorization") == "" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="`+fixture.URL+`/auth"`)
				w.WriteHeader(http.StatusUnauthorized)
			} else {
				<-r.Context().Done()
			}
		case "/auth":
			io.WriteString(w, `{"token":"fixture"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	client := NewRegistry(config.RegistryConfig{Server: fixture.URL, CAPEM: registryTestCA(fixture)})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := client.Ping(ctx)
	registryCode(t, err, "REGISTRY_TIMEOUT")

	missing := httptest.NewServer(http.NotFoundHandler())
	defer missing.Close()
	_, err = NewRegistry(config.RegistryConfig{Server: missing.URL}).Ping(t.Context())
	registryCode(t, err, "REGISTRY_ENDPOINT_NOT_FOUND")
}

func TestRegistryTransportUsesProxyEnvironment(t *testing.T) {
	const child = "SWR_REGISTRY_PROXY_TEST_CHILD"
	if os.Getenv(child) == "1" {
		cfg := config.RegistryConfig{Server: "http://registry.fixture.invalid"}
		if _, err := NewRegistry(cfg).Ping(t.Context()); err != nil {
			t.Fatal("应通过受控 HTTP_PROXY 访问虚构主机", err)
		}
		cfg.Server = "https://registry.fixture.invalid"
		_, err := NewRegistry(cfg).Ping(t.Context())
		registryCode(t, err, "REGISTRY_PROXY")
		r := NewRegistry(config.RegistryConfig{Server: "https://bypass.fixture.invalid"})
		req, _ := http.NewRequest(http.MethodGet, r.Host, nil)
		proxy, err := r.HTTP.Transport.(*http.Transport).Proxy(req)
		if err != nil || proxy != nil {
			t.Fatal("应遵循 NO_PROXY")
		}
		return
	}
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			http.Error(w, "fixture", http.StatusProxyAuthRequired)
			return
		}
		if r.URL.Host != "registry.fixture.invalid" || r.URL.Path != "/v2/" {
			t.Error("代理未收到预期 Registry URL")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fixture.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRegistryTransportUsesProxyEnvironment$")
	cmd.Env = append(os.Environ(), child+"=1", "HTTP_PROXY="+fixture.URL, "HTTPS_PROXY="+fixture.URL, "NO_PROXY=bypass.fixture.invalid")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("隔离代理测试失败，收到 %v\n%s", err, output)
	}
}

func TestRegistryNetworkErrorReason(t *testing.T) {
	err := registryTransportError(registryAuth, &net.DNSError{Err: "secret-fixture", Name: "private.example"})
	registryCode(t, err, "REGISTRY_DNS")
	if !strings.Contains(err.Error(), registryAuth) || strings.Contains(err.Error(), "secret-fixture") {
		t.Fatal("应只显示诊断阶段及已脱敏的 DNS 错误")
	}
}

func TestRegistryGatewayTagSession(t *testing.T) {
	for _, scenario := range []string{"http1", "session-cookie", "keep-alive"} {
		t.Run(scenario, func(t *testing.T) {
			var gateway *httptest.Server
			var challengedConnection atomic.Value
			gateway = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept") != "*/*" {
					t.Error("Registry probe, token and tag requests must accept the v2 response types")
				}
				switch r.URL.Path {
				case "/v2/":
					w.WriteHeader(http.StatusOK)
				case "/v2/team/demo/tags/list":
					if scenario == "http1" && r.ProtoMajor != 1 {
						<-r.Context().Done()
						return
					}
					if r.Header.Get("Authorization") == "" {
						challengedConnection.Store(r.RemoteAddr)
						http.SetCookie(w, &http.Cookie{Name: "affinity", Value: "fixture", Path: "/", Secure: true})
						w.Header().Set("WWW-Authenticate", `Bearer realm="`+gateway.URL+`/auth",service="registry"`)
						w.WriteHeader(http.StatusUnauthorized)
						io.WriteString(w, `{"errors":[{"code":"UNAUTHORIZED"}]}`)
						return
					}
					if r.Header.Get("Authorization") != "Bearer fixture-token" {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					if r.URL.Query().Get("last") == "" {
						w.Header().Set("Link", `<?last=v1>; rel="next"`)
						io.WriteString(w, `{"tags":["v1"]}`)
					} else {
						io.WriteString(w, `{"tags":["v2"]}`)
					}
				case "/auth":
					if scenario == "keep-alive" && challengedConnection.Load() != r.RemoteAddr {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					if scenario == "session-cookie" {
						if c, err := r.Cookie("affinity"); err != nil || c.Value != "fixture" {
							w.WriteHeader(http.StatusForbidden)
							return
						}
					}
					io.WriteString(w, `{"token":"fixture-token"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			gateway.EnableHTTP2 = true
			gateway.StartTLS()
			defer gateway.Close()
			c := NewRegistry(config.RegistryConfig{Server: gateway.URL, CAPEM: registryTestCA(gateway)})
			if _, err := c.Ping(t.Context()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			tags, err := c.Tags(ctx, "team/demo")
			if err != nil || strings.Join(tags, ",") != "v1,v2" {
				t.Fatalf("root probe succeeded, tags=%v error=%v", tags, err)
			}
		})
	}
}

func TestRegistrySlowTagBodyKeepsMakingProgress(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, piece := range []string{`{"tags":[`, `"v1",`, `"v2",`, `"v3"]}`} {
			io.WriteString(w, piece)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(400 * time.Millisecond):
			}
		}
	}))
	defer gateway.Close()
	c := NewRegistry(config.RegistryConfig{Server: gateway.URL, TimeoutSeconds: 1})
	tags, err := c.Tags(t.Context(), "team/demo")
	if err != nil || strings.Join(tags, ",") != "v1,v2,v3" {
		t.Fatalf("tags=%v error=%v", tags, err)
	}
}

func TestRegistryRenewsRejectedBearerToken(t *testing.T) {
	var issued atomic.Int32
	var revoked atomic.Bool
	var fixture *httptest.Server
	fixture = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/team/demo/tags/list":
			token := r.Header.Get("Authorization")
			if token == "" || token == "Bearer token-1" && revoked.Load() {
				w.Header().Set("WWW-Authenticate", `Bearer realm="`+fixture.URL+`/auth",service="dockyard"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			io.WriteString(w, `{"tags":["1"]}`)
		case "/auth":
			io.WriteString(w, fmt.Sprintf(`{"token":"token-%d","expires_in":3600}`, issued.Add(1)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	client := NewRegistry(config.RegistryConfig{Server: fixture.URL, Username: "robot", Password: "fixture-key", CAPEM: registryTestCA(fixture)})
	if _, err := client.Tags(t.Context(), "team/demo"); err != nil {
		t.Fatal(err)
	}
	revoked.Store(true)
	if tags, err := client.Tags(t.Context(), "team/demo"); err != nil || len(tags) != 1 || issued.Load() != 2 {
		t.Fatalf("a token the registry rejects must be exchanged again instead of served from the cache: %v %v issued=%d", tags, err, issued.Load())
	}
}
