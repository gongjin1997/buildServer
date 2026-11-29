// Package server 处理 HTTP 协议、鉴权、审计和应用组装。
package server

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/access"
	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
	"swr.local/swr-builder/internal/version"
	"sync"
	"sync/atomic"
	"time"
)

type APIError struct {
	Status       int
	Code, Detail string
}

func (e *APIError) Error() string                { return e.Detail }
func fail(status int, code, detail string) error { return &APIError{status, code, detail} }
func invalid(detail string) error                { return fail(400, "VALIDATION_ERROR", detail) }
func forbidden() error                           { return fail(403, "FORBIDDEN", "没有执行此操作的权限") }
func missing() error                             { return fail(404, "NOT_FOUND", "资源不存在或没有访问权限") }
func conflict(detail string) error               { return fail(409, "REVISION_CONFLICT", detail) }

type Handler func(*Request) (any, error)
type Route struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	Permission string `json:"permission"`
	Public     bool   `json:"public"`
	Deployment bool   `json:"deployment"`
}
type Request struct {
	W       http.ResponseWriter
	R       *http.Request
	User    *access.Principal
	Session string
	Server  *Server
	// resourceAccess memoizes resource visibility by scope for one request; list endpoints check hundreds of
	// resources that share a handful of scopes (OLD-ENV-09).
	// Copies of a request share the cache; entries are keyed by principal as well.
	resourceAccess *accessCache
}

type accessCache struct {
	mu    sync.Mutex
	items map[string]bool
}

func (q *Request) Context() context.Context { return q.R.Context() }
func (q *Request) ID() int64                { v, _ := strconv.ParseInt(q.R.PathValue("id"), 10, 64); return v }
func (q *Request) Body() (store.Row, error) {
	var m store.Row
	d := json.NewDecoder(http.MaxBytesReader(q.W, q.R.Body, 2<<20))
	d.UseNumber()
	if e := d.Decode(&m); e != nil || m == nil {
		return nil, invalid("请求必须是 JSON 对象")
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return nil, invalid("请求包含多余内容")
	}
	return m, nil
}
func (q *Request) Int(name string) int64 {
	n, _ := strconv.ParseInt(q.R.URL.Query().Get(name), 10, 64)
	return n
}
func (q *Request) Audit(action string, id any) {
	q.Server.audit(q.Context(), q.User, action, store.String(id), q.R.RemoteAddr)
}
func (q *Request) AuditContext(action string, id any, fields store.Row) {
	q.Server.writeAudit(q.Context(), q.User, action, store.String(id), q.R.RemoteAddr, auditContext(fields))
}

type kubeClientEntry struct {
	key    string
	client *delivery.KubeClient
}

type kubeClientCache struct {
	sync.Mutex
	entries []kubeClientEntry
}

func (c *kubeClientCache) get(key string) *delivery.KubeClient {
	c.Lock()
	defer c.Unlock()
	for i, entry := range c.entries {
		if entry.key == key {
			copy(c.entries[1:i+1], c.entries[:i])
			c.entries[0] = entry
			return entry.client
		}
	}
	return nil
}

func (c *kubeClientCache) put(key string, client *delivery.KubeClient) {
	const capacity = 24
	c.Lock()
	defer c.Unlock()
	for i, entry := range c.entries {
		if entry.key == key {
			entry.client = client
			copy(c.entries[1:i+1], c.entries[:i])
			c.entries[0] = entry
			return
		}
	}
	if len(c.entries) == capacity {
		if old := c.entries[capacity-1].client; old != nil && old.HTTP != nil {
			old.HTTP.CloseIdleConnections()
		}
		c.entries = c.entries[:capacity-1]
	}
	c.entries = append(c.entries, kubeClientEntry{})
	copy(c.entries[1:], c.entries[:len(c.entries)-1])
	c.entries[0] = kubeClientEntry{key: key, client: client}
}

type Server struct {
	workerWG        sync.WaitGroup
	settingsMu      sync.Mutex
	settings        atomic.Pointer[liveSettings]
	DB              *store.DB
	Box             *security.Box
	registryClients registryClients
	kubeClients     kubeClientCache
	cceCertificates cceCertificateCache
	Config          config.Config
	webRoot         string
	Mux             *http.ServeMux
	Routes          []Route
	mu              sync.Mutex
	failed          map[string][]time.Time
	loginSlots      chan struct{}
	cancelBuild     map[int64]context.CancelFunc
	cancelDeploy    map[int64]context.CancelFunc
	WorkerID        string
	endpointChecks  endpointCheckLimiter
}

func New(db *store.DB, box *security.Box, c config.Config) *Server {
	webRoot, _ := filepath.Abs(c.WebDir)
	s := &Server{DB: db, Box: box, Config: c, webRoot: webRoot, Mux: http.NewServeMux(), failed: map[string][]time.Time{}, loginSlots: make(chan struct{}, max(2, runtime.NumCPU()/2)), cancelBuild: map[int64]context.CancelFunc{}, cancelDeploy: map[int64]context.CancelFunc{}, WorkerID: security.Random(16)}
	s.authRoutes()
	s.catalogRoutes()
	s.recycleRoutes()
	s.artifactRoutes()
	s.connectionRoutes()
	s.projectRegistryRoutes()
	s.appTargetRoutes()
	s.environmentRoutes()
	s.configCopyRoutes()
	s.configTransferRoutes()
	s.deploymentWorkspaceRoutes()
	s.workloadTemplateRoutes()
	s.configReleaseRoutes()
	s.configurationRoutes()
	s.resourceRoutes()
	s.serviceRoutes()
	s.serviceLiveConfigRoutes()
	s.clusterSnapshotRoutes()
	s.cceBaselineRoutes()
	s.unitDraftRoutes()
	s.importRoutes()
	s.buildRoutes()
	s.deploymentRoutes()
	s.systemRoutes()
	s.workspaceRoutes()
	s.Mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if db == nil || db.SQL.PingContext(ctx) != nil {
			write(w, 503, store.Row{"status": "unavailable"})
			return
		}
		payload := store.Row{"status": "ok", "version": version.Version}
		if version.Release != "" {
			payload["release"] = version.Release
		}
		if version.Commit != "" {
			payload["commit"] = version.Commit
		}
		write(w, 200, payload)
	})
	s.Mux.HandleFunc("GET /", s.static)
	return s
}
func (s *Server) Handle(method, path, permission string, public, deploy bool, h Handler) {
	if !public && permission != "authenticated" {
		if _, ok := access.Catalog.Permissions[permission]; !ok {
			panic("未登记权限: " + permission)
		}
	}
	s.Routes = append(s.Routes, Route{method, path, permission, public, deploy})
	s.Mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if method != "GET" && method != "HEAD" && r.Header.Get("X-Requested-With") != "XMLHttpRequest" && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			s.writeError(w, fail(403, "CSRF_HEADER_REQUIRED", "请从平台页面提交此操作"))
			return
		}
		q := &Request{W: w, R: r, Server: s}
		q.R = q.R.WithContext(buildengine.WithRegistryLog(q.Context(), "api_route", path, "object_id", q.ID()))
		var e error
		if !public {
			q.User, q.Session, e = s.authenticate(r)
			if e != nil {
				s.writeError(w, e)
				return
			}
			if store.Bool(q.User.User["must_change_password"]) {
				allowed := q.Session != "" && (method == "GET" && path == "/api/auth/me" ||
					method == "POST" && path == "/api/auth/logout" ||
					method == "PUT" && path == "/api/account/password")
				if !allowed {
					s.writeError(w, fail(403, "PASSWORD_CHANGE_REQUIRED", "请先修改初始密码"))
					return
				}
			}
			if permission != "authenticated" && !q.User.Any(permission) {
				s.writeError(w, forbidden())
				return
			}
			if deploy && !s.current().General.DeployEnabled {
				s.writeError(w, fail(409, "DEPLOY_DISABLED", "应用发布模块已关闭"))
				return
			}
		}
		if path == "/api/apps/{id}/build-versions" || path == "/api/apps/{id}/preview" || path == "/api/services/{id}/runtime" {
			slog.Debug("开始读取", "request_id", w.Header().Get("X-Request-ID"), "route", path, "object_id", q.ID())
		}
		v, e := h(q)
		if e != nil {
			s.writeError(w, e)
			return
		}
		if v == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		write(w, 200, v)
	})
}
func (s *Server) setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	if s.Config.Server.SecureCookie {
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.setSecurityHeaders(w)
	if strings.HasPrefix(r.URL.Path, "/api/") {
		logAPIRequest(s.Mux, w, r)
		return
	}
	defer func() {
		if e := recover(); e != nil {
			slog.Error("请求处理失败", "path", r.URL.Path, "error", fmt.Sprint(e))
			s.writeError(w, fail(500, "INTERNAL_ERROR", "请求处理失败，请稍后重试"))
		}
	}()
	s.Mux.ServeHTTP(w, r)
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func (s *Server) writeError(w http.ResponseWriter, e error) {
	a := &APIError{500, "INTERNAL_ERROR", "操作未完成，请稍后重试"}
	var ae *APIError
	if errors.As(e, &ae) {
		a = ae
	} else if errors.Is(e, sql.ErrNoRows) {
		a = &APIError{404, "NOT_FOUND", "资源不存在或没有访问权限"}
	} else {
		var sqlState interface{ SQLState() string }
		if errors.As(e, &sqlState) && strings.HasPrefix(sqlState.SQLState(), "23") {
			a = &APIError{409, "CONFLICT", "资源名称已存在或仍被引用，请检查后重试"}
		} else {
			slog.Error("业务请求失败", "request_id", w.Header().Get("X-Request-ID"), "error_type", fmt.Sprintf("%T", e))
		}
	}
	if out, ok := w.(*apiLogWriter); ok {
		out.code = a.Code
		// These codes carry fixed registry diagnostics, independent of the upstream response body.
		if a.Status >= 500 && strings.HasPrefix(a.Code, "REGISTRY_") && a.Code != "REGISTRY_UNAVAILABLE" || a.Code == "RUNTIME_TIMEOUT" || a.Code == "RUNTIME_ACCESS_DENIED" {
			out.diagnostic = a.Detail
		}
	}
	write(w, a.Status, store.Row{"detail": a.Detail, "code": a.Code})
}
func (s *Server) audit(ctx context.Context, p *access.Principal, action, target, ip string) {
	s.writeAudit(ctx, p, action, target, ip, nil)
}
func (s *Server) writeAudit(ctx context.Context, p *access.Principal, action, target, ip string, fields store.Row) {
	if e := insertAudit(ctx, s.DB.SQL, p, action, target, ip, fields); e != nil {
		slog.Error("审计保存失败", "action", action)
	}
}
func insertAudit(ctx context.Context, db store.Queryer, p *access.Principal, action, target, ip string, fields store.Row) error {
	user := ""
	if p != nil {
		user = store.String(p.User["username"])
	}
	detail := ""
	if len(fields) > 0 {
		detail = store.JSON(fields)
	}
	_, err := db.ExecContext(ctx, "INSERT INTO audit_logs(created_at,username,action,target,detail,ip) VALUES(CURRENT_TIMESTAMP,$1,$2,$3,$4,$5)", user, action, target, detail, auditHost(ip))
	return err
}

// auditHost drops the client port from a request address; the audit keeps only the host.
func auditHost(addr string) string {
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		s.writeError(w, missing())
		return
	}
	root := s.webRoot
	if root == "" {
		var e error
		root, e = filepath.Abs(s.Config.WebDir)
		if e != nil {
			http.Error(w, "静态资源路径错误", 500)
			return
		}
	}
	clean := filepath.Clean("/" + r.URL.Path)
	target := filepath.Join(root, clean)
	if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	if st, e := os.Stat(target); e == nil && !st.IsDir() {
		if clean == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		} else if strings.Contains(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		serveStaticFile(w, r, target)
		return
	}
	if strings.HasPrefix(clean, "/assets/") {
		http.NotFound(w, r)
		return
	}
	index := filepath.Join(root, "index.html")
	if _, e := os.Stat(index); e != nil {
		http.Error(w, "前端尚未构建，请执行 cd web && npm run build", 503)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	serveStaticFile(w, r, index)
}

func compressibleStatic(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".mjs", ".css", ".html", ".svg", ".json", ".map":
		return true
	default:
		return false
	}
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz *gzip.Writer
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	return g.gz.Write(p)
}

func serveStaticFile(w http.ResponseWriter, r *http.Request, target string) {
	if !compressibleStatic(target) || r.Method == http.MethodHead || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") || r.Header.Get("Range") != "" {
		http.ServeFile(w, r, target)
		return
	}
	f, err := os.Open(target)
	if err != nil {
		http.ServeFile(w, r, target)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 1024 {
		http.ServeFile(w, r, target)
		return
	}
	w.Header().Add("Vary", "Accept-Encoding")
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Del("Content-Length")
	gz, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		w.Header().Del("Content-Encoding")
		http.ServeFile(w, r, target)
		return
	}
	defer gz.Close()
	http.ServeContent(&gzipResponseWriter{ResponseWriter: w, gz: gz}, r, st.Name(), st.ModTime(), f)
}
func pagination(q *Request) (int, int) {
	limit := int(q.Int("limit"))
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	offset := int(q.Int("offset"))
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}
func page(q *Request, rows []store.Row) store.Row {
	limit, offset := pagination(q)
	total := len(rows)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return store.Row{"items": rows[offset:end], "total": total}
}
func required(m store.Row, key string, max int) (string, error) {
	v, ok := m[key].(string)
	v = strings.TrimSpace(v)
	if !ok || v == "" || len([]rune(v)) > max {
		return "", invalid(key + " 不能为空且不能超过长度限制")
	}
	return v, nil
}
func nullable(v any) any {
	if store.Int(v) == 0 {
		return nil
	}
	return store.Int(v)
}
func only(m store.Row, keys ...string) error {
	set := map[string]bool{}
	for _, k := range keys {
		set[k] = true
	}
	for k := range m {
		if !set[k] {
			return invalid("不支持的字段: " + k)
		}
	}
	return nil
}
func now() string { return time.Now().UTC().Format(time.RFC3339) }
