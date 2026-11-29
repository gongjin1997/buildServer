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
		w := store.Object(v)
		if _, err := time.LoadLocation(store.String(w["tz"])); err != nil || store.String(w["tz"]) == "" {
			return fmt.Errorf("发布窗口时区无效")
		}
		if _, err := time.Parse("15:04", store.String(w["start"])); err != nil {
			return fmt.Errorf("发布窗口开始时间须为 HH:MM")
		}
		if _, err := time.Parse("15:04", store.String(w["end"])); err != nil {
			return fmt.Errorf("发布窗口结束时间须为 HH:MM")
		}
		days := store.Array(w["days"])
		if len(days) == 0 {
			return fmt.Errorf("发布窗口须至少选择一天")
		}
		for _, d := range days {
			if n := store.Int(d); n < 1 || n > 7 {
				return fmt.Errorf("发布窗口星期须为 1–7")
			}
		}
	}
	return nil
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
		w := store.Object(v)
		zone, e := time.LoadLocation(store.String(w["tz"]))
		if e != nil {
			return fmt.Errorf("发布窗口时区无效")
		}
		start, e := time.Parse("15:04", store.String(w["start"]))
		if e != nil {
			return fmt.Errorf("发布窗口开始时间无效")
		}
		end, e := time.Parse("15:04", store.String(w["end"]))
		if e != nil {
			return fmt.Errorf("发布窗口结束时间无效")
		}
		local := now.In(zone)
		current := local.Hour()*60 + local.Minute()
		a, b := start.Hour()*60+start.Minute(), end.Hour()*60+end.Minute()
		day := int(local.Weekday())
		if day == 0 {
			day = 7
		}
		previous := day - 1
		if previous == 0 {
			previous = 7
		}
		days := map[int]bool{}
		for _, x := range store.Array(w["days"]) {
			days[int(store.Int(x))] = true
		}
		// start == end means the whole of each listed day.
		if a == b && days[day] || a < b && days[day] && current >= a && current < b || a > b && (days[day] && current >= a || days[previous] && current < b) {
			return nil
		}
	}
	return fmt.Errorf("当前时间不在允许的发布窗口内")
}
func RequiredApprovals(policy store.Row, tier string) int64 {
	if store.Bool(policy["require_approval"]) || store.Bool(policy["require_admin_approval"]) || tier == "staging" || tier == "prod" {
		n := store.Int(policy["min_approvals"])
		if n < 1 {
			n = 1
		}
		return n
	}
	return 0
}
