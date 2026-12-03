package configxlsx

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestWorkbookPreservesLongAndLiteralExcelValues(t *testing.T) {
	long := strings.Repeat("🟢abc", 9400)
	list := []map[string]string{{"配置键": "LARGE", "配置值": long}, {"配置键": "FORMULA_TEXT", "配置值": "=SUM(1,2)"}, {"配置键": "CODE", "配置值": "  00042\n"}}
	data, e := Write("global", false, list, []string{"键", "说明"}, []string{"CODE", "文本编号"})
	if e != nil {
		t.Fatal(e)
	}
	r, e := Read(data, "global", false)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Rows) != 3 {
		t.Fatal(len(r.Rows))
	}
	for i, row := range r.Rows {
		c := row.Cells
		if c["配置值"]+c["值续一"]+c["值续二"] != list[i]["配置值"] {
			t.Fatalf("row %d did not round trip", i)
		}
	}
	if _, e = Read(data, "unit", true); e == nil {
		t.Fatal("misdirected sheet accepted")
	}
	f, e := excelize.OpenReader(bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	for sheet, want := range map[string]string{"全局配置": "A1:M4", Reference: "A1:B2"} {
		if got, err := f.GetSheetDimension(sheet); err != nil || got != want {
			t.Fatalf("%s dimensions %s: %v", sheet, got, err)
		}
	}
	if got, err := f.GetSheetDimension(Guide); err != nil || got == "A1" {
		t.Fatal("missing guide dimensions", got, err)
	}
	if e = f.SetCellFormula("全局配置", "B3", "SUM(1,2)"); e != nil {
		t.Fatal(e)
	}
	corrupt, e := f.WriteToBuffer()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Read(corrupt.Bytes(), "global", false); e == nil || !strings.Contains(e.Error(), "B3") {
		t.Fatal(e)
	}
}

func TestReadRoutesMultiSheetAndReferenceFormats(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	_ = f.SetSheetName("Sheet1", "通用配置")
	for i, h := range []string{"业务流程类型", "配置分组", "键", "值", "描述", "类型"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetCellStr("通用配置", col+"1", h)
	}
	for i, v := range []string{"ERP", "默认", "APP_TIMEOUT", "30", "超时时间", "global.common"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetCellStr("通用配置", col+"2", v)
	}

	_, _ = f.NewSheet("租户配置")
	for i, h := range []string{"配置类型", "产品", "部署单元", "配置名", "配置值", "描述"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetCellStr("租户配置", col+"1", h)
	}
	for i, v := range []string{"default.common", "orders", "orders-api", "TENANT_CODE", "cnnc", "租户编码"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetCellStr("租户配置", col+"2", v)
	}

	// Single-sheet RenterConfigExcelVO check
	rf := excelize.NewFile()
	defer rf.Close()
	_ = rf.SetSheetName("Sheet1", "租户配置")
	for i, h := range []string{"配置类型", "产品", "部署单元", "配置名", "配置值", "描述"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = rf.SetCellStr("租户配置", col+"1", h)
	}
	for i, v := range []string{"du.common", "orders", "orders-api", "TENANT_CODE", "cnnc", "租户编码"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = rf.SetCellStr("租户配置", col+"2", v)
	}
	rbuf, err := rf.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	rsheet, err := Read(rbuf.Bytes(), "unit", true)
	if err != nil || !rsheet.Reference || len(rsheet.Rows) != 1 || rsheet.Rows[0].Cells["配置名"] != "TENANT_CODE" {
		t.Fatalf("RenterConfigExcelVO should parse cleanly: sheet=%+v err=%v", rsheet, err)
	}

	// Multi-sheet workbook where one sheet is request and one is global should route cleanly to the matching view
	mf := excelize.NewFile()
	defer mf.Close()
	_ = mf.SetSheetName("Sheet1", "申请表")
	_ = mf.SetCellStr("申请表", "A1", "配置项")
	_ = mf.SetCellStr("申请表", "B1", "配置项值")
	_ = mf.SetCellStr("申请表", "A2", "REGION")
	_ = mf.SetCellStr("申请表", "B2", "cn-north")
	_, _ = mf.NewSheet("应用敏感配置")
	for i, h := range []string{"业务流程类型", "配置分组", "键", "值", "描述", "类型"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = mf.SetCellStr("应用敏感配置", col+"1", h)
	}
	for i, v := range []string{"ERP", "安全", "DB_PASS", "s3cr3t", "数据库密码", "du.secret"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = mf.SetCellStr("应用敏感配置", col+"2", v)
	}
	mbuf, err := mf.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	reqSheet, err := Read(mbuf.Bytes(), "request", false)
	if err != nil || !reqSheet.Reference || reqSheet.Name != "申请表" || len(reqSheet.Rows) != 1 {
		t.Fatalf("multi-sheet routing to request failed: sheet=%+v err=%v", reqSheet, err)
	}
	secSheet, err := Read(mbuf.Bytes(), "sensitive", false)
	if err != nil || !secSheet.Reference || secSheet.Name != "应用敏感配置" || len(secSheet.Rows) != 1 {
		t.Fatalf("multi-sheet routing to sensitive failed: sheet=%+v err=%v", secSheet, err)
	}
}
