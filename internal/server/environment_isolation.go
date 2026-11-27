package server

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

type candidateLayers struct {
	Env            int64
	Config, Params []store.Row
}
type candidateKey struct{}

const configLayersSQL = "SELECT c.*,v.entries,v.number AS version FROM config_sets c LEFT JOIN config_set_versions v ON v.id=c.current_version_id WHERE c.deleted_at IS NULL"
const paramLayersSQL = "SELECT c.* FROM parameter_sets c WHERE c.deleted_at IS NULL"

func (s *Server) environmentLayers(ctx context.Context, family string, nid, pid, sid int64) ([]store.Row, int64, error) {
	ns, err := s.get(ctx, "namespaces", nid)
	if err != nil {
		return nil, 0, err
	}
	eid := store.Int(ns["environment_id"])
	sqlText := configLayersSQL
	if family == "parameters" {
		sqlText = paramLayersSQL
	}
	local := "((c.scope_type='environment' AND c.scope_id=$2) OR (c.scope_type='namespace' AND c.scope_id=$3) OR (c.scope_type='service' AND c.scope_id=$4))"
	shared := "((c.scope_type='platform' AND c.scope_id=0) OR (c.scope_type='project' AND c.scope_id=$1))"
	var frozen []store.Row
	isolated := false
	if candidate, ok := ctx.Value(candidateKey{}).(candidateLayers); ok && candidate.Env == eid {
		frozen = candidate.Config
		if family == "parameters" {
			frozen = candidate.Params
		}
		isolated = true
	} else if eid > 0 {
		env, e := s.DB.One(ctx, "SELECT isolation_status FROM environments WHERE id=$1 AND deleted_at IS NULL", eid)
		if e != nil {
			return nil, eid, e
		}
		isolated = env["isolation_status"] == "ready"
		if isolated {
			rows, e := s.DB.Query(ctx, "SELECT payload FROM environment_inherited WHERE environment_id=$1 AND family=$2 AND (project_id=0 OR project_id=$3)", eid, family, pid)
			if e != nil {
				return nil, eid, e
			}
			for _, r := range rows {
				frozen = append(frozen, store.Object(r["payload"]))
			}
		}
	}
	// The isolated query only accepts the three environment-local scope IDs.
	if isolated {
		local = strings.NewReplacer("$2", "$1", "$3", "$2", "$4", "$3").Replace(local)
		shared = "FALSE"
	}
	args := []any{pid, eid, nid, sid}
	if isolated {
		args = args[1:]
	}
	rows, e := s.DB.Query(ctx, sqlText+" AND ("+local+" OR "+shared+")", args...)
	if e != nil {
		return nil, eid, e
	}
	for _, r := range frozen {
		if r["scope_type"] == "platform" || store.Int(r["scope_id"]) == pid {
			rows = append(rows, r)
		}
	}
	return rows, eid, nil
}
func (s *Server) catalogApplicationRows(ctx context.Context, env, sid int64, category string) ([]store.Row, error) {
	return s.resolvedFields(ctx, env, sid, category)
}
func (s *Server) scopedSets(ctx context.Context, nid, pid, sid int64) ([]store.Row, error) {
	rows, env, err := s.environmentLayers(ctx, "config", nid, pid, sid)
	if err != nil {
		return nil, err
	}
	items, err := s.catalogApplicationRows(ctx, env, sid, "runtime")
	if err != nil {
		return nil, err
	}
	t, err := s.fieldTarget(ctx, env, sid)
	if err != nil {
		return nil, err
	}
	if t.Bound {
		filtered := make([]store.Row, 0, len(rows))
		refs := requiredKeys(t.Profile, t.App, "secret_refs")
		for k := range t.ArtifactRefs {
			refs[k] = true
		}
		for k := range requiredKeys(t.Profile, t.App, "required_params") {
			refs[k] = true
		}
		for _, r := range rows {
			if (r["kind"] == "secret_env" || r["kind"] == "secret_files") && r["scope_type"] != "service" {
				r = store.Clone(r)
				selected := []any{}
				for _, raw := range store.Array(r["entries"]) {
					entry := store.Object(raw)
					if refs[store.String(entry["key"])] || refs[store.String(r["name"])] {
						selected = append(selected, entry)
					}
				}
				if len(selected) == 0 {
					continue
				}
				r["entries"] = selected
			}
			filtered = append(filtered, r)
		}
		rows = filtered
	}
	for _, r := range items {
		rows = append(rows, fieldLayer(r, env, t))
	}
	if t.Bound {
		attrs, err := s.deploymentAttributes(ctx, t)
		if err != nil {
			return nil, err
		}
		entries := []any{}
		for _, pair := range [][2]string{{"appId", "APP_ID"}, {"opAccount", "IAM_OP_ACCOUNT"}, {"templateRenterScope", "TEMPLATE_RENTER_SCOPE"}, {"serviceCode", "SERVICE_CODE"}} {
			if v := attrs[pair[0]]; v != nil && store.String(v) != "" {
				entries = append(entries, store.Row{"key": pair[1], "value": v})
			}
		}
		if len(entries) > 0 {
			rows = append(rows, store.Row{"scope_type": "service", "scope_id": t.Service, "level": "service", "kind": "env", "entries": entries, "version": 1, "source_label": "部署单元属性"})
		}
	}
	certs, err := s.certificateLayers(ctx, t)
	if err != nil {
		return nil, err
	}
	rows = append(rows, certs...)

	return rows, nil
}
func applyCatalogParameters(items []store.Row, spec store.Row, unitChangesOnly bool) error {
	kind := delivery.WorkloadKind(spec)
	for _, r := range items {
		if unitChangesOnly && r["source"] != "部署单元" && !store.Bool(r["locked"]) {
			continue
		}
		key := store.String(r["key_name"])
		f := delivery.StructuralFields[key]
		if !f.Applies(key, kind) {
			continue
		}
		v, e := f.Parse(store.String(r["value_text"]))
		if e != nil {
			return invalid(e.Error())
		}
		setPath(spec, strings.Split(f.Path, "."), v)
	}
	return nil
}

func (s *Server) isolateExisting(ctx context.Context) error {
	envs, err := s.DB.Query(ctx, "SELECT id FROM environments WHERE isolation_status='pending' AND deleted_at IS NULL ORDER BY id")
	if err != nil {
		return err
	}
	for _, r := range envs {
		if e := s.isolateOne(ctx, store.Int(r["id"])); e != nil {
			return e
		}
	}
	return nil
}
func (s *Server) isolateOne(ctx context.Context, id int64) error {
	return s.DB.Tx(ctx, func(tx *sql.Tx) error {
		env, e := store.One(ctx, tx, "SELECT * FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
		if e != nil {
			return e
		}
		if env["isolation_status"] == "ready" {
			return nil
		}
		if _, e = tx.ExecContext(ctx, "LOCK TABLE config_sets,config_set_versions,parameter_sets,project_namespaces,namespaces,services IN SHARE MODE"); e != nil {
			return e
		}
		if e = seedCatalog(ctx, tx, env); e != nil {
			return e
		}
		bindings, err := store.Query(ctx, tx, `SELECT b.service_id,b.resource_id,r.parent_id,v.number AS version FROM service_resource_bindings b JOIN services s ON s.id=b.service_id JOIN namespaces n ON n.id=s.namespace_id JOIN resources r ON r.id=b.resource_id JOIN resource_versions v ON v.id=r.current_version_id WHERE n.environment_id=$1 AND b.pinned_version IS NULL`, id)
		if err != nil {
			return err
		}
		for _, b := range bindings {
			b["id"] = b["resource_id"]
			chain, err := catalogChain(ctx, tx, b, id)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE service_resource_bindings SET pinned_version=$1,pinned_chain=$2 WHERE service_id=$3 AND resource_id=$4", b["version"], store.JSON(chain), b["service_id"], b["resource_id"]); err != nil {
				return err
			}
		}
		attached, err := store.Query(ctx, tx, "SELECT DISTINCT cluster_id FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL", id)
		if err != nil {
			return err
		}
		for _, n := range attached {
			if err = pinCluster(ctx, tx, id, store.Int(n["cluster_id"]), false); err != nil {
				return err
			}
		}
		candidate := candidateLayers{Env: id}
		shared := " AND (c.scope_type='platform' OR (c.scope_type='project' AND EXISTS(SELECT 1 FROM project_namespaces pn JOIN namespaces n ON n.id=pn.namespace_id WHERE n.environment_id=$1 AND n.deleted_at IS NULL AND pn.project_id=c.scope_id)))"
		candidate.Config, e = store.Query(ctx, tx, configLayersSQL+shared, id)
		if e != nil {
			return e
		}
		candidate.Params, e = store.Query(ctx, tx, paramLayersSQL+shared, id)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM environment_inherited WHERE environment_id=$1", id); e != nil {
			return e
		}
		for family, rows := range map[string][]store.Row{"config": candidate.Config, "parameters": candidate.Params} {
			for _, r := range rows {
				_, e = tx.ExecContext(ctx, "INSERT INTO environment_inherited(environment_id,family,source_id,project_id,payload) VALUES($1,$2,$3,$4,$5)", id, family, r["id"], r["scope_id"], store.JSON(r))
				if e != nil {
					return e
				}
			}
			saved, e := store.Query(ctx, tx, "SELECT payload FROM environment_inherited WHERE environment_id=$1 AND family=$2", id, family)
			if e != nil {
				return e
			}
			expected := []string{}
			actual := []string{}
			for _, r := range rows {
				expected = append(expected, store.Digest(r))
			}
			for _, r := range saved {
				actual = append(actual, store.Digest(store.Object(r["payload"])))
			}
			sort.Strings(actual)
			sort.Strings(expected)
			if strings.Join(actual, ",") != strings.Join(expected, ",") {
				return fmt.Errorf("环境继承数据回读校验失败")
			}
		}
		services, e := store.Query(ctx, tx, "SELECT s.id FROM services s JOIN namespaces n ON n.id=s.namespace_id WHERE n.environment_id=$1 AND s.deleted_at IS NULL AND n.deleted_at IS NULL ORDER BY s.id", id)
		if e != nil {
			return e
		}
		status, message := "ready", ""
		for _, set := range candidate.Config {
			if set["kind"] == "env" {
				for _, raw := range store.Array(set["entries"]) {
					if sensitiveCatalogKeys[store.String(store.Object(raw)["key"])] {
						status = "review"
						message = "共享配置中存在登记为普通值的敏感键，请先迁入敏感配置再复核"
					}
				}
			}
		}
		existingRequest, err := store.Query(ctx, tx, "SELECT entries FROM environment_requests WHERE environment_id=$1", id)
		if err != nil {
			return err
		}
		if len(existingRequest) > 0 {
			if err = syncRequestDirectory(ctx, tx, id, store.Array(existingRequest[0]["entries"]), nil); err != nil {
				return err
			}
		}

		next := context.WithValue(ctx, candidateKey{}, candidate)
		for _, r := range services {
			svc, e := s.service(ctx, store.Int(r["id"]))
			if e != nil {
				return e
			}
			if store.Object(svc["spec"])["mode"] == "image_only" {
				continue
			}
			before, _, a := s.render(ctx, svc, "registry.invalid/check/app:migration", 0)
			after, _, b := s.render(next, svc, "registry.invalid/check/app:migration", 0)
			if a != nil || b != nil || store.Digest(before) != store.Digest(after) {
				status = "review"
				message = fmt.Sprintf("服务 %v 的渲染结果发生变化", r["id"])
				if a != nil {
					message = fmt.Sprintf("服务 %v 的旧配置无法渲染，请检查部署档案与资源引用", r["id"])
				} else if b != nil {
					message = fmt.Sprintf("服务 %v 的独立配置无法渲染，请检查复制的资源引用", r["id"])
				}
				break
			}
		}
		_, e = tx.ExecContext(ctx, "UPDATE environments SET isolation_status=$1,isolation_message=$2 WHERE id=$3", status, message, id)
		return e
	})
}
