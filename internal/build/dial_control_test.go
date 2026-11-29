package build

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"swr.local/swr-builder/internal/config"
)

// OLD-ENV-08: a dial guard in the request context applies to registry probes.
func TestRegistryHonorsDialControl(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	reg := NewRegistry(config.RegistryConfig{Server: strings.TrimPrefix(srv.URL, "http://"), Insecure: true})
	blocked := errors.New("blocked target")
	ctx := WithDialControl(context.Background(), func(string, string, syscall.RawConn) error { return blocked })
	if _, err := reg.Ping(ctx); err == nil {
		t.Fatal("a guarded dial must fail")
	}
	if _, err := reg.Ping(context.Background()); err != nil {
		t.Fatalf("unguarded probes still work: %v", err)
	}
}
