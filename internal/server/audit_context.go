package server

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"swr.local/swr-builder/internal/store"
)

type auditCategory struct {
	object, module, name string
	patterns             []string
}

var auditCategories = []auditCategory{
	{"account_import", "accounts", "账号导入", []string{"account_import."}},
	{"account", "accounts", "账号", []string{"auth.%", "account.%", "user.%"}},
	{"role", "accounts", "角色", []string{"role.%"}},
	{"binding", "accounts", "授权", []string{"binding.%"}},
	{"registry", "connections", "仓库连接", []string{"registry.%", "registries.%"}},
	{"cluster", "connections", "集群连接", []string{"cluster.%", "clusters.%"}},
	{"artifact_template", "templates", "制品模板", []string{"artifact_template."}},
	{"preset", "templates", "环境预置", []string{"preset.%"}},
	{"workload_template", "templates", "工作负载模板", []string{"workload.template%"}},
	{"settings", "settings", "系统设置", []string{"settings.%"}},
	{"build", "build", "构建", []string{"build.%"}},
	{"deployment", "release", "发布", []string{"deployment.%"}},
	{"config_release", "release", "配置发布批次", []string{"config_release.%"}},
	{"project", "applications", "项目", []string{"project.%", "projects.%"}},
	{"app", "applications", "应用", []string{"app.%", "apps.%"}},
	{"service", "applications", "服务", []string{"service.%"}},
	{"environment", "environment", "环境", []string{"environment.%"}},
	{"namespace", "environment", "命名空间", []string{"namespace.%", "namespaces.%"}},
	{"resource", "environment", "资源", []string{"resource.%"}},
	{"certificate", "environment", "证书", []string{"certificate.%"}},
	{"config", "environment", "配置", []string{"config.%", "migration.%", "parameters.%"}},
}

var auditModuleNames = map[string]string{
	"accounts": "访问控制", "connections": "基础设施连接", "templates": "配置模板", "settings": "系统设置",
	"build": "镜像构建", "release": "发布中心", "applications": "应用与服务", "environment": "环境配置", "other": "其他",
}

var auditActions = map[string]string{
	"auth.login": "登录", "auth.login_failed": "登录失败", "auth.login_denied": "拒绝登录", "auth.logout": "退出登录",
	"account.password": "修改密码", "account.profile": "更新个人信息", "account.session_revoke": "撤销会话",
	"account.token_create": "创建 API 令牌", "account.token_revoke": "撤销 API 令牌",
	"user.save": "保存账号", "user.create": "新增账号", "user.update": "更新账号", "user.delete": "删除账号", "user.reset_password": "重置密码",
	"account_import.apply": "导入账号",
	"role.save":            "保存角色", "role.delete": "删除角色", "binding.create": "授予角色", "binding.revoke": "撤销授权",
	"registry.save": "保存仓库连接", "registry.create": "新增仓库连接", "registry.update": "更新仓库连接", "registry.test": "测试仓库连接", "registry.test_failed": "测试仓库连接失败", "registry.delete": "删除仓库连接",
	"cluster.save": "保存集群连接", "cluster.create": "新增集群连接", "cluster.update": "更新集群连接", "cluster.test": "测试集群连接", "cluster.test_failed": "测试集群连接失败", "cluster.delete": "删除集群连接",
	"preset.save": "保存环境预置", "preset.delete": "删除环境预置", "workload.template.create": "新增工作负载模板",
	"workload.template/draft": "保存工作负载模板草稿", "workload.template/publish": "发布工作负载模板",
	"settings.update": "更新系统设置", "build.create": "提交构建", "build.cancel": "取消构建",
	"deployment.submit": "提交发布", "deployment.approve": "审批通过", "deployment.reject": "拒绝发布", "deployment.cancel": "取消发布", "deployment.resume": "核对并继续发布", "deployment.resolve": "核对确认发布失败",
	"config_release.create": "提交配置发布", "config_release.cancel": "取消配置发布",
	"app.config_artifact.draft": "保存制品草稿", "app.config_artifact.reveal": "查看制品原文", "artifact_template.save": "保存制品模板", "artifact_template.reveal": "查看制品模板原文",
	"app.config_artifact.upload": "登记配置制品", "service.config_artifact.select": "选择服务配置制品",
	"project.namespace.add": "为项目分配命名空间", "project.namespace.remove": "移除项目命名空间",
	"service.create": "创建服务", "service.import": "纳管已有服务", "service.delete": "删除服务",
	"service.revision.create": "保存服务版本", "service.takeover.prepare": "准备配置接管",
	"service.resource.bind": "绑定服务资源", "service.resource.unbind": "解除服务资源绑定",
	"environment.create": "新增环境", "environment.update": "更新环境", "environment.delete": "删除环境",
	"environment.application.bind": "绑定应用部署单元", "environment.application.template": "保存应用模板",
	"environment.unit.update": "保存部署单元配置", "environment.unit.resources": "更新部署单元资源",
	"environment.unit.binding.check": "检测部署单元资源", "environment.workload.template": "设置环境工作负载模板",
	"environment.unit.workload.template": "设置部署单元工作负载模板", "environment.namespace.add": "分配环境命名空间",
	"environment.namespace.remove": "移除环境命名空间", "environment.preset.apply": "应用环境预置",
	"environment.prepare": "准备环境资源", "environment.prepare.retry": "重试环境准备",
	"environment.request.save": "保存资源申请", "environment.resource.check": "检测资源",
	"environment.catalog.update": "编辑目录配置", "environment.catalog.upgrade": "升级环境目录",
	"environment.isolation.retry": "重试环境隔离", "environment.fields.batch": "批量保存环境配置", "environment.field.save": "保存环境配置项",
	"namespace.profile.save": "保存命名空间部署档案", "resource.save": "保存资源", "resource.delete": "删除资源", "resource.reveal": "读取敏感资源",
	"certificate.save": "保存证书版本", "certificate.delete": "删除证书", "certificate.reveal": "下载证书原文件",
	"config.save": "保存配置集", "config.delete": "删除配置集", "config.reveal": "读取敏感配置",
	"migration.confirm": "确认环境迁移", "parameters.save": "保存结构参数",
}

var safeAuditField = regexp.MustCompile("^[a-z][a-z0-9_.]{0,79}$")

func auditContext(fields store.Row) store.Row {
	out := store.Row{}
	for _, key := range []string{"object_name", "scope_name", "role", "setting_section"} {
		if v, ok := fields[key].(string); ok && v != "" && len(v) <= 600 {
			out[key] = v
		}
	}
	if scope := store.String(fields["scope_type"]); slices.Contains([]string{"global", "platform", "project", "environment", "namespace", "service"}, scope) {
		out["scope_type"] = scope
	}
	for _, key := range []string{"scope_id", "user_id", "actor_id", "project_id", "app_id", "environment_id", "namespace_id", "build_id", "deployment_id", "config_release_id", "recycle_batch_id", "base_version", "version"} {
		if n := store.Int(fields[key]); n > 0 {
			out[key] = n
		}
	}
	if out["build_id"] == nil && store.Int(fields["job_id"]) > 0 {
		out["build_id"] = store.Int(fields["job_id"])
	}
	if result := store.String(fields["result"]); slices.Contains([]string{"success", "failed", "denied"}, result) {
		out["result"] = result
	}
	var changes []string
	for _, field := range store.Strings(fields["changed_fields"]) {
		if safeAuditField.MatchString(field) && !slices.Contains(changes, field) {
			changes = append(changes, field)
		}
	}
	if len(changes) > 0 && len(changes) <= 70 {
		slices.Sort(changes)
		out["changed_fields"] = changes
	}
	return out
}

func auditKind(action string) auditCategory {
	for _, c := range auditCategories {
		for _, pattern := range c.patterns {
			if strings.HasPrefix(action, strings.TrimSuffix(pattern, "%")) {
				return c
			}
		}
	}
	return auditCategory{"other", "other", "其他对象", nil}
}

func auditLabel(action string, category auditCategory) string {
	if label := auditActions[action]; label != "" {
		return label
	}
	for _, pair := range [][2]string{{".save", "保存"}, {".update", "更新"}, {".create", "新增"}, {".delete", "删除"}, {".restore", "恢复"}, {".test", "测试"}, {".check", "检测"}} {
		if strings.HasSuffix(action, pair[0]) {
			return pair[1] + category.name
		}
	}
	return "其他操作"
}

func (s *Server) auditList(q *Request) (any, error) {
	params := q.R.URL.Query()
	where := []string{}
	args := []any{}
	arg := func(value any) string {
		args = append(args, value)
		return "$" + fmt.Sprint(len(args))
	}
	if text := strings.TrimSpace(params.Get("q")); text != "" {
		n := arg("%" + text + "%")
		where = append(where, "(action ILIKE "+n+" OR username ILIKE "+n+" OR target ILIKE "+n+" OR detail ILIKE "+n+")")
	}
	if author := strings.TrimSpace(params.Get("actor")); author != "" {
		where = append(where, "username ILIKE "+arg("%"+author+"%"))
	}
	var start, end time.Time
	for _, boundary := range [][2]string{{"from", " >= "}, {"to", " < "}} {
		if raw := params.Get(boundary[0]); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return nil, invalid("审计时间格式无效")
			}
			if boundary[0] == "from" {
				start = t
			} else {
				end = t
			}
			where = append(where, "created_at"+boundary[1]+arg(t))
		}
	}
	if !start.IsZero() && !end.IsZero() && !start.Before(end) {
		return nil, invalid("结束时间必须晚于开始时间")
	}
	for _, kind := range []string{"module", "object_type"} {
		value := params.Get(kind)
		if value == "" {
			continue
		}
		matches := []string{}
		for _, c := range auditCategories {
			if value == "other" || kind == "module" && c.module == value || kind == "object_type" && c.object == value {
				for _, pattern := range c.patterns {
					prefix := escapeWorkspaceSearch.Replace(strings.TrimSuffix(pattern, "%"))
					placeholder := arg(prefix + "%")
					matches = append(matches, "action LIKE "+placeholder+" ESCAPE '!'")
				}
			}
		}
		if len(matches) == 0 {
			return nil, invalid("审计分类无效")
		}
		clause := "(" + strings.Join(matches, " OR ") + ")"
		if value == "other" {
			clause = "NOT " + clause
		}
		where = append(where, clause)
	}
	if id := params.Get("object_id"); id != "" {
		where = append(where, "target="+arg(id))
	}
	failed := "(RIGHT(action,7)='_failed' OR COALESCE(detail,'') LIKE '%\"result\":\"failed\"%')"
	denied := "COALESCE(detail,'') LIKE '%\"result\":\"denied\"%'"
	switch params.Get("result") {
	case "":
	case "success":
		where = append(where, "(NOT "+failed+" AND NOT ("+denied+"))")
	case "failed":
		where = append(where, failed)
	case "denied":
		where = append(where, denied)
	default:
		return nil, invalid("审计结果无效")
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	count, err := s.DB.One(q.Context(), "SELECT COUNT(*) AS n FROM audit_logs"+clause, args...)
	if err != nil {
		return nil, err
	}
	limit, offset := pagination(q)
	rows, err := s.DB.Query(q.Context(), "SELECT id,created_at,username,action,target,detail,ip FROM audit_logs"+clause+
		" ORDER BY id DESC LIMIT "+fmt.Sprint(limit)+" OFFSET "+fmt.Sprint(offset), args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		action := store.String(row["action"])
		category := auditKind(action)
		detail := auditContext(store.Object(row["detail"]))
		result := store.String(detail["result"])
		if result == "" {
			result = "success"
		}
		if strings.HasSuffix(action, "_failed") {
			result = "failed"
		}
		row["module"], row["module_name"] = category.module, auditModuleNames[category.module]
		row["object_type"], row["object_label"], row["action_label"] = category.object, category.name, auditLabel(action, category)
		row["object_id"], row["result"], row["detail"] = row["target"], result, detail
		if category.object == "build" {
			row["build_id"] = store.Int(row["target"])
		} else if category.object == "deployment" {
			row["deployment_id"] = store.Int(row["target"])
		} else if category.object == "config_release" {
			row["config_release_id"] = store.Int(row["target"])
		}
	}
	return store.Row{"items": rows, "total": count["n"]}, nil
}
