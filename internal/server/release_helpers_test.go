package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"swr.local/swr-builder/internal/store"
)

func TestIncludesReleaseFieldsQuantitiesAndKeyedLists(t *testing.T) {
	actual := store.Row{
		"spec": store.Row{
			"containers": []any{
				store.Row{
					"name": "sidecar",
					"resources": store.Row{
						"requests": store.Row{"cpu": "100m", "memory": "128Mi"},
					},
				},
				store.Row{
					"name": "app",
					"resources": store.Row{
						"requests": store.Row{"cpu": "1", "memory": "1Gi"},
						"limits":   store.Row{"cpu": "2000m", "memory": "2048Mi"},
					},
					"env": []any{
						store.Row{"name": "TZ", "value": "Asia/Shanghai"},
						store.Row{"name": "APP_ENV", "value": "prod"},
					},
					"volumeMounts": []any{
						store.Row{"name": "certs", "mountPath": "/etc/certs"},
						store.Row{"name": "cfg", "mountPath": "/app/config"},
					},
				},
			},
		},
	}
	expected := store.Row{
		"spec": store.Row{
			"containers": []any{
				store.Row{
					"name": "app",
					"resources": store.Row{
						"requests": store.Row{"cpu": "1000m", "memory": "1024Mi"},
						"limits":   store.Row{"cpu": "2", "memory": "2Gi"},
					},
					"env": []any{
						store.Row{"name": "APP_ENV", "value": "prod"},
						store.Row{"name": "TZ", "value": "Asia/Shanghai"},
					},
					"volumeMounts": []any{
						store.Row{"name": "cfg", "mountPath": "/app/config"},
					},
				},
			},
		},
	}
	if !includesReleaseFields(actual, expected) {
		t.Fatal("includesReleaseFields should equate 1000m==1, 1024Mi==1Gi, and match reordered keyed lists")
	}

	mismatch := store.Clone(expected)
	store.Object(store.Object(store.Array(store.Object(mismatch["spec"])["containers"])[0])["resources"])["requests"] = store.Row{"cpu": "500m", "memory": "1024Mi"}
	if includesReleaseFields(actual, mismatch) {
		t.Fatal("includesReleaseFields must fail when normalized resource quantities differ")
	}
}

func TestReadLogChunkingUTF8AndHasMore(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "build.log")
	// Place a 3-byte Chinese rune right across the 256 KiB chunk boundary.
	prefix := strings.Repeat("a", (256<<10)-1)
	content := prefix + "中日志结束\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	chunk1, err := readLog(logPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	text1 := store.String(chunk1["text"])
	if !utf8.ValidString(text1) {
		t.Fatal("first log chunk split a multibyte UTF-8 rune")
	}
	if !store.Bool(chunk1["has_more"]) || store.Int(chunk1["size"]) != int64(len(content)) {
		t.Fatalf("unexpected chunk1 metadata: has_more=%v size=%v offset=%v", chunk1["has_more"], chunk1["size"], chunk1["offset"])
	}

	chunk2, err := readLog(logPath, store.Int(chunk1["offset"]))
	if err != nil {
		t.Fatal(err)
	}
	text2 := store.String(chunk2["text"])
	if !utf8.ValidString(text2) || store.Bool(chunk2["has_more"]) {
		t.Fatalf("unexpected chunk2 metadata: valid=%v has_more=%v", utf8.ValidString(text2), chunk2["has_more"])
	}
	if text1+text2 != content {
		t.Fatal("reassembled log chunks do not match original content")
	}
}
