package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"swr.local/swr-builder/internal/config"
	"swr.local/swr-builder/internal/migration"
	"swr.local/swr-builder/internal/security"
	"swr.local/swr-builder/internal/server"
	"swr.local/swr-builder/internal/store"
	"swr.local/swr-builder/internal/version"
	"syscall"
	"time"
)

func configureLogging() {
	level := slog.LevelInfo
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BUILDER_LOG_LEVEL"))) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("BUILDER_LOG_FORMAT")), "json") {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, opts)))
	} else {
		slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, opts)))
	}
}

func main() {
	configureLogging()
	if e := run(); e != nil {
		slog.Error("启动失败", "error", e)
		os.Exit(1)
	}
}
func run() error {
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Printf("swr-builder %s\n", version.Display())
		if version.Commit != "" {
			fmt.Printf("commit %s\n", version.Commit)
		}
		return nil
	}
	command := "serve"
	if len(args) > 0 && args[0] == "db" {
		if len(args) < 2 {
			return fmt.Errorf("用法: swr-builder db check|upgrade|status|apply-sql|backup|restore|import-v2 -c config.yaml")
		}
		command = args[1]
		args = args[2:]
	}
	flags := flag.NewFlagSet("swr-builder", flag.ContinueOnError)
	path := flags.String("c", os.Getenv("BUILDER_CONFIG"), "配置文件")
	host := flags.String("host", "", "监听地址")
	port := flags.Int("port", 0, "监听端口")
	sqlDir := flags.String("dir", "", "SQL 脚本目录")
	patch := flags.String("patch", "", "补丁版本")
	source := flags.String("source-config", "", "v2 源配置文件")
	dryRun := flags.Bool("plan", false, "只分析不迁移")
	file := flags.String("file", "", "备份或恢复文件")
	export := flags.String("openapi", "", "输出 OpenAPI 文件")
	if e := flags.Parse(args); e != nil {
		return e
	}
	if *export != "" {
		app := server.New(nil, nil, config.Config{})
		b, e := json.MarshalIndent(app.OpenAPI(), "", "  ")
		if e != nil {
			return e
		}
		return os.WriteFile(*export, b, 0644)
	}
	c, e := config.Load(*path)
	if e != nil {
		return e
	}
	if *host != "" {
		c.Server.Host = *host
	}
	if *port > 0 {
		c.Server.Port = *port
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if command == "import-v2" {
		src, err := config.LoadSource(*source)
		if err != nil {
			return err
		}
		report, err := migration.ImportV2(ctx, src, c, *dryRun)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if command == "backup" {
		if strings.TrimSpace(*file) == "" {
			return fmt.Errorf("请通过 --file 指定备份输出文件")
		}
		return migration.Backup(ctx, c.Database.Driver, c.Database.URL, *file)
	}
	if command == "restore" {
		if strings.TrimSpace(*file) == "" {
			return fmt.Errorf("请通过 --file 指定恢复文件")
		}
		return migration.Restore(ctx, c.Database.Driver, c.Database.URL, *file)
	}
	db, e := store.Open(ctx, c.Database.URL, c.Database.Driver, c.Database.PoolSize)
	if e != nil {
		return e
	}
	defer db.SQL.Close()
	if command == "status" {
		rows, e := db.Query(ctx, "SELECT version,name,applied_at FROM schema_migrations ORDER BY version")
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(rows)
	}
	if command == "check" {
		// Exit 2: migrations pending; exit 3: applied migrations differ or the database is newer (OLD-OPS-17).
		state, e := store.SchemaStatus(ctx, db.SQL)
		if e != nil {
			return e
		}
		if e = json.NewEncoder(os.Stdout).Encode(state); e != nil {
			return e
		}
		switch {
		case len(state.Mismatched) > 0 || state.DBVersion > state.ProgramVersion:
			os.Exit(3)
		case len(state.Pending) > 0:
			os.Exit(2)
		}
		return nil
	}
	// apply-sql --plan 只读分析，不得隐式修改数据库结构。BUILDER_AUTO_MIGRATE=false 时 serve 只核对版本，
	// 由运维在备份后显式执行 db upgrade（OLD-OPS-03）。
	if command == "serve" && strings.EqualFold(strings.TrimSpace(os.Getenv("BUILDER_AUTO_MIGRATE")), "false") {
		state, e := store.SchemaStatus(ctx, db.SQL)
		if e != nil {
			return e
		}
		if state.DBVersion != store.SchemaVersion || len(state.Pending) > 0 || len(state.Mismatched) > 0 {
			return fmt.Errorf("数据库 schema（%d）与程序（%d）不一致，请先备份并执行 swr-builder db upgrade", state.DBVersion, store.SchemaVersion)
		}
	} else if !(command == "apply-sql" && *dryRun) {
		if e = db.Migrate(ctx); e != nil {
			return e
		}
	}
	if command == "apply-sql" {
		result, err := migration.ApplySQL(ctx, db, *sqlDir, *patch, *dryRun)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if command == "upgrade" {
		fmt.Println("数据库迁移完成")
		return nil
	}
	if command != "serve" {
		return fmt.Errorf("不支持的数据库命令: %s", command)
	}
	// Uploads above 16 MiB spill to TMPDIR; keep them on the data disk rather than a tmpfs /tmp.
	if os.Getenv("TMPDIR") == "" {
		if tmp := filepath.Join(c.DataDir, "tmp"); os.MkdirAll(tmp, 0o700) == nil {
			_ = os.Setenv("TMPDIR", tmp)
		}
	}
	box, e := security.LoadBox(filepath.Join(c.DataDir, "secret.key"), os.Getenv("BUILDER_SECRET_KEY"))
	if e != nil {
		return e
	}
	app := server.New(db, box, c)
	if e = app.VerifyKeyFingerprint(ctx); e != nil {
		return e
	}
	if e = app.LoadSettings(ctx); e != nil {
		return e
	}
	if e = app.Bootstrap(ctx); e != nil {
		return e
	}
	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	defer cancelWorkers()
	app.StartWorkers(workerCtx)
	httpServer := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", c.Server.Host, c.Server.Port),
		Handler:           app,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    128 << 10,
	}
	shutdownDone := make(chan error, 1)
	go func() {
		<-ctx.Done()
		slog.Info("收到停止信号，开始优雅停机")
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		shutdownDone <- httpServer.Shutdown(shutdown)
	}()
	slog.Info("SWR v4 已启动",
		"version", version.Display(),
		"schema", store.SchemaVersion,
		"go", runtime.Version(),
		"arch", runtime.GOARCH,
		"address", httpServer.Addr,
		"driver", c.Database.Driver,
		"pool_size", c.Database.PoolSize,
		"max_concurrent", c.Build.MaxConcurrent,
		"deploy_enabled", c.General.DeployEnabled,
		"secure_cookie", c.Server.SecureCookie,
		"data_dir", c.DataDir,
		"web_dir", c.WebDir,
	)
	serveErr := httpServer.ListenAndServe()
	stop()
	// 等待 HTTP 在途请求完成排空，再停止后台 Worker 并关闭数据库连接池。
	if serveErr == http.ErrServerClosed {
		if shutdownErr := <-shutdownDone; shutdownErr != nil {
			slog.Warn("HTTP 优雅停机未在时限内完成", "error", shutdownErr)
		}
	}
	cancelWorkers()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer waitCancel()
	if waitErr := app.WaitWorkers(waitCtx); waitErr != nil {
		slog.Warn("后台任务未在停机时限内退出", "error", waitErr)
	}
	if serveErr == http.ErrServerClosed {
		return nil
	}
	return serveErr
}
