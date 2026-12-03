package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

var bindingScopes = map[string]string{"environment": "环境", "namespace": "命名空间", "platform": "平台"}

func scopePinText(r store.Row) string {
	name := store.String(r["type"]) + "/" + store.String(r["name"])
	if scope := bindingScopes[store.String(r["scope_type"])]; scope != "" {
		name = scope + "/" + name
	}
	// Only a pinned binding names its version; others follow the resource, as in XAC.
	if v := store.Int(r["version"]); v > 0 && (r["pinned"] == nil || store.Bool(r["pinned"])) {
		name += "@" + store.String(v)
	}
	if a := store.String(r["alias"]); a != "" {
		name += "#" + a
	}
	return name
}

func (s *Server) sheetUnitPins(q *Request, unit int64) ([]store.Row, error) {
	return s.DB.Query(q.Context(), `SELECT r.id AS resource_id,r.name,r.type,r.scope_type,r.scope_id,b.alias,b.resource_order,coalesce(b.pinned_version,v.number) AS version,(b.pinned_version IS NOT NULL) AS pinned,b.pinned_chain AS chain FROM service_resource_bindings b JOIN resources r ON r.id=b.resource_id AND r.deleted_at IS NULL JOIN resource_versions v ON v.id=r.current_version_id WHERE b.service_id=$1 ORDER BY b.resource_type,b.resource_order,r.id`, unit)
}
func bindingTexts(pins []store.Row) string {
	lines := make([]string, 0, len(pins))
	for _, r := range pins {
		lines = append(lines, scopePinText(r))
	}
	return strings.Join(lines, "\n")
}

func (s *Server) bindingTransferRows(q *Request, t transferTarget) ([]map[string]string, error) {
	units, e := s.DB.Query(q.Context(), serviceSelect+" WHERE n.environment_id=$1 AND n.deleted_at IS NULL AND s.deleted_at IS NULL ORDER BY p.name,a.name,n.name,s.name", q.ID())
	if e != nil {
		return nil, e
	}
	out := []map[string]string{}
	for _, unit := range units {
		if !matchContext(q, unit, "project_id", "app_id") || !s.serviceAllowed(q, unit, "view") {
			continue
		}
		pins, e := s.sheetUnitPins(q, store.Int(unit["id"]))
		if e != nil {
			return nil, e
		}
		status := ""
		spec := store.Object(unit["spec_json"])
		if spec["mode"] == "image_only" {
			status = "镜像纳管（只读）"
		}
		for _, p := range pins {
			if !s.resourceAllowed(q, p, false) {
				status = "只读"
				pins = nil
				break
			}
		}
		attrs := store.Object(unit["unit_attributes"])
		row := map[string]string{"项目": store.String(unit["project_name"]), "应用": store.String(unit["app_name"]), "部署单元": store.String(unit["name"]), "命名空间": store.String(unit["namespace_name"]), "集群": store.String(unit["cluster_name"]), "工作负载": delivery.WorkloadKind(spec), "资源绑定": bindingTexts(pins), "状态": status}
		for _, k := range []string{"appId", "opAccount", "templateRenterScope", "serviceCode", "containerType"} {
			row[k] = store.String(attrs[k])
		}
		out = append(out, row)
	}
	return out, nil
}

// deployArchRows lists the environment's deployment units in XAC's DeployArch layout: the unit's identity fields and,
// for each XAC resource type, the instances the unit uses (its own bindings, then inherited application ones). The
// CCE cluster and namespace come from where the unit runs.
func (s *Server) deployArchRows(q *Request) ([]map[string]string, error) {
	ctx := q.Context()
	units, e := s.DB.Query(ctx, serviceSelect+" WHERE n.environment_id=$1 AND n.deleted_at IS NULL AND s.deleted_at IS NULL ORDER BY a.name,s.name,n.name", q.ID())
	if e != nil {
		return nil, e
	}
	out := []map[string]string{}
	for _, unit := range units {
		if !matchContext(q, unit, "project_id", "app_id") || !s.serviceAllowed(q, unit, "view") {
			continue
		}
		id := store.Int(unit["id"])
		attrs, err := s.deploymentAttributes(ctx, unitTarget{Environment: q.ID(), App: store.Int(unit["app_id"]), Service: id})
		if err != nil {
			return nil, err
		}
		pins, err := s.serviceBindingPins(ctx, id)
		if err != nil {
			return nil, err
		}
		names := map[string][]string{}
		for _, p := range pins {
			// Binding pins carry no scope; read it so the caller's resource visibility applies.
			scope, err := s.DB.One(ctx, "SELECT scope_type,scope_id FROM resources WHERE id=$1", p["resource_id"])
			if err != nil {
				return nil, err
			}
			visible := store.Clone(p)
			visible["scope_type"], visible["scope_id"] = scope["scope_type"], scope["scope_id"]
			if s.resourceAllowed(q, visible, false) {
				names[store.String(p["type"])] = append(names[store.String(p["type"])], store.String(p["name"]))
			}
		}
		container := store.String(attrs["containerType"])
		if container == "" {
			container = "cce"
		}
		row := map[string]string{"productName": store.String(unit["app_name"]), "duName": store.String(unit["name"]),
			"appId": store.String(attrs["appId"]), "containerType": container, "opAccount": store.String(attrs["opAccount"]),
			"templateRenterScope":         store.String(attrs["templateRenterScope"]),
			"infrastructure::cce_cluster": store.String(unit["cluster_name"]), "application::namespace": store.String(unit["namespace_name"])}
		for _, column := range configxlsx.DeployArchColumns {
			_, key, ok := strings.Cut(column, "::")
			if !ok || key == "cce_cluster" || key == "namespace" {
				continue
			}
			if mapped := architectureTypes[key]; mapped != "" {
				key = mapped
			}
			row[column] = strings.Join(names[key], ",")
		}
		out = append(out, row)
	}
	return out, nil
}

type bindingDirectory struct{ assignments, resources []store.Row }

func (s *Server) sheetDirectory(q *Request) (bindingDirectory, error) {
	var d bindingDirectory
	rows, e := s.DB.Query(q.Context(), `SELECT p.id AS project_id,p.name AS project_name,p.slug,a.id AS app_id,a.name AS app_name,n.id AS namespace_id,n.name AS namespace_name,c.name AS cluster_name
 FROM projects p JOIN apps a ON a.project_id=p.id JOIN project_namespaces pn ON pn.project_id=p.id JOIN namespaces n ON n.id=pn.namespace_id JOIN clusters c ON c.id=n.cluster_id
 WHERE n.environment_id=$1 AND p.deleted_at IS NULL AND a.deleted_at IS NULL AND n.deleted_at IS NULL AND c.deleted_at IS NULL ORDER BY a.id,n.id`, q.ID())
	if e != nil {
		return d, e
	}
	for _, r := range rows {
		if !matchContext(q, r, "project_id", "app_id") || !q.User.In("project", store.Int(r["project_id"]), "app.view") {
			continue
		}
		n := store.Int(r["namespace_id"])
		if q.User.In("namespace", n, "namespace.view") || q.User.In("namespace", n, "service.create") || q.User.In("namespace", n, "service.config") {
			d.assignments = append(d.assignments, r)
		}
	}
	d.resources, e = s.bindingResources(q)
	return d, e
}
func nativeArchitectureCells(c map[string]string) (map[string]string, error) {
	result := map[string]string{"应用": c["productName"], "部署单元": c["duName"], "命名空间": c["application::namespace"], "集群": c["infrastructure::cce_cluster"]}
	for _, k := range []string{"appId", "opAccount", "templateRenterScope", "serviceCode", "containerType"} {
		result[k] = c[k]
	}
	if _, err := cceContainerType(c["containerType"]); err != nil {
		return result, err
	}
	colNames := make([]string, 0, len(c))
	for name := range c {
		colNames = append(colNames, name)
	}
	sort.Strings(colNames)
	pins := []string{}
	for _, name := range colNames {
		v := c[name]
		ns, k, ok := strings.Cut(name, "::")
		if !ok || ns != "infrastructure" && ns != "application" || k == "namespace" || k == "cce_cluster" {
			continue
		}
		if typ := architectureTypes[k]; typ != "" {
			k = typ
		}
		v = strings.TrimSpace(v)
		if v == "" || v == "-" || v == "--" || v == "无" {
			continue
		}
		if delivery.ResourceTypes[k] == nil {
			return result, invalid("无法匹配 XAC 资源类型 " + k)
		}
		for _, n := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			if trimmed := strings.TrimSpace(n); trimmed != "" {
				pins = append(pins, k+"/"+trimmed)
			}
		}
	}
	result["资源绑定"] = strings.Join(pins, "\n")
	return result, nil
}
func (d bindingDirectory) assignment(c map[string]string, xac bool) (store.Row, error) {
	project, app, nid, cluster := strings.TrimSpace(c["项目"]), strings.TrimSpace(c["应用"]), strings.TrimSpace(c["命名空间"]), strings.TrimSpace(c["集群"])
	if app == "" || nid == "" {
		return nil, invalid("请填写应用和命名空间")
	}
	var hit store.Row
	for _, a := range d.assignments {
		if a["namespace_name"] != nid || cluster != "" && a["cluster_name"] != cluster || project != "" && project != a["project_name"] && project != a["slug"] {
			continue
		}
		if a["app_name"] != app && !(xac && (a["project_name"] == app || a["slug"] == app) && a["app_name"] == c["部署单元"]) {
			continue
		}
		if hit != nil {
			return nil, invalid("匹配到多个目标，请明确项目和集群")
		}
		hit = a
	}
	if hit == nil {
		return nil, invalid("目标项目、应用与命名空间没有匹配到有权使用的分配，请核对名称或先分配")
	}
	return hit, nil
}

func (s *Server) namedPins(q *Request, tx *sql.Tx, d bindingDirectory, nid int64, text string) ([]store.Row, error) {
	raw := []any{}
	if strings.TrimSpace(text) != "清空" {
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			path, alias, _ := strings.Cut(line, "#")
			path, ver, hasVersion := strings.Cut(path, "@")
			var version int64
			if hasVersion {
				var err error
				version, err = strconv.ParseInt(ver, 10, 64)
				if err != nil || version < 1 {
					return nil, invalid("资源版本必须为正整数")
				}
			}
			parts := strings.Split(path, "/")
			if len(parts) < 2 || len(parts) > 3 {
				return nil, invalid("资源引用格式应为 类型/名称@版本#用途别名")
			}
			kind, name := parts[len(parts)-2], parts[len(parts)-1]
			var found store.Row
			for _, r := range d.resources {
				if r["type"] != kind || r["name"] != name || r["scope_type"] == "namespace" && store.Int(r["scope_id"]) != nid {
					continue
				}
				if len(parts) == 3 && parts[0] != bindingScopes[store.String(r["scope_type"])] && parts[0] != r["scope_type"] {
					continue
				}
				if found != nil {
					return nil, invalid("资源重名，请填写作用域：" + kind + "/" + name)
				}
				found = r
			}
			if found == nil {
				return nil, invalid("目标环境缺少可绑定资源：" + kind + "/" + name)
			}
			raw = append(raw, store.Row{"resource_id": found["id"], "alias": alias, "version": version, "follow": !hasVersion})
		}
	}
	pins, err := s.validatedPins(q, tx, nid, raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("目标资源没有指定版本，请核对资源绑定")
	}
	if err == nil {
		for _, pin := range pins {
			for _, resource := range d.resources {
				if resource["id"] == pin["resource_id"] {
					pin["scope_type"] = resource["scope_type"]
					break
				}
			}
		}
	}
	return pins, err
}
func newSheetPlan() transferPlan {
	return transferPlan{rows: []store.Row{}, counts: map[string]int{"create": 0, "update": 0, "unchanged": 0, "skip": 0, "error": 0}}
}
func (s *Server) planBindingTransfer(q *Request, tx *sql.Tx, t transferTarget, book configxlsx.Sheet) (transferPlan, error) {
	p := newSheetPlan()
	directory, err := s.sheetDirectory(q)
	if err != nil {
		return p, err
	}
	seen := map[string]bool{}
	rowsToPlan := book.Rows
	if book.XAC {
		// Merge XAC multi-schema duplicate (namespace, duName) rows cleanly by combining their resource bindings.
		type mergedRow struct {
			number int
			cells  map[string]string
			err    error
		}
		order := []string{}
		byKey := map[string]*mergedRow{}
		for _, line := range book.Rows {
			c, er := nativeArchitectureCells(line.Cells)
			key := strings.TrimSpace(c["命名空间"]) + "/" + strings.TrimSpace(c["部署单元"])
			if er != nil || strings.TrimSpace(c["命名空间"]) == "" || strings.TrimSpace(c["部署单元"]) == "" {
				unique := fmt.Sprintf("#%d", line.Number)
				order = append(order, unique)
				byKey[unique] = &mergedRow{number: line.Number, cells: c, err: er}
				continue
			}
			if prev, exists := byKey[key]; exists {
				// Preserve exact Excel arrival order across multi-schema rows so schema #0/#1/#2 indices match XAC.
				seenPins := map[string]bool{}
				mergedPins := []string{}
				for _, linePin := range strings.Split(prev.cells["资源绑定"]+"\n"+c["资源绑定"], "\n") {
					if lp := strings.TrimSpace(linePin); lp != "" && !seenPins[lp] {
						seenPins[lp] = true
						mergedPins = append(mergedPins, lp)
					}
				}
				prev.cells["资源绑定"] = strings.Join(mergedPins, "\n")
				for _, k := range []string{"appId", "opAccount", "templateRenterScope", "serviceCode", "containerType"} {
					if prev.cells[k] == "" && c[k] != "" {
						prev.cells[k] = c[k]
					}
				}
			} else {
				order = append(order, key)
				byKey[key] = &mergedRow{number: line.Number, cells: c}
			}
		}
		rowsToPlan = make([]configxlsx.Row, 0, len(order))
		for _, key := range order {
			m := byKey[key]
			if m.err != nil {
				r := store.Row{"row": m.number, "key": m.cells["部署单元"], "action": "error", "message": m.err.Error()}
				p.counts["error"]++
				p.rows = append(p.rows, r)
				p.versions = append(p.versions, store.Digest([]any{r, ""}))
				continue
			}
			rowsToPlan = append(rowsToPlan, configxlsx.Row{Number: m.number, Cells: m.cells})
		}
	}
	for _, line := range rowsToPlan {
		c := line.Cells
		var er error
		r := store.Row{"row": line.Number, "key": c["部署单元"]}
		var effect func() error
		var version string
		if er == nil {
			effect, version, er = s.planBindingRow(q, tx, directory, c, book.XAC, r, seen)
		}
		if er != nil {
			var problem *APIError
			if !errors.As(er, &problem) {
				return p, er
			}
			r["action"], r["message"] = "error", problem.Detail
		}
		if effect != nil {
			p.edits = append(p.edits, transferEdit{save: effect})
		}
		p.counts[store.String(r["action"])]++
		p.rows = append(p.rows, r)
		p.versions = append(p.versions, store.Digest([]any{r, version}))
	}
	return p, nil
}
func (s *Server) planBindingRow(q *Request, tx *sql.Tx, d bindingDirectory, c map[string]string, xac bool, out store.Row, seen map[string]bool) (func() error, string, error) {
	containerType, err := cceContainerType(c["containerType"])
	if err != nil {
		return nil, "", err
	}
	if c["containerType"] != "" {
		c["containerType"] = containerType
	}
	if strings.Contains(c["状态"], "只读") {
		out["action"], out["message"] = "skip", "在原服务纳管或授权范围内维护"
		return nil, "", nil
	}
	a, err := d.assignment(c, xac)
	if err != nil {
		return nil, "", err
	}
	name := strings.TrimSpace(c["部署单元"])
	if len(name) > 63 || !dnsName.MatchString(name) {
		return nil, "", invalid("部署单元须为 1–63 位小写 DNS 名称")
	}
	ctx := q.Context()
	nid, aid, pid := store.Int(a["namespace_id"]), store.Int(a["app_id"]), store.Int(a["project_id"])
	target := fmt.Sprintf("%d/%s", nid, name)
	if seen[target] {
		return nil, "", invalid("工作簿中同一命名空间的部署单元重复")
	}
	seen[target] = true
	existing, err := store.Query(ctx, tx, serviceSelect+" WHERE s.namespace_id=$1 AND s.name=$2 AND s.deleted_at IS NULL", nid, name)
	if err != nil {
		return nil, "", err
	}
	attrs := store.Row{}
	var svc store.Row
	var original []store.Row
	if len(existing) > 0 {
		svc = existing[0]
		if store.Int(svc["app_id"]) != aid {
			return nil, "", invalid("同名部署单元已分配给其他应用")
		}
		if !s.serviceAllowed(q, svc, "service.config") {
			return nil, "", forbidden()
		}
		svc["spec"] = store.Object(svc["spec_json"])
		if store.Object(svc["spec"])["mode"] == "image_only" {
			return nil, "", conflict("请先按接管流程处理仅纳管镜像的服务")
		}
		if c["工作负载"] != "" && c["工作负载"] != delivery.WorkloadKind(store.Object(svc["spec"])) {
			return nil, "", invalid("已有单元的工作负载类型与表格不符")
		}
		attrs = store.Object(svc["unit_attributes"])
		original, err = s.sheetUnitPins(q, store.Int(svc["id"]))
		if err != nil {
			return nil, "", err
		}
		for _, pin := range original {
			if !s.resourceAllowed(q, pin, false) {
				return nil, "", forbidden()
			}
		}
	} else if !q.User.In("namespace", nid, "service.create") {
		return nil, "", forbidden()
	}
	attrsBefore := store.JSON(attrs)
	for _, k := range []string{"appId", "opAccount", "templateRenterScope", "serviceCode", "containerType"} {
		if c[k] != "" {
			if len(c[k]) > 128 {
				return nil, "", invalid(k + " 最多 128 字节")
			}
			attrs[k] = c[k]
		}
	}
	pins := original
	if strings.TrimSpace(c["资源绑定"]) != "" {
		pins, err = s.namedPins(q, tx, d, nid, c["资源绑定"])
		if err != nil {
			return nil, "", err
		}
	}
	if svc != nil {
		// An alias change does not repin the parent chain of an unchanged resource version.
		for _, pin := range pins {
			for _, old := range original {
				if pin["resource_id"] == old["resource_id"] && store.Int(pin["version"]) == store.Int(old["version"]) {
					pin["chain"] = store.Array(old["chain"])
					break
				}
			}
		}
		oldSig, newSig := sheetPinSignature(original), sheetPinSignature(pins)
		version := store.Digest([]any{svc["id"], svc["unit_version"], svc["revision"], oldSig, newSig, attrsBefore})
		if oldSig == newSig && store.JSON(attrs) == attrsBefore {
			out["action"] = "unchanged"
			return nil, version, nil
		}
		out["action"], out["message"] = "update", "更新部署单元登记"
		out["before"], out["after"] = bindingTexts(original), bindingTexts(pins)
		id := store.Int(svc["id"])
		return func() error {
			if oldSig != newSig {
				if er := saveUnitPins(ctx, tx, id, q.User.ID(), pins); er != nil {
					return er
				}
			}
			if _, er := tx.ExecContext(ctx, "UPDATE services SET unit_attributes=$1 WHERE id=$2", store.JSON(attrs), id); er != nil {
				return er
			}
			return bumpUnit(ctx, tx, id)
		}, version, nil
	}
	profile, err := s.profileForUnit(ctx, nid)
	if err != nil {
		return nil, "", err
	}
	spec, err := s.managedBindingSpec(ctx, q.ID(), aid, profile, c["工作负载"])
	if err != nil {
		return nil, "", err
	}
	svc = store.Row{"name": name, "project_id": pid, "app_id": aid, "namespace_id": nid, "spec": spec, "environment_bound": true}
	targetView := unitTarget{Environment: q.ID(), App: aid, Namespace: nid, Name: name, Pins: pins, Bound: true}
	preview, err := s.unitPreview(context.WithValue(ctx, unitTargetKey{}, targetView), svc)
	if err != nil {
		return nil, "", err
	}
	out["action"], out["message"] = "create", "登记新的托管服务"
	if !store.Bool(preview["ready"]) {
		out["message"] = "登记为待补服务：" + strings.Join(store.Strings(preview["missing"]), "、")
	}
	out["after"] = bindingTexts(pins)
	return func() error { _, e := s.insertBoundUnit(q, tx, svc, profile, pins, attrs); return e }, store.String(preview["preview_token"]), nil
}
func sheetPinSignature(pins []store.Row) string {
	rows := []store.Row{}
	for _, p := range pins {
		// A binding that follows its resource compares by resource alone (stored rows say pinned=false, new ones carry no version).
		version, chain := store.Int(p["version"]), store.Array(p["chain"])
		if p["pinned"] != nil && !store.Bool(p["pinned"]) || p["version"] == nil {
			version, chain = 0, []any{}
		}
		rows = append(rows, store.Row{"id": p["resource_id"], "version": version, "alias": store.String(p["alias"]), "chain": chain})
	}
	return store.Digest(rows)
}
