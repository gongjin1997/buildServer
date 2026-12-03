package server

import (
	"testing"

	"swr.local/swr-builder/internal/store"
)

// New applications build in full by default, and migration 49 switches stored applications that still defaulted to
// incremental builds; other fields, and applications that already chose full builds, stay as they were.
func TestFullBuildByDefaultMigration(t *testing.T) {
	s := testServer(t)
	admin := loginTest(t, s)
	ctx := t.Context()
	status, created, _ := call(t, s, "POST", "/api/apps", store.Row{"name": "full-default", "repository": "full-default", "project_id": 1}, admin, true)
	if status != 200 || created["default_mode"] != "full" {
		t.Fatal("a new application builds in full by default", status, created)
	}
	insert := func(name, profile string, data store.Row) int64 {
		t.Helper()
		id, err := store.Insert(ctx, s.DB.SQL, "apps", store.Row{"name": name, "project_id": 1, "build_profile": profile, "data": store.JSON(data), "created_at": now(), "updated_at": now()})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	incremental := insert("old-incremental", "erp", store.Row{"repository": "old-incremental", "default_mode": "incremental", "max_layers": 100, "platform": "linux/arm64"})
	full := insert("old-full", "erp", store.Row{"repository": "old-full", "default_mode": "full", "platform": "linux/amd64"})
	legacy := insert("old-legacy", "legacy", store.Row{"repository": "old-legacy", "default_mode": "incremental", "incremental_template": "FROM {{ base_image }}", "base_image": "base:1"})
	unset := insert("old-unset", "legacy", store.Row{"repository": "old-unset", "incremental_template": "FROM {{ base_image }}"})
	removed := insert("old-removed", "erp", store.Row{"repository": "old-removed", "default_mode": "incremental"})
	if _, err := s.DB.Exec(ctx, "UPDATE apps SET deleted_at=CURRENT_TIMESTAMP WHERE id=$1", removed); err != nil {
		t.Fatal(err)
	}
	// Run migration 49 again over these rows, as on a database upgraded from schema 48.
	if _, err := s.DB.Exec(ctx, "DELETE FROM schema_migrations WHERE version=49"); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if row, err := s.DB.One(ctx, "SELECT name FROM schema_migrations WHERE version=49"); err != nil || row["name"] != "full-build-by-default" {
		t.Fatal("migration 49 must be recorded again", row, err)
	}
	data := func(id int64) store.Row {
		t.Helper()
		row, err := s.DB.One(ctx, "SELECT data FROM apps WHERE id=$1", id)
		if err != nil {
			t.Fatal(err)
		}
		return store.Object(row["data"])
	}
	want := map[int64]store.Row{
		incremental: {"repository": "old-incremental", "default_mode": "full", "max_layers": float64(100), "platform": "linux/arm64"},
		full:        {"repository": "old-full", "default_mode": "full", "platform": "linux/amd64"},
		legacy:      {"repository": "old-legacy", "default_mode": "full", "incremental_template": "FROM {{ base_image }}", "base_image": "base:1"},
		unset:       {"repository": "old-unset", "incremental_template": "FROM {{ base_image }}"},
		removed:     {"repository": "old-removed", "default_mode": "full"},
	}
	for id, expected := range want {
		if got := data(id); store.JSON(got) != store.JSON(expected) {
			t.Fatalf("app %d: got %s, want %s", id, store.JSON(got), store.JSON(expected))
		}
	}
	status, shown, _ := call(t, s, "GET", "/api/apps/"+store.String(incremental), nil, admin, false)
	if status != 200 || shown["default_mode"] != "full" {
		t.Fatal("the build page reads the migrated default", status, shown)
	}
	// An application can still choose incremental builds explicitly.
	status, chosen, _ := call(t, s, "PUT", "/api/apps/"+store.String(incremental), store.Row{"name": "old-incremental", "default_mode": "incremental"}, admin, true)
	if status != 200 || chosen["default_mode"] != "incremental" {
		t.Fatal(status, chosen)
	}
}
