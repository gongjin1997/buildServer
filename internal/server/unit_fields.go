package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// A draft has the same application, target and resource identities as a saved unit.
type unitTarget struct {
	Environment, App, Service int64
	Name                      string
	Bound                     bool
	Pins                      []store.Row // nil requests persisted relationships
	Profile                   store.Row
	Native                    bool
	ArtifactRefs              map[string]bool
}
type unitTargetKey struct{}

func (s *Server) fieldTarget(ctx context.Context, env, sid int64) (unitTarget, error) {
	if t, ok := ctx.Value(unitTargetKey{}).(unitTarget); ok && t.Environment == env && t.Service == sid {
		return t, nil
	}
	t := unitTarget{Environment: env, Service: sid}
	if sid == 0 || env == 0 {
		return t, nil
	}
	r, e := s.DB.One(ctx, `SELECT s.name,s.app_id,s.environment_bound,s.namespace_id,v.spec_json,ac.manifest AS artifact_manifest,w.definition AS workload_definition
 FROM services s LEFT JOIN app_config_artifacts ac ON ac.id=s.config_artifact_version_id LEFT JOIN service_revisions v ON v.id=s.current_revision_id
 LEFT JOIN workload_template_versions w ON ac.id IS NOT NULL AND w.id=v.workload_template_version_id JOIN namespaces n ON n.id=s.namespace_id
 WHERE s.id=$1 AND s.deleted_at IS NULL AND n.environment_id=$2`, sid, env)
	if e != nil {
		return t, e
	}
	t.App = store.Int(r["app_id"])
	if m := store.Object(r["artifact_manifest"]); len(m) > 0 {
		t.ArtifactRefs = map[string]bool{}
		for _, k := range append(store.Strings(m["ordinary_refs"]), store.Strings(m["sensitive_refs"])...) {
			t.ArtifactRefs[k] = true
		}
		if artifactJavaRefsEnabled(r["workload_definition"]) {
			t.ArtifactRefs["JAVA_OPTS"] = true
			t.ArtifactRefs["image.additional.java.opts"] = true
		}
	}
	t.Bound = store.Bool(r["environment_bound"])
	t.Native = store.Bool(store.Object(r["spec_json"])["native_origin"])
	t.Name = store.String(r["name"])
	if t.Bound {
		p, e := s.profileForUnit(ctx, store.Int(r["namespace_id"]))
		if e != nil {
			return t, e
		}
		t.Profile, e = s.targetProfile(ctx, store.Object(p["profile"]), env, t.App)
		if e != nil {
			return t, e
		}
	}
	return t, nil
}
func (s *Server) profileForUnit(ctx context.Context, nid int64) (store.Row, error) {
	p, e := s.DB.One(ctx, "SELECT * FROM environment_profiles WHERE namespace_id=$1", nid)
	if !errors.Is(e, sql.ErrNoRows) {
		return p, e
	}
	profile, e := s.initialProfile(ctx, nid)
	return store.Row{"profile": profile, "version": 0}, e
}
func requiredKeys(profile store.Row, app int64, kind string) map[string]bool {
	result := map[string]bool{}
	for _, source := range []store.Row{profile, store.Object(store.Object(profile["applications"])[fmt.Sprint(app)])} {
		for _, key := range store.Strings(source[kind]) {
			result[key] = true
		}
	}
	return result
}
func fieldKind(d store.Row) string {
	if k := store.String(d["kind"]); k != "" {
		return k
	}
	if store.Bool(d["secret"]) {
		return "secret_env"
	}
	return "env"
}

const fieldQuery = `SELECT c.*,k.key_name AS common_key,k.version AS common_version,k.value_type AS common_type,k.output_file,k.target_path,k.label AS common_label,
 CASE WHEN c.inherit_common AND c.value_text IS NULL AND k.key_name IS NOT NULL THEN TRUE ELSE FALSE END AS uses_common,
 CASE WHEN c.inherit_common THEN COALESCE(c.value_text,k.default_value) ELSE c.value_text END AS value_text,u.service_id AS override_id,u.value_text AS unit_value,u.ciphertext AS unit_cipher,u.enabled AS unit_enabled,u.referenced
 FROM environment_catalog c LEFT JOIN common_render_keys k ON k.key_name=c.key_name AND k.category=c.category AND k.level=c.level AND c.app_id=0 AND c.project_id=0
 LEFT JOIN unit_config_values u ON u.field_id=c.id AND u.service_id=$3
 WHERE c.environment_id=$1 AND c.deleted_at IS NULL AND (c.app_id=0 OR (c.app_id=$2 AND $2>0)) AND (c.project_id=0 OR ($2>0 AND c.project_id=(SELECT a.project_id FROM apps a WHERE a.id=$2)))`

func projectField(r store.Row, t unitTarget) store.Row {
	if t.Bound && !t.Native && r["category"] == "structure" && !store.Bool(r["enabled"]) && (store.Int(r["version"]) == 1 || store.Bool(r["uses_common"])) && r["value_text"] != nil && !store.Bool(r["usage_scoped"]) {
		r["enabled"] = true
		f := delivery.StructuralFields[store.String(r["key_name"])]
		p := store.Object(t.Profile["defaults"])
		if store.Int(r["common_version"]) <= 1 && strings.HasPrefix(f.Path, "resources.") && p[strings.TrimPrefix(f.Path, "resources.")] != nil {
			r["value_text"] = store.String(p[strings.TrimPrefix(f.Path, "resources.")])
		}
		if f.Path == "replicas" && p["replicas"] != nil {
			r["value_text"] = store.String(p["replicas"])
		}
	}
	d := store.Object(r["definition"])
	secret := store.Bool(d["secret"])
	own := r["override_id"] != nil
	locked := store.Bool(r["locked"]) && store.Bool(r["enabled"])
	used := t.ArtifactRefs[store.String(r["key_name"])] || store.Bool(r["referenced"]) || requiredKeys(t.Profile, t.App, "required_params")[store.String(r["key_name"])] || requiredKeys(t.Profile, t.App, "secret_refs")[store.String(r["key_name"])]
	source := "环境基础值"
	if store.Bool(r["uses_common"]) {
		source = "公共默认"
		if t.Bound && !t.Native && r["category"] == "deployment" && store.Int(r["common_version"]) > 1 && r["value_text"] != nil {
			r["enabled"] = true
		}
	}
	if store.Int(r["project_id"]) > 0 && store.Int(r["app_id"]) == 0 {
		source = "项目组预置"
	}
	if store.Int(r["app_id"]) > 0 {
		source = "应用预置"
		if secret && store.Int(r["app_id"]) == t.App {
			used = true
		}
	}
	if locked {
		source = "环境锁定"
	}
	if own && !locked {
		if r["unit_value"] != nil || r["unit_cipher"] != nil || !store.Bool(r["unit_enabled"]) {
			r["value_text"] = r["unit_value"]
			r["ciphertext"] = r["unit_cipher"]
			r["enabled"] = r["unit_enabled"]
			source = "部署单元"
		}
	}
	if r["level"] == "application" && store.Int(r["app_id"]) == 0 && !own {
		r["enabled"] = false
	}
	if secret && (t.Service != 0 || t.Bound) {
		if (t.Bound || store.Bool(r["usage_scoped"])) && !used {
			r["enabled"] = false
		}
	}
	r["has_value"] = r["value_text"] != nil || r["ciphertext"] != nil
	r["source"] = source
	r["overridden"] = own
	r["referenced"] = used
	r["locked"] = locked
	return r
}
func (s *Server) resolvedFields(ctx context.Context, env, sid int64, category string) ([]store.Row, error) {
	if env == 0 {
		return nil, nil
	}
	t, e := s.fieldTarget(ctx, env, sid)
	if e != nil {
		return nil, e
	}
	rows, e := s.DB.Query(ctx, fieldQuery+" AND c.category=$4 AND (c.enabled=TRUE OR u.service_id IS NOT NULL OR ($5=TRUE AND (c.category='structure' AND (c.version=1 AND c.value_text IS NOT NULL OR c.inherit_common AND k.default_value IS NOT NULL) OR c.category='deployment' AND c.inherit_common AND k.version>1 AND k.default_value IS NOT NULL))) ORDER BY c.project_id,c.app_id,c.id", env, t.App, sid, category, t.Bound)
	if e != nil {
		return nil, e
	}
	out := []store.Row{}
	locks := map[string]bool{}
	for _, r := range rows {
		if owner := store.Int(store.Object(r["definition"])["owner_unit"]); owner > 0 && owner != sid {
			continue
		}
		r = projectField(r, t)
		if !store.Bool(r["enabled"]) || store.Object(r["definition"])["support"] == "inventory" {
			continue
		}
		key := store.String(r["key_name"])
		if locks[key] {
			continue
		}
		if store.Bool(r["locked"]) {
			locks[key] = true
			r["level"] = "global"
		} else if r["source"] == "部署单元" || store.Int(r["app_id"]) > 0 {
			r["level"] = "service"
		} else if store.Bool(r["usage_scoped"]) || t.Bound {
			r["level"] = "default"
		}
		out = append(out, r)
	}
	return out, nil
}
func fieldLayer(r store.Row, scope int64, t unitTarget) store.Row {
	d := store.Object(r["definition"])
	kind := fieldKind(d)
	entry := store.Row{"key": r["key_name"], "value": r["value_text"]}
	if store.Bool(d["secret"]) {
		delete(entry, "value")
		entry["ciphertext"] = r["ciphertext"]
	}
	typ := "environment"
	if r["source"] == "部署单元" {
		typ = "service"
		scope = t.Service
	} else if store.Int(r["app_id"]) != 0 {
		typ = "application"
		scope = t.App
	} else if store.Int(r["project_id"]) != 0 {
		typ = "project_override"
		scope = store.Int(r["project_id"])
	}
	layer := store.Row{"id": -store.Int(r["id"]), "catalog_id": store.Int(r["id"]), "source_priority": 100, "scope_id": scope, "scope_type": typ, "level": r["level"], "kind": kind, "entries": []any{entry}, "version": r["version"]}
	if kind == "file" || kind == "secret_file" {
		layer["kind"] = "files"
		if kind == "secret_file" {
			layer["kind"] = "secret_files"
		}
		layer["name"] = unitObjectName(t.Name, "f", store.Int(r["id"]))
		entry["key"] = d["filename"]
		entry["mount_path"] = d["mount_path"]
		entry["field_key"] = r["key_name"]
	}
	return layer
}
func unitObjectName(name, kind string, id int64) string {
	suffix := fmt.Sprintf("-%s-%d", kind, id)
	if name == "" {
		name = "unit"
	}
	if len(name) > 63-len(suffix) {
		name = strings.TrimRight(name[:63-len(suffix)], "-.")
	}
	return name + suffix
}
func validMount(p string) bool {
	return len(p) > 1 && len(p) <= 512 && strings.HasPrefix(p, "/") && path.Clean(p) == p && !strings.ContainsAny(p, "\\\x00")
}
func fileMounts(spec, config store.Row) (store.Row, error) {
	spec = store.Clone(spec)
	mounts := store.Array(spec["mounts"])
	used := map[string]bool{}
	for _, raw := range mounts {
		m := store.Object(raw)
		for _, item := range store.Strings(m["items"]) {
			used[path.Join(store.String(m["path"]), item)] = true
		}
		used[store.String(m["path"])] = true
	}
	for _, raw := range store.Array(config["files"]) {
		f := store.Object(raw)
		for _, v := range store.Array(f["entries"]) {
			entry := store.Object(v)
			p := store.String(entry["mount_path"])
			if p == "" {
				continue
			}
			if !validMount(p) || used[p] {
				return nil, invalid("文件挂载路径冲突或无效: " + p)
			}
			used[p] = true
			mounts = append(mounts, store.Row{"config": f["name"], "path": p, "file_key": entry["key"]})
		}
	}
	spec["mounts"] = mounts
	return spec, nil
}
func (s *Server) certificateLayers(ctx context.Context, t unitTarget) ([]store.Row, error) {
	rows, e := s.effectiveCerts(ctx, t)
	if e != nil {
		return nil, e
	}
	out := []store.Row{}
	for _, r := range rows {
		entry := store.Row{"key": r["filename"], "certificate_id": r["certificate_id"], "certificate_version_id": r["version_id"], "mount_path": r["mount_path"], "field_key": r["name"]}
		out = append(out, store.Row{"id": r["certificate_id"], "name": unitObjectName(t.Name, "cert", store.Int(r["certificate_id"])), "kind": "secret_files", "level": "service", "scope_type": "service", "scope_id": t.Service, "version": r["version"], "entries": []any{entry}})
	}
	return out, nil
}
func (s *Server) unitCertificateRows(ctx context.Context, sid int64) ([]store.Row, error) {
	return s.DB.Query(ctx, `SELECT u.certificate_id,u.version_id,u.mount_path,c.name,v.number AS version,v.filename
 FROM unit_certificates u JOIN certificates c ON c.id=u.certificate_id JOIN certificate_versions v ON v.id=u.version_id WHERE u.service_id=$1 ORDER BY c.id`, sid)
}

func (s *Server) unitMissing(ctx context.Context, svc, ns, profile, config store.Row) ([]string, error) {
	result := []string{}
	if !store.Bool(svc["environment_bound"]) {
		return result, nil
	}
	env, e := s.get(ctx, "environments", store.Int(ns["environment_id"]))
	if e != nil {
		return nil, e
	}
	pins, e := s.serviceBindingPins(ctx, store.Int(svc["id"]))
	if e != nil {
		return nil, e
	}
	available := map[string]bool{"cluster": true, "namespace": true, "image_secret": store.String(profile["image_pull_secret"]) != ""}
	for _, p := range pins {
		k := store.String(p["type"])
		available[k] = true
		available[k+"/"+store.String(p["name"])] = true
		available[k+"/"+store.String(p["alias"])] = true
	}
	app := store.Int(svc["app_id"])
	req := append(store.Array(env["required_resources"]), store.Array(profile["required_resources"])...)
	appReq, e := templateRequirements(store.Object(store.Object(profile["applications"])[fmt.Sprint(app)])["required_resources"])
	if e != nil {
		return nil, e
	}
	req = append(req, appReq...)
	for _, raw := range req {
		decl := store.Object(raw)
		typ := store.String(decl["type"])
		if val, ok := raw.(string); ok {
			typ = val
		}
		if decl["required"] != nil && !store.Bool(decl["required"]) {
			continue
		}
		if typ == "" {
			typ = store.String(decl["name"])
		}
		if v := architectureTypes[typ]; v != "" {
			typ = v
		}
		if typ == "image_secret" {
			r, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_preparations WHERE environment_id=$1 AND namespace_id=$2 AND status='success' AND secret_mode IN ('reference','manage') AND secret_name=$3", ns["environment_id"], ns["id"], store.String(profile["image_pull_secret"]))
			if err != nil {
				return nil, err
			}
			available["image_secret"] = store.Int(r["n"]) > 0
			available["image_secret/"+store.String(profile["image_pull_secret"])] = available["image_secret"]
		}
		if typ == "registry" {
			typ = "swr"
		}
		for _, r := range requirements([]any{raw}, "") {
			if r.Type == typ && r.Required && !available[r.Key] {
				result = append(result, "资源 · "+r.Key)
			}
		}
	}
	keys := map[string]bool{}
	for _, kind := range []string{"env", "secret_env", "files"} {
		for _, v := range store.Array(config[kind]) {
			r := store.Object(v)
			key := store.String(r["key"])
			if kind == "files" {
				key = store.String(r["name"])
				for _, raw := range store.Array(r["entries"]) {
					if x := store.String(store.Object(raw)["field_key"]); x != "" {
						keys[x] = true
					}
				}
			}
			if !store.Bool(r["placeholder"]) {
				keys[key] = true
			}
		}
	}
	needed := requiredKeys(profile, app, "required_params")
	for k := range requiredKeys(profile, app, "secret_refs") {
		needed[k] = true
	}
	rows, e := s.DB.Query(ctx, "SELECT c.key_name FROM unit_config_values u JOIN environment_catalog c ON c.id=u.field_id WHERE u.service_id=$1 AND c.deleted_at IS NULL AND u.referenced=TRUE AND u.enabled=TRUE AND u.ciphertext IS NULL AND (c.ciphertext IS NULL OR c.enabled=FALSE)", svc["id"])
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		needed[store.String(r["key_name"])] = true
	}
	for k := range needed {
		if !keys[k] {
			result = append(result, "配置 · "+k)
		}
	}
	sort.Strings(result)
	return slices.Compact(result), nil
}
