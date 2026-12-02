package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

// discardResponse satisfies handlers that set response headers; nothing is sent anywhere.
type discardResponse struct{ header http.Header }

func (d discardResponse) Header() http.Header         { return d.header }
func (d discardResponse) Write(b []byte) (int, error) { return len(b), nil }
func (d discardResponse) WriteHeader(int)             {}

// systemPrincipal acts for work the platform starts itself, such as applying a site seed bundle. Records that
// need an owner use the first enabled platform administrator; the audit trail shows the given name instead.
func (s *Server) systemPrincipal(ctx context.Context, name string) (*access.Principal, error) {
	owner, err := s.DB.One(ctx, `SELECT u.id FROM users u JOIN role_bindings b ON b.subject_type='user' AND b.subject_id=u.id
 WHERE b.role='platform_admin' AND b.scope_type='global' AND u.enabled=TRUE AND u.deleted_at IS NULL ORDER BY u.id LIMIT 1`)
	if err != nil {
		return nil, fmt.Errorf("没有可用的平台管理员账号：%w", err)
	}
	return &access.Principal{User: store.Row{"id": owner["id"], "username": name, "display_name": name, "enabled": true},
		Global: access.Expand([]string{"*"}, "global"), Projects: map[int64]map[string]bool{}, Environments: map[int64]map[string]bool{},
		Namespaces: map[int64]map[string]bool{}, ProductionNamespaces: map[int64]bool{}, ProductionEnvironments: map[int64]bool{}, ProductionRegistries: map[int64]bool{}}, nil
}

// internalRequest builds the request a handler would receive over HTTP. It skips authentication on purpose:
// only code inside this process can call it, with a principal it built itself.
func (s *Server) internalRequest(ctx context.Context, actor *access.Principal, method, target string, path map[string]string, body any) (*Request, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	r, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	for name, value := range path {
		r.SetPathValue(name, value)
	}
	return &Request{W: discardResponse{http.Header{}}, R: r, User: actor, Server: s}, nil
}

// internalCall runs a registered route handler in-process and returns what the handler returns.
func (s *Server) internalCall(ctx context.Context, actor *access.Principal, method, pattern string, path map[string]string, body any, headers map[string]string) (any, error) {
	handler := s.handlers[method+" "+pattern]
	if handler == nil {
		return nil, fmt.Errorf("没有登记接口 %s %s", method, pattern)
	}
	target := pattern
	for name, value := range path {
		target = strings.ReplaceAll(target, "{"+name+"}", value)
	}
	q, err := s.internalRequest(ctx, actor, method, target, path, body)
	if err != nil {
		return nil, err
	}
	for name, value := range headers {
		q.R.Header.Set(name, value)
	}
	return handler(q)
}
