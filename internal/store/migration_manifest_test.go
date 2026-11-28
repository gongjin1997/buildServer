package store

import "testing"

func TestMigrationManifestIsContinuous(t *testing.T) {
	if _, err := Migrations(); err != nil {
		t.Fatal(err)
	}
	valid := func() []Migration {
		ms := make([]Migration, SchemaVersion)
		for i := range ms {
			ms[i] = Migration{Version: i + 1, Name: "m" + string(rune('a'+i%26)) + string(rune('a'+i/26)), SQL: []string{"SELECT 1"}}
		}
		return ms
	}
	for name, mutate := range map[string]func([]Migration) []Migration{
		"gap":       func(ms []Migration) []Migration { ms[3].Version = 5; return ms },
		"duplicate": func(ms []Migration) []Migration { ms[2].Name = ms[1].Name; return ms },
		"empty":     func(ms []Migration) []Migration { ms[0].SQL = nil; return ms },
		"stale":     func(ms []Migration) []Migration { return ms[:len(ms)-1] },
	} {
		if err := validateMigrations(mutate(valid())); err == nil {
			t.Fatalf("%s manifest must be rejected", name)
		}
	}
	if err := validateMigrations(valid()); err != nil {
		t.Fatal(err)
	}
}
