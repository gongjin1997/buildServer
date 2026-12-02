package access

import (
	"slices"
	"testing"
)

// Built-in roles must list exactly what they grant: a role that names an administrator-only operation would show
// a permission that is silently removed when it is evaluated.
func TestBuiltinRolesListOnlyWhatTheyGrant(t *testing.T) {
	for code, role := range Catalog.Roles {
		if code != role.Code || !role.Builtin {
			t.Fatalf("内置角色 %s 的编码或标记不一致", code)
		}
		if code == "platform_admin" {
			continue
		}
		for _, permission := range role.Permissions {
			p, ok := Catalog.Permissions[permission]
			if !ok || p.AdminOnly {
				t.Fatalf("内置角色 %s 列出了不会生效的权限 %s", code, permission)
			}
		}
		role.Builtin = false
		if len(Expand(role.Permissions, role.Scope)) != len(role.EffectivePermissions()) {
			t.Fatalf("内置角色 %s 的有效权限与列出的权限不一致", code)
		}
	}
}

func TestReleaseRolesSeeTheirReleases(t *testing.T) {
	for _, code := range []string{"deployer", "namespace_owner", "production_deployer", "production_operator", "production_approver"} {
		if !Catalog.Roles[code].EffectivePermissions()["deploy.view"] {
			t.Fatalf("%s 能发布或审批，必须能查看发布记录", code)
		}
	}
	for _, code := range []string{"production_deployer", "production_operator", "production_approver"} {
		if !Catalog.Roles[code].ProductionNamespaceOnly() {
			t.Fatalf("%s 只能授予生产环境", code)
		}
	}
	if Catalog.Roles["deployer"].ProductionNamespaceOnly() || !Catalog.Roles["config_admin"].Retired {
		t.Fatal("生产限定与停用标记错误")
	}
	operator := Catalog.Roles["production_operator"].EffectivePermissions()
	for _, code := range []string{"service.operate", "service.rollback", "production.operate", "production.rollback"} {
		if !operator[code] {
			t.Fatalf("生产运维员缺少 %s", code)
		}
	}
	if operator["service.deploy"] || operator["production.deploy"] {
		t.Fatal("生产运维员不能提交发布")
	}
}

func TestNamespaceRolesBindOnEnvironments(t *testing.T) {
	deployer, developer, approver := Catalog.Roles["deployer"], Catalog.Roles["developer"], Catalog.Roles["deployment_approver"]
	if !deployer.GrantableOn("environment") || !deployer.GrantableOn("namespace") || deployer.GrantableOn("project") {
		t.Fatal("发布角色应可按环境或命名空间授予")
	}
	if developer.GrantableOn("environment") || approver.GrantableOn("environment") {
		t.Fatal("项目角色与全局角色不能按环境授予")
	}
	p := &Principal{Global: map[string]bool{}, Projects: map[int64]map[string]bool{}, Namespaces: map[int64]map[string]bool{},
		Environments: map[int64]map[string]bool{7: deployer.EffectivePermissions()}}
	if !p.Has("environment", 7, "service.deploy") || p.Has("environment", 8, "service.deploy") || !p.Any("deploy.view") {
		t.Fatal("环境授权应只在该环境生效")
	}
	if !slices.Contains(p.All(), "service.operate") {
		t.Fatal("环境授权应计入账号的全部权限")
	}
}
