package migration

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"swr.local/swr-builder/internal/store"
)

var tableOrder = []string{"projects", "users", "custom_roles", "role_bindings", "sessions", "api_tokens", "settings", "audit_logs", "apps", "jobs", "project_registry_orgs", "clusters", "environment_presets", "environments", "namespaces", "project_namespaces", "services", "service_revisions", "service_secrets", "deploy_targets", "deployments", "approvals", "ingress_profiles", "environment_profiles", "certificates", "certificate_versions", "config_sets", "config_set_versions", "config_certificate_refs", "deployment_manifests", "patch_scripts", "resources", "resource_versions", "service_resource_bindings", "config_releases", "config_release_items", "parameter_sets", "parameter_versions"}

// copyDatabase 保持源库只读快照，分行流式复制到一个目标事务，兼容 PG 与 openGauss。
// beforeCommit runs inside the target transaction after everything was copied; its error rolls the copy back.
func copyDatabase(ctx context.Context, source, target *store.DB, beforeCommit func() error) (map[string]int64, error) {
	src, e := source.SQL.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if e != nil {
		return nil, e
	}
	defer src.Rollback()
	counts := map[string]int64{}
	e = target.Tx(ctx, func(dst *sql.Tx) error {
		if err := store.MigrateSchema(ctx, dst, 9); err != nil {
			return err
		}
		if _, e := dst.ExecContext(ctx, "DELETE FROM projects"); e != nil {
			return e
		}
		for _, table := range tableOrder {
			// 与目标库及其他检查一致按 current_schema() 查找：openGauss 业务用户的表通常在同名 schema 而不是 public。
			// v2 第 9 版的表缺失时直接报错，不能“导入成功”却得到空库（OPS-02）。
			columns, e := store.Query(ctx, src, "SELECT column_name FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 ORDER BY ordinal_position", table)
			if e != nil {
				return e
			}
			if len(columns) == 0 {
				return fmt.Errorf("源库当前 schema 中缺少 v2 第 9 版的表 %s，拒绝导入（请核对连接用户与 search_path）", table)
			}
			names, marks := []string{}, []string{}
			hasID := false
			for i, c := range columns {
				name := store.String(c["column_name"])
				names = append(names, `"`+strings.ReplaceAll(name, `"`, `""`)+`"`)
				marks = append(marks, fmt.Sprintf("$%d", i+1))
				hasID = hasID || name == "id"
			}
			query := "SELECT " + strings.Join(names, ",") + " FROM " + table
			if hasID {
				query += " ORDER BY id"
			}
			rows, e := src.QueryContext(ctx, query)
			if e != nil {
				return e
			}
			statement := "INSERT INTO " + table + "(" + strings.Join(names, ",") + ") VALUES(" + strings.Join(marks, ",") + ")"
			for rows.Next() {
				values := make([]any, len(names))
				dest := make([]any, len(names))
				for i := range values {
					dest[i] = &values[i]
				}
				if e = rows.Scan(dest...); e != nil {
					rows.Close()
					return e
				}
				for i, v := range values {
					if b, ok := v.([]byte); ok {
						values[i] = string(b)
					}
				}
				if _, e = dst.ExecContext(ctx, statement, values...); e != nil {
					rows.Close()
					return fmt.Errorf("复制表 %s 失败: %w", table, e)
				}
				counts[table]++
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
			total, e := store.One(ctx, src, "SELECT COUNT(*) AS n FROM "+table)
			if e != nil {
				return e
			}
			if store.Int(total["n"]) != counts[table] {
				return fmt.Errorf("表 %s 复制 %d 行，与源库快照的 %d 行不一致", table, counts[table], store.Int(total["n"]))
			}
			if hasID {
				if _, e = dst.ExecContext(ctx, "SELECT setval('"+table+"_id_seq',COALESCE((SELECT MAX(id) FROM "+table+"),0)+1,false)"); e != nil {
					return e
				}
			}
		}
		versions, e := store.Query(ctx, src, "SELECT version,name,checksum,applied_at FROM schema_migrations")
		if e != nil {
			return e
		}
		for _, v := range versions {
			r, e := store.One(ctx, dst, "SELECT name,checksum FROM schema_migrations WHERE version=$1", v["version"])
			if e != nil || r["name"] != v["name"] || r["checksum"] != v["checksum"] {
				return fmt.Errorf("源数据库迁移校验不匹配")
			}
			if _, e = dst.ExecContext(ctx, "UPDATE schema_migrations SET applied_at=$1 WHERE version=$2", v["applied_at"], v["version"]); e != nil {
				return e
			}
		}
		if err := store.MigrateSchema(ctx, dst, store.SchemaVersion); err != nil {
			return err
		}
		if beforeCommit != nil {
			return beforeCommit()
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	return counts, nil
}
