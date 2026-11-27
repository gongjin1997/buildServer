package server

import (
	"database/sql"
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
	if !q.User.Can("environment.config") {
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
	if view == "sensitive" && apply && !q.User.Can("secret.manage") {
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

	loadEnvRows := func(db store.Queryer, envID int64) ([]store.Row, error) {
		return store.Query(q.Context(), db, `SELECT id,environment_id,category,key_name,level,app_id,definition,value_text,ciphertext,enabled,locked,version
			FROM environment_catalog
			WHERE environment_id=$1 AND deleted_at IS NULL AND app_id=0 AND level NOT LIKE 'unit-%'
			ORDER BY key_name,id`, envID)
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
			if dst == nil {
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
				} else if dstHasValue && store.Bool(dst["locked"]) {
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
		sort.Slice(diffs, func(i, j int) bool { return diffs[i].Key < diffs[j].Key })
		return diffs, counts, nil
	}

	if !apply {
		diffs, counts, err := buildPlan(s.DB.SQL)
		if err != nil {
			return nil, err
		}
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
		}, nil
	}

	appliedKeys := []string{}
	err = s.DB.Tx(q.Context(), func(tx *sql.Tx) error {
		if _, err := store.One(q.Context(), tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", targetID); err != nil {
			return err
		}
		diffs, _, err := buildPlan(tx)
		if err != nil {
			return err
		}
		for _, d := range diffs {
			if d.Action != "create" && d.Action != "update" {
				continue
			}
			if len(selectedKeys) > 0 && !selectedKeys[d.Key] {
				continue
			}
			if d.Secret && !q.User.Can("secret.manage") {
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
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(appliedKeys)
	q.AuditContext("environment.config.copy", targetID, store.Row{
		"source_environment_id": sourceID,
		"view":                  view,
		"mode":                  mode,
		"applied":               len(appliedKeys),
		"keys":                  appliedKeys,
	})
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
