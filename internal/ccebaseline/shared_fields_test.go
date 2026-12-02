package ccebaseline

import "testing"

func TestSharedRuntimeOwnershipAcrossApplications(t *testing.T) {
	units := []Unit{{Key: "ns/Deployment/first/main", AppKey: "project/first"}, {Key: "ns/Deployment/second/main", AppKey: "project/second"}}
	observed := func(key, value string, n int, file string) Field {
		u := units[n]
		return Field{Key: key, Category: CategoryRuntime, Scope: ScopeUnit, Unit: u.Key, AppKey: u.AppKey, Value: &value, Source: u.Key + " <- ns/ConfigMap/props#" + file}
	}
	const shared, custom = "application-global.properties", "application-custom.properties"
	left, right := observed("feature.enabled", "true", 0, shared), observed("feature.enabled", "true", 1, shared)
	tests := []struct {
		name   string
		change func(*Field, *Field)
		shared bool
	}{
		{"same value across applications", func(a, b *Field) {}, true},
		{"different values", func(a, b *Field) { v := "false"; b.Value = &v }, false},
		{"missing source value", func(a, b *Field) { b.Value = nil; b.Pending = true }, false},
		{"secret", func(a, b *Field) { b.Secret = true; b.Value = nil }, false},
		{"different source channels", func(a, b *Field) { b.Source = units[1].Key + " <- ns/ConfigMap/vars#feature.enabled" }, false},
		{"application identity", func(a, b *Field) { a.Key = "IAM_ACCOUNT"; b.Key = a.Key }, false},
		{"application custom files", func(a, b *Field) {
			a.Source, b.Source = units[0].Key+" <- ns/ConfigMap/props#"+custom, units[1].Key+" <- ns/ConfigMap/props#"+custom
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, b := left, right
			tc.change(&a, &b)
			rows := SharedRuntimeFields([]Field{a, b}, units)
			if tc.shared {
				if len(rows) != 1 || rows[0].Scope != ScopeEnvironment || rows[0].Value == nil || *rows[0].Value != "true" || rows[0].Unit != "" {
					t.Fatalf("expected one shared observation, got %v", rows)
				}
			} else if len(rows) != 2 || rows[0].Scope != ScopeUnit || rows[1].Scope != ScopeUnit {
				t.Fatalf("expected two unit observations, got %v", rows)
			}
		})
	}
	units[1].AppKey = units[0].AppKey
	if got := SharedRuntimeFields([]Field{left, right}, units); len(got) != 2 {
		t.Fatal("two instances of only one application were made environment-wide")
	}
}
