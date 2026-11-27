package offline

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDeltaStageAndReplay(t *testing.T) {
	area := t.TempDir()
	full := filepath.Join(area, "full.tgz")
	delta := filepath.Join(area, "delta.tgz")
	src := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, name), []byte(text), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"unchanged", "changed", "deleted"} {
		write(name, name)
	}
	m := Manifest{Version: "v1", Architecture: runtime.GOARCH, RuntimeContract: "v1-runtime"}
	if err := Pack(src, full, m); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	if _, err := Stage(full, base, "", m.RuntimeContract); err != nil {
		t.Fatal(err)
	}
	write("changed", "v2")
	if err := os.Remove(filepath.Join(src, "deleted")); err != nil {
		t.Fatal(err)
	}
	m.Version = "v2"
	if err := PackFrom(src, delta, m, filepath.Join(base, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	payload := t.TempDir()
	if err := Unpack(delta, payload); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(payload, "unchanged")); !os.IsNotExist(err) {
		t.Fatal("差量归档携带了未修改文件")
	}
	next := t.TempDir()
	if _, err := Stage(delta, next, base, m.RuntimeContract); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(next, "deleted")); !os.IsNotExist(err) {
		t.Fatal("已删除文件不应进入新版本")
	}
	if _, err := Stage(delta, t.TempDir(), next, m.RuntimeContract); err != nil {
		t.Fatalf("重复交付应可验证: %v", err)
	}
	if _, err := Stage(delta, t.TempDir(), base, "wrong-runtime"); err == nil {
		t.Fatal("应拒绝不兼容的运行环境")
	}
	old, err := Verify(base)
	if err != nil {
		t.Fatal(err)
	}
	old.Version = "other"
	encoded, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(base, "manifest.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Stage(delta, t.TempDir(), base, m.RuntimeContract); err == nil {
		t.Fatal("应拒绝错误的基线")
	}
	if err := os.WriteFile(filepath.Join(next, "extra.sql"), []byte("unexpected"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(next); err == nil {
		t.Fatal("应拒绝未列入清单的文件")
	}
}

func TestRoundTripAndTamper(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "swr-builder"), []byte("test binary"), 0755)
	archive := filepath.Join(t.TempDir(), "release.tgz")
	if e := Pack(root, archive, Manifest{Version: "test-v1", Architecture: runtime.GOARCH, RuntimeContract: "test"}); e != nil {
		t.Fatal(e)
	}
	dest := t.TempDir()
	if e := Unpack(archive, dest); e != nil {
		t.Fatal(e)
	}
	if _, e := Verify(dest); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(dest, "swr-builder"), []byte("modified"), 0755)
	if _, e := Verify(dest); e == nil {
		t.Fatal("篡改必须拒绝")
	}
}
func TestArchiveTraversal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsafe.tgz")
	f, _ := os.Create(path)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "../outside", Size: 1, Mode: 0600})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	f.Close()
	if e := Unpack(path, t.TempDir()); e == nil {
		t.Fatal("路径逃逸必须拒绝")
	}
}

func TestCompareReleaseVersionAndValidReleaseID(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"4.0.0-dev.1-20261124.5", "4.0.0-rc.1", -1},
		{"4.0.0-rc.1", "4.0.0", -1},
		{"v4.0.0", "4.0.0", 0},
		{"4.0.0-dev.1-20261123.1", "4.0.0-dev.1-20261124.5", -1},
		{"4.0.10", "4.0.2", 1},
		{"4.1.0", "4.0.99", 1},
	}
	for _, tc := range cases {
		if got := CompareReleaseVersion(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareReleaseVersion(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	for _, valid := range []string{"4.0.0", "4.0.0-dev.1-20261124.5", "rel_2026.11"} {
		if !ValidReleaseID(valid) {
			t.Fatalf("expected valid release ID: %q", valid)
		}
	}
	for _, invalid := range []string{"", ".", "..", "../escape", "a/b", "a\\b", "-leading"} {
		if ValidReleaseID(invalid) {
			t.Fatalf("expected invalid release ID: %q", invalid)
		}
	}
}
