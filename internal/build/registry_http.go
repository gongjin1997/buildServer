package build

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/store"
)

const (
	registryAPI         = "仓库 API"
	registryAuth        = "仓库认证服务"
	registryWaitHeaders = "等待响应头"
	registryReadBody    = "读取响应正文"
	registryAccept      = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
)

type authFlight struct {
	done chan struct{}
	auth registryAuthorization
	err  error
}

type blobCacheEntry struct {
	key  string
	body store.Row
}

type Registry struct {
	Host               string
	HTTP               *http.Client
	timeout            time.Duration
	origin, authOrigin *url.URL
	skipTLSVerify      bool
	caSource           string
	httpConfigured     bool
	protocolSource     string
	username, password string
	configError        error
	mu                 sync.Mutex
	authorizations     map[string]registryAuthorization
	authInFlight       map[string]*authFlight
	basicAuthorization string
	blobMu             sync.Mutex
	blobCache          []blobCacheEntry
}

type registryAuthorization struct {
	header  string
	expires time.Time
}

// Error 返回 API 摘要；保留 cause 供 errors.Is/As 和后台诊断使用。
type RegistryError struct {
	Code            string
	stage           string
	status          int
	phase           string
	tagPage         int
	defaultPageSize bool
	cause           error
}

func (e *RegistryError) Unwrap() error { return e.cause }

func (e *RegistryError) Error() string {
	if e.tagPage != 0 {
		size := ""
		if e.defaultPageSize {
			size = "（仓库默认分页）"
		}
		return fmt.Sprintf("标签第 %d 页%s · %s", e.tagPage, size, e.message())
	}
	return e.message()
}

func (e *RegistryError) message() string {
	switch e.Code {
	case "REGISTRY_ADDRESS_INVALID":
		return "请填写有效的镜像仓库主机及可选端口"
	case "REGISTRY_CA_INVALID":
		return "仓库 CA 证书无效，请使用 PEM 格式"
	case "REGISTRY_AUTH_ENDPOINT":
		return "仓库认证地址无效或不受信任，请核对认证服务地址；启用跳过证书校验且认证服务独立部署时须显式配置认证地址"
	case "REGISTRY_DNS":
		return e.stage + "域名解析失败，请检查运行环境的 DNS 配置"
	case "REGISTRY_TLS":
		return e.stage + "证书校验或 TLS 握手失败，请核对子域名、证书和 CA"
	case "REGISTRY_PROXY":
		return e.stage + "代理连接失败，请检查代理和 NO_PROXY 配置"
	case "REGISTRY_TIMEOUT":
		if e.status != 0 {
			return fmt.Sprintf("%s返回 HTTP %d，上游响应超时", e.stage, e.status)
		}
		if e.phase != "" {
			return e.stage + "在" + e.phase + "时超时"
		}
		return e.stage + "请求超时，请检查网络及上游响应"
	case "REGISTRY_AUTH_FAILED":
		return fmt.Sprintf("%s返回 HTTP %d，请检查 Docker 登录用户名、长期有效登录密钥和访问权限", e.stage, e.status)
	case "REGISTRY_AUTH_CHALLENGE":
		return "仓库要求登录，但未提供支持的 Basic 或 Bearer 认证信息"
	case "REGISTRY_ENDPOINT_NOT_FOUND":
		return "仓库未提供 /v2/ 接口，请检查仓库主机和端口"
	case "REGISTRY_UPSTREAM":
		return fmt.Sprintf("%s返回 HTTP %d", e.stage, e.status)
	case "REGISTRY_RESPONSE_INVALID":
		return e.stage + "响应内容不符合格式或超过大小限制"
	case "REGISTRY_REDIRECT":
		return e.stage + "重定向地址无效、超过次数限制或降低了 HTTPS 安全性"
	case "REGISTRY_CANCELLED":
		return e.stage + "请求已取消"
	default:
		return e.stage + "连接中断，请检查地址、端口及网络"
	}
}

func NewRegistry(cfg config.RegistryConfig) *Registry {
	r := &Registry{username: cfg.Username, password: cfg.Password, timeout: cfg.RequestTimeout(), skipTLSVerify: cfg.InsecureSkipTLSVerify,
		caSource: registryCASource(cfg.CAPEM), httpConfigured: cfg.Insecure, protocolSource: "http_setting",
		authorizations: map[string]registryAuthorization{}, authInFlight: map[string]*authFlight{}}
	if strings.Contains(strings.TrimSpace(cfg.Server), "://") {
		r.protocolSource = "address_scheme"
	}
	endpoint, err := RegistryEndpoint(cfg)
	if err != nil {
		r.configError = err
		return r
	}
	r.origin = parseRegistryOrigin(endpoint)
	r.Host = r.origin.String()
	if cfg.AuthServer != "" {
		r.authOrigin = parseRegistryOrigin(cfg.AuthServer)
		if r.authOrigin == nil || r.authOrigin.Scheme != "https" {
			r.configError = &RegistryError{Code: "REGISTRY_AUTH_ENDPOINT", stage: registryAuth}
			return r
		}
	}
	pool, err := RegistryCAPool(cfg.CAPEM)
	if err != nil {
		r.configError = err
		return r
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// v2 的 httpx 客户端使用 HTTP/1.1。允许 ALPN 协商 h2 会使同一网关走另一条请求路径。
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	// 连接池复用 TLS 会话，减少交互点击间的重复握手。
	transport.MaxConnsPerHost, transport.MaxIdleConns, transport.MaxIdleConnsPerHost = 100, 32, 20
	transport.IdleConnTimeout = 45 * time.Second
	transport.Proxy = registryProxyFromEnvironment()
	timeout := r.timeout
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		d := net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
		if control, ok := ctx.Value(dialControlKey{}).(func(string, string, syscall.RawConn) error); ok {
			d.Control = control
		}
		return d.DialContext(ctx, network, addr)
	}
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, InsecureSkipVerify: cfg.InsecureSkipTLSVerify}
	transport.TLSHandshakeTimeout = r.timeout
	transport.OnProxyConnectResponse = func(ctx context.Context, proxy *url.URL, _ *http.Request, response *http.Response) error {
		if trace := requestRegistryTrace(ctx); trace != nil {
			trace.mu.Lock()
			trace.proxyEstablished = response.StatusCode == http.StatusOK
			trace.mu.Unlock()
			trace.event("代理 CONNECT", "proxy_connect_response", false, "proxy", registryLogSafeURL(proxy), "upstream_status", response.StatusCode)
		}
		if response.StatusCode != http.StatusOK {
			return &RegistryError{Code: "REGISTRY_PROXY", status: response.StatusCode}
		}
		return nil
	}
	r.HTTP = &http.Client{Transport: transport, Jar: newRegistryCookies(r.origin), CheckRedirect: registryRedirect}
	return r
}

// 界面、连接快照和 HTTP 客户端共用协议解析；显式地址协议优先于无协议地址的 HTTP 开关。
func RegistryEndpoint(cfg config.RegistryConfig) (string, error) {
	address := strings.TrimSpace(cfg.Server)
	if !strings.Contains(address, "://") {
		scheme := "https://"
		if cfg.Insecure {
			scheme = "http://"
		}
		address = scheme + address
	}
	origin := parseRegistryOrigin(address)
	if origin == nil {
		return "", &RegistryError{Code: "REGISTRY_ADDRESS_INVALID", stage: registryAPI}
	}
	return origin.String(), nil
}

// 同源的认证挑战、重试和后续分页共享网关会话。重定向到对象存储时不携带仓库 Cookie。
type registryCookies struct {
	origin *url.URL
	jar    *cookiejar.Jar
}

func newRegistryCookies(origin *url.URL) *registryCookies {
	jar, _ := cookiejar.New(nil)
	return &registryCookies{origin: origin, jar: jar}
}

func (j *registryCookies) Cookies(u *url.URL) []*http.Cookie {
	if !registryOriginEqual(j.origin, u) {
		return nil
	}
	return j.jar.Cookies(u)
}

func (j *registryCookies) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if registryOriginEqual(j.origin, u) {
		j.jar.SetCookies(u, cookies)
	}
}

func RegistryCAPool(pem string) (*x509.CertPool, error) {
	if pem == "" {
		return nil, nil
	}
	pool := x509.NewCertPool()
	if len(pem) > 512<<10 || !pool.AppendCertsFromPEM([]byte(pem)) {
		return nil, &RegistryError{Code: "REGISTRY_CA_INVALID", stage: registryAPI}
	}
	return pool, nil
}

func RegistryAuthOrigin(address string) (string, error) {
	u := parseRegistryOrigin(address)
	if u == nil || u.Scheme != "https" {
		return "", &RegistryError{Code: "REGISTRY_AUTH_ENDPOINT", stage: registryAuth}
	}
	return u.String(), nil
}

func parseRegistryOrigin(address string) *url.URL {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil
		}
	}
	u.Path = ""
	return u
}

func registryOriginEqual(a, b *url.URL) bool {
	if a == nil || b == nil || a.Scheme != b.Scheme || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return port(a) == port(b)
}

func registryRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if trace := requestRegistryTrace(req.Context()); trace != nil {
		trace.event("", "redirect", false, "redirect_to", trace.scrub(registryLogSafeURL(req.URL)), "redirect_count", len(via))
	}
	if len(via) > 5 || req.URL.User != nil || (req.URL.Scheme != "https" && req.URL.Scheme != "http") ||
		(via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https") {
		return &RegistryError{Code: "REGISTRY_REDIRECT"}
	}
	if !registryOriginEqual(req.URL, via[0].URL) {
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
	}
	if !registryOriginEqual(req.URL, via[len(via)-1].URL) {
		req.Header.Del("Referer")
	}
	return nil
}

// Ping 验证 Registry V2 可达性。匿名可访问的 /v2/ 不发送登录凭据。
func (r *Registry) Ping(ctx context.Context) (authenticated bool, err error) {
	resp, authenticated, err := r.get(ctx, "/v2/")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || !registryOriginEqual(resp.Request.URL, r.origin) ||
		(resp.Request.URL.Path != "/v2/" && resp.Request.URL.Path != "/v2") {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return false, &RegistryError{Code: "REGISTRY_ENDPOINT_NOT_FOUND", stage: registryAPI}
	}
	if resp.StatusCode != http.StatusOK {
		return false, registryHTTPError(resp, registryAPI)
	}
	// 与 v2 一样等到入口响应正文完成，不能把只返回响应头的停滞接口判成连接成功。
	const maxPingBody = 64 << 10
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPingBody+1))
	if readErr != nil {
		problem := registryTransportError(registryAPI, readErr)
		problem.phase = registryReadBody
		return false, registryResponseProblem(resp, problem)
	}
	if len(raw) > maxPingBody {
		return false, registryJSONError(resp, registryAPI, fmt.Errorf("registry root response exceeds %d bytes", maxPingBody))
	}
	return authenticated, nil
}

// 调用方的 context 约束整个业务操作。每次 HTTP 交换等待响应头和读取正文时分别检测停滞，
// 避免标签持续传输时被 http.Client.Timeout 的整次请求上限截断。
func (r *Registry) request(client *http.Client, req *http.Request, stage string) (*http.Response, error) {
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	trace := r.newTrace(req.WithContext(ctx), stage, cancel)
	ctx = context.WithValue(ctx, registryTraceKey{}, trace)
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace.clientTrace())))
	if err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(err, cause) {
			// 保留 net.OpError / DNSError / CertificateVerificationError 的原始链。
			err = errors.Join(err, cause)
		}
		problem := trace.failure(err)
		problem.stage = stage
		trace.finish(problem)
		cancel(nil)
		return nil, problem
	}
	trace.mu.Lock()
	trace.response = resp
	trace.mu.Unlock()
	trace.event(registryReadBody, "response_headers", true, "upstream_status", resp.StatusCode, "protocol", resp.Proto)
	resp.Body = &registryResponseBody{ReadCloser: resp.Body, trace: trace, ctx: ctx, cancel: cancel}
	return resp, nil
}

type registryResponseBody struct {
	io.ReadCloser
	trace  *registryTrace
	ctx    context.Context
	cancel context.CancelCauseFunc
}

func (b *registryResponseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		if cause := context.Cause(b.ctx); cause != nil && !errors.Is(err, cause) {
			err = errors.Join(err, cause)
		}
	}
	b.trace.read(n, err)
	return n, err
}

func (b *registryResponseBody) Close() error {
	defer b.cancel(nil)
	err := b.ReadCloser.Close()
	b.trace.finish(err)
	return err
}

func (r *Registry) get(ctx context.Context, path string) (*http.Response, bool, error) {
	if r.configError != nil {
		registryLogger(ctx).ErrorContext(ctx, "镜像仓库配置无效", "registry_origin", r.Host,
			"ca_source", r.caSource, "error", r.configError.Error())
		return nil, false, r.configError
	}
	do := func(auth string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.Host+path, nil)
		if err != nil {
			return nil, &RegistryError{Code: "REGISTRY_ADDRESS_INVALID", stage: registryAPI}
		}
		if _, kind := registryPath(path); kind == "manifests" {
			req.Header.Set("Accept", registryAccept)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return r.request(r.HTTP, req, registryAPI)
	}
	scope := registryScope(path)
	r.mu.Lock()
	auth := r.authorizations[scope]
	if auth.header == "" || !auth.expires.IsZero() && !time.Now().Before(auth.expires) {
		auth = registryAuthorization{header: r.basicAuthorization}
	}
	r.mu.Unlock()
	resp, err := do(auth.header)
	if err != nil {
		return nil, false, err
	}
	if resp.StatusCode == http.StatusUnauthorized && registryOriginEqual(resp.Request.URL, r.origin) {
		// The registry rejected the credential it was sent (revoked token, rotated key): never hand the same
		// header out of the cache again, or every request fails until the cached entry expires.
		if auth.header != "" {
			r.mu.Lock()
			if cached, ok := r.authorizations[scope]; ok && cached.header == auth.header {
				delete(r.authorizations, scope)
			}
			if r.basicAuthorization == auth.header {
				r.basicAuthorization = ""
			}
			r.mu.Unlock()
		}
		challenge := resp.Header.Values("WWW-Authenticate")
		params, basic := registryChallenges(challenge)
		attrs := []any{"scope", scope, "basic_offered", basic, "bearer_offered", params != nil}
		if realm, parseErr := url.Parse(params["realm"]); parseErr == nil && realm.Host != "" {
			attrs = append(attrs, "realm", r.logRedactor(nil)(registryLogSafeURL(realm)))
		}
		registryLogger(ctx).InfoContext(ctx, "镜像仓库认证挑战", attrs...)
		// 读取通常很小的挑战正文以复用 HTTP/1.1 连接，重试可回到同一网关节点。
		const maxChallengeBody = 64 << 10
		var readErr error
		if resp.ContentLength <= maxChallengeBody {
			_, readErr = io.Copy(io.Discard, io.LimitReader(resp.Body, maxChallengeBody))
		}
		resp.Body.Close()
		if readErr != nil {
			problem := registryTransportError(registryAPI, readErr)
			problem.phase = "读取认证挑战正文"
			return nil, false, problem
		}
		if auth, err = r.authorizeSingleflight(ctx, challenge, scope); err != nil {
			return nil, false, err
		}
		if !auth.expires.IsZero() {
			// 令牌已经由认证服务签发，标签页拒绝 n 参数时仍可按同一作用域复用。
			r.mu.Lock()
			now := time.Now()
			if len(r.authorizations) >= 64 {
				for k, v := range r.authorizations {
					if !v.expires.IsZero() && !now.Before(v.expires) {
						delete(r.authorizations, k)
					}
				}
				if len(r.authorizations) >= 128 {
					clear(r.authorizations)
				}
			}
			r.authorizations[scope] = auth
			r.mu.Unlock()
		}
		if resp, err = do(auth.header); err != nil {
			return nil, false, err
		}
		if auth.expires.IsZero() && registryOriginEqual(resp.Request.URL, r.origin) &&
			(resp.StatusCode < 400 || resp.StatusCode == http.StatusNotFound) {
			r.mu.Lock()
			r.basicAuthorization = auth.header
			delete(r.authorizations, scope)
			r.mu.Unlock()
		}
	}
	return resp, auth.header != "" && r.username != "" && r.password != "" && registryOriginEqual(resp.Request.URL, r.origin), nil
}

func registryPath(path string) (string, string) {
	resource, _, _ := strings.Cut(strings.TrimPrefix(path, "/v2/"), "?")
	last := strings.LastIndexByte(resource, '/')
	if last < 0 {
		return "", ""
	}
	parent := strings.LastIndexByte(resource[:last], '/')
	if parent < 0 {
		return "", ""
	}
	return resource[:parent], resource[parent+1 : last]
}

func registryScope(path string) string {
	repo, kind := registryPath(path)
	switch kind {
	case "tags", "manifests", "blobs":
		return "repository:" + repo + ":pull"
	}
	return ""
}

var registryAuthParameter = regexp.MustCompile(`^([a-zA-Z0-9_-]+)[ \t]*=[ \t]*(?:"((?:\\.|[^"\\])*)"|([^ \t]+))$`)

func registryChallenges(headers []string) (bearer map[string]string, basic bool) {
	for _, header := range headers {
		for len(header) > 0 {
			segment, rest := cutRegistryAuthParameter(header)
			header = rest
			segment = strings.TrimSpace(segment)
			scheme, parameter := segment, ""
			if i := strings.IndexAny(segment, " \t"); i >= 0 {
				scheme, parameter = segment[:i], strings.TrimSpace(segment[i+1:])
			}
			switch strings.ToLower(scheme) {
			case "basic":
				basic = true
			case "bearer":
				params := map[string]string{}
				for {
					match := registryAuthParameter.FindStringSubmatch(strings.TrimSpace(parameter))
					if match != nil {
						value := match[2]
						if match[3] != "" {
							value = match[3]
						}
						params[strings.ToLower(match[1])] = value
					} else if parameter != "" {
						break
					}
					if header == "" {
						break
					}
					parameter, rest = cutRegistryAuthParameter(header)
					if !registryAuthParameter.MatchString(strings.TrimSpace(parameter)) {
						break
					}
					header = rest
				}
				if bearer == nil || bearer["realm"] == "" && params["realm"] != "" {
					bearer = params
				}
			}
		}
	}
	return bearer, basic
}

func cutRegistryAuthParameter(header string) (string, string) {
	var quoted, escaped bool
	for i, ch := range header {
		if escaped {
			escaped = false
			continue
		}
		switch ch {
		case '\\':
			escaped = quoted
		case '"':
			quoted = !quoted
		case ',':
			if !quoted {
				return header[:i], header[i+1:]
			}
		}
	}
	return header, ""
}

func (r *Registry) authorizeSingleflight(ctx context.Context, challenge []string, scope string) (registryAuthorization, error) {
	key := scope + "\x00" + strings.Join(challenge, "\n")
	for {
		r.mu.Lock()
		if auth, ok := r.authorizations[scope]; ok && auth.header != "" && (auth.expires.IsZero() || time.Now().Before(auth.expires)) {
			r.mu.Unlock()
			return auth, nil
		}
		if existing, ok := r.authInFlight[key]; ok {
			r.mu.Unlock()
			select {
			case <-existing.done:
				if existing.err != nil && ctx.Err() == nil && errors.Is(existing.err, context.Canceled) {
					continue
				}
				return existing.auth, existing.err
			case <-ctx.Done():
				return registryAuthorization{}, registryTransportError(registryAuth, ctx.Err())
			}
		}
		flight := &authFlight{done: make(chan struct{})}
		r.authInFlight[key] = flight
		r.mu.Unlock()

		auth, err := r.authorize(ctx, challenge, scope)
		flight.auth, flight.err = auth, err
		r.mu.Lock()
		delete(r.authInFlight, key)
		r.mu.Unlock()
		close(flight.done)
		return auth, err
	}
}

func (r *Registry) cachedConfigBlob(key string) (store.Row, bool) {
	r.blobMu.Lock()
	defer r.blobMu.Unlock()
	for i, entry := range r.blobCache {
		if entry.key == key {
			copy(r.blobCache[1:i+1], r.blobCache[:i])
			r.blobCache[0] = entry
			return entry.body, true
		}
	}
	return nil, false
}

func (r *Registry) storeConfigBlob(key string, body store.Row) {
	const capacity = 256
	r.blobMu.Lock()
	defer r.blobMu.Unlock()
	for i, entry := range r.blobCache {
		if entry.key == key {
			entry.body = body
			copy(r.blobCache[1:i+1], r.blobCache[:i])
			r.blobCache[0] = entry
			return
		}
	}
	if len(r.blobCache) == capacity {
		r.blobCache = r.blobCache[:capacity-1]
	}
	r.blobCache = append(r.blobCache, blobCacheEntry{})
	copy(r.blobCache[1:], r.blobCache[:len(r.blobCache)-1])
	r.blobCache[0] = blobCacheEntry{key: key, body: body}
}

func (r *Registry) authorize(ctx context.Context, challenge []string, scope string) (registryAuthorization, error) {
	params, basic := registryChallenges(challenge)
	if params == nil {
		// 兼容省略 WWW-Authenticate 的旧仓库。挑战由原配置仓库直接返回。
		if !basic && strings.TrimSpace(strings.Join(challenge, "")) != "" {
			registryLogger(ctx).ErrorContext(ctx, "镜像仓库认证挑战不受支持", "code", "REGISTRY_AUTH_CHALLENGE", "scope", scope)
			return registryAuthorization{}, &RegistryError{Code: "REGISTRY_AUTH_CHALLENGE", stage: registryAPI}
		}
		if r.username == "" || r.password == "" {
			return registryAuthorization{}, registryStatusError(registryAPI, http.StatusUnauthorized)
		}
		return registryAuthorization{header: "Basic " + base64.StdEncoding.EncodeToString([]byte(r.username+":"+r.password))}, nil
	}
	u, err := url.Parse(params["realm"])
	if err != nil || (u.Scheme != "https" && !(r.origin.Scheme == "http" && registryOriginEqual(u, r.origin))) || u.Hostname() == "" || u.User != nil || u.Fragment != "" || !r.trustsRealm(u) {
		registryLogger(ctx).ErrorContext(ctx, "镜像仓库认证端点被拒绝", "code", "REGISTRY_AUTH_ENDPOINT",
			"realm", r.logRedactor(nil)(registryLogSafeURL(u)), "trusted_auth_origin", registryLogSafeURL(r.authOrigin))
		return registryAuthorization{}, &RegistryError{Code: "REGISTRY_AUTH_ENDPOINT", stage: registryAuth}
	}
	q := u.Query()
	if params["service"] != "" {
		q.Set("service", params["service"])
	}
	if params["scope"] != "" {
		scope = params["scope"]
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	if r.username != "" {
		q.Set("account", r.username)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return registryAuthorization{}, &RegistryError{Code: "REGISTRY_AUTH_ENDPOINT", stage: registryAuth}
	}
	if r.username != "" && r.password != "" {
		req.SetBasicAuth(r.username, r.password)
	}
	client := *r.HTTP
	if !registryOriginEqual(u, r.origin) {
		client.Jar = newRegistryCookies(u)
	}
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !registryOriginEqual(next.URL, u) {
			return &RegistryError{Code: "REGISTRY_AUTH_ENDPOINT"}
		}
		return registryRedirect(next, via)
	}
	resp, err := r.request(&client, req, registryAuth)
	if err != nil {
		return registryAuthorization{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return registryAuthorization{}, registryHTTPError(resp, registryAuth)
	}
	const maxTokenResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponse+1))
	if err != nil {
		problem := registryTransportError(registryAuth, err)
		problem.phase = registryReadBody
		return registryAuthorization{}, problem
	}
	var body struct {
		Token       string          `json:"token"`
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
	}
	parseErr := json.Unmarshal(raw, &body)
	if len(raw) > maxTokenResponse || parseErr != nil {
		return registryAuthorization{}, registryJSONError(resp, registryAuth, parseErr)
	}
	token := body.Token
	if token == "" {
		token = body.AccessToken
	}
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return registryAuthorization{}, registryJSONError(resp, registryAuth, fmt.Errorf("token missing or contains a newline"))
	}
	lifetime, err := strconv.Atoi(strings.Trim(string(body.ExpiresIn), `"`))
	if err != nil || lifetime <= 0 {
		lifetime = 60
	}
	expires := time.Now().Add(time.Duration(max(1, min(lifetime, 86400)-10)) * time.Second)
	return registryAuthorization{header: "Bearer " + token, expires: expires}, nil
}

func (r *Registry) trustsRealm(realm *url.URL) bool {
	if r.authOrigin != nil {
		return registryOriginEqual(realm, r.authOrigin)
	}
	return registryOriginEqual(realm, r.origin) || r.origin.Scheme == "https" && !r.skipTLSVerify
}

func registryStatusError(stage string, status int) *RegistryError {
	code := "REGISTRY_UPSTREAM"
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		code = "REGISTRY_AUTH_FAILED"
	case http.StatusProxyAuthRequired:
		code = "REGISTRY_PROXY"
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		code = "REGISTRY_TIMEOUT"
	}
	return &RegistryError{Code: code, stage: stage, status: status}
}

func registryTransportError(stage string, err error) *RegistryError {
	var passed *RegistryError
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var netError net.Error
	var connection *net.OpError
	code := "REGISTRY_NETWORK"
	switch {
	case errors.As(err, &passed):
		copy := *passed
		if err != passed {
			copy.cause = err
		}
		if stage != "" {
			copy.stage = stage
		}
		return &copy
	case errors.Is(err, context.DeadlineExceeded):
		code = "REGISTRY_TIMEOUT"
	case errors.Is(err, context.Canceled):
		code = "REGISTRY_CANCELLED"
	case errors.As(err, &connection) && connection.Op == "proxyconnect":
		code = "REGISTRY_PROXY"
	case errors.As(err, &dns):
		code = "REGISTRY_DNS"
	case errors.As(err, &cert), errors.As(err, &record):
		code = "REGISTRY_TLS"
	case errors.As(err, &connection) && connection.Op == "remote error" && strings.HasPrefix(connection.Err.Error(), "tls:"):
		code = "REGISTRY_TLS"
	case errors.As(err, &netError) && netError.Timeout():
		code = "REGISTRY_TIMEOUT"
	}
	return &RegistryError{Code: code, stage: stage, cause: err}
}

type dialControlKey struct{}

// WithDialControl makes registry requests made with ctx check every dialed address with control (for example to
// refuse loopback and link-local targets for registries registered by environment users).
func WithDialControl(ctx context.Context, control func(network, address string, conn syscall.RawConn) error) context.Context {
	return context.WithValue(ctx, dialControlKey{}, control)
}
