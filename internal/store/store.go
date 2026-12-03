// Package store 使用 PostgreSQL/openGauss 公共 SQL 子集和短事务。
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	_ "gitcode.com/opengauss/openGauss-connector-go-pq"
	_ "github.com/jackc/pgx/v5/stdlib"
	"sort"
	"strconv"
	"strings"
	"time"
)

const SchemaVersion = 46

type Row map[string]any
type DB struct{ SQL *sql.DB }
type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

//go:embed migrations.json
var migrationData []byte

//go:embed seeds/033_render_keys.sql
var renderKeySeedSQL string

//go:embed seeds/034_infrastructure_keys.sql
var infrastructureKeySeedSQL string

//go:embed seeds/035_global_keys.sql
var globalKeySeedSQL string

//go:embed seeds/038_xac_presets.sql
var xacPresetSeedSQL string

//go:embed seeds/040_artifact_keys.sql
var artifactKeySeedSQL string

//go:embed seeds/042_retired_keys.sql
var retiredKeySeedSQL string

type Migration struct {
	Version int      `json:"version"`
	Name    string   `json:"name"`
	SQL     []string `json:"sql"`
}

func Open(ctx context.Context, url, driver string, pool int) (*DB, error) {
	if driver == "postgres" || driver == "psycopg" || driver == "" {
		driver = "pgx"
	}
	if driver == "gaussdb" {
		driver = "opengauss"
	}
	db, e := sql.Open(driver, url)
	if e != nil {
		return nil, e
	}
	if pool < 1 {
		pool = 25
	}
	db.SetMaxOpenConns(pool)
	db.SetMaxIdleConns(max(2, pool/2))
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if e = db.PingContext(c); e != nil {
		db.Close()
		return nil, fmt.Errorf("数据库连接失败，请检查配置与驱动: %w", e)
	}
	return &DB{db}, nil
}
func Query(ctx context.Context, q Queryer, statement string, args ...any) ([]Row, error) {
	rows, e := q.QueryContext(ctx, statement, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	out := []Row{}
	for rows.Next() {
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if e = rows.Scan(ptrs...); e != nil {
			return nil, e
		}
		r := Row{}
		for i, k := range cols {
			switch v := values[i].(type) {
			case []byte:
				r[k] = string(v)
			case time.Time:
				r[k] = v.UTC().Format(time.RFC3339)
			default:
				r[k] = v
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func One(ctx context.Context, q Queryer, statement string, args ...any) (Row, error) {
	rows, e := Query(ctx, q, statement, args...)
	if e != nil {
		return nil, e
	}
	if len(rows) == 0 {
		return nil, sql.ErrNoRows
	}
	return rows[0], nil
}

type readTransactionKey struct{}

func ReadTransaction(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, readTransactionKey{}, tx)
}
func (d *DB) Reader(ctx context.Context) Queryer {
	if tx, ok := ctx.Value(readTransactionKey{}).(*sql.Tx); ok {
		return tx
	}
	return d.SQL
}
func (d *DB) Query(ctx context.Context, s string, args ...any) ([]Row, error) {
	return Query(ctx, d.Reader(ctx), s, args...)
}
func (d *DB) One(ctx context.Context, s string, args ...any) (Row, error) {
	return One(ctx, d.Reader(ctx), s, args...)
}
func (d *DB) Exec(ctx context.Context, s string, args ...any) (sql.Result, error) {
	return d.SQL.ExecContext(ctx, s, args...)
}
func (d *DB) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, e := d.SQL.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit()
}
func Int(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case json.Number:
		n, _ := x.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}
func String(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func Bool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case int:
		return x != 0
	case string:
		return x == "true" || x == "1"
	}
	return false
}
func JSON(v any) string { b, _ := json.Marshal(v); return string(b) }
func Object(v any) Row {
	if r, ok := v.(map[string]any); ok {
		return r
	}
	if r, ok := v.(Row); ok {
		return r
	}
	var r Row
	if json.Unmarshal([]byte(String(v)), &r) != nil || r == nil {
		return Row{}
	}
	return r
}
func Array(v any) []any {
	switch a := v.(type) {
	case []any:
		return a
	case []string:
		out := make([]any, len(a))
		for i := range a {
			out[i] = a[i]
		}
		return out
	case []Row:
		out := make([]any, len(a))
		for i := range a {
			out[i] = a[i]
		}
		return out
	}
	var a []any
	if json.Unmarshal([]byte(String(v)), &a) != nil || a == nil {
		return []any{}
	}
	return a
}
func Strings(v any) []string {
	a := Array(v)
	out := []string{}
	for _, x := range a {
		out = append(out, String(x))
	}
	return out
}
func Digest(v any) string { sum := sha256.Sum256([]byte(JSON(v))); return hex.EncodeToString(sum[:]) }
func Clone(r Row) Row {
	if r == nil {
		return nil
	}
	out := make(Row, len(r))
	for k, v := range r {
		out[k] = cloneValue(v)
	}
	return out
}
func cloneValue(v any) any {
	switch x := v.(type) {
	case nil, bool, string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number, time.Time:
		return x
	case Row:
		return Clone(x)
	case map[string]any:
		if x == nil {
			return nil
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneValue(val)
		}
		return out
	case []any:
		if x == nil {
			return nil
		}
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = cloneValue(val)
		}
		return out
	case []string:
		if x == nil {
			return nil
		}
		out := make([]string, len(x))
		copy(out, x)
		return out
	case []Row:
		if x == nil {
			return nil
		}
		out := make([]Row, len(x))
		for i, val := range x {
			out[i] = Clone(val)
		}
		return out
	default:
		var out any
		if json.Unmarshal([]byte(JSON(v)), &out) == nil {
			return out
		}
		return v
	}
}
func ID(ctx context.Context, q Queryer, s string, args ...any) (int64, error) {
	r, e := One(ctx, q, s, args...)
	if e != nil {
		return 0, e
	}
	return Int(r["id"]), nil
}

// ContentChecksum 覆盖迁移名称与全部 SQL。旧的 checksum 列只对名称做哈希（v2 导入要逐行比对第 1–9 版，算法不能改），
// 已发布迁移的语句被改动时无法发现，新装与已升级的实例会悄悄分叉（OPS-01）。
func ContentChecksum(m Migration) string {
	h := sha256.New()
	h.Write([]byte(m.Name))
	for _, statement := range m.SQL {
		h.Write([]byte{0})
		h.Write([]byte(statement))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Migrations 返回内置迁移定义。
func Migrations() ([]Migration, error) {
	var migrations []Migration
	if err := json.Unmarshal(migrationData, &migrations); err != nil {
		return nil, err
	}
	for i, migration := range migrations {
		for j, statement := range migration.SQL {
			switch statement {
			case "@038_xac_presets.sql":
				migrations[i].SQL[j] = xacPresetSeedSQL
			case "@040_artifact_keys.sql":
				migrations[i].SQL[j] = artifactKeySeedSQL
			case "@042_retired_keys.sql":
				migrations[i].SQL[j] = retiredKeySeedSQL
			case "@035_global_keys.sql":
				migrations[i].SQL[j] = globalKeySeedSQL
			case "@034_infrastructure_keys.sql":
				migrations[i].SQL[j] = infrastructureKeySeedSQL
			case "@033_render_keys.sql":
				migrations[i].SQL[j] = renderKeySeedSQL
			}
		}
	}
	return migrations, validateMigrations(migrations)
}

// validateMigrations rejects a manifest that MigrateSchema would apply partially: a gap, a reordered
// entry or a SchemaVersion that was not bumped would otherwise be skipped silently.
func validateMigrations(ms []Migration) error {
	names := map[string]bool{}
	for i, m := range ms {
		if m.Version != i+1 {
			return fmt.Errorf("迁移清单版本不连续：第 %d 项为 %d", i+1, m.Version)
		}
		if m.Name == "" || names[m.Name] || len(m.SQL) == 0 {
			return fmt.Errorf("迁移 %d 名称重复或内容为空", m.Version)
		}
		names[m.Name] = true
	}
	if len(ms) == 0 || ms[len(ms)-1].Version != SchemaVersion {
		return fmt.Errorf("迁移清单末版本与 SchemaVersion=%d 不一致", SchemaVersion)
	}
	return nil
}

func (d *DB) Migrate(ctx context.Context) error {
	return d.Tx(ctx, func(tx *sql.Tx) error { return MigrateSchema(ctx, tx, SchemaVersion) })
}

// MigrateSchema also lets the v2 importer load its original schema, data and subsequent
// upgrades in one target transaction. A failed conversion leaves the target empty.
func MigrateSchema(ctx context.Context, tx *sql.Tx, target int) error {
	if target != 9 && target != SchemaVersion {
		return fmt.Errorf("不支持的迁移目标 %d", target)
	}
	_, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY,name TEXT NOT NULL,checksum TEXT NOT NULL,applied_at TIMESTAMPTZ NOT NULL)")
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "LOCK TABLE schema_migrations IN EXCLUSIVE MODE"); err != nil {
		return err
	}
	query, skip, err := compatibleDDL(ctx, tx, "ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS content_checksum TEXT")
	if err != nil {
		return err
	}
	if !skip {
		if _, err = tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	existing, err := Query(ctx, tx, "SELECT version,name,checksum,content_checksum FROM schema_migrations ORDER BY version")
	if err != nil {
		return err
	}
	done := map[int]Row{}
	for _, row := range existing {
		done[int(Int(row["version"]))] = row
	}
	if len(existing) > 0 {
		max := int(Int(existing[len(existing)-1]["version"]))
		if max > target {
			return errors.New("数据库版本高于当前程序，请使用匹配的版本")
		}
		if max < 9 {
			return errors.New("请先使用 v2 完成第 9 版迁移，再迁入 SWR")
		}
	}
	migrations, err := Migrations()
	if err != nil {
		return err
	}
	for _, m := range migrations {
		if m.Version > target {
			break
		}
		sum := sha256.Sum256([]byte(m.Name))
		checksum := hex.EncodeToString(sum[:])
		content := ContentChecksum(m)
		if row, ok := done[m.Version]; ok {
			if String(row["name"]) != m.Name || String(row["checksum"]) != checksum {
				return fmt.Errorf("迁移 %d 校验失败", m.Version)
			}
			switch String(row["content_checksum"]) {
			case content:
			case "":
				// 升级前执行的迁移没有内容哈希，首次按当前定义登记，之后严格比对。
				if _, err = tx.ExecContext(ctx, "UPDATE schema_migrations SET content_checksum=$1 WHERE version=$2", content, m.Version); err != nil {
					return err
				}
			default:
				return fmt.Errorf("迁移 %d 的内容与已执行记录不一致：已发布的迁移不得修改，请新增迁移版本", m.Version)
			}
			continue
		}
		for _, statement := range m.SQL {
			query, skip, err := compatibleDDL(ctx, tx, statement)
			if err != nil {
				return err
			}
			if skip {
				continue
			}
			if _, err = tx.ExecContext(ctx, query); err != nil {
				return fmt.Errorf("迁移 %d 失败: %w", m.Version, err)
			}
		}
		if m.Version == 10 && len(existing) > 0 {
			if _, err = tx.ExecContext(ctx, "UPDATE environments SET config_policy='review-required' WHERE deleted_at IS NULL"); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version,name,checksum,content_checksum,applied_at) VALUES($1,$2,$3,$4,CURRENT_TIMESTAMP)", m.Version, m.Name, checksum, content); err != nil {
			return err
		}
	}
	return nil
}

// Insert 的表名及字段只能来自服务层静态白名单，值全部参数绑定。
func Insert(ctx context.Context, q Queryer, table string, fields Row) (int64, error) {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	marks := []string{}
	args := []any{}
	for i, k := range keys {
		marks = append(marks, fmt.Sprintf("$%d", i+1))
		args = append(args, fields[k])
	}
	return ID(ctx, q, "INSERT INTO "+table+" ("+strings.Join(keys, ",")+") VALUES ("+strings.Join(marks, ",")+") RETURNING id", args...)
}
func Update(ctx context.Context, q Queryer, table string, id int64, fields Row) error {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sets := []string{}
	args := []any{}
	for i, k := range keys {
		sets = append(sets, fmt.Sprintf("%s=$%d", k, i+1))
		args = append(args, fields[k])
	}
	args = append(args, id)
	_, e := q.ExecContext(ctx, "UPDATE "+table+" SET "+strings.Join(sets, ",")+fmt.Sprintf(" WHERE id=$%d", len(args)), args...)
	return e
}

// SchemaState compares the database's applied migrations with the program's manifest without changing anything.
type SchemaState struct {
	DBVersion      int   `json:"db_version"`
	ProgramVersion int   `json:"program_version"`
	Pending        []int `json:"pending"`
	Mismatched     []int `json:"mismatched"`
}

func SchemaStatus(ctx context.Context, q Queryer) (SchemaState, error) {
	state := SchemaState{ProgramVersion: SchemaVersion, Pending: []int{}, Mismatched: []int{}}
	rows, err := Query(ctx, q, "SELECT version,name,checksum,content_checksum FROM schema_migrations ORDER BY version")
	if err != nil {
		// Databases from before content checksums only carry the name checksum.
		if rows, err = Query(ctx, q, "SELECT version,name,checksum FROM schema_migrations ORDER BY version"); err != nil {
			return state, err
		}
	}
	done := map[int]Row{}
	for _, row := range rows {
		v := int(Int(row["version"]))
		done[v] = row
		state.DBVersion = max(state.DBVersion, v)
	}
	migrations, err := Migrations()
	if err != nil {
		return state, err
	}
	for _, m := range migrations {
		row, ok := done[m.Version]
		if !ok {
			if m.Version > state.DBVersion || m.Version > 9 {
				state.Pending = append(state.Pending, m.Version)
			}
			continue
		}
		sum := sha256.Sum256([]byte(m.Name))
		content := String(row["content_checksum"])
		if String(row["name"]) != m.Name || String(row["checksum"]) != hex.EncodeToString(sum[:]) || (content != "" && content != ContentChecksum(m)) {
			state.Mismatched = append(state.Mismatched, m.Version)
		}
	}
	return state, nil
}
