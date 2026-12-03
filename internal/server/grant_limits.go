package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"swr.local/swr-builder/internal/access"
	"swr.local/swr-builder/internal/store"
)

// grantLimits reads and checks the optional limits of a new grant: an environment grant may cover only some of its
// namespaces, and a role's application-scoped permissions (release, rollback, operate, approve) may be limited to
// some applications or projects. Views stay namespace-wide; the role's other permissions are not granted.
func (s *Server) grantLimits(ctx context.Context, db store.Queryer, raw any, scope string, targets []int64, role access.Role) (access.Limits, error) {
	limits, err := readLimits(raw)
	if err != nil {
		return limits, err
	}
	return limits, checkLimits(ctx, db, limits, scope, targets, role)
}

// readLimits parses limits into their stored form: positive ids, each once, sorted, so equal limits have one key.
func readLimits(raw any) (access.Limits, error) {
	var limits access.Limits
	if raw == nil {
		return limits, nil
	}
	text, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(text, &limits) != nil {
		return limits, invalid("授权限定范围格式无效")
	}
	clean := func(ids []int64, label string) ([]int64, error) {
		out := []int64{}
		for _, id := range ids {
			if id <= 0 {
				return nil, invalid(label + "编号无效")
			}
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		if len(out) > 100 {
			return nil, invalid(label + "最多选择 100 个")
		}
		slices.Sort(out)
		return out, nil
	}
	if limits.Namespaces, err = clean(limits.Namespaces, "命名空间"); err != nil {
		return limits, err
	}
	if limits.Apps, err = clean(limits.Apps, "应用"); err != nil {
		return limits, err
	}
	if limits.Projects, err = clean(limits.Projects, "项目"); err != nil {
		return limits, err
	}
	if limits.Empty() {
		return access.Limits{}, nil
	}
	return limits, nil
}

// checkLimits checks read limits against the grant they narrow: its scope type, targets and role.
func checkLimits(ctx context.Context, db store.Queryer, limits access.Limits, scope string, targets []int64, role access.Role) error {
	if limits.Empty() {
		return nil
	}
	if scope != "environment" && scope != "namespace" {
		return invalid("只有环境或命名空间授权可以限定范围")
	}
	if len(limits.Namespaces) > 0 {
		if scope != "environment" || len(targets) != 1 {
			return invalid("限定命名空间时请只选择一个环境")
		}
		rows, err := store.Query(ctx, db, "SELECT id FROM namespaces WHERE environment_id=$1 AND deleted_at IS NULL", targets[0])
		if err != nil {
			return err
		}
		inEnvironment := map[int64]bool{}
		for _, row := range rows {
			inEnvironment[store.Int(row["id"])] = true
		}
		for _, id := range limits.Namespaces {
			if !inEnvironment[id] {
				return invalid("所选命名空间不属于该环境，请刷新后重试")
			}
		}
	}
	if limits.ByApp() {
		if !slices.ContainsFunc(access.Sorted(role.EffectivePermissions()), func(code string) bool { return access.AppScoped[code] }) {
			return invalid("「" + role.Name + "」没有可按应用限定的权限（发布、回滚、运维或审批）")
		}
		for table, ids := range map[string][]int64{"apps": limits.Apps, "projects": limits.Projects} {
			for _, id := range ids {
				if _, err := store.One(ctx, db, "SELECT id FROM "+table+" WHERE id=$1 AND deleted_at IS NULL", id); err != nil {
					return invalid("所选应用或项目不存在，请刷新后重试")
				}
			}
		}
	}
	return nil
}

// limitsKey tells grants of one role on one target apart by their limits ("" for an unlimited grant).
func limitsKey(limits access.Limits) string {
	if limits.Empty() {
		return ""
	}
	return store.Digest(limits)
}

// limitNames resolves the names the limits of listed grants refer to, in one query per kind.
func (s *Server) limitNames(ctx context.Context, all []access.Limits) (map[string]map[int64]string, error) {
	return limitNamesFrom(ctx, s.DB.Reader(ctx), all)
}

// limitNamesFrom is limitNames reading through db, e.g. a transaction.
func limitNamesFrom(ctx context.Context, db store.Queryer, all []access.Limits) (map[string]map[int64]string, error) {
	ids := map[string][]any{}
	for _, l := range all {
		for _, id := range l.Namespaces {
			ids["namespaces"] = append(ids["namespaces"], id)
		}
		for _, id := range l.Apps {
			ids["apps"] = append(ids["apps"], id)
		}
		for _, id := range l.Projects {
			ids["projects"] = append(ids["projects"], id)
		}
	}
	names := map[string]map[int64]string{"namespaces": {}, "apps": {}, "projects": {}}
	for table, list := range ids {
		marks := make([]string, len(list))
		for i := range list {
			marks[i] = fmt.Sprintf("$%d", i+1)
		}
		column := "name"
		if table == "apps" {
			column = "COALESCE(NULLIF(display_name,''),name)"
		}
		rows, err := store.Query(ctx, db, "SELECT id,"+column+" AS name FROM "+table+" WHERE id IN ("+strings.Join(marks, ",")+")", list...)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			names[table][store.Int(row["id"])] = store.String(row["name"])
		}
	}
	return names, nil
}

// limitsText says what a limited grant covers, e.g. "命名空间 sit-a、sit-b · 应用 订单、结算".
func limitsText(l access.Limits, names map[string]map[int64]string) string {
	part := func(label, table string, list []int64) string {
		if len(list) == 0 {
			return ""
		}
		out := make([]string, 0, len(list))
		for _, id := range list {
			name := names[table][id]
			if name == "" {
				name = fmt.Sprintf("#%d（已删除）", id)
			}
			out = append(out, name)
		}
		return label + " " + strings.Join(out, "、")
	}
	parts := []string{}
	for _, item := range []string{part("命名空间", "namespaces", l.Namespaces), part("项目", "projects", l.Projects), part("应用", "apps", l.Apps)} {
		if item != "" {
			parts = append(parts, item)
		}
	}
	return strings.Join(parts, " · ")
}

// limitedPermissions is what a grant gives once its limits apply: with application limits, the views and the
// application-scoped permissions; without, everything.
func limitedPermissions(codes map[string]bool, limits access.Limits) map[string]bool {
	if !limits.ByApp() {
		return codes
	}
	out := map[string]bool{}
	for code := range codes {
		if access.AppScoped[code] || access.LimitedView(code) {
			out[code] = true
		}
	}
	return out
}
