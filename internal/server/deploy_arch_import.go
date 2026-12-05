package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// 覆盖导入 of a DeployArch sheet, as the reference platform's: each deployment unit takes the sheet's identity fields and,
// for every resource column the sheet has, the resources it names — bound by name, with names the environment does
// not know yet registered (archResolver). Rows of the same unit (one per schema) are merged in order. A row whose
// namespace is not in this environment is skipped, not an error, since the reference platform exports the whole
// site. Kafka columns are ignored; other bindings of the unit stay.

// archSheetRow is one deployment unit of a DeployArch sheet.
type archSheetRow struct {
	number int
	// cells holds 应用, 部署单元, 命名空间, 集群 and the identity attributes.
	cells map[string]string
	// names lists, per resource type, the names the unit's rows give, in sheet order without repeats.
	names map[string][]string
}

// deployArchColumnType names the resource type a DeployArch column binds: "" for the identity columns, the unit's
// location (cce_cluster, namespace), Kafka (no longer part of the deployment configuration) and types SWR does not
// have.
func deployArchColumnType(column string) string {
	ns, k, ok := strings.Cut(strings.TrimSpace(column), "::")
	if !ok || ns != "infrastructure" && ns != "application" || k == "namespace" || k == "cce_cluster" {
		return ""
	}
	if typ := architectureTypes[k]; typ != "" {
		k = typ
	}
	if delivery.ResourceTypes[k] == nil || delivery.RetiredResourceType(k) {
		return ""
	}
	return k
}

func splitSheetNames(v string) []string {
	out := []string{}
	for _, n := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if n = strings.TrimSpace(n); n != "" && n != "-" && n != "--" && n != "无" {
			out = append(out, n)
		}
	}
	return out
}

// mergeArchRows groups the sheet's rows by namespace and unit, keeping the first row's number.
func mergeArchRows(book configxlsx.Sheet) []*archSheetRow {
	columns := book.Headers
	if len(columns) == 0 {
		for _, line := range book.Rows {
			for k := range line.Cells {
				columns = append(columns, k)
			}
		}
	}
	order := []*archSheetRow{}
	byKey := map[string]*archSheetRow{}
	for _, line := range book.Rows {
		c := line.Cells
		cells := map[string]string{"应用": strings.TrimSpace(c["productName"]), "部署单元": strings.TrimSpace(c["duName"]),
			"命名空间": strings.TrimSpace(c["application::namespace"]), "集群": strings.TrimSpace(c["infrastructure::cce_cluster"])}
		for _, k := range []string{"appId", "opAccount", "serviceCode", "containerType"} {
			cells[k] = strings.TrimSpace(c[k])
		}
		names := map[string][]string{}
		for _, column := range columns {
			if typ := deployArchColumnType(column); typ != "" {
				names[typ] = append(names[typ], splitSheetNames(c[column])...)
			}
		}
		key := cells["命名空间"] + "/" + cells["部署单元"]
		if cells["命名空间"] == "" || cells["部署单元"] == "" {
			key = fmt.Sprintf("#%d", line.Number)
		}
		row := byKey[key]
		if row == nil {
			row = &archSheetRow{number: line.Number, cells: cells, names: map[string][]string{}}
			byKey[key] = row
			order = append(order, row)
		} else {
			for k, v := range cells {
				if row.cells[k] == "" {
					row.cells[k] = v
				}
			}
		}
		for typ, list := range names {
			for _, n := range list {
				if !containsString(row.names[typ], n) {
					row.names[typ] = append(row.names[typ], n)
				}
			}
		}
	}
	return order
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) planArchTransfer(q *Request, tx *sql.Tx, d bindingDirectory, book configxlsx.Sheet, p transferPlan, seen map[string]bool) (transferPlan, error) {
	present := map[string]bool{}
	columns := book.Headers
	for _, line := range book.Rows {
		for k := range line.Cells {
			columns = append(columns, k)
		}
	}
	for _, column := range columns {
		if typ := deployArchColumnType(column); typ != "" {
			present[typ] = true
		}
	}
	for _, row := range mergeArchRows(book) {
		r := store.Row{"row": row.number, "key": row.cells["部署单元"]}
		effect, version, err := s.planArchRow(q, tx, d, row, present, r, seen)
		if err != nil {
			var problem *APIError
			if !errors.As(err, &problem) {
				return p, err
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

// archNamesText writes a unit's 部署架构 names one per line, type/name, in deployArchTypes order.
func archNamesText(names map[string][]string) string {
	lines := []string{}
	for _, typ := range deployArchTypes {
		for _, n := range names[typ] {
			lines = append(lines, typ+"/"+n)
		}
	}
	return strings.Join(lines, "\n")
}

func (s *Server) planArchRow(q *Request, tx *sql.Tx, d bindingDirectory, row *archSheetRow, present map[string]bool, out store.Row, seen map[string]bool) (func() error, string, error) {
	c := row.cells
	containerType, err := cceContainerType(c["containerType"])
	if err != nil {
		return nil, "", err
	}
	if c["containerType"] != "" {
		c["containerType"] = containerType
	}
	a, err := d.assignment(c, true)
	if err != nil {
		if ns := c["命名空间"]; ns != "" && !d.namespaces[ns] {
			out["action"], out["message"] = "skip", "命名空间 "+ns+" 不在本环境，未导入"
			return nil, "", nil
		}
		return nil, "", err
	}
	name := c["部署单元"]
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
	original := []store.Row{}
	if len(existing) > 0 {
		svc = existing[0]
		if store.Int(svc["app_id"]) != aid {
			return nil, "", invalid("同名部署单元已分配给其他应用")
		}
		if !s.serviceAllowed(q, svc, "service.config") {
			return nil, "", forbidden()
		}
		attrs = store.Object(svc["unit_attributes"])
		if original, err = s.sheetUnitPins(q, store.Int(svc["id"])); err != nil {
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
	for _, k := range []string{"appId", "opAccount", "serviceCode", "containerType"} {
		// The container type is always CCE: an export writes it for every unit, so it only counts as a change when the
		// unit records another value.
		if k == "containerType" && c[k] == "cce" && store.String(attrs[k]) == "" {
			continue
		}
		if c[k] != "" {
			if len(c[k]) > 128 {
				return nil, "", invalid(k + " 最多 128 字节")
			}
			attrs[k] = c[k]
		}
	}
	// The sheet's columns replace the unit's bindings of their types; the unit's other bindings stay.
	raw := []any{}
	before, after := map[string][]string{}, map[string][]string{}
	beforeIDs := map[string][]string{}
	for _, pin := range original {
		typ := store.String(pin["type"])
		if present[typ] {
			before[typ] = append(before[typ], store.String(pin["name"]))
			beforeIDs[typ] = append(beforeIDs[typ], store.String(pin["resource_id"]))
			continue
		}
		raw = append(raw, store.Row{"resource_id": pin["resource_id"], "alias": pin["alias"]})
	}
	for _, typ := range deployArchTypes {
		if !present[typ] {
			continue
		}
		for _, n := range row.names[typ] {
			after[typ] = append(after[typ], n)
			raw = append(raw, store.Row{"type": typ, "name": n})
		}
	}
	dry := &archResolver{s: s, q: q, tx: tx, env: q.ID(), ns: nid, dryRun: true}
	planned, err := dry.resolve(raw)
	if err != nil {
		return nil, "", err
	}
	// What the sheet binds, by resource: a 资源项 KEY and the name of its instance mean the same binding.
	afterIDs := map[string][]string{}
	for i, item := range raw {
		typ, name, ok := namedItem(item)
		if !ok {
			continue
		}
		if id := store.Int(store.Object(planned[i])["resource_id"]); id > 0 {
			afterIDs[typ] = append(afterIDs[typ], store.String(id))
		} else {
			afterIDs[typ] = append(afterIDs[typ], "new:"+name)
		}
	}
	sameBindings := true
	for typ := range present {
		if strings.Join(beforeIDs[typ], ",") != strings.Join(afterIDs[typ], ",") {
			sameBindings = false
		}
	}
	note := ""
	if len(dry.created) > 0 {
		note = "；将登记 " + strings.Join(dry.created, "、")
	}
	beforeText, afterText := archNamesText(before), archNamesText(after)
	resolved := func(ctx context.Context) ([]store.Row, error) {
		real := &archResolver{s: s, q: q, tx: tx, env: q.ID(), ns: nid}
		items, err := real.resolve(raw)
		if err != nil {
			return nil, err
		}
		return s.validatedPins(q, tx, nid, items)
	}
	if svc != nil {
		version := store.Digest([]any{svc["id"], svc["unit_version"], beforeText, afterText, attrsBefore, store.JSON(attrs), dry.created})
		if sameBindings && store.JSON(attrs) == attrsBefore {
			out["action"] = "unchanged"
			return nil, version, nil
		}
		out["action"], out["message"] = "update", "更新部署架构"+note
		out["before"], out["after"] = beforeText, afterText
		id := store.Int(svc["id"])
		pinsChanged := !sameBindings
		return func() error {
			if pinsChanged {
				pins, err := resolved(ctx)
				if err != nil {
					return err
				}
				if err = saveUnitPins(ctx, tx, id, q.User.ID(), pins); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE services SET unit_attributes=$1 WHERE id=$2", store.JSON(attrs), id); err != nil {
				return err
			}
			return bumpUnit(ctx, tx, id)
		}, version, nil
	}
	// A new unit of a known application: registered as a managed unit, as the sheet's other rows are.
	known := []any{}
	for _, item := range planned {
		if store.Int(store.Object(item)["resource_id"]) > 0 {
			known = append(known, item)
		}
	}
	previewPins, err := s.validatedPins(q, tx, nid, known)
	if err != nil {
		return nil, "", err
	}
	profile, err := s.profileForUnit(ctx, nid)
	if err != nil {
		return nil, "", err
	}
	spec, err := s.managedBindingSpec(ctx, q.ID(), aid, profile, "")
	if err != nil {
		return nil, "", err
	}
	svc = store.Row{"name": name, "project_id": pid, "app_id": aid, "namespace_id": nid, "spec": spec, "environment_bound": true}
	targetView := unitTarget{Environment: q.ID(), App: aid, Namespace: nid, Name: name, Pins: previewPins, Bound: true}
	preview, err := s.unitPreview(context.WithValue(ctx, unitTargetKey{}, targetView), svc)
	if err != nil {
		return nil, "", err
	}
	out["action"], out["message"] = "create", "登记新的托管服务"+note
	if !store.Bool(preview["ready"]) {
		out["message"] = "登记为待补服务：" + strings.Join(store.Strings(preview["missing"]), "、") + note
	}
	out["after"] = afterText
	return func() error {
		pins, err := resolved(ctx)
		if err != nil {
			return err
		}
		_, err = s.insertBoundUnit(q, tx, svc, profile, pins, attrs)
		return err
	}, store.String(preview["preview_token"]) + store.Digest([]any{afterText, dry.created}), nil
}
