package delivery

import (
	"fmt"
	"swr.local/swr-builder/internal/store"
	"time"
	_ "time/tzdata"
)

// Rollout timeouts stay inside the one-hour release context, leaving time for the preflight and the cleanup.
const (
	MinRolloutTimeout = 60
	MaxRolloutTimeout = 3300
)

// RolloutTimeout returns the policy's readiness timeout in seconds, clamped to the supported range.
func RolloutTimeout(policy store.Row) int64 {
	n := store.Int(Policy(policy)["rollout_timeout"])
	return min(max(n, MinRolloutTimeout), MaxRolloutTimeout)
}

// ValidatePolicy checks a namespace policy before it is stored, so one mistyped field cannot fail or stall every
// release in the namespace at execution time.
func ValidatePolicy(raw store.Row) error {
	p := Policy(raw)
	number := func(key string, lo, hi int64, label string) error {
		v, ok := p[key]
		if !ok || v == nil {
			return nil
		}
		n := store.Int(v)
		if fmt.Sprint(n) != fmt.Sprint(v) || n < lo || n > hi {
			return fmt.Errorf("%s须为 %d–%d 的整数", label, lo, hi)
		}
		return nil
	}
	if err := number("rollout_timeout", MinRolloutTimeout, MaxRolloutTimeout, "就绪超时（秒）"); err != nil {
		return err
	}
	if err := number("min_approvals", 1, 5, "最少审批人数"); err != nil {
		return err
	}
	if err := number("max_replicas", 1, 1000, "最大副本数"); err != nil {
		return err
	}
	for _, key := range []string{"require_approval", "require_admin_approval", "hpa_enabled", "require_readiness_probe"} {
		if v, ok := p[key]; ok && v != nil {
			if _, isBool := v.(bool); !isBool {
				return fmt.Errorf("策略字段 %s 须为是或否", key)
			}
		}
	}
	for _, v := range store.Array(p["allowed_registry_orgs"]) {
		if s, ok := v.(string); !ok || s == "" {
			return fmt.Errorf("允许的镜像组织须为非空文本")
		}
	}
	for _, v := range store.Array(p["service_types"]) {
		switch v {
		case "ClusterIP", "NodePort", "LoadBalancer":
		default:
			return fmt.Errorf("Service 类型仅支持 ClusterIP、NodePort 或 LoadBalancer")
		}
	}
	freeze := store.Object(p["freeze"])
	if until := store.String(freeze["until"]); until != "" {
		if _, err := time.Parse(time.RFC3339, until); err != nil {
			return fmt.Errorf("冻结截止时间须为 RFC3339 格式")
		}
	}
	for _, v := range store.Array(p["deploy_windows"]) {
		if err := validateWindow(store.Object(v), "发布窗口", ""); err != nil {
			return err
		}
	}
	if v, ok := p["approval_hours"]; ok && v != nil {
		switch v.(type) {
		case map[string]any, store.Row:
		default:
			return fmt.Errorf("工作时间格式无效")
		}
		if err := validateWindow(store.Object(v), "工作时间", ApprovalHoursZone); err != nil {
			return err
		}
	}
	return nil
}

// ApprovalHoursZone is the time zone of a namespace's 工作时间 (approval_hours) when the policy names none.
const ApprovalHoursZone = "Asia/Shanghai"

// weeklyWindow is a recurring window of a policy: the listed weekdays (1 = Monday … 7 = Sunday) between start and end
// in its time zone. start == end covers the whole of each listed day; start > end runs overnight into the next day.
type weeklyWindow struct {
	zone       *time.Location
	start, end int
	days       map[int]bool
}

// parseWindow reads a policy window {days, start, end, tz}; zone is the time zone used when tz is empty ("" makes tz
// required). Errors name the window by label. Weekdays outside 1–7 are skipped (validateWindow rejects them on save).
func parseWindow(w store.Row, label, zone string) (weeklyWindow, error) {
	tz := store.String(w["tz"])
	if tz == "" {
		tz = zone
	}
	location, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		return weeklyWindow{}, fmt.Errorf("%s时区无效", label)
	}
	start, err := time.Parse("15:04", store.String(w["start"]))
	if err != nil {
		return weeklyWindow{}, fmt.Errorf("%s开始时间须为 HH:MM", label)
	}
	end, err := time.Parse("15:04", store.String(w["end"]))
	if err != nil {
		return weeklyWindow{}, fmt.Errorf("%s结束时间须为 HH:MM", label)
	}
	out := weeklyWindow{zone: location, start: start.Hour()*60 + start.Minute(), end: end.Hour()*60 + end.Minute(), days: map[int]bool{}}
	for _, d := range store.Array(w["days"]) {
		if n := store.Int(d); n >= 1 && n <= 7 {
			out.days[int(n)] = true
		}
	}
	return out, nil
}

// validateWindow checks a policy window before it is stored: parseWindow, at least one day and weekdays 1–7.
func validateWindow(w store.Row, label, zone string) error {
	if _, err := parseWindow(w, label, zone); err != nil {
		return err
	}
	days := store.Array(w["days"])
	if len(days) == 0 {
		return fmt.Errorf("%s须至少选择一天", label)
	}
	for _, d := range days {
		if n := store.Int(d); n < 1 || n > 7 {
			return fmt.Errorf("%s星期须为 1–7", label)
		}
	}
	return nil
}

// contains reports whether at falls inside the window.
func (w weeklyWindow) contains(at time.Time) bool {
	local := at.In(w.zone)
	current := local.Hour()*60 + local.Minute()
	day := int(local.Weekday())
	if day == 0 {
		day = 7
	}
	previous := day - 1
	if previous == 0 {
		previous = 7
	}
	a, b := w.start, w.end
	return a == b && w.days[day] || a < b && w.days[day] && current >= a && current < b || a > b && (w.days[day] && current >= a || w.days[previous] && current < b)
}

func Policy(raw store.Row) store.Row {
	return Merge(store.Row{"require_approval": true, "require_admin_approval": false, "min_approvals": 1, "rollout_timeout": 600, "allowed_registry_orgs": []any{}, "freeze": store.Row{"enabled": false}, "deploy_windows": []any{}}, raw)
}
func PolicyBlock(policy store.Row, now time.Time) error {
	freeze := store.Object(policy["freeze"])
	if store.Bool(freeze["enabled"]) {
		until := store.String(freeze["until"])
		if until == "" {
			return fmt.Errorf("命名空间已冻结发布")
		}
		deadline, e := time.Parse(time.RFC3339, until)
		if e != nil || now.Before(deadline) {
			return fmt.Errorf("命名空间仍在发布冻结期")
		}
	}
	windows := store.Array(policy["deploy_windows"])
	if len(windows) == 0 {
		return nil
	}
	for _, v := range windows {
		w, e := parseWindow(store.Object(v), "发布窗口", "")
		if e != nil {
			return e
		}
		if w.contains(now) {
			return nil
		}
	}
	return fmt.Errorf("当前时间不在允许的发布窗口内")
}

// RequiredApprovals is the approval count a namespace policy asks for, whatever the time: production (and the old
// staging level) always needs at least one.
func RequiredApprovals(policy store.Row, tier string) int64 {
	if store.Bool(policy["require_approval"]) || store.Bool(policy["require_admin_approval"]) || alwaysApproved(tier) {
		n := store.Int(policy["min_approvals"])
		if n < 1 {
			n = 1
		}
		return n
	}
	return 0
}

// alwaysApproved lists the levels whose releases need approval at any time.
func alwaysApproved(tier string) bool { return tier == "prod" || tier == "staging" }

// ApprovalWaived reports a release requested at the given time outside the namespace's 工作时间 (approval_hours):
// it needs no approval at all, neither the count nor the 平台管理员确认. Production and the old staging level never
// waive approval, nor does a policy without (or with unreadable) 工作时间.
func ApprovalWaived(policy store.Row, tier string, at time.Time) bool {
	hours := ApprovalHours(policy, tier)
	if hours == nil {
		return false
	}
	w, err := parseWindow(hours, "工作时间", ApprovalHoursZone)
	return err == nil && !w.contains(at)
}

// ApprovalHours returns the namespace's 工作时间 where they apply — a non-production policy that asks for approval and
// names valid hours — and nil otherwise.
func ApprovalHours(policy store.Row, tier string) store.Row {
	hours, ok := policy["approval_hours"]
	if !ok || hours == nil || alwaysApproved(tier) || RequiredApprovals(policy, tier) == 0 {
		return nil
	}
	w := store.Object(hours)
	if validateWindow(w, "工作时间", ApprovalHoursZone) != nil {
		return nil
	}
	return w
}

// RequiredApprovalsAt is the approval count of a release requested at the given time: none outside the 工作时间.
func RequiredApprovalsAt(policy store.Row, tier string, at time.Time) int64 {
	if ApprovalWaived(policy, tier, at) {
		return 0
	}
	return RequiredApprovals(policy, tier)
}
