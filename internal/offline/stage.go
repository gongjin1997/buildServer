package offline

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// Stage materializes a complete, verified release in an empty directory without switching service.
func Stage(archive, dest, current, contract string) (string, error) {
	entries, err := os.ReadDir(dest)
	if err != nil || len(entries) != 0 {
		return "", fmt.Errorf("暂存目录必须存在且为空")
	}
	if err := Unpack(archive, dest); err != nil {
		return "", err
	}
	path := filepath.Join(dest, "manifest.json")
	m, err := readManifest(path)
	if err != nil {
		return "", err
	}
	if m.RuntimeContract != contract || m.Architecture != runtime.GOARCH {
		return "", fmt.Errorf("发布包与本机架构或运行环境不匹配")
	}
	if m.Base != "" {
		base, err := Verify(current)
		if err != nil {
			return "", fmt.Errorf("校验差量包基线: %w", err)
		}
		id := base.identity()
		if m.Base != id && m.identity() != id {
			return "", fmt.Errorf("当前版本与差量包基线不一致")
		}
		for name, want := range m.Files {
			target := filepath.Join(dest, name)
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				continue
			}
			if want != base.Files[name] {
				return "", fmt.Errorf("差量包缺少变更文件: %s", name)
			}
			if err := copyReleaseFile(filepath.Join(current, name), target); err != nil {
				return "", err
			}
		}
	}
	if _, err := Verify(dest); err != nil {
		return "", err
	}
	// Full and delta transfers of the same release produce an identical installed manifest.
	m.Base = ""
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	return m.Version, os.WriteFile(path, body, 0600)
}

func copyReleaseFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
