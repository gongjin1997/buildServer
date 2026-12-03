package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"swr.local/swr-builder/internal/configxlsx"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
)

type transferTarget struct {
	view      string
	unit, env store.Row
	target    unitTarget
}

func (s *Server) transferTarget(q *Request, write bool) (transferTarget, error) {
	t := transferTarget{view: q.R.URL.Query().Get("view")}
	var err error
	t.env, err = s.workspaceEnv(q)
	if err != nil {
		return t, err
	}
	var sid int64
	if raw := q.R.URL.Query().Get("unit_id"); raw != "" {
		sid, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || sid < 0 {
			return t, invalid("部署单元无效")
		}
	}
	switch t.view {
	case "global", "request", "resources", "bindings":
		if sid != 0 {
			return t, invalid("环境配置不能指定部署单元")
		}
	case "unit":
		if sid < 1 {
			return t, invalid("请选择目标部署单元")
		}
	case "sensitive", "certificates":
	default:
		return t, invalid("配置类型无效")
	}
	if t.view == "certificates" {
		if !q.User.Any("certificate.view") || write && !q.User.In("environment", q.ID(), "environment.config") && !q.User.Any("service.config") {
			return t, forbidden()
		}
		if sid > 0 {
			t.unit, err = s.workspaceUnit(q, sid, write)
			if err != nil {
				return t, err
			}
		}
		return t, nil
	}
	if t.view == "resources" || t.view == "bindings" {
		if t.view == "resources" && (!write && !q.User.Any("resource.view") || write && !q.User.Any("resource.manage")) {
			return t, forbidden()
		}
		if t.view == "bindings" && write && !q.User.Any("service.create") && !q.User.Any("service.config") {
			return t, forbidden()
		}
		return t, nil
	}
	if sid > 0 {
		t.unit, err = s.workspaceUnit(q, sid, write)
		if err != nil {
			return t, err
		}
	} else if write && (!q.User.In("environment", q.ID(), "environment.config") || t.view == "sensitive" && !q.User.In("environment", q.ID(), "secret.manage")) {
		return t, forbidden()
	}
	t.target, err = s.fieldTarget(q.Context(), q.ID(), sid)
	return t, err
}

const transferBase = "/api/environments/{id}/config-transfer/"

func (s *Server) configTransferRoutes() {
	for _, action := range []string{"template", "export"} {
		s.Handle("GET", transferBase+action, "authenticated", false, false, func(q *Request) (any, error) {
			tx, err := s.DB.SQL.BeginTx(q.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
			if err != nil {
				return nil, err
			}
			defer tx.Rollback()
			scoped := *q
			scoped.R = q.R.WithContext(store.ReadTransaction(q.Context(), tx))
			q = &scoped
			t, err := s.transferTarget(q, false)
			if err != nil {
				return nil, err
			}
			// 部署架构 in the reference platform's own layout: one DeployArch row per deployment unit.
			if action == "export" && t.view == "bindings" && q.R.URL.Query().Get("format") == "deploy-arch" {
				records, err := s.deployArchRows(q)
				if err != nil {
					return nil, err
				}
				data, err := configxlsx.WriteDeployArch(records)
				if err != nil {
					return nil, invalid(err.Error())
				}
				q.W.Header().Set("Cache-Control", "no-store")
				return store.Row{"filename": store.String(t.env["code"]) + "-deploy-arch.xlsx", "content_base64": base64.StdEncoding.EncodeToString(data)}, nil
			}
			rows := []map[string]string{}
			if action == "export" && t.view == "certificates" {
				rows, err = s.certificateTransferRows(q, t)
				if err != nil {
					return nil, err
				}
			} else if action == "export" && t.view == "resources" {
				rows, err = s.resourceTransferRows(q, t)
				if err != nil {
					return nil, err
				}
			} else if action == "export" && t.view == "bindings" {
				rows, err = s.bindingTransferRows(q, t)
				if err != nil {
					return nil, err
				}
			} else if action == "export" {
				all, err := s.transferFields(q, t)
				if err != nil {
					return nil, err
				}
				for _, r := range all {
					if transferMatches(q, t, r) {
						rows = append(rows, transferCells(t, r))
					}
				}
			}
			isUnit := t.unit != nil
			var reference [][]string
			if action == "template" {
				reference, err = s.transferReference(q, t)
				if err != nil {
					return nil, err
				}
			}
			data, err := configxlsx.Write(t.view, isUnit, rows, reference...)
			if err != nil {
				return nil, invalid(err.Error())
			}
			name := store.String(t.env["code"]) + "-" + configxlsx.Title(t.view, isUnit)
			if isUnit {
				name += "-" + store.String(t.unit["name"])
			}
			if action == "template" {
				name += "-模板"
			}
			q.W.Header().Set("Cache-Control", "no-store")
			return store.Row{"filename": name + ".xlsx", "content_base64": base64.StdEncoding.EncodeToString(data)}, nil
		})
	}
	for _, action := range []string{"preview", "apply"} {
		s.Handle("POST", transferBase+action, "authenticated", false, false, func(q *Request) (any, error) { return s.importConfigSheet(q, action == "apply") })
	}
}

func readTransferFile(q *Request) ([]byte, string, error) {
	q.R.Body = http.MaxBytesReader(q.W, q.R.Body, configxlsx.MaxBytes+(64<<10))
	if err := q.R.ParseMultipartForm(configxlsx.MaxBytes + (64 << 10)); err != nil {
		return nil, "", invalid("请上传不超过 10 MiB 的 .xlsx 文件")
	}
	defer q.R.MultipartForm.RemoveAll()
	if len(q.R.MultipartForm.File["file"]) != 1 || len(q.R.MultipartForm.File) != 1 {
		return nil, "", invalid("请选择一个 Excel 文件")
	}
	f, header, err := q.R.FormFile("file")
	if err != nil {
		return nil, "", invalid("缺少 Excel 文件")
	}
	defer f.Close()
	if !strings.EqualFold(filepath.Ext(header.Filename), ".xlsx") {
		return nil, "", invalid("请选择 .xlsx 文件")
	}
	if header.Size < 1 || header.Size > configxlsx.MaxBytes {
		return nil, "", invalid("文件大小必须为 1 字节至 10 MiB")
	}
	b, err := io.ReadAll(io.LimitReader(f, configxlsx.MaxBytes+1))
	if err != nil || len(b) > configxlsx.MaxBytes {
		return nil, "", invalid("工作簿读取失败或超过 10 MiB")
	}
	return b, q.R.FormValue("token"), nil
}

type transferEdit struct {
	field, body store.Row
	save        func() error
}
type transferPlan struct {
	rows     []store.Row
	edits    []transferEdit
	counts   map[string]int
	versions []string
}

func (s *Server) importConfigSheet(q *Request, apply bool) (any, error) {
	t, err := s.transferTarget(q, true)
	if err != nil {
		return nil, err
	}
	data, token, err := readTransferFile(q)
	if err != nil {
		return nil, err
	}
	book, err := configxlsx.Read(data, t.view, t.unit != nil)
	if err != nil {
		return nil, invalid(err.Error())
	}
	// A confirmed file is bound to the exact bytes, user, tenant scope and target revisions.
	fileID := security.HashToken(fmt.Sprintf("%d/%d/%d/%s/%x", q.User.ID(), q.ID(), store.Int(t.unit["id"]), t.view+fmt.Sprintf("/%d/%d", q.Int("project_id"), q.Int("app_id")), sha256.Sum256(data)))
	var signedState string
	if apply {
		if !strings.HasPrefix(token, "enc:v2:") {
			return nil, conflict("请先预览此文件")
		}
		stamp, e := s.Box.Decrypt(token)
		if e != nil {
			return nil, conflict("预览无效，请重新预览")
		}
		id, state, ok := strings.Cut(stamp, "/")
		if !ok || id != fileID {
			return nil, conflict("文件或目标已变化，请重新预览")
		}
		signedState = state
	}
	opts := &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	if apply {
		opts = nil
	}
	tx, err := s.DB.SQL.BeginTx(q.Context(), opts)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	scoped := *q
	scoped.R = q.R.WithContext(store.ReadTransaction(q.Context(), tx))
	q = &scoped
	if apply {
		if _, err = store.One(q.Context(), tx, "SELECT id FROM environments WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", q.ID()); err != nil {
			return nil, err
		}
		if t.unit != nil {
			if _, err = store.One(q.Context(), tx, "SELECT id FROM services WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", t.unit["id"]); err != nil {
				return nil, err
			}
		}
	}
	t, err = s.transferTarget(q, true)
	if err != nil {
		return nil, err
	}
	receipt := security.HashToken(token)
	actor := store.String(q.User.User["username"])
	if apply {
		// Audit and edits are committed together. Retrying a confirmed upload returns its original result.
		r, e := operationReceipt(q.Context(), tx, "environment.config.import", receipt, q.User.ID())
		if e == nil {
			return store.Row{"applied": r["applied"]}, nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
	}
	var plan transferPlan
	switch t.view {
	case "certificates":
		if apply {
			for _, stmt := range []string{"LOCK TABLE namespaces,apps,projects IN SHARE MODE", "LOCK TABLE services,environment_app_templates,certificates IN SHARE ROW EXCLUSIVE MODE"} {
				if _, err = tx.ExecContext(q.Context(), stmt); err != nil {
					return nil, err
				}
			}
		}
		plan, err = s.planCertificateTransfer(q, tx, t, book)
	case "resources":
		if apply {
			for _, stmt := range []string{"LOCK TABLE namespaces,clusters IN SHARE MODE", "LOCK TABLE resources,resource_dependencies IN SHARE ROW EXCLUSIVE MODE"} {
				if _, err = tx.ExecContext(q.Context(), stmt); err != nil {
					return nil, err
				}
			}
		}
		plan, err = s.planResourceTransfer(q, tx, t, book)
	case "bindings":
		if apply {
			for _, stmt := range []string{"LOCK TABLE namespaces,clusters,apps,projects IN SHARE MODE", "LOCK TABLE environment_profiles IN SHARE ROW EXCLUSIVE MODE", "LOCK TABLE services IN SHARE ROW EXCLUSIVE MODE", "LOCK TABLE resources,environment_selections,config_sets,parameter_sets,project_namespaces IN SHARE MODE"} {
				if _, err = tx.ExecContext(q.Context(), stmt); err != nil {
					return nil, err
				}
			}
		}
		plan, err = s.planBindingTransfer(q, tx, t, book)
	default:
		plan, err = s.planTransfer(q, tx, t, book)
	}
	if err != nil {
		return nil, err
	}
	state := security.HashToken(store.JSON(plan.versions))
	if apply {
		if state != signedState {
			return nil, conflict("目标配置已变化，请重新预览")
		}
		if plan.counts["error"] != 0 || len(plan.edits) == 0 {
			return nil, conflict("没有可确认的有效变更，请重新预览")
		}
		for _, edit := range plan.edits {
			if edit.save != nil {
				err = edit.save()
			} else {
				err = s.writeWorkspaceField(q, tx, t.unit, edit.field, edit.body, true)
			}
			if err != nil {
				return nil, err
			}
		}
		applied := plan.counts["create"] + plan.counts["update"]
		detail := store.JSON(store.Row{"view": t.view, "unit_id": store.Int(t.unit["id"]), "applied": applied, "receipt": receipt})
		_, err = tx.ExecContext(q.Context(), "INSERT INTO audit_logs(created_at,username,action,target,detail,ip) VALUES(CURRENT_TIMESTAMP,$1,'environment.config.import',$2,$3,$4)", actor, store.String(q.ID()), detail, q.ClientIP())
		if err != nil {
			return nil, err
		}
		if err = saveOperationReceipt(q.Context(), tx, "environment.config.import", receipt, q.User.ID(), store.String(q.ID()), store.Row{"applied": applied}); err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return store.Row{"applied": applied}, nil
	}
	q.W.Header().Set("Cache-Control", "no-store")
	can := len(plan.edits) > 0 && plan.counts["error"] == 0
	if can {
		token, err = s.Box.Encrypt(fileID + "/" + state)
		if err != nil {
			return nil, err
		}
	} else {
		token = ""
	}
	return store.Row{"rows": plan.rows, "counts": plan.counts, "can_apply": can, "token": token}, nil
}

func (s *Server) transferFields(q *Request, t transferTarget) ([]store.Row, error) {
	rows, err := s.DB.Query(q.Context(), fieldQuery+" ORDER BY c.key_name,c.app_id,c.level,c.id", q.ID(), t.target.App, t.target.Service)
	if err != nil {
		return nil, err
	}
	fields := []store.Row{}
	reqKeys := map[string]bool{}
	for _, r := range rows {
		d := store.Object(r["definition"])
		if owner := store.Int(d["owner_unit"]); owner > 0 && owner != t.target.Service {
			continue
		}
		cat := store.String(r["category"])
		if t.view == "request" {
			if cat != "request" {
				continue
			}
			reqKeys[store.String(r["key_name"])] = true
		} else if cat == "request" || cat == "architecture" || store.Bool(d["secret"]) != (t.view == "sensitive") {
			continue
		}
		if configRowInView(r, t.view, t.target.Service) {
			fields = append(fields, r)
		}
	}
	if t.view == "request" {
		// Older application forms stored custom keys only in the request. Keep them transferable.
		requests, e := s.DB.Query(q.Context(), "SELECT entries,version FROM environment_requests WHERE environment_id=$1", q.ID())
		if e != nil {
			return nil, e
		}
		if len(requests) > 0 {
			for _, v := range store.Array(requests[0]["entries"]) {
				entry := store.Object(v)
				k := store.String(entry["key"])
				if reqKeys[k] {
					continue
				}
				d := store.Row{"key": k, "category": "request", "secret": store.Bool(entry["secret"]), "description": entry["description"], "groups": []string{"自定义"}}
				fields = append(fields, store.Row{"legacy_request": true, "environment_id": q.ID(), "level": "global", "category": "request", "key_name": k, "enabled": true, "definition": store.JSON(d), "value_text": entry["value"], "ciphertext": entry["ciphertext"], "version": requests[0]["version"], "usage_scoped": true})
			}
		}
		return fields, nil
	}
	extras, err := s.configSourceFields(q, t.target, t.unit, "", t.view == "sensitive")
	if err != nil {
		return nil, err
	}
	return appendConfigSources(fields, extras), nil
}

func transferMatches(q *Request, t transferTarget, r store.Row) bool {
	d := store.Object(r["definition"])
	key := store.String(r["key_name"])
	hay := key + " " + fieldDescription(r, d) + " " + strings.Join(store.Strings(d["groups"]), " ")
	if t.view == "request" {
		hay = key + " " + store.String(r["definition"])
	}
	if store.Bool(r["read_only_source"]) {
		hay = store.String(r["key"]) + " " + store.String(r["source"])
	}
	params := q.R.URL.Query()
	if cat := params.Get("category"); cat != "" && r["category"] != cat && !(cat == "structure" && r["category"] == "deployment") {
		return false
	}
	if t.view != "request" {
		public := r
		if !store.Bool(r["read_only_source"]) {
			public = fieldPublic(store.Clone(r), t.unit, t.target)
		}
		if !workspaceFilters(q, public) {
			return false
		}
	}
	if q := strings.ToLower(strings.TrimSpace(params.Get("q"))); q != "" && !strings.Contains(strings.ToLower(hay), q) {
		return false
	}
	if t.view != "request" {
		return true
	}
	switch params.Get("state") {
	case "pending":
		return r["value_text"] == nil && r["ciphertext"] == nil && len(store.Array(r["bindings"])) == 0
	case "enabled":
		return store.Bool(r["enabled"])
	}
	return true
}

var kindNames = map[string]string{"env": "环境变量", "file": "配置文件", "secret_env": "敏感环境变量", "secret_file": "敏感文件"}
var categoryNames = map[string]string{"runtime": "应用运行", "structure": "部署规格", "deployment": "部署参数", "request": "资源申请"}

func yesNo(v any) string {
	if store.Bool(v) {
		return "是"
	}
	return "否"
}
func transferLevel(r store.Row) string {
	if store.Int(store.Object(r["definition"])["owner_unit"]) > 0 {
		return "单元自定义"
	}
	if store.Int(r["app_id"]) > 0 {
		return "应用预置"
	}
	return store.String(r["level"])
}
func transferReadOnly(t transferTarget, r store.Row) string {
	if store.Bool(r["read_only_source"]) {
		return store.String(r["source"])
	}
	d := store.Object(r["definition"])
	if len(store.Array(r["bindings"])) > 0 || store.String(d["resource"]) != "" {
		return "绑定资源"
	}
	if t.unit == nil && r["level"] == "application" && store.Int(r["app_id"]) == 0 {
		return "应用级定义"
	}
	if r["category"] == "request" && (r["key_name"] == "ENVIRONMENT" || r["key_name"] == "ENVIRONMENT_UPPER") && !store.Bool(r["enabled"]) && store.Int(r["version"]) == 1 {
		return "环境编码自动生成"
	}
	return ""
}
func transferCells(t transferTarget, r store.Row) map[string]string {
	d := store.Object(r["definition"])
	c := map[string]string{"配置键": store.String(r["key_name"]), "用途": kindNames[fieldKind(d)], "分类": categoryNames[store.String(r["category"])], "定义层级": transferLevel(r), "文件名": store.String(d["filename"]), "挂载路径": store.String(d["mount_path"]), "描述": fieldDescription(r, d), "启用": yesNo(r["enabled"]), "来源": "环境配置"}
	val := r["value_text"]
	secret := store.Bool(d["secret"])
	if store.Bool(r["read_only_source"]) {
		c["配置键"] = store.String(r["key"])
		c["用途"] = kindNames[store.String(r["kind"])]
		secret = store.Bool(r["secret"])
		val = r["value"]
	}
	if t.unit != nil && !store.Bool(r["read_only_source"]) {
		projected := projectField(store.Clone(r), t.target)
		c["来源"] = store.String(projected["source"])
		c["单元策略"] = "参考"
		val = projected["value_text"]
		c["启用"] = yesNo(projected["enabled"])
		c["引用"] = yesNo(projected["referenced"])
		if r["override_id"] != nil {
			c["单元策略"] = "覆盖"
			val = r["unit_value"]
			c["启用"] = yesNo(r["unit_enabled"])
			c["引用"] = yesNo(r["referenced"])
		}
	}
	c["值状态"] = "未填写"
	if val != nil {
		c["配置值"] = store.String(val)
		c["值状态"] = "已填写"
	}
	if secret {
		c["值状态"] = "保留"
		c["配置值"] = ""
	}
	if reason := transferReadOnly(t, r); reason != "" {
		c["来源"] = reason
		c["值状态"] = "只读"
		if t.unit != nil {
			c["单元策略"] = "参考"
		}
	}
	return c
}

// Confirmed imports and copies are replayed from operation_receipts (kind + receipt), keyed by the user ID so a
// renamed account still replays and audit retention cannot change idempotency.
func operationReceipt(ctx context.Context, db store.Queryer, kind, receipt string, user int64) (store.Row, error) {
	r, err := store.One(ctx, db, "SELECT result FROM operation_receipts WHERE kind=$1 AND receipt=$2 AND user_id=$3", kind, receipt, user)
	if err != nil {
		return nil, err
	}
	return store.Object(r["result"]), nil
}

func saveOperationReceipt(ctx context.Context, tx *sql.Tx, kind, receipt string, user int64, target string, result store.Row) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO operation_receipts(kind,receipt,user_id,target,result,created_at) VALUES($1,$2,$3,$4,$5,CURRENT_TIMESTAMP)", kind, receipt, user, target, store.JSON(result))
	return err
}
