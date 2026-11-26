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
	for sheet, want := range map[string]string{"全局配置": "A1:N4", Reference: "A1:B2"} {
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
