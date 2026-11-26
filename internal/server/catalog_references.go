package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/store"
)

type catalogReferences struct {
	keys, candidateKeys map[string]bool
	ids, templates      map[int64]bool
	artifacts           map[int64]bool
}

// Match explicit property and environment-variable references in historical text.
var catalogReference = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_.-]{0,127})(?:[:}])|\$\(([A-Za-z_][A-Za-z0-9_.-]{0,127})\)`)

func (refs catalogReferences) add(key string) {
	if refs.candidateKeys[key] {
		refs.keys[key] = true
	}
}

func (refs catalogReferences) addText(text string) {
	for _, m := range catalogReference.FindAllStringSubmatch(text, -1) {
		refs.add(m[1])
		refs.add(m[2])
		refs.add(strings.TrimPrefix(m[1], "secret."))
	}
}

func (refs catalogReferences) addJSON(value any) {
	switch value := value.(type) {
	case []any:
		for _, entry := range value {
			refs.addJSON(entry)
		}
	case map[string]any:
		// Catalog layers used negative config set IDs in effective configuration.
		if id := store.Int(value["config_set_id"]); id < 0 {
			refs.ids[-id] = true
		}
		if id := store.Int(value["field_id"]); id > 0 {
			refs.ids[id] = true
		}
		if id := store.Int(value["workload_template_version_id"]); id > 0 {
			refs.templates[id] = true
		}
		if id := store.Int(value["config_artifact_version_id"]); id > 0 {
			refs.artifacts[id] = true
		}
		refs.add(store.String(value["key"]))
		refs.add(store.String(value["field_key"]))
		for property, child := range value {
			switch property {
			case "required_params", "secret_refs", "ordinary_refs", "sensitive_refs":
				for _, key := range store.Strings(child) {
					refs.add(key)
				}
			case "env", "secret_env":
				for _, entry := range store.Array(child) {
					refs.add(store.String(store.Object(entry)["name"]))
				}
				for key := range store.Object(child) {
					refs.add(key)
				}
			case "parameters":
				for _, parameter := range store.Array(child) {
					refs.add(store.String(store.Object(parameter)["source"]))
				}
			case "data", "stringData", "binaryData":
				if value["kind"] == "ConfigMap" || value["kind"] == "Secret" {
					for key := range store.Object(child) {
						refs.add(key)
					}
				}
			case "ciphertext":
				continue
			}
			refs.addJSON(child)
		}
	case string:
		refs.addText(value)
	}
}

func (refs catalogReferences) read(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var data sql.NullString
		if err := rows.Scan(&kind, &data); err != nil {
			return err
		}
		if !data.Valid {
			continue
		}
		switch kind {
		case "key":
			refs.add(data.String)
		case "keys":
			for _, key := range store.Strings(data.String) {
				refs.add(key)
			}
		case "source-map":
			for key := range store.Object(data.String) {
				refs.add(key)
			}
		default:
			var value any
			dec := json.NewDecoder(strings.NewReader(data.String))
			dec.UseNumber()
			if dec.Decode(&value) == nil {
				refs.addJSON(value)
			}
		}
	}
	return rows.Err()
}

func (refs catalogReferences) readVersions(ctx context.Context, tx *sql.Tx, query string, versions map[int64]bool) error {
	for ids := range slices.Chunk(slices.Collect(maps.Keys(versions)), 100) {
		args := make([]any, len(ids))
		placeholders := make([]string, len(ids))
		for i, id := range ids {
			args[i] = id
			placeholders[i] = fmt.Sprintf("$%d", i+1)
		}
		if err := refs.read(ctx, tx, query+"("+strings.Join(placeholders, ",")+")", args...); err != nil {
			return err
		}
	}
	return nil
}

// Include scoped historical versions, even where the service or a configuration set has since been deleted.
func declaredCatalogKeys(ctx context.Context, tx *sql.Tx, eid int64, candidates map[string]bool) (catalogReferences, error) {
	refs := catalogReferences{keys: map[string]bool{}, candidateKeys: candidates, ids: map[int64]bool{}, templates: map[int64]bool{}, artifacts: map[int64]bool{}}
	err := refs.read(ctx, tx, `WITH target AS (SELECT id,preset_id,isolation_status,COALESCE(workload_template_version_id,`+currentBuiltinVersion+`) AS workload_template_version_id FROM environments WHERE id=$1),
		local_namespaces AS (SELECT n.id FROM namespaces n JOIN target e ON n.environment_id=e.id),
		local_services AS (SELECT s.id,s.project_id,s.config_artifact_version_id FROM services s JOIN local_namespaces n ON s.namespace_id=n.id),
		local_revisions AS (SELECT r.spec_json,r.secret_versions_json,r.workload_template_version_id FROM service_revisions r JOIN local_services s ON s.id=r.service_id),
		scopes AS (
			SELECT 'environment' AS scope_type,id AS scope_id FROM target
			UNION ALL SELECT 'namespace',id FROM local_namespaces
			UNION ALL SELECT 'service',id FROM local_services
			UNION SELECT 'project',project_id FROM project_namespaces p JOIN local_namespaces n ON n.id=p.namespace_id
			UNION SELECT 'project',project_id FROM local_services
			UNION ALL SELECT 'platform',0 FROM target WHERE isolation_status<>'ready'
		)
		SELECT CAST('json' AS text),t.spec FROM environment_app_templates t WHERE t.environment_id=$1
		UNION ALL SELECT 'json',p.profile FROM environment_profiles p JOIN local_namespaces n ON n.id=p.namespace_id
		UNION ALL SELECT 'keys',p.required_params FROM environment_profiles p JOIN local_namespaces n ON n.id=p.namespace_id
		UNION ALL SELECT 'json',p.profile_template FROM environment_presets p JOIN target e ON e.preset_id=p.id
		UNION ALL SELECT 'json',p.default_config_sets FROM environment_presets p JOIN target e ON e.preset_id=p.id
		UNION ALL SELECT 'json',v.snapshot FROM preset_versions v JOIN target e ON e.preset_id=v.preset_id
		UNION ALL SELECT 'json',r.entries FROM environment_requests r WHERE r.environment_id=$1
		UNION ALL SELECT 'json',i.payload FROM environment_inherited i WHERE i.environment_id=$1
		UNION ALL SELECT 'json',v.entries FROM config_set_versions v JOIN config_sets c ON c.id=v.config_set_id JOIN scopes x ON x.scope_type=c.scope_type AND x.scope_id=c.scope_id
		UNION ALL SELECT 'json',p.entries FROM parameter_sets p JOIN scopes x ON x.scope_type=p.scope_type AND x.scope_id=p.scope_id
		UNION ALL SELECT 'json',v.entries FROM parameter_versions v JOIN parameter_sets p ON p.id=v.set_id JOIN scopes x ON x.scope_type=p.scope_type AND x.scope_id=p.scope_id
		UNION ALL SELECT 'json',r.spec_json FROM local_revisions r
		UNION ALL SELECT 'source-map',r.secret_versions_json FROM local_revisions r
		UNION ALL SELECT 'key',se.key FROM service_secrets se JOIN local_services s ON s.id=se.service_id
		UNION ALL SELECT 'json',v.spec FROM service_takeovers v JOIN local_services s ON s.id=v.service_id
		UNION ALL SELECT 'json',v.definition FROM workload_template_versions v JOIN workload_templates t ON t.id=v.template_id
			WHERE t.environment_id=$1 OR v.id IN (SELECT workload_template_version_id FROM target UNION SELECT workload_template_version_id FROM local_revisions)
		UNION ALL SELECT 'json',t.draft FROM workload_templates t WHERE t.environment_id=$1
		UNION ALL SELECT 'json',m.objects FROM deployment_manifests m JOIN deployments d ON d.id=m.deployment_id
			WHERE m.service_id IN (SELECT id FROM local_services) OR d.namespace_id IN (SELECT id FROM local_namespaces)
		UNION ALL SELECT 'json',m.inputs FROM deployment_manifests m JOIN deployments d ON d.id=m.deployment_id
			WHERE m.service_id IN (SELECT id FROM local_services) OR d.namespace_id IN (SELECT id FROM local_namespaces)
		UNION ALL SELECT 'json',i.snapshot FROM config_release_items i JOIN config_releases r ON r.id=i.release_id WHERE r.environment_id=$1
		UNION ALL SELECT 'json',CAST(a.manifest AS text) FROM app_config_artifacts a
			WHERE a.id IN (SELECT config_artifact_version_id FROM local_services)`, eid)
	if err != nil {
		return refs, err
	}
	// Application templates can select a platform template before any service exists.
	if err = refs.readVersions(ctx, tx, `SELECT 'json',definition FROM workload_template_versions WHERE id IN `, refs.templates); err != nil {
		return refs, err
	}
	return refs, refs.readVersions(ctx, tx, `SELECT 'json',CAST(manifest AS text) FROM app_config_artifacts WHERE id IN `, refs.artifacts)
}
