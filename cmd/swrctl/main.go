// swrctl 管理本机独立版本目录；运行程序和数据库配置始终由管理员明确指定。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"swr.local/swr-builder/internal/offline"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("用法: swrctl pack|stage|verify|install|upgrade|rollback|status [选项]")
	}
	command := os.Args[1]
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	root := f.String("root", "/opt/swr-v4", "安装目录")
	source := f.String("source", "", "发布源目录")
	archive := f.String("archive", "", "发布归档")
	out := f.String("out", "", "输出归档")
	version := f.String("version", "", "版本号")
	contract := f.String("contract", "", "运行依赖标识")
	base := f.String("base", "", "打包时为基线 manifest.json，暂存时为当前版本目录")
	origin := f.String("origin", "http://127.0.0.1:18180", "检查服务地址")
	arch := f.String("arch", runtime.GOARCH, "目标架构")
	restart := f.Bool("restart", false, "更新后重启 systemd swr-builder-v4")
	if e := f.Parse(os.Args[2:]); e != nil {
		return e
	}
	switch command {
	case "probe":
		return offline.Probe(*origin, *source)
	case "pack":
		if *source == "" || *out == "" || *version == "" || *contract == "" {
			return fmt.Errorf("打包需要 source/out/version/contract")
		}
		return offline.PackFrom(*source, *out, offline.Manifest{Version: *version, Architecture: *arch, RuntimeContract: *contract}, *base)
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
		if e := os.MkdirAll(filepath.Join(*root, "releases"), 0750); e != nil {
			return e
		}
		stage, e := os.MkdirTemp(*root, ".stage-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(stage)
		if e = offline.Unpack(*archive, stage); e != nil {
			return e
		}
		m, e := offline.Verify(stage)
		if e != nil {
			return e
		}
		old, _ := os.Readlink(filepath.Join(*root, "current"))
		if old != "" {
			oldManifest, e := offline.Verify(filepath.Join(*root, old))
			if e != nil {
				return e
			}
			if m.RuntimeContract != oldManifest.RuntimeContract && command == "upgrade" {
				return fmt.Errorf("运行依赖已变化，请使用新完整包执行 install 并保留配置与数据")
			}
		}
		dest := filepath.Join(*root, "releases", m.Version)
		if _, e = os.Stat(dest); !os.IsNotExist(e) {
			return fmt.Errorf("版本目录已存在，拒绝覆盖")
		}
		if e = os.Rename(stage, dest); e != nil {
			return e
		}
		if e = switchVersion(*root, filepath.Join("releases", m.Version)); e != nil {
			return e
		}
		if old != "" {
			os.WriteFile(filepath.Join(*root, "previous"), []byte(old), 0600)
		}
		if *restart {
			if e = exec.Command("systemctl", "restart", "swr-builder-v4").Run(); e != nil {
				if old != "" {
					switchVersion(*root, old)
				}
				return fmt.Errorf("服务重启失败，已恢复原版本指针，请检查数据库兼容性")
			}
		}
		fmt.Println("发布文件已安装；数据库变更请先备份并执行 swr-builder db upgrade")
		return nil
	case "rollback":
		var target string
		if *version != "" {
			target = filepath.Join("releases", *version)
		} else {
			b, e := os.ReadFile(filepath.Join(*root, "previous"))
			if e != nil {
				return e
			}
			target = string(b)
		}
		if _, e := offline.Verify(filepath.Join(*root, target)); e != nil {
			return e
		}
		if e := switchVersion(*root, target); e != nil {
			return e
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
