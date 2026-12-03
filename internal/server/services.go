package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"swr.local/swr-builder/internal/configartifact"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
	"sync"
	"time"
)

func (s *Server) clusterFields(m, old, fields store.Row) error {
	skip, err := skipClusterTLSVerify(m)
	if err != nil {
		return err
	}
	if raw := store.String(m["kubeconfig"]); raw != "" {
		server, typ, cred, e := delivery.ParseKubeconfig(raw)
		if e != nil {
			return invalid(e.Error())
		}
		if skip != nil {
			cred[clusterSkipTLSVerify] = *skip
		}
		cipher, e := s.Box.Encrypt(store.JSON(cred))
		if e != nil {
			return e
		}
		fields["server"] = server
		fields["auth_type"] = typ
		fields["credential_encrypted"] = cipher
		fields["status"] = "unverified"
		return nil
	}
	encrypted := store.String(old["credential_encrypted"])
	if skip == nil || (encrypted == "" && !*skip) {
		return nil
	}
	if encrypted == "" {
		return invalid("请提供单文件 kubeconfig，仅支持静态 Token 或内嵌证书")
	}
	cred, _, err := s.openClusterCredential(encrypted)
	if err != nil {
		return err
	}
	if store.Bool(cred[clusterSkipTLSVerify]) == *skip {
		return nil
	}
	cred[clusterSkipTLSVerify] = *skip
	cipher, err := s.Box.Encrypt(store.JSON(cred))
	if err != nil {
		return err
	}
	fields["credential_encrypted"], fields["status"] = cipher, "unverified"
	return nil
}
func (s *Server) service(ctx context.Context, id int64) (store.Row, error) {
	r, e := s.DB.One(ctx, serviceSelect+" WHERE s.id=$1 AND s.deleted_at IS NULL", id)
	if e != nil {
		return nil, e
	}
	r["spec"] = store.Object(r["spec_json"])
	delete(r, "spec_json")
	return r, nil
}
func (s *Server) serviceAllowed(q *Request, r store.Row, permission string) bool {
	if permission == "view" {
		// Project grants show an application's units everywhere except in production namespaces the account may not see.
		nid := store.Int(r["namespace_id"])
		return q.User.SeesProduction("namespace", nid) && (q.User.In("namespace", nid, "namespace.view") || q.User.In("project", store.Int(r["project_id"]), "app.view"))
	}
	// Releasing, rolling back, operating and approving can be granted for some applications only.
	return q.User.ForApp(store.Int(r["namespace_id"]), store.Int(r["app_id"]), store.Int(r["project_id"]), permission, "")
}
func (s *Server) serviceView(q *Request, r store.Row) store.Row {
	r = store.Clone(r)
	permissions := store.Row{}
	for _, p := range []string{"service.config", "service.deploy", "service.operate", "service.rollback", "service.delete", "secret.manage", "pod.log.view"} {
		permissions[p] = s.serviceAllowed(q, r, p)
	}
	r["permissions"] = permissions
	r["mode"] = store.Object(r["spec"])["mode"]
	r["lifecycle_mode"] = serviceLifecycleMode(r)
	if !q.User.Can("platform.admin") {
		spec := store.Object(r["spec"])
		target := store.Object(spec["target"])
		out := selectFields(r, "id", "name", "project_id", "project_name", "app_id", "app_name", "app_display_name", "namespace_id", "namespace_name", "environment_id", "environment_name", "environment_bound", "cluster_name", "tier", "mode", "lifecycle_mode", "revision", "current_revision_id", "deployed_revision", "deployed_revision_id", "deployment_status", "latest_image", "latest_deployment_id", "active_deployment_id", "config_pending", "updated_at", "permissions")
		out["workload_kind"] = delivery.WorkloadKind(spec)
		out["workload_name"], out["container_name"], out["observed_image"] = target["name"], target["container"], target["image"]
		return out
	}
	return r
}
func (s *Server) serviceRoutes() {
	s.Handle("GET", "/api/clusters/{id}/discovery", "cluster.manage", false, false, func(q *Request) (any, error) {
		k, e := s.kubeForCluster(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		return k.Do(q.Context(), "GET", "/api/v1/namespaces", nil)
	})
	s.Handle("GET", "/api/namespaces/{id}/discovery", "namespace.view", false, false, func(q *Request) (any, error) {
		if !q.User.In("namespace", q.ID(), "namespace.view") {
			return nil, missing()
		}
		ns, e := s.get(q.Context(), "namespaces", q.ID())
		if e != nil {
			return nil, e
		}
		k, e := s.kubeForNamespace(q.Context(), ns)
		if e != nil {
			return nil, e
		}
		return k.Do(q.Context(), "GET", "/apis/apps/v1/namespaces/"+url.PathEscape(store.String(ns["name"]))+"/deployments", nil)
	})
	// The published platform workload templates (environment templates are listed by each environment).
	s.Handle("GET", "/api/services/templates", "authenticated", false, false, func(q *Request) (any, error) {
		rows, e := s.DB.Query(q.Context(), "SELECT id,name,version,builtin FROM workload_templates WHERE environment_id IS NULL AND version>0 ORDER BY builtin DESC,name,id")
		if e != nil {
			return nil, e
		}
		return store.Row{"items": rows, "defaults": delivery.Defaults.Spec}, nil
	})
	s.Handle("GET", "/api/services", "authenticated", false, false, func(q *Request) (any, error) {
		rows, e := s.visibleServices(q)
		return page(q, rows), e
	})
	s.Handle("GET", "/api/services/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, r, "view") {
			return nil, missing()
		}
		if app, err := s.get(q.Context(), "apps", store.Int(r["app_id"])); err == nil {
			if name := appDisplayName(store.Object(app["data"])); name != "" {
				r["app_display_name"] = name
			}
		}
		view := s.serviceView(q, r)
		if !q.User.Can("platform.admin") && store.Bool(r["environment_bound"]) && view["mode"] == "managed" && s.serviceAllowed(q, r, "service.deploy") {
			preview, err := s.unitPreview(q.Context(), r)
			if err != nil {
				return nil, err
			}
			view["ready"] = preview["ready"]
		}
		return view, nil
	})
	s.Handle("POST", "/api/services", "service.create", false, false, func(q *Request) (any, error) {
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		name, e := required(m, "name", 63)
		if e != nil || !dnsName.MatchString(name) {
			return nil, invalid("服务名称无效")
		}
		pid, nid, aid := store.Int(m["project_id"]), store.Int(m["namespace_id"]), store.Int(m["app_id"])
		if !q.User.In("namespace", nid, "service.create") || !q.User.In("project", pid, "app.view") {
			return nil, forbidden()
		}
		app, e := s.get(q.Context(), "apps", aid)
		if e != nil {
			return nil, e
		}
		if store.Int(app["project_id"]) != pid {
			return nil, invalid("应用不属于指定项目")
		}
		if _, e = s.DB.One(q.Context(), "SELECT 1 FROM project_namespaces WHERE project_id=$1 AND namespace_id=$2", pid, nid); e != nil {
			return nil, invalid("命名空间尚未分配给此项目")
		}
		spec, e := delivery.NormalizeSpec(store.Object(m["spec"]))
		if e != nil {
			return nil, invalid(e.Error())
		}
		if store.Bool(spec["native_origin"]) {
			return nil, invalid("请通过接管流程建立原始清单")
		}
		ns, e := s.get(q.Context(), "namespaces", nid)
		if e != nil {
			return nil, e
		}
		if spec["mode"] == "managed" {
			// Every managed workload in an environment is a deployment unit with one creation path, so it gets the
			// environment's templates, bindings and configuration checks like any other unit.
			if store.Int(ns["environment_id"]) > 0 {
				return nil, conflict("该命名空间属于环境，请在环境的部署单元中新建托管单元")
			}
			if _, e = s.DB.One(q.Context(), "SELECT namespace_id FROM environment_profiles WHERE namespace_id=$1", nid); e != nil {
				return nil, invalid("请先保存命名空间部署档案")
			}
		} else {
			target, err := s.bindLiveTarget(q.Context(), ns, store.Object(spec["target"]))
			if err != nil {
				return nil, err
			}
			spec["target"] = target
		}
		var id int64
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if err := lockServiceParents(q.Context(), tx, pid, aid, nid); err != nil {
				return err
			}
			scope, err := store.One(q.Context(), tx, "SELECT environment_id FROM namespaces WHERE id=$1", nid)
			if err != nil {
				return err
			}
			originDU, realDU, err := duIdentityInput(m)
			if err != nil {
				return err
			}
			deliveryProfile, err := deliveryProfileInput(m["config_delivery_profile"])
			if err != nil {
				return err
			}
			var e error
			id, e = store.Insert(q.Context(), tx, "services", store.Row{"name": name, "project_id": pid, "namespace_id": nid, "environment_id": nullable(store.Int(scope["environment_id"])), "environment_bound": store.Int(scope["environment_id"]) > 0, "app_id": aid, "origin_du": originDU, "real_du_name": realDU, "config_delivery_profile": deliveryProfile, "created_at": now(), "updated_at": now()})
			if e != nil {
				return e
			}
			if e = s.reserveSpecTarget(q.Context(), tx, id, nid, name, spec); e != nil {
				return e
			}
			if e = followAppArtifact(q.Context(), tx, id); e != nil {
				return e
			}
			edition := int64(1)
			if spec["mode"] == "managed" {
				edition, err = s.defaultWorkloadVersion(store.ReadTransaction(q.Context(), tx), store.Int(scope["environment_id"]), aid)
				if err != nil {
					return err
				}
			}
			rid, e := store.Insert(q.Context(), tx, "service_revisions", store.Row{"service_id": id, "number": 1, "spec_json": store.JSON(spec), "workload_template_version_id": edition, "created_by": q.User.ID(), "created_at": now()})
			if e != nil {
				return e
			}
			return store.Update(q.Context(), tx, "services", id, store.Row{"current_revision_id": rid})
		})
		if e != nil {
			return nil, e
		}
		q.Audit("service.create", id)
		return s.service(q.Context(), id)
	})
	s.Handle("PUT", "/api/services/{id}", "service.config", false, false, func(q *Request) (any, error) {
		r, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, r, "service.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		raw := store.Object(m["spec"])
		if _, given := raw["layout"]; !given && raw["mode"] != "image_only" {
			// A client that does not know the layout keeps the unit's.
			raw["layout"] = store.Object(r["spec"])["layout"]
		}
		spec, e := delivery.NormalizeSpec(raw)
		if e != nil {
			return nil, invalid(e.Error())
		}
		if serviceLifecycleMode(r) == lifecycleDraft {
			return nil, conflict("待核验部署单元请先在线核验")
		}
		old := store.Object(r["spec"])
		if old["mode"] != spec["mode"] {
			return nil, invalid("修改管理模式请通过接管流程")
		}
		if delivery.WorkloadKind(old) != delivery.WorkloadKind(spec) {
			return nil, invalid("已有服务不能更换工作负载类型")
		}
		if store.Bool(old["native_origin"]) != store.Bool(spec["native_origin"]) {
			return nil, invalid("接管来源不可修改")
		}
		if old["mode"] == "managed" && store.Digest(old["selector"]) != store.Digest(spec["selector"]) {
			return nil, invalid("工作负载选择器创建后不可修改")
		}
		if old["mode"] == "image_only" && store.Digest(old["target"]) != store.Digest(spec["target"]) {
			return nil, invalid("已有服务不能更换工作负载或目标容器")
		}
		if old["mode"] == "managed" && (store.Digest(old["names"]) != store.Digest(spec["names"]) || old["base"] != spec["base"] || store.Object(old["container"])["name"] != store.Object(spec["container"])["name"]) {
			return nil, invalid("已有服务不能更换对象命名或目标容器")
		}
		if old["mode"] == "managed" && store.String(old["layout"]) != store.String(spec["layout"]) {
			return nil, invalid("已有部署单元不能更换配置布局")
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			current, e := store.One(q.Context(), tx, "SELECT current_revision_id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
			if e != nil {
				return e
			}
			if store.Int(current["current_revision_id"]) != store.Int(m["base_revision"]) {
				return conflict("服务规格已更新，请重新加载")
			}
			active, e := store.One(q.Context(), tx, "SELECT COUNT(*) AS n FROM deployments WHERE service_id=$1 AND kind='adopt' AND status IN ('pending_approval','queued','applying','verifying','unknown')", q.ID())
			if e != nil {
				return e
			}
			if store.Int(active["n"]) > 0 {
				return conflict("请等待在途接管结束")
			}
			if store.Bool(r["environment_bound"]) {
				if e = s.recordSpecChanges(q.Context(), tx, r, old, spec); e != nil {
					return e
				}
			}
			last, e := store.One(q.Context(), tx, "SELECT MAX(number) AS n FROM service_revisions WHERE service_id=$1", q.ID())
			if e != nil {
				return e
			}
			// The template pins come from the revision locked above, not the row read before the transaction.
			pinned, e := store.One(q.Context(), tx, "SELECT workload_template_version_id,workload_parameters FROM service_revisions WHERE id=$1", current["current_revision_id"])
			if e != nil {
				return e
			}
			rid, e := store.Insert(q.Context(), tx, "service_revisions", store.Row{"service_id": q.ID(), "number": store.Int(last["n"]) + 1, "spec_json": store.JSON(spec), "workload_template_version_id": pinned["workload_template_version_id"], "workload_parameters": store.JSON(store.Object(pinned["workload_parameters"])), "created_at": now(), "created_by": q.User.ID()})
			if e != nil {
				return e
			}
			svcUpdate := store.Row{"current_revision_id": rid, "updated_at": now()}
			originDU, realDU, err := duIdentityInput(m)
			if err != nil {
				return err
			}
			if _, ok := m["origin_du"]; ok {
				svcUpdate["origin_du"] = originDU
			}
			if _, ok := m["real_du_name"]; ok {
				svcUpdate["real_du_name"] = realDU
			}
			if v, ok := m["config_delivery_profile"]; ok {
				prof, err := deliveryProfileInput(v)
				if err != nil {
					return err
				}
				svcUpdate["config_delivery_profile"] = prof
			}
			return store.Update(q.Context(), tx, "services", q.ID(), svcUpdate)
		})
		if e != nil {
			return nil, e
		}
		q.Audit("service.revision.create", q.ID())
		return s.service(q.Context(), q.ID())
	})
	s.Handle("DELETE", "/api/services/{id}", "service.delete", false, false, func(q *Request) (any, error) {
		return s.deleteBusinessObject(q, "service", q.ID())
	})
	s.Handle("GET", "/api/services/{id}/revisions", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, r, "view") {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM service_revisions WHERE service_id=$1 ORDER BY number DESC", q.ID())
		for _, r := range rows {
			r["spec"] = store.Object(r["spec_json"])
			delete(r, "spec_json")
		}
		return page(q, rows), e
	})
	s.Handle("GET", "/api/services/{id}/effective-config", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, r, "view") {
			return nil, missing()
		}
		if spec := store.Object(r["spec"]); spec["mode"] == "image_only" {
			return store.Row{"mode": "image_only", "target": spec["target"]}, nil
		}
		effective, e := s.effective(q.Context(), store.Int(r["namespace_id"]), store.Int(r["project_id"]), q.ID(), false)
		if e != nil {
			return nil, e
		}
		return delivery.PublicEffective(effective), nil
	})
	s.Handle("GET", "/api/services/{id}/manifest", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, r, "view") {
			return nil, missing()
		}
		if spec := store.Object(r["spec"]); spec["mode"] == "image_only" {
			return store.Row{"mode": "image_only", "target": spec["target"]}, nil
		}
		image := q.R.URL.Query().Get("image")
		if image == "" {
			image = "swr.example/team/app:preview"
		}
		objects, inputs, e := s.render(q.Context(), r, image, 0)
		if e != nil {
			return nil, e
		}
		return store.Row{"objects": redactObjects(objects), "inputs": inputs}, nil
	})
	s.Handle("POST", "/api/services/{id}/render", "service.config", false, false, func(q *Request) (any, error) {
		r, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, r, "service.config") {
			return nil, forbidden()
		}
		if store.Object(r["spec"])["mode"] == "image_only" {
			return nil, conflict("镜像纳管仅更新选定容器的镜像")
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		if strings.TrimSpace(store.String(m["image"])) == "" {
			return nil, invalid("请指定用于预检的镜像")
		}
		trace := delivery.WorkloadSources{}
		objects, inputs, e := s.render(context.WithValue(q.Context(), manifestSourceKey{}, trace), r, store.String(m["image"]), 0)
		if e != nil {
			return nil, e
		}
		inputs["field_sources"] = trace
		baseline, e := appliedDeploymentID(q.Context(), s.DB.Reader(q.Context()), r["id"])
		if e != nil {
			return nil, e
		}
		resources, e := s.releasePlanResources(q.Context(), objects, inputs, baseline)
		if e != nil {
			return nil, e
		}
		result := store.Row{"objects": redactObjects(objects), "inputs": inputs, "baseline_id": nullable(baseline),
			"validated": false, "resources": resources, "dependencies": releaseDependencies(objects)}
		if !store.Bool(m["dry_run"]) {
			return result, nil
		}
		ns, e := s.get(q.Context(), "namespaces", store.Int(r["namespace_id"]))
		if e != nil {
			return nil, e
		}
		cluster, e := s.currentReleaseCluster(q.Context(), ns)
		if e != nil {
			return nil, e
		}
		k, e := s.kubeForClusterCredential(q.Context(), store.String(cluster["server"]), store.String(cluster["credential"]), false)
		if e != nil {
			return nil, e
		}
		dependencies, diagnostics, e := s.validateReleaseObjects(q.Context(), k, objects, objects, false)
		result["dependencies"], result["diagnostics"] = dependencies, diagnostics
		if e != nil {
			result["message"] = e.Error()
		} else {
			result["validated"] = true
		}
		return result, nil
	})
	s.Handle("GET", "/api/services/{id}/runtime", "namespace.view", false, false, func(q *Request) (any, error) {
		svc, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !q.User.In("namespace", store.Int(svc["namespace_id"]), "namespace.view") {
			return nil, missing()
		}
		ctx, cancel := context.WithTimeout(q.Context(), 30*time.Second)
		defer cancel()
		result, err := s.runtime(ctx, svc, !q.User.Can("platform.admin") || q.R.URL.Query().Get("view") == "status")
		if err != nil {
			return nil, err
		}
		redactRuntime(result)
		if !q.User.Can("platform.admin") {
			return operationalRuntime(result), nil
		}
		return result, nil
	})
	s.Handle("GET", "/api/services/{id}/builds", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, r, "view") {
			return nil, missing()
		}
		return s.serviceBuildCandidates(q, r)
	})
	s.bindingRoutes()
	s.onboardingRoutes()
}
func (s *Server) render(ctx context.Context, svc store.Row, image string, deploymentID int64) ([]store.Row, store.Row, error) {
	// A single database snapshot covers the effective fields, binding versions and certificate pins.
	if s.DB.Reader(ctx) == s.DB.SQL {
		tx, err := s.DB.SQL.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return nil, nil, err
		}
		defer tx.Rollback()
		return s.render(store.ReadTransaction(ctx, tx), svc, image, deploymentID)
	}
	ns, e := s.get(ctx, "namespaces", store.Int(svc["namespace_id"]))
	if e != nil {
		return nil, nil, e
	}
	var p store.Row
	if store.Bool(svc["environment_bound"]) {
		p, e = s.profileForUnit(ctx, store.Int(ns["id"]))
	} else {
		p, e = s.DB.One(ctx, "SELECT * FROM environment_profiles WHERE namespace_id=$1", ns["id"])
	}
	if e != nil {
		if !errors.Is(e, sql.ErrNoRows) {
			return nil, nil, e
		}
		if !store.Bool(store.Object(svc["spec"])["native_origin"]) && ctx.Value(adoptionContext{}) == nil {
			return nil, nil, invalid("命名空间部署档案未保存")
		}
		p = store.Row{"profile": delivery.Defaults.Profile, "version": 0}
	}
	profile, e := s.targetProfile(ctx, store.Object(p["profile"]), store.Int(ns["environment_id"]), store.Int(svc["app_id"]))
	if e != nil {
		return nil, nil, e
	}
	profile = delivery.ProfileFor(store.Object(svc["spec"]), profile)
	t, _ := ctx.Value(unitTargetKey{}).(unitTarget)
	t.Environment = store.Int(ns["environment_id"])
	t.Service = store.Int(svc["id"])
	t.App = store.Int(svc["app_id"])
	t.Name = store.String(svc["name"])
	t.Bound = store.Bool(svc["environment_bound"])
	t.Native = store.Bool(store.Object(svc["spec"])["native_origin"])
	t.Profile = profile
	var configPack *configartifact.Package
	if aid := store.Int(svc["config_artifact_version_id"]); aid > 0 {
		configPack, e = s.configArtifact(ctx, t.App, aid)
		if e != nil {
			return nil, nil, e
		}
		t.ArtifactRefs = artifactRefs(configPack)
	}
	version, e := s.unitVersion(ctx, svc, store.Int(ns["environment_id"]))
	if e != nil {
		return nil, nil, e
	}
	if configPack != nil && artifactJavaRefsEnabled(version["definition"]) {
		t.ArtifactRefs["JAVA_OPTS"] = true
		t.ArtifactRefs["image.additional.java.opts"] = true
	}
	if delivery.IsStandardLayout(store.Object(svc["spec"])) {
		t.ArtifactRefs = standardUnitRefs(t.ArtifactRefs)
	}
	ctx = context.WithValue(ctx, unitTargetKey{}, t)
	config, e := s.effective(ctx, store.Int(ns["id"]), store.Int(svc["project_id"]), store.Int(svc["id"]), false)
	if e != nil {
		return nil, nil, e
	}
	// Expired deprecations block the render; rules before their deadline are reported with the plan.
	configWarnings, err := s.checkConfigDeprecations(ctx, store.Int(ns["environment_id"]), config)
	if err != nil {
		return nil, nil, err
	}
	gaps, err := s.unitMissing(ctx, svc, ns, profile, config)
	if err != nil {
		return nil, nil, err
	}
	specInput := store.Object(svc["spec"])
	// A unit created with the standard layout renders the standard config packages, with or without an artifact (an empty one).
	// A unit created earlier keeps its projection: the artifact with the namespace-shared package, or the shared
	// package alone. The standard template's switches are read before the projection narrows the configuration.
	standardUnit := delivery.IsStandardLayout(specInput) && specInput["mode"] != "image_only" && !t.Native
	var tlsEnabled bool
	var appID string
	if standardUnit {
		tlsEnabled, appID = unitTLS(config), unitAppID(svc, config)
	}
	var artifactTrace delivery.WorkloadSources
	var artifactMissing []store.Row
	if standardUnit || configPack != nil {
		project := s.projectArtifact
		pack := configPack
		if standardUnit {
			project = s.projectStandardArtifact
			if pack == nil {
				pack = &configartifact.Package{Global: map[string]string{}, Secret: map[string]string{}}
			}
		}
		config, specInput, artifactTrace, artifactMissing, e = project(ctx, svc, ns, profile, specInput, config, version, pack)
		if e != nil {
			return nil, nil, e
		}
		for _, row := range artifactMissing {
			gaps = append(gaps, "制品引用 · "+store.String(row["key"]))
		}
	} else if t.Bound && !t.Native && specInput["mode"] != "image_only" {
		if e = s.addCCEPackage(ctx, svc, ns, config); e != nil {
			return nil, nil, e
		}
	}
	if len(gaps) > 0 {
		return nil, store.Row{"missing_fields": artifactMissing, "config_artifact_version_id": svc["config_artifact_version_id"], "missing": gaps, "config_hash": store.Digest(config), "profile_version": p["version"], "workload_template_version_id": version["id"]}, invalid(strings.Join(gaps, "、") + " 待补充")
	}
	spec, err := fileMounts(specInput, config)
	if err != nil {
		return nil, nil, err
	}
	spec, profile, e = s.structuralParams(ctx, svc, ns, spec, profile)
	if e != nil {
		return nil, nil, e
	}
	var workTemplate *delivery.WorkloadTemplate
	if !legacyBuiltin(version) {
		workTemplate, e = delivery.DecodeWorkloadTemplate(version["definition"])
		if e != nil {
			return nil, nil, invalid(e.Error())
		}
		spec, e = workTemplate.SelectObjects(spec, config, store.Object(svc["workload_parameters"]))
		if e != nil {
			return nil, nil, invalid(e.Error())
		}
	}
	var ingressPins []any
	ingressEnabled := store.Bool(store.Object(spec["ingress"])["enabled"])
	isLoadBalancer := strings.EqualFold(store.String(store.Object(spec["service"])["type"]), "LoadBalancer")
	if ingressEnabled || isLoadBalancer {
		entry, pins, err := s.ingressEntry(ctx, svc, ns, p)
		if err != nil {
			return nil, nil, err
		}
		if ingressEnabled && store.Bool(version["builtin"]) && entry == nil && store.String(profile["ingress_class"]) == "" {
			return nil, nil, invalid("启用 Ingress 前请绑定 ELB 或设置 IngressClass")
		}
		if entry != nil {
			profile["ingress_entry"] = entry
			ingressPins = pins
		}
		if ingressEnabled && store.String(store.Object(spec["ingress"])["host"]) == "" {
			store.Object(spec["ingress"])["host"] = strings.NewReplacer("{base}", store.String(svc["name"]), "{namespace}", store.String(ns["name"])).Replace(store.String(profile["host"]))
		}
	}
	if store.Bool(version["builtin"]) {
		if err := checkNamespaceSpec(spec, profile, store.Object(ns["policy_json"]), store.String(ns["name"])); err != nil {
			return nil, nil, err
		}
	}
	renderInput := delivery.RenderInput{ServiceID: store.Int(svc["id"]), RevisionID: store.Int(svc["current_revision_id"]), DeploymentID: deploymentID, Name: store.String(svc["name"]), Namespace: store.String(ns["name"]), Image: image, AppID: appID, TLS: tlsEnabled, Spec: spec, Profile: profile, Config: config}
	if workTemplate != nil {
		renderInput.PreStopAction = workTemplate.PreStopAction
	}
	generated, e := delivery.Render(renderInput)
	if e != nil {
		return nil, nil, invalid(e.Error())
	}

	objects, e := s.applyWorkloadDefinition(ctx, store.Int(ns["environment_id"]), version, workTemplate, renderInput, svc, generated, store.Object(ns["policy_json"]))
	if e != nil {
		return nil, store.Row{"workload_template_version_id": version["id"], "config_hash": store.Digest(config)}, e
	}
	if trace, ok := ctx.Value(manifestSourceKey{}).(delivery.WorkloadSources); ok {
		addIngressSources(trace, objects, ingressPins)
		addArtifactSources(trace, generated, objects, artifactTrace)
	}
	if e == nil && store.Bool(spec["native_origin"]) {
		objects, e = s.nativeObjects(ctx, svc, objects, image)
	}
	if e == nil {
		trace, _ := ctx.Value(manifestSourceKey{}).(delivery.WorkloadSources)
		renderInput.Profile = delivery.Merge(delivery.Defaults.Profile, renderInput.Profile)
		e = enforceRuntimeConfiguration(renderInput, objects, trace)
		if e == nil {
			e = reconcileWorkloadLinks(renderInput, objects, trace)
		}
		if out, ok := ctx.Value(manifestConditionsKey{}).(*[]contracts.WorkloadObjectCondition); ok && e == nil {
			*out = workloadObjectConditions(renderInput, workTemplate, objects)
		}
		finalizeFieldSources(trace, objects)
	}
	inputs := store.Row{"service_id": svc["id"], "revision_id": svc["current_revision_id"], "profile_version": p["version"], "config_policy": delivery.ConfigPolicy, "config_hash": store.Digest(config), "ingress_resources": ingressPins}
	if len(configWarnings) > 0 {
		inputs["config_warnings"] = configWarnings
	}
	if configPack != nil {
		inputs["config_artifact"] = config["artifact"]
		inputs["config_artifact_version_id"] = svc["config_artifact_version_id"]
		inputs["runtime_sources"] = store.Object(svc["artifact_runtime_sources"])
	}
	if store.Int(version["id"]) > 1 {
		inputs["workload_template_version_id"] = version["id"]
		inputs["workload_template_number"] = version["number"]
		inputs["workload_template_name"] = version["name"]
	}
	if e == nil && t.Bound {
		pins, err := s.serviceBindingPins(ctx, t.Service)
		if err != nil {
			return nil, nil, err
		}
		inputs["bound_resources"] = pins
		certs, err := s.effectiveCerts(ctx, t)
		if err != nil {
			return nil, nil, err
		}
		inputs["certificate_refs"] = certs
		inputs["unit_version"] = svc["unit_version"]
		inputs["template_version"] = store.Object(store.Object(profile["applications"])[store.String(t.App)])["version"]
	}
	return objects, inputs, e
}
func (s *Server) structuralParams(ctx context.Context, svc, ns, spec, profile store.Row) (store.Row, store.Row, error) {
	spec = store.Clone(spec)
	profile = delivery.Merge(delivery.Defaults.Profile, profile)
	rows, env, e := s.environmentLayers(ctx, "parameters", store.Int(ns["id"]), store.Int(svc["project_id"]), store.Int(svc["id"]))
	if e != nil {
		return nil, nil, e
	}
	fields, e := s.resolvedFields(ctx, env, store.Int(svc["id"]), "structure")
	if e == nil {
		e = applyCatalogParameters(fields, spec, false)
	}
	if e != nil {
		return nil, nil, e
	}
	enabled := false
	for _, r := range rows {
		if r["scope_type"] == "service" {
			enabled = store.Bool(r["inherit_enabled"])
		}
	}
	// Environment units take structural parameters from the environment catalog only (D-07).
	if store.Bool(svc["environment_bound"]) {
		enabled = false
	}
	if !enabled {
		return spec, profile, s.applyWorkspaceSpecs(ctx, env, store.Int(svc["id"]), spec, profile)
	}
	sort.Slice(rows, func(i, j int) bool {
		return delivery.ScopeOrder[store.String(rows[i]["scope_type"])] < delivery.ScopeOrder[store.String(rows[j]["scope_type"])]
	})
	index := map[string]store.Row{}
	for _, f := range delivery.Parameters {
		index[store.String(f["key"])] = f
	}
	locked := map[string]bool{}
	for _, r := range rows {
		for _, raw := range store.Array(r["entries"]) {
			entry := store.Object(raw)
			key := store.String(entry["key"])
			if locked[key] {
				continue
			}
			f, ok := index[key]
			if !ok {
				return nil, nil, invalid("未知结构参数")
			}
			for _, target := range store.Strings(f["targets"]) {
				parts := strings.SplitN(target, ":", 2)
				if len(parts) != 2 {
					continue
				}
				root := spec
				if parts[0] == "profile" {
					root = profile
				}
				setPath(root, strings.Split(parts[1], "."), entry["value"])
			}
			locked[key] = store.Bool(entry["locked"])
		}
	}
	// An explicit edit in the environment workspace supersedes the previously saved unit specification.
	if err := applyCatalogParameters(fields, spec, true); err != nil {
		return nil, nil, err
	}
	return spec, profile, s.applyWorkspaceSpecs(ctx, env, store.Int(svc["id"]), spec, profile)
}
func setPath(root store.Row, path []string, value any) { setNode(root, path, value) }
func setNode(node any, path []string, value any) any {
	if len(path) == 0 {
		return value
	}
	switch current := node.(type) {
	case []any:
		index, err := strconv.Atoi(path[0])
		if err == nil && index >= 0 && index < len(current) {
			current[index] = setNode(current[index], path[1:], value)
		}
		return current
	default:
		m := store.Object(current)
		m[path[0]] = setNode(m[path[0]], path[1:], value)
		return m
	}
}

func redactObjects(objects []store.Row) []store.Row {
	out := []store.Row{}
	for _, obj := range objects {
		x := store.Clone(obj)
		if entries := store.Object(x["x-swr-secret-entries"]); len(entries) > 0 {
			data := store.Row{}
			for k := range entries {
				data[k] = "<敏感值，发布时注入>"
			}
			x["data"] = data
		}
		delete(x, "x-swr-secret-entries")
		delete(x, "x-swr-native-object")
		delete(x, "x-swr-image-only")
		delete(x, "x-swr-role")
		var srv Server
		_ = srv.expandNativeEnv(x, true)
		_ = srv.expandNativeConfig(x, true)
		if x["kind"] == "Secret" {
			data := store.Object(x["data"])
			for k := range data {
				data[k] = "<敏感值，发布时注入>"
			}
			if strData := store.Object(x["stringData"]); len(strData) > 0 {
				for k := range strData {
					strData[k] = "<敏感值，发布时注入>"
				}
			}
		}
		out = append(out, x)
	}
	return out
}
func (s *Server) materialize(ctx context.Context, obj store.Row) (store.Row, error) {
	out := store.Clone(obj)
	delete(out, "x-swr-role")
	if err := s.expandNativeEnv(out, false); err != nil {
		return nil, err
	}
	if err := s.expandNativeConfig(out, false); err != nil {
		return nil, err
	}
	if out["kind"] == "Secret" {
		entries := store.Object(out["x-swr-secret-entries"])
		data := store.Row{}
		for key, v := range entries {
			entry := store.Object(v)
			value, e := s.secretValue(ctx, entry)
			if e != nil {
				return nil, e
			}
			if store.String(entry["encoding"]) == "base64" || store.Int(entry["certificate_id"]) > 0 {
				if _, e = base64.StdEncoding.DecodeString(value); e != nil {
					return nil, invalid("敏感文件编码无效")
				}
				data[key] = value
			} else {
				data[key] = base64.StdEncoding.EncodeToString([]byte(value))
			}
		}
		if len(entries) > 0 || out["data"] == nil {
			out["data"] = data
		}
		delete(out, "x-swr-secret-entries")
	}
	return out, nil
}
func redactRuntime(r store.Row) {
	redactProbe := func(probe store.Row) {
		if probe == nil {
			return
		}
		if execObj := store.Object(probe["exec"]); len(execObj) > 0 {
			delete(execObj, "command")
		}
		if httpGet := store.Object(probe["httpGet"]); len(httpGet) > 0 {
			for _, raw := range store.Array(httpGet["httpHeaders"]) {
				hdr := store.Object(raw)
				if _, ok := hdr["value"]; ok {
					hdr["value"] = "〈已隐藏〉"
				}
			}
		}
	}
	redactPod := func(pod store.Row) {
		for _, group := range []string{"containers", "initContainers", "ephemeralContainers"} {
			for _, raw := range store.Array(pod[group]) {
				container := store.Object(raw)
				for _, v := range store.Array(container["env"]) {
					env := store.Object(v)
					if _, ok := env["value"]; ok {
						env["value"] = "〈已隐藏〉"
					}
				}
				delete(container, "args")
				delete(container, "command")
				for _, pk := range []string{"livenessProbe", "readinessProbe", "startupProbe"} {
					redactProbe(store.Object(container[pk]))
				}
				if lifecycle := store.Object(container["lifecycle"]); len(lifecycle) > 0 {
					for _, hk := range []string{"postStart", "preStop"} {
						redactProbe(store.Object(lifecycle[hk]))
					}
				}
			}
		}
	}
	work := store.Object(r["deployment"])
	delete(store.Object(work["metadata"]), "annotations")
	delete(store.Object(store.Object(store.Object(work["spec"])["template"])["metadata"]), "annotations")
	redactPod(podSpec(work))
	for _, raw := range store.Array(r["pods"]) {
		pod := store.Object(raw)
		delete(store.Object(pod["metadata"]), "annotations")
		redactPod(store.Object(pod["spec"]))
	}
	for _, group := range []string{"services", "ingresses"} {
		for _, raw := range store.Array(r[group]) {
			delete(store.Object(store.Object(raw)["metadata"]), "annotations")
		}
	}
}
func selectorMatchesLabels(selector, labels store.Row) bool {
	if len(selector) == 0 || len(labels) == 0 {
		return false
	}
	for k, v := range selector {
		if store.String(labels[k]) != store.String(v) {
			return false
		}
	}
	return true
}

func ingressReferencesServices(ing store.Row, serviceNames map[string]bool) bool {
	spec := store.Object(ing["spec"])
	if def := store.Object(store.Object(spec["defaultBackend"])["service"]); serviceNames[store.String(def["name"])] {
		return true
	}
	for _, rawRule := range store.Array(spec["rules"]) {
		httpSpec := store.Object(store.Object(rawRule)["http"])
		for _, rawPath := range store.Array(httpSpec["paths"]) {
			svc := store.Object(store.Object(store.Object(rawPath)["backend"])["service"])
			if serviceNames[store.String(svc["name"])] {
				return true
			}
		}
	}
	return false
}

func (s *Server) runtime(ctx context.Context, svc store.Row, statusOnly bool) (store.Row, error) {
	ns, e := s.get(ctx, "namespaces", store.Int(svc["namespace_id"]))
	if e != nil {
		return nil, e
	}
	k, e := s.kubeForNamespace(ctx, ns)
	if e != nil {
		return nil, runtimeReadError("集群连接", e)
	}
	name := store.String(svc["name"]) + "-app"
	spec := store.Object(svc["spec"])
	kind := delivery.WorkloadKind(spec)
	ownedServices := map[string]bool{}
	ownedIngresses := map[string]bool{}
	if spec["mode"] == "image_only" {
		name = store.String(store.Object(spec["target"])["name"])
	} else {
		p, err := s.DB.One(ctx, "SELECT profile FROM environment_profiles WHERE namespace_id=$1", ns["id"])
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		names := delivery.ObjectNames(delivery.RenderInput{Name: store.String(svc["name"]), Namespace: store.String(ns["name"]), Spec: spec, Profile: delivery.Merge(delivery.Defaults.Profile, store.Object(p["profile"]))})
		name = store.String(names["deployment"])
		var rows []store.Row
		if activeID := store.Int(svc["active_deployment_id"]); activeID > 0 {
			rows, err = s.DB.Query(ctx, "SELECT objects FROM deployment_manifests WHERE deployment_id=$1 LIMIT 1", activeID)
		}
		if err == nil && len(rows) == 0 {
			rows, err = s.DB.Query(ctx, "SELECT m.objects FROM deployment_manifests m JOIN deployments d ON d.id=m.deployment_id WHERE d.service_id=$1 AND d.status='success' ORDER BY d.id DESC LIMIT 1", svc["id"])
		}
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			for _, v := range store.Array(rows[0]["objects"]) {
				o := store.Object(v)
				objName := store.String(store.Object(o["metadata"])["name"])
				switch o["kind"] {
				case "Service":
					if objName != "" {
						ownedServices[objName] = true
					}
				case "Ingress":
					if objName != "" {
						ownedIngresses[objName] = true
					}
				default:
					if delivery.IsWorkload(o["kind"]) {
						kind = store.String(o["kind"])
						name = objName
					}
				}
			}
		}
	}
	namespace := url.PathEscape(store.String(ns["name"]))
	path, err := delivery.ObjectPath(store.Row{"kind": kind, "metadata": store.Row{"namespace": ns["name"], "name": name}})
	if err != nil {
		return nil, err
	}
	dep, e := k.Do(ctx, "GET", path, nil)
	if e != nil {
		var upstream *delivery.KubeError
		if errors.As(e, &upstream) && upstream.Status == 404 {
			return nil, fail(404, "RUNTIME_NOT_FOUND", fmt.Sprintf("命名空间 %s 中未找到 %s/%s，请核对发布记录和目标对象名称", ns["name"], kind, name))
		}
		return nil, runtimeReadError("工作负载", e)
	}
	if uid := store.String(store.Object(spec["target"])["uid"]); spec["mode"] == "image_only" && uid != "" && uid != store.String(store.Object(dep["metadata"])["uid"]) {
		return nil, fail(409, "RUNTIME_TARGET_CHANGED", "同名工作负载已经重建，请核对登记的对象 UID")
	}
	out := store.Row{"deployment": dep, "namespace": ns["name"], "access_points": []any{}}
	type listRead struct {
		key, label, path string
		items            []any
		err              error
	}
	selector := runtimeSelector(store.Object(store.Object(dep["spec"])["selector"]))
	reads := []listRead{
		{key: "events", label: "工作负载事件", path: "/api/v1/namespaces/" + namespace + "/events?fieldSelector=" + url.QueryEscape("involvedObject.name="+name+",involvedObject.kind="+kind)},
	}
	if selector != "" {
		reads = append(reads, listRead{key: "pods", label: "Pod 列表", path: "/api/v1/namespaces/" + namespace + "/pods?labelSelector=" + url.QueryEscape(selector)})
	} else {
		out["pods"], out["pods_error"] = []any{}, "工作负载缺少可用的 Pod 选择器"
	}
	if !statusOnly {
		reads = append(reads,
			listRead{key: "services", label: "Service 列表", path: "/api/v1/namespaces/" + namespace + "/services"},
			listRead{key: "ingresses", label: "Ingress 列表", path: "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/ingresses"},
		)
	}
	var wg sync.WaitGroup
	for i := range reads {
		read := &reads[i]
		wg.Go(func() {
			row, err := k.Do(ctx, "GET", read.path, nil)
			read.err = err
			read.items = store.Array(row["items"])
		})
	}
	wg.Wait()
	for _, read := range reads {
		out[read.key] = read.items
		if read.err != nil {
			problem := runtimeReadError(read.label, read.err)
			if read.key == "pods" && !statusOnly {
				return nil, problem
			}
			out[read.key+"_error"] = problem.Error()
		}
	}
	// Always merge Pod events belonging to this workload's pods so image pull / scheduling / OOM events are visible in both status and full views.
	podNames := map[string]bool{}
	for _, raw := range store.Array(out["pods"]) {
		if pName := store.String(store.Object(store.Object(raw)["metadata"])["name"]); pName != "" {
			podNames[pName] = true
		}
	}
	if len(podNames) > 0 {
		merged := append([]any{}, store.Array(out["events"])...)
		for _, raw := range workloadPodEvents(ctx, k, namespace, podNames) {
			ev := store.Object(raw)
			involved := store.Object(ev["involvedObject"])
			if podNames[store.String(involved["name"])] {
				merged = append(merged, raw)
			}
		}
		out["events"] = merged
	}
	if !statusOnly {
		// Narrow namespace Services & Ingresses to objects owned by or routing to this workload.
		podLabels := store.Object(store.Object(store.Object(dep["spec"])["template"])["metadata"])
		podLabels = store.Object(podLabels["labels"])
		matchedServices := map[string]bool{}
		for k := range ownedServices {
			matchedServices[k] = true
		}
		accessPoints := []any{}
		if rawServices := store.Array(out["services"]); len(rawServices) > 0 && (len(ownedServices) > 0 || len(podLabels) > 0) {
			filtered := make([]any, 0, len(rawServices))
			for _, raw := range rawServices {
				item := store.Object(raw)
				sName := store.String(store.Object(item["metadata"])["name"])
				svcSpec := store.Object(item["spec"])
				svcSel := store.Object(svcSpec["selector"])
				if ownedServices[sName] || selectorMatchesLabels(svcSel, podLabels) {
					matchedServices[sName] = true
					filtered = append(filtered, raw)
					for _, p := range store.Array(svcSpec["ports"]) {
						pm := store.Object(p)
						accessPoints = append(accessPoints, store.Row{
							"kind":   "Service",
							"name":   sName,
							"type":   store.String(svcSpec["type"]),
							"target": fmt.Sprintf("%s.%s.svc:%s", sName, ns["name"], store.String(pm["port"])),
						})
					}
				}
			}
			out["services"] = filtered
		}
		if rawIngresses := store.Array(out["ingresses"]); len(rawIngresses) > 0 && (len(ownedIngresses) > 0 || len(matchedServices) > 0) {
			filtered := make([]any, 0, len(rawIngresses))
			for _, raw := range rawIngresses {
				item := store.Object(raw)
				iName := store.String(store.Object(item["metadata"])["name"])
				if ownedIngresses[iName] || ingressReferencesServices(item, matchedServices) {
					filtered = append(filtered, raw)
					for _, r := range store.Array(store.Object(item["spec"])["rules"]) {
						rm := store.Object(r)
						host := store.String(rm["host"])
						for _, p := range store.Array(store.Object(rm["http"])["paths"]) {
							pathStr := store.String(store.Object(p)["path"])
							if host != "" {
								accessPoints = append(accessPoints, store.Row{"kind": "Ingress", "name": iName, "target": host + pathStr})
							}
						}
					}
				}
			}
			out["ingresses"] = filtered
		}
		out["access_points"] = accessPoints
	}
	return out, nil
}
func (s *Server) bindingRoutes() {
	s.Handle("GET", "/api/services/{id}/bindings", "authenticated", false, false, func(q *Request) (any, error) {
		svc, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, svc, "view") {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT b.*,r.name,r.type,r.parent_id,p.name AS parent_name,v.number AS version FROM service_resource_bindings b JOIN resources r ON r.id=b.resource_id LEFT JOIN resources p ON p.id=r.parent_id LEFT JOIN resource_versions v ON v.id=r.current_version_id WHERE b.service_id=$1 AND r.deleted_at IS NULL ORDER BY b.resource_type,b.resource_order,r.id", q.ID())
		if e != nil {
			return nil, e
		}
		deps, e := s.DB.Query(q.Context(), `SELECT b.resource_id,d.name,d.scope_type,d.scope_id FROM service_resource_bindings b JOIN resource_dependencies rel ON rel.resource_id=b.resource_id JOIN resources d ON d.id=rel.dependency_id WHERE b.service_id=$1 AND d.deleted_at IS NULL ORDER BY d.id`, q.ID())
		if e != nil {
			return nil, e
		}
		names := map[int64][]string{}
		for _, dep := range deps {
			if s.resourceAllowed(q, dep, false) {
				id := store.Int(dep["resource_id"])
				names[id] = append(names[id], store.String(dep["name"]))
			}
		}
		for _, r := range rows {
			r["dependency_names"] = names[store.Int(r["resource_id"])]
		}
		return page(q, rows), nil
	})
	s.Handle("POST", "/api/services/{id}/bindings", "service.config", false, false, func(q *Request) (any, error) {
		svc, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, svc, "service.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		if store.Bool(svc["environment_bound"]) {
			return s.legacyUnitPin(q, svc, m, false)
		}
		res, e := s.resource(q.Context(), store.Int(m["resource_id"]))
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, res, false) {
			return nil, missing()
		}
		ns, e := s.get(q.Context(), "namespaces", store.Int(svc["namespace_id"]))
		if e != nil {
			return nil, e
		}
		scope := store.String(res["scope_type"])
		if scope == "environment" && store.Int(res["scope_id"]) != store.Int(ns["environment_id"]) || scope == "namespace" && store.Int(res["scope_id"]) != store.Int(ns["id"]) {
			return nil, invalid("不能绑定其他环境的资源")
		}
		alias := store.String(m["alias"])
		if alias != "" && !regexpAlias(alias) {
			return nil, invalid("别名必须使用大写字母、数字与下划线")
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if _, err := store.One(q.Context(), tx, "SELECT id FROM resources WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", res["id"]); err != nil {
				return err
			}
			ns, err := store.One(q.Context(), tx, "SELECT n.id,n.environment_id FROM namespaces n JOIN services svc ON svc.namespace_id=n.id WHERE svc.id=$1 AND svc.deleted_at IS NULL AND n.deleted_at IS NULL FOR UPDATE OF n", q.ID())
			if err != nil {
				return err
			}
			if !resourceWithin(res, store.Int(ns["environment_id"]), store.Int(ns["id"])) {
				return conflict("服务目标或资源范围已变更")
			}
			// The parent chain must stay inside the environment; the binding names the resource and reads it live.
			if _, err = catalogChain(q.Context(), tx, res, store.Int(ns["environment_id"])); err != nil {
				return err
			}
			_, err = tx.ExecContext(q.Context(), "INSERT INTO service_resource_bindings(service_id,resource_id,alias,created_by,created_at) VALUES($1,$2,$3,$4,CURRENT_TIMESTAMP)", q.ID(), res["id"], alias, q.User.ID())
			return err
		})
		if e != nil {
			return nil, e
		}
		q.Audit("service.resource.bind", q.ID())
		return store.Row{"ok": e == nil}, e
	})
	s.Handle("DELETE", "/api/services/{id}/bindings/{resource_id}", "service.config", false, false, func(q *Request) (any, error) {
		svc, e := s.service(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.serviceAllowed(q, svc, "service.config") {
			return nil, forbidden()
		}
		if store.Bool(svc["environment_bound"]) {
			return s.legacyUnitPin(q, svc, store.Row{"resource_id": routeID(q, "resource_id")}, true)
		}
		rid := routeID(q, "resource_id")
		if rid <= 0 {
			return nil, invalid("资源编号无效")
		}
		result, e := s.DB.Exec(q.Context(), "DELETE FROM service_resource_bindings WHERE service_id=$1 AND resource_id=$2", q.ID(), rid)
		if e != nil {
			return nil, e
		}
		// Unbinding a resource that is not bound is not a change; it is neither reported as done nor audited.
		if n, err := result.RowsAffected(); err == nil && n == 0 {
			return nil, missing()
		}
		q.Audit("service.resource.unbind", q.ID())
		return nil, nil
	})
}
func regexpAlias(s string) bool {
	if len(s) > 63 {
		return false
	}
	for i, r := range s {
		if !(r >= 'A' && r <= 'Z' || i > 0 && (r >= '0' && r <= '9' || r == '_')) {
			return false
		}
	}
	return true
}

var _ = fmt.Sprint

// serviceBuildCandidates 列出可发布的成功构建：本环境构建在前（scope=current），其他环境构建在后（scope=other），
// 并给出构建环境、仓库与镜像组织，供发布弹窗分组展示（DESIGN §3.3、D-05）。数据库分页，不全量加载。
func (s *Server) serviceBuildCandidates(q *Request, svc store.Row) (any, error) {
	ctx := q.Context()
	limit, offset := pagination(q)
	envID := store.Int(svc["environment_id"])
	var envRegistry int64
	if envID > 0 {
		rows, err := s.DB.Query(ctx, "SELECT target_id FROM environment_selections WHERE environment_id=$1 AND requirement='swr'", envID)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			envRegistry = store.Int(rows[0]["target_id"])
		}
	}
	const current = `(CASE WHEN ($2>0 AND j.environment_id=$2) OR ($2>0 AND j.environment_id IS NULL AND $3>0 AND j.registry_id=$3) THEN 0 ELSE 1 END)`
	rows, err := s.DB.Query(ctx, `SELECT j.id,j.image,j.digest,j.new_tag,j.status,j.created_at,j.build_profile,j.platform,
		j.environment_id,j.environment_name,j.registry_id,j.target_registry_name,`+current+` AS scope_rank
		FROM jobs j WHERE j.app_id=$1 AND j.status='success' ORDER BY scope_rank,j.id DESC LIMIT $4 OFFSET $5`,
		svc["app_id"], envID, envRegistry, limit, offset)
	if err != nil {
		return nil, err
	}
	count, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM jobs WHERE app_id=$1 AND status='success'", svc["app_id"])
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		row["scope"] = "other"
		if store.Int(row["scope_rank"]) == 0 {
			row["scope"] = "current"
		}
		delete(row, "scope_rank")
		if _, org, repo, _ := parseContainerImage(store.String(row["image"])); org != "" {
			row["organization"], row["repository"] = org, repo
		}
	}
	return store.Row{"items": rows, "total": store.Int(count["n"]), "environment_id": envID}, nil
}

// workloadPodEvents reads the events of the workload's Pods. A few Pods are queried by name, so a busy shared
// namespace never sends all of its events; beyond that the namespace's Pod events are read once, capped at 500.
func workloadPodEvents(ctx context.Context, k *delivery.KubeClient, namespace string, pods map[string]bool) []any {
	base := "/api/v1/namespaces/" + namespace + "/events?fieldSelector="
	if len(pods) > 20 {
		row, err := k.Do(ctx, "GET", base+url.QueryEscape("involvedObject.kind=Pod")+"&limit=500", nil)
		if err != nil {
			return nil
		}
		return store.Array(row["items"])
	}
	names := make([]string, 0, len(pods))
	for name := range pods {
		names = append(names, name)
	}
	sort.Strings(names)
	results := make([][]any, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, name := range names {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			row, err := k.Do(ctx, "GET", base+url.QueryEscape("involvedObject.kind=Pod,involvedObject.name="+name), nil)
			if err == nil {
				results[i] = store.Array(row["items"])
			}
		})
	}
	wg.Wait()
	out := []any{}
	for _, items := range results {
		out = append(out, items...)
	}
	return out
}
