package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"strconv"
	"time"

	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/security"
)

var requestIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,64}$`)

type apiLogWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	code        string
	diagnostic  string
}

func (w *apiLogWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *apiLogWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		w.status = status
		w.wroteHeader = true
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *apiLogWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(p)
}

func isRoutinePollRequest(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	switch r.Pattern {
	case "GET /api/deployments":
		q := r.URL.Query()
		return q.Get("attention") == "approvals" && q.Get("limit") == "1"
	case "GET /api/jobs/{id}/log", "GET /api/deployments/{id}/log":
		return true
	}
	return false
}

func logAPIRequest(next http.Handler, w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	id := r.Header.Get("X-Request-ID")
	if !requestIDPattern.MatchString(id) {
		id = security.Random(12)
	}
	out := &apiLogWriter{ResponseWriter: w, status: http.StatusOK}
	out.Header().Set("X-Request-ID", id)
	r = r.WithContext(buildengine.WithRegistryLog(r.Context(), "request_id", id))
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("API panic", "request_id", id, "method", r.Method, "route", r.Pattern, "path", r.URL.Path, "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
			out.code = "INTERNAL_ERROR"
			if !out.wroteHeader {
				write(out, 500, map[string]string{"detail": "请求处理失败，请稍后重试", "code": out.code})
			} else {
				out.status = 500
			}
		}
		durationMs := time.Since(start).Milliseconds()
		level := slog.LevelInfo
		if out.status >= 500 {
			level = slog.LevelError
		} else if out.status >= 400 {
			level = slog.LevelWarn
		} else if durationMs < 1000 && isRoutinePollRequest(r) {
			level = slog.LevelDebug
		}
		attrs := []slog.Attr{slog.String("request_id", id), slog.String("method", r.Method), slog.String("route", r.Pattern),
			slog.Int("status", out.status), slog.Int64("duration_ms", durationMs)}
		if r.Pattern == "" || r.Pattern == "GET /" {
			attrs = append(attrs, slog.String("path", r.URL.Path))
		}
		if object, err := strconv.ParseInt(r.PathValue("id"), 10, 64); err == nil {
			attrs = append(attrs, slog.Int64("object_id", object))
		}
		if out.code != "" {
			attrs = append(attrs, slog.String("code", out.code))
		}
		if out.diagnostic != "" {
			attrs = append(attrs, slog.String("diagnostic", out.diagnostic))
		}
		if errors.Is(r.Context().Err(), context.Canceled) {
			attrs = append(attrs, slog.Bool("client_canceled", true))
		}
		slog.LogAttrs(r.Context(), level, "API 请求完成", attrs...)
	}()
	next.ServeHTTP(out, r)
}
