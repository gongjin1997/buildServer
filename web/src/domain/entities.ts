import { tiers } from "./environment";
import type { Field } from "@/components/Fields.vue";
interface Entity {
  endpoint: string;
  permission?: string;
  fields: Field[];
  columns: { field: string; title: string }[];
  detail?: boolean;
}
const name: Field = { key: "name", label: "名称", required: true };
const description: Field = { key: "description", label: "说明", wide: true };
export const entities: Record<string, Entity> = {
  projects: {
    endpoint: "/api/projects",
    permission: "project.manage",
    detail: true,
    fields: [
      name,
      { key: "slug", label: "项目编码", required: true },
    ],
    columns: [
      { field: "name", title: "项目名称" },
      { field: "slug", title: "编码" },
      { field: "updated_at", title: "更新时间" },
    ],
  },
  apps: {
    endpoint: "/api/apps",
    permission: "app.manage",
    detail: true,
    fields: [
      name,
      { key: "display_name", label: "中文名称" },
      { key: "project_id", label: "所属项目", type: "select", required: true },
      { key: "repository", label: "镜像仓库名称", required: true, help: "组织内的仓库路径，不含域名和组织。" },
      { key: "organization", label: "默认镜像组织", help: "未按环境级别单独配置时使用。" },
      { key: "base_image", label: "基础镜像", wide: true },
      {
        key: "default_mode",
        label: "默认构建方式",
        type: "select",
        options: [
          { label: "累加构建", value: "incremental" },
          { label: "全量构建", value: "full" },
        ],
      },
      {
        key: "platform",
        label: "目标架构",
        type: "select",
        options: [
          { label: "ARM64", value: "linux/arm64" },
          { label: "AMD64", value: "linux/amd64" },
        ],
      },
      { key: "target_dir", label: "制品目标目录" },
      { key: "target_name", label: "单文件重命名" },
      { key: "chown", label: "制品属主", help: "例如 1000:1000，留空沿用基础镜像行为" },
      { key: "extract_zip", label: "展开 ZIP 制品", type: "boolean" },
      { key: "push_latest", label: "同时推送 latest 标签", type: "boolean" },
      { key: "initial_tag", label: "初始版本" },
      { key: "tag_regex", label: "版本标签过滤正则" },
      { key: "tag_template", label: "新版本模板", help: "支持 {date} 和 {seq}，留空自动递增" },
      {
        key: "version_increment",
        label: "递增规则",
        type: "select",
        options: [
          { label: "逢十进位", value: "carry" },
          { label: "末段递增", value: "last" },
        ],
      },
      {
        key: "latest_strategy",
        label: "最新版本依据",
        type: "select",
        options: [
          { label: "版本号", value: "version" },
          { label: "镜像创建时间", value: "time" },
        ],
      },
      { key: "max_layers", label: "累加层数上限", type: "number", min: 0, max: 127 },
      { key: "full_template", label: "全量 Dockerfile 模板", type: "textarea", wide: true },
      { key: "incremental_template", label: "累加 Dockerfile 模板", type: "textarea", wide: true },
      description,
    ],
    columns: [
      { field: "name", title: "应用名称" },
      { field: "display_name", title: "中文名称" },
      { field: "repository", title: "镜像仓库" },
      { field: "platform", title: "架构" },
      { field: "default_mode", title: "构建方式" },
    ],
  },
  clusters: {
    endpoint: "/api/clusters",
    permission: "cluster.manage",
    fields: [
      name,
      {
        key: "kubeconfig",
        label: "kubeconfig",
        type: "textarea",
        wide: true,
        help: "仅接受静态 Token 或内嵌客户端证书，不执行凭据插件。",
      },
    ],
    columns: [
      { field: "name", title: "集群名称" },
      { field: "server", title: "API Server" },
      { field: "auth_type", title: "认证方式" },
      { field: "status", title: "连接状态" },
    ],
  },
  namespaces: {
    endpoint: "/api/namespaces",
    permission: "cluster.manage",
    detail: true,
    fields: [
      name,
      { key: "cluster_id", label: "所属集群", type: "select", required: true },
      {
        key: "tier",
        label: "级别",
        type: "select",
        options: tiers,
      },
      { key: "environment_id", label: "所属环境", type: "select" },
    ],
    columns: [
      { field: "name", title: "命名空间" },
      { field: "cluster_id", title: "集群编号" },
      { field: "tier", title: "级别" },
      { field: "environment_id", title: "环境编号" },
    ],
  },
  users: {
    endpoint: "/api/users",
    permission: "user.manage",
    fields: [
      { key: "username", label: "用户名", required: true },
      { key: "display_name", label: "显示名称" },
      { key: "email", label: "邮箱" },
      { key: "password", label: "初始密码", type: "password" },
      { key: "enabled", label: "启用", type: "boolean" },
      { key: "platform_admin", label: "平台管理员", type: "boolean" },
    ],
    columns: [
      { field: "username", title: "用户名" },
      { field: "display_name", title: "显示名称" },
      { field: "email", title: "邮箱" },
      { field: "enabled", title: "启用" },
    ],
  },
  roles: {
    endpoint: "/api/roles",
    permission: "role.manage",
    fields: [
      { key: "code", label: "角色编码", required: true },
      name,
      {
        key: "scope_type",
        label: "作用域",
        type: "select",
        options: [
          { label: "全局", value: "global" },
          { label: "项目", value: "project" },
          { label: "命名空间", value: "namespace" },
        ],
      },
      { key: "permissions", label: "权限", type: "select", multiple: true, wide: true },
      { key: "enabled", label: "启用", type: "boolean" },
      description,
    ],
    columns: [
      { field: "name", title: "角色名称" },
      { field: "code", title: "编码" },
      { field: "scope_type", title: "作用域" },
      { field: "builtin", title: "角色类型" },
    ],
  },
  bindings: {
    endpoint: "/api/bindings",
    permission: "user.manage",
    fields: [
      { key: "subject_id", label: "账号", type: "select", required: true },
      {
        key: "scope_type",
        label: "作用域",
        type: "select",
        options: [
          { label: "全局", value: "global" },
          { label: "项目", value: "project" },
          { label: "命名空间", value: "namespace" },
        ],
      },
      { key: "scope_id", label: "作用域编号", type: "number" },
      { key: "role", label: "角色", type: "select", required: true },
      { key: "note", label: "授权说明", wide: true },
    ],
    columns: [
      { field: "username", title: "账号" },
      { field: "role", title: "角色" },
      { field: "scope_type", title: "作用域" },
      { field: "scope_id", title: "授权范围" },
    ],
  },
  services: {
    endpoint: "/api/services",
    permission: "service.create",
    detail: true,
    fields: [
      name,
      { key: "project_id", label: "项目", type: "select", required: true },
      { key: "namespace_id", label: "命名空间", type: "select", required: true },
      { key: "app_id", label: "应用", type: "select", required: true },
    ],
    columns: [
      { field: "name", title: "服务名称" },
      { field: "app_name", title: "应用" },
      { field: "namespace_name", title: "命名空间" },
      { field: "mode", title: "管理方式" },
      { field: "revision", title: "配置修订" },
    ],
  },
  presets: {
    endpoint: "/api/presets",
    permission: "config.manage",
    detail: true,
    fields: [name, description],
    columns: [
      { field: "name", title: "预置名称" },
      { field: "description", title: "说明" },
      { field: "version", title: "版本" },
      { field: "updated_at", title: "更新时间" },
    ],
  },
  jobs: {
    endpoint: "/api/jobs",
    detail: true,
    fields: [],
    columns: [
      { field: "id", title: "任务编号" },
      { field: "app_name", title: "应用" },
      { field: "new_tag", title: "版本" },
      { field: "status", title: "状态" },
      { field: "created_at", title: "创建时间" },
    ],
  },
  releases: {
    endpoint: "/api/deployments",
    detail: true,
    fields: [],
    columns: [
      { field: "id", title: "发布编号" },
      { field: "service_name", title: "服务" },
      { field: "kind", title: "操作" },
      { field: "image", title: "镜像" },
      { field: "status", title: "状态" },
    ],
  },
  audit: {
    endpoint: "/api/audit",
    fields: [],
    columns: [
      { field: "created_at", title: "时间" },
      { field: "username", title: "操作人" },
      { field: "action", title: "操作" },
      { field: "target", title: "对象" },
      { field: "detail", title: "说明" },
    ],
  },
};
