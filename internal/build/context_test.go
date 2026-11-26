package build

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"swr.local/swr-builder/internal/store"
	"testing"
)

func TestDockerfileV2Variables(t *testing.T) {
	text, e := RenderDockerfile(store.Row{"full_template": "FROM {{ base_image }}\n{{COPY_FILES}}\nLABEL version={{NEW_TAG}} previous={{PREV_TAG}} image={{IMAGE}}", "chown": "1000:1000"}, store.Row{"mode": "full", "base_image": "base:1", "new_tag": "2", "prev_tag": "1", "image": "test/app:2"})
	if e != nil || !strings.Contains(text, "LABEL version=2 previous=1 image=test/app:2") || !strings.Contains(text, `COPY --chown=1000:1000 ["files/","/app/"]`) {
		t.Fatal(text, e)
	}
	if _, e := RenderDockerfile(store.Row{"full_template": "{{UNKNOWN}}"}, store.Row{"mode": "full"}); e == nil {
		t.Fatal("未知变量必须报错")
	}
}

func TestPrepareZIPContext(t *testing.T) {
	for _, name := range []string{"static/index.html", "../escape", "/absolute", "link"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.Mkdir(filepath.Join(dir, "files"), 0700)
			file, _ := os.Create(filepath.Join(dir, "files", "web.zip"))
			z := zip.NewWriter(file)
			h := &zip.FileHeader{Name: name, Method: zip.Deflate}
			if name == "link" {
				h.SetMode(os.ModeSymlink | 0777)
			} else {
				h.SetMode(0644)
			}
			w, _ := z.CreateHeader(h)
			w.Write([]byte("hello"))
			z.Close()
			file.Close()
			os.WriteFile(filepath.Join(dir, "private-auth.json"), []byte("credential"), 0600)
			out, e := PrepareContext(dir, store.Row{"extract_zip": true}, []any{store.Row{"name": "web.zip"}}, 1024)
			if name != "static/index.html" {
				if e == nil {
					t.Fatal("拒绝不安全路径/链接")
				}
				entries, _ := filepath.Glob(filepath.Join(dir, "context-*"))
				if len(entries) != 0 {
					t.Fatal("失败后清理上下文")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			b, e := os.ReadFile(filepath.Join(out, "files", "static", "index.html"))
			if e != nil || string(b) != "hello" {
				t.Fatal(e, string(b))
			}
			if _, e := os.Stat(filepath.Join(out, "private-auth.json")); !os.IsNotExist(e) {
				t.Fatal("认证文件不得出现在上下文")
			}
			if _, e = PrepareContext(dir, store.Row{"extract_zip": true}, []any{store.Row{"name": "web.zip"}}, 2); e == nil {
				t.Fatal("拒绝超大展开文件")
			}
		})
	}
}
