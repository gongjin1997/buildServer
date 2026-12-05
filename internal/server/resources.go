package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"swr.local/swr-builder/internal/access"
	buildengine "swr.local/swr-builder/internal/build"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var elbResourceName = regexp.MustCompile(`^[\p{L}\p{N} ._()（）-]{1,253}$`)

func elbDisplayName(typ string) bool {
	switch typ {
	case "elb", "frontend_elb", "backend_elb", "elb_certificate":
		return true
	}
	return false
}

// gaussResourceName is the name of a database application resource (GaussDB 数据库 / Schema / 用户): the database
// identifier itself, as the 部署架构 names it (erp_db_uat15, ae, ae_uat; a few site users carry a hyphen).
var gaussResourceName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_$-]{0,62}$`)

func gaussAppType(typ string) bool {
	return typ == "gauss_db" || typ == "gauss_schema" || typ == "gauss_user"
}

func validateResourceName(typ, name string) error {
	if gaussAppType(typ) {
		if !gaussResourceName.MatchString(name) {
			return invalid("数据库、Schema 与用户名称可使用字母、数字、下划线、$ 或连字符，最长 63 位")
		}
		return nil
	}
	if elbDisplayName(typ) {
		if !elbResourceName.MatchString(name) {
			return invalid("ELB 名称可使用 1–253 个文字、数字、空格、括号、点、下划线或连字符")
		}
	} else if !dnsName.MatchString(name) {
		return invalid("资源名称必须为 DNS 名称")
	}
	return nil
}

func parseStrictInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if float64(int64(x)) != x {
			return 0, false
		}
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		n, err := json.Number(s).Int64()
		return n, err == nil
	default:
		return 0, false
	}
}

func (s *Server) resource(ctx context.Context, id int64) (store.Row, error) {
	r, e := s.DB.One(ctx, "SELECT r.*,v.attributes,v.number AS version FROM resources r LEFT JOIN resource_versions v ON r.current_version_id=v.id WHERE r.id=$1 AND r.deleted_at IS NULL", id)
	if e != nil {
		return nil, e
	}
	r["attributes"] = store.Object(r["attributes"])
	return r, nil
}
func (s *Server) resourceAllowed(q *Request, r store.Row, write bool) bool {
	if q.resourceAccess == nil {
		q.resourceAccess = &accessCache{items: map[string]bool{}}
	}
	cache := q.resourceAccess
	key := fmt.Sprintf("%p/%v/%d/%v", q.User, r["scope_type"], store.Int(r["scope_id"]), write)
	cache.mu.Lock()
	v, ok := cache.items[key]
	cache.mu.Unlock()
	if ok {
		return v
	}
	allowed := s.canAccessResource(q.Context(), q.User, r, write)
	cache.mu.Lock()
	cache.items[key] = allowed
	cache.mu.Unlock()
	return allowed
}
func (s *Server) canAccessResource(ctx context.Context, user *access.Principal, r store.Row, write bool) bool {
	code := "resource.view"
	if write {
		code = "resource.manage"
	}
	scope := store.String(r["scope_type"])
	id := store.Int(r["scope_id"])
	if err := recycleActiveParent(ctx, s.DB.Reader(ctx), scope, id); err != nil {
		return false
	}
	if user.Can(code) && user.In(scope, id, code) {
		return true
	}
	if scope == "platform" {
		return !write && user.Any(code)
	}
	if scope == "namespace" {
		return user.In(scope, id, code)
	}
	if scope == "environment" {
		return !write && user.Any(code) && s.envVisible(ctx, user, id)
	}
	return false
}
func publicResource(r store.Row) store.Row {
	if r == nil {
		return nil
	}
	out := store.Clone(r)
	attrs := store.Object(out["attributes"])
	defs := store.Object(delivery.ResourceTypes[store.String(r["type"])]["attributes"])
	for k, v := range defs {
		if store.Bool(store.Object(v)["secret"]) {
			if _, ok := attrs[k]; ok {
				attrs[k] = store.Row{"has_value": true}
			}
		}
	}
	if r["type"] == "swr" {
		if username, masked := registryUserDisplay(store.String(attrs["username"]), store.Bool(attrs["mask_username"])); masked {
			attrs["username"] = username
		}
		delete(attrs, "mask_username")
	}
	out["attributes"] = attrs
	// Required details not filled in yet: a resource the 部署架构 named before they were known.
	out["missing"] = missingResourceAttributes(store.String(r["type"]), store.Object(r["attributes"]))
	delete(out, "deleted_at")
	return out
}
func (s *Server) resourceAttributes(typ string, raw, old store.Row) (store.Row, error) {
	spec, ok := delivery.ResourceTypes[typ]
	if !ok {
		return nil, invalid("资源类型无效")
	}
	defs := store.Object(spec["attributes"])
	for k := range raw {
		if _, ok := defs[k]; !ok {
			return nil, invalid("不支持的资源属性: " + k)
		}
	}
	out := store.Row{}
	for k, x := range defs {
		def := store.Object(x)
		v, has := raw[k]
		secret := store.Bool(def["secret"])
		if !has || v == nil || v == "" {
			if secret && old[k] != nil {
				out[k] = old[k]
				continue
			}
			if d, ok := def["default"]; ok {
				v = d
			} else if store.Bool(def["required"]) {
				return nil, invalid("请填写 " + store.String(def["label"]))
			} else {
				continue
			}
		}
		if secret && !store.Bool(def["required"]) {
			if clearObj, ok := v.(map[string]any); ok && store.Bool(clearObj["clear"]) {
				continue
			}
		}
		switch store.String(def["type"]) {
		case "string":
			str, ok := v.(string)
			if typ == "swr" && k == "server" && !validRegistryHost(str) {
				return nil, invalid("仓库地址请填写主机名及可选端口")
			}
			if !ok || len(str) > 4096 {
				return nil, invalid(k + " 必须是字符串且不超过 4096 字节")
			}
			if pattern := store.String(def["pattern"]); pattern != "" {
				matched, e := regexp.MatchString("^(?:"+pattern+")$", str)
				if e == nil && !matched {
					return nil, invalid(k + " 格式错误")
				}
			}
			if choices := store.Array(def["choices"]); len(choices) > 0 {
				found := false
				for _, c := range choices {
					found = found || str == store.String(c)
				}
				if !found {
					return nil, invalid(k + " 不是允许的值")
				}
			}
			if secret {
				if str == "******" {
					return nil, invalid("不能把脱敏占位符保存为真实口令")
				}
				var e error
				v, e = s.Box.Encrypt(str)
				if e != nil {
					return nil, e
				}
			}
		case "integer":
			n, ok := parseStrictInt(v)
			if !ok {
				return nil, invalid(k + " 必须是整数")
			}
			if def["min"] != nil && n < store.Int(def["min"]) || def["max"] != nil && n > store.Int(def["max"]) {
				return nil, invalid(k + " 超出范围")
			}
			v = n
		case "boolean":
			if _, ok := v.(bool); !ok {
				return nil, invalid(k + " 必须是布尔值")
			}
		case "map":
			var m store.Row
			switch value := v.(type) {
			case map[string]any:
				m = store.Row(value)
			case store.Row:
				m = value
			case string:
				if err := json.Unmarshal([]byte(value), &m); err != nil || m == nil {
					return nil, invalid(k + " 需要有效的 JSON 对象")
				}
			default:
				return nil, invalid(k + " 需要有效的 JSON 对象")
			}
			if len(m) > 30 {
				return nil, invalid(k + " 最多 30 项")
			}
			for _, reserved := range store.Strings(def["reserved"]) {
				if _, ok := m[reserved]; ok {
					return nil, invalid("不能修改平台维护的注解")
				}
			}
			v = m
		}
		out[k] = v
	}
	return out, nil
}

func (s *Server) saveResourceRecord(q *Request, tx *sql.Tx, id int64, m, attrs store.Row) (int64, error) {
	if err := lockRecycleScope(q.Context(), tx, store.String(m["scope_type"]), store.Int(m["scope_id"])); err != nil {
		return id, err
	}
	parent := store.Int(m["parent_id"])
	typ, name := store.String(m["type"]), store.String(m["name"])
	if parent > 0 {
		if _, err := store.One(q.Context(), tx, "SELECT id FROM resources WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", parent); err != nil {
			return id, err
		}
	}
	number := int64(1)
	if id > 0 {
		r, e := store.One(q.Context(), tx, "SELECT v.number,v.checksum FROM resources r JOIN resource_versions v ON r.current_version_id=v.id WHERE r.id=$1 AND r.deleted_at IS NULL FOR UPDATE OF r", id)
		if e != nil {
			return id, e
		}
		number = store.Int(r["number"]) + 1
		if store.Int(m["base_version"]) != number-1 {
			return id, conflict("资源已更新，请重新加载")
		}
		changes := store.Row{"name": name, "description": store.String(m["description"]), "updated_at": now()}
		// Bindings follow the resource, so a check of the old connection details no longer describes it.
		if store.String(r["checksum"]) != store.Digest(attrs) {
			changes["check_status"] = ""
		}
		if e = store.Update(q.Context(), tx, "resources", id, changes); e != nil {
			return id, e
		}
	} else {
		category := store.String(delivery.ResourceTypes[typ]["category"])
		if category == "" {
			if delivery.ResourceTypes[typ]["parent"] != nil {
				category = "application"
			} else {
				category = "infrastructure"
			}
		}
		source := strings.TrimSpace(store.String(m["source"]))
		if source == "" {
			source = "manual"
		}
		var e error
		id, e = store.Insert(q.Context(), tx, "resources", store.Row{"name": name, "type": typ, "category": category, "source": source, "scope_type": m["scope_type"], "scope_id": m["scope_id"], "parent_id": nullable(parent), "description": store.String(m["description"]), "created_at": now(), "updated_at": now(), "created_by": q.User.ID()})
		if e != nil {
			return id, e
		}
	}
	vid, e := store.Insert(q.Context(), tx, "resource_versions", store.Row{"resource_id": id, "number": number, "attributes": store.JSON(attrs), "checksum": store.Digest(attrs), "created_at": now(), "created_by": q.User.ID()})
	if e != nil {
		return id, e
	}
	if raw, ok := m["dependency_ids"]; ok {
		if err := s.saveResourceDependencies(q, tx, id, m, raw); err != nil {
			return id, err
		}
	}
	if err := store.Update(q.Context(), tx, "resources", id, store.Row{"current_version_id": vid}); err != nil || number == 1 {
		return id, err
	}
	// Bindings and catalog references name the resource, so the update reaches them as it is.
	return id, s.refreshCatalogReferences(q.Context(), tx, typ, id)
}

func (s *Server) resourceRoutes() {
	s.Handle("GET", "/api/resource-types", "authenticated", false, false, func(q *Request) (any, error) {
		keys, err := s.infrastructureKeyDefinitions(q.Context())
		if err != nil {
			return nil, err
		}
		result := store.Row{"types": delivery.ResourceTypes, "config_keys": keys}
		if id := q.Int("environment_id"); id > 0 {
			if !s.envVisible(q.Context(), q.User, id) {
				return nil, missing()
			}
			env, e := s.get(q.Context(), "environments", id)
			if e != nil {
				return nil, e
			}
			result["platform"] = env["platform"]
			result["requirements"] = requirements(env["required_resources"], store.String(env["platform"]))
			result["actions"] = store.Row{"cluster": []string{"reference", "check"}, "namespace": []string{"reference", "check", "prepare"}, "image_secret": []string{"reference", "check", "prepare"}, "registered_resource": []string{"register", "bind", "check"}}
		}
		return result, nil
	})
	s.Handle("GET", "/api/resources", "resource.view", false, false, func(q *Request) (any, error) {
		rows, e := s.visibleResources(q)
		return page(q, rows), e
	})
	s.Handle("GET", "/api/resources/{id}", "resource.view", false, false, func(q *Request) (any, error) {
		r, e := s.resource(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, r, false) {
			return nil, missing()
		}
		out := publicResource(r)
		out["dependencies"], e = s.resourceDependencies(q, r)
		return out, e
	})
	for _, method := range []string{"POST", "PUT"} {
		method := method
		path := "/api/resources"
		if method == "PUT" {
			path += "/{id}"
		}
		s.Handle(method, path, "resource.manage", false, false, func(q *Request) (any, error) {
			m, e := q.Body()
			if e != nil {
				return nil, e
			}
			old := store.Row{}
			if method == "PUT" {
				old, e = s.resource(q.Context(), q.ID())
				if e != nil {
					return nil, e
				}
				for _, k := range []string{"type", "scope_type", "scope_id", "parent_id"} {
					m[k] = old[k]
				}
			}
			if m["type"] == "swr" && m["scope_type"] == "platform" {
				return nil, conflict("平台级镜像仓库请在基础设施连接中维护")
			}
			if !s.resourceAllowed(q, m, true) {
				return nil, forbidden()
			}
			typ := store.String(m["type"])
			spec, ok := delivery.ResourceTypes[typ]
			if !ok {
				return nil, invalid("资源类型无效")
			}
			if method == "POST" && delivery.RetiredResourceType(typ) {
				return nil, invalid(store.String(spec["label"]) + " 已不在部署配置中使用，不能新增")
			}
			name, e := required(m, "name", 253)
			if e != nil {
				return nil, e
			}
			if e = validateResourceName(typ, name); e != nil {
				return nil, e
			}
			m["name"] = name
			attrs, e := s.resourceAttributes(typ, store.Object(m["attributes"]), store.Object(old["attributes"]))
			if e != nil {
				return nil, e
			}
			parent := store.Int(m["parent_id"])
			if spec["parent"] != nil && parent == 0 {
				// A new Gauss user can reference its database before its schema exists.
				if typ != "gauss_user" || len(store.Array(m["dependency_ids"])) == 0 && (old["id"] == nil || m["dependency_ids"] != nil) {
					return nil, invalid("此类资源需要上级资源或对应的数据库依赖")
				}
			}
			if spec["parent"] != nil && parent != 0 {
				r, e := s.resource(q.Context(), parent)
				if e != nil {
					return nil, e
				}
				if !s.resourceAllowed(q, r, false) || store.String(r["type"]) != store.String(spec["parent"]) {
					return nil, invalid("上级资源类型或权限不匹配")
				}
				if !s.resourceScopeCompatible(q.Context(), s.DB.Reader(q.Context()), store.String(r["scope_type"]), store.Int(r["scope_id"]), store.String(m["scope_type"]), store.Int(m["scope_id"])) {
					return nil, invalid("上级资源必须属于同一作用域、所属环境或平台")
				}
			} else if parent > 0 {
				return nil, invalid("此类资源不允许上级资源")
			}
			id := q.ID()
			e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
				id, e = s.saveResourceRecord(q, tx, id, m, attrs)
				return e
			})
			if e != nil {
				return nil, e
			}
			q.Audit("resource.save", id)
			r, e := s.resource(q.Context(), id)
			return publicResource(r), e
		})
	}
	s.Handle("POST", "/api/resources/{id}/check", "resource.view", false, false, func(q *Request) (any, error) {
		r, e := s.resource(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, r, false) {
			return nil, missing()
		}
		if e := s.allowEndpointCheck(q); e != nil {
			return nil, e
		}
		status, msg, checkKind := s.verifyRegisteredResource(q.Context(), r, store.Int(r["version"]), store.Object(r["attributes"]), nil, func(x store.Row) bool { return s.resourceAllowed(q, x, false) })
		_, _ = s.DB.Exec(q.Context(), "UPDATE resources SET check_status=$1 WHERE id=$2 AND deleted_at IS NULL", status, q.ID())
		q.Audit("resource.check", q.ID())
		return store.Row{"status": status, "message": msg, "check_kind": checkKind, "checked_at": now()}, nil
	})
	s.Handle("GET", "/api/resources/{id}/usage", "resource.view", false, false, func(q *Request) (any, error) {
		r, e := s.resource(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, r, false) {
			return nil, missing()
		}
		return s.resourceUsage(q, s.DB.SQL, q.ID())
	})
	s.Handle("DELETE", "/api/resources/{id}", "resource.manage", false, false, func(q *Request) (any, error) {
		return s.deleteBusinessObject(q, "resource", q.ID())
	})
	s.Handle("GET", "/api/resources/{id}/versions", "resource.view", false, false, func(q *Request) (any, error) {
		r, e := s.resource(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, r, false) {
			return nil, missing()
		}
		rows, e := s.DB.Query(q.Context(), "SELECT * FROM resource_versions WHERE resource_id=$1 ORDER BY number DESC", q.ID())
		for i, v := range rows {
			v["type"] = r["type"]
			rows[i] = publicResource(v)
		}
		return page(q, rows), e
	})
	s.Handle("POST", "/api/resources/{id}/reveal", "secret.view", false, false, func(q *Request) (any, error) {
		r, e := s.resource(q.Context(), q.ID())
		if e != nil {
			return nil, e
		}
		if !s.resourceAllowed(q, r, false) || !s.secretAllowed(q, store.String(r["scope_type"]), store.Int(r["scope_id"])) {
			return nil, missing()
		}
		attrs := store.Object(r["attributes"])
		defs := store.Object(delivery.ResourceTypes[store.String(r["type"])]["attributes"])
		for k, v := range defs {
			if store.Bool(store.Object(v)["secret"]) {
				attrs[k], e = s.Box.Decrypt(store.String(attrs[k]))
				if e != nil {
					return nil, e
				}
			}
		}
		q.Audit("resource.reveal", q.ID())
		return store.Row{"attributes": attrs}, nil
	})
	s.certificateRoutes()
}

// verifyRegisteredResource unifies connectivity checks across /api/resources/{id}/check,
// /api/environments/{id}/checks, and /api/environments/{id}/units/{unit}/bindings/{resource}/check.
// visible decides whether the caller may see a related (parent or dependency) resource; results about a resource the
// caller cannot see do not name it or echo its error.
// ownEndpoint reports a resource that names its own service endpoint. A database named by the 部署架构 has none: it
// is reached through its Gauss 集群.
func ownEndpoint(typ string, attrs store.Row) bool {
	if !delivery.HasEndpointCheck(typ) {
		return false
	}
	if typ == "gauss_db" {
		return strings.TrimSpace(store.String(attrs["host"])) != "" || strings.TrimSpace(store.String(attrs["servers"])) != ""
	}
	return true
}

func (s *Server) verifyRegisteredResource(ctx context.Context, r store.Row, version int64, attrs store.Row, pinnedChain []any, visible func(store.Row) bool) (status, message, checkKind string) {
	rid := store.Int(r["id"])
	typ := store.String(r["type"])
	// A resource named before its details were known (the reference platform's 待创建) cannot be checked yet.
	if missing := missingResourceAttributes(typ, attrs); len(missing) > 0 {
		return "failed", "待补充：" + strings.Join(missing, "、"), "metadata_only"
	}
	if typ == "swr" {
		if cfg, err := s.connectionAt(ctx, rid, version, registryBuildRead); err == nil {
			purpose := "拉取"
			if cfg.Registry.Username == "" || cfg.Registry.Password == "" {
				purpose = "匿名"
			}
			probeCtx := buildengine.WithRegistryLog(ctx, "registry_id", rid, "registry_version", version)
			// Registries registered inside an environment or namespace get the same address rules as endpoint
			// checks; platform infrastructure connections are managed by administrators and keep their targets.
			if store.String(r["scope_type"]) != "platform" {
				probeCtx = buildengine.WithDialControl(probeCtx, delivery.EndpointDialControl)
			}
			probe, probeErr := probeRegistry(probeCtx, cfg, purpose)
			if probeErr != nil {
				return "failed", probe.Message, "registry_v2"
			}
			return "success", probe.Message, "registry_v2"
		}
	}
	if ownEndpoint(typ, attrs) {
		if err := delivery.CheckEndpoint(ctx, typ, attrs); err != nil {
			return "failed", err.Error(), "tcp_endpoint"
		}
		return "success", "登记的全部服务端点均已连通", "tcp_endpoint"
	}
	pinnedVersions := map[int64]int64{}
	for _, raw := range pinnedChain {
		p := store.Object(raw)
		if id := store.Int(p["resource_id"]); id > 0 && store.Int(p["version"]) > 0 {
			pinnedVersions[id] = store.Int(p["version"])
		}
	}
	seen := map[int64]bool{rid: true}
	queue := []int64{}
	enqueueNeighbors := func(res store.Row, resID int64) {
		if pid := store.Int(res["parent_id"]); pid > 0 && !seen[pid] {
			queue = append(queue, pid)
		}
		if deps, depErr := s.DB.Query(ctx, "SELECT dependency_id FROM resource_dependencies WHERE resource_id=$1 ORDER BY dependency_id", resID); depErr == nil {
			for _, dep := range deps {
				if did := store.Int(dep["dependency_id"]); did > 0 && !seen[did] {
					queue = append(queue, did)
				}
			}
		}
	}
	enqueueNeighbors(r, rid)
	for len(queue) > 0 && len(seen) < 64 {
		cid := queue[0]
		queue = queue[1:]
		if seen[cid] {
			continue
		}
		seen[cid] = true
		var parent store.Row
		var perr error
		if pv := pinnedVersions[cid]; pv > 0 {
			parent, perr = s.DB.One(ctx, "SELECT r.*,v.attributes FROM resources r JOIN resource_versions v ON v.resource_id=r.id AND v.number=$2 WHERE r.id=$1 AND r.deleted_at IS NULL", cid, pv)
		} else {
			parent, perr = s.resource(ctx, cid)
		}
		if perr != nil {
			continue
		}
		ptyp := store.String(parent["type"])
		if ownEndpoint(ptyp, store.Object(parent["attributes"])) {
			shown := visible == nil || visible(parent)
			if err := delivery.CheckEndpoint(ctx, ptyp, store.Object(parent["attributes"])); err != nil {
				if !shown {
					return "failed", "关联基础设施未连通（无权查看该资源的详情）", "ancestor_endpoint"
				}
				return "failed", fmt.Sprintf("关联基础设施 %s（%s）未连通：%s", parent["name"], ptyp, err.Error()), "ancestor_endpoint"
			}
			if !shown {
				return "success", "类型、作用域及关联基础设施已核对连通", "ancestor_endpoint"
			}
			return "success", fmt.Sprintf("类型、作用域及关联基础设施 %s 已核对连通", parent["name"]), "ancestor_endpoint"
		}
		enqueueNeighbors(parent, cid)
	}
	return "success", "资源登记已核对", "metadata_only"
}
func (s *Server) certificateRoutes() {
	for _, prefix := range []string{"/api/certificates", "/api/environments/{env}/certificates"} {
		register := func(method, suffix, permission string, fn Handler) {
			s.Handle(method, prefix+suffix, permission, false, false, func(q *Request) (any, error) {
				env := routeID(q, "env")
				if q.R.PathValue("env") != "" && env <= 0 {
					return nil, invalid("环境编号无效")
				}
				if env > 0 {
					if !s.envVisible(q.Context(), q.User, env) {
						return nil, missing()
					}
					if _, err := s.get(q.Context(), "environments", env); err != nil {
						return nil, err
					}
					if permission == "certificate.manage" && !q.User.In("environment", env, "environment.config") {
						return nil, forbidden()
					}
				}
				if id := q.ID(); id > 0 {
					if _, err := s.DB.One(q.Context(), "SELECT id FROM certificates WHERE id=$1 AND COALESCE(environment_id,0)=$2 AND deleted_at IS NULL", id, env); err != nil {
						return nil, err
					}
				}
				return fn(q)
			})
		}
		if prefix == "/api/environments/{env}/certificates" {
			register("PUT", "/batch", "certificate.manage", s.batchCertificateMetadata)
		}
		register("GET", "", "certificate.view", func(q *Request) (any, error) {
			rows, e := s.certificateLibrary(q.Context(), routeID(q, "env"), q.Int("unit_id") == 0 && q.R.URL.Query().Get("versioned_only") != "1")
			if e != nil {
				return nil, e
			}
			filtered := rows[:0]
			for _, r := range rows {
				if !certificateMatches(q, r) {
					continue
				}
				r["metadata"] = store.Object(r["metadata"])
				filtered = append(filtered, r)
			}
			if env := routeID(q, "env"); env > 0 {
				if e = s.certificateMounts(q, filtered, env); e != nil {
					return nil, e
				}
				if unit := q.Int("unit_id"); unit > 0 {
					matching := filtered[:0]
					for _, r := range filtered {
						if slices.ContainsFunc(store.Array(r["mounts"]), func(mount any) bool {
							return store.Int(store.Object(mount)["unit_id"]) == unit
						}) {
							matching = append(matching, r)
						}
					}
					filtered = matching
				}
			}
			return page(q, filtered), nil
		})
		register("GET", "/{id}", "certificate.view", func(q *Request) (any, error) {
			r, e := s.get(q.Context(), "certificates", q.ID())
			if e != nil {
				return nil, e
			}
			versions, e := s.DB.Query(q.Context(), "SELECT id,number,filename,size,sha256,metadata,not_after,note,created_at FROM certificate_versions WHERE certificate_id=$1 ORDER BY number DESC", q.ID())
			if e != nil {
				return nil, e
			}
			r["versions"] = versions
			return r, nil
		})
		for _, rotate := range []bool{false, true} {
			rotate := rotate
			path := ""
			if rotate {
				path += "/{id}/rotate"
			}
			register("POST", path, "certificate.manage", func(q *Request) (any, error) {
				m, e := q.Body()
				if e != nil {
					return nil, e
				}
				content, e := base64.StdEncoding.DecodeString(store.String(m["content_base64"]))
				// Certificates are mounted from a Secret, and Kubernetes caps a Secret at 1 MiB.
				if e != nil || len(content) == 0 || len(content) > 1<<20 {
					return nil, invalid("证书内容必须为有效 Base64，且不超过 1 MiB（Kubernetes Secret 上限）")
				}
				filename, e := required(m, "filename", 128)
				if e != nil || strings.ContainsAny(filename, "/\\") {
					return nil, invalid("证书文件名无效")
				}
				kind := "file"
				metadata := store.Row{}
				var expiry any
				if block, _ := pem.Decode(content); block != nil {
					if block.Type == "CERTIFICATE" {
						cert, e := x509.ParseCertificate(block.Bytes)
						if e != nil {
							return nil, invalid("X.509 证书格式错误")
						}
						kind = "x509"
						metadata["subject"] = cert.Subject.String()
						metadata["issuer"] = cert.Issuer.String()
						expiry = cert.NotAfter
					} else if strings.Contains(block.Type, "PRIVATE KEY") {
						kind = "key"
					}
				}
				cipher, e := s.Box.Encrypt(base64.StdEncoding.EncodeToString(content))
				if e != nil {
					return nil, e
				}
				sum := sha256.Sum256(content)
				id := q.ID()
				e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
					number := int64(1)
					if rotate {
						r, e := store.One(q.Context(), tx, "SELECT v.number,c.common_key FROM certificates c JOIN certificate_versions v ON c.current_version_id=v.id WHERE c.id=$1 AND c.deleted_at IS NULL FOR UPDATE OF c", id)
						if e != nil {
							return e
						}
						if store.Int(r["number"]) != store.Int(m["base_version"]) {
							return conflict("证书已被他人更新，请刷新后再上传")
						}
						number = store.Int(r["number"]) + 1
						if key := store.String(r["common_key"]); key != "" {
							filename = key
						}
					} else {
						name := store.String(m["name"])
						if name == "" {
							name = strings.TrimSpace(store.String(m["common_key"]))
							if name == "" {
								name = filename
							}
						}
						mountPath := strings.TrimSpace(store.String(m["default_mount_path"]))
						if mountPath == "" {
							mountPath = commonCertificateDir
						}
						if !validMount(mountPath) {
							return invalid("默认挂载路径须为绝对路径")
						}
						env := routeID(q, "env")
						key, label, file, e := commonCertificateUpload(q.Context(), tx, env, m, name, filename, mountPath)
						if e != nil {
							return e
						}
						name, filename = label, file
						var commonKey any
						if key != "" {
							commonKey = key
						}
						id, e = store.Insert(q.Context(), tx, "certificates", store.Row{"common_key": commonKey, "environment_id": nullable(routeID(q, "env")), "name": name, "kind": kind, "description": store.String(m["description"]), "is_common": commonKey != nil || store.Bool(m["is_common"]), "default_mount_path": mountPath, "created_at": now(), "updated_at": now(), "created_by": q.User.ID()})
						if e != nil {
							return e
						}
					}
					if kind == "file" {
						switch {
						case strings.HasSuffix(filename, ".p12") || strings.HasSuffix(filename, ".pfx"):
							kind = "pkcs12"
						case strings.HasSuffix(filename, ".jks") || (filename == "cacerts" && bytes.HasPrefix(content, []byte{0xfe, 0xed, 0xfe, 0xed})):
							kind = "jks"
						}
					}
					vid, e := store.Insert(q.Context(), tx, "certificate_versions", store.Row{"certificate_id": id, "number": number, "filename": filename, "ciphertext": cipher, "size": len(content), "sha256": hex.EncodeToString(sum[:]), "metadata": store.JSON(metadata), "not_after": expiry, "note": store.String(m["note"]), "created_at": now(), "created_by": q.User.ID()})
					if e != nil {
						return e
					}
					if e = store.Update(q.Context(), tx, "certificates", id, store.Row{"current_version_id": vid, "kind": kind, "updated_at": now()}); e != nil || !rotate {
						return e
					}
					// Mounts and catalog references name the certificate: the new file reaches them on the next 配置生效.
					return s.refreshCatalogReferences(q.Context(), tx, "certificate", id)
				})
				if e != nil {
					return nil, e
				}
				q.Audit("certificate.save", id)
				return store.Row{"id": id}, nil
			})
		}
		register("POST", "/{id}/content", "secret.view", func(q *Request) (any, error) {
			if !q.User.In("environment", routeID(q, "env"), "secret.view") || !q.User.Can("certificate.view") {
				return nil, forbidden()
			}
			r, e := s.DB.One(q.Context(), "SELECT v.filename,v.ciphertext FROM certificates c JOIN certificate_versions v ON c.current_version_id=v.id WHERE c.id=$1 AND c.deleted_at IS NULL", q.ID())
			if e != nil {
				return nil, e
			}
			content, e := s.Box.Decrypt(store.String(r["ciphertext"]))
			if e != nil {
				return nil, e
			}
			q.Audit("certificate.reveal", q.ID())
			return store.Row{"filename": r["filename"], "content_base64": content}, nil
		})
		register("DELETE", "/{id}", "certificate.manage", func(q *Request) (any, error) {
			return s.deleteBusinessObject(q, "certificate", q.ID())
		})
	}

}

func certificateMatches(q *Request, r store.Row) bool {
	kind := q.R.URL.Query().Get("kind")
	return (kind == "" || kind == store.String(r["kind"])) && (matchSearch(q, r, "name", "filename", "description", "config_group", "common_key") || store.Bool(r["is_common"]) && matchSearch(q, store.Row{"group": "公共证书"}, "group"))
}

var _ = fmt.Sprint
