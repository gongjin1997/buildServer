package delivery

import (
	"fmt"
	"swr.local/swr-builder/internal/store"
	"time"
	_ "time/tzdata"
)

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
