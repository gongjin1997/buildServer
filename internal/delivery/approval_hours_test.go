package delivery

import (
	"strings"
	"testing"
	"time"

	"swr.local/swr-builder/internal/store"
)

// shanghai builds a time in Asia/Shanghai, the default zone of 工作时间.
func shanghai(t *testing.T, day, clock string) time.Time {
	t.Helper()
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", day+" "+clock, zone)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func workdayHours(extra store.Row) store.Row {
	p := store.Row{"require_approval": true, "min_approvals": 2, "approval_hours": store.Row{"days": []any{1, 2, 3, 4, 5}, "start": "08:30", "end": "17:30"}}
	for k, v := range extra {
		p[k] = v
	}
	return Policy(p)
}

// 2026-12-07 is a Monday, 2026-12-05 a Saturday and 2026-12-06 a Sunday.
func TestApprovalHoursWaiveApprovalOutsideWorkdayHours(t *testing.T) {
	p := workdayHours(nil)
	for _, c := range []struct {
		day, clock string
		waived     bool
	}{
		{"2026-12-07", "10:00", false},
		{"2026-12-07", "08:30", false},
		{"2026-12-07", "17:29", false},
		{"2026-12-07", "08:29", true},
		{"2026-12-07", "17:30", true},
		{"2026-12-07", "23:00", true},
		{"2026-12-05", "10:00", true},
		{"2026-12-06", "23:59", true},
	} {
		at := shanghai(t, c.day, c.clock)
		if got := ApprovalWaived(p, "test", at); got != c.waived {
			t.Fatalf("%s %s: waived=%v, want %v", c.day, c.clock, got, c.waived)
		}
		want := int64(2)
		if c.waived {
			want = 0
		}
		if got := RequiredApprovalsAt(p, "test", at); got != want {
			t.Fatalf("%s %s: required=%d, want %d", c.day, c.clock, got, want)
		}
		if RequiredApprovals(p, "test") != 2 {
			t.Fatal("配置的审批人数不随时间变化")
		}
	}
}

func TestApprovalHoursNeverWaiveProduction(t *testing.T) {
	p := workdayHours(nil)
	saturday := shanghai(t, "2026-12-05", "10:00")
	for _, tier := range []string{"prod", "staging"} {
		if ApprovalWaived(p, tier, saturday) || RequiredApprovalsAt(p, tier, saturday) != 2 || ApprovalHours(p, tier) != nil {
			t.Fatalf("%s 必须全时段审批", tier)
		}
	}
	// Production still needs approval even when its policy turns approval off.
	off := Policy(store.Row{"require_approval": false, "approval_hours": store.Row{"days": []any{1}, "start": "08:30", "end": "17:30"}})
	if RequiredApprovalsAt(off, "prod", saturday) != 1 {
		t.Fatal("生产发布必须审批")
	}
}

func TestApprovalHoursWaiveAdminConfirmationAndNeedApprovalToApply(t *testing.T) {
	saturday := shanghai(t, "2026-12-05", "10:00")
	admin := workdayHours(store.Row{"require_approval": false, "require_admin_approval": true})
	if !ApprovalWaived(admin, "test", saturday) || RequiredApprovalsAt(admin, "test", saturday) != 0 {
		t.Fatal("工作时间外连平台管理员确认也免除")
	}
	if RequiredApprovalsAt(admin, "test", shanghai(t, "2026-12-07", "09:00")) != 2 {
		t.Fatal("工作时间内仍需审批")
	}
	none := workdayHours(store.Row{"require_approval": false})
	if ApprovalWaived(none, "test", saturday) || ApprovalHours(none, "test") != nil || RequiredApprovalsAt(none, "test", shanghai(t, "2026-12-07", "09:00")) != 0 {
		t.Fatal("无需审批时工作时间不起作用")
	}
	if ApprovalWaived(Policy(store.Row{"require_approval": true}), "test", saturday) {
		t.Fatal("未设工作时间时始终审批")
	}
}

func TestApprovalHoursZoneOvernightAndWholeDay(t *testing.T) {
	monday := func(clock string) time.Time { return shanghai(t, "2026-12-07", clock) }
	utc := workdayHours(store.Row{"approval_hours": store.Row{"days": []any{1}, "start": "08:30", "end": "17:30", "tz": "UTC"}})
	if ApprovalWaived(utc, "test", monday("17:00")) { // 09:00 UTC
		t.Fatal("按工作时间所在时区判断")
	}
	if !ApprovalWaived(utc, "test", monday("09:00")) { // 01:00 UTC
		t.Fatal("时区换算后在工作时间外")
	}
	night := workdayHours(store.Row{"approval_hours": store.Row{"days": []any{1, 2, 3, 4, 5}, "start": "17:30", "end": "08:30"}})
	if ApprovalWaived(night, "test", monday("18:00")) || ApprovalWaived(night, "test", shanghai(t, "2026-12-08", "07:00")) {
		t.Fatal("跨夜时段内需要审批")
	}
	if !ApprovalWaived(night, "test", monday("07:00")) || !ApprovalWaived(night, "test", monday("12:00")) {
		t.Fatal("跨夜时段从所选当天开始")
	}
	whole := workdayHours(store.Row{"approval_hours": store.Row{"days": []any{1, 2, 3, 4, 5}, "start": "00:00", "end": "00:00"}})
	if ApprovalWaived(whole, "test", monday("23:59")) || !ApprovalWaived(whole, "test", shanghai(t, "2026-12-06", "12:00")) {
		t.Fatal("开始等于结束表示所选日期全天")
	}
	broken := workdayHours(store.Row{"approval_hours": store.Row{"days": []any{}, "start": "08:30", "end": "17:30"}})
	if ApprovalWaived(broken, "test", shanghai(t, "2026-12-05", "10:00")) || RequiredApprovalsAt(broken, "test", shanghai(t, "2026-12-05", "10:00")) != 2 {
		t.Fatal("无法识别的工作时间不能免除审批")
	}
}

func TestValidatePolicyChecksApprovalHours(t *testing.T) {
	for _, c := range []struct {
		hours any
		err   string
	}{
		{nil, ""},
		{store.Row{"days": []any{1, 2, 3, 4, 5}, "start": "08:30", "end": "17:30", "tz": "Asia/Shanghai"}, ""},
		{map[string]any{"days": []any{6, 7}, "start": "00:00", "end": "00:00"}, ""},
		{"weekdays", "工作时间格式无效"},
		{store.Row{"days": []any{}, "start": "08:30", "end": "17:30"}, "工作时间须至少选择一天"},
		{store.Row{"days": []any{0}, "start": "08:30", "end": "17:30"}, "工作时间星期须为 1–7"},
		{store.Row{"days": []any{1}, "start": "8點", "end": "17:30"}, "工作时间开始时间须为 HH:MM"},
		{store.Row{"days": []any{1}, "start": "08:30", "end": "25:00"}, "工作时间结束时间须为 HH:MM"},
		{store.Row{"days": []any{1}, "start": "08:30", "end": "17:30", "tz": "Mars/Base"}, "工作时间时区无效"},
	} {
		err := ValidatePolicy(store.Row{"approval_hours": c.hours})
		if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Fatalf("%v: %v, want %q", c.hours, err, c.err)
		}
	}
	if err := ValidatePolicy(store.Row{"deploy_windows": []any{store.Row{"days": []any{1}, "start": "08:30", "end": "17:30"}}}); err == nil || !strings.Contains(err.Error(), "发布窗口时区无效") {
		t.Fatal("发布窗口仍须写明时区", err)
	}
}

// Stored release windows keep their runtime reading: a window without valid weekdays matches nothing instead of
// blocking the other windows.
func TestPolicyBlockSkipsWindowsWithoutWeekdays(t *testing.T) {
	p := Policy(store.Row{"deploy_windows": []any{
		store.Row{"tz": "UTC", "start": "00:00", "end": "00:00", "days": []any{}},
		store.Row{"tz": "UTC", "start": "00:00", "end": "00:00", "days": []any{1, 9}},
	}})
	if err := PolicyBlock(p, time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal("周一在窗口内", err)
	}
	if PolicyBlock(p, time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)) == nil {
		t.Fatal("周二不在窗口内")
	}
}
