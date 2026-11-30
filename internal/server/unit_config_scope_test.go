package server

import (
	"swr.local/swr-builder/internal/ccebaseline"
	"testing"

	"swr.local/swr-builder/internal/store"
)

func TestUnitConfigListOwnership(t *testing.T) {
	fields := []struct {
		name                 string
		owner, override, app int64
		unit, global         bool
	}{
		{"shared", 0, 0, 0, false, true},
		{"shared with selected unit override", 0, 18, 0, true, true},
		{"private to selected unit", 11, 0, 0, true, false},
		{"private to sibling", 12, 0, 0, false, false},
		{"application default", 0, 0, 8, false, false},
		{"selected unit overrides application default", 0, 18, 8, true, false},
	}
	for _, tc := range fields {
		t.Run(tc.name, func(t *testing.T) {
			row := store.Row{"definition": store.JSON(store.Row{"owner_unit": tc.owner}), "app_id": tc.app}
			if tc.override != 0 {
				row["override_id"] = tc.override
			}
			if got := configRowInView(row, "unit", 11); got != tc.unit {
				t.Errorf("unit view: got %v, want %v", got, tc.unit)
			}
			if got := configRowInView(row, "global", 0); got != tc.global {
				t.Errorf("global view: got %v, want %v", got, tc.global)
			}
			if configRowInView(row, "unit", 0) {
				t.Error("unit view requires a unit")
			}
		})
	}
}

func TestSnapshotConfigurationMatchesTheWorkload(t *testing.T) {
	a := ccebaseline.Unit{Key: "ns/Deployment/a/main", AppKey: "product/app"}
	b := ccebaseline.Unit{Key: "ns/Deployment/b/main", AppKey: "product/app"}
	first, second := "11", "22"
	source := func(u ccebaseline.Unit, file string) string { return u.Key + " <- ns/ConfigMap/input#" + file }
	mk := func(k, scope string, u ccebaseline.Unit, v *string, file string) ccebaseline.Field {
		return ccebaseline.Field{Category: "runtime", Scope: scope, Key: k, Unit: u.Key, AppKey: u.AppKey, Value: v, Source: source(u, file)}
	}
	privateA := mk("port", "unit", a, &first, "application-custom.properties")
	privateB := mk("port", "unit", b, &second, "application-custom.properties")
	old := mk("color", "application", a, &first, "application-custom.properties")
	common := mk("region", "environment", a, &first, "application-global.properties")
	secret := mk("sensitive", "unit", a, &first, "application-custom.properties")
	secret.Secret = true
	fields := []ccebaseline.Field{privateA, privateB, old, common, secret}
	rows := observedUnitRows(fields, a, false)
	if len(rows) != 2 || rows[0]["key"] != "color" || rows[1]["value"] != "11" {
		t.Fatalf("first unit received %v", rows)
	}
	rows = observedUnitRows(fields, b, false)
	if len(rows) != 1 || rows[0]["value"] != "22" {
		t.Fatalf("sibling unit received %v", rows)
	}
	masked := observedUnitRows(fields, a, true)
	if len(masked) != 1 || masked[0]["value"] != nil || store.Bool(masked[0]["has_value"]) {
		t.Fatal("snapshot secret exposed")
	}
	own := store.Row{"key": "port", "value": "edited"}
	if rows = appendConfigSources([]store.Row{own}, rows); len(rows) != 1 || rows[0]["value"] != "edited" {
		t.Fatal("explicit value must replace the observation")
	}
}
