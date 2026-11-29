package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

// Regression tests for the old review's build items fixed in .16 (DESIGN §14.2 OLD-BLD-*).

func TestSweepRemovesExpiredWorkDirs(t *testing.T) {
	s := testServer(t)
	s.Config.Build.LogRetentionDays = 180
	ctx := context.Background()
	old := time.Now().Add(-200 * 24 * time.Hour).UTC()
	dirs := map[string]int64{}
	for name, row := range map[string]store.Row{
		"expired":  {"status": "success", "finished_at": old},
		"unknown":  {"status": "unknown", "finished_at": old},
		"recently": {"status": "failed", "finished_at": time.Now().UTC()},
	} {
		id := insertLeasedJob(t, s, "done", time.Now(), "")
		if err := store.Update(ctx, s.DB.SQL, "jobs", id, row); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(s.Config.DataDir, "jobs", store.String(id))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "build.log"), []byte("log"), 0o600); err != nil {
			t.Fatal(err)
		}
		dirs[name] = id
	}
	if err := s.sweepWorkDirs(ctx); err != nil {
		t.Fatal(err)
	}
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(s.Config.DataDir, "jobs", store.String(dirs[name])))
		return err == nil
	}
	if exists("expired") || !exists("unknown") || !exists("recently") {
		t.Fatalf("only builds that ended past the retention period lose their files: expired=%v unknown=%v recent=%v", exists("expired"), exists("unknown"), exists("recently"))
	}
}

func TestLegacyUploadRetryReturnsTheFirstJob(t *testing.T) {
	s, _, _, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	if _, err := s.DB.Exec(ctx, "INSERT INTO project_registry_orgs(project_id,namespace) VALUES(1,'team')"); err != nil {
		t.Fatal(err)
	}
	s.Config.Build.MaxUploadMB = 1
	before, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM jobs")
	if err != nil {
		t.Fatal(err)
	}
	upload := func() (int, store.Row) {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		writer.WriteField("app_id", "1")
		writer.WriteField("mode", "incremental")
		writer.WriteField("request_key", "legacy-retry-0001")
		file, _ := writer.CreateFormFile("files", "orders.jar")
		file.Write([]byte("test build artifact"))
		writer.Close()
		r := httptest.NewRequest("POST", "/api/builds?app_id=1", &body)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var result store.Row
		json.Unmarshal(w.Body.Bytes(), &result)
		return w.Code, result
	}
	code, first := upload()
	if code != 200 {
		t.Fatal(code, first)
	}
	code, second := upload()
	if code != 200 || store.Int(second["id"]) != store.Int(first["id"]) {
		t.Fatalf("a retried legacy upload must not plan a second version: %d %v %v", code, first, second)
	}
	if n, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM jobs"); err != nil || store.Int(n["n"]) != store.Int(before["n"])+1 {
		t.Fatalf("jobs created: %v %v", n, err)
	}
}
