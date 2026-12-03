package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

const templateSelect = `SELECT t.id,t.name,t.environment_id,t.builtin,t.builtin_key,t.source_version_id,t.draft_version,t.version,v.id AS version_id FROM workload_templates t LEFT JOIN workload_template_versions v ON v.template_id=t.id AND v.number=t.version`
const templateVersionSelect = `SELECT v.id,v.template_id,v.number,v.definition,v.created_at,t.name,t.environment_id,t.builtin,t.builtin_key FROM workload_template_versions v JOIN workload_templates t ON t.id=v.template_id`

// currentBuiltinVersion is the platform's 标准工作负载 (the standard layout's workload) as it is now: the default of every environment,
// application and unit that has not chosen a template.
const currentBuiltinVersion = "(SELECT v.id FROM workload_template_versions v JOIN workload_templates t ON t.id=v.template_id AND v.number=t.version WHERE t.builtin=TRUE AND t.builtin_key='standard')"

// renderedVersion maps a stored template reference to the version that renders: an environment, application or unit
// names a template and always uses its latest published version (history is for editors only). The retired ERP
// template renders the 标准工作负载; its version 1 is the layout of units that predate templates and stays as it is.
const renderedVersion = `(SELECT CASE
	WHEN ct.builtin_key='erp' AND c.number=1 THEN c.id
	WHEN ct.builtin_key='erp' THEN ` + currentBuiltinVersion + `
	ELSE COALESCE((SELECT lv.id FROM workload_template_versions lv JOIN workload_templates lt ON lt.id=lv.template_id AND lv.number=lt.version
		WHERE lt.id=c.template_id AND lt.version>0 AND lt.deleted_at IS NULL), c.id) END
	FROM workload_template_versions c JOIN workload_templates ct ON ct.id=c.template_id WHERE c.id=COALESCE(NULLIF(CAST($1 AS bigint),0),` + currentBuiltinVersion + `))`

func (s *Server) workloadVersion(ctx context.Context, env, id int64) (store.Row, error) {
	v, err := s.DB.One(ctx, templateVersionSelect+" WHERE v.id="+renderedVersion+" AND (t.environment_id IS NULL OR t.environment_id=$2)", id, env)
	if err == nil {
		v["definition"] = store.Object(v["definition"])
	}
	return v, err
}

// selectableWorkloadVersion resolves a template choice (any version of it; 0 for the 标准工作负载) to the template's
// current version, which a new reference stores. The retired ERP template cannot be chosen.
func selectableWorkloadVersion(ctx context.Context, tx *sql.Tx, env, id int64) (store.Row, error) {
	v, err := store.One(ctx, tx, templateVersionSelect+" WHERE v.template_id=(SELECT template_id FROM workload_template_versions WHERE id=COALESCE(NULLIF(CAST($1 AS bigint),0),"+currentBuiltinVersion+")) AND v.number=t.version AND t.builtin_key<>'erp' AND (t.environment_id IS NULL OR t.environment_id=$2) AND t.deleted_at IS NULL FOR UPDATE OF t", id, env)
	if err == nil {
		v["definition"] = store.Object(v["definition"])
	}
	return v, err
}
func (s *Server) defaultWorkloadVersion(ctx context.Context, env, app int64) (int64, error) {
	if env == 0 {
		// Services created outside an environment retain the original renderer.
		return 1, nil
	}
	environment, err := s.DB.One(ctx, "SELECT COALESCE(workload_template_version_id,"+currentBuiltinVersion+") AS edition,preset_id,preset_version FROM environments WHERE id=$1 AND deleted_at IS NULL", env)
	if err != nil {
		return 0, err
	}
	settings, err := s.applicationWorkloadDefaults(ctx, env, app, environment)
	if err != nil {
		return 0, err
	}
	if id := store.Int(settings["workload_template_version_id"]); id > 0 {
		return id, nil
	}
	return store.Int(environment["edition"]), nil
}

// The first version of the retired ERP template inherited every native object and was published before template
// overlays were applied; it is the layout of units that predate templates. (The 标准工作负载's first version is a
// template like any other.)
func legacyBuiltin(v store.Row) bool {
	return store.String(v["builtin_key"]) == "erp" && store.Int(v["number"]) == 1 && !store.Bool(v["draft"])
}
func (s *Server) templateAccess(q *Request, env int64, write bool) bool {
	if env != 0 {
		return s.envVisible(q.Context(), q.User, env) && (!write || q.User.In("environment", env, "environment.config"))
	}
	if write {
		return q.User.Can("config.manage")
	}
	return (q.User.Any("config.manage") || q.User.Any("environment.config") || q.User.Any("service.config") || q.User.Any("service.create") || q.User.Any("namespace.view") || q.User.Any("app.view"))
}
func (s *Server) workloadTemplateRoutes() {
	const root = "/api/workload-templates"
	const envRoot = "/api/environments/{id}"
	s.Handle("GET", root, "authenticated", false, false, func(q *Request) (any, error) {
		env := q.Int("environment_id")
		if !s.templateAccess(q, env, false) {
			return nil, forbidden()
		}
		// The retired ERP template is no longer offered; units still on its first version keep rendering it.
		rows, e := s.DB.Query(q.Context(), templateSelect+" WHERE t.deleted_at IS NULL AND t.builtin_key<>'erp' AND (t.environment_id IS NULL OR t.environment_id=$1) ORDER BY t.builtin DESC,t.name,t.id", env)
		return page(q, rows), e
	})
	s.Handle("POST", root, "authenticated", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		name, e := required(m, "name", 120)
		if e != nil {
			return nil, e
		}
		env := store.Int(m["environment_id"])
		if !s.templateAccess(q, env, true) {
			return nil, forbidden()
		}
		var id int64
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			ctx := q.Context()
			if env > 0 {
				if err := lockRecycleScope(ctx, tx, "environment", env); err != nil {
					return err
				}
			}
			src, err := selectableWorkloadVersion(ctx, tx, env, store.Int(m["source_version_id"]))
			if err != nil {
				return err
			}
			definition := store.Object(src["definition"])
			if store.Bool(src["builtin"]) && definition["list_merge"] == nil {
				definition["list_merge"] = "identity"
			}
			id, err = store.Insert(ctx, tx, "workload_templates", store.Row{"name": name, "environment_id": nullable(env), "draft": store.JSON(definition), "source_version_id": src["id"]})
			return err
		})
		if e != nil {
			return nil, e
		}
		q.Audit("workload.template.create", id)
		return s.getTemplate(q, id)
	})
	s.Handle("GET", root+"/{id}", "authenticated", false, false, func(q *Request) (any, error) { return s.getTemplate(q, q.ID()) })
	s.Handle("DELETE", root+"/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		return s.deleteBusinessObject(q, "workload_template", q.ID())
	})
	s.Handle("GET", root+"/{id}/versions/{version}", "authenticated", false, false, func(q *Request) (any, error) {
		v, e := s.DB.One(q.Context(), templateVersionSelect+" WHERE v.template_id=$1 AND v.id=$2", q.ID(), routeID(q, "version"))
		if e != nil {
			return nil, e
		}
		if !s.templateAccess(q, store.Int(v["environment_id"]), false) {
			return nil, missing()
		}
		v["definition"] = store.Object(v["definition"])
		tpl, err := delivery.DecodeWorkloadTemplate(v["definition"])
		if err != nil {
			return nil, err
		}
		v["structure"], err = tpl.Structure()
		return v, err
	})
	for _, publish := range []bool{false, true} {
		path, method := "/draft", "PUT"
		if publish {
			path, method = "/versions", "POST"
		}
		s.Handle(method, root+"/{id}"+path, "authenticated", false, false, func(q *Request) (any, error) {
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
				t, err := store.One(q.Context(), tx, "SELECT * FROM workload_templates WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
				if err != nil {
					return err
				}
				if store.Bool(t["builtin"]) || !s.templateAccess(q, store.Int(t["environment_id"]), true) {
					return forbidden()
				}
				if store.Int(t["draft_version"]) != store.Int(m["base_version"]) {
					return conflict("模板草稿已更新，请重新打开")
				}
				def := m["definition"]
				if publish {
					def = store.Object(t["draft"])
				}
				if _, err = delivery.DecodeWorkloadTemplate(def); err != nil {
					return invalid(err.Error())
				}
				if !publish {
					_, err = tx.ExecContext(q.Context(), "UPDATE workload_templates SET draft=$1,draft_version=draft_version+1 WHERE id=$2", store.JSON(def), q.ID())
					return err
				}
				number := store.Int(t["version"]) + 1
				if _, err = tx.ExecContext(q.Context(), "INSERT INTO workload_template_versions(template_id,number,definition,created_by) VALUES($1,$2,$3,$4)", q.ID(), number, store.JSON(def), q.User.ID()); err != nil {
					return err
				}
				_, err = tx.ExecContext(q.Context(), "UPDATE workload_templates SET version=$1,draft_version=draft_version+1 WHERE id=$2", number, q.ID())
				return err
			})
			if e != nil {
				return nil, e
			}
			q.Audit("workload.template"+path, q.ID())
			return s.getTemplate(q, q.ID())
		})
	}
	s.Handle("POST", root+"/{id}/versions/{version}/preview", "authenticated", false, false, s.previewPublishedWorkload)
	s.Handle("POST", root+"/{id}/preview", "authenticated", false, false, s.previewWorkloadDraft)
	for _, method := range []string{"GET", "PUT"} {
		s.Handle(method, envRoot+"/workload-template", "authenticated", false, false, s.environmentWorkloadTemplate)
	}
	s.Handle("GET", envRoot+"/units/{unit}/manifest", "authenticated", false, false, s.environmentManifest)
	s.Handle("POST", envRoot+"/units/{unit}/workload-template/preview", "service.config", false, false, s.unitWorkloadTemplate)
	s.Handle("PUT", envRoot+"/units/{unit}/workload-template", "service.config", false, false, s.unitWorkloadTemplate)
	s.Handle("GET", envRoot+"/template-inputs", "authenticated", false, false, s.environmentTemplateInputs)
	s.Handle("GET", envRoot+"/render-keys", "authenticated", false, false, s.environmentRenderKeys)
	s.Handle("GET", "/api/common-render-keys", "config.manage", false, false, s.commonRenderKeys)
	s.Handle("PUT", "/api/common-render-keys/{key}", "config.manage", false, false, s.saveCommonRenderKey)
	s.Handle("GET", envRoot+"/resource-slots", "authenticated", false, false, s.resourceSlots)
	s.Handle("POST", envRoot+"/resource-slots", "environment.config", false, false, s.addEnvironmentSlot)
	s.Handle("DELETE", envRoot+"/resource-slots/{slot}", "environment.config", false, false, s.removeEnvironmentSlot)
	s.Handle("PUT", envRoot+"/system-config/batch", "authenticated", false, false, s.saveFieldBatch)
}
func (s *Server) getTemplate(q *Request, id int64) (store.Row, error) {
	t, e := s.DB.One(q.Context(), templateSelect+" WHERE t.id=$1 AND t.deleted_at IS NULL", id)
	if e != nil {
		return nil, e
	}
	if !s.templateAccess(q, store.Int(t["environment_id"]), false) {
		return nil, missing()
	}
	v, e := s.DB.Query(q.Context(), "SELECT id,number,created_at FROM workload_template_versions WHERE template_id=$1 ORDER BY number DESC", id)
	if e != nil {
		return nil, e
	}
	t["versions"] = v
	// Unpublished definitions belong to template editors. Consumers can read immutable published versions.
	if s.templateAccess(q, store.Int(t["environment_id"]), true) || store.Bool(t["builtin"]) {
		row, err := s.DB.One(q.Context(), "SELECT draft FROM workload_templates WHERE id=$1", id)
		if err != nil {
			return nil, err
		}
		t["definition"] = store.Object(row["draft"])
	} else if store.Int(t["version_id"]) > 0 {
		ver, err := s.workloadVersion(q.Context(), store.Int(t["environment_id"]), store.Int(t["version_id"]))
		if err != nil {
			return nil, err
		}
		t["definition"] = ver["definition"]
	}
	return t, nil
}
func (s *Server) environmentWorkloadTemplate(q *Request) (any, error) {
	env, e := s.workspaceEnv(q)
	if e != nil {
		return nil, e
	}
	if q.R.Method == http.MethodPut {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, err := q.Body()
		if err != nil {
			return nil, err
		}
		ctx := q.Context()
		err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
			if err := lockRecycleScope(ctx, tx, "environment", q.ID()); err != nil {
				return err
			}
			v, err := selectableWorkloadVersion(ctx, tx, q.ID(), store.Int(m["template_version_id"]))
			if err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, "UPDATE environments SET workload_template_version_id=$1,workload_template_generation=workload_template_generation+1 WHERE id=$2 AND workload_template_generation=$3 AND deleted_at IS NULL", v["id"], q.ID(), store.Int(m["base_version"]))
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			if n != 1 {
				return conflict("环境默认模板已更新")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		q.Audit("environment.workload.template", q.ID())
		env, e = s.workspaceEnv(q)
		if e != nil {
			return nil, e
		}
	}
	v, e := s.workloadVersion(q.Context(), q.ID(), store.Int(env["workload_template_version_id"]))
	if e != nil {
		return nil, e
	}
	delete(v, "definition")
	return store.Row{"version": env["workload_template_generation"], "template_version_id": v["id"], "template": v}, nil
}

type draftWorkloadDefinition struct{}

func (s *Server) previewPublishedWorkload(q *Request) (any, error) {
	if routeID(q, "version") < 1 {
		return nil, missing()
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	env := store.Int(m["environment_id"])
	tx, err := s.DB.SQL.BeginTx(q.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ctx := store.ReadTransaction(q.Context(), tx)
	ver, err := s.workloadVersion(ctx, env, routeID(q, "version"))
	if err != nil {
		return nil, err
	}
	if store.Int(ver["template_id"]) != q.ID() || !s.templateAccess(q, store.Int(ver["environment_id"]), false) {
		return nil, missing()
	}
	unitRequest := *q
	unitRequest.R = q.R.Clone(ctx)
	unitRequest.R.SetPathValue("id", fmt.Sprint(env))
	svc, err := s.workspaceUnit(&unitRequest, store.Int(m["unit_id"]), false)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, draftWorkloadDefinition{}, ver)
	return s.unitManifest(ctx, &unitRequest, svc, store.String(m["image"]))
}

func (s *Server) previewWorkloadDraft(q *Request) (any, error) {
	t, e := s.getTemplate(q, q.ID())
	if e != nil {
		return nil, e
	}
	if !s.templateAccess(q, store.Int(t["environment_id"]), true) {
		return nil, forbidden()
	}
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	env := store.Int(m["environment_id"])
	if store.Int(t["environment_id"]) != 0 && store.Int(t["environment_id"]) != env {
		return nil, missing()
	}
	if _, e = delivery.DecodeWorkloadTemplate(m["definition"]); e != nil {
		return nil, invalid(e.Error())
	}
	q2 := *q
	q2.R = q.R.Clone(q.Context())
	q2.R.SetPathValue("id", fmt.Sprint(env))
	svc, e := s.workspaceUnit(&q2, store.Int(m["unit_id"]), false)
	if e != nil {
		return nil, e
	}
	if !s.serviceAllowed(q, svc, "service.config") {
		return nil, forbidden()
	}
	svc["workload_parameters"] = m["parameters"]
	v := store.Row{"id": t["version_id"], "number": t["version"], "name": t["name"], "definition": m["definition"], "draft": true}
	ctx := context.WithValue(q.Context(), draftWorkloadDefinition{}, v)
	return s.unitManifest(ctx, &q2, svc, "")
}
func (s *Server) unitWorkloadTemplate(q *Request) (any, error) {
	id := routeID(q, "unit")
	m, e := q.Body()
	if e != nil {
		return nil, e
	}
	var result store.Row
	e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		ctx := store.ReadTransaction(q.Context(), tx)
		q2 := *q
		q2.R = q.R.WithContext(ctx)
		if _, err := store.One(ctx, tx, "SELECT id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id); err != nil {
			return err
		}
		svc, err := s.workspaceUnit(&q2, id, true)
		if err != nil {
			return err
		}
		if store.Int(svc["unit_version"]) != store.Int(m["base_version"]) {
			return conflict("部署单元已更新")
		}
		v, err := selectableWorkloadVersion(ctx, tx, q.ID(), store.Int(m["template_version_id"]))
		if err != nil {
			return err
		}
		svc["workload_template_version_id"] = v["id"]
		if p, ok := m["parameters"]; ok {
			svc["workload_parameters"] = p
		}
		result, err = s.unitManifest(ctx, &q2, svc, "")
		if err != nil {
			return err
		}
		token := store.Digest([]any{q.ID(), id, svc["current_revision_id"], svc["unit_version"], v["id"], svc["workload_parameters"], result})
		result["preview_token"] = token
		if strings.HasSuffix(q.R.URL.Path, "/preview") {
			return nil
		}
		if !store.Bool(result["ready"]) {
			return invalid("请先补齐模板和环境参数")
		}
		if m["preview_token"] != token {
			return conflict("模板升级预览已变化")
		}
		active, err := store.One(ctx, tx, "SELECT COUNT(*) AS n FROM deployments WHERE service_id=$1 AND kind='adopt' AND status IN ('pending_approval','queued','applying','verifying','unknown')", id)
		if err != nil {
			return err
		}
		if store.Int(active["n"]) > 0 {
			return conflict("请等待在途接管结束")
		}
		r, err := store.One(ctx, tx, "SELECT MAX(number) AS n FROM service_revisions WHERE service_id=$1", id)
		if err != nil {
			return err
		}
		rev, err := store.Insert(ctx, tx, "service_revisions", store.Row{"service_id": id, "number": store.Int(r["n"]) + 1, "spec_json": store.JSON(svc["spec"]), "workload_template_version_id": v["id"], "workload_parameters": store.JSON(store.Object(svc["workload_parameters"])), "created_at": now(), "created_by": q.User.ID()})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE services SET current_revision_id=$1,unit_version=unit_version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$2", rev, id)
		return err
	})
	if e != nil {
		return nil, e
	}
	if q.R.Method == http.MethodPut {
		q.Audit("environment.unit.workload.template", id)
		return s.environmentManifest(q)
	}
	return result, nil
}
