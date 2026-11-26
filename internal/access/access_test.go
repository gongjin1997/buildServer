package access

import (
	"swr.local/swr-builder/internal/store"
	"testing"
)

func TestScopedPermissionsFailClosed(t *testing.T) {
	p := &Principal{User: store.Row{"id": 1}, Global: map[string]bool{}, Projects: map[int64]map[string]bool{3: Expand([]string{"build.run", "bogus"}, "project")}, Namespaces: map[int64]map[string]bool{}}
	if !p.In("project", 3, "app.view") || p.In("project", 4, "app.view") || p.In("namespace", 3, "namespace.view") || p.Any("bogus") {
		t.Fatal("权限作用域或隐含权限错误")
	}
	if Expand([]string{"platform.admin"}, "namespace")["platform.admin"] {
		t.Fatal("不能把平台权限授予命名空间")
	}
}
