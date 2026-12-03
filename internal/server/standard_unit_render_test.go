package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// A unit created in an environment renders the standard 1.6.4 k8s packages: its own production-config with only the
// parameters its artifact references, its properties, the runtime ConfigMap of configmap.mustache, a NodePort
// Service with the https port under TLS_ENABLE and an ELB Ingress. The namespace-shared package is not used.
func TestStandardUnitRendersStandardPackages(t *testing.T) {
	s, old, _, cookie, _ := deploymentFixture(t, false)
	ctx := context.Background()
	legacy, err := s.service(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	hit := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		code, r, _ := call(t, s, method, path, body, cookie, true)
		if code != want {
			t.Fatalf("%s %s: %d %v", method, path, code, r)
		}
		return r
	}
	env := hit("POST", "/api/environments", store.Row{"name": "标准渲染", "code": "std-render", "tier": "test"}, 200)["id"]
	base := "/api/environments/" + store.String(env)
	nid, pid, aid := legacy["namespace_id"], legacy["project_id"], legacy["app_id"]
	if _, err = s.DB.Exec(ctx, "UPDATE namespaces SET environment_id=$1 WHERE id=$2", env, nid); err != nil {
		t.Fatal(err)
	}
	elb := hit("POST", "/api/resources", store.Row{"type": "elb", "scope_type": "environment", "scope_id": env, "name": "entry", "attributes": store.Row{"instance_id": "elb-id-1", "elb_class": "performance", "ingress_class": "cce", "port": 443}}, 200)
	request := hit("GET", base+"/resource-request", nil, 200)
	hit("PUT", base+"/resource-request", store.Row{"base_version": request["version"], "entries": []any{}, "selections": store.Row{"elb": elb["id"]}}, 200)

	var archive, body bytes.Buffer
	z := zip.NewWriter(&archive)
	for _, f := range [][2]string{
		{"global", "orders.endpoint=${ORDERS_ENDPOINT}\nunit.name=${DU_NAME}\nlevel=${LOG_LEVEL:info}\nlock=${EMPTY}\n"},
		{"secret", "db.password=${DB_PWD}\n"},
	} {
		w, e := z.Create("config_" + f[0] + "/v1/application-" + f[0] + ".properties")
		if e != nil {
			t.Fatal(e)
		}
		io.WriteString(w, f[1])
	}
	z.Close()
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("file", "deployment.zip")
	part.Write(archive.Bytes())
	mw.Close()
	r := httptest.NewRequest("POST", fmt.Sprintf("/api/apps/%v/config-artifacts", aid), &body)
	r.AddCookie(cookie)
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var artifact store.Row
	json.Unmarshal(w.Body.Bytes(), &artifact)
	templatePath := base + "/app-bindings/" + store.String(aid) + "/template"
	hit("PUT", templatePath, store.Row{"base_version": 0, "workload_kind": "Deployment", "required_resources": []string{}, "required_params": []string{}, "secret_refs": []string{}, "certificate_refs": []any{}, "config_artifact_version_id": artifact["id"]}, 200)

	fields := base + "/system-config"
	find := func(key, view string) store.Row {
		t.Helper()
		for _, v := range store.Array(hit("GET", fmt.Sprintf("%s?q=%s&view=%s", fields, key, view), nil, 200)["items"]) {
			if row := store.Object(v); row["key"] == key {
				return row
			}
		}
		t.Fatalf("找不到 %s", key)
		return nil
	}
	tls := find("TLS_ENABLE", "global")
	hit("PUT", fields+"/"+store.String(tls["id"]), store.Row{"base_version": tls["base_version"], "value": "true", "enabled": true}, 200)
	hit("POST", fields, store.Row{"key": "ORDERS_ENDPOINT", "kind": "env", "value": "https://orders.example.test", "enabled": true}, 200)
	hit("POST", fields, store.Row{"key": "UNREFERENCED_FLAG", "kind": "env", "value": "not-delivered", "enabled": true}, 200)
	for key, value := range map[string]string{"DB_PWD": "private-fixture-password", "RASP_SECRET": "private-fixture-rasp", "UNUSED_SECRET": "private-fixture-unused"} {
		hit("POST", fields, store.Row{"key": key, "kind": "secret_env", "enabled": false}, 200)
		secret := find(key, "sensitive")
		hit("PUT", fields+"/"+store.String(secret["id"]), store.Row{"base_version": secret["base_version"], "value": value, "enabled": true}, 200)
	}

	unit := store.Row{"name": "orders-std", "project_id": pid, "app_id": aid, "namespace_id": nid}
	preview := hit("POST", base+"/app-bindings/preview", unit, 200)
	if !store.Bool(preview["ready"]) {
		t.Fatal("standard-layout unit not ready", preview["missing"])
	}
	unit["preview_token"] = preview["preview_token"]
	r = httptest.NewRequest("POST", base+"/app-bindings", bytes.NewBufferString(store.JSON(unit)))
	r.AddCookie(cookie)
	r.Header.Set("X-Requested-With", "XMLHttpRequest")
	r.Header.Set("Idempotency-Key", "std-render-unit")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var created store.Row
	json.Unmarshal(w.Body.Bytes(), &created)
	svc, err := s.service(ctx, store.Int(created["id"]))
	if err != nil {
		t.Fatal(err)
	}
	if store.Object(svc["spec"])["layout"] != delivery.LayoutStandard {
		t.Fatalf("a new unit must carry the standard layout: %v", svc["spec"])
	}
	objects, _, err := s.render(ctx, svc, "registry.test/team/orders@sha256:"+strings.Repeat("a", 64), 0)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]store.Row{}
	keys := []string{}
	for _, o := range objects {
		byKey[objectKey(o)] = o
		keys = append(keys, objectKey(o))
	}
	for _, want := range []string{"ConfigMap/orders-std-configmap", "Secret/orders-std-secrets", "ConfigMap/orders-std-properties", "ConfigMap/orders-std-production-config",
		"Secret/orders-std-secret-properties", "Service/orders-std", "Deployment/orders-std", "Ingress/orders-std-ingress"} {
		if byKey[want] == nil {
			t.Fatalf("missing %s in %v", want, keys)
		}
	}
	if byKey["ConfigMap/production-deploy-config"] != nil {
		t.Fatal("a standard-layout unit must not use the namespace-shared package")
	}
	data := func(key, file string) string { return store.String(store.Object(byKey[key]["data"])[file]) }
	if got := data("ConfigMap/orders-std-production-config", "application.properties"); got != "spring.profiles.include=iac,global,custom,secret\n" {
		t.Fatalf("profiles: %q", got)
	}
	global := data("ConfigMap/orders-std-production-config", "application-global.properties")
	if !strings.Contains(global, "ORDERS_ENDPOINT=https://orders.example.test") || strings.Contains(global, "EMPTY") || strings.Contains(global, "DU_NAME") ||
		strings.Contains(global, "UNREFERENCED_FLAG") || strings.Contains(global, "private-fixture") || data("ConfigMap/orders-std-production-config", "log4j2-std.xml") == "" {
		t.Fatalf("application-global.properties holds only referenced parameters:\n%s", global)
	}
	custom := data("ConfigMap/orders-std-properties", "application-custom.properties")
	// EMPTY is sensitive in the catalog (the reference platform's secret configuration lists it), so a property using it is private.
	if !strings.Contains(custom, "orders.endpoint=${ORDERS_ENDPOINT}") || strings.Contains(custom, "db.password") || strings.Contains(custom, "lock=") {
		t.Fatalf("application-custom.properties keeps the artifact as written:\n%s", custom)
	}
	runtime := store.Object(byKey["ConfigMap/orders-std-configmap"]["data"])
	if runtime["DU_NAME"] != "orders-std" || runtime["SERVER_SCHEMA"] != "https" || runtime["spring.profiles.active"] != "uat" || runtime["slice_id"] == nil ||
		runtime["ADS_GRAY"] != nil || runtime["UNREFERENCED_FLAG"] != nil || runtime["ORDERS_ENDPOINT"] != nil || !strings.Contains(store.String(runtime["JAVA_OPTS"]), "-Dapollo.bootstrap.enabled=false") {
		t.Fatalf("runtime ConfigMap: %v", runtime)
	}
	// The Secret carries what the unit uses: artifact references and the reference platform's runtime inputs (RASP_SECRET), not every
	// sensitive value of the environment.
	entries := store.Object(byKey["Secret/orders-std-secrets"]["x-swr-secret-entries"])
	if entries["DB_PWD"] == nil || entries["RASP_SECRET"] == nil || entries["UNUSED_SECRET"] != nil || strings.Contains(store.JSON(redactObjects(objects)), "private-fixture") {
		t.Fatalf("the unit's sensitive variables travel in its Secret and never in the preview: %v", slices.Sorted(maps.Keys(entries)))
	}
	workload := byKey["Deployment/orders-std"]
	pod := podSpec(workload)
	container := store.Object(store.Array(pod["containers"])[0])
	env0 := store.Object(store.Array(container["env"])[0])
	if container["name"] != "orders-std" || env0["name"] != "ADS_GRAY" || env0["value"] != "pro" || container["imagePullPolicy"] != "Always" ||
		store.Object(store.Object(container["readinessProbe"])["httpGet"])["scheme"] != "HTTPS" || store.Int(pod["terminationGracePeriodSeconds"]) != 180 {
		t.Fatalf("workload: %s", store.JSON(container))
	}
	volumes := map[string]bool{}
	for _, raw := range store.Array(pod["volumes"]) {
		volumes[store.String(store.Object(raw)["name"])] = true
	}
	if !volumes["production-deploy-v"] || !volumes["app-configmap"] || !volumes["ekslog"] || len(volumes) != 4 {
		t.Fatalf("volumes: %v", volumes)
	}
	ports := store.JSON(store.Object(byKey["Service/orders-std"]["spec"])["ports"])
	if store.Object(byKey["Service/orders-std"]["spec"])["type"] != "NodePort" || !strings.Contains(ports, `"port":8003`) || !strings.Contains(ports, `"port":8443`) {
		t.Fatalf("service: %s", ports)
	}
	ingress := byKey["Ingress/orders-std-ingress"]
	annotations := store.Object(store.Object(ingress["metadata"])["annotations"])
	if annotations["kubernetes.io/elb.id"] != "elb-id-1" || annotations["kubernetes.io/elb.port"] != "443" || !strings.Contains(store.JSON(ingress["spec"]), `"host":"orders-std.orders-test"`) {
		t.Fatalf("ingress: %s", store.JSON(ingress))
	}
}
