package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func isolatedTestDB(t *testing.T) *store.DB {
	t.Helper()
	dsn := os.Getenv("SWR_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("需提供隔离测试 PostgreSQL/openGauss 的 SWR_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	driver := os.Getenv("SWR_TEST_DATABASE_DRIVER")
	admin, e := store.Open(ctx, dsn, driver, 2)
	if e != nil {
		t.Fatal(e)
	}
	name := "swr_v4_test_" + security.HashToken(security.Random(8))[:12]
	createSQL := "CREATE DATABASE " + name
	if driver == "opengauss" {
		createSQL += " ENCODING 'UTF8' LC_COLLATE 'C' LC_CTYPE 'C' TEMPLATE template0 DBCOMPATIBILITY 'PG'"
	}
	if _, e = admin.Exec(ctx, createSQL); e != nil {
		t.Fatal(e)
	}
	u, e := url.Parse(dsn)
	if e != nil {
		t.Fatal(e)
	}
	u.Path = "/" + name
	db, e := store.Open(ctx, u.String(), driver, 5)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.SQL.Close(); admin.Exec(ctx, "DROP DATABASE "+name); admin.SQL.Close() })
	return db
}
func testServer(t *testing.T) *Server {
	t.Helper()
	ctx := context.Background()
	db := isolatedTestDB(t)
	if e := db.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	var c config.Config
	c.DataDir = t.TempDir()
	c.Server.AdminPassword = "TestAdmin1234"
	c.General.SiteName = "测试平台"
	c.General.DeployEnabled = true
	c.Security.PasswordMinLength = 10
	c.Security.SessionHours = 8
	c.Security.MaxLoginFailures = 5
	c.Security.LockMinutes = 15
	s := New(db, security.NewBox(make([]byte, 32)), c)
	if e := s.Bootstrap(ctx); e != nil {
		t.Fatal(e)
	}
	return s
}
func call(t *testing.T, s *Server, method, path string, body any, cookie *http.Cookie, csrf bool) (int, store.Row, *http.Cookie) {
	t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	if csrf {
		r.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var result store.Row
	json.Unmarshal(w.Body.Bytes(), &result)
	var c *http.Cookie
	if cs := w.Result().Cookies(); len(cs) > 0 {
		c = cs[0]
	}
	return w.Code, result, c
}
func loginTest(t *testing.T, s *Server) *http.Cookie {
	status, body, cookie := call(t, s, "POST", "/api/auth/login", store.Row{"username": "admin", "password": "TestAdmin1234"}, nil, true)
	if status != 200 || cookie == nil {
		t.Fatalf("登录失败 %d %v", status, body)
	}
	return cookie
}
func TestLoginCSRFAndEnvironmentVersions(t *testing.T) {
	s := testServer(t)
	status, _, _ := call(t, s, "POST", "/api/auth/login", store.Row{}, nil, false)
	if status != 403 {
		t.Fatal("缺少 CSRF 头必须拒绝")
	}
	c := loginTest(t, s)
	status, body, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "TEST", "name": "测试环境", "tier": "test"}, c, true)
	if status != 200 {
		t.Fatalf("创建环境 %d %v", status, body)
	}
	id := store.Int(body["id"])
	status, body, _ = call(t, s, "PUT", "/api/environments/"+store.String(id), store.Row{"name": "更新环境", "tier": "test", "base_version": 0}, c, true)
	if status != 409 {
		t.Fatalf("旧版本应该冲突 %d %v", status, body)
	}
	status, body, _ = call(t, s, "GET", "/api/environments", nil, c, false)
	if status != 200 || store.Int(body["total"]) != 1 {
		t.Fatal(status, body)
	}
}
func TestConfigurationVersionAndSecretRedaction(t *testing.T) {
	s := testServer(t)
	c := loginTest(t, s)
	status, body, _ := call(t, s, "POST", "/api/config-sets", store.Row{"scope_type": "platform", "scope_id": 0, "kind": "secret_env", "name": "secret-env", "level": "default", "entries": []any{store.Row{"key": "PASSWORD", "value": "  Secret123\n"}}}, c, true)
	if status != 200 {
		t.Fatal(status, body)
	}
	text := store.JSON(body)
	if bytes.Contains([]byte(text), []byte("Secret123")) || bytes.Contains([]byte(text), []byte("enc:v2:")) {
		t.Fatal("响应泄露敏感值")
	}
	id := store.Int(body["id"])
	status, revealed, _ := call(t, s, "POST", "/api/config-sets/"+store.String(id)+"/reveal", store.Row{}, c, true)
	if status != 200 || store.Object(store.Array(revealed["entries"])[0])["value"] != "  Secret123\n" {
		t.Fatal(status, revealed)
	}
}
