package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"strings"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func parseImport(source string, namespace string) ([]store.Row, string, error) {
	if len(source) == 0 || len(source) > 2<<20 {
		return nil, "", invalid("导入文档为空或超过 2 MiB")
	}
	decoder := yaml.NewDecoder(strings.NewReader(source))
	objects := []store.Row{}
	for {
		var obj store.Row
		e := decoder.Decode(&obj)
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, "", invalid("YAML 文档格式无效")
		}
		if obj["kind"] == "List" {
			for _, v := range store.Array(obj["items"]) {
				objects = append(objects, store.Object(v))
			}
		} else if len(obj) > 0 {
			objects = append(objects, obj)
		}
	}
	out := []store.Row{}
	seen := map[string]bool{}
	for _, obj := range objects {
		if !delivery.IsWorkload(obj["kind"]) {
			continue
		}
		meta := store.Object(obj["metadata"])
		name := store.String(meta["name"])
		if !dnsName.MatchString(name) || seen[store.String(obj["kind"])+"/"+name] {
			return nil, "", invalid("工作负载名称无效或重复")
		}
		seen[store.String(obj["kind"])+"/"+name] = true
		if n := store.String(meta["namespace"]); n != "" && n != namespace {
			return nil, "", invalid("文档中存在其他命名空间的对象")
		}
		pod := store.Object(store.Object(store.Object(obj["spec"])["template"])["spec"])
		containers := store.Array(pod["containers"])
		choices := []any{}
		for _, v := range containers {
			container := store.Object(v)
			choices = append(choices, store.Row{"name": container["name"], "image": container["image"]})
		}
		out = append(out, store.Row{"kind": obj["kind"], "uid": meta["uid"], "name": name, "containers": choices, "mode": "image_only", "description": "纳管已有工作负载，发布时更新选定容器镜像"})
	}
	sum := sha256.Sum256([]byte(source))
	return out, hex.EncodeToString(sum[:]), nil
}
func (s *Server) importRoutes() {
	s.Handle("POST", "/api/namespaces/{id}/imports/analyze", "service.create", false, false, func(q *Request) (any, error) {
		if !q.User.In("namespace", q.ID(), "service.create") {
			return nil, forbidden()
		}
		ns, e := s.get(q.Context(), "namespaces", q.ID())
		if e != nil {
			return nil, e
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		items, hash, e := s.importCandidates(q, ns, m)
		if e != nil {
			return nil, e
		}
		return store.Row{"items": items, "source_hash": hash, "warnings": []string{"本次导入登记已有工作负载，不修改集群对象。已有 ConfigMap、Secret、Service、Ingress 和 HPA 保持由原管理者维护。"}}, nil
	})
	s.Handle("POST", "/api/namespaces/{id}/imports/apply", "service.create", false, false, func(q *Request) (any, error) {
		if !q.User.In("namespace", q.ID(), "service.create") {
			return nil, forbidden()
		}
		ns, e := s.get(q.Context(), "namespaces", q.ID())
		if e != nil {
			return nil, e
		}
		m, e := q.Body()
		if e != nil {
			return nil, e
		}
		items, hash, e := s.importCandidates(q, ns, m)
		if e != nil {
			return nil, e
		}
		if hash != store.String(m["source_hash"]) {
			return nil, conflict("文档已变化，请重新分析")
		}
		byName := map[string]store.Row{}
		for _, v := range items {
			byName[store.String(v["kind"])+"/"+store.String(v["name"])] = v
		}
		results := []any{}
		for _, raw := range store.Array(m["selections"]) {
			sel := store.Object(raw)
			name := store.String(sel["name"])
			kind := store.String(sel["kind"])
			if kind == "" {
				kind = "Deployment"
			}
			item := byName[kind+"/"+name]
			result := store.Row{"name": name}
			if item == nil {
				result["status"] = "failed"
				result["message"] = "所选工作负载不在当前分析结果中"
				results = append(results, result)
				continue
			}
			container := store.String(sel["container"])
			exists := false
			for _, v := range store.Array(item["containers"]) {
				exists = exists || store.Object(v)["name"] == container
			}
			if !exists {
				result["status"] = "failed"
				result["message"] = "请选择有效容器"
				results = append(results, result)
				continue
			}
			target, bindErr := s.bindLiveTarget(q.Context(), ns, store.Row{"kind": kind, "name": name, "container": container, "uid": item["uid"]})
			if bindErr != nil {
				result["status"] = "failed"
				result["message"] = impactError(bindErr)
				results = append(results, result)
				continue
			}
			app, e := s.get(q.Context(), "apps", store.Int(sel["app_id"]))
			if e != nil || !q.User.In("project", store.Int(app["project_id"]), "app.view") {
				result["status"] = "failed"
				result["message"] = "应用不可访问"
				results = append(results, result)
				continue
			}
			var serviceID int64
			e = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
				if e := lockServiceParents(q.Context(), tx, store.Int(app["project_id"]), store.Int(app["id"]), q.ID()); e != nil {
					return e
				}
				spec := store.Row{"mode": "image_only", "target": target}
				var e error
				serviceName := store.String(sel["service_name"])
				if serviceName == "" {
					serviceName = name
				}
				if !dnsName.MatchString(serviceName) || len(serviceName) > 63 {
					return invalid("服务名称无效")
				}
				serviceID, e = store.Insert(q.Context(), tx, "services", store.Row{"name": serviceName, "project_id": app["project_id"], "namespace_id": q.ID(), "app_id": app["id"], "created_at": now(), "updated_at": now()})
				if e != nil {
					return e
				}
				if e = s.reserveTarget(q.Context(), tx, serviceID, q.ID(), kind, name, container, store.String(item["uid"]), "image_only"); e != nil {
					return e
				}
				rid, e := store.Insert(q.Context(), tx, "service_revisions", store.Row{"service_id": serviceID, "number": 1, "spec_json": store.JSON(spec), "created_by": q.User.ID(), "created_at": now()})
				if e != nil {
					return e
				}
				return store.Update(q.Context(), tx, "services", serviceID, store.Row{"current_revision_id": rid})
			})
			if e != nil {
				result["status"] = "failed"
				result["message"] = "登记失败，请检查名称冲突及项目关联"
			} else {
				result["status"] = "created"
				result["service_id"] = serviceID
				q.Audit("service.import", serviceID)
			}
			results = append(results, result)
		}
		return store.Row{"items": results}, nil
	})
}

var _ = fmt.Sprint
