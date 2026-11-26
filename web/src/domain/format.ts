const labels: Record<string, string> = {
  active: "进行中",
  queued: "排队中",
  running: "执行中",
  uploading: "上传中",
  waiting: "待下发",
  deploying: "已创建发布单",
  skipped: "已跳过",
  success: "成功",
  failed: "失败",
  pending_approval: "待审批",
  applying: "下发中",
  verifying: "检查就绪",
  unknown: "结果待核对",
  cancelled: "已取消",
  rejected: "已拒绝",
  default: "默认",
  global: "环境全局",
  service: "服务",
  platform: "平台",
  project: "项目",
  environment: "环境",
  namespace: "命名空间",
  dev: "开发",
  test: "测试",
  staging: "历史级别（预生产）",
  prod: "生产",
  managed: "托管",
  image_only: "纳管",
  full: "全量",
  incremental: "累加",
  env: "环境变量",
  secret_env: "敏感变量",
  files: "配置文件",
  secret_files: "敏感文件",
  unverified: "未验证",
  connected: "已连接",
};
export function formatValue(field: string, value: unknown): string {
  if (field === "default_mode") return value === "full" ? "全量构建" : value && value !== "incremental" ? String(value) : "累加构建";
  if (value === null || value === undefined || value === "") return "—";
  if (typeof value === "boolean") return value ? "是" : "否";
  if (field.endsWith("_at") || field === "not_after") {
    const date = new Date(String(value));
    return Number.isFinite(date.getTime())
      ? new Intl.DateTimeFormat("zh-CN", {
          timeZone: "Asia/Shanghai",
          year: "numeric",
          month: "2-digit",
          day: "2-digit",
          hour: "2-digit",
          minute: "2-digit",
        }).format(date)
      : "—";
  }
  if(field === "scope_type" && value === "global")return "全局";
  if (["status", "scope_type", "level", "kind", "tier", "mode"].includes(field))
    return labels[String(value)] || String(value);
  return String(value);
}

export function requestErrorText(error: unknown, fallback: string): string {
  if (!(error instanceof Error)) return fallback
  const id = 'requestId' in error && typeof error.requestId === 'string' ? error.requestId : ''
  return id ? `${error.message}（请求编号 ${id}）` : error.message
}
