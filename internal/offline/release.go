// Package offline 管理校验过的离线发布包和版本目录。
package offline

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

type Manifest struct {
	Version         string            `json:"version"`
	Architecture    string            `json:"architecture"`
	RuntimeContract string            `json:"runtime_contract"`
	Files           map[string]string `json:"files"`
	Base            string            `json:"base,omitempty"`
}

var releaseID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

func Digest(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func readManifest(path string) (Manifest, error) {
	var m Manifest
	b, e := os.ReadFile(path)
	if e != nil {
		return m, e
	}
	if e = json.Unmarshal(b, &m); e != nil {
		return m, e
	}
	if !releaseID.MatchString(m.Version) {
		return m, fmt.Errorf("发布版本无效")
	}
	if len(m.Files) == 0 {
		return m, fmt.Errorf("发布包没有文件清单")
	}
	for name := range m.Files {
		clean := filepath.Clean(name)
		if clean != name || !filepath.IsLocal(clean) || clean == "." || clean == "manifest.json" {
			return m, fmt.Errorf("发布包文件路径无效")
		}
	}
	return m, nil
}

func Verify(root string) (Manifest, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Manifest{}, err
	}
	m, err := readManifest(filepath.Join(root, "manifest.json"))
	if err != nil {
		return m, err
	}
	if m.Architecture != runtime.GOARCH {
		return m, fmt.Errorf("发布包架构 %s 与运行架构 %s 不一致", m.Architecture, runtime.GOARCH)
	}
	seen := 0
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("版本目录包含特殊文件: %s", path)
		}
		name, err := filepath.Rel(root, path)
		if err != nil || name == "manifest.json" {
			return err
		}
		sum, err := Digest(path)
		if err != nil || sum != m.Files[name] {
			return fmt.Errorf("文件校验失败: %s", name)
		}
		seen++
		return nil
	})
	if err == nil && seen != len(m.Files) {
		err = fmt.Errorf("版本目录文件不完整")
	}
	return m, err
}
func Unpack(archive, destination string) error {
	f, e := os.Open(archive)
	if e != nil {
		return e
	}
	defer f.Close()
	gz, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	total := int64(0)
	for {
		h, e := tr.Next()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		name := filepath.Clean(h.Name)
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsRune(name, 0) {
			return fmt.Errorf("归档包含越界路径")
		}
		path := filepath.Join(destination, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if e = os.MkdirAll(path, 0750); e != nil {
				return e
			}
		case tar.TypeReg:
			if h.Size < 0 || h.Size > 8<<30 || total > (8<<30)-h.Size {
				return fmt.Errorf("归档超过允许大小")
			}
			total += h.Size
			if e = os.MkdirAll(filepath.Dir(path), 0750); e != nil {
				return e
			}
			out, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, os.FileMode(h.Mode)&0755)
			if e != nil {
				return e
			}
			_, e = io.CopyN(out, tr, h.Size)
			closeErr := out.Close()
			if e != nil {
				return e
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return fmt.Errorf("归档不能包含符号链接、设备或其他特殊文件")
		}
	}
}
func Pack(root, output string, m Manifest) error {
	return PackFrom(root, output, m, "")
}

// identity identifies the complete installed release regardless of how it was transported.
func (m Manifest) identity() string {
	m.Base = ""
	body, _ := json.Marshal(m)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func PackFrom(root, output string, m Manifest, baseManifest string) error {
	var base Manifest
	if baseManifest != "" {
		var err error
		base, err = readManifest(baseManifest)
		if err != nil {
			return err
		}
		if base.Architecture != m.Architecture || base.RuntimeContract != m.RuntimeContract || base.Version == m.Version {
			return fmt.Errorf("差量包需要相同架构、运行环境和独立的新版本号")
		}
		m.Base = base.identity()
	}
	m.Files = map[string]string{}
	paths := []string{}
	e := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("发布源只能包含普通文件")
		}
		name, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		if name == "manifest.json" {
			return nil
		}
		sum, e := Digest(path)
		if e != nil {
			return e
		}
		m.Files[name] = sum
		if sum != base.Files[name] {
			paths = append(paths, name)
		}
		return nil
	})
	if e != nil {
		return e
	}
	sort.Strings(paths)
	body, e := json.MarshalIndent(m, "", "  ")
	if e != nil {
		return e
	}
	if _, statErr := os.Stat(output); !os.IsNotExist(statErr) {
		return fmt.Errorf("输出归档已存在，拒绝覆盖: %s", output)
	}
	f, e := os.CreateTemp(filepath.Dir(output), ".pack-*.tmp")
	if e != nil {
		return e
	}
	tmpPath := f.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if e = f.Chmod(0640); e != nil {
		_ = f.Close()
		return e
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if e = tw.WriteHeader(&tar.Header{Name: "manifest.json", Size: int64(len(body)), Mode: 0644, Typeflag: tar.TypeReg}); e != nil {
		_ = f.Close()
		return e
	}
	if _, e = tw.Write(body); e != nil {
		_ = f.Close()
		return e
	}
	for _, name := range paths {
		p := filepath.Join(root, name)
		st, e := os.Stat(p)
		if e != nil {
			_ = f.Close()
			return e
		}
		h, e := tar.FileInfoHeader(st, "")
		if e != nil {
			_ = f.Close()
			return e
		}
		h.Name = name
		if e = tw.WriteHeader(h); e != nil {
			_ = f.Close()
			return e
		}
		in, e := os.Open(p)
		if e != nil {
			_ = f.Close()
			return e
		}
		_, e = io.Copy(tw, in)
		in.Close()
		if e != nil {
			_ = f.Close()
			return e
		}
	}
	if e = tw.Close(); e != nil {
		_ = f.Close()
		return e
	}
	if e = gz.Close(); e != nil {
		_ = f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		_ = f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Link(tmpPath, output); e != nil {
		return e
	}
	cleanupTmp = false
	_ = os.Remove(tmpPath)
	return nil
}
