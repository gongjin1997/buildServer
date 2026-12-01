package server

import (
	"sort"
	"strings"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// The reference is a dictionary for filling an offline template. It contains no environment values.
func (s *Server) transferReference(q *Request, t transferTarget) ([][]string, error) {
	if t.view == "certificates" {
		rows := [][]string{{"目标环境证书", "版本", "文件名"}}
		certs, e := s.DB.Query(q.Context(), "SELECT c.name,v.number,v.filename FROM certificates c JOIN certificate_versions v ON v.certificate_id=c.id WHERE c.environment_id=$1 AND c.deleted_at IS NULL ORDER BY c.name,v.number", q.ID())
		if e != nil {
			return nil, e
		}
		for _, c := range certs {
			rows = append(rows, []string{store.String(c["name"]), store.String(c["number"]), store.String(c["filename"])})
		}
		missing, err := s.DB.Query(q.Context(), `SELECT k.key_name FROM common_certificate_keys k
			WHERE NOT EXISTS (SELECT 1 FROM certificates c WHERE c.environment_id=$1 AND c.common_key=k.key_name AND c.deleted_at IS NULL)
			ORDER BY k.display_order`, q.ID())
		if err != nil {
			return nil, err
		}
		for _, key := range missing {
			name := store.String(key["key_name"])
			rows = append(rows, []string{name, "", name})
		}
		return rows, nil
	}
	if t.view == "resources" || t.view == "bindings" {
		rows := [][]string{{"资源类型", "中文名称", "上级资源类型", "属性名", "格式", "必填", "敏感", "填写说明"}}
		var types []string
		for k := range delivery.ResourceTypes {
			types = append(types, k)
		}
		sort.Strings(types)
		for _, typ := range types {
			spec := delivery.ResourceTypes[typ]
			attrs := store.Object(spec["attributes"])
			var keys []string
			for k := range attrs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				d := store.Object(attrs[k])
				hints := []string{store.String(d["label"])}
				for _, p := range []string{"hint", "pattern"} {
					if x := store.String(d[p]); x != "" {
						hints = append(hints, x)
					}
				}
				if len(store.Array(d["choices"])) > 0 {
					hints = append(hints, strings.Join(store.Strings(d["choices"]), " / "))
				}
				rows = append(rows, []string{typ, store.String(spec["label"]), store.String(spec["parent"]), k, store.String(d["type"]), yesNo(d["required"]), yesNo(d["secret"]), strings.Join(hints, " · ")})
			}
		}
		return rows, nil
	}
	list, e := s.DB.Query(q.Context(), "SELECT c.key_name,c.category,c.level,c.definition,c.app_id FROM environment_catalog c WHERE c.environment_id=$1 AND c.deleted_at IS NULL AND (c.app_id=0 OR c.app_id=$2) ORDER BY c.key_name,c.category,c.level", q.ID(), t.target.App)
	if e != nil {
		return nil, e
	}
	rows := [][]string{{"配置键", "用途", "分类", "定义层级", "分组", "填写说明"}}
	for _, r := range list {
		d := store.Object(r["definition"])
		category := store.String(r["category"])
		if category == "architecture" || (category == "request") != (t.view == "request") {
			continue
		}
		if t.view != "request" && store.Bool(d["secret"]) != (t.view == "sensitive") {
			continue
		}
		if owner := store.Int(d["owner_unit"]); owner != 0 && owner != t.target.Service {
			continue
		}
		hints := store.String(d["description"])
		if f, ok := delivery.StructuralFields[store.String(r["key_name"])]; ok {
			hints = f.Type + " " + hints
		}
		if choices := store.Strings(store.Object(d["constraints"])["choices"]); len(choices) > 0 {
			hints += " " + strings.Join(choices, " / ")
		}
		rows = append(rows, []string{store.String(r["key_name"]), kindNames[fieldKind(d)], categoryNames[category], transferLevel(r), strings.Join(store.Strings(d["groups"]), "、"), strings.TrimSpace(hints)})
	}
	if t.unit != nil && (t.view == "unit" || t.view == "sensitive") && store.Int(t.unit["config_artifact_version_id"]) > 0 {
		version, err := s.DB.One(q.Context(), "SELECT version,manifest FROM app_config_artifacts WHERE app_id=$1 AND id=$2", t.unit["app_id"], t.unit["config_artifact_version_id"])
		if err != nil {
			return nil, err
		}
		manifest := store.Object(version["manifest"])
		confidential := map[string]bool{}
		for _, key := range store.Strings(manifest["sensitive_refs"]) {
			confidential[key] = true
		}
		keys := append(store.Strings(manifest["ordinary_refs"]), store.Strings(manifest["sensitive_refs"])...)
		sort.Strings(keys)
		seen := map[string]bool{}
		for _, r := range rows[1:] {
			seen[r[0]] = true
		}
		for _, key := range keys {
			secret := confidential[key] || sensitiveCatalogKeys[key]
			if seen[key] || secret != (t.view == "sensitive") {
				continue
			}
			kind, hint := "env", "按引用提供环境值、绑定资源，或在服务中标明运行期来源。"
			if secret {
				kind, hint = "secret_env", "在敏感配置中供值或绑定敏感资源属性。"
			}
			rows = append(rows, []string{key, kindNames[kind], categoryNames["runtime"], "部署单元", "配置制品 " + store.String(version["version"]), hint})
			seen[key] = true
		}
	}
	return rows, nil
}
