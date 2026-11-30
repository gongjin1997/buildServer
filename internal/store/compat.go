package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var optionalColumn = regexp.MustCompile(`(?i)^ALTER TABLE ([a-z0-9_]+) (ADD|DROP) COLUMN IF (NOT )?EXISTS ([a-z0-9_]+)`)

// optionalColumnChange is a single-clause ALTER TABLE … ADD/DROP COLUMN IF [NOT] EXISTS, which openGauss lacks.
type optionalColumnChange struct {
	table, column string
	add           bool
	statement     string // the statement without its IF [NOT] EXISTS guard
}

// parseOptionalColumn recognises the guarded column changes compatibleDDL rewrites (OLD-OPS-10). A statement
// that still carries a guard after the first clause is refused instead of being run unadapted.
func parseOptionalColumn(statement string) (optionalColumnChange, bool, error) {
	m := optionalColumn.FindStringSubmatchIndex(statement)
	if m == nil {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(statement)), "ALTER TABLE") && strings.Contains(strings.ToUpper(statement), " COLUMN IF ") {
			return optionalColumnChange{}, false, fmt.Errorf("迁移语句无法适配 openGauss，请改为单子句 ALTER TABLE … ADD/DROP COLUMN IF [NOT] EXISTS：%.80s", statement)
		}
		return optionalColumnChange{}, false, nil
	}
	if rest := strings.ToUpper(statement[m[1]:]); strings.Contains(rest, " IF EXISTS") || strings.Contains(rest, " IF NOT EXISTS") || strings.Contains(rest, ", ADD ") || strings.Contains(rest, ", DROP ") {
		return optionalColumnChange{}, false, fmt.Errorf("迁移语句含多个子句，请拆分为单子句 ALTER TABLE：%.80s", statement)
	}
	change := optionalColumnChange{table: statement[m[2]:m[3]], column: statement[m[8]:m[9]], add: strings.EqualFold(statement[m[4]:m[5]], "ADD")}
	guard := " IF EXISTS"
	if m[6] >= 0 {
		guard = " IF NOT EXISTS"
	}
	change.statement = statement[:m[1]-len(change.column)-len(guard)] + statement[m[1]-len(change.column):]
	return change, true, nil
}

// compatibleDDL 保留已发布迁移内容，运行时用目录查询适配 openGauss 的 DDL 子集。
func compatibleDDL(ctx context.Context, tx *sql.Tx, statement string) (string, bool, error) {
	if statement == "ALTER TABLE environment_catalog DROP CONSTRAINT historical_environment_catalog_identity" {
		// The engines shorten generated constraint names differently: find the one unique constraint on exactly
		// the historical identity columns.
		name, err := uniqueConstraintOn(ctx, tx, "environment_catalog", []string{"app_id", "category", "environment_id", "key_name", "level"})
		if err != nil {
			return "", false, err
		}
		return `ALTER TABLE environment_catalog DROP CONSTRAINT "` + strings.ReplaceAll(name, `"`, `""`) + `"`, false, nil
	}
	change, ok, err := parseOptionalColumn(statement)
	if err != nil || !ok {
		return statement, false, err
	}
	r, e := One(ctx, tx, "SELECT COUNT(*) AS n FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name=$2", change.table, change.column)
	if e != nil {
		return "", false, e
	}
	exists := Int(r["n"]) > 0
	if change.add == exists {
		return "", true, nil
	}
	return change.statement, false, nil
}

func uniqueConstraintOn(ctx context.Context, tx *sql.Tx, table string, columns []string) (string, error) {
	rows, err := Query(ctx, tx, `SELECT k.constraint_name,k.column_name FROM information_schema.table_constraints c
		JOIN information_schema.key_column_usage k ON k.constraint_schema=c.constraint_schema AND k.constraint_name=c.constraint_name AND k.table_name=c.table_name
		WHERE c.table_schema=current_schema() AND c.table_name=$1 AND c.constraint_type='UNIQUE'`, table)
	if err != nil {
		return "", err
	}
	sets := map[string][]string{}
	for _, row := range rows {
		name := String(row["constraint_name"])
		sets[name] = append(sets[name], String(row["column_name"]))
	}
	match := []string{}
	for name, set := range sets {
		slices.Sort(set)
		if slices.Equal(set, columns) {
			match = append(match, name)
		}
	}
	if len(match) != 1 {
		return "", fmt.Errorf("%s 上与 %v 对应的唯一约束有 %d 个，无法安全删除", table, columns, len(match))
	}
	return match[0], nil
}
