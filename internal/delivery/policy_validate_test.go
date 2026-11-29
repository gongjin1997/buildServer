package delivery

import (
	"testing"

	"swr.local/swr-builder/internal/store"
)

// OLD-REL-08: a namespace policy is validated when stored, and the rollout timeout stays inside the release context.
func TestValidatePolicy(t *testing.T) {
	window := func(tz, start, end string, days ...any) store.Row {
		return store.Row{"deploy_windows": []any{store.Row{"tz": tz, "start": start, "end": end, "days": days}}}
	}
	valid := []store.Row{
		{}, {"rollout_timeout": 600, "min_approvals": 2}, {"rollout_timeout": 60}, {"rollout_timeout": 3300},
		window("Asia/Shanghai", "22:00", "06:00", 1, 2, 3), window("Asia/Shanghai", "00:00", "00:00", 6, 7),
		{"freeze": store.Row{"enabled": true, "until": "2026-12-01T00:00:00+08:00"}}, {"service_types": []any{"ClusterIP", "NodePort"}},
	}
	for i, p := range valid {
		if err := ValidatePolicy(p); err != nil {
			t.Fatalf("valid %d rejected: %v", i, err)
		}
	}
	invalid := []store.Row{
		{"rollout_timeout": 0}, {"rollout_timeout": -5}, {"rollout_timeout": 7200}, {"rollout_timeout": 600.5},
		{"min_approvals": 0}, {"min_approvals": 9}, {"require_approval": "yes"},
		window("Mars/Base", "08:00", "18:00", 1), window("", "08:00", "18:00", 1), window("Asia/Shanghai", "25:00", "18:00", 1),
		window("Asia/Shanghai", "08:00", "18:00"), window("Asia/Shanghai", "08:00", "18:00", 8),
		{"freeze": store.Row{"enabled": true, "until": "next monday"}}, {"service_types": []any{"Foo"}}, {"allowed_registry_orgs": []any{""}},
	}
	for i, p := range invalid {
		if err := ValidatePolicy(p); err == nil {
			t.Fatalf("invalid %d accepted: %v", i, p)
		}
	}
	for raw, want := range map[int]int64{0: 60, 30: 60, 600: 600, 7200: 3300} {
		if got := RolloutTimeout(store.Row{"rollout_timeout": raw}); got != want {
			t.Fatalf("rollout timeout %d → %d, want %d", raw, got, want)
		}
	}
	if RolloutTimeout(nil) != 600 {
		t.Fatal("default rollout timeout")
	}
}
