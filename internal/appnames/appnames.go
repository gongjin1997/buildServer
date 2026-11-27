// Package appnames 解析“应用名 [（别名）] 中文名称”对照文本。应用编辑、批量导入与 CCE/XAC 铺底共用同一解析规则。
package appnames

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxDisplayRunes 是中文名称的最大字符数。
const MaxDisplayRunes = 64

// 每行一个映射：应用名 [（别名）] 中文名称；名称与中文名称之间可用空白、=、: 或逗号分隔，括号别名后可不加分隔符。
// 别名只接受仓库名字符，避免把“应用 (测试)服务”这类中文括注误当作别名。
var line = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._/-]*)(?:\s*[(（]([A-Za-z0-9._/,， -]*)[)）]\s*(?:[=:：,，]\s*)?|\s*[=:：,，]\s*|\s+)(\S.*)$`)

// Entry 是对照文本中的一行。Err 非空时该行无效。
type Entry struct {
	Line        int
	Name        string
	Aliases     []string
	DisplayName string
	Err         string
}

// Parse 逐行解析对照文本，跳过空行与 # 注释。
func Parse(text string) []Entry {
	entries := []Entry{}
	for i, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "　", " "))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		entry := Entry{Line: i + 1}
		match := line.FindStringSubmatch(trimmed)
		if match == nil {
			entry.Err = "无法识别，格式应为「应用名 中文名称」"
			entries = append(entries, entry)
			continue
		}
		entry.Name = match[1]
		for _, alias := range strings.FieldsFunc(match[2], func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '/' }) {
			if alias = strings.TrimSpace(alias); alias != "" {
				entry.Aliases = append(entry.Aliases, alias)
			}
		}
		name, err := Normalize(match[3])
		switch {
		case err != nil:
			entry.Err = err.Error()
		case name == "":
			entry.Err = "中文名称为空"
		}
		entry.DisplayName = name
		entries = append(entries, entry)
	}
	return entries
}

// Normalize 去除首尾空白，并校验长度与控制字符。
func Normalize(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if utf8.RuneCountInString(name) > MaxDisplayRunes {
		return "", fmt.Errorf("中文名称不能超过 %d 个字符", MaxDisplayRunes)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("中文名称不能包含换行或控制字符")
		}
	}
	return name, nil
}
