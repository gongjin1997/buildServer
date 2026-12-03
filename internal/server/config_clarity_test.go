package server

import (
	"fmt"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// One key, one place (2026-12-03): 全局配置 lists each key once with the values projects set in the environment and
// leaves the placeholders nobody filled in out unless asked for; 公共默认值 are one platform library that names the
// environments setting their own value; APIGW_HOST and DOMAIN_BACKEND are 全局配置 keys only.
func TestGlobalConfigListsEachKeyOnce(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body any, want int) store.Row {
		t.Helper()
		code, res, _ := call(t, s, method, path, body, admin, method != "GET")
		if code != want {
			t.Fatal(method, path, code, res)
		}
		return res
	}
	env := store.String(hit("POST", "/api/environments", store.Row{"name": "取值顺序", "code": "precedence", "tier": "test"}, 200)["id"])
	list := func(query string) ([]store.Row, store.Row) {
		t.Helper()
		var rows []store.Row
		var first store.Row
		for offset := 0; ; offset += 100 {
			res := hit("GET", fmt.Sprintf("/api/environments/%s/system-config?view=global&limit=100&offset=%d%s", env, offset, query), nil, 200)
			if first == nil {
				first = res
			}
			for _, raw := range store.Array(res["items"]) {
				rows = append(rows, store.Object(raw))
			}
			if offset+100 >= int(store.Int(res["total"])) {
				return rows, first
			}
		}
	}
	shown, page := list("")
	everything, all := list("&unset=1")
	hidden := int(store.Int(page["unset_count"]))
	if hidden == 0 || store.Int(all["unset_count"]) != 0 || len(everything) != len(shown)+hidden {
		t.Fatalf("unset placeholders: shown %d, hidden %d, all %d (unset_count %v)", len(shown), hidden, len(everything), all["unset_count"])
	}
	for _, row := range shown {
		if configUnset(row) {
			t.Fatal("全局配置默认不列出无人填写的预置键", row["key"])
		}
	}
	// A search, a state filter or a link to one key still finds a placeholder.
	var placeholder string
	for _, row := range everything {
		if configUnset(row) {
			placeholder = store.String(row["key"])
			break
		}
	}
	for _, query := range []string{"&q=" + placeholder, "&state=pending", "&key=" + placeholder} {
		found := false
		rows, _ := list(query)
		for _, row := range rows {
			found = found || row["key"] == placeholder
		}
		if !found {
			t.Fatal("筛选后应能找到未填写的预置键", query, placeholder)
		}
	}

	// A project's own value shows on the global row; the environment row itself stays the environment's.
	project := store.Int(hit("POST", "/api/projects", store.Row{"name": "取值项目", "slug": "precedence-proj"}, 200)["id"])
	if _, err := s.DB.Exec(ctx, `INSERT INTO environment_catalog(environment_id,category,key_name,level,project_id,definition,value_text,enabled)
		VALUES($1,'runtime',$2,'project',$3,'{"category":"runtime","kind":"env","secret":false}','project-value',TRUE)`, env, placeholder, project); err != nil {
		t.Fatal(err)
	}
	rows, _ := list("&state=project")
	if len(rows) != 1 || rows[0]["key"] != placeholder {
		t.Fatal("按项目取值筛选只列出项目设了值的键", rows)
	}
	values := store.Array(rows[0]["project_values"])
	if len(values) != 1 || store.Object(values[0])["project_name"] != "取值项目" || store.Object(values[0])["value"] != "project-value" {
		t.Fatal("全局配置行应带出项目值", rows[0])
	}
	if shown, _ = list(""); !containsKey(shown, placeholder) {
		t.Fatal("项目设了值的键不再算无人填写", placeholder)
	}

	// APIGW_HOST and DOMAIN_BACKEND: runtime keys of 全局配置 and of the 公共默认值 library, not request parameters.
	for _, key := range []string{"APIGW_HOST", "DOMAIN_BACKEND"} {
		rows, _ := list("&key=" + key)
		if !containsKey(rows, key) {
			t.Fatal("全局配置缺少", key)
		}
		request, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_catalog WHERE environment_id=$1 AND category='request' AND key_name=$2 AND deleted_at IS NULL", env, key)
		if err != nil || store.Int(request["n"]) != 0 {
			t.Fatal("不应再有基础设施配置项", key, request, err)
		}
	}
	if _, err := s.DB.Exec(ctx, "UPDATE environment_catalog SET value_text='apig.example',inherit_common=FALSE WHERE environment_id=$1 AND category='runtime' AND key_name='APIGW_HOST' AND project_id=0 AND app_id=0", env); err != nil {
		t.Fatal(err)
	}
	library := map[string]store.Row{}
	for _, raw := range store.Array(hit("GET", "/api/common-render-keys", nil, 200)["items"]) {
		row := store.Object(raw)
		library[store.String(row["key_name"])] = row
	}
	overrides := store.Array(library["APIGW_HOST"]["overrides"])
	if library["DOMAIN_BACKEND"] == nil || len(overrides) != 1 || store.Object(overrides[0])["environment_name"] != "取值顺序" || store.Object(overrides[0])["value"] != "apig.example" {
		t.Fatal("公共默认值应列出自设值的环境", library["APIGW_HOST"])
	}

	// The 旧配置集 tool only shows while old sets apply to the environment.
	if n := store.Int(hit("GET", "/api/environments/"+env, nil, 200)["legacy_config_sets"]); n != 0 {
		t.Fatal("新环境没有旧配置集", n)
	}
	hit("POST", "/api/config-sets", store.Row{"scope_type": "environment", "scope_id": store.Int(env), "kind": "env", "name": "legacy", "entries": []any{store.Row{"key": "LEGACY_ONLY", "value": "x"}}}, 200)
	if n := store.Int(hit("GET", "/api/environments/"+env, nil, 200)["legacy_config_sets"]); n != 1 {
		t.Fatal("旧配置集计数", n)
	}
}

func containsKey(rows []store.Row, key string) bool {
	for _, row := range rows {
		if row["key"] == key {
			return true
		}
	}
	return false
}

// Schema 51 moves a value filled in as a request parameter to the runtime key before the request row goes, and removes
// the request definitions so new environments do not get them again.
func TestApigAndBackendDomainMigrationKeepsRequestValues(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	status, env, _ := call(t, s, "POST", "/api/environments", store.Row{"code": "apig-move", "name": "申请参数迁移", "tier": "test"}, admin, true)
	if status != 200 {
		t.Fatal(status, env)
	}
	id := env["id"]
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(ctx, statement, args...); err != nil {
			t.Fatal(statement, err)
		}
	}
	// As before Schema 51: both keys are request parameters with a value; DOMAIN_BACKEND has no runtime row yet.
	exec("DELETE FROM environment_catalog WHERE environment_id=$1 AND category='runtime' AND key_name='DOMAIN_BACKEND'", id)
	for key, value := range map[string]string{"APIGW_HOST": "apig.request", "DOMAIN_BACKEND": "backend.request"} {
		exec(`INSERT INTO environment_catalog(environment_id,category,key_name,level,definition,value_text) VALUES($1,'request',$2,'global','{"category":"request","secret":false}',$3)`, id, key, value)
		exec("INSERT INTO infrastructure_config_keys(resource_type,key_name,source_fields,output_file,description,sensitive) VALUES('environment',$1,'apig','资源申请参数','',FALSE)", key)
	}
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.Version == 51 {
			for _, statement := range m.SQL {
				exec(statement)
			}
		}
	}
	for key, value := range map[string]string{"APIGW_HOST": "apig.request", "DOMAIN_BACKEND": "backend.request"} {
		row, err := s.DB.One(ctx, "SELECT value_text,enabled,inherit_common FROM environment_catalog WHERE environment_id=$1 AND category='runtime' AND key_name=$2 AND project_id=0 AND app_id=0 AND deleted_at IS NULL", id, key)
		if err != nil || row["value_text"] != value || !store.Bool(row["enabled"]) || store.Bool(row["inherit_common"]) {
			t.Fatal("申请参数的值应转入全局配置", key, row, err)
		}
		left, _ := s.DB.One(ctx, "SELECT (SELECT COUNT(*) FROM environment_catalog WHERE environment_id=$1 AND category='request' AND key_name=$2) AS rows,(SELECT COUNT(*) FROM infrastructure_config_keys WHERE resource_type='environment' AND key_name=$2) AS definitions", id, key)
		if store.Int(left["rows"]) != 0 || store.Int(left["definitions"]) != 0 {
			t.Fatal("基础设施配置项中的同名行与定义应删除", key, left)
		}
	}
}
