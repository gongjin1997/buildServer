package server

import (
	"net/http"
	"testing"

	"swr.local/swr-builder/internal/store"
)

// Keys the CNNC ERP configuration artifact references reach every environment: global keys with their
// reference values, sensitive keys under 敏感配置 without any shared default, and the two request parameters.
func TestArtifactReferencedKeysAreSeeded(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, res, _ := call(t, s, method, path, body, admin, true)
		if code != want {
			t.Fatal(method, path, code, res)
		}
		return res
	}
	env := store.String(hit("POST", "/api/environments", store.Row{"name": "制品铺底", "code": "artifact-seed", "tier": "test"}, 200)["id"])
	keys := []string{"SERVICE_AUTHORIZATION_URL", "STARLING_PROCESS_ENGINE_AUTH_TOKENTYPE", "FDN_WRITE_RENTER_ID_LIST", "META_ENCRYPTION_PROFILE", "SENSITIVE_ENCRYPT",
		"JWT_PRIVATEKEY", "JWT_PUBLICKEY", "JWT_SIGNKEY", "META_ENCRYPTION_ACCESSKEY", "META_ENCRYPTION_SECRETKEY", "META_ENCRYPTION_KEYID", "SERVER_SSL_KEYSTORE_PWD", "TEMP_META_FDN_REDIS_PASSWD", "GUOMI_HMAC_KEY"}
	rows := func(view string, only ...string) map[string]store.Row {
		t.Helper()
		out := map[string]store.Row{}
		if len(only) == 0 {
			only = keys
		}
		for _, key := range only {
			for _, raw := range store.Array(hit("GET", "/api/environments/"+env+"/system-config?view="+view+"&key="+key, nil, 200)["items"]) {
				if row := store.Object(raw); row["key"] == key {
					out[key] = row
				}
			}
		}
		return out
	}
	global, sensitive := rows("global"), rows("sensitive")
	for _, key := range []string{"SERVICE_AUTHORIZATION_URL", "STARLING_PROCESS_ENGINE_AUTH_TOKENTYPE", "FDN_WRITE_RENTER_ID_LIST", "META_ENCRYPTION_PROFILE", "SENSITIVE_ENCRYPT"} {
		if global[key] == nil {
			t.Fatal("全局配置缺少制品引用的键", key)
		}
	}
	if global["STARLING_PROCESS_ENGINE_AUTH_TOKENTYPE"]["preset_value"] != "Authentication" {
		t.Fatal("应带预置的参考值", global["STARLING_PROCESS_ENGINE_AUTH_TOKENTYPE"])
	}
	for _, key := range []string{"JWT_PRIVATEKEY", "JWT_PUBLICKEY", "JWT_SIGNKEY", "META_ENCRYPTION_ACCESSKEY", "META_ENCRYPTION_SECRETKEY", "META_ENCRYPTION_KEYID", "SERVER_SSL_KEYSTORE_PWD", "TEMP_META_FDN_REDIS_PASSWD", "GUOMI_HMAC_KEY"} {
		if sensitive[key] == nil || global[key] != nil {
			t.Fatal("敏感键只应出现在敏感配置", key)
		}
	}
	definition, err := s.DB.One(ctx, "SELECT definition FROM environment_catalog WHERE environment_id=$1 AND key_name='JWT_SIGNKEY'", env)
	if err != nil || !store.Bool(store.Object(definition["definition"])["secret"]) || store.Object(definition["definition"])["kind"] != "secret_env" {
		t.Fatal("敏感铺底键应按敏感变量登记", definition, err)
	}
	request := map[string]bool{}
	for _, raw := range store.Array(hit("GET", "/api/environments/"+env+"/catalog?category=request&limit=200", nil, 200)["items"]) {
		request[store.String(store.Object(raw)["key"])] = true
	}
	// APIGW_HOST and DOMAIN_BACKEND are runtime keys of 全局配置 only (Schema 51), not request parameters as well.
	if request["APIGW_HOST"] || request["DOMAIN_BACKEND"] {
		t.Fatal("APIGW_HOST 与 DOMAIN_BACKEND 只在全局配置，不再是基础设施配置项", request)
	}
	if runtime := rows("global", "APIGW_HOST", "DOMAIN_BACKEND"); runtime["APIGW_HOST"] == nil || runtime["DOMAIN_BACKEND"] == nil {
		t.Fatal("APIGW_HOST 与 DOMAIN_BACKEND 应作为全局配置出现", runtime)
	}
	// A sensitive key never takes a shared default, and its environment value is stored encrypted.
	commons := map[string]store.Row{}
	for _, raw := range store.Array(hit("GET", "/api/environments/"+env+"/render-keys", nil, 200)["items"]) {
		row := store.Object(raw)
		commons[store.String(row["key_name"])] = row
	}
	jwt := commons["JWT_SIGNKEY"]
	if !store.Bool(jwt["sensitive"]) {
		t.Fatal("公共默认值列表应标出敏感键", jwt)
	}
	hit("PUT", "/api/common-render-keys/JWT_SIGNKEY", store.Row{"value": "plain", "base_version": jwt["version"]}, 400)
	row := sensitive["JWT_SIGNKEY"]
	hit("PUT", "/api/environments/"+env+"/system-config/"+store.String(row["id"]), store.Row{"value": "sign-secret-value", "enabled": true, "base_version": row["base_version"]}, 200)
	stored, err := s.DB.One(ctx, "SELECT value_text,ciphertext FROM environment_catalog WHERE id=$1", row["id"])
	if err != nil || stored["value_text"] != nil || store.String(stored["ciphertext"]) == "" {
		t.Fatal("敏感值应只以密文保存", stored, err)
	}
	if list := store.JSON(hit("GET", "/api/environments/"+env+"/system-config?view=sensitive&key=JWT_SIGNKEY", nil, 200)); containsText(list, "sign-secret-value") {
		t.Fatal("敏感配置列表不能回显明文")
	}
	_ = http.MethodGet
}

func containsText(text, part string) bool {
	for i := 0; i+len(part) <= len(text); i++ {
		if text[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
