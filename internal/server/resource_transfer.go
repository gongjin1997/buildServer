package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

type resourceNaturalKey struct {
	scope string
	id    int64
	name  string
}

type resourceTransferLink struct {
	current store.Row
	pending *resourceWorkbookRow
}

func (link resourceTransferLink) id() int64 {
	if link.pending != nil {
		return link.pending.savedID
	}
	return store.Int(link.current["id"])
}

type resourceWorkbookRow struct {
	number  int
	title   string
	cells   map[string]string
	key     resourceNaturalKey
	current store.Row
	body    store.Row
	attrs   store.Row
	parent  resourceTransferLink
	deps    []resourceTransferLink
	savedID int64
	notes   string
	action  string
}

type resourceTransferInventory struct {
	resources map[resourceNaturalKey]store.Row
	byID      map[int64]store.Row
	deps      map[int64][]int64
	spaces    []store.Row
}

func (s *Server) resourceInventoryForWorkbook(q *Request) (resourceTransferInventory, error) {
	ctx := q.Context()
	rows, err := s.DB.Query(ctx, `SELECT r.*, v.number AS version, v.attributes
		FROM resources r
		JOIN resource_versions v ON v.id=r.current_version_id
		LEFT JOIN namespaces n ON n.id=r.scope_id AND r.scope_type='namespace' AND n.deleted_at IS NULL
		WHERE r.deleted_at IS NULL AND (r.scope_type='platform' OR
		(r.scope_type='environment' AND r.scope_id=$1) OR n.environment_id=$1)`, q.ID())
	if err != nil {
		return resourceTransferInventory{}, err
	}
	inventory := resourceTransferInventory{
		resources: map[resourceNaturalKey]store.Row{}, byID: map[int64]store.Row{}, deps: map[int64][]int64{},
	}
	for _, row := range rows {
		key := resourceNaturalKey{store.String(row["scope_type"]), store.Int(row["scope_id"]), store.String(row["name"])}
		inventory.resources[key] = row
		inventory.byID[store.Int(row["id"])] = row
	}
	relations, err := s.DB.Query(ctx, `SELECT rel.resource_id, rel.dependency_id FROM resource_dependencies rel
		JOIN resources r ON r.id=rel.resource_id AND r.deleted_at IS NULL
		LEFT JOIN namespaces n ON n.id=r.scope_id AND r.scope_type='namespace' AND n.deleted_at IS NULL
		WHERE (r.scope_type='environment' AND r.scope_id=$1) OR n.environment_id=$1 OR r.scope_type='platform'
		ORDER BY rel.resource_id, rel.dependency_id`, q.ID())
	if err != nil {
		return resourceTransferInventory{}, err
	}
	for _, r := range relations {
		id := store.Int(r["resource_id"])
		inventory.deps[id] = append(inventory.deps[id], store.Int(r["dependency_id"]))
	}
	inventory.spaces, err = s.DB.Query(ctx, `SELECT n.id,n.name,c.name AS cluster_name
		FROM namespaces n JOIN clusters c ON c.id=n.cluster_id AND c.deleted_at IS NULL
		WHERE n.environment_id=$1 AND n.deleted_at IS NULL`, q.ID())
	return inventory, err
}

func (s *Server) resourceTransferRows(q *Request, _ transferTarget) ([]map[string]string, error) {
	scoped := *q
	scoped.R = q.R.Clone(q.Context())
	params := scoped.R.URL.Query()
	params.Set("environment_id", store.String(q.ID()))
	scoped.R.URL.RawQuery = params.Encode()
	rows, err := s.visibleResources(&scoped)
	if err != nil {
		return nil, err
	}
	selections, err := s.environmentSelection(q.Context(), q.ID())
	if err != nil {
		return nil, err
	}
	selected := map[int64]bool{}
	for key, value := range selections {
		kind, _, _ := strings.Cut(key, "/")
		if delivery.ResourceTypes[kind] != nil {
			selected[store.Int(value)] = true
		}
	}
	inventory, err := s.resourceInventoryForWorkbook(q)
	if err != nil {
		return nil, err
	}
	namespaces := map[int64]store.Row{}
	for _, space := range inventory.spaces {
		namespaces[store.Int(space["id"])] = space
	}
	result := make([]map[string]string, 0, len(rows))
	for _, row := range rows {
		id := store.Int(row["id"])
		scope := store.String(row["scope_type"])
		if scope == "platform" && !selected[id] && len(store.Array(row["bound_services"])) == 0 && len(store.Array(row["bound_apps"])) == 0 {
			continue
		}
		if scope == "namespace" && namespaces[store.Int(row["scope_id"])] == nil {
			continue
		}
		cells := map[string]string{
			"资源名称": store.String(row["name"]), "资源类型": store.String(row["type"]),
			"作用域": map[string]string{"platform": "平台", "environment": "环境", "namespace": "命名空间"}[scope],
			"说明":  store.String(row["description"]),
		}
		locked := scope == "platform" || !s.resourceAllowed(q, row, true)
		if ns := namespaces[store.Int(row["scope_id"])]; scope == "namespace" && ns != nil {
			cells["命名空间"], cells["集群"] = store.String(ns["name"]), store.String(ns["cluster_name"])
		}
		if parentID := store.Int(row["parent_id"]); parentID > 0 {
			parent := inventory.byID[parentID]
			if parent == nil || !s.resourceAllowed(q, parent, false) {
				locked = true
			} else {
				cells["上级类型"], cells["上级名称"] = resourceLinkType(parent), store.String(parent["name"])
			}
		}
		dependencies := []string{}
		for _, depID := range inventory.deps[id] {
			dep := inventory.byID[depID]
			if dep == nil || !s.resourceAllowed(q, dep, false) {
				locked = true
				continue
			}
			dependencies = append(dependencies, resourceLinkType(dep)+"/"+store.String(dep["name"]))
		}
		sort.Strings(dependencies)
		cells["依赖资源"] = store.JSON(dependencies)
		cells["属性"] = store.JSON(maskedWorkbookResource(cells["资源类型"], store.Object(row["attributes"])))
		if locked {
			cells["状态"] = "只读"
		}
		result = append(result, cells)
	}
	return result, nil
}

func resourceLinkType(row store.Row) string {
	typ := store.String(row["type"])
	if row["scope_type"] == "platform" {
		return "platform:" + typ
	}
	return typ
}

func (inventory resourceTransferInventory) workbookKey(envID int64, cells map[string]string) (resourceNaturalKey, store.Row, error) {
	key := resourceNaturalKey{name: strings.TrimSpace(cells["资源名称"])}
	namespace, cluster := strings.TrimSpace(cells["命名空间"]), strings.TrimSpace(cells["集群"])
	switch strings.ToLower(strings.TrimSpace(cells["作用域"])) {
	case "", "environment", "环境":
		key.scope, key.id = "environment", envID
	case "platform", "平台", "平台共享":
		key.scope = "platform"
	case "namespace", "命名空间":
		key.scope = "namespace"
	default:
		return key, nil, invalid("作用域只能为环境或命名空间")
	}
	if strings.TrimSpace(cells["状态"]) != "只读" && key.scope != "platform" {
		if err := validateResourceName(strings.TrimSpace(cells["资源类型"]), key.name); err != nil {
			return key, nil, err
		}
	}
	if key.scope != "namespace" {
		if namespace != "" || cluster != "" {
			return key, nil, invalid("只有命名空间资源可填写命名空间和集群")
		}
		return key, nil, nil
	}
	if namespace == "" {
		return key, nil, invalid("请填写命名空间")
	}
	var target store.Row
	for _, row := range inventory.spaces {
		if row["name"] == namespace && (cluster == "" || row["cluster_name"] == cluster) {
			if target != nil {
				return key, nil, invalid("存在同名命名空间，请填写对应集群")
			}
			target = row
		}
	}
	if target == nil {
		return key, nil, invalid("命名空间不属于当前环境或不存在")
	}
	key.id = store.Int(target["id"])
	return key, target, nil
}

func (s *Server) planResourceTransfer(q *Request, tx *sql.Tx, _ transferTarget, book configxlsx.Sheet) (transferPlan, error) {
	plan := transferPlan{rows: []store.Row{}, counts: map[string]int{"create": 0, "update": 0, "unchanged": 0, "skip": 0, "error": 0}}
	inventory, err := s.resourceInventoryForWorkbook(q)
	if err != nil {
		return plan, err
	}
	pending := map[resourceNaturalKey]*resourceWorkbookRow{}
	rows := make([]*resourceWorkbookRow, 0, len(book.Rows))
	for _, input := range book.Rows {
		key, namespace, err := inventory.workbookKey(q.ID(), input.Cells)
		row := &resourceWorkbookRow{number: input.Number, cells: input.Cells, key: key, title: key.name}
		rows = append(rows, row)
		if err != nil {
			row.reject(err)
			continue
		}
		if first := pending[key]; first != nil {
			row.reject(invalid("工作簿中资源重复"))
			first.reject(invalid("工作簿中资源重复"))
			continue
		}
		pending[key] = row
		row.current = inventory.resources[key]
		row.savedID = store.Int(row.current["id"])
		typ := strings.TrimSpace(input.Cells["资源类型"])
		if delivery.ResourceTypes[typ] == nil {
			row.reject(invalid("资源类型无效"))
			continue
		}
		if delivery.RetiredResourceType(typ) {
			// Workbooks from before 2026-12-07 may still list Kafka or Nginx: skipped, the other rows import.
			row.action, row.notes = "skip", store.String(delivery.ResourceTypes[typ]["label"])+" 不在资源台账中使用"
			continue
		}
		if row.current != nil && row.current["type"] != typ {
			row.reject(invalid("同一作用域下已有同名的不同类型资源"))
			continue
		}
		if input.Cells["状态"] == "只读" {
			row.action, row.notes = "skip", "来源资源只读"
			continue
		}
		if key.scope == "platform" {
			if row.current == nil || !s.resourceAllowed(q, row.current, false) {
				row.reject(invalid("只读资源不存在或没有访问权限"))
			} else {
				row.action, row.notes = "skip", "来源资源只读"
			}
			continue
		}
		row.body = store.Row{"source": "excel", "name": key.name, "type": typ, "scope_type": key.scope, "scope_id": key.id,
			"description": input.Cells["说明"], "base_version": store.Int(row.current["version"])}
		if !s.resourceAllowed(q, row.body, true) {
			row.reject(forbidden())
			continue
		}
		row.attrs, err = s.workbookResourceAttributes(typ, input.Cells["属性"], store.Object(row.current["attributes"]))
		if err != nil {
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				return plan, err
			}
			row.reject(err)
			continue
		}
		plan.versions = append(plan.versions, store.JSON([]any{row.number, key.scope, key.id, key.name, row.savedID,
			row.current["version"], row.current["parent_id"], inventory.deps[row.savedID], namespace}))
	}

	for _, row := range rows {
		if row.action != "" {
			continue
		}
		if err := s.resolveWorkbookResourceLinks(q, inventory, pending, row); err != nil {
			row.reject(err)
			continue
		}
		row.action = "create"
		if row.current != nil {
			row.action = "update"
			deps := make([]int64, len(row.deps))
			for i, dep := range row.deps {
				deps[i] = dep.id()
			}
			slices.Sort(deps)
			if store.String(row.body["description"]) == store.String(row.current["description"]) &&
				slices.Equal(deps, inventory.deps[row.savedID]) && store.JSON(row.attrs) == store.JSON(store.Object(row.current["attributes"])) {
				row.action = "unchanged"
			}
		}
		for _, link := range append([]resourceTransferLink{row.parent}, row.deps...) {
			if link.current != nil {
				plan.versions = append(plan.versions, store.JSON([]any{
					row.number, link.current["id"], link.current["type"], link.current["version"],
				}))
			}
		}
	}
	orderWorkbookResources(rows, func(row *resourceWorkbookRow) {
		plan.edits = append(plan.edits, transferEdit{save: func() error {
			row.body["parent_id"] = row.parent.id()
			depIDs := make([]any, len(row.deps))
			for i, dep := range row.deps {
				depIDs[i] = dep.id()
			}
			row.body["dependency_ids"] = depIDs
			var saveErr error
			row.savedID, saveErr = s.saveResourceRecord(q, tx, row.savedID, row.body, row.attrs)
			return saveErr
		}})
	})
	for _, row := range rows {
		plan.counts[row.action]++
		preview := store.Row{"row": row.number, "key": row.title, "action": row.action}
		if row.notes != "" {
			preview["message"] = row.notes
		}
		if row.action == "create" || row.action == "update" || row.action == "unchanged" {
			typ := store.String(row.body["type"])
			previous := store.Object(row.current["attributes"])
			preview["after"] = store.JSON(store.Row{"说明": row.body["description"], "属性": maskedWorkbookResource(typ, row.attrs)})
			if row.current != nil {
				preview["before"] = store.JSON(store.Row{"说明": row.current["description"], "属性": maskedWorkbookResource(typ, previous)})
			}
			for key, definition := range store.Object(delivery.ResourceTypes[typ]["attributes"]) {
				if store.Bool(store.Object(definition)["secret"]) && store.String(row.attrs[key]) != store.String(previous[key]) {
					preview["message"] = "本行包含敏感属性变更，值已屏蔽"
					break
				}
			}
		}
		plan.rows = append(plan.rows, preview)
	}
	return plan, nil
}

func (row *resourceWorkbookRow) reject(err error) {
	row.action, row.notes = "error", err.Error()
}

func maskedWorkbookResource(typ string, attrs store.Row) store.Row {
	copy := store.Clone(attrs)
	for key, definition := range store.Object(delivery.ResourceTypes[typ]["attributes"]) {
		if store.Bool(store.Object(definition)["secret"]) && copy[key] != nil {
			copy[key] = "******"
		}
	}
	return copy
}

func (s *Server) workbookResourceAttributes(typ, cell string, current store.Row) (store.Row, error) {
	patch := store.Row{}
	if strings.TrimSpace(cell) != "" {
		if err := json.Unmarshal([]byte(cell), &patch); err != nil || patch == nil {
			return nil, invalid("属性必须填写有效的 JSON 对象")
		}
	}
	attrs := store.Row{}
	definitions := store.Object(delivery.ResourceTypes[typ]["attributes"])
	for key, value := range current {
		if !store.Bool(store.Object(definitions[key])["secret"]) {
			attrs[key] = value
		}
	}
	for key, value := range patch {
		definition := store.Object(definitions[key])
		if definition["type"] == "integer" && value != nil {
			number, ok := value.(float64)
			if !ok || number != math.Trunc(number) || number < math.MinInt64 || number >= math.MaxInt64 {
				return nil, invalid(key + " 必须为整数")
			}
		}
		if store.Bool(definition["secret"]) {
			if value == "******" {
				if current[key] == nil {
					return nil, invalid("目标资源尚未设置敏感属性 " + key)
				}
				continue
			}
			if text, ok := value.(string); ok && text != "" && current[key] != nil {
				clear, err := s.Box.Decrypt(store.String(current[key]))
				if err != nil {
					return nil, err
				}
				if text == clear {
					continue
				}
			}
		}
		attrs[key] = value
	}
	return s.resourceAttributes(typ, attrs, current)
}

func (s *Server) resolveWorkbookResourceLinks(q *Request, inventory resourceTransferInventory, pending map[resourceNaturalKey]*resourceWorkbookRow, row *resourceWorkbookRow) error {
	resolve := func(typ, name string) (resourceTransferLink, error) {
		typ, name = strings.TrimSpace(typ), strings.TrimSpace(name)
		if typ == "" || name == "" {
			return resourceTransferLink{}, invalid("关联资源需要类型和名称")
		}
		keys := []resourceNaturalKey{{row.key.scope, row.key.id, name}}
		if row.key.scope == "namespace" && q.ID() > 0 {
			keys = append(keys, resourceNaturalKey{"environment", q.ID(), name})
		}
		keys = append(keys, resourceNaturalKey{"platform", 0, name})
		if strings.HasPrefix(typ, "platform:") {
			typ = strings.TrimPrefix(typ, "platform:")
			keys = []resourceNaturalKey{{"platform", 0, name}}
		}
		for _, key := range keys {
			current, candidate := inventory.resources[key], pending[key]
			if candidate != nil && candidate.body != nil && candidate.body["type"] == typ && key.scope != "platform" {
				return resourceTransferLink{current: current, pending: candidate}, nil
			}
			if current != nil && current["type"] == typ && s.resourceAllowed(q, current, false) {
				return resourceTransferLink{current: current}, nil
			}
		}
		return resourceTransferLink{}, invalid("找不到可用关联资源 " + typ + "/" + name)
	}
	typ := store.String(row.body["type"])
	spec := delivery.ResourceTypes[typ]
	parentType, parentName := strings.TrimSpace(row.cells["上级类型"]), strings.TrimSpace(row.cells["上级名称"])
	oldParent := store.Int(row.current["parent_id"])
	if parentType != "" || parentName != "" {
		if spec["parent"] == nil || strings.TrimPrefix(parentType, "platform:") != store.String(spec["parent"]) {
			return invalid("上级资源类型不匹配")
		}
		parent, err := resolve(parentType, parentName)
		if err != nil {
			return err
		}
		if row.current != nil && parent.id() != oldParent {
			return invalid("已登记资源不能更换上级")
		}
		row.parent = parent
	} else if oldParent > 0 {
		current := inventory.byID[oldParent]
		if current == nil || !s.resourceAllowed(q, current, false) {
			return invalid("无法读取已登记资源的上级")
		}
		row.parent.current = current
	}

	dependencyCell := strings.TrimSpace(row.cells["依赖资源"])
	if dependencyCell == "" {
		for _, id := range inventory.deps[row.savedID] {
			current := inventory.byID[id]
			if current == nil || !s.resourceAllowed(q, current, false) {
				return invalid("无法读取已登记资源的依赖")
			}
			row.deps = append(row.deps, resourceTransferLink{current: current})
		}
	} else {
		var refs []json.RawMessage
		if err := json.Unmarshal([]byte(dependencyCell), &refs); err != nil || refs == nil {
			return invalid("依赖资源须填写有效的 JSON 数组")
		}
		allowed := store.Strings(spec["dependencies"])
		used := map[string]bool{}
		for _, raw := range refs {
			depType, depName, err := workbookDependency(raw)
			if err != nil {
				return err
			}
			baseType := strings.TrimPrefix(depType, "platform:")
			if !slices.Contains(allowed, baseType) || used[baseType] {
				return invalid("依赖资源类型不允许或重复")
			}
			used[baseType] = true
			dep, err := resolve(depType, depName)
			if err != nil {
				return err
			}
			row.deps = append(row.deps, dep)
		}
	}
	if spec["parent"] != nil && row.parent.current == nil && row.parent.pending == nil && (typ != "gauss_user" || len(row.deps) == 0) {
		return invalid("此类资源需要上级资源或对应的数据库依赖")
	}
	return nil
}

func workbookDependency(raw json.RawMessage) (string, string, error) {
	var text string
	var typ, name string
	if json.Unmarshal(raw, &text) == nil {
		typ, name, _ = strings.Cut(strings.TrimSpace(text), "/")
	} else {
		var ref struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			Scope string `json:"scope"`
		}
		if err := json.Unmarshal(raw, &ref); err != nil || ref.Scope != "" && ref.Scope != "platform" {
			return "", "", invalid("依赖资源须填写类型/名称，平台引用使用 platform: 前缀")
		}
		typ, name = ref.Type, ref.Name
		if ref.Scope == "platform" {
			typ = "platform:" + typ
		}
	}
	typ, name = strings.TrimSpace(typ), strings.TrimSpace(name)
	if typ == "" || validateResourceName(strings.TrimPrefix(typ, "platform:"), name) != nil {
		return "", "", invalid("依赖资源类型或名称无效")
	}
	return typ, name, nil
}

func orderWorkbookResources(rows []*resourceWorkbookRow, appendEdit func(*resourceWorkbookRow)) {
	state := map[*resourceWorkbookRow]uint8{}
	var visit func(*resourceWorkbookRow) bool
	visit = func(row *resourceWorkbookRow) bool {
		if row.action == "error" {
			return false
		}
		switch state[row] {
		case 1:
			row.reject(invalid("工作簿资源存在循环依赖"))
			return false
		case 2:
			return true
		}
		state[row] = 1
		for _, link := range append([]resourceTransferLink{row.parent}, row.deps...) {
			if link.pending != nil && !visit(link.pending) {
				if row.action != "error" {
					row.reject(invalid(fmt.Sprintf("关联资源 %s 存在错误", link.pending.title)))
				}
				return false
			}
		}
		state[row] = 2
		if row.action == "create" || row.action == "update" {
			appendEdit(row)
		}
		return true
	}
	for _, row := range rows {
		visit(row)
	}
}
