package store

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
)

var optionalColumn = regexp.MustCompile(`(?i)^ALTER TABLE ([a-z_]+) (ADD|DROP) COLUMN IF (NOT )?EXISTS ([a-z_]+)`)

// compatibleDDL 保留已发布迁移内容，运行时用目录查询适配 openGauss 的 DDL 子集。
func compatibleDDL(ctx context.Context, tx *sql.Tx, statement string) (string, bool, error) {
	if statement == "ALTER TABLE environment_catalog DROP CONSTRAINT historical_environment_catalog_identity" {
		// The engines shorten generated constraint names differently.
		r, err := One(ctx, tx, "SELECT constraint_name FROM information_schema.table_constraints WHERE table_schema=current_schema() AND table_name='environment_catalog' AND constraint_type='UNIQUE'")
		if err != nil {
			return "", false, err
		}
		return `ALTER TABLE environment_catalog DROP CONSTRAINT "` + strings.ReplaceAll(String(r["constraint_name"]), `"`, `""`) + `"`, false, nil
	}
	m := optionalColumn.FindStringSubmatch(statement)
	if m == nil {
		return statement, false, nil
	}
	r, e := One(ctx, tx, "SELECT COUNT(*) AS n FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name=$2", m[1], m[4])
	if e != nil {
		return "", false, e
	}
	exists := Int(r["n"]) > 0
	if strings.EqualFold(m[2], "ADD") && exists || strings.EqualFold(m[2], "DROP") && !exists {
		return "", true, nil
	}
	statement = strings.Replace(statement, " IF NOT EXISTS", "", 1)
	statement = strings.Replace(statement, " IF EXISTS", "", 1)
	return statement, false, nil
}
