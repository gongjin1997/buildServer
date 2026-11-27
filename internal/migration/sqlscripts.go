package migration

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"swr.local/swr-builder/internal/store"
	"time"
)

func ApplySQL(ctx context.Context, db *store.DB, dir, patch string, check bool) ([]store.Row, error) {
	if patch == "" {
		return nil, fmt.Errorf("SQL 脚本需要补丁版本名称")
	}
	files := []string{}
	e := filepath.WalkDir(dir, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("SQL 目录不能包含符号链接")
		}
		if !d.IsDir() && strings.HasSuffix(path, ".sql") {
			files = append(files, path)
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	sortSQLFiles(dir, files)
	results := []store.Row{}
	for _, path := range files {
		body, e := os.ReadFile(path)
		if e != nil {
			return nil, e
		}
		relative, _ := filepath.Rel(dir, path)
		sum := store.Digest(string(body))
		status := "applied"
		start := time.Now()
		tx, e := db.SQL.BeginTx(ctx, nil)
		if e != nil {
			return nil, e
		}
		e = func() error {
			if _, e := tx.ExecContext(ctx, "LOCK TABLE patch_scripts IN EXCLUSIVE MODE"); e != nil {
				return e
			}
			r, e := store.Query(ctx, tx, "SELECT sha256 FROM patch_scripts WHERE patch=$1 AND path=$2", patch, relative)
			if e != nil {
				return e
			}
			if len(r) > 0 {
				if r[0]["sha256"] != sum {
					return fmt.Errorf("已执行脚本内容发生变化: %s", relative)
				}
				status = "skipped"
				return nil
			}
			if _, e = tx.ExecContext(ctx, string(body)); e != nil {
				return e
			}
			_, e = store.Insert(ctx, tx, "patch_scripts", store.Row{"patch": patch, "path": relative, "sha256": sum, "transactional": true, "duration_ms": time.Since(start).Milliseconds(), "applied_at": time.Now().UTC()})
			return e
		}()
		if e != nil {
			tx.Rollback()
			return nil, fmt.Errorf("脚本 %s 执行失败: %w", relative, e)
		}
		if check {
			tx.Rollback()
			status = "checked"
		} else if e = tx.Commit(); e != nil {
			return nil, e
		}
		results = append(results, store.Row{"path": relative, "status": status})
	}
	return results, nil
}

func sortSQLFiles(dir string, files []string) {
	relOf := func(p string) string {
		r, err := filepath.Rel(dir, p)
		if err != nil {
			return filepath.ToSlash(p)
		}
		return filepath.ToSlash(r)
	}
	rank := func(rel string) int {
		if strings.HasPrefix(rel, "ddl/") || strings.Contains(rel, "/ddl/") {
			return 0
		}
		if strings.HasPrefix(rel, "dml/") || strings.Contains(rel, "/dml/") {
			return 1
		}
		return 2
	}
	sort.Slice(files, func(i, j int) bool {
		ri, rj := relOf(files[i]), relOf(files[j])
		if rank(ri) != rank(rj) {
			return rank(ri) < rank(rj)
		}
		return ri < rj
	})
}

var _ = sql.ErrNoRows
