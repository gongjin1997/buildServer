package server

import (
	"crypto/hmac"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"

	"swr.local/swr-builder/internal/store"
)

func (s *Server) configCopyRoutes() {
	s.Handle("POST", "/api/environments/{id}/config-copy/preview", "environment.config", false, false, func(q *Request) (any, error) {
		return s.handleConfigCopy(q, false)
	})
	s.Handle("POST", "/api/environments/{id}/config-copy", "environment.config", false, false, func(q *Request) (any, error) {
		return s.handleConfigCopy(q, true)
	})
}

type configCopyDiff struct {
	Key       string
	Category  string
	Level     string
	Kind      string
	Secret    bool
	Action    string // create, update, unchanged, skip
	Before    string
	After     string
	Reason    string
	Locked    bool
	Enabled   bool
	SourceRow store.Row
	TargetRow store.Row
}

func (s *Server) handleConfigCopy(q *Request, apply bool) (any, error) {
	if !q.User.In("environment", q.ID(), "environment.config") {
		return nil, forbidden()
	}
	targetID := q.ID()
	targetEnv, err := s.get(q.Context(), "environments", targetID)
	if err != nil {
		return nil, err
	}
	m, err := q.Body()
	if err != nil {
		return nil, err
	}
	sourceID := store.Int(m["source_environment_id"])
	if sourceID <= 0 || sourceID == targetID {
		return nil, invalid("请选择不同于当前环境的来源环境")
	}
	if !s.envVisible(q.Context(), q.User, sourceID) {
		return nil, missing()
	}
	sourceEnv, err := s.get(q.Context(), "environments", sourceID)
	if err != nil {
		return nil, err
	}
	view := strings.TrimSpace(store.String(m["view"]))
	if view == "" {
		view = "global"
	}
	if view != "global" && view != "control" && view != "sensitive" && view != "request" {
		return nil, invalid("仅支持复制全局配置、控制配置、敏感配置或申请参数")
	}
	if view == "sensitive" && apply && !q.User.In("environment", q.ID(), "secret.manage") {
		return nil, forbidden()
	}
	if view == "sensitive" && tierRank(store.String(sourceEnv["tier"])) > tierRank(store.String(targetEnv["tier"])) {
		// 敏感值只允许同级或由低级别向高级别复制，防止生产密钥回流到开发/测试（问题清单 P1-2）。
		return nil, fail(403, "SENSITIVE_COPY_DOWNGRADE", "不允许把较高级别环境的敏感配置复制到较低级别环境")
	}
	mode := strings.TrimSpace(store.String(m["mode"]))
	if mode == "" {
		mode = "missing_only"
	}
	if mode != "missing_only" && mode != "overwrite" {
		return nil, invalid("复制模式无效，仅支持 missing_only 或 overwrite")
	}
	selectedKeys := map[string]bool{}
	for _, k := range store.Strings(m["keys"]) {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			selectedKeys[trimmed] = true
		}
	}
	var confirmedPlan string
	if apply {
		if store.String(m["preview_token"]) == "" {
			return nil, fail(409, "CONFIG_COPY_PREVIEW_REQUIRED", "请先预览配置差异，再确认复制")
		}
		confirmedPlan, err = s.Box.Decrypt(store.String(m["preview_token"]))
		if err != nil {
			return nil, fail(409, "CONFIG_COPY_PLAN_CHANGED", "复制预览无效，请重新预览")
		}
	}

	loadEnvRows := func(db store.Queryer, envID int64) ([]store.Row, error) {
		query := `SELECT id,environment_id,category,key_name,level,app_id,definition,value_text,ciphertext,enabled,locked,version
			FROM environment_catalog
			WHERE environment_id=$1 AND deleted_at IS NULL AND app_id=0 AND level NOT LIKE 'unit-%'
			ORDER BY key_name,id`
		if apply {
			query += " FOR UPDATE"
		}
		return store.Query(q.Context(), db, query, envID)
	}
	matchesView := func(r store.Row) bool {
		cat := store.String(r["category"])
		def := store.Object(r["definition"])
		isSecret := store.Bool(def["secret"])
		if cat == "architecture" || cat == "deployment" || def["support"] == "inventory" {
			return false
		}
		switch view {
		case "request":
			return cat == "request"
		case "sensitive":
			return cat != "request" && isSecret
		case "control":
			return cat != "request" && !isSecret && store.Bool(r["locked"])
		default: // global
			return cat != "request" && !isSecret
		}
	}

	buildPlan := func(db store.Queryer) ([]configCopyDiff, map[string]int, error) {
		srcRows, err := loadEnvRows(db, sourceID)
		if err != nil {
			return nil, nil, err
		}
		dstRows, err := loadEnvRows(db, targetID)
		if err != nil {
			return nil, nil, err
		}
		dstByKey := map[string]store.Row{}
		for _, r := range dstRows {
			k := store.String(r["category"]) + "/" + store.String(r["key_name"])
			if _, exists := dstByKey[k]; !exists {
				dstByKey[k] = r
			}
		}
		diffs := []configCopyDiff{}
		counts := map[string]int{"create": 0, "update": 0, "unchanged": 0, "skip": 0}
		seen := map[string]bool{}
		for _, src := range srcRows {
			if !matchesView(src) {
				continue
			}
			keyName := store.String(src["key_name"])
			cat := store.String(src["category"])
			if cat == "request" && (keyName == "ENVIRONMENT" || keyName == "ENVIRONMENT_UPPER") {
				continue
			}
			// 仅复制来源环境中已有值或已启用的配置项
			srcHasValue := src["value_text"] != nil || store.String(src["ciphertext"]) != ""
			if !srcHasValue {
				continue
			}
			composite := cat + "/" + keyName
			if seen[composite] {
				continue
			}
			seen[composite] = true
			def := store.Object(src["definition"])
			isSecret := store.Bool(def["secret"])
			dst := dstByKey[composite]

			item := configCopyDiff{
				Key:       keyName,
				Category:  cat,
				Level:     store.String(src["level"]),
				Kind:      fieldKind(def),
				Secret:    isSecret,
				Locked:    store.Bool(src["locked"]),
				Enabled:   store.Bool(src["enabled"]),
				SourceRow: src,
				TargetRow: dst,
			}
			if !isSecret {
				item.After = store.String(src["value_text"])
				if dst != nil && dst["value_text"] != nil {
					item.Before = store.String(dst["value_text"])
				}
			} else {
				item.After = "〈敏感值，复制时服务端加密迁移〉"
				if dst != nil && store.String(dst["ciphertext"]) != "" {
					item.Before = "〈已配置〉"
				}
			}
			if isSecret && tierRank(store.String(sourceEnv["tier"])) > tierRank(store.String(targetEnv["tier"])) {
				// 申请参数也可能是敏感值，不能通过 view=request 绕过环境级别限制。
				item.Action = "skip"
				item.Reason = "不允许把较高级别环境的敏感配置复制到较低级别环境"
			} else if dst != nil && store.Bool(store.Object(dst["definition"])["secret"]) != isSecret {
				item.Action = "skip"
				item.Reason = "来源与目标配置的敏感类型不同，请在目标环境中直接修改"
			} else if dst == nil {
				item.Action = "create"
				item.Reason = "目标环境缺少此项"
			} else {
				dstHasValue := dst["value_text"] != nil || store.String(dst["ciphertext"]) != ""
				sameVal := false
				if isSecret {
					sameVal = dstHasValue && mode == "missing_only"
				} else {
					sameVal = dstHasValue && store.String(dst["value_text"]) == store.String(src["value_text"]) &&
						store.Bool(dst["enabled"]) == store.Bool(src["enabled"]) &&
						store.Bool(dst["locked"]) == store.Bool(src["locked"])
				}
				if sameVal {
					item.Action = "unchanged"
					item.Reason = "值已一致"
				} else if store.Bool(dst["locked"]) {
					item.Action = "skip"
					item.Reason = "目标环境此项已锁定，请在目标环境中直接修改"
				} else if dstHasValue && mode == "missing_only" {
					item.Action = "skip"
					item.Reason = "目标环境已有值（仅补缺模式跳过）"
				} else {
					item.Action = "update"
					if dstHasValue {
						item.Reason = "将覆盖目标环境现有值"
					} else {
						item.Reason = "将补齐目标环境空值"
					}
				}
			}
			counts[item.Action]++
			diffs = append(diffs, item)
		}
		sort.Slice(diffs, func(i, j int) bool {
			if diffs[i].Key == diffs[j].Key {
				return diffs[i].Category < diffs[j].Category
			}
			return diffs[i].Key < diffs[j].Key
		})
		return diffs, counts, nil
	}
	planStamp := func(diffs []configCopyDiff) string {
		// 绑定用户、两端环境、复制条件和真实数据（含密文/定义/版本）；不向客户端返回这些原始值。
		return "config-copy/" + store.Digest([]any{q.User.ID(), sourceID, targetID, view, mode,
			sourceEnv["version"], sourceEnv["tier"], targetEnv["version"], targetEnv["tier"], diffs})
	}

	if !apply {
		diffs, counts, err := buildPlan(s.DB.SQL)
		if err != nil {
			return nil, err
		}
		token, err := s.Box.Encrypt(planStamp(diffs))
		if err != nil {
			return nil, err
		}
		q.W.Header().Set("Cache-Control", "no-store")
		rows := make([]store.Row, 0, len(diffs))
		for _, d := range diffs {
			rows = append(rows, store.Row{
				"key":      d.Key,
				"category": d.Category,
				"kind":     d.Kind,
				"secret":   d.Secret,
				"action":   d.Action,
				"before":   d.Before,
				"after":    d.After,
				"enabled":  d.Enabled,
				"locked":   d.Locked,
				"reason":   d.Reason,
			})
		}
		return store.Row{
			"source_environment": store.Row{"id": sourceEnv["id"], "name": sourceEnv["name"], "code": sourceEnv["code"], "tier": sourceEnv["tier"]},
			"target_environment": store.Row{"id": targetEnv["id"], "name": targetEnv["name"], "code": targetEnv["code"], "tier": targetEnv["tier"]},
			"view":               view,
			"mode":               mode,
			"counts":             counts,
			"items":              rows,
			"preview_token":      token,
		}, nil
	}

	appliedKeys := []string{}
	keyList := make([]string, 0, len(selectedKeys))
	for key := range selectedKeys {
		keyList = append(keyList, key)
	}
	slices.Sort(keyList)
	receipt := store.Digest([]any{q.User.ID(), sourceID, targetID, view, mode, keyList, m["preview_token"]})
	err = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		// 按固定顺序锁定两端环境，交叉复制不会因反向获取锁而死锁。
		envs, err := store.Query(q.Context(), tx, "SELECT id,version,tier FROM environments WHERE id IN ($1,$2) AND deleted_at IS NULL ORDER BY id FOR UPDATE", sourceID, targetID)
		if err != nil {
			return err
		}
		if len(envs) != 2 {
			return missing()
		}
		for _, env := range envs {
			if store.Int(env["id"]) == sourceID {
				sourceEnv = env
			} else {
				targetEnv = env
			}
		}
		previous, err := operationReceipt(q.Context(), tx, "environment.config.copy", receipt, q.User.ID())
		if err == nil {
			appliedKeys = store.Strings(previous["keys"])
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		diffs, _, err := buildPlan(tx)
		if err != nil {
			return err
		}
		if !hmac.Equal([]byte(confirmedPlan), []byte(planStamp(diffs))) {
			return fail(409, "CONFIG_COPY_PLAN_CHANGED", "配置或复制条件已变化，请重新预览")
		}
		for _, d := range diffs {
			if d.Action != "create" && d.Action != "update" {
				continue
			}
			if len(selectedKeys) > 0 && !selectedKeys[d.Key] {
				continue
			}
			if d.Secret && !q.User.In("environment", q.ID(), "secret.manage") {
				return forbidden()
			}
			var val any = d.SourceRow["value_text"]
			var cipher any = d.SourceRow["ciphertext"]
			if d.Secret && store.String(cipher) != "" {
				// 验证密文有效并重新加密，确保独立性
				plain, err := s.Box.Decrypt(store.String(cipher))
				if err != nil {
					return err
				}
				reEnc, err := s.Box.Encrypt(plain)
				if err != nil {
					return err
				}
				cipher = reEnc
				val = nil
			}
			if d.TargetRow == nil {
				_, err := store.Insert(q.Context(), tx, "environment_catalog", store.Row{
					"environment_id": targetID,
					"category":       d.Category,
					"key_name":       d.Key,
					"level":          d.Level,
					"app_id":         0,
					"definition":     d.SourceRow["definition"],
					"value_text":     val,
					"ciphertext":     cipher,
					"enabled":        d.Enabled,
					"locked":         d.Locked,
					"usage_scoped":   true,
				})
				if err != nil {
					return err
				}
			} else {
				_, err := tx.ExecContext(q.Context(),
					"UPDATE environment_catalog SET value_text=$1,ciphertext=$2,enabled=$3,locked=$4,usage_scoped=TRUE,version=version+1,updated_at=CURRENT_TIMESTAMP WHERE id=$5",
					val, cipher, d.Enabled, d.Locked, d.TargetRow["id"])
				if err != nil {
					return err
				}
			}
			if d.Category == "request" {
				reqRow := store.Row{
					"definition": d.SourceRow["definition"],
					"value_text": val,
					"ciphertext": cipher,
					"enabled":    d.Enabled,
				}
				if err := updateRequestFromCatalog(q.Context(), tx, targetID, q.User.ID(), reqRow, d.Key); err != nil {
					return err
				}
			}
			appliedKeys = append(appliedKeys, d.Key)
		}
		slices.Sort(appliedKeys)
		if err := saveOperationReceipt(q.Context(), tx, "environment.config.copy", receipt, q.User.ID(), store.String(targetID), store.Row{"keys": appliedKeys}); err != nil {
			return err
		}
		return insertAudit(q.Context(), tx, q.User, "environment.config.copy", store.String(targetID), q.ClientIP(), store.Row{
			"source_environment_id": sourceID, "view": view, "mode": mode,
			"applied": len(appliedKeys), "keys": appliedKeys, "receipt": receipt,
		})
	})
	if err != nil {
		return nil, err
	}
	return store.Row{"applied": len(appliedKeys), "keys": appliedKeys}, nil
}

// tierRank 用于判断环境级别高低：dev < test < staging(历史) < prod。
func tierRank(tier string) int {
	switch tier {
	case "dev":
		return 1
	case "test":
		return 2
	case "staging":
		return 3
	case "prod":
		return 4
	}
	return 0
}
