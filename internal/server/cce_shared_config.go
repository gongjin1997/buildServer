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
func (s *Server) sharedCCEFiles(ctx context.Context, env, ns int64) (sharedCCEConfig, error) {
	result := sharedCCEConfig{map[string]string{}, map[string]string{}}
	if env == 0 {
		return result, nil
	}
	rows, err := s.DB.Query(ctx, `SELECT k.key_name,CASE WHEN c.id IS NULL OR c.inherit_common THEN COALESCE(c.value_text,k.default_value) ELSE c.value_text END AS value_text
 FROM common_render_keys k LEFT JOIN environment_catalog c ON c.key_name=k.key_name AND c.category=k.category AND c.level=k.level AND c.environment_id=$1 AND c.project_id=0 AND c.app_id=0
 WHERE k.output_file='application-global.properties' AND (c.id IS NULL OR (c.deleted_at IS NULL AND c.enabled=TRUE AND c.ciphertext IS NULL)) ORDER BY k.key_name`, env)
	if err != nil {
		return result, err
	}
	for _, r := range rows {
		if r["value_text"] != nil {
			result.Global[store.String(r["key_name"])] = store.String(r["value_text"])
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
	for _, d := range delivery.DeriveXACConfig(inputs, nil, map[string]string{"SERVER_PORT": ""}) {
		if !d.Secret && !sensitiveCatalogKeys[d.Key] && strings.TrimSpace(d.Value) != "" {
			result.Infrastructure[d.Key] = d.Value
		}
	}
	return result, nil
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
