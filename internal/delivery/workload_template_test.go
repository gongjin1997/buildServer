package delivery

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"swr.local/swr-builder/internal/store"
)

func TestWorkloadTemplateReferencesAndRoundtrip(t *testing.T) {
	def := store.Row{"parameters": []any{store.Row{"name": "count", "type": "integer", "source": "COUNT", "default": 1}, store.Row{"name": "on", "type": "boolean", "default": false}, store.Row{"name": "code", "type": "string", "source": "CODE", "required": true}}, "objects": []any{
		store.Row{"key": "app", "base": "workload", "yaml": "spec:\n  replicas: ${params.count}\n  minReadySeconds: 5\n  template:\n    spec:\n      containers:\n        - resources:\n            requests: {memory: 99Mi}"},
		store.Row{"key": "secondary", "base": "custom", "when": "on", "yaml": "apiVersion: v1\nkind: Service\nmetadata: {name: second}"},
		store.Row{"key": "vars", "base": "configmap", "yaml": "metadata:\n  annotations:\n    entered: ${params.code}"},
		store.Row{"key": "password", "base": "custom", "yaml": "apiVersion: v1\nkind: Secret\nmetadata:\n  name: '${unit.name}-external'\nstringData:\n  pass: ${secret.PASS}"},
	}}
	tdef, err := DecodeWorkloadTemplate(def)
	if err != nil {
		t.Fatal(err)
	}
	i := RenderInput{Name: "app", Namespace: "test", Image: "test/image:hello", Spec: Defaults.Spec, Profile: Defaults.Profile, Config: store.Row{"env": []any{store.Row{"key": "COUNT", "value": "0", "origin": store.Row{"level": "global"}}, store.Row{"key": "CODE", "value": "001"}}, "secret_env": []any{store.Row{"key": "PASS", "ciphertext": "fixture-encrypted"}}}}
	base, err := Render(i)
	if err != nil {
		t.Fatal(err)
	}
	out, trace, err := tdef.Apply(i, base, store.Row{"count": 4, "code": ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 {
		t.Fatal("disabled object included", len(out))
	}
	spec := store.Object(out[0]["spec"])
	container := store.Object(store.Array(store.Object(store.Object(spec["template"])["spec"])["containers"])[0])
	if store.Int(spec["replicas"]) != 0 || container["image"] != i.Image || container["name"] != "app" || store.Int(spec["minReadySeconds"]) != 5 {
		t.Fatal("typed override or indexed merge lost existing fields")
	}
	if store.Object(store.Object(out[1]["metadata"])["annotations"])["entered"] != "" {
		t.Fatal("explicit empty value lost")
	}
	if len(trace["Deployment/app-app"]) == 0 {
		t.Fatal("missing field trace")
	}
	if out[2]["data"] != nil || out[2]["stringData"] != nil || store.Object(store.Object(out[2]["x-swr-secret-entries"])["pass"])["ciphertext"] != "fixture-encrypted" {
		t.Fatal("secret reference was not isolated")
	}
	delete(i.Config, "secret_env")
	_, _, err = tdef.Apply(i, base, nil)
	if err == nil || !strings.Contains(err.Error(), "PASS") {
		t.Fatal("missing secret was accepted")
	}
}
func TestTemplateErrorsBeforePublication(t *testing.T) {
	for _, doc := range []string{"apiVersion: v1\nkind: Secret\nmetadata: {name: literal}\nstringData: {p: forbidden}", "apiVersion: v1\nkind: Pod\nmetadata: {name: invalid}", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: x}\nx-swr-hidden: true", "a: 1\na: 2", "v: &x 1\nw: *x", "kind: ConfigMap\n---\nkind: Secret", "a: ${unknown}"} {
		def := store.Row{"objects": []any{store.Row{"key": "main", "base": "workload"}, store.Row{"key": "patch", "base": "custom", "yaml": doc}}}
		if _, e := DecodeWorkloadTemplate(def); e == nil {
			t.Fatalf("accepted invalid YAML %s", doc)
		}
	}
}

func TestTemplateObjectSwitchBeforeRendering(t *testing.T) {
	def := store.Row{"parameters": []any{store.Row{"name": "expose", "type": "boolean", "default": false}}, "objects": []any{
		store.Row{"key": "main", "base": "workload"}, store.Row{"key": "stable", "base": "service", "enabled": true}, store.Row{"key": "entry", "base": "ingress", "when": "expose"}, store.Row{"key": "scale", "base": "hpa", "enabled": true},
	}}
	tpl, e := DecodeWorkloadTemplate(def)
	if e != nil {
		t.Fatal(e)
	}
	selected, e := tpl.SelectObjects(Defaults.Spec, nil, store.Row{"expose": true})
	if e != nil {
		t.Fatal(e)
	}
	objs, e := Render(RenderInput{Name: "switched", Namespace: "test", Image: "registry.invalid/app:1", Spec: selected, Profile: Defaults.Profile})
	if e != nil {
		t.Fatal(e)
	}
	kinds := map[string]bool{}
	for _, o := range objs {
		kinds[store.String(o["kind"])] = true
		if o["kind"] == "Deployment" && store.Object(o["spec"])["replicas"] != nil {
			t.Fatal("HPA and Deployment must not both own replicas")
		}
	}
	if !kinds["Ingress"] || !kinds["HorizontalPodAutoscaler"] {
		t.Fatal(kinds)
	}
	selected, e = tpl.SelectObjects(Defaults.Spec, nil, store.Row{"expose": false})
	if e != nil || store.Bool(store.Object(selected["ingress"])["enabled"]) {
		t.Fatal("false condition lost", e)
	}
}

func TestTemplateIdentityListMergeRetainsTargetAndOtherEntries(t *testing.T) {
	spec := Merge(Defaults.Spec, store.Row{"container": store.Row{"env": []any{
		store.Row{"name": "PRESERVE", "value": "a"}, store.Row{"name": "REMOVE", "value": "b"},
	}}})
	input := RenderInput{Name: "app", Namespace: "test", Image: "registry.invalid/app:1", Spec: spec, Profile: Defaults.Profile}
	base, err := Render(input)
	if err != nil {
		t.Fatal(err)
	}
	def := store.Row{"list_merge": "identity", "objects": []any{store.Row{"key": "workload", "base": "workload", "yaml": `spec:
  template:
    spec:
      containers:
      - name: helper
        image: fixture/sidecar:1
        args:
        - ${unit.name}
      - name: ${container.name}
        env:
        - name: REMOVE
          $patch: delete
        - name: EXTRA
          value: sample
`}}}
	template, err := DecodeWorkloadTemplate(def)
	if err != nil {
		t.Fatal(err)
	}
	objects, trace, err := template.Apply(input, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	pod := store.Object(store.Object(store.Object(objects[0]["spec"])["template"])["spec"])
	containers := store.Array(pod["containers"])
	if len(containers) != 2 || store.Object(containers[0])["image"] != input.Image || store.Object(containers[1])["name"] != "helper" {
		t.Fatal(containers)
	}
	env := store.JSON(store.Object(containers[0])["env"])
	if strings.Contains(env, "REMOVE") || !strings.Contains(env, "PRESERVE") || !strings.Contains(env, "EXTRA") {
		t.Fatal(env)
	}
	traced := false
	for _, source := range trace["Deployment/app-app"] {
		if source["key"] != "unit.name" {
			continue
		}
		traced = true
		if source["path"] != "spec.template.spec.containers[1].args[0]" {
			t.Fatal("sidecar field source reported at original position", source)
		}
	}
	if !traced {
		t.Fatal("sidecar interpolation source is missing")
	}
	structure, err := template.Structure()
	if err != nil {
		t.Fatal(err)
	}
	var symbolic store.Row
	if err := yaml.Unmarshal([]byte(structure["workload"]), &symbolic); err != nil {
		t.Fatal(err)
	}
	container := store.Object(store.Array(store.Object(store.Object(store.Object(symbolic["spec"])["template"])["spec"])["containers"])[0])
	if container["name"] != "${container.name}" || container["image"] != "${image}" || strings.Contains(structure["workload"], "$patch") {
		t.Fatal("structure did not use the release merge", structure["workload"])
	}
	volumeNames := map[string]bool{}
	for _, raw := range store.Array(store.Object(store.Object(store.Object(symbolic["spec"])["template"])["spec"])["volumes"]) {
		name := store.String(store.Object(raw)["name"])
		if volumeNames[name] {
			t.Fatal("duplicate structure volume", name)
		}
		volumeNames[name] = true
	}
	if !strings.Contains(structure["workload"], "subPath: application-global.properties") {
		t.Fatal("properties are mounted as files in deployed workloads")
	}
}

func TestTemplateInterpolationKeepsInsertedValuesLiteral(t *testing.T) {
	input := "${params.a}-${params.b}"
	vars := store.Row{"params.a": "${params.b}", "params.b": "last"}
	var sources []store.Row
	out, err := expandTemplate(input, "field", vars, nil, &sources)
	if err != nil || out != "${params.b}-last" || len(sources) != 2 {
		t.Fatalf("value %v, sources %v, error %v", out, sources, err)
	}
}

func TestPreStopActionUsesConfiguredSeconds(t *testing.T) {
	for _, tc := range []struct {
		name, mode, action string
		seconds            int
	}{
		{"existing template", "", "sleep", 15},
		{"new template", "exec", "exec", 15},
		{"explicit zero", "exec", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := RenderInput{Name: "orders", Namespace: "test", Image: "registry.invalid/app:1", PreStopAction: tc.mode,
				Spec: store.Row{"workload": store.Row{"pre_stop_seconds": tc.seconds}}}
			objects, err := Render(input)
			if err != nil {
				t.Fatal(err)
			}
			w := workloadBases(objects)["workload"][0]
			pod := store.Object(store.Object(store.Object(w["spec"])["template"])["spec"])
			c := store.Object(store.Array(pod["containers"])[0])
			hook := store.Object(store.Object(c["lifecycle"])["preStop"])
			if tc.action == "" && len(hook) != 0 || tc.action != "" && (len(hook) != 1 || hook[tc.action] == nil) {
				t.Fatal(hook)
			}
			if tc.action == "exec" && store.JSON(store.Object(hook["exec"])["command"]) != `["/bin/sh","-c","sleep 15"]` {
				t.Fatal(hook)
			}
		})
	}
}

// REL-03：模板基于 files 生成的环境级共享文件对象不能带服务归属标签，第二个服务才能继续下发。
func TestTemplateKeepsSharedFileObjectsUnowned(t *testing.T) {
	def := store.Row{"objects": []any{store.Row{"key": "workload", "base": "workload"}, store.Row{"key": "files", "base": "files"}}}
	tpl, err := DecodeWorkloadTemplate(def)
	if err != nil {
		t.Fatal(err)
	}
	config := store.Row{"files": []any{
		store.Row{"name": "global-config", "kind": "files", "origin": store.Row{"scope_type": "environment"}, "entries": []any{store.Row{"key": "global.properties", "value": "a=1"}}},
		store.Row{"name": "own-config", "kind": "files", "origin": store.Row{"scope_type": "service"}, "entries": []any{store.Row{"key": "own.properties", "value": "b=2"}}},
	}}
	labelsFor := func(service int64) map[string]store.Row {
		input := RenderInput{ServiceID: service, Name: "app" + store.String(service), Namespace: "test", Image: "registry.invalid/app:1", Spec: Defaults.Spec, Profile: Defaults.Profile, Config: config}
		base, err := Render(input)
		if err != nil {
			t.Fatal(err)
		}
		objects, _, err := tpl.Apply(input, base, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]store.Row{}
		for _, o := range objects {
			m := store.Object(o["metadata"])
			out[store.String(o["kind"])+"/"+store.String(m["name"])] = store.Object(m["labels"])
		}
		return out
	}
	first, second := labelsFor(11), labelsFor(12)
	shared := first["ConfigMap/global-config"]
	if shared == nil || shared["swr-builder/shared"] != "true" || shared["swr-builder/service"] != nil || shared["app.kubernetes.io/managed-by"] != "swr-builder" {
		t.Fatal("shared file object must stay unowned", shared)
	}
	if own := first["ConfigMap/own-config"]; own == nil || own["swr-builder/service"] != "11" || own["swr-builder/shared"] != nil {
		t.Fatal("service file object must keep its owner", own)
	}
	desired := store.Row{"metadata": store.Row{"labels": second["ConfigMap/global-config"]}}
	live := store.Row{"metadata": store.Row{"labels": first["ConfigMap/global-config"]}}
	if err := ValidateApplyTarget(live, desired, false); err != nil {
		t.Fatal("second service must be able to update the shared object", err)
	}
	// 旧版本误写过 service 标签的共享对象允许纠正，普通服务对象仍然拒绝。
	legacy := store.Row{"metadata": store.Row{"labels": store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/shared": "true", "swr-builder/service": "11"}}}
	if err := ValidateApplyTarget(legacy, desired, false); err != nil {
		t.Fatal("mislabelled shared object must be repairable", err)
	}
	owned := store.Row{"metadata": store.Row{"labels": store.Row{"app.kubernetes.io/managed-by": "swr-builder", "swr-builder/service": "11"}}}
	if err := ValidateApplyTarget(owned, desired, false); err == nil {
		t.Fatal("object owned by another service must not be adopted as shared")
	}
}
