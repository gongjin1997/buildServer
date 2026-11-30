package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/migration"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func TestV2DatabaseMigrationPreservesAccountsAndKey(t *testing.T) {
	ctx := context.Background()
	dbSource := isolatedTestDB(t)
	if err := dbSource.Tx(ctx, func(tx *sql.Tx) error { return store.MigrateSchema(ctx, tx, 9) }); err != nil {
		t.Fatal(err)
	}
	uid, err := store.Insert(ctx, dbSource.SQL, "users", store.Row{"username": "admin", "password_hash": security.HashPassword("TestAdmin1234"), "role": "admin", "created_at": now(), "updated_at": now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dbSource.Exec(ctx, "INSERT INTO custom_roles(code,name,scope_type,permissions,updated_at) VALUES('delivery_reader','交付查看','project','[]',CURRENT_TIMESTAMP)"); err != nil {
		t.Fatal(err)
	}
	if _, err = dbSource.Exec(ctx, "INSERT INTO role_bindings(subject_type,subject_id,role,scope_type,scope_id,created_at) VALUES('user',$1,'delivery_reader','project',1,CURRENT_TIMESTAMP)", uid); err != nil {
		t.Fatal(err)
	}
	if _, e := store.Insert(ctx, dbSource.SQL, "environments", store.Row{"code": "TEST", "name": "迁移测试环境", "tier": "test", "created_at": now(), "updated_at": now()}); e != nil {
		t.Fatal(e)
	}
	row, e := dbSource.One(ctx, "SELECT current_database() AS name")
	if e != nil {
		t.Fatal(e)
	}
	dsn, e := url.Parse(os.Getenv("SWR_TEST_DATABASE_URL"))
	if e != nil {
		t.Fatal(e)
	}
	sourceName := store.String(row["name"])
	dsn.Path = "/" + sourceName
	var source, target config.Config
	source.Database.URL = dsn.String()
	source.Database.Driver = os.Getenv("SWR_TEST_DATABASE_DRIVER")
	source.DataDir = t.TempDir()
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if e = os.WriteFile(filepath.Join(source.DataDir, "secret.key"), []byte(key), 0600); e != nil {
		t.Fatal(e)
	}
	targetName := sourceName + "_copy"
	create := "CREATE DATABASE " + targetName
	if source.Database.Driver == "opengauss" {
		create += " ENCODING 'UTF8' LC_COLLATE 'C' LC_CTYPE 'C' TEMPLATE template0 DBCOMPATIBILITY 'PG'"
	}
	if _, e = dbSource.Exec(ctx, create); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { dbSource.Exec(ctx, "DROP DATABASE "+targetName) })
	dsn.Path = "/" + targetName
	target.Database.URL = dsn.String()
	target.Database.Driver = source.Database.Driver
	target.DataDir = filepath.Join(t.TempDir(), "imported")
	report, e := migration.ImportV2(ctx, source, target, true)
	if e != nil || !store.Bool(report["dry_run"]) {
		t.Fatal(report, e)
	}
	if _, e = os.Stat(target.DataDir); !os.IsNotExist(e) {
		t.Fatal("分析不能写入目标数据目录")
	}
	report, e = migration.ImportV2(ctx, source, target, false)
	if e != nil {
		t.Fatal(e)
	}
	db, e := store.Open(ctx, target.Database.URL, target.Database.Driver, 2)
	if e != nil {
		t.Fatal(e)
	}
	defer db.SQL.Close()
	grant, err := db.One(ctx, "SELECT r.code,b.role FROM role_bindings b JOIN custom_roles r ON r.id=b.custom_role_id WHERE b.subject_id=$1", uid)
	if err != nil || grant["code"] != "delivery_reader" || grant["role"] != "delivery_reader" {
		t.Fatalf("原角色授权未迁移到稳定标识: %v", err)
	}
	user, e := db.One(ctx, "SELECT password_hash FROM users WHERE username='admin'")
	if e != nil || !security.VerifyPassword("TestAdmin1234", store.String(user["password_hash"])) {
		t.Fatal("旧账号无法验证", e)
	}
	env, e := db.One(ctx, "SELECT config_policy FROM environments WHERE code='TEST'")
	if e != nil || env["config_policy"] != "review-required" {
		t.Fatal(env, e)
	}
	copied, e := os.ReadFile(filepath.Join(target.DataDir, "secret.key"))
	if e != nil || string(copied) != key {
		t.Fatal("主密钥没有原样保留")
	}
	versions, e := dbSource.One(ctx, "SELECT MAX(version) AS version FROM schema_migrations")
	if e != nil || store.Int(versions["version"]) != 9 {
		t.Fatal("迁移修改了源库")
	}
	if !store.Bool(report["review_required"]) {
		t.Fatal(report)
	}
}

// A plan runs a group's DDL and dependent DML together and leaves nothing behind; applied files report skipped.
func TestApplySQLPlanSpansFilesAndSchemaStatus(t *testing.T) {
	ctx := context.Background()
	db := isolatedTestDB(t)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"ddl/001_probe.sql": "CREATE TABLE plan_probe (id INTEGER PRIMARY KEY)",
		"dml/001_probe.sql": "INSERT INTO plan_probe(id) VALUES (1)",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	statuses := func(rows []store.Row) string {
		out := []string{}
		for _, row := range rows {
			out = append(out, store.String(row["status"]))
		}
		return strings.Join(out, ",")
	}
	plan, err := migration.ApplySQL(ctx, db, dir, "offline/plan-probe", true)
	if err != nil || statuses(plan) != "checked,checked" {
		t.Fatalf("plan: %v %v", plan, err)
	}
	if _, err := db.One(ctx, "SELECT COUNT(*) AS n FROM plan_probe"); err == nil {
		t.Fatal("a plan must not leave the table behind")
	}
	if applied, err := migration.ApplySQL(ctx, db, dir, "offline/plan-probe", false); err != nil || statuses(applied) != "applied,applied" {
		t.Fatalf("apply: %v %v", applied, err)
	}
	if again, err := migration.ApplySQL(ctx, db, dir, "offline/plan-probe", true); err != nil || statuses(again) != "skipped,skipped" {
		t.Fatalf("re-plan: %v %v", again, err)
	}
	state, err := store.SchemaStatus(ctx, db.SQL)
	if err != nil || state.DBVersion != store.SchemaVersion || len(state.Pending) != 0 || len(state.Mismatched) != 0 {
		t.Fatalf("schema status: %+v %v", state, err)
	}
}
