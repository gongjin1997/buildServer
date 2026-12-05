package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/store"
)

func uploadTestSheet(t *testing.T, s *Server, c *http.Cookie, path string, data []byte, token string) (int, store.Row) {
	t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	p, e := m.CreateFormFile("file", "table.xlsx")
	if e != nil {
		t.Fatal(e)
	}
	p.Write(data)
	if token != "" {
		m.WriteField("token", token)
	}
	m.Close()
	r := httptest.NewRequest("POST", path, &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.AddCookie(c)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var v store.Row
	json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v
}
func TestExcelTransferScopeSecretsAtomicityAndReplay(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	callAPI := func(method, path string, data store.Row) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, data, cookie, true)
		if code != 200 {
			t.Fatalf("%s %d %v", path, code, v)
		}
		return v
	}
	env := func(code string) string {
		return "/api/environments/" + store.String(callAPI("POST", "/api/environments", store.Row{"name": code, "code": code, "tier": "test"})["id"])
	}
	source, dest := env("blue-sheet"), env("green-sheet")
	getField := func(env, key, view string) store.Row {
		t.Helper()
		items := store.Array(callAPI("GET", env+"/system-config?view="+view+"&q="+key, nil)["items"])
		for _, item := range items {
			v := store.Object(item)
			if v["key"] == key {
				return v
			}
		}
		return nil
	}
	book := func(view string, rows ...map[string]string) []byte {
		t.Helper()
		d, e := configxlsx.Write(view, false, rows)
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	upload := func(env, mode, view string, data []byte, token string, want int) store.Row {
		t.Helper()
		code, v := uploadTestSheet(t, s, cookie, env+"/config-transfer/"+mode+"?view="+view, data, token)
		if want != code {
			t.Fatalf("%s %d %v", mode, code, v)
		}
		return v
	}
	export := func(env, view, key string) []byte {
		v := callAPI("GET", env+"/config-transfer/export?view="+view+"&q="+key, nil)
		d, e := base64.StdEncoding.DecodeString(store.String(v["content_base64"]))
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	makeField := func(env, key, kind, value string) {
		callAPI("POST", env+"/system-config", store.Row{"key": key, "kind": kind, "value": value, "enabled": true})
	}
	makeField(source, "EXCEL_FLAG", "env", "=001\n")
	makeField(source, "EXCEL_PASS", "secret_env", "source-private-value")
	makeField(dest, "EXCEL_PASS", "secret_env", "dest-private-value")
	if list := callAPI("GET", source+"/system-config?view=global&q=EXCEL&value=001", nil); store.Int(list["total"]) != 1 {
		t.Fatal("ordinary value filter", list)
	}
	if list := callAPI("GET", source+"/system-config?view=global&q=EXCEL&value=not-configured", nil); store.Int(list["total"]) != 0 {
		t.Fatal("nonmatching ordinary value filter", list)
	}
	plainBook, err := configxlsx.Read(export(source, "global", "EXCEL&value=001"), "global", false)
	if err != nil || len(plainBook.Rows) != 1 || plainBook.Rows[0].Cells["配置键"] != "EXCEL_FLAG" {
		t.Fatal("ordinary Excel value filter", plainBook, err)
	}
	if list := callAPI("GET", source+"/system-config?view=sensitive&kind=secret_env&q=EXCEL_PASS", nil); store.Int(list["total"]) != 1 {
		t.Fatal("sensitive kind filter", list)
	}
	if list := callAPI("GET", source+"/system-config?view=sensitive&value=source-private-value", nil); store.Int(list["total"]) != 0 {
		t.Fatal("sensitive values must not participate in filtering")
	}
	_, err = configxlsx.Read(export(source, "sensitive", "EXCEL&value=source-private-value"), "sensitive", false)
	if err == nil || !strings.Contains(err.Error(), "工作表只有表头") {
		t.Fatal("sensitive Excel value filter", err)
	}
	first := export(source, "global", "EXCEL_FLAG")
	preview := upload(dest, "preview", "global", first, "", 200)
	if !store.Bool(preview["can_apply"]) || getField(dest, "EXCEL_FLAG", "global") != nil {
		t.Fatal(preview)
	}
	token := store.String(preview["token"])
	upload(source, "apply", "global", first, token, 409)
	results := make([]int, 2)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = uploadTestSheet(t, s, cookie, dest+"/config-transfer/apply?view=global", first, token)
		}()
	}
	wg.Wait()
	if results[0] != 200 || results[1] != 200 || getField(dest, "EXCEL_FLAG", "global")["value"] != "=001\n" {
		t.Fatal(results)
	}
	if replay := upload(dest, "preview", "global", first, "", 200); store.Bool(replay["can_apply"]) || store.Int(store.Object(replay["counts"])["unchanged"]) != 1 {
		t.Fatal(replay)
	}
	latest := getField(dest, "EXCEL_FLAG", "global")
	next := book("global", map[string]string{"配置键": "EXCEL_FLAG", "配置值": "updated"})
	old := upload(dest, "preview", "global", next, "", 200)
	callAPI("PUT", dest+"/system-config/"+store.String(latest["id"]), store.Row{"base_version": latest["version"], "value": "concurrent"})
	upload(dest, "apply", "global", next, store.String(old["token"]), 409)
	bad := book("global", map[string]string{"配置键": "NEW_VALID", "配置值": "01"}, map[string]string{"配置键": "image.deploy.replicas", "配置值": "-1"})
	inv := upload(dest, "preview", "global", bad, "", 200)
	if store.Bool(inv["can_apply"]) || store.Int(store.Object(inv["counts"])["error"]) != 1 || getField(dest, "NEW_VALID", "global") != nil {
		t.Fatal(inv)
	}
	sec := export(source, "sensitive", "EXCEL_PASS")
	parsed, e := configxlsx.Read(sec, "sensitive", false)
	if e != nil || strings.Contains(store.JSON(parsed), "source-private-value") {
		t.Fatal("secret exported", e)
	}
	no := upload(dest, "preview", "sensitive", sec, "", 200)
	if store.Bool(no["can_apply"]) {
		t.Fatal(no)
	}
	secretBook := book("sensitive", map[string]string{"配置键": "EXCEL_PASS", "配置值": "new-test-only"})
	update := upload(dest, "preview", "sensitive", secretBook, "", 200)
	if strings.Contains(store.JSON(update), "new-test-only") || strings.Contains(store.JSON(update), "dest-private-value") {
		t.Fatal("secret returned")
	}
	upload(dest, "apply", "sensitive", secretBook, store.String(update["token"]), 200)
	if yes := upload(dest, "preview", "sensitive", secretBook, "", 200); store.Bool(yes["can_apply"]) {
		t.Fatal("secret should already match")
	}
	request := book("request", map[string]string{"配置键": "REQUEST_CUSTOM", "配置值": "0007", "描述": "申请说明"})
	rq := upload(dest, "preview", "request", request, "", 200)
	upload(dest, "apply", "request", request, store.String(rq["token"]), 200)
	if state := callAPI("GET", dest+"/resource-request", nil); !strings.Contains(store.JSON(state["entries"]), "0007") {
		t.Fatal("request not synced")
	}
	if p := upload(dest, "preview", "request", export(dest, "request", "REQUEST_CUSTOM"), "", 200); store.Bool(p["can_apply"]) {
		t.Fatal(p)
	}
}

func TestExcelBindingRegistersAndUpdatesUnitByNaturalName(t *testing.T) {
	s, old, _, cookie, _ := deploymentFixture(t, false)
	api := func(method, path string, body store.Row) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatalf("%s %s %d %v", method, path, code, v)
		}
		return v
	}
	unit, e := s.service(t.Context(), old)
	if e != nil {
		t.Fatal(e)
	}
	env := api("POST", "/api/environments", store.Row{"code": "bind-sheet", "name": "部署绑定", "tier": "test", "platform": "kubernetes"})["id"]
	if _, e = s.DB.Exec(t.Context(), "UPDATE namespaces SET environment_id=$1 WHERE id=$2", env, unit["namespace_id"]); e != nil {
		t.Fatal(e)
	}
	base := "/api/environments/" + store.String(env)
	row := map[string]string{"项目": store.String(unit["project_name"]), "应用": store.String(unit["app_name"]), "命名空间": store.String(unit["namespace_name"]), "部署单元": "xlsx-new"}
	transfer := func(data []byte, want int) store.Row {
		t.Helper()
		code, v := uploadTestSheet(t, s, cookie, base+"/config-transfer/preview?view=bindings", data, "")
		if code != 200 || store.Int(store.Object(v["counts"])["error"]) != int64(want) {
			t.Fatal(code, v)
		}
		if want == 0 && store.Bool(v["can_apply"]) {
			code, r := uploadTestSheet(t, s, cookie, base+"/config-transfer/apply?view=bindings", data, store.String(v["token"]))
			if code != 200 {
				t.Fatal(code, r)
			}
		}
		return v
	}
	book := func() []byte {
		t.Helper()
		d, e := configxlsx.Write("bindings", false, []map[string]string{row})
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	transfer(book(), 0)
	if p := transfer(book(), 0); store.Bool(p["can_apply"]) {
		t.Fatal(p)
	}
	// Sheets exported before bindings named the resource alone may still carry "@版本": it is accepted and ignored.
	row["资源绑定"] = "环境/endpoint/real@1#MAIN"
	transfer(book(), 1)
	api("POST", "/api/resources", store.Row{"name": "real", "scope_type": "environment", "scope_id": env, "type": "endpoint", "attributes": store.Row{"url": "https://example.test", "name": "SVC"}})
	transfer(book(), 0)
	r, e := s.DB.One(t.Context(), "SELECT id FROM services WHERE namespace_id=$1 AND name='xlsx-new'", unit["namespace_id"])
	if e != nil {
		t.Fatal(e)
	}
	state := api("GET", fmt.Sprintf("%s/units/%v", base, r["id"]), nil)
	if !strings.Contains(store.JSON(state["bindings"]), "MAIN") {
		t.Fatal("pin not saved")
	}
	d := api("GET", base+"/config-transfer/export?view=bindings", nil)
	bytes, _ := base64.StdEncoding.DecodeString(store.String(d["content_base64"]))
	sheet, e := configxlsx.Read(bytes, "bindings", false)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, r := range sheet.Rows {
		if r.Cells["部署单元"] == "xlsx-new" {
			found = r.Cells["资源绑定"] == "环境/endpoint/real#MAIN"
		}
	}
	if !found {
		t.Fatal("binding not portable: the sheet names the resource without a version")
	}
}

func TestExcelCertificateMountsNameCertificatesAndPreserveTemplate(t *testing.T) {
	s, old, _, c, _ := deploymentFixture(t, false)
	hit := func(m, path string, b store.Row) store.Row {
		t.Helper()
		status, v, _ := call(t, s, m, path, b, c, true)
		if status != 200 {
			t.Fatalf("%s: %d %v", path, status, v)
		}
		return v
	}
	u, e := s.service(t.Context(), old)
	if e != nil {
		t.Fatal(e)
	}
	eid := hit("POST", "/api/environments", store.Row{"code": "cert-xlsx", "name": "Certs", "tier": "test"})["id"]
	base := "/api/environments/" + store.String(eid)
	if _, e = s.DB.Exec(t.Context(), "UPDATE namespaces SET environment_id=$1 WHERE id=$2", eid, u["namespace_id"]); e != nil {
		t.Fatal(e)
	}
	if _, e = s.DB.Exec(t.Context(), "UPDATE services SET environment_bound=TRUE WHERE id=$1", old); e != nil {
		t.Fatal(e)
	}
	cert := hit("POST", base+"/certificates", store.Row{"name": "ca", "filename": "ca.pem", "content_base64": base64.StdEncoding.EncodeToString([]byte("qa certificate only"))})
	hit("POST", base+"/certificates/"+store.String(cert["id"])+"/rotate", store.Row{"base_version": 1, "filename": "ca.pem", "content_base64": base64.StdEncoding.EncodeToString([]byte("second version"))})
	write := func(cells map[string]string, unit int64, want string) store.Row {
		t.Helper()
		data, e := configxlsx.Write("certificates", unit > 0, []map[string]string{cells})
		if e != nil {
			t.Fatal(e)
		}
		p := fmt.Sprintf("?view=certificates&unit_id=%d", unit)
		status, v := uploadTestSheet(t, s, c, base+"/config-transfer/preview"+p, data, "")
		if status != 200 || store.Int(store.Object(v["counts"])[want]) != 1 {
			t.Fatalf("%s %d %v", want, status, v)
		}
		if store.Bool(v["can_apply"]) {
			status, v = uploadTestSheet(t, s, c, base+"/config-transfer/apply"+p, data, store.String(v["token"]))
			if status != 200 {
				t.Fatal(status, v)
			}
		}
		return v
	}
	// A row names the certificate; the mount carries its current file (the second upload).
	row := map[string]string{"归属": "应用模板", "应用": store.String(u["app_name"]), "证书名称": "ca", "挂载路径": "/etc/ca.pem", "操作": "挂载"}
	write(row, 0, "create")
	a := hit("GET", fmt.Sprintf("%s/app-bindings/%v/template", base, u["app_id"]), nil)
	refs := store.Array(a["certificate_refs"])
	if len(refs) != 1 || store.Int(store.Object(refs[0])["version"]) != 2 || store.Object(refs[0])["mount_path"] != "/etc/ca.pem" {
		t.Fatal("template should mount the certificate's current file", refs)
	}
	row = map[string]string{"证书名称": "ca", "挂载路径": "/etc/unit.pem"}
	write(row, old, "update")
	pins, e := s.effectiveCerts(t.Context(), unitTarget{Environment: store.Int(eid), Service: old, App: store.Int(u["app_id"]), Bound: true})
	if e != nil || len(pins) != 1 || store.Int(pins[0]["version"]) != 2 {
		t.Fatal(pins, e)
	}
	write(map[string]string{"证书名称": "missing", "挂载路径": "/etc/missing.pem"}, old, "error")
	write(map[string]string{"操作": "恢复模板"}, old, "update")
	pins, e = s.effectiveCerts(t.Context(), unitTarget{Environment: store.Int(eid), Service: old, App: store.Int(u["app_id"]), Bound: true})
	if e != nil || len(pins) != 1 || store.Int(pins[0]["version"]) != 2 || pins[0]["mount_path"] != "/etc/ca.pem" {
		t.Fatal(pins, e)
	}
	book := hit("GET", base+"/config-transfer/export?view=certificates", nil)
	data, _ := base64.StdEncoding.DecodeString(store.String(book["content_base64"]))
	parsed, e := configxlsx.Read(data, "certificates", false)
	if e != nil || strings.Contains(store.JSON(parsed), "second version") {
		t.Fatal("certificate workbook export", e)
	}
	scopes := map[string]int{}
	for _, record := range parsed.Rows {
		scope := record.Cells["归属"]
		scopes[scope]++
		if scope == "公共证书" && record.Cells["操作"] != "参考" {
			t.Fatal("unfilled certificate keys must export as dictionary references")
		}
	}
	if scopes["公共证书"] != 10 || scopes["证书库"] != 1 || scopes["应用模板"] != 1 || scopes["部署单元"] != 1 || len(parsed.Rows) != 13 {
		t.Fatal("certificate workbook scopes", scopes)
	}
	hit("POST", base+"/certificates", store.Row{"name": "trust-bundle", "filename": "trust.p12", "content_base64": "eA=="})
	byName := hit("GET", base+"/certificates?limit=1&q=CA.PEM&kind=file", nil)
	items := store.Array(byName["items"])
	if store.Int(byName["total"]) != 1 || len(items) != 1 || store.Object(items[0])["name"] != "ca" {
		t.Fatal("certificate name and type must filter before pagination", byName)
	}
	byUnit := hit("GET", fmt.Sprintf("%s/certificates?unit_id=%d", base, old), nil)
	if store.Int(byUnit["total"]) != 1 {
		t.Fatal("unit must show only its mounts", byUnit)
	}
	filteredBook := hit("GET", base+"/config-transfer/export?view=certificates&q=trust&kind=pkcs12", nil)
	raw, _ := base64.StdEncoding.DecodeString(store.String(filteredBook["content_base64"]))
	filtered, err := configxlsx.Read(raw, "certificates", false)
	if err != nil || len(filtered.Rows) != 1 || filtered.Rows[0].Cells["证书名称"] != "trust-bundle" {
		t.Fatal("certificate Excel filter", filtered, err)
	}
}

func TestExcelScopeAndLegacyRequestDirectory(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	_, env, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "scope-excel", "name": "权限", "tier": "test"}, admin, true)
	base := "/api/environments/" + store.String(env["id"])
	reader := workspaceUser(t, s, admin, "sheet-config", false)
	u, e := s.DB.One(t.Context(), "SELECT id FROM users WHERE username='sheet-config'")
	if e != nil {
		t.Fatal(e)
	}
	if code, v, _ := call(t, s, "POST", "/api/bindings", store.Row{"subject_id": u["id"], "role": "auditor", "scope_type": "global", "scope_id": 0}, admin, true); code != 200 {
		t.Fatal(code, v)
	}
	sec, e := configxlsx.Write("sensitive", false, []map[string]string{{"配置键": "EXCEL_PRIVATE", "配置值": "test-secret"}})
	if e != nil {
		t.Fatal(e)
	}
	code, v := uploadTestSheet(t, s, reader, base+"/config-transfer/preview?view=sensitive", sec, "")
	if code != 403 {
		t.Fatal(code, v)
	}
	if code, v, _ = call(t, s, "POST", base+"/system-config", store.Row{"key": "ACCESS_KEY", "kind": "secret_env", "enabled": false}, admin, true); code != 200 {
		t.Fatal(code, v)
	}
	_, d, _ := call(t, s, "GET", base+"/catalog?q=ACCESS_KEY&category=runtime", nil, admin, false)
	var field store.Row
	for _, raw := range store.Array(d["items"]) {
		r := store.Object(raw)
		if r["key"] == "ACCESS_KEY" {
			field = r
			break
		}
	}
	code, v, _ = call(t, s, "PUT", base+"/catalog/"+store.String(field["id"]), store.Row{"base_version": field["version"], "value": "test-secret", "enabled": true}, reader, true)
	if code != 403 {
		t.Fatal(code, v)
	}
	secret, e := s.Box.Encrypt("legacy-test-value")
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.DB.Exec(t.Context(), "INSERT INTO environment_requests(environment_id,entries,version,updated_by,updated_at) VALUES($1,$2,1,$3,CURRENT_TIMESTAMP)", env["id"], store.JSON([]store.Row{{"key": "FORM_ONLY", "description": "表单历史字段", "secret": true, "ciphertext": secret}}), u["id"])
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e = s.completeRequestDirectory(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	code, v, _ = call(t, s, "GET", base+"/catalog?q=FORM_ONLY&category=request", nil, reader, false)
	if code != 403 {
		t.Fatal(code, v)
	}
	code, v, _ = call(t, s, "GET", base+"/catalog?q=FORM_ONLY&category=request", nil, admin, false)
	rows := store.Array(v["items"])
	if code != 200 || len(rows) != 1 || !store.Bool(store.Object(rows[0])["secret"]) || store.Int(store.Object(rows[0])["version"]) != 1 || strings.Contains(store.JSON(v), "legacy-test-value") {
		t.Fatal(code, v)
	}
}

// A catalog entry bound to a resource names the resource: there is no version to advance. A resource
// update re-derives the entry's value (and bumps the entry, so 配置生效 sees it); older clients' version and keep
// are ignored.
func TestCatalogReferenceFollowsTheResource(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, body, cookie, true)
		if code != want {
			t.Fatalf("%s got %d: %v", path, code, v)
		}
		return v
	}
	eid := hit("POST", "/api/environments", store.Row{"code": "ref-follow", "name": "引用跟随", "tier": "test"}, 200)["id"]
	base := "/api/environments/" + store.String(eid)
	loc := store.Row{"name": "pin-test", "type": "endpoint", "scope_type": "environment", "scope_id": eid, "attributes": store.Row{"name": "DB", "url": "https://a.example"}}
	res := hit("POST", "/api/resources", loc, 200)
	entry := func() store.Row {
		t.Helper()
		for _, raw := range store.Array(hit("GET", base+"/catalog?category=request&q=REGION", nil, 200)["items"]) {
			if f := store.Object(raw); f["key"] == "REGION" {
				return f
			}
		}
		t.Fatal("REGION missing")
		return nil
	}
	r := entry()
	path := base + "/catalog/" + store.String(r["id"])
	r = hit("PUT", path, store.Row{"base_version": r["version"], "enabled": true, "bindings": []any{store.Row{"id": res["id"], "type": "endpoint", "field": "url"}}}, 200)
	if r["value"] != "https://a.example" || strings.Contains(store.JSON(r["bindings"]), `"version"`) {
		t.Fatal("binding should take the resource's current value and store no version", r)
	}
	loc["base_version"] = 1
	loc["attributes"] = store.Row{"name": "DB", "url": "https://b.example"}
	hit("PUT", "/api/resources/"+store.String(res["id"]), loc, 200)
	if r2 := entry(); r2["value"] != "https://b.example" || store.Int(r2["version"]) != store.Int(r["version"])+1 {
		t.Fatal("resource update did not reach the bound entry", r, r2)
	}
	// An older client still sending version/keep saves the same reference.
	r = entry()
	r = hit("PUT", path, store.Row{"base_version": r["version"], "enabled": true, "bindings": []any{store.Row{"id": res["id"], "type": "endpoint", "field": "url", "version": 1, "keep": true}}}, 200)
	if r["value"] != "https://b.example" {
		t.Fatal("legacy version/keep must not bring back an old value", r)
	}
}

// 部署架构 follows the DeployArch sheet (productName, duName, identity fields and one column per deploy architecture resource
// type) is imported per deployment unit and exported back in the same layout.
func TestDeployArchitectureRoundTripsSheetLayout(t *testing.T) {
	s, old, _, cookie, _ := deploymentFixture(t, false)
	api := func(method, path string, body store.Row) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatalf("%s %s %d %v", method, path, code, v)
		}
		return v
	}
	unit, err := s.service(t.Context(), old)
	if err != nil {
		t.Fatal(err)
	}
	env := api("POST", "/api/environments", store.Row{"code": "arch-sheet", "name": "部署架构", "tier": "test"})["id"]
	if _, err = s.DB.Exec(t.Context(), "UPDATE namespaces SET environment_id=$1 WHERE id=$2", env, unit["namespace_id"]); err != nil {
		t.Fatal(err)
	}
	base := "/api/environments/" + store.String(env)
	api("POST", "/api/resources", store.Row{"name": "redis-cluster-sit15", "scope_type": "environment", "scope_id": env, "type": "redis", "attributes": store.Row{"host": "redis.test", "port": "6379"}})
	api("POST", "/api/resources", store.Row{"name": "etcd-sit15", "scope_type": "environment", "scope_id": env, "type": "etcd", "attributes": store.Row{"endpoints": "https://etcd.test:2379"}})
	row := map[string]string{"productName": store.String(unit["app_name"]), "duName": store.String(unit["name"]), "appId": "00000000000000000000000000000505",
		"containerType": "cce", "opAccount": "op_hah", "templateRenterScope": "0,1151225816227583744", "infrastructure::redis_cluster": "redis-cluster-sit15",
		"infrastructure::etcd": "etcd-sit15", "infrastructure::cce_cluster": store.String(unit["cluster_name"]), "application::namespace": store.String(unit["namespace_name"])}
	data, err := configxlsx.WriteDeployArch([]map[string]string{row})
	if err != nil {
		t.Fatal(err)
	}
	code, preview := uploadTestSheet(t, s, cookie, base+"/config-transfer/preview?view=bindings", data, "")
	if code != 200 || store.Int(store.Object(preview["counts"])["error"]) != 0 || !store.Bool(preview["can_apply"]) {
		t.Fatal("部署架构表应可直接导入", code, preview)
	}
	if code, result := uploadTestSheet(t, s, cookie, base+"/config-transfer/apply?view=bindings", data, store.String(preview["token"])); code != 200 {
		t.Fatal(code, result)
	}
	state := api("GET", fmt.Sprintf("%s/units/%v", base, old), nil)
	if attrs := store.Object(state["own_attributes"]); attrs["appId"] != row["appId"] || attrs["opAccount"] != "op_hah" || attrs["templateRenterScope"] != nil {
		t.Fatal("部署单元信息未按部署架构表导入", attrs)
	}
	// The reference platform binds by name: imported bindings follow their resources, and importing the same sheet again changes nothing.
	for _, raw := range store.Array(state["bindings"]) {
		if b := store.Object(raw); store.Bool(b["pinned"]) {
			t.Fatal("部署架构表导入的绑定应跟随资源", b)
		}
	}
	if code, again := uploadTestSheet(t, s, cookie, base+"/config-transfer/preview?view=bindings", data, ""); code != 200 || store.Bool(again["can_apply"]) {
		t.Fatal("重复导入同一份部署架构不应产生变更", code, again)
	}
	exported := api("GET", base+"/config-transfer/export?view=bindings&format=deploy-arch", nil)
	if store.String(exported["filename"]) != "arch-sheet-deploy-arch.xlsx" {
		t.Fatal(exported["filename"])
	}
	raw, _ := base64.StdEncoding.DecodeString(store.String(exported["content_base64"]))
	sheet, err := configxlsx.Read(raw, "bindings", false)
	if err != nil || !sheet.Reference || len(sheet.Rows) != 1 {
		t.Fatal("导出的部署架构应是 DeployArch 表", err, sheet.Reference, len(sheet.Rows))
	}
	got := sheet.Rows[0].Cells
	for _, column := range configxlsx.DeployArchColumns {
		if got[column] != row[column] {
			t.Fatalf("%s：导出 %q，导入 %q", column, got[column], row[column])
		}
	}
}

// A sensitive entry bound to a certificate carries the certificate's file; a re-upload reaches the entry, as a
// resource update does.
func TestCatalogCertificateReferenceFollowsUploads(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, body, cookie, true)
		if code != want {
			t.Fatalf("%s got %d: %v", path, code, v)
		}
		return v
	}
	eid := hit("POST", "/api/environments", store.Row{"code": "cert-follow", "name": "证书跟随", "tier": "test"}, 200)["id"]
	base := "/api/environments/" + store.String(eid)
	cert := hit("POST", base+"/certificates", store.Row{"name": "bundle", "filename": "bundle.pem", "content_base64": base64.StdEncoding.EncodeToString([]byte("first file"))}, 200)
	hit("POST", base+"/system-config", store.Row{"key": "BUNDLE_SECRET", "kind": "secret_env", "enabled": false}, 200)
	var entry store.Row
	for _, raw := range store.Array(hit("GET", base+"/catalog?category=runtime&q=BUNDLE_SECRET", nil, 200)["items"]) {
		if f := store.Object(raw); f["key"] == "BUNDLE_SECRET" {
			entry = f
		}
	}
	if entry == nil {
		t.Fatal("BUNDLE_SECRET missing from the catalog")
	}
	hit("PUT", base+"/catalog/"+store.String(entry["id"]), store.Row{"base_version": entry["version"], "enabled": true, "bindings": []any{store.Row{"id": cert["id"], "type": "certificate"}}}, 200)
	current := func() (string, string) {
		t.Helper()
		row, err := s.DB.One(t.Context(), `SELECT e.ciphertext AS entry,v.ciphertext AS file FROM environment_catalog e, certificates c JOIN certificate_versions v ON v.id=c.current_version_id
			WHERE e.id=$1 AND c.id=$2`, entry["id"], cert["id"])
		if err != nil {
			t.Fatal(err)
		}
		return store.String(row["entry"]), store.String(row["file"])
	}
	if got, file := current(); got == "" || got != file {
		t.Fatal("bound entry should carry the certificate file")
	}
	hit("POST", base+"/certificates/"+store.String(cert["id"])+"/rotate", store.Row{"base_version": 1, "filename": "bundle.pem", "content_base64": base64.StdEncoding.EncodeToString([]byte("second file"))}, 200)
	if got, file := current(); got != file {
		t.Fatal("a re-upload did not reach the bound entry")
	}
}

// 覆盖导入 of a reference DeployArch sheet: rows of namespaces outside the environment are skipped (the reference platform
// exports the whole site), image-only (纳管) units take their 部署架构, the database names register like the reference
// platform's 待创建 resources, a 资源项 KEY binds its linked instance, Kafka columns are ignored, and the unit's other
// bindings stay.
func TestDeployArchImportBindsByNameAndSkipsOtherEnvironments(t *testing.T) {
	s, old, _, cookie, _ := deploymentFixture(t, false)
	ctx := t.Context()
	api := func(method, path string, body store.Row) store.Row {
		t.Helper()
		code, v, _ := call(t, s, method, path, body, cookie, true)
		if code != 200 {
			t.Fatalf("%s %s %d %v", method, path, code, v)
		}
		return v
	}
	unit, err := s.service(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	env := api("POST", "/api/environments", store.Row{"code": "arch-names", "name": "按名称导入", "tier": "test"})["id"]
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1 WHERE id=$2", env, unit["namespace_id"]); err != nil {
		t.Fatal(err)
	}
	// The unit is image-only (纳管), as all units of the site are.
	if _, err = s.DB.Exec(ctx, "UPDATE service_revisions SET spec_json=$1 WHERE id=$2", `{"mode":"image_only","target":{"name":"orders","container":"app"}}`, unit["current_revision_id"]); err != nil {
		t.Fatal(err)
	}
	base := "/api/environments/" + store.String(env)
	gauss := api("POST", "/api/resources", store.Row{"name": "gauss-real", "scope_type": "environment", "scope_id": env, "type": "gauss_cluster", "attributes": store.Row{"servers": "10.0.0.5:8000"}})
	obs := api("POST", "/api/resources", store.Row{"name": "orders-obs", "scope_type": "environment", "scope_id": env, "type": "obs", "attributes": store.Row{"endpoint": "https://obs.test", "access_key": "ak", "secret_key": "sk"}})
	// The 资源项 KEY of the Gauss cluster is the name the reference sheet uses.
	if _, err = s.DB.Exec(ctx, "UPDATE environment_resource_slots SET name='gauss-cluster-sit15' WHERE environment_id=$1 AND requirement='gauss_cluster'", env); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, "INSERT INTO environment_selections(environment_id,requirement,target_type,target_id) VALUES($1,'gauss_cluster','gauss_cluster',$2)", env, gauss["id"]); err != nil {
		t.Fatal(err)
	}
	detail := api("GET", fmt.Sprintf("%s/units/%v", base, old), nil)
	api("PUT", fmt.Sprintf("%s/units/%v", base, old), store.Row{"base_version": detail["version"], "bindings": []any{store.Row{"resource_id": obs["id"]}}})
	common := map[string]string{"productName": store.String(unit["app_name"]), "duName": store.String(unit["name"]), "appId": "0505", "containerType": "cce", "opAccount": "op_orders",
		"infrastructure::kafka": "erp-common15", "application::kafka_app": "orders-kafka", "infrastructure::gauss_cluster": "gauss-cluster-sit15",
		"infrastructure::cce_cluster": store.String(unit["cluster_name"]), "application::namespace": store.String(unit["namespace_name"]), "application::gauss_db": "erp_db_sit15"}
	first, second := map[string]string{}, map[string]string{}
	for k, v := range common {
		first[k], second[k] = v, v
	}
	first["application::gauss_user"], first["application::gauss_schema"] = "orders_sit", "orders"
	second["application::gauss_user"], second["application::gauss_schema"] = "orders_sit", "orders_rpt"
	foreign := map[string]string{"productName": "hah", "duName": "hah-ae-accounting", "containerType": "cce", "application::namespace": "erp-hah-sit15", "infrastructure::gauss_cluster": "gauss-cluster-sit15"}
	data, err := configxlsx.WriteDeployArch([]map[string]string{first, second, foreign})
	if err != nil {
		t.Fatal(err)
	}
	code, preview := uploadTestSheet(t, s, cookie, base+"/config-transfer/preview?view=bindings", data, "")
	counts := store.Object(preview["counts"])
	if code != 200 || store.Int(counts["update"]) != 1 || store.Int(counts["skip"]) != 1 || store.Int(counts["error"]) != 0 || !store.Bool(preview["can_apply"]) {
		t.Fatal("参考平台的部署架构表应可导入：其他命名空间跳过、纳管单元更新", code, preview)
	}
	if n, _ := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM resources WHERE type LIKE 'gauss_%' AND type<>'gauss_cluster'"); store.Int(n["n"]) != 0 {
		t.Fatal("预览不应登记资源", n)
	}
	if code, result := uploadTestSheet(t, s, cookie, base+"/config-transfer/apply?view=bindings", data, store.String(preview["token"])); code != 200 {
		t.Fatal(code, result)
	}
	types := map[string][]string{}
	for _, raw := range store.Array(api("GET", fmt.Sprintf("%s/units/%v", base, old), nil)["bindings"]) {
		b := store.Object(raw)
		types[store.String(b["type"])] = append(types[store.String(b["type"])], store.String(b["name"]))
	}
	if fmt.Sprint(types["gauss_cluster"]) != "[gauss-real]" || fmt.Sprint(types["gauss_db"]) != "[erp_db_sit15]" || fmt.Sprint(types["gauss_user"]) != "[orders_sit]" ||
		fmt.Sprint(types["gauss_schema"]) != "[orders orders_rpt]" || fmt.Sprint(types["obs"]) != "[orders-obs]" || types["kafka"] != nil || types["kafka_app"] != nil {
		t.Fatal("导入应按名称绑定、登记数据库资源、保留其他绑定并忽略 Kafka", types)
	}
	// Both schemas belong to the database and use the one user; the database follows the Gauss cluster.
	rows, err := s.DB.Query(ctx, `SELECT r.name,r.type,r.parent_id,(SELECT MIN(d.dependency_id) FROM resource_dependencies d WHERE d.resource_id=r.id) AS dep
		FROM resources r WHERE r.scope_id=$1 AND r.scope_type='environment' AND r.type IN ('gauss_db','gauss_user','gauss_schema') ORDER BY r.type,r.name`, env)
	if err != nil || len(rows) != 4 {
		t.Fatal(rows, err)
	}
	ids := map[string]int64{}
	for _, r := range rows {
		ids[store.String(r["name"])] = store.Int(r["dep"])
	}
	dbRow, _ := s.DB.One(ctx, "SELECT id FROM resources WHERE name='erp_db_sit15' AND scope_id=$1", env)
	userRow, _ := s.DB.One(ctx, "SELECT id FROM resources WHERE name='orders_sit' AND scope_id=$1", env)
	if ids["erp_db_sit15"] != store.Int(gauss["id"]) || ids["orders_sit"] != store.Int(dbRow["id"]) || ids["orders"] != store.Int(userRow["id"]) || ids["orders_rpt"] != store.Int(userRow["id"]) {
		t.Fatal("数据库应依赖 Gauss 集群，用户依赖数据库，Schema 依赖用户", rows)
	}
	// The same sheet again changes nothing.
	if code, again := uploadTestSheet(t, s, cookie, base+"/config-transfer/preview?view=bindings", data, ""); code != 200 || store.Bool(again["can_apply"]) || store.Int(store.Object(again["counts"])["unchanged"]) != 1 {
		t.Fatal("重复导入同一份部署架构不应产生变更", code, again)
	}
}
