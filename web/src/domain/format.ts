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
  disconnected: "未连接",
  approved: "已批准",
  ready: "已就绪",
  completed: "已完成",
  draft: "草稿",
  deploy: "部署发布",
  rollback: "回滚发布",
  restart: "重新发布",
  adopt: "接管发布",
  create: "新增",
  update: "更新",
  delete: "删除",
  keep: "保持",
  skip: "跳过",
  unchanged: "无变更",
  replace: "替换",
  reuse: "复用",
  import: "导入",
};
export function formatBytes(bytes: number | null | undefined): string {
  if (bytes == null || !Number.isFinite(bytes) || bytes < 0) return "—";
  if (bytes < 1024) return `${bytes} 字节`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = bytes / 1024;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx++;
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[idx]}`;
}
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
  if (["status", "scope_type", "level", "kind", "tier", "mode", "action", "decision"].includes(field))
    return labels[String(value)] || String(value);
  return String(value);
}

export interface ErrorDetails {
  message: string
  code: string
  requestId: string
  hint: string
}

const errorHints: Record<string, string> = {
  REGISTRY_TIMEOUT: '请检查环境固定仓库版本的协议（HTTP/HTTPS）、网络连通性，并在「基础设施」或「环境 → 预制资源」核对连接版本。',
  DOCKER_TLS: '请核对宿主机 /etc/docker/certs.d 证书或 /etc/docker/daemon.json 的 insecure-registries 配置。',
  REGISTRY_AUTH_ENDPOINT: '跳过证书校验时仅允许访问同源认证地址，请改用 HTTPS CA 证书或核对仓库认证配置。',
  REVISION_CONFLICT: '数据已在其他页面更新，请刷新后重试。',
  RELEASE_BUSY: '同一服务或目标存在进行中的发布任务，请等待其结束后再提交。',
  CLIENT_TIMEOUT: '请求等待超时，请检查后端服务或目标集群/仓库响应。',
  NETWORK_ERROR: '无法连接到平台服务，请检查网络或服务状态。',
}

export function extractError(error: unknown, fallback = '操作失败'): ErrorDetails {
  if (error instanceof Error) {
    const code = 'code' in error && typeof error.code === 'string' ? error.code : ''
    const requestId = 'requestId' in error && typeof error.requestId === 'string' ? error.requestId : ''
    const message = error.message.replace(/^Error:\s*/i, '').trim() || fallback
    return { message, code, requestId, hint: errorHints[code] || '' }
  }
  const text = typeof error === 'string' ? error.replace(/^Error:\s*/i, '').trim() : ''
  return { message: text || fallback, code: '', requestId: '', hint: '' }
}

export function errorMessage(error: unknown, fallback = '操作失败'): string {
  return extractError(error, fallback).message
}

export function requestErrorText(error: unknown, fallback: string): string {
  const { message, requestId } = extractError(error, fallback)
  return requestId ? `${message}（请求编号 ${requestId}）` : message
}

/** 应用选项与列表统一显示为「名称（中文名称）」；未配置中文名称时只显示名称。 */
export function appLabel(row: { name?: unknown; display_name?: unknown } | null | undefined): string {
  const name = String(row?.name ?? '')
  const display = String(row?.display_name ?? '').trim()
  return display ? `${name}（${display}）` : name
}
