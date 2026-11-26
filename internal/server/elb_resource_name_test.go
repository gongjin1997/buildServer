package server

import (
	"encoding/base64"
	"strings"
	"testing"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func TestELBResourceNameDoesNotSetIngressHost(t *testing.T) {
	s, serviceID, _, cookie, _ := deploymentFixture(t, false)
	ctx := t.Context()
	unit, err := s.service(ctx, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	api := func(method, path string, body store.Row, want int) store.Row {
		t.Helper()
		status, data, _ := call(t, s, method, path, body, cookie, method != "GET")
		if status != want {
			t.Fatalf("%s %s: got %d, want %d, response %v", method, path, status, want, data)
		}
		return data
	}
	environment := func(code string) any {
		t.Helper()
		return api("POST", "/api/environments", store.Row{"name": code, "code": code, "tier": "test"}, 200)["id"]
	}
	source, target := environment("elb-source"), environment("elb-target")
	sourcePath, targetPath := "/api/environments/"+store.String(source), "/api/environments/"+store.String(target)
	api("POST", targetPath+"/namespaces", store.Row{"namespace_id": unit["namespace_id"]}, 200)
	const name, instanceID, host = "业务入口_ELB.V2-A1", "instance-fixture-01", "orders.example.test"
	attrs := store.Row{"instance_id": instanceID}
	input := store.Row{"name": " " + name + " ", "type": "elb", "scope_type": "environment", "scope_id": source, "attributes": attrs}
	created := api("POST", "/api/resources", input, 200)
	if created["name"] != name {
		t.Fatalf("resource name did not preserve its spelling: %v", created)
	}
	api("POST", "/api/resources", input, 409)
	for _, badName := range []string{"bad/name", "bad@version", "bad#alias", "bad name", strings.Repeat("名", 254)} {
		input["name"] = badName
		api("POST", "/api/resources", input, 400)
	}
	input["name"] = "legacy.elb"
	legacy := api("POST", "/api/resources", input, 200)
	input["base_version"] = 1
	api("PUT", "/api/resources/"+store.String(legacy["id"]), input, 200)

	export := func(path, view, query string) []byte {
		t.Helper()
		encoded := api("GET", path+"/config-transfer/export?view="+view+query, nil, 200)["content_base64"]
		data, err := base64.StdEncoding.DecodeString(store.String(encoded))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	apply := func(view string, data []byte) {
		t.Helper()
		path := targetPath + "/config-transfer/"
		status, result := uploadTestSheet(t, s, cookie, path+"preview?view="+view, data, "")
		if status != 200 || !store.Bool(result["can_apply"]) {
			t.Fatalf("%s workbook preview: %d %v", view, status, result)
		}
		status, result = uploadTestSheet(t, s, cookie, path+"apply?view="+view, data, store.String(result["token"]))
		if status != 200 || store.Int(result["applied"]) < 1 {
			t.Fatalf("%s workbook apply: %d %v", view, status, result)
		}
	}
	data := export(sourcePath, "resources", "&type=elb&q=ELB.V2")
	workbook, err := configxlsx.Read(data, "resources", false)
	if err != nil || len(workbook.Rows) != 1 || workbook.Rows[0].Cells["资源名称"] != name {
		t.Fatalf("resource name lost in workbook: %v %v", workbook.Rows, err)
	}
	apply("resources", data)
	targetResources := store.Array(api("GET", targetPath+"/resources?type=elb", nil, 200)["items"])
	if len(targetResources) != 1 || store.Object(targetResources[0])["name"] != name {
		t.Fatalf("resource workbook registered wrong entry: %v", targetResources)
	}
	resource := store.Object(targetResources[0])

	const unitName = "workbook-elb"
	const pin = "环境/elb/" + name + "@1#EDGE"
	data, err = configxlsx.Write("bindings", false, []map[string]string{{
		"项目": store.String(unit["project_name"]), "应用": store.String(unit["app_name"]), "命名空间": store.String(unit["namespace_name"]),
		"部署单元": unitName, "资源绑定": pin,
	}})
	if err != nil {
		t.Fatal(err)
	}
	apply("bindings", data)
	workbook, err = configxlsx.Read(export(targetPath, "bindings", ""), "bindings", false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range workbook.Rows {
		if row.Cells["部署单元"] == unitName {
			found = row.Cells["资源绑定"] == pin
		}
	}
	if !found {
		t.Fatal("binding workbook did not round trip the ELB resource name and version")
	}
	api("PUT", "/api/resources/"+store.String(resource["id"]), store.Row{
		"name": name, "base_version": 1, "attributes": store.Row{"instance_id": "instance-fixture-02"},
	}, 200)
	bound, err := s.DB.One(ctx, "SELECT id FROM services WHERE name=$1 AND namespace_id=$2", unitName, unit["namespace_id"])
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := s.get(ctx, "namespaces", store.Int(unit["namespace_id"]))
	if err != nil {
		t.Fatal(err)
	}
	entry, _, err := s.ingressEntry(ctx, bound, namespace, store.Row{})
	if err != nil || entry["elb_id"] != instanceID {
		t.Fatalf("binding did not preserve the ELB instance version: %v %v", entry, err)
	}
	spec := delivery.Merge(delivery.Defaults.Spec, store.Row{"ingress": store.Row{"enabled": true, "host": host}})
	profile := delivery.Merge(delivery.Defaults.Profile, store.Row{"ingress_entry": entry})
	objects, err := delivery.Render(delivery.RenderInput{Name: unitName, Namespace: store.String(namespace["name"]), ServiceID: store.Int(bound["id"]),
		Image: "example.test/app:1", Spec: spec, Profile: profile, Config: store.Row{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range objects {
		if object["kind"] != "Ingress" {
			continue
		}
		annotations := store.Object(store.Object(object["metadata"])["annotations"])
		rules := store.Array(store.Object(object["spec"])["rules"])
		if annotations["kubernetes.io/elb.id"] != instanceID || len(rules) != 1 || store.Object(rules[0])["host"] != host {
			t.Fatalf("resource name affected the ingress routing or ELB instance: %v", object)
		}
		return
	}
	t.Fatal("expected an Ingress object")
}
