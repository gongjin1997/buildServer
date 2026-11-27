package server

import (
	"context"
	"strings"
	"swr.local/swr-builder/internal/store"
)

// ingressEntry 遵循服务绑定 > 命名空间选择 > 环境默认，并固定解析出的资源版本。
func (s *Server) ingressEntry(ctx context.Context, svc, ns, profile store.Row) (store.Row, []any, error) {
	bindings, e := s.serviceBindingPins(ctx, store.Int(svc["id"]))
	versions := map[int64]int64{}
	if eid := store.Int(ns["environment_id"]); eid > 0 {
		rows, err := s.DB.Query(ctx, "SELECT target_id,target_version FROM environment_selections WHERE environment_id=$1 AND target_type IN ('elb','elb_certificate')", eid)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			versions[store.Int(r["target_id"])] = store.Int(r["target_version"])
		}
	}

	if e != nil {
		return nil, nil, e
	}
	choice := store.Object(profile["ingress"])
	if store.Int(choice["elb"]) == 0 && store.Int(ns["environment_id"]) > 0 {
		env, e := s.get(ctx, "environments", store.Int(ns["environment_id"]))
		if e != nil {
			return nil, nil, e
		}
		choice = store.Object(env["ingress"])
	}
	elb := store.Int(choice["elb"])
	certificates := store.Array(choice["certificates"])
	boundCerts := []any{}
	boundELB := false
	for _, r := range bindings {
		if r["type"] != "elb" && r["type"] != "elb_certificate" {
			continue
		}
		r["id"] = r["resource_id"]
		versions[store.Int(r["id"])] = store.Int(r["version"])
		if r["type"] == "elb" {
			if boundELB {
				return nil, nil, invalid("服务只能绑定一个 ELB")
			}
			elb = store.Int(r["id"])
			boundELB = true
		} else {
			boundCerts = append(boundCerts, r["id"])
		}
	}
	if len(boundCerts) > 0 {
		certificates = boundCerts
	}
	if elb == 0 {
		if id := store.Int(profile["ingress_profile_id"]); id > 0 {
			r, e := s.get(ctx, "ingress_profiles", id)
			if e != nil {
				return nil, nil, e
			}
			return store.Object(r["spec"]), []any{store.Row{"ingress_profile_id": id, "version": r["version"]}}, nil
		}
		return nil, nil, nil
	}
	refs := append([]any{elb}, certificates...)
	pins := []any{}
	attrs := []store.Row{}
	for i, id := range refs {
		r, e := s.DB.One(ctx, "SELECT r.*,v.number AS version,v.attributes FROM resources r JOIN resource_versions v ON v.resource_id=r.id WHERE r.id=$1 AND r.deleted_at IS NULL AND ((v.number=$2 AND $2>0) OR (v.id=r.current_version_id AND $2=0))", id, versions[store.Int(id)])
		if e != nil {
			return nil, nil, invalid("入口引用的资源已删除或没有有效版本")
		}
		want := "elb_certificate"
		if i == 0 {
			want = "elb"
		}
		if r["type"] != want {
			return nil, nil, invalid("入口资源类型不匹配")
		}
		scope, sid := store.String(r["scope_type"]), store.Int(r["scope_id"])
		if !(scope == "platform" || scope == "environment" && sid == store.Int(ns["environment_id"]) || scope == "namespace" && sid == store.Int(ns["id"])) {
			return nil, nil, invalid("入口资源不属于当前环境或命名空间")
		}
		a := store.Object(r["attributes"])
		if store.String(a["instance_id"]) == "" {
			return nil, nil, invalid("入口资源缺少实例标识")
		}
		attrs = append(attrs, a)
		pins = append(pins, store.Row{"resource_id": id, "type": r["type"], "version": r["version"]})
	}
	a := attrs[0]
	entry := store.Row{"elb_id": a["instance_id"], "elb_class": a["elb_class"], "ingress_class": a["ingress_class"], "port": a["port"], "annotations": store.Object(a["annotations"]), "url_match_mode": a["url_match_mode"]}
	if master := strings.TrimSpace(store.String(a["listener_master_ingress"])); master != "" {
		entry["listener_master_ingress"] = master
	}
	if store.String(entry["elb_class"]) == "" {
		entry["elb_class"] = "performance"
	}
	if store.String(entry["ingress_class"]) == "" {
		entry["ingress_class"] = "cce"
	}
	if store.Int(entry["port"]) == 0 {
		entry["port"] = 443
	}
	ids := []any{}
	for _, c := range attrs[1:] {
		ids = append(ids, c["instance_id"])
	}
	entry["certificate_ids"] = ids
	return entry, pins, nil
}
