// Package configxlsx exchanges editable environment configuration with Excel, including the reference platform's export sheets.
package configxlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

const MaxBytes = 10 << 20
const maxExpanded = 64 << 20
const maxRows = 5000
const AccountRowsLimit = 200
const Guide = "填写说明"
const Reference = "字段参考"

type Row struct {
	Number int
	Cells  map[string]string
}

type Sheet struct {
	Name string
	Rows []Row
	// Headers is the data sheet's header row.
	Headers []string
	// Reference marks a sheet in the reference platform's export layout (配置、申请或部署架构导出表).
	Reference bool
}

func Title(view string, unit bool) string {
	if view == "sensitive" && unit {
		return "单元敏感配置"
	}
	return map[string]string{"request": "资源申请", "global": "全局配置", "unit": "部署单元配置", "sensitive": "敏感配置", "resources": "资源台账", "bindings": "资源绑定", "certificates": "证书挂载", "accounts": "账号导入"}[view]
}

func columns(view string, unit bool) []string {
	if view == "accounts" {
		return []string{"用户名", "显示名称", "邮箱", "启用"}
	}
	if view == "certificates" {
		return []string{"归属", "项目", "应用", "部署单元", "命名空间", "集群", "证书名称", "挂载路径", "操作", "文件名"}
	}
	if view == "resources" {
		return []string{"资源名称", "资源类型", "作用域", "命名空间", "集群", "说明", "上级类型", "上级名称", "依赖资源", "属性", "状态"}
	}
	if view == "bindings" {
		return []string{"项目", "应用", "部署单元", "命名空间", "集群", "工作负载", "资源绑定", "appId", "opAccount", "serviceCode", "containerType", "状态"}
	}
	cols := []string{"配置键", "配置值", "启用", "用途"}
	if unit {
		cols = append(cols, "单元策略")
		if view == "sensitive" {
			cols = append(cols, "引用")
		}
	}
	cols = append(cols, "描述")
	if view != "request" {
		cols = append(cols, "文件名", "挂载路径")
	}
	return append(cols, "值状态", "分类", "定义层级", "来源", "值续一", "值续二")
}

func rowLimit(view string) int {
	if view == "accounts" {
		return AccountRowsLimit
	}
	return maxRows
}

var dropdowns = map[string][]string{
	"启用": {"是", "否"}, "引用": {"是", "否"},
	"单元策略": {"覆盖", "继承", "参考"}, "值状态": {"已填写", "未填写", "保留", "只读"},
	"用途": {"环境变量", "配置文件", "敏感环境变量", "敏感文件"},
}

// Write all data as text. Excel must preserve leading zeroes, line breaks and literal '='.
// DeployArchColumns are the columns of the reference platform's 部署架构 export (sheet DeployArch), in that export's order.
// Kafka is not part of the deployment configuration (2026-12-04): its two columns are left out, and ignored on import.
var DeployArchColumns = []string{"productName", "duName", "appId", "containerType", "opAccount",
	"infrastructure::redis_cluster", "infrastructure::ingress_elb", "infrastructure::gauss_cluster",
	"infrastructure::etcd", "infrastructure::elb_certificate", "infrastructure::cce_cluster",
	"application::namespace", "application::gauss_user", "application::gauss_schema", "application::gauss_db"}

// WriteDeployArch writes deployment units in the reference platform's DeployArch layout, so the file round-trips with the reference platform's 覆盖导入.
func WriteDeployArch(records []map[string]string) ([]byte, error) {
	if len(records) > rowLimit("bindings") {
		return nil, fmt.Errorf("一次最多导出 %d 行，请缩小筛选范围", rowLimit("bindings"))
	}
	f := excelize.NewFile()
	defer f.Close()
	const name = "DeployArch"
	if err := f.SetSheetName("Sheet1", name); err != nil {
		return nil, err
	}
	textStyle, err := f.NewStyle(&excelize.Style{NumFmt: 49})
	if err != nil {
		return nil, err
	}
	for i, key := range DeployArchColumns {
		col, _ := excelize.ColumnNumberToName(i + 1)
		if err = f.SetColStyle(name, col, textStyle); err != nil {
			return nil, err
		}
		if err = f.SetColWidth(name, col, col, 22); err != nil {
			return nil, err
		}
		if err = f.SetCellStr(name, col+"1", key); err != nil {
			return nil, err
		}
		for row, record := range records {
			if err = f.SetCellStr(name, fmt.Sprintf("%s%d", col, row+2), record[key]); err != nil {
				return nil, err
			}
		}
	}
	var out bytes.Buffer
	if err = f.Write(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func Write(view string, unit bool, records []map[string]string, reference ...[]string) ([]byte, error) {
	limit := rowLimit(view)
	if len(records) > limit {
		return nil, fmt.Errorf("一次最多导出 %d 行，请缩小筛选范围", limit)
	}
	f := excelize.NewFile()
	defer f.Close()
	name := Title(view, unit)
	if err := f.SetSheetName("Sheet1", name); err != nil {
		return nil, err
	}
	if _, err := f.NewSheet(Guide); err != nil {
		return nil, err
	}
	header, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"}, Fill: excelize.Fill{Type: "pattern", Color: []string{"21578B"}, Pattern: 1}})
	if err != nil {
		return nil, err
	}
	textStyle, err := f.NewStyle(&excelize.Style{NumFmt: 49})
	if err != nil {
		return nil, err
	}
	cols := columns(view, unit)
	for i, key := range cols {
		col, _ := excelize.ColumnNumberToName(i + 1)
		if err = f.SetColStyle(name, col, textStyle); err != nil {
			return nil, err
		}
		if err = f.SetCellStr(name, col+"1", key); err != nil {
			return nil, err
		}
		width := 15.0
		switch key {
		case "配置键", "描述", "挂载路径", "来源", "资源名称", "命名空间", "部署单元", "用户名", "显示名称", "邮箱":
			width = 36
		case "配置值", "资源绑定", "属性", "依赖资源":
			width = 52
		}
		if err = f.SetColWidth(name, col, col, width); err != nil {
			return nil, err
		}
		if options := dropdowns[key]; len(options) > 0 {
			dv := excelize.NewDataValidation(true)
			dv.Sqref = fmt.Sprintf("%s2:%s%d", col, col, limit+1)
			if err = dv.SetDropList(options); err != nil {
				return nil, err
			}
			if err = f.AddDataValidation(name, dv); err != nil {
				return nil, err
			}
		}
	}
	for i, r := range records {
		chunks := splitValue(r["配置值"])
		if len(chunks) > 3 {
			return nil, fmt.Errorf("第 %d 行超出 Excel 模板的文本容量", i+2)
		}
		for j, key := range cols {
			v := r[key]
			switch key {
			case "配置值":
				v = chunks[0]
			case "值续一":
				if len(chunks) > 1 {
					v = chunks[1]
				}
			case "值续二":
				if len(chunks) > 2 {
					v = chunks[2]
				}
			}
			if len([]rune(v)) > 32767 || len(utf16.Encode([]rune(v))) > 32767 {
				return nil, fmt.Errorf("第 %d 行的%s超出 Excel 单个单元格上限", i+2, key)
			}
			if v == "" {
				continue
			}
			cell, _ := excelize.CoordinatesToCellName(j+1, i+2)
			if err = f.SetCellStr(name, cell, v); err != nil {
				return nil, err
			}
		}
	}
	last, _ := excelize.ColumnNumberToName(len(cols))
	if err = f.SetCellStyle(name, "A1", last+"1", header); err != nil {
		return nil, err
	}
	if err = f.SetPanes(name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return nil, err
	}
	if err = f.AutoFilter(name, fmt.Sprintf("A1:%s%d", last, max(2, len(records)+1)), nil); err != nil {
		return nil, err
	}
	guide := [][]string{
		{"项目", "填写方法"},
		{"目标", name + "。在目标环境或所选部署单元打开导入，预览每一行后确认。"},
		{"从模板新增", "在数据表第一条空行填写配置键和值。启用留空时，有值的新增项自动启用。用途留空时按当前页面判断。"},
		{"跨环境", "源表使用配置键、分类和定义层级匹配。保留导出行的分类和定义层级，新建自定义键可留空。省略的行不删除目标数据。"},
		{"文本与空值", "列按文本填写，保留前导零、空格和换行。显式空字符串可将值状态设为“已填写”；“未填写”保留目标未提供的值。长文本按配置值、值续一、值续二顺序拼接。"},
		{"敏感配置", "星号或留空表示保留目标凭据。需要更新时直接填写新值，导出和差异预览始终隐藏原文。"},
		{"来源", "值状态为“只读”的行展示资源绑定、环境自动生成值或版本化配置集。需要修改时到来源处操作。"},
	}
	if unit {
		guide = append(guide, []string{"单元策略", "覆盖写入当前单元；继承可恢复目标的环境值；参考只展示继承结果。敏感引用可独立于私有值。"})
	}
	if view == "global" || view == "sensitive" {
		guide = append(guide, []string{"文件配置", "用途选择配置文件或敏感文件，同时填写文件名和完整的绝对挂载路径。"})
	}
	if view == "resources" {
		guide = [][]string{{"项目", "填写方法"}, {"目标", "在目标环境维护资源台账。按作用域、资源类型和名称匹配，命名空间资源同时填写命名空间，可用集群消除同名歧义。"}, {"作用域", "环境或命名空间。平台共享资源只读。"}, {"属性", "输入 JSON 对象，属性名、必填字段和类型见台账中新建该类型资源的表单。示例端点 endpoint 的属性为 {\"name\":\"ORDERS\",\"url\":\"https://orders.example\"}。敏感属性在导出时隐藏。"}, {"依赖资源", "依赖格式为 JSON 数组，例如 [\"gauss_cluster/main\"]。引用平台资源使用 platform:类型/名称，上级类型也可填 platform:类型。可在同一工作簿登记上级和依赖。"}}
	}
	if view == "bindings" {
		guide = [][]string{{"项目", "填写方法"}, {"目标", "每行登记或更新一个部署单元。填写产品树中的项目、应用、单元名称和目标环境内已分配给该项目的命名空间。可填写集群以消除同名歧义。"}, {"新单元", "工作负载可填 Deployment 或 DaemonSet，留空沿用应用模板。资源绑定留空沿用环境预置，缺少必需依赖时先登记待补。"}, {"已有单元", "资源绑定留空保留现有关系；填写时替换为表中各项。填写“清空”可明确移除本单元配置的资源绑定。镜像纳管单元需先整套接管。"}, {"资源绑定", "每行一个资源引用，格式为 作用域/类型/名称#用途别名。可省略作用域和#别名。绑定指向资源本身，资源更新后随配置生效下发。例如 环境/endpoint/orders#ORDERS。"}, {"架构属性", "appId、opAccount、serviceCode、containerType 留空保留目标值。新登记和现有变更均只写数据库，部署仍通过发布流程。"}, {"部署架构表", "也可在本页预检原部署架构工作表。将产品、单元、集群、命名空间及基础设施名称匹配到 SWR 的实际登记。"}}
	}
	if view == "certificates" {
		guide = [][]string{{"项目", "填写方法"}, {"归属", "填写应用模板或部署单元。选定单元后可留空目标列，直接填写证书名称和挂载路径。"}, {"挂载", "每行一份证书，按目标环境内的证书名称定位，挂载证书的当前文件；证书重新上传后随配置生效下发。例：挂载路径 /etc/tls/server.pem。目标缺少证书时先到证书库上传，再重新预览。"}, {"操作", "挂载可新增或更改指定证书，卸载仅移除这一项。恢复模板将该单元所有证书挂载交回应用模板。参考行保留目标配置。"}, {"保密", "表中只交换引用。证书或私钥内容使用证书库的原文件上传和授权下载。"}}
	}
	if view == "accounts" {
		guide = [][]string{
			{"项目", "填写方法"},
			{"用户名", "必填。2–32 位英文字母、数字、下划线、点、@ 或连字符，首位为字母或数字。用户名忽略大小写后须唯一。"},
			{"显示名称与邮箱", "均可留空。若填写邮箱，请输入单一地址。"},
			{"启用", "选填「是」或「否」。留空时启用。"},
			{"导入", fmt.Sprintf("每行一个账号，一次最多 %d 行。系统使用确认导入时的默认初始密码，首次登录须修改密码。", limit)},
			{"授权", "账号创建后可前往用户管理的授权页配置角色和作用域。"},
		}
	}
	for i, line := range guide {
		if err = f.SetSheetRow(Guide, fmt.Sprintf("A%d", i+1), &line); err != nil {
			return nil, err
		}
	}
	if err = f.SetColWidth(Guide, "A", "A", 23); err != nil {
		return nil, err
	}
	if err = f.SetColWidth(Guide, "B", "B", 112); err != nil {
		return nil, err
	}
	if err = f.SetCellStyle(Guide, "A1", "B1", header); err != nil {
		return nil, err
	}
	if err = f.SetSheetDimension(name, fmt.Sprintf("A1:%s%d", last, len(records)+1)); err != nil {
		return nil, err
	}
	if err = f.SetSheetDimension(Guide, fmt.Sprintf("A1:B%d", len(guide))); err != nil {
		return nil, err
	}
	if len(reference) > 0 {
		if _, err = f.NewSheet(Reference); err != nil {
			return nil, err
		}
		for i, row := range reference {
			if err = f.SetSheetRow(Reference, fmt.Sprintf("A%d", i+1), &row); err != nil {
				return nil, err
			}
		}
		last, _ := excelize.ColumnNumberToName(len(reference[0]))
		if err = f.SetSheetDimension(Reference, fmt.Sprintf("A1:%s%d", last, len(reference))); err != nil {
			return nil, err
		}
		if err = f.SetColWidth(Reference, "A", last, 26); err != nil {
			return nil, err
		}
		if err = f.SetColWidth(Reference, "A", "A", 48); err != nil {
			return nil, err
		}
		if err = f.SetColWidth(Reference, last, last, 70); err != nil {
			return nil, err
		}
		if err = f.SetCellStyle(Reference, "A1", last+"1", header); err != nil {
			return nil, err
		}
		if err = f.SetPanes(Reference, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
			return nil, err
		}
	}
	buffer, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	if buffer.Len() > MaxBytes {
		return nil, errors.New("导出大于 10 MiB，请缩小筛选范围")
	}
	return buffer.Bytes(), nil
}

func splitValue(text string) []string {
	out := []string{}
	start, n := 0, 0
	for i, r := range text {
		width := utf16.RuneLen(r)
		if n+width > 30000 {
			out = append(out, text[start:i])
			start, n = i, 0
		}
		n += width
	}
	return append(out, text[start:])
}

// Guard the expanded workbook before Excelize resolves shared strings or sparse cells.
func inspect(data []byte) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) > 512 {
		return errors.New("文件不是有效的 .xlsx 工作簿")
	}
	var total uint64
	for _, entry := range z.File {
		if entry.UncompressedSize64 > maxExpanded-total {
			return errors.New("工作簿解压后超过 64 MiB")
		}
		total += entry.UncompressedSize64
		if !strings.HasPrefix(entry.Name, "xl/worksheets/") || !strings.HasSuffix(entry.Name, ".xml") {
			continue
		}
		reader, e := entry.Open()
		if e != nil {
			return errors.New("工作表无法读取")
		}
		e = inspectSheet(reader)
		reader.Close()
		if e != nil {
			return e
		}
	}
	return nil
}

func inspectSheet(r io.Reader) error {
	d := xml.NewDecoder(r)
	var cell string
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("工作表 XML 损坏")
		}
		start, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "c":
			for _, a := range start.Attr {
				if a.Name.Local == "r" {
					cell = a.Value
					col, row, e := excelize.CellNameToCoordinates(cell)
					if e != nil || row > maxRows+1 || col > 64 {
						return fmt.Errorf("工作表最多 %d 行数据、64 列", maxRows)
					}
					break
				}
			}
		case "f":
			return fmt.Errorf("单元格 %s 包含公式，请粘贴为文本或值", cell)
		}
	}
}

func Read(data []byte, view string, unit bool) (Sheet, error) {
	out := Sheet{}
	if len(data) == 0 || len(data) > MaxBytes {
		return out, errors.New("请选择不超过 10 MiB 的 .xlsx 工作簿")
	}
	if err := inspect(data); err != nil {
		return out, err
	}
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxExpanded, UnzipXMLSizeLimit: 8 << 20, RawCellValue: true})
	if err != nil {
		return out, errors.New("无法打开 .xlsx 工作簿，请检查格式或文件密码")
	}
	defer f.Close()
	expected := Title(view, unit)
	classifySheet := func(sheetName string, headers []string) (reference bool, matched bool, errMsg string) {
		head := map[string]bool{}
		for i, k := range headers {
			k = strings.TrimSpace(k)
			headers[i] = k
			if k != "" && head[k] {
				return false, false, fmt.Sprintf("重复表头 %s", k)
			}
			head[k] = true
		}
		hasArchPrefix := false
		for k := range head {
			if strings.HasPrefix(k, "infrastructure::") || strings.HasPrefix(k, "application::") {
				hasArchPrefix = true
				break
			}
		}
		switch {
		case view == "accounts":
			if sheetName != expected || len(headers) != 4 || !head["用户名"] || !head["显示名称"] || !head["邮箱"] || !head["启用"] {
				return false, false, "账号导入需要「账号导入」工作表及用户名、显示名称、邮箱、启用四列表头"
			}
			return false, true, ""
		case view == "certificates" && head["归属"] && head["证书名称"] && head["挂载路径"],
			view == "resources" && head["资源名称"] && head["资源类型"] && head["属性"],
			view == "bindings" && head["项目"] && head["应用"] && head["部署单元"] && head["命名空间"],
			head["配置键"] && head["配置值"] && view != "resources" && view != "bindings" && view != "certificates":
			if sheetName != expected {
				return false, false, fmt.Sprintf("此页需要「%s」工作表，当前为「%s」", expected, sheetName)
			}
			return false, true, ""
		case view == "bindings" && head["productName"] && head["duName"] && hasArchPrefix:
			return true, true, ""
		case head["配置项"] && head["配置项值"] && view == "request":
			return true, true, ""
		case head["配置类型"] && head["配置名"] && head["配置值"] && (view == "global" || view == "unit" || view == "sensitive"):
			// Reference export RenterConfigExcelVO: 配置类型, 产品, 部署单元, 配置名, 配置值, 描述
			return true, true, ""
		case head["键"] && head["值"] && head["业务流程类型"]:
			// Reference export CommonConfigExcelVO (6 cols), DuConfigExcelVO (8 cols), AppConfigExcelVO (9 cols, both sensitive & non-sensitive)
			if view != "global" && view != "unit" && view != "sensitive" {
				return false, false, fmt.Sprintf("导入表格的工作表与当前「%s」不匹配", expected)
			}
			if view == "sensitive" && !head["类型"] {
				return false, false, fmt.Sprintf("导入表格的工作表与当前「%s」不匹配", expected)
			}
			if view != "sensitive" && !head["类型"] && head["部署单元"] != unit {
				return false, false, "请在对应的全局或部署单元配置页导入此表"
			}
			return true, true, ""
		default:
			return false, false, fmt.Sprintf("表头与「%s」不符，请下载本页的 Excel 模板", expected)
		}
	}
	var dataSheets []string
	for _, sheet := range f.GetSheetList() {
		if sheet == Guide || sheet == Reference {
			continue
		}
		dataSheets = append(dataSheets, sheet)
	}
	if len(dataSheets) == 0 {
		return out, errors.New("工作簿没有配置数据表")
	}
	var selectedHeaders []string
	var firstErr string
	matchedCount := 0
	for _, sheet := range dataSheets {
		r, err := f.Rows(sheet)
		if err != nil {
			continue
		}
		if !r.Next() {
			r.Close()
			if firstErr == "" {
				firstErr = "工作表缺少表头"
			}
			continue
		}
		hdrs, err := r.Columns()
		r.Close()
		if err != nil {
			if firstErr == "" {
				firstErr = "无法读取表头"
			}
			continue
		}
		reference, ok, msg := classifySheet(sheet, hdrs)
		if ok {
			matchedCount++
			if matchedCount == 1 {
				out.Name = sheet
				out.Reference = reference
				selectedHeaders = hdrs
			}
		} else if firstErr == "" {
			firstErr = msg
		}
	}
	if matchedCount == 0 {
		if len(dataSheets) > 1 {
			return out, fmt.Errorf("多表工作簿中未找到匹配「%s」的数据表（%s）", expected, firstErr)
		}
		return out, errors.New(firstErr)
	}
	if matchedCount > 1 {
		return out, fmt.Errorf("工作簿包含多张匹配「%s」的数据表，请拆分后导入", expected)
	}
	headers := selectedHeaders
	out.Headers = headers
	rows, err := f.Rows(out.Name)
	if err != nil {
		return out, errors.New("无法读取工作表")
	}
	defer rows.Close()
	if !rows.Next() {
		return out, errors.New("工作表缺少表头")
	}
	limit := rowLimit(view)
	for n := 2; rows.Next(); n++ {
		if n > limit+1 {
			return out, fmt.Errorf("一次最多导入 %d 行", limit)
		}
		cells, err := rows.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			return out, fmt.Errorf("无法读取第 %d 行", n)
		}
		row := map[string]string{}
		has := false
		for i, v := range cells {
			if v == "" {
				continue
			}
			if i >= len(headers) || headers[i] == "" {
				return out, fmt.Errorf("第 %d 行包含无表头的单元格", n)
			}
			row[headers[i]] = v
			has = true
		}
		if has {
			out.Rows = append(out.Rows, Row{Number: n, Cells: row})
		}
	}
	if err = rows.Error(); err != nil {
		return out, errors.New("工作表读取不完整")
	}
	if len(out.Rows) == 0 {
		return out, errors.New("工作表只有表头，请填写数据后再导入")
	}
	return out, nil
}
