package appnames

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseAliasesAndSeparators(t *testing.T) {
	text := "# 注释\nsip (sip-itax)  财务模块集成服务\r\nsip-btp 商旅系统集成服务\nhr=人资高码服务\nfin：财经高码服务\nchc，中核高码应用\norders（orders-api, orders-web）订单服务\npay (测试)支付服务\norphan-key\nlong " + strings.Repeat("名", MaxDisplayRunes+1) + "\n"
	got := Parse(text)
	want := []Entry{
		{Line: 2, Name: "sip", Aliases: []string{"sip-itax"}, DisplayName: "财务模块集成服务"},
		{Line: 3, Name: "sip-btp", DisplayName: "商旅系统集成服务"},
		{Line: 4, Name: "hr", DisplayName: "人资高码服务"},
		{Line: 5, Name: "fin", DisplayName: "财经高码服务"},
		{Line: 6, Name: "chc", DisplayName: "中核高码应用"},
		{Line: 7, Name: "orders", Aliases: []string{"orders-api", "orders-web"}, DisplayName: "订单服务"},
		{Line: 8, Name: "pay", DisplayName: "(测试)支付服务"},
		{Line: 9, Err: "无法识别，格式应为「应用名 中文名称」"},
		{Line: 10, Name: "long", Err: "中文名称不能超过 64 个字符"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}

func TestNormalizeRejectsControlCharacters(t *testing.T) {
	if _, err := Normalize("订单\t服务"); err == nil {
		t.Fatal("control characters must be rejected")
	}
	if name, err := Normalize("  订单服务 "); err != nil || name != "订单服务" {
		t.Fatal(name, err)
	}
}
