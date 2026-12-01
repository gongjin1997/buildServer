package server

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/store"
)

type certificateDestination struct {
	app, unit, version                                 int64
	projectName, appName, unitName, namespace, cluster string
	inherited, write                                   bool
}

func (c certificateDestination) scope() string {
	if c.unit > 0 {
		return "部署单元"
	}
	return "应用模板"
}
func (c certificateDestination) cells() map[string]string {
	return map[string]string{"归属": c.scope(), "项目": c.projectName, "应用": c.appName, "部署单元": c.unitName, "命名空间": c.namespace, "集群": c.cluster}
}

func (s *Server) certificateDestinations(q *Request, t transferTarget) ([]certificateDestination, error) {
	out := []certificateDestination{}
	if t.unit == nil {
		rows, e := s.DB.Query(q.Context(), `SELECT a.id,a.project_id,a.name,p.name AS project_name,COALESCE(t.version,0) AS version FROM apps a JOIN projects p ON p.id=a.project_id AND p.deleted_at IS NULL LEFT JOIN environment_app_templates t ON t.app_id=a.id AND t.environment_id=$1 WHERE a.deleted_at IS NULL ORDER BY p.name,a.name`, q.ID())
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			if q.User.In("project", store.Int(r["project_id"]), "app.view") {
				out = append(out, certificateDestination{app: store.Int(r["id"]), version: store.Int(r["version"]), projectName: store.String(r["project_name"]), appName: store.String(r["name"]), write: q.User.In("environment", q.ID(), "environment.config")})
			}
		}
	}
	rows, e := s.DB.Query(q.Context(), serviceSelect+" WHERE s.deleted_at IS NULL AND n.deleted_at IS NULL AND n.environment_id=$1 AND ($2=0 OR s.id=$2) ORDER BY p.name,a.name,n.name,s.name", q.ID(), store.Int(t.unit["id"]))
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		if !s.serviceAllowed(q, r, "view") {
			continue
		}
		out = append(out, certificateDestination{app: store.Int(r["app_id"]), unit: store.Int(r["id"]), version: store.Int(r["unit_version"]), projectName: store.String(r["project_name"]), appName: store.String(r["app_name"]), unitName: store.String(r["name"]), namespace: store.String(r["namespace_name"]), cluster: store.String(r["cluster_name"]), write: s.serviceAllowed(q, r, "service.config") && store.Object(r["spec_json"])["mode"] != "image_only", inherited: store.Bool(r["environment_bound"]) && !store.Bool(r["own_certificate_refs"])})
	}
	return out, nil
}
func (s *Server) certificatePinsFor(q *Request, d certificateDestination) ([]store.Row, error) {
	if d.unit == 0 || d.inherited {
		return s.templatePins(q.Context(), q.ID(), d.app)
	}
	return s.unitCertificateRows(q.Context(), d.unit)
}
func (s *Server) certificateTransferRows(q *Request, t transferTarget) ([]map[string]string, error) {
	out := []map[string]string{}
	params := q.R.URL.Query()
	filtered := params.Get("q") != "" || params.Get("kind") != ""
	matches := map[int64]bool{}
	if t.unit == nil || filtered {
		library, e := s.certificateLibrary(q.Context(), q.ID(), t.unit == nil)
		if e != nil {
			return nil, e
		}
		for _, v := range library {
			if !certificateMatches(q, v) {
				continue
			}
			matches[store.Int(v["id"])] = true
			if t.unit == nil {
				c := map[string]string{"归属": "证书库", "证书名称": store.String(v["name"]), "版本": store.String(v["version"]), "文件名": store.String(v["filename"]), "操作": "参考"}
				if store.Bool(v["is_common"]) {
					c["归属"] = "公共证书"
					if c["文件名"] == "" {
						c["文件名"] = store.String(v["common_key"])
					}
					c["挂载路径"] = strings.TrimRight(store.String(v["default_mount_path"]), "/") + "/" + c["文件名"]
				}
				out = append(out, c)
			}
		}
	}
	dest, e := s.certificateDestinations(q, t)
	if e != nil {
		return nil, e
	}
	for _, d := range dest {
		pins, er := s.certificatePinsFor(q, d)
		if er != nil {
			return nil, er
		}
		if t.unit != nil {
			common, err := s.commonCertificatePins(q.Context(), q.ID())
			if err != nil {
				return nil, err
			}
			pins = mergeCommonCertificates(pins, common)
		}
		for _, pin := range pins {
			if filtered && !matches[store.Int(pin["certificate_id"])] {
				continue
			}
			c := d.cells()
			c["证书名称"], c["版本"], c["挂载路径"], c["文件名"] = store.String(pin["name"]), store.String(pin["version"]), store.String(pin["mount_path"]), store.String(pin["filename"])
			c["操作"] = "挂载"
			if d.inherited || !d.write || store.Bool(pin["is_common"]) {
				c["操作"] = "参考"
			}
			out = append(out, c)
		}
	}
	return out, nil
}

type certificateImportGroup struct {
	certificateDestination
	pins              map[int64]store.Row
	seen              map[int64]bool
	original          string
	restored, changed bool
	rows              []int
}

func matchCertDestination(all []certificateDestination, scope string, c map[string]string, selected bool) (certificateDestination, error) {
	if scope == "" && selected {
		scope = "部署单元"
	}
	if scope != "部署单元" && scope != "应用模板" {
		return certificateDestination{}, invalid("归属应为部署单元或应用模板")
	}
	if !selected && (strings.TrimSpace(c["应用"]) == "" || scope == "部署单元" && (strings.TrimSpace(c["部署单元"]) == "" || strings.TrimSpace(c["命名空间"]) == "")) {
		return certificateDestination{}, invalid("请填写目标应用，部署单元还需填写单元和命名空间")
	}
	var matches []certificateDestination
	for _, d := range all {
		if d.scope() != scope {
			continue
		}
		match := true
		for _, item := range []struct{ k, v string }{{"项目", d.projectName}, {"应用", d.appName}, {"部署单元", d.unitName}, {"命名空间", d.namespace}, {"集群", d.cluster}} {
			if v := strings.TrimSpace(c[item.k]); v != "" && v != item.v {
				match = false
				break
			}
		}
		if match {
			matches = append(matches, d)
		}
	}
	if len(matches) != 1 {
		return certificateDestination{}, invalid("证书挂载目标缺失或重名，请核对应用、单元和集群")
	}
	if !matches[0].write {
		return certificateDestination{}, forbidden()
	}
	return matches[0], nil
}
func (s *Server) planCertificateTransfer(q *Request, tx *sql.Tx, t transferTarget, book configxlsx.Sheet) (transferPlan, error) {
	p := newSheetPlan()
	all, err := s.certificateDestinations(q, t)
	if err != nil {
		return p, err
	}
	versions, err := s.DB.Query(q.Context(), "SELECT c.id,c.name,v.id AS version_id,v.number AS version FROM certificates c JOIN certificate_versions v ON v.certificate_id=c.id WHERE c.environment_id=$1 AND c.deleted_at IS NULL", q.ID())
	if err != nil {
		return p, err
	}
	certs := map[string]map[int64]store.Row{}
	for _, r := range versions {
		name := store.String(r["name"])
		if certs[name] == nil {
			certs[name] = map[int64]store.Row{}
		}
		certs[name][store.Int(r["version"])] = r
	}
	groups := map[[2]int64]*certificateImportGroup{}
	ordered := []*certificateImportGroup{}
	for _, row := range book.Rows {
		c := row.Cells
		act := strings.TrimSpace(c["操作"])
		name := strings.TrimSpace(c["证书名称"])
		out := store.Row{"row": row.Number, "key": name}
		if name == "" {
			out["key"] = c["部署单元"]
		}
		p.rows = append(p.rows, out)
		if act == "参考" {
			out["action"], out["message"] = "skip", "保留目标证书和继承关系"
			continue
		}
		d, e := matchCertDestination(all, c["归属"], c, t.unit != nil)
		if e != nil {
			out["action"], out["message"] = "error", e.Error()
			continue
		}
		k := [2]int64{d.app, d.unit}
		g := groups[k]
		if g == nil {
			list, e := s.certificatePinsFor(q, d)
			if e != nil {
				return p, e
			}
			g = &certificateImportGroup{certificateDestination: d, pins: map[int64]store.Row{}, seen: map[int64]bool{}, original: store.Digest(list)}
			for _, r := range list {
				g.pins[store.Int(r["certificate_id"])] = r
			}
			groups[k] = g
			ordered = append(ordered, g)
			p.versions = append(p.versions, fmt.Sprintf("%d/%d/%d/%s", d.app, d.unit, d.version, g.original))
		}
		g.rows = append(g.rows, len(p.rows)-1)
		if e = g.change(certs[name], name, c, act, out); e != nil {
			var problem *APIError
			if !errors.As(e, &problem) {
				return p, e
			}
			out["action"], out["message"] = "error", problem.Detail
		}
	}
	for _, g := range ordered {
		byPath := map[string]bool{}
		invalidGroup := ""
		if len(g.pins) > 40 {
			invalidGroup = "每个目标最多挂载 40 个证书"
		}
		for _, r := range g.pins {
			path := store.String(r["mount_path"])
			if byPath[path] {
				invalidGroup = "同一目标的挂载路径重复"
			}
			byPath[path] = true
		}
		if g.restored && len(g.rows) > 1 {
			invalidGroup = "恢复模板须单独填写一行"
		}
		if invalidGroup != "" {
			for _, i := range g.rows {
				p.rows[i]["action"], p.rows[i]["message"] = "error", invalidGroup
			}
			continue
		}
		p.versions = append(p.versions, store.Digest(g.pins))
		if g.changed {
			p.edits = append(p.edits, transferEdit{save: func() error { return s.saveCertImportGroup(q, tx, g) }})
		}
	}
	for _, r := range p.rows {
		p.counts[store.String(r["action"])]++
		p.versions = append(p.versions, store.Digest(r))
	}
	return p, nil
}
func (g *certificateImportGroup) change(versions map[int64]store.Row, name string, c map[string]string, act string, out store.Row) error {
	if act == "恢复模板" {
		if g.unit == 0 {
			return invalid("只有部署单元可恢复模板")
		}
		g.restored = true
		out["action"] = "unchanged"
		if !g.inherited {
			g.changed = true
			out["action"], out["message"] = "update", "恢复模板挂载"
		}
		return nil
	}
	if act != "" && act != "挂载" && act != "卸载" {
		return invalid("操作应为挂载、卸载、恢复模板或参考")
	}
	if name == "" || len(versions) == 0 {
		return invalid("请先在目标环境上传所需证书")
	}
	version, err := strconv.ParseInt(c["版本"], 10, 64)
	var v store.Row
	if act == "卸载" {
		for _, r := range versions {
			v = r
			break
		}
	} else if err == nil && version > 0 {
		v = versions[version]
	}
	if v == nil {
		return invalid("请填写目标环境中已上传的证书版本")
	}
	id := store.Int(v["id"])
	if g.seen[id] {
		return invalid("同一目标重复填写了这份证书")
	}
	g.seen[id] = true
	old := g.pins[id]
	out["action"] = "unchanged"
	if old != nil {
		out["before"] = fmt.Sprintf("v%v · %s", old["version"], old["mount_path"])
	}
	if act == "卸载" {
		if old != nil {
			g.changed = true
			out["action"], out["message"] = "update", "卸载指定证书"
			delete(g.pins, id)
		}
		return nil
	}
	path := strings.TrimSpace(c["挂载路径"])
	if !validMount(path) {
		return invalid("请填写证书的完整绝对挂载路径")
	}
	out["after"] = fmt.Sprintf("v%d · %s", version, path)
	if old != nil && store.Int(old["version"]) == version && old["mount_path"] == path && !g.inherited {
		return nil
	}
	out["action"] = "update"
	if old == nil {
		out["action"] = "create"
	}
	g.changed = true
	g.pins[id] = store.Row{"certificate_id": id, "version_id": v["version_id"], "version": version, "mount_path": path}
	return nil
}
func (s *Server) saveCertImportGroup(q *Request, tx *sql.Tx, g *certificateImportGroup) error {
	ctx := q.Context()
	rows := []any{}
	ids := make([]int64, 0, len(g.pins))
	for id := range g.pins {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		rows = append(rows, g.pins[id])
	}
	if g.unit != 0 {
		if _, e := tx.ExecContext(ctx, "UPDATE services SET own_certificate_refs=$1 WHERE id=$2", !g.restored, g.unit); e != nil {
			return e
		}
		if g.restored {
			rows = nil
		}
		if e := s.saveUnitCertificates(q, tx, g.unit, rows); e != nil {
			return e
		}
		return bumpUnit(ctx, tx, g.unit)
	}
	if g.version == 0 {
		if _, e := tx.ExecContext(ctx, "INSERT INTO environment_app_templates(environment_id,app_id,spec,version) VALUES($1,$2,'{}',1)", q.ID(), g.app); e != nil {
			return e
		}
	} else if _, e := tx.ExecContext(ctx, "UPDATE environment_app_templates SET version=version+1 WHERE environment_id=$1 AND app_id=$2", q.ID(), g.app); e != nil {
		return e
	}
	return s.saveTemplateCertificates(q, tx, g.app, rows)
}
