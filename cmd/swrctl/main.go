// swrctl 管理本机独立版本目录；运行程序和数据库配置始终由管理员明确指定。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"swr.local/swr-builder/internal/offline"
	"swr.local/swr-builder/internal/version"
	"syscall"
	"time"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func lockRoot(root string) (*os.File, error) {
	if e := os.MkdirAll(root, 0750); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(root, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		_ = f.Close()
		return nil, fmt.Errorf("实例目录 %s 已有其他维护操作正在进行", root)
	}
	return f, nil
}
func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("用法: swrctl pack|stage|verify|probe|version-compare|doctor|install|upgrade|rollback|status|version [选项]")
	}
	command := os.Args[1]
	if command == "version" || command == "--version" || command == "-version" {
		fmt.Println(version.Display())
		return nil
	}
	if command == "version-compare" {
		if len(os.Args) != 4 {
			return fmt.Errorf("用法: swrctl version-compare <旧版本> <新版本>")
		}
		fmt.Println(offline.CompareReleaseVersion(os.Args[2], os.Args[3]))
		return nil
	}
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	root := f.String("root", "/data/swr-build", "安装目录")
	source := f.String("source", "", "发布源目录")
	archive := f.String("archive", "", "发布归档")
	out := f.String("out", "", "输出归档")
	ver := f.String("version", "", "版本号")
	contract := f.String("contract", "", "运行依赖标识")
	base := f.String("base", "", "打包时为基线 manifest.json，暂存时为当前版本目录")
	origin := f.String("origin", "http://127.0.0.1:18180", "检查服务地址")
	release := f.String("release", "", "probe 时要求 /healthz 报告的发布号")
	registry := f.String("registry", "", "待诊断的镜像仓库地址（如 https://swr.example）")
	asJSON := f.Bool("json", false, "以 JSON 输出诊断结果")
	arch := f.String("arch", runtime.GOARCH, "目标架构")
	restart := f.Bool("restart", false, "更新或回退后重启 systemd swr-builder-v4")
	configPath := f.String("config", "", "systemd 形态的配置文件（默认 <root>/config.yaml）")
	if e := f.Parse(os.Args[2:]); e != nil {
		return e
	}
	switch command {
	case "doctor":
		report := offline.Doctor(context.Background(), *registry)
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(report); err != nil {
				return err
			}
		} else {
			fmt.Printf("SWR Doctor (%s/%s)\n", report.OS, report.Arch)
			for _, c := range report.Checks {
				fmt.Printf("[%s] %s: %s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
				if c.Hint != "" {
					fmt.Printf("  -> %s\n", c.Hint)
				}
			}
		}
		if !report.OK {
			return fmt.Errorf("环境检查发现异常项，请按提示处理")
		}
		return nil
	case "probe":
		return offline.Probe(*origin, *source, *release)
	case "pack":
		if *source == "" || *out == "" || *ver == "" || *contract == "" {
			return fmt.Errorf("打包需要 source/out/version/contract")
		}
		return offline.PackFrom(*source, *out, offline.Manifest{Version: *ver, Architecture: *arch, RuntimeContract: *contract}, *base)
	case "stage":
		if *archive == "" || *out == "" || *contract == "" {
			return fmt.Errorf("暂存需要 archive/out/contract")
		}
		v, err := offline.Stage(*archive, *out, *base, *contract)
		if err != nil {
			return err
		}
		fmt.Println(v)
		return nil
	case "verify":
		m, e := offline.Verify(*source)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(m)
	case "status":
		current, e := os.Readlink(filepath.Join(*root, "current"))
		if e != nil {
			return e
		}
		fmt.Println(current)
		return nil
	case "install", "upgrade":
		if *archive == "" {
			return fmt.Errorf("请指定 --archive")
		}
		if e := refuseDockerInstance(*root); e != nil {
			return e
		}
		lockFile, e := lockRoot(*root)
		if e != nil {
			return e
		}
		defer lockFile.Close()
		if e := os.MkdirAll(filepath.Join(*root, "releases"), 0750); e != nil {
			return e
		}
		stage, e := os.MkdirTemp(*root, ".stage-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(stage)
		old, _ := os.Readlink(filepath.Join(*root, "current"))
		var m offline.Manifest
		if old != "" {
			oldDir := filepath.Join(*root, old)
			oldManifest, e := offline.Verify(oldDir)
			if e != nil {
				return e
			}
			if command == "upgrade" {
				if _, e = offline.Stage(*archive, stage, oldDir, systemdContract(oldManifest.RuntimeContract)); e != nil {
					return e
				}
				m, e = offline.Verify(stage)
				if e != nil {
					return e
				}
			} else {
				if e = offline.Unpack(*archive, stage); e != nil {
					return e
				}
				m, e = offline.Verify(stage)
				if e != nil {
					return e
				}
			}
		} else {
			if e = offline.Unpack(*archive, stage); e != nil {
				return e
			}
			m, e = offline.Verify(stage)
			if e != nil {
				return e
			}
		}
		dest := filepath.Join(*root, "releases", m.Version)
		if _, e = os.Stat(dest); !os.IsNotExist(e) {
			return fmt.Errorf("版本目录已存在，拒绝覆盖")
		}
		cfg := *configPath
		if cfg == "" {
			cfg = filepath.Join(*root, "config.yaml")
		}
		backup := ""
		if *restart && old != "" {
			// The old program backs up its own schema before anything changes (OLD-OPS-03).
			if e = os.MkdirAll(filepath.Join(*root, "backups"), 0700); e != nil {
				return e
			}
			backup = filepath.Join(*root, "backups", time.Now().UTC().Format("20060102T150405Z")+"-before-"+m.Version+".dump")
			if e = builderCommand(*root, filepath.Join(*root, old), cfg, "db", "backup", "--file", backup); e != nil {
				return fmt.Errorf("升级前数据库备份失败，未做任何变更: %w", e)
			}
			fmt.Println("升级前数据库已备份到 " + backup)
		}
		if e = os.Rename(stage, dest); e != nil {
			return e
		}
		if e = switchVersion(*root, filepath.Join("releases", m.Version)); e != nil {
			return e
		}
		if old != "" {
			_ = os.WriteFile(filepath.Join(*root, "previous"), []byte(old), 0600)
		}
		if *restart {
			// Migrate explicitly, then restart and wait for the new release to answer: Type=simple returns
			// before the process has proven anything.
			e = builderCommand(*root, dest, cfg, "db", "upgrade")
			if e == nil {
				e = exec.Command("systemctl", "restart", "swr-builder-v4").Run()
			}
			if e == nil {
				e = waitRelease(*origin, filepath.Join(dest, "web", "dist", "index.html"), m.Version, 60*time.Second)
			}
			if e != nil {
				if old != "" {
					_ = switchVersion(*root, old)
					_ = exec.Command("systemctl", "restart", "swr-builder-v4").Run()
				}
				hint := ""
				if backup != "" {
					hint = "；若数据库已迁移，旧版本将拒绝启动，请用 " + backup + " 恢复到空库后再启动"
				}
				return fmt.Errorf("新版本未能就绪，已恢复原版本指针并尝试拉起旧版本%s: %w", hint, e)
			}
			fmt.Println("升级完成：" + m.Version)
			return nil
		}
		fmt.Println("发布文件已安装；数据库变更请先备份并执行 swr-builder db upgrade")
		return nil
	case "rollback":
		if e := refuseDockerInstance(*root); e != nil {
			return e
		}
		lockFile, e := lockRoot(*root)
		if e != nil {
			return e
		}
		defer lockFile.Close()
		var target string
		if *ver != "" {
			if !offline.ValidReleaseID(*ver) {
				return fmt.Errorf("回退版本号格式无效: %s", *ver)
			}
			target = filepath.Join("releases", *ver)
		} else {
			b, e := os.ReadFile(filepath.Join(*root, "previous"))
			if e != nil {
				return e
			}
			target = strings.TrimSpace(string(b))
			if !strings.HasPrefix(target, "releases/") || !offline.ValidReleaseID(strings.TrimPrefix(target, "releases/")) {
				return fmt.Errorf("previous 记录的目标版本无效")
			}
		}
		if _, e := offline.Verify(filepath.Join(*root, target)); e != nil {
			return e
		}
		if e := switchVersion(*root, target); e != nil {
			return e
		}
		if *restart {
			if e := exec.Command("systemctl", "restart", "swr-builder-v4").Run(); e != nil {
				return fmt.Errorf("版本指针已回退，但重启 swr-builder-v4 失败: %w", e)
			}
		}
		fmt.Println("版本指针已回退；若数据库已升级，请恢复对应备份后再启动")
		return nil
	}
	return fmt.Errorf("未知命令")
}
func switchVersion(root, target string) error {
	tmp := filepath.Join(root, ".current-next")
	os.Remove(tmp)
	if e := os.Symlink(target, tmp); e != nil {
		return e
	}
	return os.Rename(tmp, filepath.Join(root, "current"))
}

// refuseDockerInstance keeps the systemd lifecycle commands away from an offline Docker instance, which is
// maintained only by its install.sh / update.sh / rollback.sh (OLD-OPS-19).
func refuseDockerInstance(root string) error {
	if _, err := os.Stat(filepath.Join(root, ".swr-v4")); err == nil {
		return fmt.Errorf("%s 是离线 Docker 实例，请使用其中的 update.sh / rollback.sh", root)
	}
	return nil
}

// builderCommand runs one release's swr-builder with the unit's environment file, as systemd would.
func builderCommand(root, release, config string, args ...string) error {
	cmd := exec.Command(filepath.Join(release, "bin", "swr-builder"), append(args, "-c", config)...)
	cmd.Env = append(os.Environ(), "BUILDER_CONFIG="+config)
	if raw, err := os.ReadFile(filepath.Join(root, "runtime.env")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") && strings.Contains(line, "=") {
				cmd.Env = append(cmd.Env, line)
			}
		}
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func waitRelease(origin, index, release string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		err := offline.Probe(origin, index, release)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(2 * time.Second)
	}
}

// systemdContract maps the dependency-hash contracts of older systemd packages to the fixed host contract that
// replaced them, so the first upgrade across the change is accepted (a full code package is needed for it).
func systemdContract(contract string) string {
	if len(contract) == 64 && strings.Trim(contract, "0123456789abcdef") == "" {
		return "linux-" + runtime.GOARCH + "-swr-v4-systemd-v1"
	}
	return contract
}
