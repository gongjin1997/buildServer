package server

import (
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestRegistryCurrentHTTPSAndEnvironmentPinnedHTTP(t *testing.T) {
	s := testServer(t)
	cookie := loginTest(t, s)
	hit := func(method, path string, input any) store.Row {
		t.Helper()
		status, result, _ := call(t, s, method, path, input, cookie, true)
		if status != 200 {
			t.Fatal(method, path, status, result)
		}
		return result
	}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			t.Error("HTTPS config was sent without TLS")
		}
		if r.URL.Path == "/v2/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path != "/v2/team/orders/tags/list" {
			t.Error("wrong registry repository", r.URL.Path)
		}
		fmt.Fprint(w, `{"tags":["1.0.0"]}`)
	}))
	defer upstream.Close()
	host := registryHost(upstream.URL)
	registry := hit("POST", "/api/registries", store.Row{"name": "版本协议仓库", "server": host, "insecure": true, "tiers": []string{"test"}})
	registryPath := "/api/registries/" + store.String(registry["id"])
	for i := 2; i <= 4; i++ {
		registry = hit("PUT", registryPath, store.Row{"name": fmt.Sprintf("版本协议仓库 %d", i), "base_version": registry["version"]})
	}
	if _, err := s.DB.Exec(t.Context(), "INSERT INTO project_registry_orgs(project_id,registry_id,namespace) VALUES(1,$1,'team')", registry["id"]); err != nil {
		t.Fatal(err)
	}
	env := hit("POST", "/api/environments", store.Row{"code": "protocol-test", "name": "协议环境", "tier": "test", "erp_base_image": host + "/sdk/java:8",
		"selections": store.Row{"swr": registry["id"]}, "target_organization": "team"})
	app := hit("POST", "/api/apps", store.Row{"name": "协议测试", "repository": "orders", "project_id": 1})
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw}))
	current := hit("PUT", registryPath, store.Row{"base_version": 4, "insecure": false, "ca_pem": ca})
	if current["insecure"] != false || current["endpoint"] != upstream.URL || store.Int(current["version"]) != 5 {
		t.Fatal(current)
	}
	hit("POST", registryPath+"/test", nil)
	appPath := "/api/apps/" + store.String(app["id"])
	query := "?environment_id=" + store.String(env["id"])
	options := hit("GET", appPath+"/build-targets"+query, nil)
	target := store.Object(store.Array(options["items"])[0])
	if store.Int(target["version"]) != 4 || store.Int(target["current_version"]) != 5 || target["endpoint"] != "http://"+host || target["current_endpoint"] != upstream.URL {
		t.Fatal("current HTTPS must not hide the environment's old HTTP snapshot", target)
	}
	pinned, err := s.connectionAt(t.Context(), registry["id"], 4, registryBuildRead)
	if err != nil || !pinned.Registry.Insecure {
		t.Fatal("pinned credential/configuration changed implicitly", err)
	}
	requestPath := "/api/environments/" + store.String(env["id"]) + "/resource-request"
	request := hit("GET", requestPath, nil)
	hit("PUT", requestPath, store.Row{"base_version": request["version"], "entries": []any{}, "selections": request["selections"], "refresh_versions": store.Row{"swr": true}, "target_organization": "team"})
	options = hit("GET", appPath+"/build-targets"+query, nil)
	target = store.Object(store.Array(options["items"])[0])
	if store.Int(target["version"]) != 5 || target["endpoint"] != upstream.URL {
		t.Fatal("explicit update did not use HTTPS", target)
	}
	versions := hit("GET", appPath+"/build-versions"+query, nil)
	if versions["latest"] != "1.0.0" || versions["new_tag"] != "1.0.1" {
		t.Fatal(versions)
	}
}
