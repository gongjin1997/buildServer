package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

func accountRequest(t *testing.T, s *Server, c *http.Cookie, want int, method, path string, body store.Row) store.Row {
	t.Helper()
	code, result, _ := call(t, s, method, path, body, c, true)
	if code != want {
		t.Fatalf("%s %s: want %d, got %d: %v", method, path, want, code, result)
	}
	return result
}

func accountLogin(t *testing.T, s *Server, username, password string, want int) (store.Row, *http.Cookie) {
	t.Helper()
	code, result, cookie := call(t, s, "POST", "/api/auth/login", store.Row{"username": username, "password": password}, nil, true)
	if code != want || (want == 200) != (cookie != nil) {
		t.Fatalf("login %s: want %d, got %d: %v", username, want, code, result)
	}
	return result, cookie
}

func TestDefaultAccountPasswordAndFirstLoginGate(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(want int, method, path string, body store.Row) store.Row {
		t.Helper()
		return accountRequest(t, s, admin, want, method, path, body)
	}
	const settings = "/api/system/settings"
	const statusPath = "/api/users/initial-password"
	const initial = "InitialFixture5432"
	const explicit = "ExplicitFixture5432"
	const changed = "ChangedFixture5432"

	status := hit(200, "GET", statusPath, nil)
	if store.Bool(status["initial_password_set"]) || store.Bool(status["initial_password_usable"]) {
		t.Fatal("an empty DB must have no default account password", status)
	}
	missing := hit(409, "POST", "/api/users", store.Row{"username": "pending-default"})
	if missing["code"] != "INITIAL_PASSWORD_REQUIRED" {
		t.Fatal(missing)
	}
	hit(400, "PUT", settings, store.Row{"security": store.Row{"initial_password": "bad"}})
	hit(400, "PUT", settings, store.Row{"security": store.Row{"password_min_length": 20, "initial_password": initial}})
	saved := hit(200, "PUT", settings, store.Row{"security": store.Row{"initial_password": initial}})
	hit(400, "POST", "/api/users", store.Row{"username": "admin-default", "platform_admin": true})
	created := hit(200, "POST", "/api/users", store.Row{"username": "new-default"})
	other := hit(200, "POST", "/api/users", store.Row{"username": "new-explicit", "password": explicit})
	hit(400, "POST", "/api/users", store.Row{"username": "unsafe-explicit", "password": "bad"})
	accountLogin(t, s, store.String(other["username"]), initial, 401)
	accountLogin(t, s, store.String(other["username"]), explicit, 200)

	ctx := context.Background()
	record, err := s.DB.One(ctx, "SELECT value FROM settings WHERE key=$1", accountPasswordSetting)
	if err != nil {
		t.Fatal(err)
	}
	if cipher := store.String(record["value"]); !strings.HasPrefix(cipher, `"enc:v2:`) || strings.Contains(cipher, initial) {
		t.Fatal("password setting must be encrypted at rest")
	}
	secretStatus := store.Object(hit(200, "GET", settings, nil)["security"])
	audit := hit(200, "GET", "/api/audit?object_type=settings&object_id="+store.String(saved["version"]), nil)
	for _, result := range []store.Row{status, saved, secretStatus, audit, created, other} {
		if text := store.JSON(result); strings.Contains(text, initial) || strings.Contains(text, explicit) || strings.Contains(text, "enc:v2:") || strings.Contains(text, "password_hash") {
			t.Fatal("response exposes credentials")
		}
	}
	if !store.Bool(secretStatus["initial_password_set"]) || !store.Bool(secretStatus["initial_password_usable"]) || store.Int(audit["total"]) != 1 {
		t.Fatal(secretStatus, audit)
	}

	project := hit(200, "POST", "/api/projects", store.Row{"name": "账号初始密码验证项目", "slug": "account-gate-project"})
	hit(200, "POST", "/api/bindings", store.Row{"subject_id": created["id"], "role": "project_viewer", "scope_type": "project", "scope_id": project["id"]})
	me, first := accountLogin(t, s, "new-default", initial, 200)
	if !store.Bool(me["must_change_password"]) || len(store.Array(me["projects"])) != 0 || len(store.Array(me["permissions"])) != 0 {
		t.Fatal("limited session exposed scopes before changing password", me)
	}
	_, second := accountLogin(t, s, "new-default", initial, 200)
	me = accountRequest(t, s, first, 200, "GET", "/api/auth/me", nil)
	if !store.Bool(me["must_change_password"]) {
		t.Fatal(me)
	}
	for _, route := range [][2]string{
		{"GET", "/api/info"}, {"GET", "/api/projects"}, {"GET", statusPath},
		{"PUT", "/api/account/profile"}, {"GET", "/api/account/sessions"}, {"DELETE", "/api/account/sessions/absent"},
		{"GET", "/api/account/tokens"}, {"POST", "/api/account/tokens"}, {"DELETE", "/api/account/tokens/123"},
	} {
		denied := accountRequest(t, s, first, 403, route[0], route[1], nil)
		if denied["code"] != "PASSWORD_CHANGE_REQUIRED" {
			t.Fatal(route, denied)
		}
	}
	_, loggedOut := accountLogin(t, s, "new-default", initial, 200)
	accountRequest(t, s, loggedOut, 200, "POST", "/api/auth/logout", nil)
	accountRequest(t, s, loggedOut, 401, "GET", "/api/auth/me", nil)

	legacyToken := security.Random(24)
	if _, err := store.Insert(ctx, s.DB.SQL, "api_tokens", store.Row{
		"user_id": created["id"], "name": "legacy", "token_hash": security.HashToken(legacyToken), "created_at": now(),
	}); err != nil {
		t.Fatal(err)
	}
	bearerStatus := func(method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+legacyToken)
		out := httptest.NewRecorder()
		s.ServeHTTP(out, req)
		return out.Code
	}
	if bearerStatus("GET", "/api/auth/me") != 403 || bearerStatus("PUT", "/api/account/password") != 403 {
		t.Fatal("forced-change account must use a cookie session")
	}
	accountRequest(t, s, first, 400, "PUT", "/api/account/password", store.Row{"old_password": initial, "new_password": initial})
	accountRequest(t, s, first, 200, "PUT", "/api/account/password", store.Row{"old_password": initial, "new_password": changed})
	accountRequest(t, s, second, 401, "GET", "/api/auth/me", nil)
	if bearerStatus("GET", "/api/auth/me") != 401 {
		t.Fatal("legacy token remained active after first password change")
	}
	me = accountRequest(t, s, first, 200, "GET", "/api/auth/me", nil)
	if store.Bool(me["must_change_password"]) || len(store.Array(me["projects"])) != 1 {
		t.Fatal("normal profile should resume after password change", me)
	}
	accountRequest(t, s, first, 200, "GET", "/api/account/tokens", nil)
	accountLogin(t, s, "new-default", initial, 401)
	accountLogin(t, s, "new-default", changed, 200)

	hit(200, "PUT", settings, store.Row{"security": store.Row{"password_min_length": 32}})
	status = hit(200, "GET", statusPath, nil)
	if !store.Bool(status["initial_password_set"]) || store.Bool(status["initial_password_usable"]) {
		t.Fatal("the stricter policy must invalidate the previous default", status)
	}
	unavailable := hit(409, "POST", "/api/users", store.Row{"username": "pending-new-default"})
	if unavailable["code"] != "INITIAL_PASSWORD_UNAVAILABLE" {
		t.Fatal(unavailable)
	}
	hit(200, "POST", "/api/users", store.Row{"username": "long-explicit", "password": strings.Repeat("Account1", 4)})
}

func accountWorkbook(t *testing.T, template []byte, rows ...[]string) []byte {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(template))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i, row := range rows {
		for j, value := range row {
			cell, err := excelize.CoordinatesToCellName(j+1, i+2)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.SetCellStr("账号导入", cell, value); err != nil {
				t.Fatal(err)
			}
		}
	}
	out, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestAccountWorkbookImportAtomicConcurrentAndAuthorized(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	actor := accountRequest(t, s, admin, 200, "POST", "/api/users", store.Row{"username": "account-importer", "password": "ImporterInitial9876"})
	const importerRole = "manage-imported-accounts"
	accountRequest(t, s, admin, 400, "POST", "/api/roles", store.Row{
		"code": importerRole, "name": "账号维护", "scope_type": "global", "permissions": []string{"user.manage"},
	})
	_, importer := accountLogin(t, s, "account-importer", "ImporterInitial9876", 200)
	accountRequest(t, s, importer, 200, "PUT", "/api/account/password", store.Row{"old_password": "ImporterInitial9876", "new_password": "ImporterChanged9876"})
	accountRequest(t, s, importer, 403, "GET", accountImportBase+"template", nil)
	accountRequest(t, s, admin, 200, "POST", "/api/bindings", store.Row{"subject_id": actor["id"], "role": "auditor", "scope_type": "global", "scope_id": 0})
	accountRequest(t, s, importer, 403, "GET", "/api/system/settings", nil)
	accountRequest(t, s, importer, 403, "GET", "/api/audit", nil)
	accountRequest(t, s, importer, 403, "POST", "/api/users", store.Row{"username": "forbidden-admin", "platform_admin": true, "password": "ExplicitFixture4321"})
	code, denied, _ := call(t, s, "POST", accountImportBase+"apply", nil, importer, false)
	if code != 403 || denied["code"] != "CSRF_HEADER_REQUIRED" {
		t.Fatal("confirming an import must require the same-origin submission header", code, denied)
	}
	accountRequest(t, s, importer, 403, "GET", accountImportBase+"template", nil)
	accountRequest(t, s, admin, 200, "PUT", "/api/users/"+store.String(actor["id"]), store.Row{"platform_admin": true})
	template := accountRequest(t, s, importer, 200, "GET", accountImportBase+"template", nil)
	data, err := base64.StdEncoding.DecodeString(store.String(template["content_base64"]))
	if err != nil {
		t.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	records, err := book.GetRows("账号导入")
	book.Close()
	if err != nil || !reflect.DeepEqual(records, [][]string{{"用户名", "显示名称", "邮箱", "启用"}}) {
		t.Fatal("template must contain blank data sheet and the four columns", records, err)
	}
	upload := func(c *http.Cookie, action string, workbook []byte, token string, want int) store.Row {
		t.Helper()
		status, result := uploadTestSheet(t, s, c, accountImportBase+action, workbook, token)
		if status != want {
			t.Fatalf("%s: want %d, got %d: %v", action, want, status, result)
		}
		return result
	}
	valid := accountWorkbook(t, data, []string{"import-enabled", "日常账号", "member@example.test", "是"}, []string{"import-disabled", "停用账号", "", "否"})
	pending := upload(importer, "preview", valid, "", 200)
	if store.Bool(pending["can_apply"]) || pending["token"] != "" || len(store.Array(store.Object(store.Array(pending["rows"])[0])["errors"])) != 0 {
		t.Fatal("valid rows must still wait for a configured password", pending)
	}
	upload(importer, "apply", valid, "", 409)
	setPassword := func(password string) {
		t.Helper()
		accountRequest(t, s, admin, 200, "PUT", "/api/system/settings", store.Row{"security": store.Row{"initial_password": password}})
	}
	const initial = "FirstImportFixture98"
	const rotated = "RotatedImportFixture98"
	setPassword(initial)
	invalidBook := accountWorkbook(t, data, []string{"ADMIN"}, []string{"Batch-Dupe"}, []string{"batch-dupe"}, []string{"bad username", "", "not-an-email", "maybe"})
	preview := upload(importer, "preview", invalidBook, "", 200)
	invalidRows := store.Array(preview["rows"])
	if store.Bool(preview["can_apply"]) || len(invalidRows) != 4 {
		t.Fatal(preview)
	}
	for i, count := range []int{1, 1, 1, 3} {
		if len(store.Array(store.Object(invalidRows[i])["errors"])) != count {
			t.Fatal("missing validation errors", invalidRows[i])
		}
	}
	upload(importer, "preview", accountWorkbook(t, data, []string{"extra-field", "", "", "", "platform_admin"}), "", 400)
	preview = upload(importer, "preview", valid, "", 200)
	token := store.String(preview["token"])
	if !store.Bool(preview["can_apply"]) || token == "" || strings.Contains(store.JSON(preview), initial) {
		t.Fatal(preview)
	}
	upload(admin, "apply", valid, token, 409)
	upload(importer, "apply", invalidBook, token, 409)

	// A name taken since preflight prevents the entire batch from being stored.
	collision := accountWorkbook(t, data, []string{"collision-free"}, []string{"now-taken"})
	collisionToken := store.String(upload(importer, "preview", collision, "", 200)["token"])
	accountRequest(t, s, admin, 200, "POST", "/api/users", store.Row{"username": "Now-Taken"})
	upload(importer, "apply", collision, collisionToken, 409)
	if row := accountRequest(t, s, admin, 200, "GET", "/api/users?q=collision-free", nil); store.Int(row["total"]) != 0 {
		t.Fatal("a failed batch left account rows behind", row)
	}

	setPassword(rotated)
	type response struct {
		code int
		row  store.Row
	}
	results := make(chan response, 2)
	for range 2 {
		go func() {
			code, row := uploadTestSheet(t, s, importer, accountImportBase+"apply", valid, token)
			results <- response{code, row}
		}()
	}
	first, second := <-results, <-results
	if first.code != 200 || second.code != 200 || !reflect.DeepEqual(first.row, second.row) || store.Int(first.row["created"]) != 2 || store.Int(first.row["import_id"]) == 0 {
		t.Fatal("concurrent replays did not return one durable receipt", first, second)
	}
	restarted := New(s.DB, s.Box, s.Config)
	code, replay := uploadTestSheet(t, restarted, importer, accountImportBase+"apply", valid, token)
	if code != 200 || !reflect.DeepEqual(first.row, replay) {
		t.Fatal("restart lost the import result", code, replay)
	}
	for _, account := range store.Array(first.row["accounts"]) {
		row := store.Object(account)
		saved, err := s.DB.One(context.Background(), "SELECT u.*, (SELECT count(*) FROM role_bindings b WHERE b.subject_id=u.id AND b.subject_type='user') AS grants FROM users u WHERE u.id=$1", store.Int(row["id"]))
		if err != nil {
			t.Fatal(err)
		}
		if saved["username"] != row["username"] || saved["enabled"] != row["enabled"] || saved["role"] != "member" || store.Int(saved["grants"]) != 0 ||
			!store.Bool(saved["must_change_password"]) || !security.VerifyPassword(rotated, store.String(saved["password_hash"])) {
			t.Fatal("import must create ordinary accounts with the confirmation-time default and first-login change")
		}
	}
	accountLogin(t, s, "import-enabled", initial, 401)
	accountLogin(t, s, "import-enabled", rotated, 200)
	accountLogin(t, s, "import-disabled", rotated, 403)
	audit := accountRequest(t, s, admin, 200, "GET", "/api/audit?object_type=account_import&object_id="+store.String(first.row["import_id"]), nil)
	record := store.Object(store.Array(audit["items"])[0])
	detail := store.JSON(record)
	if store.Int(audit["total"]) != 1 || record["username"] != "account-importer" || record["action"] != "account_import.apply" ||
		strings.Contains(detail, initial) || strings.Contains(detail, rotated) || strings.Contains(detail, token) || strings.Contains(detail, "member@example.test") {
		t.Fatal("batch audit is incomplete or exposes credentials")
	}
}

// An issued initial password expires, "remember me" follows the configured policy, and activity is recorded.
func TestInitialPasswordExpiryAndSessionPolicy(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	hit := func(want int, method, path string, body store.Row) store.Row {
		t.Helper()
		return accountRequest(t, s, admin, want, method, path, body)
	}
	const password = "IssuedFixture5432"
	hit(200, "PUT", "/api/system/settings", store.Row{"security": store.Row{"initial_password_hours": 24, "remember_hours": 48, "session_hours": 8}})
	created := hit(200, "POST", "/api/users", store.Row{"username": "dormant-user", "password": password})
	ctx := context.Background()
	if _, err := s.DB.Exec(ctx, "UPDATE users SET password_changed_at=CURRENT_TIMESTAMP-INTERVAL '25 hours' WHERE id=$1", created["id"]); err != nil {
		t.Fatal(err)
	}
	if body, _ := accountLogin(t, s, "dormant-user", password, 403); body["code"] != "INITIAL_PASSWORD_EXPIRED" {
		t.Fatalf("expired initial password: %v", body)
	}
	hit(200, "POST", "/api/users/"+store.String(created["id"])+"/reset-password", store.Row{"mode": "manual", "password": password})
	status, body, cookie := call(t, s, "POST", "/api/auth/login", store.Row{"username": "dormant-user", "password": password, "remember": true}, nil, true)
	if status != 200 || cookie == nil || cookie.MaxAge != 48*3600 {
		t.Fatalf("a reset restarts the window and remember-me uses remember_hours: %d %v %v", status, body, cookie)
	}
	hash := security.HashToken(cookie.Value)
	if _, err := s.DB.Exec(ctx, "UPDATE sessions SET last_seen_at=CURRENT_TIMESTAMP-INTERVAL '1 hour' WHERE token_hash=$1", hash); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := call(t, s, "GET", "/api/auth/me", nil, cookie, false); status != 200 {
		t.Fatalf("me: %d", status)
	}
	row, err := s.DB.One(ctx, "SELECT last_seen_at>CURRENT_TIMESTAMP-INTERVAL '1 minute' AS fresh FROM sessions WHERE token_hash=$1", hash)
	if err != nil || !store.Bool(row["fresh"]) {
		t.Fatalf("authenticated requests record session activity: %v %v", row, err)
	}
	audit, err := s.DB.One(ctx, "SELECT detail FROM audit_logs WHERE action='auth.login_denied' ORDER BY id DESC LIMIT 1")
	if err != nil || !strings.Contains(store.String(audit["detail"]), `"object_name":"dormant-user"`) {
		t.Fatalf("denied sign-ins name the account: %v %v", audit, err)
	}
	accountLogin(t, s, "Bad Name With Spaces!", "whatever", 401)
	failed, err := s.DB.One(ctx, "SELECT detail FROM audit_logs WHERE action='auth.login_failed' ORDER BY id DESC LIMIT 1")
	if err != nil || strings.Contains(store.String(failed["detail"]), "Spaces") {
		t.Fatalf("an invalid login name is not stored: %v %v", failed, err)
	}
}
