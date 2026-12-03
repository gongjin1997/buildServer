package server

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const sharedCCEPackageName = "production-deploy-config"

type sharedCCEConfig struct {
	Global         map[string]string
	Infrastructure map[string]string
}

func (c sharedCCEConfig) value(key string) (string, bool) {
	if v, ok := c.Global[key]; ok {
		return v, true
	}
	v, ok := c.Infrastructure[key]
	return v, ok
}

func (c sharedCCEConfig) entries() []any {
	files := map[string]string{"application.properties": "spring.profiles.include=iac,global,custom,secret\n",
		"application-iac.properties": configartifact.Text(c.Infrastructure), "application-global.properties": configartifact.Text(c.Global)}
	out := []any{}
	for _, k := range slices.Sorted(maps.Keys(files)) {
		out = append(out, store.Row{"key": k, "value": files[k], "mount_path": "/app/config/" + k})
	}
	return out
}

// Scope the shared package strictly to the environment and namespace. DU bindings,
// sensitive attributes and per-unit values are projected into separate objects.
// A unit created with the standard layout does not mount this package; it reads these values as a source for the
// references of its own application-global.properties (projectStandardArtifact).
func (s *Server) sharedCCEFiles(ctx context.Context, env, ns int64) (sharedCCEConfig, error) {
	result := sharedCCEConfig{map[string]string{}, map[string]string{}}
	if env == 0 {
		return result, nil
	}
	rows, err := s.DB.Query(ctx, `SELECT c.key_name,c.definition,k.output_file,
 CASE WHEN c.inherit_common THEN COALESCE(c.value_text,k.default_value) ELSE c.value_text END AS value_text
 FROM environment_catalog c LEFT JOIN common_render_keys k ON k.key_name=c.key_name AND k.category=c.category AND k.level=c.level
 WHERE c.environment_id=$1 AND c.project_id=0 AND c.app_id=0 AND c.category='runtime' AND c.level IN ('global','default')
 AND c.deleted_at IS NULL AND c.enabled=TRUE AND c.ciphertext IS NULL
 AND (c.value_text IS NOT NULL OR (c.inherit_common AND k.default_value IS NOT NULL)) ORDER BY c.locked,c.id`, env)
	if err != nil {
		return result, err
	}
	for _, r := range rows {
		d := store.Object(r["definition"])
		if store.Bool(d["secret"]) || store.String(d["kind"]) == "secret_env" {
			continue
		}
		output := store.String(r["output_file"])
		if output == "" {
			output = store.String(d["output_file"])
		}
		key, val := store.String(r["key_name"]), store.String(r["value_text"])
		switch output {
		case "application-iac.properties":
			result.Infrastructure[key] = val
		case "application-global.properties":
			result.Global[key] = val
		}
	}
	rows, err = s.DB.Query(ctx, `SELECT r.id,r.type,r.name,v.attributes FROM environment_selections x
 JOIN resources r ON r.id=x.target_id AND r.type=x.target_type AND r.deleted_at IS NULL JOIN resource_versions v ON v.id=r.current_version_id
 WHERE x.environment_id=$1 AND (r.scope_type='platform' OR (r.scope_type='environment' AND r.scope_id=$1) OR (r.scope_type='namespace' AND r.scope_id=$2))
 ORDER BY x.requirement,r.id`, env, ns)
	if err != nil {
		return result, err
	}
	inputs := []delivery.BoundResourceInput{}
	for i, r := range rows {
		kind := store.String(r["type"])
		attrs, defs := store.Object(r["attributes"]), store.Object(delivery.ResourceTypes[kind]["attributes"])
		public := store.Row{}
		for key, v := range attrs {
			d := store.Object(defs[key])
			if len(d) > 0 && !store.Bool(d["secret"]) && d["type"] != "map" {
				public[key] = store.Row{"value": v}
			}
		}
		inputs = append(inputs, delivery.BoundResourceInput{ID: store.Int(r["id"]), Type: kind, Name: store.String(r["name"]), Order: i, Attrs: public})
	}
	// SERVER_PORT comes from the DU TLS switch, independently of environment infrastructure.
	for _, d := range delivery.DeriveResourceConfig(inputs, nil, map[string]string{"SERVER_PORT": ""}) {
		if !d.Secret && !sensitiveCatalogKeys[d.Key] && strings.TrimSpace(d.Value) != "" {
			result.Infrastructure[d.Key] = d.Value
		}
	}
	return result, nil
}

func sharedFileEntry(r store.Row) bool {
	file := store.String(r["output_file"])
	return file == "application-global.properties" || file == "application-iac.properties"
}

const cceLogOption = "-Dlog4j.configurationFile=/app/config/log4j2-std.xml"

var cceLogToken = regexp.MustCompile(`(^|[[:space:]])-Dlog4j\.configurationFile=/app/config/log4j2-std\.xml([[:space:]]|$)`)

func cceJavaOptions(options string, mount bool) string {
	// Remove only the managed option, retaining quoting and spaces inside other JVM arguments.
	for cceLogToken.MatchString(options) {
		options = cceLogToken.ReplaceAllString(options, "$1$2")
	}
	if mount {
		options = cceLogOption + " " + strings.TrimSpace(options)
	}
	return strings.TrimSpace(options)
}

func (s *Server) addCCEPackage(ctx context.Context, svc, ns, config store.Row) error {
	shared, err := s.sharedCCEFiles(ctx, store.Int(ns["environment_id"]), store.Int(ns["id"]))
	if err != nil {
		return err
	}
	files := store.Array(config["files"])
	for _, raw := range files {
		if store.Object(raw)["name"] == sharedCCEPackageName {
			return conflict("环境共享配置包名称已被配置文件占用")
		}
	}
	files = append(files, store.Row{"name": sharedCCEPackageName, "kind": "files", "entries": shared.entries(), "origin": store.Row{"scope_type": "environment", "scope_id": ns["environment_id"]}})
	rows := []any{}
	mount := false
	logXML := defaultArtifactLog
	var java store.Row
	for _, raw := range store.Array(config["env"]) {
		r := store.Object(raw)
		if sharedFileEntry(r) {
			// A differing unit value still takes precedence via its runtime variable.
			if v, ok := shared.value(store.String(r["key"])); ok && v == store.String(r["value"]) {
				continue
			}
		}
		switch r["key"] {
		case "image.log4j2.mount.enabled":
			mount = store.String(r["value"]) == "true"
		case "log4j2-std.xml":
			if r["value"] != nil {
				logXML = store.String(r["value"])
			}
		default:
			if r["key"] == "JAVA_OPTS" {
				java = r
			}
			rows = append(rows, raw)
		}
	}
	privateJava := false
	for _, raw := range store.Array(config["secret_env"]) {
		if store.Object(raw)["key"] == "JAVA_OPTS" {
			privateJava = true
		}
	}
	if java != nil {
		java["value"] = cceJavaOptions(store.String(java["value"]), mount)
	} else if mount && !privateJava {
		rows = append(rows, store.Row{"key": "JAVA_OPTS", "value": cceLogOption})
	}
	if mount {
		files = append(files, store.Row{"name": store.String(svc["name"]) + "-logging", "kind": "files", "entries": []any{store.Row{"key": "log4j2-std.xml", "value": logXML, "mount_path": "/app/config/log4j2-std.xml"}}})
	}
	config["env"], config["files"] = rows, files
	return nil
}
