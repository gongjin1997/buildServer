package server

import (
	"fmt"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/store"
)

func artifactJavaRefsEnabled(definition any) bool {
	return store.Bool(store.Object(definition)["java_opts_refs"])
}

// Keep the JVM expression for the image entrypoint and publish its available runtime inputs.
func artifactJavaRuntimeKeys(values, bindings store.Row, sensitive func(string) bool) (map[string]bool, error) {
	keys := map[string]bool{}
	options := store.Object(values["JAVA_OPTS"])
	if store.Bool(options["secret"]) {
		return keys, nil
	}
	if sensitive("JAVA_OPTS") && options["value"] != nil {
		return nil, fmt.Errorf("JVM 参数 JAVA_OPTS 需要作为敏感配置提供")
	}
	visiting := map[string]bool{"JAVA_OPTS": true}
	var visit func(string, int) error
	visit = func(text string, depth int) error {
		if depth > 48 {
			return fmt.Errorf("JAVA_OPTS 引用嵌套过深")
		}
		_, err := configartifact.Walk(text, func(ref configartifact.Reference) (string, bool, error) {
			key := ref.Key
			if visiting[key] {
				return "", false, fmt.Errorf("JAVA_OPTS 引用循环涉及 %s", key)
			}
			if keys[key] {
				return "", false, nil
			}
			value := store.Object(values[key])
			if len(value) == 0 {
				var err error
				value, err = artifactBindingValue(bindings, key)
				if err != nil {
					return "", false, err
				}
			}
			if sensitive(key) || store.Bool(value["secret"]) {
				return "", false, fmt.Errorf("JAVA_OPTS 引用了敏感配置 %s，请通过敏感配置 JAVA_OPTS 提供", key)
			}
			if value["value"] == nil {
				if ref.HasDefault {
					return "", false, visit(ref.Default, depth+1)
				}
				return "", false, nil
			}
			visiting[key] = true
			if err := visit(store.String(value["value"]), depth+1); err != nil {
				return "", false, err
			}
			delete(visiting, key)
			keys[key] = true
			values[key] = value
			return "", false, nil
		})
		return err
	}
	if err := visit(store.String(options["value"]), 0); err != nil {
		return nil, err
	}
	return keys, nil
}
