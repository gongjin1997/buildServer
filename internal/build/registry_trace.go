package build

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type registryLogKey struct{}
type registryTraceKey struct{}

// WithRegistryLog 把 API 请求编号或 worker 任务编号传到实际的仓库 HTTP 请求。
// 日志留在后台；面向 API 的 RegistryError.Error 仍只包含可公开的摘要。
func WithRegistryLog(ctx context.Context, attrs ...any) context.Context {
	return context.WithValue(ctx, registryLogKey{}, registryLogger(ctx).With(attrs...))
}

func registryLogger(ctx context.Context) *slog.Logger {
	if logger, ok := ctx.Value(registryLogKey{}).(*slog.Logger); ok {
		return logger
	}
	return slog.Default()
}

func requestRegistryTrace(ctx context.Context) *registryTrace {
	trace, _ := ctx.Value(registryTraceKey{}).(*registryTrace)
	return trace
}

var registryRequestSequence atomic.Uint64
var registryLogURL = regexp.MustCompile(`https?://[^\s"<>]+`)
var registryLogCredential = regexp.MustCompile(`(?i)(?:Bearer|Basic)\s+[a-z0-9+/=_\-.]+`)
var registryLogSecret = regexp.MustCompile(`(?i)((?:["']?)(?:access_token|refresh_token|token|password|secret|authorization|cookie|set-cookie|signature|account|username)(?:["']?)\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;&}]+)`)

func registryLogSafeURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	safe := *u
	safe.User, safe.Fragment = nil, ""
	query := safe.Query()
	for key := range query {
		switch strings.ToLower(key) {
		case "n", "last", "scope", "service":
		default:
			query.Set(key, "[REDACTED]")
		}
	}
	safe.RawQuery = query.Encode()
	return safe.String()
}

// redactedUsername returns the part of a registry username worth hiding. SWR usernames are
// "<region>@<AK>": the AK identifies the credential, while the region and short robot names such as
// "admin" or "arm64" are ordinary words whose removal would wipe out unrelated log text.
func redactedUsername(username string) string {
	if _, ak, ok := strings.Cut(username, "@"); ok {
		username = ak
	}
	if len(username) < 8 {
		return ""
	}
	return username
}

func (r *Registry) logRedactor(req *http.Request) func(string) string {
	secrets := make([]string, 0, 5)
	if r.password != "" {
		secrets = append(secrets, r.password)
	}
	if user := redactedUsername(r.username); user != "" {
		secrets = append(secrets, user)
	}
	if r.username != "" || r.password != "" {
		secrets = append(secrets, base64.StdEncoding.EncodeToString([]byte(r.username+":"+r.password)))
	}
	if req != nil {
		if _, value, ok := strings.Cut(req.Header.Get("Authorization"), " "); ok && value != "" {
			secrets = append(secrets, value)
		}
		for _, cookie := range req.Cookies() {
			if cookie.Value != "" {
				secrets = append(secrets, cookie.Value)
			}
		}
	}
	return func(value string) string {
		value = registryLogURL.ReplaceAllStringFunc(value, func(raw string) string {
			if u, err := url.Parse(raw); err == nil {
				return registryLogSafeURL(u)
			}
			return "[INVALID_URL]"
		})
		value = registryLogCredential.ReplaceAllString(value, "[AUTH_REDACTED]")
		value = registryLogSecret.ReplaceAllString(value, "${1}[REDACTED]")
		for _, secret := range secrets {
			if secret != "" {
				value = strings.ReplaceAll(value, secret, "[REDACTED]")
				value = strings.ReplaceAll(value, url.QueryEscape(secret), "[REDACTED]")
			}
		}
		if len(value) > 8192 {
			value = value[:8192] + " [TRUNCATED]"
		}
		return value
	}
}

type bufferedTraceEvent struct {
	name  string
	attrs []any
}

// 所有状态和计时器共用锁，httptrace 的并发拨号回调和读取超时不会互相覆盖。
type registryTrace struct {
	mu               sync.Mutex
	ctx              context.Context
	cancel           context.CancelCauseFunc
	logger           *slog.Logger
	scrub            func(string) string
	timer            *time.Timer
	timeout          time.Duration
	deadline         time.Time
	started          time.Time
	phase            string
	phaseStarted     time.Time
	requestURL       *url.URL
	response         *http.Response
	err              error
	bytes            int64
	timedOut         bool
	finished         bool
	bodyDone         bool
	proxyConnect     bool
	proxyEstablished bool
	networkHost      string
	httpConfigured   bool
	protocolSource   string
	debugLive        bool
	startAttrs       []any
	events           []bufferedTraceEvent
	eventNames       []string
	dnsStart         time.Time
	dnsMs            int64
	tcpStart         time.Time
	tcpMs            int64
	tlsStart         time.Time
	tlsMs            int64
	wroteAt          time.Time
	ttfbMs           int64
	reused           bool
	remoteAddr       string
}

func (r *Registry) newTrace(req *http.Request, stage string, cancel context.CancelCauseFunc) *registryTrace {
	now := time.Now()
	scrub := r.logRedactor(req)
	logger := registryLogger(req.Context()).With("registry_request", registryRequestSequence.Add(1),
		"registry_client", "v2-phase-timeouts-3",
		"registry_stage", stage, "registry_origin", r.Host, "method", req.Method,
		"url", scrub(registryLogSafeURL(req.URL)), "timeout_ms", r.timeout.Milliseconds(),
		"tls_verify", !r.skipTLSVerify, "ca_source", r.caSource)
	debugLive := logger.Enabled(req.Context(), slog.LevelDebug)
	t := &registryTrace{ctx: req.Context(), cancel: cancel, logger: logger, scrub: scrub, timeout: r.timeout,
		started: now, phaseStarted: now, phase: "获取连接", requestURL: req.URL,
		httpConfigured: r.httpConfigured, protocolSource: r.protocolSource, debugLive: debugLive}
	authScheme, _, _ := strings.Cut(req.Header.Get("Authorization"), " ")
	attrs := []any{"phase", t.phase, "go_version", runtime.Version(), "tls_server_name", req.URL.Hostname(),
		"auth_scheme", authScheme, "credentials_configured", r.username != "" && r.password != "",
		"http_configured", r.httpConfigured, "protocol_source", r.protocolSource}
	if deadline, ok := req.Context().Deadline(); ok {
		attrs = append(attrs, "operation_remaining_ms", time.Until(deadline).Milliseconds())
	}
	t.startAttrs = attrs
	if debugLive {
		logger.DebugContext(t.ctx, "镜像仓库请求开始", attrs...)
	}
	t.deadline = now.Add(t.timeout)
	t.timer = time.AfterFunc(t.timeout, t.expire)
	return t
}

func (t *registryTrace) expire() {
	t.mu.Lock()
	if t.finished || t.bodyDone || t.ctx.Err() != nil {
		t.mu.Unlock()
		return
	}
	if remaining := time.Until(t.deadline); remaining > 0 {
		t.timer.Reset(remaining)
		t.mu.Unlock()
		return
	}
	t.timedOut = true
	t.mu.Unlock()
	t.cancel(context.DeadlineExceeded)
}

func (t *registryTrace) event(phase, event string, reset bool, attrs ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return
	}
	now := time.Now()
	if phase != "" && !t.timedOut && t.ctx.Err() == nil {
		t.phase, t.phaseStarted = phase, now
	}
	if reset && !t.timedOut && t.ctx.Err() == nil {
		t.deadline = now.Add(t.timeout)
		t.timer.Reset(t.timeout)
	}
	switch event {
	case "dns_start":
		t.dnsStart = now
	case "dns_done":
		if !t.dnsStart.IsZero() {
			t.dnsMs = now.Sub(t.dnsStart).Milliseconds()
		}
	case "connect_start":
		t.tcpStart = now
	case "connect_done":
		if !t.tcpStart.IsZero() {
			t.tcpMs = now.Sub(t.tcpStart).Milliseconds()
		}
	case "tls_start":
		t.tlsStart = now
	case "tls_done":
		if !t.tlsStart.IsZero() {
			t.tlsMs = now.Sub(t.tlsStart).Milliseconds()
		}
	case "request_written":
		t.wroteAt = now
	case "first_response_byte":
		if !t.wroteAt.IsZero() {
			t.ttfbMs = now.Sub(t.wroteAt).Milliseconds()
		}
	}
	fullAttrs := append(attrs, "event", event, "phase", t.phase, "elapsed_ms", now.Sub(t.started).Milliseconds())
	if len(t.eventNames) < 48 {
		t.eventNames = append(t.eventNames, event)
		t.events = append(t.events, bufferedTraceEvent{name: event, attrs: fullAttrs})
	}
	if t.debugLive {
		t.logger.DebugContext(t.ctx, "镜像仓库网络阶段", fullAttrs...)
	}
}

func (t *registryTrace) clientTrace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		GetConn: func(hostPort string) { t.event("获取连接", "get_connection", true, "target", t.scrub(hostPort)) },
		DNSStart: func(info httptrace.DNSStartInfo) {
			t.mu.Lock()
			t.networkHost = info.Host
			t.mu.Unlock()
			t.event("DNS 解析", "dns_start", false, "hostname", t.scrub(info.Host))
		},
		DNSDone: func(info httptrace.DNSDoneInfo) {
			addresses := make([]string, 0, len(info.Addrs))
			for _, address := range info.Addrs {
				addresses = append(addresses, address.String())
			}
			t.event("", "dns_done", false, "addresses", addresses, "coalesced", info.Coalesced, "error", t.errorText(info.Err))
		},
		ConnectStart: func(network, addr string) {
			t.event("TCP 连接", "connect_start", false, "network", network, "address", t.scrub(addr))
		},
		ConnectDone: func(network, addr string, err error) {
			phase := ""
			t.mu.Lock()
			if err == nil && t.proxyConnect {
				phase = "代理 CONNECT"
			}
			t.mu.Unlock()
			t.event(phase, "connect_done", phase != "", "network", network, "address", t.scrub(addr), "error", t.errorText(err))
		},
		TLSHandshakeStart: func() { t.event("TLS 握手", "tls_start", true) },
		TLSHandshakeDone: func(state tls.ConnectionState, err error) {
			phase := ""
			t.mu.Lock()
			if err == nil && t.proxyConnect && !t.proxyEstablished {
				phase = "代理 CONNECT"
			}
			t.mu.Unlock()
			attrs := []any{"tls_version", tls.VersionName(state.Version), "server_name", state.ServerName,
				"alpn", state.NegotiatedProtocol, "verified_chains", len(state.VerifiedChains), "error", t.errorText(err)}
			if len(state.PeerCertificates) > 0 {
				cert := state.PeerCertificates[0]
				attrs = append(attrs, "certificate_subject", t.scrub(cert.Subject.String()), "certificate_issuer", t.scrub(cert.Issuer.String()),
					"certificate_dns_names", cert.DNSNames, "certificate_not_after", cert.NotAfter.UTC().Format(time.RFC3339))
			}
			t.event(phase, "tls_done", phase != "", attrs...)
		},
		GotConn: func(info httptrace.GotConnInfo) {
			t.mu.Lock()
			t.reused = info.Reused
			if info.Conn != nil {
				t.remoteAddr = info.Conn.RemoteAddr().String()
			}
			t.mu.Unlock()
			t.event("发送请求", "connection_ready", true, "remote_address", info.Conn.RemoteAddr().String(),
				"local_address", info.Conn.LocalAddr().String(), "reused", info.Reused, "was_idle", info.WasIdle, "idle_ms", info.IdleTime.Milliseconds())
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			phase := ""
			if info.Err == nil {
				phase = registryWaitHeaders
			}
			t.event(phase, "request_written", info.Err == nil, "error", t.errorText(info.Err))
		},
		GotFirstResponseByte: func() { t.event("", "first_response_byte", false) },
	}
}

func (t *registryTrace) errorText(err error) string {
	if err == nil {
		return ""
	}
	return t.scrub(err.Error())
}

func (t *registryTrace) failure(err error) *RegistryError {
	problem := registryTransportError("", err)
	t.mu.Lock()
	problem.phase = t.phase
	t.mu.Unlock()
	return problem
}

func (t *registryTrace) read(n int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return
	}
	t.bytes += int64(n)
	if err != nil {
		t.timer.Stop()
		t.bodyDone = true
		if !errors.Is(err, io.EOF) {
			t.err = err
		}
	} else if n > 0 && !t.timedOut {
		// expire() 会根据 t.deadline 重新挂载定时器，无需在每次 Read 块时抢占定时器锁。
		t.deadline = time.Now().Add(t.timeout)
	}
}

func (t *registryTrace) finish(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return
	}
	t.finished = true
	t.timer.Stop()
	if err == nil {
		err = t.err
	}
	duration := time.Since(t.started)
	// 正常快速成功仅输出单行摘要；错误、慢请求（>=2s）或非 401 上游错误自动刷出完整阶段诊断。
	upstreamErr := t.response != nil && t.response.StatusCode >= 400 && t.response.StatusCode != http.StatusUnauthorized
	if !t.debugLive && (err != nil || duration >= 2*time.Second || upstreamErr) {
		t.logger.InfoContext(t.ctx, "镜像仓库请求开始", t.startAttrs...)
		for _, ev := range t.events {
			t.logger.InfoContext(t.ctx, "镜像仓库网络阶段", ev.attrs...)
		}
	}
	attrs := []any{"phase", t.phase, "duration_ms", duration.Milliseconds(),
		"phase_elapsed_ms", time.Since(t.phaseStarted).Milliseconds(), "bytes_read", t.bytes,
		"http_configured", t.httpConfigured, "protocol_source", t.protocolSource,
		"reused", t.reused, "events", t.eventNames, "timeout_source", "none"}
	if t.remoteAddr != "" {
		attrs = append(attrs, "remote_address", t.remoteAddr)
	}
	if t.dnsMs > 0 {
		attrs = append(attrs, "dns_ms", t.dnsMs)
	}
	if t.tcpMs > 0 {
		attrs = append(attrs, "tcp_ms", t.tcpMs)
	}
	if t.tlsMs > 0 {
		attrs = append(attrs, "tls_ms", t.tlsMs)
	}
	if t.ttfbMs > 0 {
		attrs = append(attrs, "ttfb_ms", t.ttfbMs)
	}
	if t.timedOut {
		for i := 0; i < len(attrs); i += 2 {
			if attrs[i] == "timeout_source" {
				attrs[i+1] = "phase_timeout"
				break
			}
		}
	} else if context.Cause(t.ctx) != nil {
		for i := 0; i < len(attrs); i += 2 {
			if attrs[i] == "timeout_source" {
				attrs[i+1] = "caller_context"
				break
			}
		}
	} else {
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			for i := 0; i < len(attrs); i += 2 {
				if attrs[i] == "timeout_source" {
					attrs[i+1] = "transport_timeout"
					break
				}
			}
		}
	}
	if t.response != nil {
		attrs = append(attrs, "upstream_status", t.response.StatusCode, "protocol", t.response.Proto,
			"content_type", t.scrub(t.response.Header.Get("Content-Type")), "content_length", t.response.ContentLength)
		for _, key := range []string{"X-Request-ID", "X-Openstack-Request-ID", "X-Trace-ID", "Server"} {
			if value := t.response.Header.Get(key); value != "" {
				attrs = append(attrs, "upstream_"+strings.ToLower(key), t.scrub(value))
			}
		}
	}
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelError
		chain := []string{}
		var visit func(error)
		visit = func(e error) {
			if e == nil || len(chain) >= 12 {
				return
			}
			chain = append(chain, fmt.Sprintf("%T: %s", e, t.errorText(e)))
			if joined, ok := e.(interface{ Unwrap() []error }); ok {
				for _, sub := range joined.Unwrap() {
					visit(sub)
				}
			} else {
				visit(errors.Unwrap(e))
			}
		}
		visit(err)
		problem := registryTransportError("", err)
		attrs = append(attrs, "code", problem.Code, "error_chain", chain)
		if problem.Code == "REGISTRY_DNS" || problem.Code == "REGISTRY_NETWORK" || problem.Code == "REGISTRY_PROXY" ||
			(problem.Code == "REGISTRY_TIMEOUT" && t.response == nil) {
			host := t.networkHost
			if host == "" {
				host = t.requestURL.Hostname()
			}
			attrs = append(attrs, "resolver", registryResolverInfo(host))
		}
	}
	t.logger.Log(t.ctx, level, "镜像仓库请求完成", attrs...)
}

// 仅记录解析配置和本次主机的 hosts 条目；不记录环境变量全集、凭据或证书正文。
func registryResolverInfo(host string) map[string]any {
	info := map[string]any{"hostname": host, "SSL_CERT_FILE": os.Getenv("SSL_CERT_FILE"), "SSL_CERT_DIR": os.Getenv("SSL_CERT_DIR")}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			if setting.Key == "CGO_ENABLED" {
				info["CGO_ENABLED"] = setting.Value
			}
		}
	}
	for _, setting := range strings.Split(os.Getenv("GODEBUG"), ",") {
		if strings.HasPrefix(setting, "netdns=") {
			info["netdns"] = setting
		}
	}
	if network, err := os.Readlink("/proc/self/ns/net"); err == nil {
		info["network_namespace"] = network
	}
	_, containerErr := os.Stat("/.dockerenv")
	info["docker_container"] = containerErr == nil
	for _, file := range []string{"/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/hosts"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			info[file] = err.Error()
			continue
		}
		lines := []string{}
		for _, line := range strings.Split(string(raw), "\n") {
			line, _, _ = strings.Cut(line, "#")
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			keep := file == "/etc/resolv.conf" && (fields[0] == "nameserver" || fields[0] == "search" || fields[0] == "options") || file == "/etc/nsswitch.conf" && fields[0] == "hosts:"
			if file == "/etc/hosts" {
				for _, name := range fields[1:] {
					if strings.EqualFold(name, host) {
						keep = true
					}
				}
			}
			if keep && len(lines) < 32 {
				lines = append(lines, strings.Join(fields, " "))
			}
		}
		info[file] = lines
	}
	return info
}

func registryCASource(pem string) string {
	if pem == "" {
		return "system"
	}
	return fmt.Sprintf("custom-sha256:%x", sha256.Sum256([]byte(pem)))
}

func registryResponseProblem(resp *http.Response, problem *RegistryError) error {
	if body, ok := resp.Body.(*registryResponseBody); ok {
		body.trace.mu.Lock()
		body.trace.err = problem
		body.trace.mu.Unlock()
	}
	return problem
}

func registryHTTPError(resp *http.Response, stage string) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2049))
	return registryHTTPResponseError(resp, stage, raw, err)
}

func registryHTTPResponseError(resp *http.Response, stage string, raw []byte, err error) error {
	problem := registryStatusError(stage, resp.StatusCode)
	// 仅错误响应保留有界、脱敏的正文。成功的 Token 和镜像配置不写入日志。
	if body, ok := resp.Body.(*registryResponseBody); ok {
		text := body.trace.scrub(string(raw[:min(len(raw), 2048)]))
		body.trace.logger.ErrorContext(body.trace.ctx, "镜像仓库上游错误", "upstream_status", resp.StatusCode,
			"body_excerpt", text, "body_truncated", len(raw) > 2048, "body_error", body.trace.errorText(err))
		if err != nil {
			problem.cause = err
		}
	}
	return registryResponseProblem(resp, problem)
}

func registryJSONError(resp *http.Response, stage string, err error) error {
	if err == nil {
		err = fmt.Errorf("response is null or exceeds the size limit")
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		// JSON 解码错误只含偏移，正文可能包含 Token。
		err = fmt.Errorf("invalid JSON at byte %d", syntax.Offset)
	}
	return registryResponseProblem(resp, &RegistryError{Code: "REGISTRY_RESPONSE_INVALID", stage: stage, cause: err})
}
