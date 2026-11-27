package store

import (
	_ "embed"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

//go:embed migrations.lock
var migrationLock string

func TestCloneDeepIsolation(t *testing.T) {
	if Clone(nil) != nil {
		t.Fatal("Clone(nil) must return nil")
	}
	orig := Row{
		"name":   "orders",
		"count":  int64(3),
		"nested": Row{"enabled": true, "tags": []string{"a", "b"}},
		"items":  []any{map[string]any{"k": "v"}, Row{"x": 1}},
		"rows":   []Row{{"id": 1}},
	}
	cp := Clone(orig)
	if !reflect.DeepEqual(cp, orig) {
		t.Fatalf("cloned row mismatch: got %#v want %#v", cp, orig)
	}
	cp["name"] = "changed"
	cp["nested"].(Row)["tags"].([]string)[0] = "z"
	cp["items"].([]any)[0].(map[string]any)["k"] = "mutated"
	cp["rows"].([]Row)[0]["id"] = 99
	if orig["name"] != "orders" || orig["nested"].(Row)["tags"].([]string)[0] != "a" ||
		orig["items"].([]any)[0].(map[string]any)["k"] != "v" || orig["rows"].([]Row)[0]["id"] != 1 {
		t.Fatalf("mutating clone leaked into original: %#v", orig)
	}
}

// TestReleasedMigrationsImmutable 防止修改已发布的迁移（OPS-01）：每个迁移版本都必须在 migrations.lock 中登记内容哈希。
func TestReleasedMigrationsImmutable(t *testing.T) {
	migrations, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	locked := map[int]string{}
	for _, line := range strings.Split(migrationLock, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var version int
		var sum string
		if _, err := fmt.Sscanf(line, "%d %s", &version, &sum); err != nil {
			t.Fatalf("migrations.lock 格式错误: %q", line)
		}
		locked[version] = sum
	}
	if len(migrations) == 0 || migrations[len(migrations)-1].Version != SchemaVersion {
		t.Fatal("最后一个迁移版本必须等于 SchemaVersion")
	}
	for _, m := range migrations {
		want, ok := locked[m.Version]
		if !ok {
			t.Fatalf("迁移 %d 未在 migrations.lock 登记，确认发布后追加：%d %s", m.Version, m.Version, ContentChecksum(m))
		}
		if want != ContentChecksum(m) {
			t.Fatalf("已发布迁移 %d 被修改：不得修改已发布的迁移，请新增版本", m.Version)
		}
		delete(locked, m.Version)
	}
	if len(locked) > 0 {
		t.Fatalf("migrations.lock 登记了不存在的迁移版本: %v", locked)
	}
}
