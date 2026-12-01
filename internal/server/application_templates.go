package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
	"unicode/utf8"
)

func (s *Server) templateSpec(ctx context.Context, env, app int64) (store.Row, error) {
	r, e := s.DB.Query(ctx, "SELECT spec,version FROM environment_app_templates WHERE environment_id=$1 AND app_id=$2", env, app)
	if e != nil {
		return nil, e
	}
	if len(r) > 0 {
		out := store.Object(r[0]["spec"])
		out["version"] = r[0]["version"]
		return out, nil
	}
	return store.Row{"version": 0}, nil
}
func (s *Server) targetProfile(ctx context.Context, profile store.Row, env, app int64) (store.Row, error) {
	if env <= 0 || app <= 0 {
		return profile, nil
	}
	local, e := s.templateSpec(ctx, env, app)
	if e != nil {
		return nil, e
	}
	if len(local) == 1 {
		return profile, nil
	}
	merged := store.Clone(profile)
	apps := store.Object(merged["applications"])
	apps[fmt.Sprint(app)] = local
	merged["applications"] = apps
	return merged, nil
}
func templateRequirements(raw any) ([]any, error) {
	out := []any{}
	if len(store.Array(raw)) > 100 {
		return nil, invalid("资源要求最多 100 项")
	}
	for _, v := range store.Array(raw) {
		if _, ok := v.(string); !ok {
			out = append(out, v)
			continue
		}
		entry := strings.TrimSpace(store.String(v))
		typ, name, _ := strings.Cut(entry, "/")
		lookup := typ
		if k := architectureTypes[typ]; k != "" {
			lookup = k
		}
		if delivery.ResourceTypes[lookup] == nil && lookup != "cluster" && lookup != "namespace" && lookup != "image_secret" && lookup != "registry" {
			return nil, invalid("不支持的资源类型: " + typ)
		}
		if !validRequirementName(lookup, name) {
			return nil, invalid("资源用途名称无效")
		}
		out = append(out, store.Row{"type": typ, "name": name, "required": true})
	}
	return out, nil
}
func (s *Server) templatePins(ctx context.Context, env, app int64) ([]store.Row, error) {
	return s.DB.Query(ctx, `SELECT u.certificate_id,u.version_id,u.mount_path,c.name,v.number AS version,v.filename FROM app_template_certificates u JOIN certificates c ON c.id=u.certificate_id JOIN certificate_versions v ON v.id=u.version_id WHERE u.environment_id=$1 AND u.app_id=$2 ORDER BY c.id`, env, app)
}
func (s *Server) applicationTemplate(q *Request) (any, error) {
	env, e := s.workspaceEnv(q)
	if e != nil {
		return nil, e
	}
	aid := routeID(q, "app")
	app, e := s.get(q.Context(), "apps", aid)
	if e != nil {
		return nil, e
	}
	if !q.User.In("project", store.Int(app["project_id"]), "app.view") {
		return nil, missing()
	}
	ctx := q.Context()
	if q.R.Method == http.MethodPut {
		if !q.User.Can("environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		spec := store.Row{}
		for _, key := range []string{"required_params", "secret_refs", "required_resources"} {
			v, ok := m[key].([]any)
			if !ok || len(v) > 100 {
				return nil, invalid("模板声明需为不超过 100 项的列表")
			}
			names := []string{}
			seen := map[string]bool{}
			for _, elem := range v {
				name, ok := elem.(string)
				name = strings.TrimSpace(name)
				if !ok || name == "" || (key == "required_resources" && utf8.RuneCountInString(name) > 300) || (key != "required_resources" && !requestKey.MatchString(name)) {
					return nil, invalid("模板配置键无效")
				}
				if !seen[name] {
					names = append(names, name)
					seen[name] = true
				}
			}
			spec[key] = names
		}
		if _, e = templateRequirements(spec["required_resources"]); e != nil {
			return nil, e
		}
		kind := store.String(m["workload_kind"])
		if kind != "Deployment" && kind != "DaemonSet" {
			return nil, invalid("模板工作负载类型无效")
		}
		spec["workload_kind"] = kind
		certs, ok := m["certificate_refs"].([]any)
		if !ok || len(certs) > 40 {
			return nil, invalid("证书引用列表无效")
		}
		if len(certs) > 0 && !q.User.Any("certificate.view") {
			return nil, forbidden()
		}
		e = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
				return err
			}
			if _, err := store.One(ctx, tx, "SELECT id FROM apps WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", aid); err != nil {
				return err
			}
			current, err := s.templateSpec(store.ReadTransaction(ctx, tx), q.ID(), aid)
			if err != nil {
				return err
			}
			version := store.Int(current["version"])
			if observations := current["snapshot_observations"]; observations != nil {
				// 观察来源由快照铺底维护，普通模板编辑保留，不接受请求伪造。
				spec["snapshot_observations"] = observations
			}
			if raw, ok := m["config_artifact_version_id"]; ok {
				id := store.Int(raw)
				if err := checkArtifactID(ctx, tx, aid, id); err != nil {
					return err
				}
				if id > 0 {
					spec["config_artifact_version_id"] = id
				}
			} else if current["config_artifact_version_id"] != nil {
				spec["config_artifact_version_id"] = current["config_artifact_version_id"]
			}
			if value, ok := m["workload_template_version_id"]; ok {
				if edition := store.Int(value); edition > 0 {
					if _, err := selectableWorkloadVersion(ctx, tx, q.ID(), edition); err != nil {
						return err
					}
					spec["workload_template_version_id"] = edition
				}
			} else if current["workload_template_version_id"] != nil {
				spec["workload_template_version_id"] = current["workload_template_version_id"]
			}
			if m["base_version"] == nil || version != store.Int(m["base_version"]) {
				return conflict("应用部署模板已更新")
			}
			if version == 0 {
				_, err = tx.ExecContext(ctx, "INSERT INTO environment_app_templates(environment_id,app_id,version,spec) VALUES($1,$2,1,$3)", q.ID(), aid, store.JSON(spec))
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE environment_app_templates SET version=version+1,spec=$1 WHERE environment_id=$2 AND app_id=$3", store.JSON(spec), q.ID(), aid)
			}
			if err != nil {
				return err
			}
			return s.saveTemplateCertificates(q, tx, aid, certs)
		})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.application.template", aid)
	}
	spec, e := s.applicationWorkloadDefaults(ctx, q.ID(), aid, env)
	if e != nil {
		return nil, e
	}
	if spec["workload_kind"] == nil {
		spec["workload_kind"] = "Deployment"
	}
	for _, k := range []string{"required_params", "secret_refs", "required_resources"} {
		spec[k] = store.Strings(spec[k])
	}
	spec["certificate_refs"], e = s.templatePins(ctx, q.ID(), aid)
	if e == nil && store.Int(spec["workload_template_version_id"]) > 0 {
		v, err := s.workloadVersion(ctx, q.ID(), store.Int(spec["workload_template_version_id"]))
		if err != nil {
			return nil, err
		}
		spec["workload_template_name"] = v["name"]
		spec["workload_template_id"] = v["template_id"]
		spec["workload_template_version"] = v["number"]
	}
	if e != nil {
		return nil, e
	}
	version := store.Int(spec["workload_template_version_id"])
	if version == 0 {
		version = store.Int(env["workload_template_version_id"])
	}
	edition, err := s.workloadVersion(ctx, q.ID(), version)
	if err != nil {
		return nil, err
	}
	delete(edition, "definition")
	spec["effective_workload_template"] = edition
	return spec, e
}
func (s *Server) applicationWorkloadDefaults(ctx context.Context, env, app int64, environment store.Row) (store.Row, error) {
	spec, err := s.templateSpec(ctx, env, app)
	if err != nil || len(spec) > 1 || store.Int(environment["preset_id"]) == 0 {
		return spec, err
	}
	preset, err := s.DB.One(ctx, "SELECT snapshot FROM preset_versions WHERE preset_id=$1 AND number=$2", environment["preset_id"], environment["preset_version"])
	if err != nil {
		return nil, err
	}
	profile := store.Object(store.Object(preset["snapshot"])["profile_template"])
	data := store.Clone(store.Object(store.Object(profile["applications"])[fmt.Sprint(app)]))
	data["version"] = spec["version"]
	return data, nil
}

func (s *Server) effectiveCerts(ctx context.Context, t unitTarget) ([]store.Row, error) {
	var specific []store.Row
	var err error
	if !t.Bound {
		specific, err = s.unitCertificateRows(ctx, t.Service)
	} else if t.Service > 0 {
		r, e := s.DB.One(ctx, "SELECT own_certificate_refs FROM services WHERE id=$1", t.Service)
		if e != nil {
			return nil, e
		}
		if store.Bool(r["own_certificate_refs"]) {
			specific, err = s.unitCertificateRows(ctx, t.Service)
		} else {
			specific, err = s.templatePins(ctx, t.Environment, t.App)
		}
	} else {
		specific, err = s.templatePins(ctx, t.Environment, t.App)
	}
	if err != nil || t.Environment <= 0 {
		return specific, err
	}
	// Merge environment-level common certificates (is_common=TRUE); per-DU / template certs override same path or cert ID.
	commonRows, err := s.DB.Query(ctx, `SELECT c.id AS certificate_id,c.current_version_id AS version_id,c.name,c.default_mount_path,v.number AS version,v.filename
		FROM certificates c JOIN certificate_versions v ON v.id=c.current_version_id
		WHERE c.environment_id=$1 AND c.is_common=TRUE AND c.deleted_at IS NULL ORDER BY c.id`, t.Environment)
	if err != nil || len(commonRows) == 0 {
		return specific, err
	}
	seenID := map[int64]bool{}
	seenPath := map[string]bool{}
	for _, r := range specific {
		seenID[store.Int(r["certificate_id"])] = true
		seenPath[store.String(r["mount_path"])] = true
	}
	merged := append([]store.Row{}, specific...)
	for _, c := range commonRows {
		cid := store.Int(c["certificate_id"])
		basePath := strings.TrimRight(store.String(c["default_mount_path"]), "/")
		if basePath == "" {
			basePath = "/opt/security/rootkeys"
		}
		mp := basePath + "/" + store.String(c["filename"])
		if seenID[cid] || seenPath[mp] {
			continue
		}
		c["mount_path"] = mp
		c["is_common"] = true
		merged = append(merged, c)
	}
	return merged, nil
}
