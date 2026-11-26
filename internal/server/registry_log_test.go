package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestRegistryBackendLogCorrelatesProbeAndVersionFailure(t *testing.T) {
	s, _, _, cookie, _ := deploymentFixture(t, false)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		<-r.Context().Done()
	}))
	defer peer.Close()
	status, registry, _ := call(t, s, "POST", "/api/registries", store.Row{"name": "后台诊断仓库", "server": peer.URL,
		"timeout": 1, "username": "private-writer", "password": "private-key"}, cookie, true)
	if status != 200 {
		t.Fatal(status, registry)
	}
	path := "/api/registries/" + store.String(registry["id"])
	for version := 2; version <= 4; version++ {
		status, registry, _ = call(t, s, "PUT", path, store.Row{"name": fmt.Sprintf("后台诊断仓库 %d", version), "base_version": registry["version"]}, cookie, true)
		if status != 200 {
			t.Fatal(status, registry)
		}
	}
	if _, err := s.DB.Exec(t.Context(), "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,'team')", registry["id"]); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "backend.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(log, nil)))
	defer slog.SetDefault(previous)
	if code, result, _ := call(t, s, "POST", path+"/test", nil, cookie, true); code != 200 {
		t.Fatal(code, result)
	}
	request := httptest.NewRequest("GET", "/api/apps/1/build-versions?registry_id="+store.String(registry["id"])+"&registry_version=4", nil)
	request.Header.Set("X-Request-ID", "registry-log-request-123")
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	s.ServeHTTP(response, request)
	if response.Code != 504 || !strings.Contains(response.Body.String(), "等待响应头") {
		t.Fatal(response.Code, response.Body.String())
	}
	for _, private := range []string{peer.URL, "error_chain", "context deadline", "private-key", "private-writer"} {
		if strings.Contains(response.Body.String(), private) {
			t.Fatal("API leaked backend diagnostics", private)
		}
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, required := range []string{peer.URL, `"registry_version":4`, `"probe":"registry_v2_root"`,
		`"credential_purpose":"version_read"`, `"error_chain"`, "context deadline exceeded", `"tag_page":1`, `"default_page_size":true`} {
		if !strings.Contains(text, required) {
			t.Errorf("missing backend diagnostic %s", required)
		}
	}
	for _, secret := range []string{"private-key", "private-writer"} {
		if strings.Contains(text, secret) {
			t.Fatal("backend leaked credential")
		}
	}
	failures := 0
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record["msg"] == "镜像仓库请求完成" && record["level"] == "ERROR" {
			failures++
			if record["request_id"] != "registry-log-request-123" || record["api_route"] != "/api/apps/{id}/build-versions" {
				t.Fatal("lost request correlation", record)
			}
		}
	}
	if failures != 2 {
		t.Fatal("both page attempts must preserve their failure evidence", failures)
	}
}
