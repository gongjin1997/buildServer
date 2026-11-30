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
	// A plan runs every file in one outer transaction and rolls it all back, so DML that depends on an earlier
	// file's DDL is checked against it; a savepoint per file names the failing one (OLD-OPS-09). A real run
	// keeps one transaction per file.
	var outer *sql.Tx
	if check {
		if outer, e = db.SQL.BeginTx(ctx, nil); e != nil {
			return nil, e
		}
		defer outer.Rollback()
		if _, e = outer.ExecContext(ctx, "LOCK TABLE patch_scripts IN EXCLUSIVE MODE"); e != nil {
			return nil, e
		}
	}
	for _, path := range files {
		body, e := os.ReadFile(path)
		if e != nil {
			return nil, e
		}
		relative, _ := filepath.Rel(dir, path)
		sum := store.Digest(string(body))
		status := "applied"
		start := time.Now()
		tx := outer
		if !check {
			if tx, e = db.SQL.BeginTx(ctx, nil); e != nil {
				return nil, e
			}
		} else if _, e = tx.ExecContext(ctx, "SAVEPOINT plan_file"); e != nil {
			return nil, e
		}
		e = func() error {
			if !check {
				if _, e := tx.ExecContext(ctx, "LOCK TABLE patch_scripts IN EXCLUSIVE MODE"); e != nil {
					return e
				}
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
			if !check {
				tx.Rollback()
			}
			return nil, fmt.Errorf("脚本 %s 执行失败: %w", relative, e)
		}
		if check {
			if _, e = tx.ExecContext(ctx, "RELEASE SAVEPOINT plan_file"); e != nil {
				return nil, e
			}
			if status != "skipped" {
				status = "checked"
			}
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
	// Files are ordered by group first, so with --dir at the sql root one group's DDL never jumps ahead of an
	// earlier group's DML (OLD-OPS-16). The group is the path before the ddl/ or dml/ segment.
	group := func(rel string) string {
		for _, marker := range []string{"ddl/", "dml/"} {
			if rel == marker || strings.HasPrefix(rel, marker) {
				return ""
			}
			if i := strings.Index(rel, "/"+marker); i >= 0 {
				return rel[:i]
			}
		}
		return filepath.ToSlash(filepath.Dir(rel))
	}
	sort.Slice(files, func(i, j int) bool {
		ri, rj := relOf(files[i]), relOf(files[j])
		if gi, gj := group(ri), group(rj); gi != gj {
			return gi < gj
		}
		if rank(ri) != rank(rj) {
			return rank(ri) < rank(rj)
		}
		return ri < rj
	})
}

var _ = sql.ErrNoRows
