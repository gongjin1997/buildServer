package server

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
	"swr.local/swr-builder/internal/contracts"
	"swr.local/swr-builder/internal/store"
)

const auditExportLimit = 10000

// The console shows audit times in China Standard Time; a fixed zone avoids depending on tzdata offline.
var auditExportZone = time.FixedZone("CST", 8*3600)

func (s *Server) auditExport(q *Request) (any, error) {
	clause, args, err := auditFilter(q.R.URL.Query())
	if err != nil {
		return nil, err
	}
	count, err := s.DB.One(q.Context(), "SELECT COUNT(*) AS n FROM audit_logs"+clause, args...)
	if err != nil {
		return nil, err
	}
	total := store.Int(count["n"])
	if total == 0 {
		return nil, invalid("没有符合条件的审计记录")
	}
	if total > auditExportLimit {
		return nil, invalid(fmt.Sprintf("符合条件的记录有 %d 条，一次最多导出 %d 条，请缩小时间范围", total, auditExportLimit))
	}
	rows, err := s.DB.Query(q.Context(), "SELECT id,created_at,username,action,target,detail,ip FROM audit_logs"+clause+" ORDER BY id DESC", args...)
	if err != nil {
		return nil, err
	}
	content, err := auditWorkbook(rows)
	if err != nil {
		return nil, err
	}
	q.AuditContext("audit.export", "", store.Row{"scope_type": "global", "count": len(rows)})
	name := "操作审计-" + time.Now().In(auditExportZone).Format("20060102-150405") + ".xlsx"
	return contracts.ConfigWorkbook{Filename: name, ContentBase64: base64.StdEncoding.EncodeToString(content)}, nil
}

var auditResultNames = map[string]string{"success": "成功", "failed": "失败", "denied": "拒绝"}

func auditWorkbook(rows []store.Row) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	const sheet = "操作审计"
	if err := f.SetSheetName("Sheet1", sheet); err != nil {
		return nil, err
	}
	header, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Color: []string{"21578B"}, Pattern: 1}})
	if err != nil {
		return nil, err
	}
	columns := []struct {
		title string
		width float64
	}{{"操作时间", 20}, {"操作者", 16}, {"来源地址", 16}, {"业务模块", 12}, {"对象类型", 12}, {"操作", 18}, {"对象", 32}, {"对象标识", 12}, {"结果", 8}, {"事件码", 28}, {"变更字段", 36}, {"附加明细", 60}}
	for i, column := range columns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellStr(sheet, cell, column.title); err != nil {
			return nil, err
		}
		name, _ := excelize.ColumnNumberToName(i + 1)
		if err := f.SetColWidth(sheet, name, name, column.width); err != nil {
			return nil, err
		}
	}
	last, _ := excelize.ColumnNumberToName(len(columns))
	if err := f.SetCellStyle(sheet, "A1", last+"1", header); err != nil {
		return nil, err
	}
	if err := f.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return nil, err
	}
	for i, row := range rows {
		decorateAudit(row)
		detail := store.Object(row["detail"])
		when := store.String(row["created_at"])
		if t, err := time.Parse(time.RFC3339, when); err == nil {
			when = t.In(auditExportZone).Format("2006-01-02 15:04:05")
		}
		object := store.String(detail["object_name"])
		if object == "" {
			object = store.String(row["object_label"])
			if id := store.String(row["object_id"]); id != "" {
				object += " #" + id
			}
		}
		extra := ""
		if len(detail) > 0 {
			extra = store.JSON(detail)
		}
		values := []string{when, store.String(row["username"]), store.String(row["ip"]), store.String(row["module_name"]), store.String(row["object_label"]),
			store.String(row["action_label"]), object, store.String(row["object_id"]), auditResultNames[store.String(row["result"])], store.String(row["action"]),
			strings.Join(store.Strings(detail["changed_fields"]), "、"), extra}
		for column, value := range values {
			cell, _ := excelize.CoordinatesToCellName(column+1, i+2)
			// Text cells keep values such as "=1" or leading zeroes literal.
			if err := f.SetCellStr(sheet, cell, value); err != nil {
				return nil, err
			}
		}
	}
	buffer, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
