package server

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/store"
)

func fromXAC(c map[string]string, t transferTarget, sheetName string) (map[string]string, string) {
	r := map[string]string{"配置键": c["键"], "配置值": c["值"], "描述": c["描述"]}
	if c["配置名"] != "" && r["配置键"] == "" {
		// XAC RenterConfigExcelVO: 配置类型, 产品, 部署单元, 配置名, 配置值, 描述
		r["配置键"], r["配置值"] = c["配置名"], c["配置值"]
	}
	if t.view == "request" {
		r["配置键"], r["配置值"], r["描述"] = c["配置项"], c["配置项值"], c["配置项描述"]
	}
	rawType := strings.TrimSpace(c["类型"])
	if rawType == "" {
		rawType = strings.TrimSpace(c["配置类型"])
	}
	if t.view == "sensitive" {
		r["用途"] = "敏感环境变量"
	}
	lowerType := strings.ToLower(rawType)
	lowerSheet := strings.ToLower(strings.TrimSpace(sheetName))
	switch lowerType {
	case "全局", "控制", "global.common", "global.secret", "global", "全局普通", "全局敏感":
		r["定义层级"] = "global"
	case "默认", "default.common", "default.secret", "default", "默认普通", "默认敏感":
		r["定义层级"] = "default"
	case "部署单元", "du.common", "du.secret", "du", "application", "单元普通", "单元敏感":
		r["定义层级"] = "application"
	}
	isSensitiveRow := strings.HasSuffix(lowerType, ".secret") || strings.Contains(lowerType, "敏感") || strings.Contains(lowerType, "secret") ||
		strings.Contains(lowerSheet, "敏感") || strings.Contains(lowerSheet, "secret")
	isCommonRow := strings.HasSuffix(lowerType, ".common") || strings.Contains(lowerType, "普通")
	if t.view != "sensitive" && isSensitiveRow {
		return r, "该行为敏感配置，请在敏感配置页导入"
	}
	if t.view == "sensitive" && isCommonRow && !isSensitiveRow {
		return r, "该行为普通配置，请在全局或部署单元配置页导入"
	}
	du, product := strings.TrimSpace(c["部署单元"]), strings.TrimSpace(c["产品"])
	if du != "" && (t.unit == nil || du != store.String(t.unit["name"])) {
		return r, "该行属于其他部署单元"
	}
	if product != "" && (t.unit == nil || product != store.String(t.unit["app_name"]) && product != store.String(t.unit["project_name"])) {
		return r, "该行属于其他产品"
	}
	if t.unit != nil && du == "" && t.view == "sensitive" {
		return r, "该行属于环境敏感配置"
	}
	if r["配置值"] == "" {
		return r, "XAC 未提供配置值，保留目标值"
	}
	return r, ""
}

func (s *Server) planTransfer(q *Request, tx *sql.Tx, t transferTarget, book configxlsx.Sheet) (transferPlan, error) {
	p := transferPlan{rows: []store.Row{}, counts: map[string]int{"create": 0, "update": 0, "unchanged": 0, "skip": 0, "error": 0}}
	fields, err := s.transferFields(q, t)
	if err != nil {
		return p, err
	}
	byKey := map[string][]store.Row{}
	for _, r := range fields {
		k := store.String(r["key_name"])
		if store.Bool(r["read_only_source"]) {
			k = store.String(r["key"])
		}
		byKey[k] = append(byKey[k], r)
	}
	seen := map[string]int{}
	for _, line := range book.Rows {
		c := line.Cells
		var skip string
		if book.XAC {
			c, skip = fromXAC(c, t, book.Name)
		}
		k := strings.TrimSpace(c["配置键"])
		result := store.Row{"row": line.Number, "key": k}
		if t.view == "sensitive" || sensitiveCatalogKeys[k] || strings.Contains(c["用途"], "敏感") {
			result["secret"] = true
		}
		var edit transferEdit
		var e error
		if skip != "" {
			result["action"], result["message"] = "skip", skip
		} else {
			edit, e = s.planTransferRow(q, tx, t, c, byKey[k], result, book.XAC)
		}
		if e != nil {
			var apiErr *APIError
			if !errors.As(e, &apiErr) {
				return p, e
			}
			result["action"], result["message"] = "error", apiErr.Detail
		}
		action := store.String(result["action"])
		if action != "skip" && action != "error" {
			identity := k + "/" + transferLevel(edit.field) + "/" + store.String(edit.field["category"])
			if first := seen[identity]; first > 0 {
				action = "error"
				result["action"], result["message"] = action, fmt.Sprintf("与第 %d 行重复", first)
			} else {
				seen[identity] = line.Number
			}
		}
		if action == "create" || action == "update" {
			p.edits = append(p.edits, edit)
		}
		p.rows = append(p.rows, result)
		p.counts[action]++
		p.versions = append(p.versions, fmt.Sprintf("%d/%v/%v/%s/%v", line.Number, edit.field["id"], edit.field["version"], action, result["message"]))
	}
	p.versions = append(p.versions, fmt.Sprintf("unit/%v", t.unit["unit_version"]))
	return p, nil
}
func fieldMatch(matches []store.Row, level, cat string) (store.Row, error) {
	var found store.Row
	for _, r := range matches {
		if store.Bool(r["read_only_source"]) {
			continue
		}
		if level != "" && level != transferLevel(r) {
			continue
		}
		if cat != "" && cat != categoryNames[store.String(r["category"])] {
			continue
		}
		if found != nil {
			return nil, invalid("同一键有多个定义，请选择对应的分类和定义层级")
		}
		found = r
	}
	return found, nil
}
func excelBool(s, label string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "是", "true", "1", "启用":
		return true, nil
	case "否", "false", "0", "停用":
		return false, nil
	}
	return false, invalid(label + "请填写“是”或“否”")
}

func (s *Server) planTransferRow(q *Request, tx *sql.Tx, t transferTarget, c map[string]string, matches []store.Row, out store.Row, xac bool) (transferEdit, error) {
	var edit transferEdit
	skip := func(message string) (transferEdit, error) {
		out["action"], out["message"] = "skip", message
		return edit, nil
	}
	k := store.String(out["key"])
	if k == "" {
		return edit, invalid("缺少配置键")
	}
	state := strings.TrimSpace(c["值状态"])
	switch state {
	case "只读":
		return skip("请在配置来源维护")
	case "", "保留", "已填写", "未填写":
	default:
		return edit, invalid("值状态无效")
	}
	mode := strings.TrimSpace(c["单元策略"])
	switch mode {
	case "参考":
		return skip("参考行保留目标单元的配置")
	case "", "覆盖", "继承":
	default:
		return edit, invalid("单元策略无效")
	}
	level, cat := strings.TrimSpace(c["定义层级"]), strings.TrimSpace(c["分类"])
	r, err := fieldMatch(matches, level, cat)
	if err != nil {
		return edit, err
	}
	edit.field = r
	if r != nil {
		if why := transferReadOnly(t, r); why != "" {
			return skip(why + "，请在来源处维护")
		}
	}
	if t.view == "global" && xac && sensitiveCatalogKeys[k] {
		return skip("敏感值在敏感配置页维护")
	}
	text := c["配置值"] + c["值续一"] + c["值续二"]
	kind := ""
	if v := strings.TrimSpace(c["用途"]); v != "" {
		for raw, label := range kindNames {
			if v == label {
				kind = raw
				break
			}
		}
		if kind == "" {
			return edit, invalid("配置用途无效")
		}
	}
	if r == nil {
		for _, other := range matches {
			if store.Bool(other["read_only_source"]) {
				return edit, invalid("目标键由配置集或绑定资源维护")
			}
		}
		if len(matches) > 0 {
			return edit, invalid("定义层级或分类与目标键不符")
		}
		if cat != "" && cat != "应用运行" && !(t.view == "request" && cat == "资源申请") {
			return edit, invalid("目标环境缺少相应的预置定义")
		}
		if t.unit != nil && mode == "继承" {
			return skip("目标单元已继承")
		}
		if t.unit != nil && (level != "" && level != "单元自定义") && !xac {
			return edit, invalid("请先在目标环境配置相同的基础键")
		}
		if t.unit == nil && level != "" && !xac && !(level == "default" && t.view != "request" || level == "global" && t.view == "request") {
			return edit, invalid("目标环境缺少相同层级的定义")
		}
		if kind == "" {
			kind = "env"
			if t.view == "sensitive" || t.view == "request" && sensitiveCatalogKeys[k] {
				kind = "secret_env"
			}
		}
		if t.view != "request" && strings.HasPrefix(kind, "secret_") != (t.view == "sensitive") {
			return edit, invalid("请在对应用途的配置页面导入")
		}
		category := "runtime"
		if t.view == "request" {
			category = "request"
		}
		attrs := store.Row{"key": k, "kind": kind, "description": c["描述"], "filename": c["文件名"], "mount_path": c["挂载路径"]}
		r, err = newWorkspaceField(q, tx, t.unit, category, attrs)
		if err != nil {
			return edit, err
		}
		edit.field = r
	} else {
		d := store.Object(r["definition"])
		if kind != "" && fieldKind(d) != kind {
			return edit, invalid("用途与目标定义不符")
		}
		if (c["文件名"] != "" && c["文件名"] != store.String(d["filename"])) || (c["挂载路径"] != "" && c["挂载路径"] != store.String(d["mount_path"])) {
			return edit, invalid("文件名称或挂载路径与目标定义不一致")
		}
	}
	d := store.Object(r["definition"])
	secret := store.Bool(d["secret"])
	out["secret"] = secret
	fresh := r["id"] == nil && !store.Bool(r["legacy_request"])
	if xac && d["support"] == "inventory" {
		return skip("XAC 登记项，请核对后在来源处维护")
	}
	body := store.Row{}
	edit.body = body
	col := []struct{ name, key string }{{"启用", "enabled"}, {"锁定", "locked"}, {"引用", "referenced"}}
	for _, p := range col {
		if v := strings.TrimSpace(c[p.name]); v != "" {
			b, e := excelBool(v, p.name)
			if e != nil {
				return edit, e
			}
			body[p.key] = b
		}
	}
	unit := t.unit != nil
	if !unit && mode != "" {
		return edit, invalid("单元策略只适用于部署单元")
	}
	if t.view == "request" && body["locked"] != nil {
		return edit, invalid("资源申请参数不能锁定")
	}
	if unit && body["locked"] != nil {
		return edit, invalid("锁定只在环境级配置维护")
	}
	if (!unit || !secret) && body["referenced"] != nil {
		return edit, invalid("引用只适用于单元敏感配置")
	}
	if mode == "继承" {
		if fresh || r["override_id"] == nil {
			return skip("目标单元已继承")
		}
		body["inherit"] = true
		if secret && store.Bool(body["referenced"]) && r["unit_cipher"] == nil && store.Bool(r["referenced"]) {
			out["action"] = "unchanged"
			return edit, nil
		}
		if err = s.writeWorkspaceField(q, tx, t.unit, r, body, false); err != nil {
			return edit, err
		}
		out["action"], out["message"] = "update", "恢复环境继承"
		return edit, nil
	}
	oldValue, oldCipher, oldEnabled := r["value_text"], r["ciphertext"], store.Bool(r["enabled"])
	if unit {
		oldValue, oldCipher, oldEnabled = r["unit_value"], r["unit_cipher"], store.Bool(r["unit_enabled"])
	}
	hasText := text != "" || state == "已填写"
	// An exported secret is just a reference. It never creates a secret from blank or masked text.
	masked := text != "" && strings.Trim(strings.TrimSpace(text), "*") == ""
	if secret && (text == "" || masked) {
		hasText = false
		if !unit && (xac || masked) {
			return skip("已保留目标敏感值")
		}
		if !unit && oldCipher == nil && store.Bool(body["enabled"]) {
			if fresh {
				body["enabled"] = false
				out["message"] = "创建敏感定义，待目标填写"
			} else {
				return skip("目标缺少敏感值，请在本环境填写")
			}
		}
	}
	if state == "保留" && !secret && text == "" {
		hasText = false
	}
	if hasText {
		body["value"] = text
	}
	if fresh && body["enabled"] == nil {
		body["enabled"] = hasText
	}
	changed := fresh || unit && r["override_id"] == nil
	if desc := c["描述"]; !fresh && desc != "" && desc != store.String(d["description"]) && (!unit || store.Int(d["owner_unit"]) == t.target.Service) {
		body["description"] = desc
		changed = true
	}
	if hasText {
		if secret {
			if !q.User.In("environment", q.ID(), "secret.manage") && !(unit && q.User.In("namespace", store.Int(t.unit["namespace_id"]), "secret.manage")) {
				return edit, forbidden()
			}
			old, er := s.Box.Decrypt(store.String(oldCipher))
			if er != nil {
				return edit, er
			}
			if oldCipher == nil || old != text {
				changed = true
			} else {
				delete(body, "value")
			}
		} else if oldValue == nil || store.String(oldValue) != text {
			changed = true
		} else {
			delete(body, "value")
		}
	}
	if v, ok := body["enabled"]; ok {
		changed = changed || store.Bool(v) != oldEnabled
	} else if hasText && !oldEnabled {
		body["enabled"] = true
		changed = true
	}
	if v, ok := body["locked"]; ok {
		changed = changed || store.Bool(v) != store.Bool(r["locked"])
	}
	if v, ok := body["referenced"]; ok {
		changed = changed || store.Bool(v) != store.Bool(r["referenced"])
	}
	if !changed {
		out["action"] = "unchanged"
		return edit, nil
	}
	if err = s.writeWorkspaceField(q, tx, t.unit, r, body, false); err != nil {
		return edit, err
	}
	if unit && store.Bool(r["locked"]) && store.Bool(r["enabled"]) && !secret {
		return edit, conflict("环境已锁定此配置")
	}
	out["action"] = "update"
	if fresh {
		out["action"] = "create"
	}
	if !secret {
		if oldValue != nil {
			out["before"] = store.String(oldValue)
		}
		if hasText {
			out["after"] = text
		} else if oldValue != nil {
			out["after"] = store.String(oldValue)
		}
	}
	var changes []string
	if v, ok := body["enabled"]; ok && (fresh || store.Bool(v) != oldEnabled) {
		if store.Bool(v) {
			changes = append(changes, "启用")
		} else {
			changes = append(changes, "停用")
		}
	}
	if v, ok := body["locked"]; ok && store.Bool(v) != store.Bool(r["locked"]) {
		if store.Bool(v) {
			changes = append(changes, "锁定")
		} else {
			changes = append(changes, "解除锁定")
		}
	}
	if v, ok := body["referenced"]; ok && store.Bool(v) != store.Bool(r["referenced"]) {
		if store.Bool(v) {
			changes = append(changes, "引用敏感项")
		} else {
			changes = append(changes, "取消引用")
		}
	}
	if secret && hasText {
		changes = append(changes, "设置敏感值")
	}
	if len(changes) > 0 && out["message"] == nil {
		out["message"] = strings.Join(changes, "、")
	}
	return edit, nil
}
