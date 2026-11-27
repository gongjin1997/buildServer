package build

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"swr.local/swr-builder/internal/config"
)

type registryLogCapture struct {
	sync.Mutex
	bytes.Buffer
}

func (b *registryLogCapture) Write(p []byte) (int, error) {
	b.Lock()
	defer b.Unlock()
	return b.Buffer.Write(p)
}

func (b *registryLogCapture) text() string {
	b.Lock()
	defer b.Unlock()
	return b.Buffer.String()
}

func registryLogContext(t *testing.T) (context.Context, *registryLogCapture) {
	t.Helper()
	log := &registryLogCapture{}
	ctx := context.WithValue(t.Context(), registryLogKey{}, slog.New(slog.NewJSONHandler(log, nil)))
	return WithRegistryLog(ctx, "request_id", "test-registry-trace", "registry_version", 4), log
}

func requireRegistryLog(t *testing.T, log *registryLogCapture, fields ...string) {
	t.Helper()
	text := log.text()
	for _, field := range fields {
		if !strings.Contains(text, field) {
			t.Errorf("missing diagnostic %q in %s", field, text)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record["request_id"] != "test-registry-trace" {
			t.Fatal("lost API request correlation", record)
		}
	}
}

// 旧实现把拨号和等待响应头累计到同一个上限，即使每个阶段都没有超时也会失败。
func TestRegistryV2SeparatePhaseTimeouts(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(220 * time.Millisecond)
		io.WriteString(w, `{"tags":["v1"]}`)
	}))
	defer peer.Close()
	client := NewRegistry(config.RegistryConfig{Server: peer.URL, TimeoutSeconds: .35})
	transport := client.HTTP.Transport.(*http.Transport)
	original := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		select {
		case <-time.After(220 * time.Millisecond):
			return original(ctx, network, address)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ctx, log := registryLogContext(t)
	start := time.Now()
	tags, err := client.Tags(ctx, "team/demo")
	if err != nil || strings.Join(tags, ",") != "v1" || time.Since(start) < 400*time.Millisecond {
		t.Fatalf("separate connect/read budgets: tags=%v err=%v", tags, err)
	}
	requireRegistryLog(t, log, "connection_ready", "request_written", "response_headers", `"upstream_status":200`)
}

func TestRegistryV2PingAuthenticationBudgets(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(180 * time.Millisecond)
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer peer.Close()
	client := NewRegistry(config.RegistryConfig{Server: peer.URL, Username: "fixture-user", Password: "fixture-pass", TimeoutSeconds: .3})
	ctx, _ := registryLogContext(t)
	if authenticated, err := client.Ping(ctx); err != nil || !authenticated {
		t.Fatalf("probe must share v2 per-exchange timeout behavior: %v", err)
	}
}

func TestRegistryNetworkFailureDiagnostics(t *testing.T) {
	t.Run("tcp-refused", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := listener.Addr().String()
		listener.Close()
		client := NewRegistry(config.RegistryConfig{Server: "http://" + address})
		ctx, log := registryLogContext(t)
		_, err = client.Tags(ctx, "team/demo")
		registryCode(t, err, "REGISTRY_NETWORK")
		var operation *net.OpError
		if !errors.As(err, &operation) {
			t.Fatal("lost original net.OpError", err)
		}
		requireRegistryLog(t, log, "connect_start", address, "TCP 连接", "connection refused", "*net.OpError", "/etc/resolv.conf")
	})
	t.Run("certificate", func(t *testing.T) {
		peer := httptest.NewTLSServer(http.NotFoundHandler())
		defer peer.Close()
		ctx, log := registryLogContext(t)
		_, err := NewRegistry(config.RegistryConfig{Server: peer.URL}).Tags(ctx, "team/demo")
		registryCode(t, err, "REGISTRY_TLS")
		requireRegistryLog(t, log, "tls_start", "tls_done", "TLS 握手", "unknown authority", "CertificateVerificationError", `"tls_verify":true`)
	})
	for _, phase := range []string{"tls", "headers", "body", "root-body", "caller-cancel"} {
		t.Run(phase, func(t *testing.T) {
			ctx, log := registryLogContext(t)
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if phase == "body" || phase == "root-body" {
					io.WriteString(w, `{"tags":`)
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			}))
			defer peer.Close()
			address := peer.URL
			if phase == "tls" {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				go func() {
					conn, err := listener.Accept()
					if err == nil {
						defer conn.Close()
						io.Copy(io.Discard, conn)
					}
				}()
				address = "https://" + listener.Addr().String()
			}
			client := NewRegistry(config.RegistryConfig{Server: address, TimeoutSeconds: .2})
			if phase == "tls" {
				// 传输层与阶段计时器都可能先触发；这里确定性验证前者的原因归类。
				client.HTTP.Transport.(*http.Transport).TLSHandshakeTimeout = 50 * time.Millisecond
			}
			if phase == "caller-cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				timer := time.AfterFunc(50*time.Millisecond, cancel)
				defer timer.Stop()
			}
			var err error
			if phase == "root-body" {
				_, err = client.Ping(ctx)
			} else {
				_, _, err = client.Fetch(ctx, "/v2/team/demo/tags/list")
			}
			wantPhase, wantCode := registryWaitHeaders, "REGISTRY_TIMEOUT"
			if phase == "tls" {
				wantPhase = "TLS 握手"
			}
			if phase == "body" || phase == "root-body" {
				wantPhase = registryReadBody
			}
			if phase == "caller-cancel" {
				wantCode = "REGISTRY_CANCELLED"
			}
			registryCode(t, err, wantCode)
			requireRegistryLog(t, log, wantPhase, wantCode, "error_chain")
			if phase == "tls" {
				requireRegistryLog(t, log, `"timeout_source":"transport_timeout"`, "TLS handshake timeout")
			} else {
				requireRegistryLog(t, log, "context")
			}
			if phase == "caller-cancel" {
				requireRegistryLog(t, log, `"timeout_source":"caller_context"`)
			}
		})
	}
}

func registryNXDomainResolver(t *testing.T) *net.Resolver {
	t.Helper()
	listener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		packet := make([]byte, 4096)
		for {
			n, peer, err := listener.ReadFrom(packet)
			if err != nil {
				return
			}
			var message dnsmessage.Message
			if message.Unpack(packet[:n]) != nil {
				continue
			}
			message.Header.Response, message.Header.RecursionAvailable, message.Header.RCode = true, true, dnsmessage.RCodeNameError
			response, _ := message.Pack()
			listener.WriteTo(response, peer)
		}
	}()
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", listener.LocalAddr().String())
	}}
}

func TestRegistryDNSAndAuthEndpointDiagnostics(t *testing.T) {
	for _, auth := range []bool{false, true} {
		t.Run(fmt.Sprint(auth), func(t *testing.T) {
			peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="https://auth.fixture.invalid/token",service="registry"`)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer peer.Close()
			cfg := config.RegistryConfig{Server: "https://registry.fixture.invalid", TimeoutSeconds: 1}
			if auth {
				cfg.Server, cfg.AuthServer, cfg.CAPEM = peer.URL, "https://auth.fixture.invalid", registryTestCA(peer)
			}
			client := NewRegistry(cfg)
			transport := client.HTTP.Transport.(*http.Transport)
			transport.Proxy = nil
			transport.DialContext = (&net.Dialer{Resolver: registryNXDomainResolver(t), Timeout: time.Second}).DialContext
			ctx, log := registryLogContext(t)
			_, err := client.Tags(ctx, "team/demo")
			registryCode(t, err, "REGISTRY_DNS")
			var dns *net.DNSError
			if !errors.As(err, &dns) {
				t.Fatal("lost DNS root cause", err)
			}
			requireRegistryLog(t, log, "dns_start", "dns_done", "no such host", "*net.DNSError", "DNS 解析", dns.Name)
			if auth {
				requireRegistryLog(t, log, "仓库认证服务", "auth.fixture.invalid/token", "镜像仓库认证挑战")
			}
		})
	}
}

func TestRegistryProxyCompatibilityAndDiagnostics(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy", "REQUEST_METHOD"} {
		t.Setenv(name, "")
	}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		io.WriteString(w, `{"tags":["v1"]}`)
	}))
	defer peer.Close()
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	t.Setenv("all_proxy", peer.URL)
	ctx, log := registryLogContext(t)
	client := NewRegistry(config.RegistryConfig{Server: "http://registry.fixture.invalid"})
	if tags, err := client.Tags(ctx, "team/demo"); err != nil || len(tags) != 1 {
		t.Fatal("lowercase ALL_PROXY fallback", tags, err)
	}
	client = NewRegistry(config.RegistryConfig{Server: "https://registry.fixture.invalid"})
	_, err := client.Ping(ctx)
	registryCode(t, err, "REGISTRY_PROXY")
	requireRegistryLog(t, log, "proxy_selected", "proxy_connect_response", `"upstream_status":407`, "代理 CONNECT", peer.URL)
	t.Setenv("no_proxy", "registry.fixture.invalid")
	client = NewRegistry(config.RegistryConfig{Server: "https://registry.fixture.invalid"})
	req, _ := http.NewRequest("GET", client.Host, nil)
	if u, err := client.HTTP.Transport.(*http.Transport).Proxy(req); err != nil || u != nil {
		t.Fatal("new client must read changed NO_PROXY", u, err)
	}
}

func TestRegistryBackendDiagnosticsRedactCredentials(t *testing.T) {
	const user, password, token, cookie = "private-reader", "private-password", "private-bearer-token", "private-session-cookie"
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "upstream-fixture-id")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, `{"message":"backend unavailable for %s %s","token":"%s","cookie":"%s"}`, user, password, token, cookie)
	}))
	defer peer.Close()
	ctx, log := registryLogContext(t)
	client := NewRegistry(config.RegistryConfig{Server: peer.URL, Username: user, Password: password})
	_, _, err := client.Fetch(ctx, "/v2/team/demo/tags/list?account="+user+"&signature="+token)
	registryCode(t, err, "REGISTRY_UPSTREAM")
	requireRegistryLog(t, log, "backend unavailable", "upstream-fixture-id", "body_excerpt", `"upstream_status":503`)
	for _, secret := range []string{user, password, token, cookie, base64.StdEncoding.EncodeToString([]byte(user + ":" + password))} {
		if strings.Contains(log.text(), secret) || strings.Contains(err.Error(), secret) {
			t.Fatal("credential appeared in diagnostics")
		}
	}
	redact := client.logRedactor(nil)
	text := redact(`Get "https://proxy-user:proxy-pass@auth.fixture.invalid/token?account=` + user + `&token=` + token + `": timeout`)
	if strings.Contains(text, "proxy-pass") || strings.Contains(text, token) || strings.Contains(text, user) {
		t.Fatal("URL credentials leaked", text)
	}
	u, _ := url.Parse("https://auth.fixture.invalid/token?account=" + user + "&scope=repository:team/demo:pull")
	if !strings.Contains(registryLogSafeURL(u), "scope=repository") {
		t.Fatal("scope should remain diagnosable")
	}
}

func TestValidateAppRepositoryAndCompactFastLog(t *testing.T) {
	if err := ValidateAppRepository("swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp-beta15/cnnc-coding-sip-ioa"); err == nil {
		t.Fatal("expected full registry URL repository to be rejected")
	}
	if err := ValidateAppRepository("https://registry.example.com/team/app"); err == nil {
		t.Fatal("expected http/https repository to be rejected")
	}
	if err := ValidateAppRepository("localhost:5000/app"); err == nil {
		t.Fatal("expected localhost:port repository to be rejected")
	}
	if err := ValidateAppRepository("orders.v2/api"); err != nil {
		t.Fatalf("expected valid multi-segment dotted repository to pass, got %v", err)
	}
	if err := ValidateAppRepository("cnnc-coding-sip-ioa"); err != nil {
		t.Fatalf("expected simple repository to pass, got %v", err)
	}

	// Fast 200 OK on anonymous client: compact 1-line INFO log (no full trace) and no bogus "Og==" redaction.
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"tags":["v1","v2"]}`)
	}))
	defer peer.Close()
	ctx, log := registryLogContext(t)
	client := NewRegistry(config.RegistryConfig{Server: peer.URL})
	tags, err := client.Tags(ctx, "team/demo")
	if err != nil || len(tags) != 2 {
		t.Fatalf("unexpected tags=%v err=%v", tags, err)
	}
	lines := strings.Split(strings.TrimSpace(log.text()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected compact 1-line INFO log on fast success, got %d lines:\n%s", len(lines), log.text())
	}
	if strings.Contains(lines[0], "镜像仓库请求开始") || strings.Contains(lines[0], "镜像仓库网络阶段") || !strings.Contains(lines[0], "镜像仓库请求完成") {
		t.Fatalf("fast success INFO log should only emit compact completion summary: %s", lines[0])
	}
	if got := client.logRedactor(nil)("payload=Og==ok"); got != "payload=Og==ok" {
		t.Fatalf("anonymous client must not redact Og==, got %q", got)
	}
}
