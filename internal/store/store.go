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

const SchemaVersion = 51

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

//go:embed seeds/038_global_presets.sql
var globalPresetSeedSQL string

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

// rewrittenMigrations are released migrations whose names, comments and labels were rewritten on 2026-12-03 to drop
// a retired product name; the schema and data they build are unchanged apart from those labels (migration 48 converts
// the labels of databases that ran the earlier text). A database that applied the earlier text carries its name
// checksum and content checksum, listed here: such a record is accepted once and re-recorded as the current definition.
var rewrittenMigrations = map[int][2]string{
	10: {"64631b03c3baf23089f05c820b23aafd6fd4412c338b39cec4cc24363b079206", "21bac52eb91b966469b23d2cecd0045be06a8593f3916fbf660f1bfc972edcae"},
	27: {"4b4b7f578aa39fb76125c5e7218e3bc3796fe913638c08319c31cc41f2639472", "169771bf624ca1062dc9c5cc85b9446282bce80e857806a58dfc7209eb18ad72"},
	28: {"651541dd1dbf836f6c62439dd6f795565e03ff64b717242c97b8677a15bf262e", "8b441f57ad572dbef63f54104e88108fb47787f8b4df35296f41729f65ede207"},
	34: {"8f301121ef2f81af9d9247a00c357068ea1724934e3b3e5126c087d03c406962", "0324eb998c51d79aacb0f97c0688cf75108b747a4362997c93696cde9102ecca"},
	35: {"1248f080d9efa692bd22052f2d2a2f72a8d378fd65b713dd500df46011611fd6", "b8f7aba522146b03496b170f3c82f577870012f2999bfeb202463f223176723b"},
	38: {"1a96eafc98f1026896a6010cb300ea3e0213ea5bb04aaeaa160a7f1cb6024a78", "7b07d38f78bd5f0c49d64ba05ce599526b2e2190b1980280bd7408b9c593600f"},
	42: {"ea877514df5a64d7f9d818b3d4cf8cd0f6fff1452ff77905757accee2072f960", "b0f39e5a02ea626dbc3bb7760dd23a215c29cd712522c61715bfabae36e218db"},
	43: {"ad675c9b90f517a7c54932e4aa3f5e597d1dc5740f50a95b491660d1f6e0aff5", "2d40cdd6e1c2d73e31db6217e2288b9f52e887e4362ca5aa38f320cbde1ab700"},
	47: {"45474596fcff99d30a179fd0e7d922a50739a135c3bb03e7212cdf0bef7796dd", "2ff68ea2b36f58ab1c2618b14529a5a23a476abb23a4c7470548ffd26d4480de"},
}

// RewrittenMigrations lists the versions whose released text was rewritten, with the name checksum and content
// checksum of the earlier text (for upgrade tests).
func RewrittenMigrations() map[int][2]string {
	out := make(map[int][2]string, len(rewrittenMigrations))
	for version, sums := range rewrittenMigrations {
		out[version] = sums
	}
	return out
}

// appliedEarlierText reports whether a schema_migrations record is that of the earlier text of a rewritten migration.
func appliedEarlierText(m Migration, row Row) bool {
	earlier, ok := rewrittenMigrations[m.Version]
	if !ok {
		return false
	}
	content := String(row["content_checksum"])
	return String(row["checksum"]) == earlier[0] && (content == "" || content == earlier[1])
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
			case "@038_global_presets.sql":
				migrations[i].SQL[j] = globalPresetSeedSQL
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
			if appliedEarlierText(m, row) && (String(row["name"]) != m.Name || String(row["content_checksum"]) != content) {
				if _, err = tx.ExecContext(ctx, "UPDATE schema_migrations SET name=$1,checksum=$2,content_checksum=$3 WHERE version=$4", m.Name, checksum, content, m.Version); err != nil {
					return err
				}
				continue
			}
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
		if (String(row["name"]) != m.Name || String(row["checksum"]) != hex.EncodeToString(sum[:]) || (content != "" && content != ContentChecksum(m))) && !appliedEarlierText(m, row) {
			state.Mismatched = append(state.Mismatched, m.Version)
		}
	}
	return state, nil
}
