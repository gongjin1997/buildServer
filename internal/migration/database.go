// Package migration 通过独立目标库迁移数据，绝不覆盖源库或源数据目录。
package migration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/store"
)

type boundedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if rem := b.limit - b.buf.Len(); rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func pgCommand(ctx context.Context, name, dsn string, args ...string) (*exec.Cmd, string, error) {
	u, e := url.Parse(dsn)
	if e != nil {
		return nil, "", fmt.Errorf("数据库连接配置无效")
	}
	password := ""
	if u.User != nil {
		password, _ = u.User.Password()
		u.User = url.User(u.User.Username())
	}
	cmd := exec.CommandContext(ctx, name, append(args, "--dbname="+u.String())...)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	return cmd, password, nil
}
func sanitizePGStderr(raw, secret string) string {
	s := strings.TrimSpace(raw)
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "***")
	}
	if len(s) > 1024 {
		s = s[:1024] + "..."
	}
	return s
}
func Backup(ctx context.Context, dsn, path string) error {
	cmd, secret, e := pgCommand(ctx, "pg_dump", dsn, "--format=custom", "--no-owner", "--no-privileges")
	if e != nil {
		return e
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	stderr := &boundedBuffer{limit: 2048}
	cmd.Stdout = f
	cmd.Stderr = stderr
	if e = cmd.Run(); e != nil {
		os.Remove(path)
		if msg := sanitizePGStderr(stderr.buf.String(), secret); msg != "" {
			return fmt.Errorf("数据库备份失败: %s", msg)
		}
		return fmt.Errorf("数据库备份失败，请检查 pg_dump 与数据库权限")
	}
	return f.Sync()
}
func Restore(ctx context.Context, dsn, path string) error {
	cmd, secret, e := pgCommand(ctx, "pg_restore", dsn, "--exit-on-error", "--single-transaction", "--no-owner", "--no-privileges", path)
	if e != nil {
		return e
	}
	stderr := &boundedBuffer{limit: 2048}
	cmd.Stderr = stderr
	if e = cmd.Run(); e != nil {
		if msg := sanitizePGStderr(stderr.buf.String(), secret); msg != "" {
			return fmt.Errorf("数据库恢复失败: %s", msg)
		}
		return fmt.Errorf("数据库恢复失败，目标库必须为空且驱动版本需兼容")
	}
	return nil
}
func ImportV2(ctx context.Context, source, target config.Config, dryRun bool) (store.Row, error) {
	if source.Database.URL == target.Database.URL {
		return nil, fmt.Errorf("迁移源库和目标库不能相同")
	}
	src, e := store.Open(ctx, source.Database.URL, source.Database.Driver, 2)
	if e != nil {
		return nil, e
	}
	defer src.SQL.Close()
	dst, e := store.Open(ctx, target.Database.URL, target.Database.Driver, 2)
	if e != nil {
		return nil, e
	}
	defer dst.SQL.Close()
	version, e := src.One(ctx, "SELECT MAX(version) AS version FROM schema_migrations")
	if e != nil || store.Int(version["version"]) != 9 {
		return nil, fmt.Errorf("源库须先由 v2 升级到 schema 9")
	}
	empty, e := dst.One(ctx, "SELECT COUNT(*) AS n FROM information_schema.tables WHERE table_schema=current_schema() AND table_type='BASE TABLE'")
	if e != nil {
		return nil, e
	}
	if store.Int(empty["n"]) != 0 {
		return nil, fmt.Errorf("目标库不是空库，拒绝覆盖")
	}
	a, _ := filepath.Abs(source.DataDir)
	b, _ := filepath.Abs(target.DataDir)
	if a == b || strings.HasPrefix(b, a+string(os.PathSeparator)) || strings.HasPrefix(a, b+string(os.PathSeparator)) {
		return nil, fmt.Errorf("源和目标数据目录必须独立")
	}
	if entries, e := os.ReadDir(b); e == nil && len(entries) > 0 {
		return nil, fmt.Errorf("目标数据目录不是空目录")
	}
	report := store.Row{"source_schema": 9, "target_schema": store.SchemaVersion, "dry_run": dryRun, "tables": store.Row{}}
	for _, table := range []string{"users", "projects", "environments", "resources", "services", "config_set_versions", "deployments"} {
		r, e := src.One(ctx, "SELECT COUNT(*) AS n FROM "+table)
		if e != nil {
			return nil, e
		}
		store.Object(report["tables"])[table] = r["n"]
	}
	active, e := src.One(ctx, "SELECT (SELECT COUNT(*) FROM jobs WHERE status IN ('queued','running','uploading'))+(SELECT COUNT(*) FROM deployments WHERE status IN ('queued','pending_approval','applying','verifying')) AS n")
	if e != nil {
		return nil, e
	}
	report["active_tasks"] = active["n"]
	if dryRun {
		return report, nil
	}
	if store.Int(active["n"]) > 0 {
		return nil, fmt.Errorf("请先停止 v2 并处理未完成任务，再执行迁移")
	}
	parent := filepath.Dir(b)
	if e = os.MkdirAll(parent, 0700); e != nil {
		return nil, e
	}
	stage, e := os.MkdirTemp(parent, ".swr-migration-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(stage)
	if e = CopyTree(a, stage); e != nil {
		return nil, e
	}
	counts, e := copyDatabase(ctx, src, dst)
	if e != nil {
		return nil, e
	}
	if e = os.Rename(stage, b); e != nil {
		return nil, fmt.Errorf("数据库已复制，但数据目录切换失败，请从源目录恢复主密钥后再启动: %w", e)
	}
	report["copied_tables"] = counts

	report["review_required"] = true
	return report, nil
}
func CopyTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, e := filepath.Rel(source, path)
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("数据目录包含符号链接，请先核对: %s", relative)
		}
		to := filepath.Join(target, relative)
		if d.IsDir() {
			return os.MkdirAll(to, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("不支持的数据文件类型")
		}
		in, e := os.Open(path)
		if e != nil {
			return e
		}
		defer in.Close()
		out, e := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = io.Copy(out, in)
		closeErr := out.Close()
		if e != nil {
			return e
		}
		return closeErr
	})
}
