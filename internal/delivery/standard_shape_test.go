package delivery

import (
	"bytes"
	"flag"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"swr.local/swr-builder/internal/store"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden manifests")

// standardUnitInput describes a managed unit the way the server hands it to the renderer: the runtime ConfigMap keys,
// one sensitive variable, the three file groups of the reference platform's config packages with one mount per file, an ELB entry
// and a node pool. All values are placeholders.
func standardUnitInput(tls bool) RenderInput {
	file := func(name, kind string, dir string, keys ...string) (store.Row, []any) {
		entries, mounts := []any{}, []any{}
		for _, key := range keys {
			entry := store.Row{"key": key, "value": "<" + key + ">"}
			if kind == "secret_files" {
				entry = store.Row{"key": key, "ciphertext": "enc:test"}
			}
			entries = append(entries, entry)
			mounts = append(mounts, store.Row{"config": name, "file_key": key, "path": dir + "/" + key})
		}
		return store.Row{"name": name, "kind": kind, "entries": entries}, mounts
	}
	// The server names the files after the unit, the renderer also accepts their roles (see TestFileRolesAndNames).
	certs, certMounts := file("orders-certs-secret", "secret_files", "/opt/security/rootkeys", "cacerts", "te.pfx")
	properties, propertyMounts := file("orders-properties", "files", "/app/config", "application-custom.properties")
	production, productionMounts := file("orders-production-config", "files", "/app/config", "application.properties", "application-global.properties", "log4j2-std.xml")
	mounts := append(append(certMounts, productionMounts[:2]...), propertyMounts...)
	mounts = append(mounts, productionMounts[2])
	profile := Merge(StandardProfile(), store.Row{
		"scheduling":    store.Row{"node_pool": "pool-a"},
		"ingress_entry": store.Row{"elb_id": "elb-id-1", "elb_class": "performance", "ingress_class": "cce", "port": 443, "default_port": true, "certificate_ids": []any{"cert-id-1"}},
	})
	spec := Merge(Defaults.Spec, StandardSpec(store.Row{"mounts": mounts, "hpa": store.Row{"enabled": true}, "workload": store.Row{"pre_stop_seconds": 30},
		"probes": store.Row{"startupProbe": store.Row{"failureThreshold": 15}}}))
	return RenderInput{ServiceID: 7, RevisionID: 3, Name: "orders", Namespace: "erp-test", Image: "registry.example/team/orders@sha256:" + strings.Repeat("a", 64),
		PreStopAction: "exec", AppID: "app-id-1", TLS: tls, Spec: spec, Profile: profile,
		Config: store.Row{
			"env": []any{store.Row{"key": "ADS_GRAY", "value": "pro"}, store.Row{"key": "DU_NAME", "value": "orders"}, store.Row{"key": "his_app_id", "value": "app-id-1"},
				store.Row{"key": "docker_env", "value": "default"}, store.Row{"key": "pcloud_subapp_name", "value": "orders"}, store.Row{"key": "SERVER_SCHEMA", "value": "https"}},
			"secret_env": []any{store.Row{"key": "RASP_SECRET", "ciphertext": "enc:test"}},
			"files":      []any{certs, properties, production},
		}}
}

func manifestText(t *testing.T, objects []store.Row) string {
	t.Helper()
	var out bytes.Buffer
	for n, o := range objects {
		doc := store.Clone(o)
		delete(doc, "x-swr-role")
		// The renderer carries secret entries beside the object; the manifest shows their keys only.
		if entries := store.Object(doc["x-swr-secret-entries"]); doc["kind"] == "Secret" {
			data := store.Row{}
			for k := range entries {
				data[k] = "<secret>"
			}
			doc["data"] = data
		}
		delete(doc, "x-swr-secret-entries")
		meta := store.Object(store.Object(store.Object(doc["spec"])["template"])["metadata"])
		if ann := store.Object(meta["annotations"]); ann["swr-builder/config-hash"] != nil {
			ann["swr-builder/config-hash"] = "<config hash>"
		}
		body, err := yaml.Marshal(map[string]any(doc))
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			out.WriteString("---\n")
		}
		out.Write(body)
	}
	return out.String()
}

// The golden file is the object set of the standard 1.6.4 k8s packages for one DU, plus the platform's ownership labels
// and the Secret that carries sensitive variables (the reference platform's ACC envelope is not reproduced).
func TestManagedUnitFollowsStandardPackages(t *testing.T) {
	objects, err := Render(standardUnitInput(true))
	if err != nil {
		t.Fatal(err)
	}
	got := manifestText(t, objects)
	const path = "testdata/standard_managed_unit.golden.yaml"
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("managed unit manifest differs from %s (run go test ./internal/delivery -run TestManagedUnitFollowsStandardPackages -update after reviewing):\n%s", path, got)
	}
}

func renderedObject(t *testing.T, objects []store.Row, kind, name string) store.Row {
	t.Helper()
	for _, o := range objects {
		if o["kind"] == kind && store.Object(o["metadata"])["name"] == name {
			return o
		}
	}
	t.Fatalf("%s/%s was not rendered", kind, name)
	return nil
}

func podOf(workload store.Row) store.Row {
	return store.Object(store.Object(store.Object(workload["spec"])["template"])["spec"])
}

// The reference platform names every object after the DU: no -app or -service suffix, and the host is <unit>.<namespace>.
func TestStandardNamingRules(t *testing.T) {
	names := ObjectNames(RenderInput{Name: "orders", Namespace: "erp-test", Spec: StandardSpec(store.Row{}), Profile: StandardProfile()})
	want := store.Row{"deployment": "orders", "container": "orders", "service": "orders", "ingress": "orders-ingress", "hpa": "orders-hpa", "configmap": "orders-configmap",
		"secret": "orders-secrets", "properties": "orders-properties", "production": "orders-production-config", "certs": "orders-certs-secret"}
	if store.JSON(names) != store.JSON(want) {
		t.Fatalf("names: %s", store.JSON(names))
	}
	// A unit keeps the names pinned in its own specification whatever the rules say.
	pinned := StandardSpec(store.Row{"names": store.Row{"deployment": "orders-app", "service": "orders-service", "hpa": "orders-app"}})
	names = ObjectNames(RenderInput{Name: "orders", Namespace: "erp-test", Spec: pinned, Profile: StandardProfile()})
	if names["deployment"] != "orders-app" || names["service"] != "orders-service" || names["hpa"] != "orders-app" || names["configmap"] != "orders-configmap" {
		t.Fatalf("pinned names: %v", names)
	}
	objects, err := Render(standardUnitInput(false))
	if err != nil {
		t.Fatal(err)
	}
	ingress := renderedObject(t, objects, "Ingress", "orders-ingress")
	rule := store.Object(store.Array(store.Object(ingress["spec"])["rules"])[0])
	if rule["host"] != "orders.erp-test" {
		t.Fatalf("host: %v", rule["host"])
	}
}

// One volume per configuration object, each file mounted with subPath and without readOnly, as in deployment.mustache.
func TestConfigurationObjectsMountAsStandardVolumes(t *testing.T) {
	objects, err := Render(standardUnitInput(true))
	if err != nil {
		t.Fatal(err)
	}
	pod := podOf(renderedObject(t, objects, "Deployment", "orders"))
	volumes := map[string]string{}
	for _, raw := range store.Array(pod["volumes"]) {
		v := store.Object(raw)
		name := store.String(v["name"])
		if volumes[name] != "" {
			t.Fatalf("volume %s is declared twice", name)
		}
		switch {
		case v["configMap"] != nil:
			volumes[name] = "ConfigMap/" + store.String(store.Object(v["configMap"])["name"])
		case v["secret"] != nil:
			volumes[name] = "Secret/" + store.String(store.Object(v["secret"])["secretName"])
			if store.Int(store.Object(v["secret"])["defaultMode"]) != 420 {
				t.Fatalf("secret volume %s needs defaultMode 420", name)
			}
		case v["hostPath"] != nil:
			volumes[name] = "hostPath:" + store.String(store.Object(v["hostPath"])["path"])
			if store.Object(v["hostPath"])["type"] != nil {
				t.Fatal("the standard log volume has no hostPath type")
			}
		}
	}
	want := map[string]string{"production-deploy-v": "ConfigMap/orders-production-config", "app-configmap": "ConfigMap/orders-properties",
		"certs-secret": "Secret/orders-certs-secret", "ekslog": "hostPath:/data01/log/ekslog"}
	if store.JSON(volumes) != store.JSON(want) {
		t.Fatalf("volumes: %s", store.JSON(volumes))
	}
	mounts := map[string]string{}
	for _, raw := range store.Array(store.Object(store.Array(pod["containers"])[0])["volumeMounts"]) {
		m := store.Object(raw)
		if m["readOnly"] != nil {
			t.Fatalf("mount %v must not set readOnly", m["mountPath"])
		}
		mounts[store.String(m["mountPath"])] = store.String(m["name"]) + ":" + store.String(m["subPath"]) + store.String(m["subPathExpr"])
	}
	wantMounts := map[string]string{
		"/opt/security/rootkeys/cacerts": "certs-secret:cacerts", "/opt/security/rootkeys/te.pfx": "certs-secret:te.pfx",
		"/app/config/application.properties":        "production-deploy-v:application.properties",
		"/app/config/application-global.properties": "production-deploy-v:application-global.properties",
		"/app/config/log4j2-std.xml":                "production-deploy-v:log4j2-std.xml",
		"/app/config/application-custom.properties": "app-configmap:application-custom.properties",
		"/applog": "ekslog:$(his_app_id)/$(docker_env)/erp/$(POD_NAMESPACE)/$(pcloud_subapp_name)/$(POD_NAME)",
	}
	if store.JSON(mounts) != store.JSON(wantMounts) {
		t.Fatalf("mounts: %s", store.JSON(mounts))
	}
	for _, name := range []string{"orders-production-config", "orders-properties"} {
		labels := store.Object(store.Object(renderedObject(t, objects, "ConfigMap", name)["metadata"])["labels"])
		if labels["swr-builder/service"] != "7" || labels["swr-builder/shared"] != nil {
			t.Fatalf("%s belongs to the unit: %v", name, labels)
		}
	}
}

// ADS_GRAY is written on the container like the reference platform does; its value still comes from the effective configuration.
func TestLiteralContainerVariableLeavesTheConfigMap(t *testing.T) {
	input := standardUnitInput(false)
	for _, raw := range store.Array(input.Config["env"]) {
		if e := store.Object(raw); e["key"] == "ADS_GRAY" {
			e["value"] = "gray"
		}
	}
	objects, err := Render(input)
	if err != nil {
		t.Fatal(err)
	}
	data := store.Object(renderedObject(t, objects, "ConfigMap", "orders-configmap")["data"])
	if _, ok := data["ADS_GRAY"]; ok || data["DU_NAME"] != "orders" {
		t.Fatalf("configmap data: %v", data)
	}
	env := store.Array(store.Object(store.Array(podOf(renderedObject(t, objects, "Deployment", "orders"))["containers"])[0])["env"])
	names := []string{}
	for _, raw := range env {
		names = append(names, store.String(store.Object(raw)["name"]))
	}
	if strings.Join(names, ",") != "ADS_GRAY,HOST_IP,POD_NAME,POD_NAMESPACE,POD_IP" || store.Object(env[0])["value"] != "gray" {
		t.Fatalf("container env: %s", store.JSON(env))
	}
	// A unit created before the standard layout keeps the variable in its ConfigMap.
	input = standardUnitInput(false)
	input.Spec = Merge(input.Spec, store.Row{"layout": "", "container": store.Row{"env": []any{}}})
	if objects, err = Render(input); err != nil {
		t.Fatal(err)
	}
	if store.Object(renderedObject(t, objects, "ConfigMap", "orders-configmap")["data"])["ADS_GRAY"] != "pro" {
		t.Fatal("ADS_GRAY must stay in the ConfigMap of an earlier unit")
	}
}

// TLS_ENABLE is the one switch for the probe scheme, the https Service port and the ELB listener.
func TestTLSSwitchDrivesProbesServiceAndIngress(t *testing.T) {
	for _, tls := range []bool{false, true} {
		objects, err := Render(standardUnitInput(tls))
		if err != nil {
			t.Fatal(err)
		}
		container := store.Object(store.Array(podOf(renderedObject(t, objects, "Deployment", "orders"))["containers"])[0])
		wantScheme, wantPorts, wantListener := "HTTP", `[{"name":"http","port":8003,"protocol":"TCP","targetPort":8003}]`, "80"
		if tls {
			wantScheme, wantListener = "HTTPS", "443"
			wantPorts = `[{"name":"http","port":8003,"protocol":"TCP","targetPort":8003},{"name":"https","port":8443,"protocol":"TCP","targetPort":8443}]`
		}
		for _, probe := range []string{"startupProbe", "readinessProbe", "livenessProbe"} {
			if got := store.Object(store.Object(container[probe])["httpGet"])["scheme"]; got != wantScheme {
				t.Fatalf("tls=%v %s scheme %v", tls, probe, got)
			}
		}
		service := store.Object(renderedObject(t, objects, "Service", "orders")["spec"])
		if service["type"] != "NodePort" || store.JSON(service["ports"]) != wantPorts {
			t.Fatalf("tls=%v service: %s", tls, store.JSON(service))
		}
		ingress := renderedObject(t, objects, "Ingress", "orders-ingress")
		annotations := store.Object(store.Object(ingress["metadata"])["annotations"])
		if annotations["kubernetes.io/elb.port"] != wantListener || annotations["kubernetes.io/elb.id"] != "elb-id-1" || annotations["kubernetes.io/elb.class"] != "performance" {
			t.Fatalf("tls=%v ingress annotations: %v", tls, annotations)
		}
		if _, withCertificate := annotations["kubernetes.io/elb.tls-certificate-ids"]; withCertificate != tls {
			t.Fatalf("tls=%v certificate annotation: %v", tls, annotations)
		}
		// Site additions stay off unless configured.
		if annotations["kubernetes.io/elb.listener-master-ingress"] != nil || strings.Contains(store.JSON(ingress["spec"]), "url-match-mode") {
			t.Fatalf("optional ingress settings rendered by default: %s", store.JSON(ingress))
		}
		backend := store.JSON(store.Object(ingress["spec"])["rules"])
		if !strings.Contains(backend, `"service":{"name":"orders","port":{"number":8003}}`) || store.Object(ingress["spec"])["ingressClassName"] != "cce" {
			t.Fatalf("ingress backend: %s", backend)
		}
	}
	// An explicit probe scheme still overrides the switch.
	input := standardUnitInput(true)
	input.Spec = Merge(input.Spec, store.Row{"probe": store.Row{"scheme": "HTTP"}})
	objects, err := Render(input)
	if err != nil {
		t.Fatal(err)
	}
	container := store.Object(store.Array(podOf(renderedObject(t, objects, "Deployment", "orders"))["containers"])[0])
	if store.Object(store.Object(container["livenessProbe"])["httpGet"])["scheme"] != "HTTP" {
		t.Fatal("explicit probe scheme lost")
	}
}

// The optional site settings render only when set: a shared ELB listener and CCE's URL match mode.
func TestIngressSiteAdditionsAreOptIn(t *testing.T) {
	input := standardUnitInput(true)
	entry := store.Object(input.Profile["ingress_entry"])
	entry["listener_master_ingress"], entry["url_match_mode"], entry["port"], entry["default_port"] = "shared-ns/shared-ingress", "STARTS_WITH", 8443, false
	objects, err := Render(input)
	if err != nil {
		t.Fatal(err)
	}
	ingress := renderedObject(t, objects, "Ingress", "orders-ingress")
	annotations := store.Object(store.Object(ingress["metadata"])["annotations"])
	if annotations["kubernetes.io/elb.listener-master-ingress"] != "shared-ns/shared-ingress" || annotations["kubernetes.io/elb.port"] != "8443" {
		t.Fatalf("annotations: %v", annotations)
	}
	if !strings.Contains(store.JSON(ingress["spec"]), `"property":{"ingress.beta.kubernetes.io/url-match-mode":"STARTS_WITH"}`) {
		t.Fatalf("url match mode: %s", store.JSON(ingress["spec"]))
	}
}

// the reference platform's hpa.mustache: the HPA is named <unit>-hpa and scales with Pods and Percent policies in both directions.
func TestHPAFollowsStandardTemplate(t *testing.T) {
	objects, err := Render(standardUnitInput(false))
	if err != nil {
		t.Fatal(err)
	}
	spec := store.Object(renderedObject(t, objects, "HorizontalPodAutoscaler", "orders-hpa")["spec"])
	if store.Int(spec["minReplicas"]) != 2 || store.Int(spec["maxReplicas"]) != 4 || store.JSON(spec["scaleTargetRef"]) != `{"apiVersion":"apps/v1","kind":"Deployment","name":"orders"}` {
		t.Fatalf("hpa: %s", store.JSON(spec))
	}
	if got := store.JSON(spec["metrics"]); got != `[{"resource":{"name":"cpu","target":{"averageUtilization":55,"type":"Utilization"}},"type":"Resource"}]` {
		t.Fatalf("metrics: %s", got)
	}
	want := `{"scaleDown":{"policies":[{"periodSeconds":100,"type":"Pods","value":2},{"periodSeconds":100,"type":"Percent","value":10}],"selectPolicy":"Min","stabilizationWindowSeconds":300},` +
		`"scaleUp":{"policies":[{"periodSeconds":15,"type":"Pods","value":2},{"periodSeconds":15,"type":"Percent","value":20}],"selectPolicy":"Max","stabilizationWindowSeconds":0}}`
	if got := store.JSON(spec["behavior"]); got != want {
		t.Fatalf("behavior: %s", got)
	}
	if store.Object(renderedObject(t, objects, "Deployment", "orders")["spec"])["replicas"] != nil {
		t.Fatal("the HPA owns the replica count")
	}
}

// deployment.mustache: labels, strategy, probes, preStop, container flags and resources.
func TestWorkloadFollowsStandardDeploymentTemplate(t *testing.T) {
	input := standardUnitInput(true)
	input.Spec = Merge(input.Spec, store.Row{"hpa": store.Row{"enabled": false}})
	objects, err := Render(input)
	if err != nil {
		t.Fatal(err)
	}
	workload := renderedObject(t, objects, "Deployment", "orders")
	labels := store.Object(store.Object(workload["metadata"])["labels"])
	if labels["app"] != "orders" || labels["hisappid"] != "app-id-1" || labels["swr-builder/service"] != "7" {
		t.Fatalf("workload labels: %v", labels)
	}
	spec := store.Object(workload["spec"])
	if store.Int(spec["replicas"]) != 1 || store.JSON(spec["selector"]) != `{"matchLabels":{"app":"orders"}}` {
		t.Fatalf("spec: %s", store.JSON(spec["selector"]))
	}
	annotations := store.Object(store.Object(store.Object(spec["template"])["metadata"])["annotations"])
	if annotations["prometheus.io/path"] != "/actuator/prometheus" || annotations["prometheus.io/port"] != "9080" || annotations["prometheus.io/scrape"] != "true" {
		t.Fatalf("pod annotations: %v", annotations)
	}
	pod := podOf(workload)
	if store.Int(pod["terminationGracePeriodSeconds"]) != 180 || pod["automountServiceAccountToken"] != false || store.JSON(pod["imagePullSecrets"]) != `[{"name":"default-secret"}]` {
		t.Fatalf("pod: %s", store.JSON(pod))
	}
	c := store.Object(store.Array(pod["containers"])[0])
	if c["name"] != "orders" || c["imagePullPolicy"] != "Always" || c["stdin"] != true || c["tty"] != true {
		t.Fatalf("container: %s", store.JSON(c))
	}
	if got := store.JSON(c["resources"]); got != `{"limits":{"cpu":"2000m","memory":"4Gi"},"requests":{"cpu":"1000m","memory":"2Gi"}}` {
		t.Fatalf("resources: %s", got)
	}
	if got := store.JSON(c["envFrom"]); got != `[{"configMapRef":{"name":"orders-configmap"}},{"secretRef":{"name":"orders-secrets"}}]` {
		t.Fatalf("envFrom: %s", got)
	}
	for probe, want := range map[string]string{
		"startupProbe":   `{"failureThreshold":15,"httpGet":{"path":"/actuator/health","port":9080,"scheme":"HTTPS"},"periodSeconds":6,"successThreshold":1,"timeoutSeconds":5}`,
		"readinessProbe": `{"failureThreshold":3,"httpGet":{"path":"/actuator/health","port":9080,"scheme":"HTTPS"},"periodSeconds":15,"successThreshold":1,"timeoutSeconds":5}`,
		"livenessProbe":  `{"failureThreshold":3,"httpGet":{"path":"/actuator/health","port":9080,"scheme":"HTTPS"},"periodSeconds":30,"successThreshold":1,"timeoutSeconds":5}`,
	} {
		if got := store.JSON(c[probe]); got != want {
			t.Fatalf("%s: %s", probe, got)
		}
	}
	if got := store.JSON(c["lifecycle"]); got != `{"preStop":{"exec":{"command":["/bin/bash","-c","sleep 30"]}}}` {
		t.Fatalf("lifecycle: %s", got)
	}
	if got := store.JSON(c["securityContext"]); got != `{"allowPrivilegeEscalation":false,"runAsGroup":65532,"runAsNonRoot":true,"runAsUser":65532}` {
		t.Fatalf("securityContext: %s", got)
	}
}

// A unit saved before the standard layout renders exactly as before, whatever the new defaults are.
func TestEarlierUnitKeepsItsLayout(t *testing.T) {
	spec := Merge(Defaults.Spec, store.Row{"ingress": store.Row{"enabled": true}, "hpa": store.Row{"enabled": true}})
	profile := Merge(Defaults.Profile, store.Row{"ingress_entry": store.Row{"elb_id": "elb-id-1", "port": 443, "default_port": true, "certificate_ids": []any{"cert-id-1"}}})
	objects, err := Render(RenderInput{ServiceID: 7, Name: "orders", Namespace: "erp-test", Image: "registry.example/team/orders:1.0", TLS: false, AppID: "app-id-1", Spec: spec, Profile: profile})
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for _, o := range objects {
		keys = append(keys, store.String(o["kind"])+"/"+store.String(store.Object(o["metadata"])["name"]))
	}
	if strings.Join(keys, ",") != "ConfigMap/orders-configmap,Secret/orders-secrets,Service/orders-service,Deployment/orders-app,Ingress/orders-ingress,HorizontalPodAutoscaler/orders-app" {
		t.Fatalf("object names changed: %v", keys)
	}
	workload := renderedObject(t, objects, "Deployment", "orders-app")
	labels := store.Object(store.Object(workload["metadata"])["labels"])
	if labels["app"] != nil || labels["hisappid"] != nil || store.Object(store.Object(workload["spec"])["strategy"])["rollingUpdate"] != nil {
		t.Fatalf("earlier workload gained standard-layout fields: %s", store.JSON(workload["metadata"]))
	}
	c := store.Object(store.Array(podOf(workload)["containers"])[0])
	if c["stdin"] != nil || store.Int(store.Object(c["livenessProbe"])["periodSeconds"]) != 15 || store.Int(store.Object(c["startupProbe"])["failureThreshold"]) != 30 || store.Object(c["livenessProbe"])["successThreshold"] != nil {
		t.Fatalf("earlier probes changed: %s", store.JSON(c))
	}
	annotations := store.Object(store.Object(renderedObject(t, objects, "Ingress", "orders-ingress")["metadata"])["annotations"])
	if annotations["kubernetes.io/elb.port"] != "443" || annotations["kubernetes.io/elb.tls-certificate-ids"] != "cert-id-1" {
		t.Fatalf("earlier listener changed: %v", annotations)
	}
	if hpa := store.Object(renderedObject(t, objects, "HorizontalPodAutoscaler", "orders-app")["spec"]); hpa["behavior"] != nil || store.Int(hpa["minReplicas"]) != 1 {
		t.Fatalf("earlier HPA changed: %s", store.JSON(hpa))
	}
}

// A profile saved before standard-layout units existed holds the earlier defaults; a standard-layout unit replaces exactly those values.
func TestStandardUnitUpgradesOnlyUntouchedProfileValues(t *testing.T) {
	saved := store.Clone(Defaults.Profile)
	scheduling := store.Object(saved["scheduling"])
	scheduling["anti_affinity"] = false
	saved["image_pull_secret"] = "site-pull-secret"
	profile := ProfileFor(StandardSpec(store.Row{}), saved)
	naming := store.Object(profile["naming"])
	if naming["deployment"] != "{base}" || naming["hpa"] != "{base}-hpa" || profile["host"] != "{base}.{namespace}" {
		t.Fatalf("naming: %v %v", naming, profile["host"])
	}
	sched := store.Object(profile["scheduling"])
	if sched["anti_affinity"] != false || sched["anti_affinity_mode"] != "required" || sched["zone_spread_mode"] != "required" {
		t.Fatalf("scheduling: %v", sched)
	}
	if profile["image_pull_secret"] != "site-pull-secret" || store.Object(profile["log"])["mount_path"] != "/applog" || store.Object(profile["defaults"])["cpu_request"] != "1000m" {
		t.Fatalf("profile: %s", store.JSON(profile))
	}
	if same := ProfileFor(Defaults.Spec, saved); store.JSON(same) != store.JSON(saved) {
		t.Fatal("an earlier unit must use its profile unchanged")
	}
}

// A file may name its configuration object by role (production, properties, certs) or by the object's name.
func TestFileRolesAndNames(t *testing.T) {
	input := standardUnitInput(true)
	files := store.Array(input.Config["files"])
	renamed := map[string]string{"orders-certs-secret": "certs", "orders-properties": "properties", "orders-production-config": "production"}
	for _, raw := range files {
		f := store.Object(raw)
		f["name"] = renamed[store.String(f["name"])]
	}
	for _, raw := range store.Array(input.Spec["mounts"]) {
		m := store.Object(raw)
		m["config"] = renamed[store.String(m["config"])]
	}
	byRole, err := Render(input)
	if err != nil {
		t.Fatal(err)
	}
	byName, err := Render(standardUnitInput(true))
	if err != nil {
		t.Fatal(err)
	}
	if manifestText(t, byRole) != manifestText(t, byName) {
		t.Fatal("a role and its object name must render the same objects")
	}
}
