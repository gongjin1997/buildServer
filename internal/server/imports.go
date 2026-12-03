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
		return store.Row{"items": items, "source_hash": hash, "warnings": []string{"本次纳管仅登记已有工作负载，不修改集群对象。"}}, nil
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
			var selectedContainer store.Row
			for _, v := range store.Array(item["containers"]) {
				if c := store.Object(v); c["name"] == container {
					selectedContainer = c
					break
				}
			}
			if selectedContainer == nil {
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
			liveImage := strings.TrimSpace(store.String(target["image"]))
			if liveImage == "" {
				liveImage = strings.TrimSpace(store.String(selectedContainer["image"]))
			}
			host, org, repo, _ := parseContainerImage(liveImage)
			validOrg := org != "" && registryOrganization.MatchString(org)
			matchedReg, _ := s.matchImportRegistry(q.Context(), s.DB.SQL, ns, host)
			if host != "" {
				target["registry_host"] = host
			}
			if validOrg {
				target["organization"] = org
			}
			if repo != "" {
				target["repository"] = repo
			}
			if matchedReg != nil {
				target["registry_id"] = matchedReg["id"]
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
				scope, e := store.One(q.Context(), tx, "SELECT environment_id FROM namespaces WHERE id=$1", q.ID())
				if e != nil {
					return e
				}
				// A workload taken into an environment's namespace is one of that environment's units.
				envID := store.Int(scope["environment_id"])
				serviceID, e = store.Insert(q.Context(), tx, "services", store.Row{"name": serviceName, "project_id": app["project_id"], "namespace_id": q.ID(), "environment_id": nullable(envID), "environment_bound": envID > 0, "app_id": app["id"], "created_at": now(), "updated_at": now()})
				if e != nil {
					return e
				}
				if e = s.reserveTarget(q.Context(), tx, serviceID, q.ID(), kind, name, container, store.String(item["uid"]), "image_only"); e != nil {
					return e
				}
				if e = followAppArtifact(q.Context(), tx, serviceID); e != nil {
					return e
				}
				rid, e := store.Insert(q.Context(), tx, "service_revisions", store.Row{"service_id": serviceID, "number": 1, "spec_json": store.JSON(spec), "created_by": q.User.ID(), "created_at": now()})
				if e != nil {
					return e
				}
				if e = store.Update(q.Context(), tx, "services", serviceID, store.Row{"current_revision_id": rid}); e != nil {
					return e
				}
				return nil
			})
			if e != nil {
				result["status"] = "failed"
				result["message"] = "登记失败，请检查名称冲突及项目关联"
			} else {
				result["status"] = "created"
				result["service_id"] = serviceID
				if validOrg {
					result["detected_organization"] = org
				}
				if repo != "" {
					result["detected_repository"] = repo
				}
				if matchedReg != nil {
					result["detected_registry_id"] = matchedReg["id"]
					result["detected_registry_name"] = matchedReg["name"]
				}
				// 识别结果只作为建议返回，由具备相应权限的用户逐项确认（问题清单 P0-3）。
				result["suggestions"] = s.importSuggestions(q, app, ns, org, repo, matchedReg)
				q.Audit("service.import", serviceID)
			}
			results = append(results, result)
		}
		return store.Row{"items": results}, nil
	})
}

var _ = fmt.Sprint

// importSuggestions 汇总纳管后建议补齐的配置：应用分环境镜像位置、项目仓库组织授权与环境预制资源槽位。
// 仅读取，不写入；前端按 allowed 决定是否提供一键确认。
func (s *Server) importSuggestions(q *Request, app, ns store.Row, org, repo string, matchedReg store.Row) []store.Row {
	if !q.User.Can("platform.admin") {
		return nil
	}
	ctx := q.Context()
	out := []store.Row{}
	if fresh, err := s.get(ctx, "apps", store.Int(app["id"])); err == nil {
		if suggestion := appTierTargetSuggestion(q, fresh, ns, org, repo); suggestion != nil {
			out = append(out, suggestion)
		}
	}
	if matchedReg != nil && org != "" && registryOrganization.MatchString(org) {
		rows, err := s.DB.Query(ctx, "SELECT 1 FROM project_registry_orgs WHERE project_id=$1 AND registry_id=$2 AND namespace=$3", app["project_id"], matchedReg["id"], org)
		if err == nil && len(rows) == 0 {
			out = append(out, store.Row{"type": "project_registry_grant", "project_id": app["project_id"], "registry_id": matchedReg["id"],
				"registry_name": matchedReg["name"], "organization": org, "allowed": q.User.Can("project.manage")})
		}
	}
	if envID := store.Int(ns["environment_id"]); envID > 0 {
		rows, err := s.DB.Query(ctx, "SELECT requirement FROM environment_selections WHERE environment_id=$1 AND requirement IN ('cluster','swr')", envID)
		if err == nil {
			have := map[string]bool{}
			for _, r := range rows {
				have[store.String(r["requirement"])] = true
			}
			if !have["cluster"] {
				out = append(out, store.Row{"type": "environment_slot", "environment_id": envID, "requirement": "cluster", "target_id": ns["cluster_id"], "allowed": q.User.In("environment", envID, "environment.config")})
			}
			if !have["swr"] && matchedReg != nil {
				out = append(out, store.Row{"type": "environment_slot", "environment_id": envID, "requirement": "swr", "target_id": matchedReg["id"], "target_name": matchedReg["name"], "allowed": q.User.In("environment", envID, "environment.config")})
			}
		}
	}
	return out
}
