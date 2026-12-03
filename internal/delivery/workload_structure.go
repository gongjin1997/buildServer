package delivery

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
	"swr.local/swr-builder/internal/store"
)

// Structure expands the native objects used for releases and leaves runtime inputs symbolic.
// Optional objects can be inspected individually before a deployment unit exists.
func (t *WorkloadTemplate) Structure() (map[string]string, error) {
	const name = "swr-template-unit"
	const namespace = "swr-template-namespace"
	const container = "swr-template-container"
	mounts := []any{}
	files := []any{}
	// The file groups of the standard k8s packages: <unit>-properties and <unit>-production-config (pkg/global/k8s),
	// <unit>-certs-secret (pkg/secret/k8s), and the platform's Secret for an artifact's private properties.
	for _, group := range []struct {
		name string
		kind string
		keys []string
	}{
		{"properties", "files", []string{"application-custom.properties"}},
		{"production", "files", []string{"application.properties", "application-global.properties", "log4j2-std.xml"}},
		{name + "-secret-properties", "secret_files", []string{"application-secret.properties"}},
		{"certs", "secret_files", []string{"__SWR_CERT_FILENAME__"}},
	} {
		entries := []any{}
		for _, key := range group.keys {
			entries = append(entries, store.Row{"key": key, "value": "__SWR_FILE__"})
			path := "/app/config/" + key
			if group.name == "certs" {
				path = "/__SWR_CERT_MOUNT__"
			}
			mounts = append(mounts, store.Row{"config": group.name, "file_key": key, "path": path})
		}
		files = append(files, store.Row{"name": group.name, "kind": group.kind, "entries": entries})
	}
	// The structure shows what a unit created now renders: the standard layout.
	input := RenderInput{Name: name, Namespace: namespace, Image: "__SWR_IMAGE__", PreStopAction: t.PreStopAction, Config: store.Row{
		"env": []any{store.Row{"key": "RUNTIME_KEY", "value": "__SWR_EFFECTIVE__"}}, "secret_env": []any{store.Row{"key": "SECRET_KEY"}}, "files": files,
	}, Spec: StandardSpec(store.Row{"mounts": mounts, "ingress": store.Row{"enabled": true}, "container": store.Row{"name": container}}), Profile: StandardProfile()}
	if t.PreStopAction == "exec" {
		input.Spec["workload"] = store.Row{"pre_stop_seconds": 1}
	}
	generated, err := Render(input)
	if err != nil {
		return nil, err
	}
	bases := workloadBases(generated)
	if t.PreStopAction == "exec" {
		for _, workload := range bases["workload"] {
			pod := store.Object(store.Object(store.Object(workload["spec"])["template"])["spec"])
			primary := store.Object(store.Array(pod["containers"])[0])
			exec := store.Object(store.Object(store.Object(primary["lifecycle"])["preStop"])["exec"])
			store.Array(exec["command"])[2] = "sleep __SWR_PRESTOP_SECONDS__"
		}
	}
	input.Spec["hpa"] = store.Row{"enabled": true}
	withHPA, err := Render(input)
	if err != nil {
		return nil, err
	}
	bases["hpa"] = workloadBases(withHPA)["hpa"]
	replace := strings.NewReplacer(name, "${unit.name}", namespace, "${unit.namespace}", container, "${container.name}", "__SWR_IMAGE__", "${image}", "__SWR_FILE__", "<文件内容>", "/__SWR_CERT_MOUNT__", "<证书挂载路径>", "__SWR_CERT_FILENAME__", "<证书文件名>", "__SWR_EFFECTIVE__", "<运行参数>", "__SWR_PRESTOP_SECONDS__", "<退出等待秒数>", store.Digest(input.Config), "<配置摘要>")
	variables := workloadVariables(input)
	for _, parameter := range t.Parameters {
		key := "params." + parameter.Name
		variables[key] = "${" + key + "}"
	}
	result := map[string]string{}
	for _, part := range t.Objects {
		batch := bases[part.Base]
		if part.Base == "custom" {
			batch = []store.Row{{}}
		}
		var documents []string
		for _, base := range batch {
			patch := store.Clone(part.fields)
			var secretKeys []string
			if base["kind"] == "Secret" || patch["kind"] == "Secret" {
				for _, section := range []string{"data", "stringData"} {
					for k := range store.Object(patch[section]) {
						secretKeys = append(secretKeys, k)
					}
					delete(patch, section)
				}
			}
			var refs []store.Row
			resolved, e := expandTemplate(map[string]any(patch), "", variables, nil, &refs)
			if e != nil {
				return nil, fmt.Errorf("对象 %s: %w", part.Key, e)
			}
			doc, e := t.mergeObject(base, resolved, map[string]string{}, true)
			if e != nil {
				return nil, fmt.Errorf("对象 %s: %w", part.Key, e)
			}
			if doc["kind"] == "Secret" {
				data := store.Object(doc["data"])
				for k := range store.Object(doc["x-swr-secret-entries"]) {
					data[k] = "<敏感引用>"
				}
				for k := range data {
					data[k] = "<敏感引用>"
				}
				for _, k := range secretKeys {
					data[k] = "<敏感引用>"
				}
				doc["data"] = data
			}
			delete(doc, "x-swr-secret-entries")
			meta := store.Object(doc["metadata"])
			if meta["namespace"] == nil {
				meta["namespace"] = namespace
			}
			labels := store.Object(meta["labels"])
			labels["swr-builder/service"] = "<部署单元 ID>"
			labels["app.kubernetes.io/managed-by"] = "swr-builder"
			meta["labels"] = labels
			doc["metadata"] = meta
			if IsWorkload(doc["kind"]) {
				template := store.Object(store.Object(doc["spec"])["template"])
				store.Object(store.Object(template["metadata"])["labels"])["swr-builder/service"] = "<部署单元 ID>"
			}
			body, e := yaml.Marshal(doc)
			if e != nil {
				return nil, fmt.Errorf("对象 %s: %w", part.Key, e)
			}
			documents = append(documents, replace.Replace(string(body)))
		}
		result[part.Key] = strings.Join(documents, "---\n")
	}
	return result, nil
}
