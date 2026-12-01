package server

import (
	"context"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

func validRequirementName(typ, name string) bool {
	if elbDisplayName(typ) {
		return name == "" || validateResourceName(typ, name) == nil
	}
	return len(name) <= 128 && !strings.ContainsAny(name, "/\r\n\t")
}

// A DU declares resource types, optionally qualified by an instance name or binding alias.
func unitRequirementInput(raw any) ([]string, error) {
	values, ok := raw.([]any)
	if !ok || len(values) > 100 {
		return nil, invalid("部署单元资源要求应为不超过 100 项的列表")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, v := range values {
		entry, ok := v.(string)
		typ, name, named := strings.Cut(strings.TrimSpace(entry), "/")
		typ, name = strings.TrimSpace(typ), strings.TrimSpace(name)
		if !ok || delivery.ResourceTypes[typ] == nil || named && (name == "" || !validRequirementName(typ, name)) {
			return nil, invalid("请选择可绑定的资源类型，可附加实例名或别名")
		}
		key := resourceRequirementKey(typ, name)
		if seen[key] {
			return nil, invalid("部署单元资源要求重复：" + key)
		}
		seen[key] = true
		out = append(out, key)
	}
	return out, nil
}

type unitResourceNeed struct {
	Key    string `json:"key"`
	Type   string `json:"type"`
	Name   string `json:"name,omitempty"`
	Source string `json:"source"`
	Bound  bool   `json:"bound"`
}

// Both the binding editor and the release gate resolve the same declarations against the same pins.
func (s *Server) unitResourceNeeds(ctx context.Context, svc, ns, profile store.Row, pins []store.Row) ([]unitResourceNeed, error) {
	available := map[string]bool{"cluster": true, "namespace": true}
	for _, p := range pins {
		typ := store.String(p["type"])
		available[typ] = true
		for _, field := range []string{"name", "alias"} {
			if name := store.String(p[field]); name != "" {
				available[resourceRequirementKey(typ, name)] = true
			}
		}
	}
	app := store.String(svc["app_id"])
	groups := []struct {
		source  string
		entries any
	}{
		{"命名空间模板", profile["required_resources"]},
		{"应用模板", store.Object(store.Object(profile["applications"])[app])["required_resources"]},
		{"部署单元", svc["unit_resource_requirements"]},
	}
	out := []unitResourceNeed{}
	seen := map[string]bool{}
	for _, group := range groups {
		declarations, err := templateRequirements(group.entries)
		if err != nil {
			return nil, err
		}
		for _, entry := range declarations {
			r := store.Object(entry)
			if r["required"] != nil && !store.Bool(r["required"]) {
				continue
			}
			typ, name := resourceDeclaration(r)
			key := resourceRequirementKey(typ, name)
			if seen[key] {
				continue
			}
			seen[key] = true
			if typ == "image_secret" {
				secret := store.String(profile["image_pull_secret"])
				receipt, err := s.DB.One(ctx, "SELECT COUNT(*) AS n FROM environment_preparations WHERE environment_id=$1 AND namespace_id=$2 AND status='success' AND secret_mode IN ('reference','manage') AND secret_name=$3", ns["environment_id"], ns["id"], secret)
				if err != nil {
					return nil, err
				}
				available[key] = store.Int(receipt["n"]) > 0 && (name == "" || name == secret)
			}
			out = append(out, unitResourceNeed{Key: key, Type: typ, Name: name, Source: group.source, Bound: available[key]})
		}
	}
	return out, nil
}
