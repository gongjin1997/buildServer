package server

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"swr.local/swr-builder/internal/delivery"
	"swr.local/swr-builder/internal/store"
)

// 资源台账 (environment step 1 › 资源台账) in the reference platform's 资源管理 layout: every row has a 资源名称, 资源类型,
// 状态 (待创建 / 已登记 / 已关联), 检测结果, 添加方式 and who created and last changed it. Registered resources are
// listed together with the resource items (KEYs) of the environment that have no instance yet; such an item, and an
// instance that still lacks required attributes, is 待创建 as a named reference resource without details is.

// Record states of a ledger row, as the 状态 filter names them.
const (
	ledgerPending    = "pending"    // 待创建: an item without an instance, or an instance missing required attributes
	ledgerRegistered = "registered" // 已登记
	ledgerLinked     = "linked"     // 已关联: the instance serves one of the environment's resource items
)

// resourceSourceLabel names how a resource came into the ledger (添加方式).
func resourceSourceLabel(source, description string) string {
	switch source {
	case "deploy_arch":
		return "部署架构"
	case "baseline":
		return "集群快照"
	case "site_seed":
		return "现场铺底"
	case "excel":
		return "Excel 导入"
	case "import":
		return "导入"
	case "manual", "":
		// The snapshot import recorded its resources as manual before it named its own source.
		if description == "CCE 快照铺底" {
			return "集群快照"
		}
		return "手工录入"
	}
	return source
}

// ledgerMissingAttributes lists the labels of the required attributes a resource has no value for: the row's own
// `missing` when the public view already computed it, otherwise from its attributes (a secret that is set shows as
// {has_value: true} once the resource is made public, which counts as filled).
func ledgerMissingAttributes(r store.Row) []string {
	if missing, ok := r["missing"]; ok {
		return store.Strings(missing)
	}
	return missingResourceAttributes(store.String(r["type"]), store.Object(r["attributes"]))
}

func ledgerSortedKeys(m store.Row) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ledgerCheck is a row's 检测结果: untested, success or failed.
func ledgerCheck(status any) string {
	switch store.String(status) {
	case "success":
		return "success"
	case "failed":
		return "failed"
	}
	return "untested"
}

// ledgerInstances lists the registered resources the environment's ledger shows: its own and its namespaces', plus
// platform resources the environment selects or its units use.
func (s *Server) ledgerInstances(q *Request) ([]store.Row, error) {
	scoped := *q
	scoped.R = q.R.Clone(q.Context())
	params := scoped.R.URL.Query()
	params.Set("environment_id", store.String(q.ID()))
	scoped.R.URL.RawQuery = params.Encode()
	rows, err := s.visibleResources(&scoped)
	if err != nil {
		return nil, err
	}
	linked, err := s.environmentSelection(q.Context(), q.ID())
	if err != nil {
		return nil, err
	}
	selected := map[int64]bool{}
	for key, v := range linked {
		kind, _, _ := strings.Cut(key, "/")
		if delivery.ResourceTypes[kind] != nil {
			selected[store.Int(v)] = true
		}
	}
	out := []store.Row{}
	for _, r := range rows {
		if r["scope_type"] == "platform" && !selected[store.Int(r["id"])] && len(store.Array(r["bound_services"])) == 0 && len(store.Array(r["bound_apps"])) == 0 {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// environmentLedger is GET /api/environments/{id}/resources. include_requirements=1 adds the resource items; state,
// source (添加方式 label) and check filter the rows like the reference platform's 资源管理 filters.
func (s *Server) environmentLedger(q *Request) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	params := q.R.URL.Query()
	out, err := s.ledgerInstances(q)
	if err != nil {
		return nil, err
	}
	if params.Get("include_requirements") == "1" && q.Int("service_id") == 0 && q.Int("app_id") == 0 && q.Int("project_id") == 0 {
		// Match by the selected instance, never by the first instance of the same type.
		// Infrastructure connections such as the cluster have their own ID space.
		slots, err := s.environmentSlotRows(q)
		if err != nil {
			return nil, err
		}
		byID := map[int64]store.Row{}
		for _, row := range out {
			byID[store.Int(row["id"])] = row
		}
		for _, slot := range slots {
			typ, key := store.String(slot["type"]), store.String(slot["key"])
			if filter := params.Get("type"); filter != "" && filter != typ {
				continue
			}
			target := store.Object(slot["target"])
			if row := byID[store.Int(target["id"])]; row != nil && row["type"] == typ {
				keys, _ := row["requirement_keys"].([]string)
				row["requirement_keys"] = append(keys, key)
				names, _ := row["slot_names"].([]string)
				row["slot_names"] = append(names, store.String(slot["name"]))
				continue
			}
			if !matchSearch(q, slot, "name", "label", "key", "type") && !matchSearch(q, target, "name") {
				continue
			}
			readiness := store.Object(slot["readiness"])
			state := ledgerPending
			if readiness["status"] == "configured" {
				state = ledgerLinked
			}
			out = append(out, store.Row{"id": "slot-" + key, "slot_key": key, "type": typ, "name": slot["name"], "slot_name": slot["name"],
				"target_name": target["name"], "type_label": slot["label"], "scope_name": "环境", "readiness": slot["readiness"], "selected_id": slot["selected_id"],
				"requirement_keys": []string{key}, "required": readiness["required"], "source": slot["source"], "source_label": slot["source"],
				"state": state, "check": ledgerCheck(readiness["check_status"])})
		}
	}
	if err := s.describeLedgerInstances(q.Context(), out); err != nil {
		return nil, err
	}
	filtered := out[:0]
	for _, row := range out {
		if state := params.Get("state"); state != "" && state != row["state"] {
			continue
		}
		if source := params.Get("source"); source != "" && source != row["source_label"] {
			continue
		}
		if check := params.Get("check"); check != "" && check != row["check"] {
			continue
		}
		filtered = append(filtered, row)
	}
	return page(q, filtered), nil
}

// describeLedgerInstances adds what the ledger shows of a registered resource: 添加方式, 状态, 检测结果, missing
// required attributes and the names of who created it and who saved its current details.
func (s *Server) describeLedgerInstances(ctx context.Context, rows []store.Row) error {
	ids, args := []string{}, []any{}
	for _, row := range rows {
		if row["slot_key"] != nil {
			continue
		}
		args = append(args, store.Int(row["id"]))
		ids = append(ids, fmt.Sprintf("$%d", len(args)))
	}
	people := map[int64]store.Row{}
	if len(args) > 0 {
		found, err := s.DB.Query(ctx, `SELECT r.id,COALESCE(NULLIF(cu.display_name,''),cu.username) AS created_by_name,
			COALESCE(NULLIF(uu.display_name,''),uu.username) AS updated_by_name
			FROM resources r LEFT JOIN resource_versions v ON v.id=r.current_version_id LEFT JOIN users cu ON cu.id=r.created_by
			LEFT JOIN users uu ON uu.id=v.created_by WHERE r.id IN (`+strings.Join(ids, ",")+`)`, args...)
		if err != nil {
			return err
		}
		for _, p := range found {
			people[store.Int(p["id"])] = p
		}
	}
	for _, row := range rows {
		if row["slot_key"] != nil {
			continue
		}
		missing := ledgerMissingAttributes(row)
		row["missing"] = missing
		row["source_label"] = resourceSourceLabel(store.String(row["source"]), store.String(row["description"]))
		switch {
		case len(missing) > 0:
			row["state"] = ledgerPending
		case len(store.Strings(row["requirement_keys"])) > 0:
			row["state"] = ledgerLinked
		default:
			row["state"] = ledgerRegistered
		}
		row["check"] = ledgerCheck(row["check_status"])
		if p := people[store.Int(row["id"])]; p != nil {
			row["created_by_name"], row["updated_by_name"] = p["created_by_name"], p["updated_by_name"]
		}
	}
	return nil
}

// checkLedgerResources is POST /api/environments/{id}/resources/check, the ledger's 一键检测: {ids} checks those
// instances, no ids every checkable instance of the ledger. Each instance is checked as POST /api/resources/{id}/check
// does, within the user's endpoint check budget; instances beyond it are skipped.
func (s *Server) checkLedgerResources(q *Request) (any, error) {
	if _, e := s.workspaceEnv(q); e != nil {
		return nil, e
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	if err = only(m, "ids"); err != nil {
		return nil, err
	}
	rows, err := s.ledgerInstances(q)
	if err != nil {
		return nil, err
	}
	listed := map[int64]store.Row{}
	order := []int64{}
	for _, row := range rows {
		id := store.Int(row["id"])
		listed[id] = row
		order = append(order, id)
	}
	if raw := store.Array(m["ids"]); len(raw) > 0 {
		if len(raw) > 200 {
			return nil, invalid("一次最多检测 200 个资源")
		}
		order = order[:0]
		seen := map[int64]bool{}
		for _, v := range raw {
			id := store.Int(v)
			if listed[id] == nil {
				return nil, invalid("所选资源不在本环境的资源台账中")
			}
			if !seen[id] {
				seen[id] = true
				order = append(order, id)
			}
		}
	}
	if len(order) == 0 {
		return nil, invalid("资源台账中没有可检测的资源")
	}
	type result struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Type    string `json:"type"`
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	results := make([]result, len(order))
	allowed := make([]bool, len(order))
	for i, id := range order {
		r := listed[id]
		results[i] = result{ID: id, Name: store.String(r["name"]), Type: store.String(r["type"])}
		if i == 0 {
			if err := s.allowEndpointCheck(q); err != nil {
				return nil, err
			}
			allowed[i] = true
		} else {
			allowed[i] = s.endpointChecks.allow(q.User.ID(), time.Now())
		}
		if !allowed[i] {
			results[i].Status, results[i].Message = "skipped", "资源检测过于频繁，请一分钟后再试"
		}
	}
	ctx, cancel := context.WithTimeout(q.Context(), environmentCheckDeadline)
	defer cancel()
	visible := func(x store.Row) bool { return s.resourceAllowed(q, x, false) }
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, id := range order {
		if !allowed[i] {
			continue
		}
		wg.Add(1)
		go func(i int, id int64) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			r, err := s.resource(ctx, id)
			if err != nil {
				results[i].Status, results[i].Message = "failed", "资源已不存在"
				if errors.Is(err, context.DeadlineExceeded) {
					results[i].Message = "检测超时"
				}
				return
			}
			status, message, _ := s.verifyRegisteredResource(ctx, r, store.Int(r["version"]), store.Object(r["attributes"]), nil, visible)
			results[i].Status, results[i].Message = status, message
		}(i, id)
	}
	wg.Wait()
	counts := map[string]int{"success": 0, "failed": 0, "skipped": 0}
	for _, r := range results {
		counts[r.Status]++
		if r.Status == "success" || r.Status == "failed" {
			if _, err := s.DB.Exec(q.Context(), "UPDATE resources SET check_status=$1 WHERE id=$2 AND deleted_at IS NULL", r.Status, r.ID); err != nil {
				return nil, err
			}
			q.Audit("resource.check", r.ID)
		}
	}
	return store.Row{"items": results, "counts": counts}, nil
}
