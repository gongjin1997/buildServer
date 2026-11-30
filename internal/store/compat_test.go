package store

import "testing"

func TestParseOptionalColumn(t *testing.T) {
	cases := []struct {
		in, out, table, column string
		add, ok, fails         bool
	}{
		{in: "ALTER TABLE jobs ADD COLUMN IF NOT EXISTS lease_v2 TEXT", out: "ALTER TABLE jobs ADD COLUMN lease_v2 TEXT", table: "jobs", column: "lease_v2", add: true, ok: true},
		{in: "ALTER TABLE jobs DROP COLUMN IF EXISTS old_col", out: "ALTER TABLE jobs DROP COLUMN old_col", table: "jobs", column: "old_col", ok: true},
		{in: "ALTER TABLE jobs ADD COLUMN IF NOT EXISTS a TEXT, ADD COLUMN IF NOT EXISTS b TEXT", fails: true},
		{in: "ALTER TABLE jobs ADD COLUMN a TEXT, ADD COLUMN IF NOT EXISTS b TEXT", fails: true},
		{in: "ALTER TABLE jobs ADD COLUMN a TEXT"},
		{in: "CREATE TABLE IF NOT EXISTS t (id INT)"},
	}
	for _, c := range cases {
		change, ok, err := parseOptionalColumn(c.in)
		if (err != nil) != c.fails || ok != c.ok {
			t.Fatalf("%q: ok=%v err=%v", c.in, ok, err)
		}
		if ok && (change.statement != c.out || change.table != c.table || change.column != c.column || change.add != c.add) {
			t.Fatalf("%q: %+v", c.in, change)
		}
	}
}

func TestPublishedMigrationsAdaptCleanly(t *testing.T) {
	ms, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		for _, statement := range m.SQL {
			if _, _, err := parseOptionalColumn(statement); err != nil {
				t.Fatalf("migration %d: %v", m.Version, err)
			}
		}
	}
}
