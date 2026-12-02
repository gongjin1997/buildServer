package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var envCode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

func formatEnvironmentView(q *Request, r store.Row, ns []store.Row) store.Row {
	out := store.Clone(r)
	delete(out, "create_hash")
	delete(out, "create_key")
	for _, k := range []string{"ingress", "required_resources"} {
		if k == "required_resources" {
			out[k] = store.Array(out[k])
		} else {
			out[k] = store.Object(out[k])
		}
	}
	visible := []store.Row{}
	for _, n := range ns {
		if q.User.Can("environment.config") || q.User.In("namespace", store.Int(n["id"]), "namespace.view") {
			visible = append(visible, store.Row{"id": n["id"], "name": n["name"], "cluster_id": n["cluster_id"], "tier": n["tier"]})
		}
	}
	out["namespaces"] = visible
	out["namespace_count"] = len(visible)
	return out
}

func (s *Server) environmentView(q *Request, r store.Row) (store.Row, error) {
	ns, e := s.DB.Query(q.Context(), "SELECT id,name,cluster_id,tier FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL ORDER BY id", r["id"])
	if e != nil {
		return nil, e
	}
	return formatEnvironmentView(q, r, ns), nil
}
func (s *Server) environmentRoutes() {
	s.environmentNamespaceRoutes()
	s.Handle("GET", "/api/environments", "authenticated", false, false, func(q *Request) (any, error) {
		order := "id DESC"
		switch q.R.URL.Query().Get("sort") {
		case "stage":
			order = "CASE tier WHEN 'dev' THEN 1 WHEN 'test' THEN 2 WHEN 'prod' THEN 3 WHEN 'staging' THEN 4 ELSE 5 END, LOWER(name), id"
		case "name":
			order = "LOWER(name), id"
		case "updated":
			order = "updated_at DESC, id DESC"
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM environments WHERE deleted_at IS NULL ORDER BY "+order)
		if e != nil {
			return nil, e
		}
		allNamespaces, e := s.DB.Query(q.Context(), "SELECT id,name,cluster_id,tier,environment_id FROM namespaces WHERE environment_id IS NOT NULL AND deleted_at IS NULL ORDER BY id")
		if e != nil {
			return nil, e
		}
		nsByEnv := map[int64][]store.Row{}
		envHasVisibleNS := map[int64]bool{}
		allVisible := globalEnvironmentVisible(q.User)
		for _, n := range allNamespaces {
			eid := store.Int(n["environment_id"])
			nsByEnv[eid] = append(nsByEnv[eid], n)
			if !allVisible && q.User.In("namespace", store.Int(n["id"]), "namespace.view") {
				envHasVisibleNS[eid] = true
			}
		}
		// The environment directory is a management page: administrators also see how many units each environment holds,
		// how many still wait for online verification, and when it last released.
		units, releases := map[int64]store.Row{}, map[int64]any{}
		if q.User.Can("platform.admin") {
			rows, e := s.DB.Query(q.Context(), `SELECT n.environment_id,COUNT(*) AS units,SUM(CASE WHEN s.lifecycle_mode='draft' THEN 1 ELSE 0 END) AS drafts
				FROM services s JOIN namespaces n ON n.id=s.namespace_id AND n.deleted_at IS NULL
				WHERE s.deleted_at IS NULL AND n.environment_id IS NOT NULL GROUP BY n.environment_id`)
			if e != nil {
				return nil, e
			}
			for _, r := range rows {
				units[store.Int(r["environment_id"])] = r
			}
			last, e := s.DB.Query(q.Context(), `SELECT n.environment_id,MAX(d.created_at) AS last_release_at FROM deployments d
				JOIN namespaces n ON n.id=d.namespace_id WHERE n.environment_id IS NOT NULL GROUP BY n.environment_id`)
			if e != nil {
				return nil, e
			}
			for _, r := range last {
				releases[store.Int(r["environment_id"])] = r["last_release_at"]
			}
		}
		out := []store.Row{}
		needle := strings.ToLower(q.R.URL.Query().Get("q"))
		tier := q.R.URL.Query().Get("tier")
		for _, r := range rows {
			eid := store.Int(r["id"])
			if !allVisible && !envHasVisibleNS[eid] {
				continue
			}
			if needle != "" && !strings.Contains(strings.ToLower(store.String(r["name"])+store.String(r["code"])), needle) {
				continue
			}
			if tier != "" && tier != store.String(r["tier"]) {
				continue
			}
			view := formatEnvironmentView(q, r, nsByEnv[eid])
			if q.User.Can("platform.admin") {
				view["unit_count"], view["draft_unit_count"] = store.Int(units[eid]["units"]), store.Int(units[eid]["drafts"])
				view["last_release_at"] = releases[eid]
			}
			out = append(out, view)
		}
		return page(q, out), nil
	})
	s.Handle("GET", "/api/environments/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.get(q.Context(), "environments", q.ID())
		if e != nil {
			return nil, e
		}
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		return s.environmentView(q, r)
	})
	s.Handle("POST", "/api/environments/preview", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		return s.environmentPlan(q, m)
	})
	s.Handle("POST", "/api/environments", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		if key := q.R.Header.Get("Idempotency-Key"); key != "" {
			existing, err := s.DB.Query(q.Context(), "SELECT * FROM environments WHERE created_by=$1 AND create_key=$2", q.User.ID(), key)
			if err != nil {
				return nil, err
			}
			if len(existing) > 0 {
				if existing[0]["create_hash"] != store.Digest(m) || existing[0]["deleted_at"] != nil {
					return nil, conflict("请求标识已使用")
				}
				return s.environmentView(q, existing[0])
			}
		}
		plan, e := s.environmentPlan(q, m)
		if e != nil {
			return nil, e
		}
		fields := store.Object(plan["environment"])
		fields["isolation_status"] = "ready"
		key := q.R.Header.Get("Idempotency-Key")
		if key != "" {
			if len(key) < 8 || len(key) > 128 {
				return nil, invalid("创建请求标识无效")
			}
			fields["create_key"] = key
			fields["create_hash"] = store.Digest(m)
		}
		fields["created_at"] = now()
		fields["updated_at"] = now()
		fields["created_by"] = q.User.ID()
		fields["updated_by"] = q.User.ID()
		var id int64
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			var e error
			if key != "" {
				if _, e = tx.ExecContext(q.Context(), "LOCK TABLE environments IN SHARE ROW EXCLUSIVE MODE"); e != nil {
					return e
				}
				existing, e := store.Query(q.Context(), tx, "SELECT id,create_hash,deleted_at FROM environments WHERE created_by=$1 AND create_key=$2", q.User.ID(), key)
				if e != nil {
					return e
				}
				if len(existing) > 0 {
					if existing[0]["create_hash"] != fields["create_hash"] || existing[0]["deleted_at"] != nil {
						return conflict("请求标识已使用")
					}
					id = store.Int(existing[0]["id"])
					return nil
				}
			}
			id, e = store.Insert(q.Context(), tx, "environments", fields)
			if e != nil {
				return e
			}
			fields["id"] = id
			if err := seedCatalog(q.Context(), tx, fields); err != nil {
				return err
			}
			if p := store.Int(m["preset_id"]); p > 0 {
				if err := s.applyPresetTx(q.Context(), tx, q.User.ID(), id, p, store.Int(m["preset_version"])); err != nil {
					return err
				}
			}
			if err := seedResourceSlots(q.Context(), tx, id); err != nil {
				return err
			}
			if m["selections"] != nil || m["entries"] != nil {
				return s.saveEnvironmentRequest(q, tx, id, m, store.Object(plan["readiness"]))
			}
			return nil
		})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.create", id)
		r, e := s.get(q.Context(), "environments", id)
		if e != nil {
			return nil, e
		}
		return s.environmentView(q, r)
	})
	s.Handle("PUT", "/api/environments/{id}", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		old, e := s.get(q.Context(), "environments", q.ID())
		if e != nil {
			return nil, e
		}
		version := store.Int(m["base_version"])
		if version == 0 {
			version = store.Int(m["version"])
		}
		if version != store.Int(old["version"]) {
			return nil, conflict("环境已变更，请刷新后重试")
		}
		name, e := required(m, "name", 100)
		if e != nil {
			return nil, e
		}
		tier := store.String(m["tier"])
		if !q.User.InTier("environment", q.ID(), "environment.config", tier) {
			return nil, forbidden()
		}
		if !validTier(tier) && !(tier == "staging" && old["tier"] == tier) {
			return nil, invalid("环境级别无效")
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			locked, err := store.One(q.Context(), tx, "SELECT tier FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
			if err != nil {
				return err
			}
			if !q.User.InTier("environment", q.ID(), "environment.config", locked["tier"]) {
				return forbidden()
			}
			if locked["tier"] != tier {
				if err = s.validateEnvironmentTargets(q.Context(), tx, q.ID(), tier); err != nil {
					return err
				}
			}
			erp := store.Row{"tier": tier}
			if e = s.environmentERPFields(q.Context(), tx, erp, m, old); e != nil {
				return e
			}
			arch, slice, dockerEnv, deliveryProfile, e := environmentDeliveryFields(m, old)
			if e != nil {
				return e
			}
			description, region, platform, e := environmentProfileFields(m, old)
			if e != nil {
				return e
			}
			res, e := tx.ExecContext(q.Context(), "UPDATE environments SET name=$1,tier=$2,description=$3,region=$4,platform=$5,erp_base_image=$6,erp_base_registry_id=$7,arch=$8,slice=$9,docker_env=$10,config_delivery_profile=$11,version=version+1,updated_at=CURRENT_TIMESTAMP,updated_by=$12 WHERE id=$13 AND version=$14", name, tier, description, region, platform, erp["erp_base_image"], erp["erp_base_registry_id"], arch, slice, dockerEnv, deliveryProfile, q.User.ID(), q.ID(), version)
			if e != nil {
				return e
			}
			n, _ := res.RowsAffected()
			if n == 0 {
				return conflict("环境已变更，请刷新后重试")
			}
			if locked["tier"] != tier {
				_, e = tx.ExecContext(q.Context(), "UPDATE namespaces SET tier=$1,updated_at=CURRENT_TIMESTAMP WHERE environment_id=$2 AND deleted_at IS NULL", tier, q.ID())
			}
			return e
		})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.update", q.ID())
		return s.get(q.Context(), "environments", q.ID())
	})
	s.Handle("DELETE", "/api/environments/{id}", "environment.config", false, false, func(q *Request) (any, error) {
		return s.deleteBusinessObject(q, "environment", q.ID())
	})
	s.Handle("POST", "/api/environments/{id}/namespaces", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		id := store.Int(m["namespace_id"])
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			ctx := q.Context()
			env, err := store.One(ctx, tx, "SELECT tier FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID())
			if err != nil {
				return err
			}
			ns, err := store.One(ctx, tx, "SELECT environment_id,cluster_id,tier FROM namespaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
			if err != nil {
				return err
			}
			clusterID := store.Int(ns["cluster_id"])
			if requested, present := m["cluster_id"]; present && store.Int(requested) != clusterID {
				return conflict("命名空间不属于所选集群，请刷新后重试")
			}
			if _, err = environmentNamespaceCluster(ctx, tx, q.ID(), clusterID); err != nil {
				return err
			}
			if err = clusterTier(ctx, tx, ns["cluster_id"], store.String(env["tier"])); err != nil {
				return err
			}
			if !q.User.InTier("namespace", id, "environment.config", ns["tier"]) || !q.User.InTier("environment", q.ID(), "environment.config", env["tier"]) {
				return forbidden()
			}
			return attachNamespace(ctx, tx, q.ID(), id, store.String(env["tier"]), ns)
		})
		if e == nil {
			q.Audit("environment.namespace.add", q.ID())
		}
		return store.Row{"ok": e == nil}, e
	})
	s.Handle("DELETE", "/api/environments/{id}/namespaces/{namespace_id}", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		e := s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			ctx := q.Context()
			if _, err := store.One(ctx, tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
				return err
			}
			ns := routeID(q, "namespace_id")
			if _, err := store.One(ctx, tx, "SELECT id FROM namespaces WHERE id=$1 AND environment_id=$2 AND deleted_at IS NULL FOR UPDATE", ns, q.ID()); err != nil {
				return err
			}
			if err := protectNamespaceDetach(ctx, tx, ns); err != nil {
				return err
			}
			return store.Update(ctx, tx, "namespaces", ns, store.Row{"environment_id": nil, "updated_at": now()})
		})
		if e == nil {
			q.Audit("environment.namespace.remove", q.ID())
		}
		return nil, e
	})
	s.Handle("GET", "/api/environments/{id}/export", "authenticated", false, false, func(q *Request) (any, error) {
		r, e := s.get(q.Context(), "environments", q.ID())
		if e != nil {
			return nil, e
		}
		if !s.envVisible(q.Context(), q.User, q.ID()) {
			return nil, missing()
		}
		sets, e := s.DB.Query(q.Context(), "SELECT c.*,v.entries,v.number AS version FROM config_sets c LEFT JOIN config_set_versions v ON c.current_version_id=v.id WHERE c.scope_type='environment' AND c.scope_id=$1 AND c.deleted_at IS NULL", q.ID())
		if e != nil {
			return nil, e
		}
		for i, set := range sets {
			sets[i] = publicConfig(set)
			entries := store.Array(sets[i]["entries"])
			for _, raw := range entries {
				entry := store.Object(raw)
				delete(entry, "certificate_id")
				delete(entry, "certificate_version")
				if strings.HasPrefix(store.String(set["kind"]), "secret") {
					entry["placeholder"] = true
				}
			}
			sets[i]["entries"] = entries
		}
		catalog, err := s.catalogRows(q, true)
		if err != nil {
			return nil, err
		}
		return store.Row{"catalog": catalog, "format": "swr-environment-v3", "environment": store.Row{"code": r["code"], "name": r["name"], "tier": r["tier"], "platform": r["platform"], "region": r["region"], "erp_base_image": r["erp_base_image"]}, "config_sets": sets}, nil
	})
	s.environmentCatalogRoutes()
	s.environmentGovernanceRoutes()
	s.configGovernanceRoutes()
	s.Handle("GET", "/api/environments/{id}/overview", "authenticated", false, false, s.environmentOverview)
	s.requestRoutes()
	s.preparationRoutes()
	s.presetRoutes()
	s.presetPreviewRoutes()
	s.profileRoutes()
	s.migrationRoutes()
}

func protectNamespaceDetach(ctx context.Context, db store.Queryer, id int64) error {
	r, err := store.One(ctx, db, `SELECT EXISTS(SELECT 1 FROM services WHERE namespace_id=$1 AND deleted_at IS NULL)
		OR EXISTS(SELECT 1 FROM environment_preparations WHERE namespace_id=$1 AND status IN ('queued','running'))
		OR EXISTS(SELECT 1 FROM environment_selections es JOIN environments e ON e.id=es.environment_id AND e.deleted_at IS NULL WHERE es.target_type='namespace' AND es.target_id=$1) AS used`, id)
	if err != nil {
		return err
	}
	if store.Bool(r["used"]) {
		return conflict("命名空间仍被活动服务、资源申请或准备任务使用，请先处理")
	}
	// Resources scoped to the namespace stop belonging to the environment once it is detached, so selections and
	// catalog bindings that point at them must be cleared first (OLD-ENV-12).
	selected, err := store.Query(ctx, db, `SELECT es.requirement FROM environment_selections es JOIN resources res ON res.id=es.target_id AND res.type=es.target_type AND res.scope_type='namespace' AND res.scope_id=$1
		JOIN environments e ON e.id=es.environment_id AND e.deleted_at IS NULL ORDER BY es.requirement`, id)
	if err != nil {
		return err
	}
	keys := []string{}
	for _, row := range selected {
		keys = append(keys, store.String(row["requirement"]))
	}
	scoped, err := store.Query(ctx, db, "SELECT id FROM resources WHERE scope_type='namespace' AND scope_id=$1 AND deleted_at IS NULL", id)
	if err != nil {
		return err
	}
	inNamespace := map[int64]bool{}
	for _, row := range scoped {
		inNamespace[store.Int(row["id"])] = true
	}
	bound, err := store.Query(ctx, db, `SELECT c.key_name,c.bindings FROM environment_catalog c JOIN namespaces n ON n.environment_id=c.environment_id
		WHERE n.id=$1 AND c.deleted_at IS NULL AND c.bindings IS NOT NULL AND c.bindings<>'[]' AND c.bindings<>''`, id)
	if err != nil {
		return err
	}
	for _, row := range bound {
		for _, raw := range store.Array(row["bindings"]) {
			b := store.Object(raw)
			if b["type"] == "namespace" && store.Int(b["id"]) == id || inNamespace[store.Int(b["id"])] && b["type"] != "namespace" {
				keys = append(keys, store.String(row["key_name"]))
				break
			}
		}
	}
	if len(keys) > 0 {
		return conflict("命名空间内的资源仍被环境引用，请先解除：" + strings.Join(keys, "、"))
	}
	return nil
}
func (s *Server) environmentPlan(q *Request, m store.Row) (store.Row, error) {
	ctx := q.Context()
	code, e := required(m, "code", 32)
	if e != nil || !envCode.MatchString(code) {
		return nil, invalid("环境编码只能包含字母、数字、横线和下划线")
	}
	name, e := required(m, "name", 100)
	if e != nil {
		return nil, e
	}
	tier := store.String(m["tier"])
	if !q.User.InTier("environment", q.ID(), "environment.config", tier) {
		return nil, forbidden()
	}
	if !validTier(tier) {
		return nil, invalid("环境级别无效")
	}
	platform := store.String(m["platform"])
	if platform == "" {
		platform = "cce"
	}
	if platform != "cce" && platform != "kubernetes" && platform != "hcs" {
		return nil, invalid("运行平台仅支持 CCE")
	}
	arch, slice, dockerEnv, deliveryProfile, e := environmentDeliveryFields(m, nil)
	if e != nil {
		return nil, e
	}
	fields := store.Row{"code": code, "name": name, "tier": tier, "description": store.String(m["description"]), "platform": platform, "region": store.String(m["region"]), "arch": arch, "slice": slice, "docker_env": dockerEnv, "config_delivery_profile": deliveryProfile, "config_policy": "xac-v1"}
	if e = s.environmentERPFields(ctx, s.DB.SQL, fields, m, nil); e != nil {
		return nil, e
	}
	if v, ok := m["catalog_version"]; ok && store.Int(v) != delivery.CatalogVersion {
		return nil, conflict("基础目录已更新，请重新预览")
	}
	plan := store.Row{"catalog": catalogPreview(fields), "environment": fields, "config_sets": []any{}, "required_resources": []any{}, "missing": []any{}}
	if id := store.Int(m["preset_id"]); id > 0 {
		p, e := s.get(ctx, "environment_presets", id)
		if e != nil {
			return nil, e
		}
		v := store.Int(m["preset_version"])
		if v != store.Int(p["version"]) {
			return nil, conflict("预置版本已更新，请重新选择")
		}
		fields["preset_id"] = id
		fields["preset_version"] = v
		plan["config_sets"] = store.Array(p["default_config_sets"])
		plan["required_resources"] = store.Array(p["required_resources"])
	}
	readiness, err := s.readiness(q, 0, plan["required_resources"], platform, store.Object(m["selections"]), tier)
	if err != nil {
		return nil, err
	}
	plan["readiness"] = readiness
	plan["missing"] = readiness["missing"]
	return plan, nil
}
func (s *Server) applyPresetTx(ctx context.Context, tx *sql.Tx, actor, env, id, version int64) error {
	if err := lockRecycleScope(ctx, tx, "environment", env); err != nil {
		return err
	}
	envRow, e := store.One(ctx, tx, "SELECT required_resources FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", env)
	if e != nil {
		return e
	}
	p, e := store.One(ctx, tx, "SELECT * FROM environment_presets WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
	if e != nil {
		return e
	}
	if version != store.Int(p["version"]) {
		return conflict("预置版本已变化，请重新分析")
	}
	for _, raw := range store.Array(p["default_config_sets"]) {
		set := store.Object(raw)
		kind := store.String(set["kind"])
		level := store.String(set["level"])
		if level == "" {
			level = "default"
		}
		if level != "default" && level != "global" {
			return invalid("环境预置只允许默认或全局配置")
		}
		name := store.String(set["name"])
		if name == "" {
			name = kind
		}
		exists, e := store.Query(ctx, tx, "SELECT id FROM config_sets WHERE scope_type='environment' AND scope_id=$1 AND level=$2 AND name=$3 AND deleted_at IS NULL", env, level, name)
		if e != nil {
			return e
		}
		if len(exists) > 0 {
			continue
		}
		entries, e := s.normalizeEntries(kind, store.Array(set["entries"]), nil, true)
		if e != nil {
			return e
		}
		if _, e = s.saveConfigTx(ctx, tx, 0, 0, actor, store.Row{"scope_type": "environment", "scope_id": env, "name": name, "kind": kind, "level": level, "description": store.String(set["description"])}, entries); e != nil {
			return e
		}
	}
	if e := store.Update(ctx, tx, "environments", env, store.Row{"preset_id": id, "preset_version": version, "required_resources": store.JSON(presetWithLocalSlots(p["required_resources"], envRow["required_resources"])), "updated_at": now(), "updated_by": actor}); e != nil {
		return e
	}
	return seedResourceSlots(ctx, tx, env)
}
func (s *Server) presetRoutes() {
	s.Handle("GET", "/api/presets", "authenticated", false, false, func(q *Request) (any, error) {
		if !q.User.Any("config.manage") && !q.User.Any("environment.config") {
			return nil, forbidden()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM environment_presets WHERE deleted_at IS NULL ORDER BY id DESC")
		out := []store.Row{}
		for _, r := range rows {
			if !matchSearch(q, r, "name", "description") {
				continue
			}
			for _, k := range []string{"profile_template", "default_config_sets", "required_resources"} {
				var v any
				json.Unmarshal([]byte(store.String(r[k])), &v)
				r[k] = v
			}
			out = append(out, r)
		}
		return page(q, out), e
	})
	s.Handle("GET", "/api/presets/{id}", "authenticated", false, false, func(q *Request) (any, error) {
		if !q.User.Any("config.manage") && !q.User.Any("environment.config") {
			return nil, forbidden()
		}
		r, e := s.get(q.Context(), "environment_presets", q.ID())
		if e != nil {
			return nil, e
		}
		for _, k := range []string{"profile_template", "default_config_sets", "required_resources"} {
			var v any
			json.Unmarshal([]byte(store.String(r[k])), &v)
			r[k] = v
		}
		return r, nil
	})
	for _, method := range []string{"POST", "PUT"} {
		method := method
		path := "/api/presets"
		if method == "PUT" {
			path += "/{id}"
		}
		s.Handle(method, path, "config.manage", false, false, func(q *Request) (any, error) {
			if !q.User.Can("config.manage") {
				return nil, forbidden()
			}
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			name, e := required(m, "name", 100)
			if e != nil {
				return nil, e
			}
			sets := store.Array(m["default_config_sets"])
			for _, raw := range sets {
				set := store.Object(raw)
				if set["kind"] == "env" {
					for _, v := range store.Array(set["entries"]) {
						if sensitiveCatalogKeys[store.String(store.Object(v)["key"])] {
							return nil, invalid("敏感键只允许作为敏感预置占位")
						}
					}
				}
				if strings.HasPrefix(store.String(set["kind"]), "secret") {
					for _, v := range store.Array(set["entries"]) {
						entry := store.Object(v)
						for _, k := range []string{"value", "ciphertext", "certificate_id", "keep"} {
							if _, ok := entry[k]; ok {
								return nil, invalid("敏感预置只能登记占位键，不能携带内容或证书引用")
							}
						}
						entry["placeholder"] = true
					}
				}
			}
			fields := store.Row{"name": name, "description": store.String(m["description"]), "profile_template": store.JSON(store.Object(m["profile_template"])), "default_config_sets": store.JSON(sets), "required_resources": store.JSON(store.Array(m["required_resources"])), "updated_by": q.User.ID(), "updated_at": now()}
			id := q.ID()
			e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
				version := int64(1)
				if method == "PUT" {
					r, e := store.One(q.Context(), tx, "SELECT version FROM environment_presets WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", id)
					if e != nil {
						return e
					}
					if store.Int(m["base_version"]) != store.Int(r["version"]) {
						return conflict("预置已更新，请重新加载")
					}
					version = store.Int(r["version"]) + 1
					fields["version"] = version
					if e = store.Update(q.Context(), tx, "environment_presets", id, fields); e != nil {
						return e
					}
				} else {
					fields["created_at"] = now()
					fields["created_by"] = q.User.ID()
					var e error
					id, e = store.Insert(q.Context(), tx, "environment_presets", fields)
					if e != nil {
						return e
					}
				}
				_, e := store.Insert(q.Context(), tx, "preset_versions", store.Row{"preset_id": id, "number": version, "snapshot": store.JSON(fields), "created_by": q.User.ID(), "created_at": now()})
				return e
			})
			if e != nil {
				return nil, e
			}
			q.Audit("preset.save", id)
			return store.Row{"id": id}, nil
		})
	}
	s.Handle("DELETE", "/api/presets/{id}", "config.manage", false, false, func(q *Request) (any, error) {
		return s.deleteBusinessObject(q, "preset", q.ID())
	})
	s.Handle("POST", "/api/environments/{id}/apply-preset", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("environment", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if token, ok := m["checksum"].(string); ok {
				if token == "" {
					return invalid("请先预览")
				}
				_, err := s.presetUpgrade(q.Context(), tx, q.ID(), store.Int(m["preset_id"]), store.Int(m["preset_version"]), q.User.ID(), token)
				return err
			}
			return s.applyPresetTx(q.Context(), tx, q.User.ID(), q.ID(), store.Int(m["preset_id"]), store.Int(m["preset_version"]))
		})
		if e != nil {
			return nil, e
		}
		q.Audit("environment.preset.apply", q.ID())
		return store.Row{"ok": true, "message": "预置已应用到环境"}, nil
	})
}
func (s *Server) profileRoutes() {
	s.Handle("GET", "/api/namespaces/{id}/profile", "namespace.view", false, false, func(q *Request) (any, error) {
		if !q.User.In("namespace", q.ID(), "namespace.view") {
			return nil, missing()
		}
		if _, err := s.get(q.Context(), "namespaces", q.ID()); err != nil {
			return nil, err
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM environment_profiles WHERE namespace_id=$1", q.ID())
		if e != nil {
			return nil, e
		}
		if len(rows) == 0 {
			profile, err := s.initialProfile(q.Context(), q.ID())
			if err != nil {
				return nil, err
			}
			return store.Row{"namespace_id": q.ID(), "profile": profile, "version": 0, "saved": false}, nil
		}
		r := rows[0]
		r["profile"] = store.Object(r["profile"])
		r["ingress"] = store.Object(r["ingress"])
		r["saved"] = true
		return r, nil
	})
	s.Handle("PUT", "/api/namespaces/{id}/profile", "environment.config", false, false, func(q *Request) (any, error) {
		if !q.User.In("namespace", q.ID(), "environment.config") {
			return nil, forbidden()
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		profile := store.Object(m["profile"])
		if _, e = s.get(q.Context(), "namespaces", q.ID()); e != nil {
			return nil, e
		}
		e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
			if err := lockRecycleScope(q.Context(), tx, "namespace", q.ID()); err != nil {
				return err
			}
			if _, e := tx.ExecContext(q.Context(), "LOCK TABLE environment_profiles IN EXCLUSIVE MODE"); e != nil {
				return e
			}
			rows, e := store.Query(q.Context(), tx, "SELECT version FROM environment_profiles WHERE namespace_id=$1", q.ID())
			if e != nil {
				return e
			}
			base := store.Int(m["base_version"])
			version := int64(0)
			if len(rows) > 0 {
				version = store.Int(rows[0]["version"])
			}
			if base != version {
				return conflict("命名空间档案已更新，请重新加载")
			}
			if len(rows) == 0 {
				_, e = tx.ExecContext(q.Context(), "INSERT INTO environment_profiles(namespace_id,profile,version,updated_by,updated_at,ingress) VALUES($1,$2,1,$3,CURRENT_TIMESTAMP,$4)", q.ID(), store.JSON(profile), q.User.ID(), store.JSON(store.Object(m["ingress"])))
			} else {
				_, e = tx.ExecContext(q.Context(), "UPDATE environment_profiles SET profile=$1,version=version+1,updated_by=$2,updated_at=CURRENT_TIMESTAMP,ingress=$3 WHERE namespace_id=$4", store.JSON(profile), q.User.ID(), store.JSON(store.Object(m["ingress"])), q.ID())
			}
			return e
		})
		if e != nil {
			return nil, e
		}
		q.Audit("namespace.profile.save", q.ID())
		return store.Row{"ok": true}, nil
	})
}

func (s *Server) initialProfile(ctx context.Context, nid int64) (store.Row, error) {
	return initialProfileFrom(ctx, s.DB.Reader(ctx), nid)
}
func initialProfileFrom(ctx context.Context, db store.Queryer, nid int64) (store.Row, error) {
	profile := store.Clone(delivery.Defaults.Profile)
	ns, e := store.One(ctx, db, "SELECT environment_id FROM namespaces WHERE id=$1 AND deleted_at IS NULL", nid)
	if e != nil {
		return nil, e
	}
	if store.Int(ns["environment_id"]) == 0 {
		return profile, nil
	}
	// An environment namespace hosts units with XAC's layout.
	profile = delivery.XACProfile()
	env, e := store.One(ctx, db, "SELECT preset_id,preset_version,platform FROM environments WHERE id=$1 AND deleted_at IS NULL", ns["environment_id"])
	if e != nil {
		return nil, e
	}
	if env["platform"] == "kubernetes" {
		// A generic Kubernetes cluster need not have zone labels, more than one node, or a private registry.
		scheduling := store.Object(profile["scheduling"])
		scheduling["anti_affinity"] = false
		scheduling["zone_spread"] = false
		profile["image_pull_secret"] = ""
	}
	if store.Int(env["preset_id"]) == 0 {
		return profile, nil
	}
	var template store.Row
	if store.Int(env["preset_version"]) > 0 {
		version, e := store.One(ctx, db, "SELECT snapshot FROM preset_versions WHERE preset_id=$1 AND number=$2", env["preset_id"], env["preset_version"])
		if e != nil {
			return nil, conflict("环境引用的历史预置版本不存在")
		}
		template = store.Object(store.Object(version["snapshot"])["profile_template"])
	} else {
		preset, e := store.One(ctx, db, "SELECT profile_template FROM environment_presets WHERE id=$1", env["preset_id"])
		if e != nil {
			return nil, e
		}
		template = store.Object(preset["profile_template"])
	}
	return delivery.Merge(profile, template), nil
}

var _ = fmt.Sprintf

var environmentSlice = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
var environmentDockerEnv = regexp.MustCompile(`^[A-Za-z0-9_.-]{0,64}$`)

// environmentDeliveryFields reads the XAC delivery identity of an environment. Omitted fields keep the
// stored value on update and take XAC's defaults on create (arm64, slice 000, docker_env from the tier).
// environmentProfileFields applies a partial update: omitted fields keep their stored values, and the
// Older platform profiles retain their recorded scheduling defaults.
func environmentProfileFields(m, old store.Row) (string, string, string, error) {
	description, region, platform := store.String(old["description"]), store.String(old["region"]), store.String(old["platform"])
	if v, ok := m["description"]; ok {
		description = strings.TrimSpace(store.String(v))
	}
	if v, ok := m["region"]; ok {
		region = strings.TrimSpace(store.String(v))
	}
	if v := strings.TrimSpace(store.String(m["platform"])); v != "" {
		platform = v
	}
	if platform == "" {
		platform = "cce"
	}
	if platform != "cce" && platform != "kubernetes" && platform != "hcs" {
		return "", "", "", invalid("运行平台仅支持 CCE")
	}
	return description, region, platform, nil
}

func environmentDeliveryFields(m, old store.Row) (arch, slice, dockerEnv, profile string, err error) {
	pick := func(key, fallback string) string {
		if v, ok := m[key]; ok && strings.TrimSpace(store.String(v)) != "" {
			return strings.TrimSpace(store.String(v))
		}
		if old != nil {
			if _, ok := m[key]; !ok || key == "arch" || key == "slice" {
				return store.String(old[key])
			}
			return ""
		}
		return fallback
	}
	arch, slice, dockerEnv = pick("arch", "arm64"), pick("slice", "000"), pick("docker_env", "")
	if arch != "arm64" && arch != "amd64" {
		return "", "", "", "", invalid("CPU 架构仅支持 arm64 或 amd64")
	}
	if !environmentSlice.MatchString(slice) {
		return "", "", "", "", invalid("环境切片须为 1–32 位字母、数字、下划线或连字符，例如 000")
	}
	if !environmentDockerEnv.MatchString(dockerEnv) {
		return "", "", "", "", invalid("容器运行环境须为字母、数字、点、下划线或连字符，例如 cnnc_sit1501")
	}
	if profile, err = deliveryProfileInput(pick("config_delivery_profile", "")); err != nil {
		return "", "", "", "", err
	}
	return arch, slice, dockerEnv, profile, nil
}
