import type { LiveSettingsView } from '@/api/generated'

export type SettingsSection = 'general' | 'build' | 'security'
export type SettingsFilter = SettingsSection | 'all'
export type SettingValue = string | number | boolean | undefined

export const settingsSections: ReadonlyArray<{ key: SettingsSection; title: string }> = [
  { key: 'general', title: '通用设置' },
  { key: 'build', title: '构建配置' },
  { key: 'security', title: '安全策略' },
]

type NumberField = {
  kind: 'number'
  min: number
  max: number
  unit: string
  presets?: number[]
}
export type SettingField = {
  section: SettingsSection
  key: string
  label: string
  help: string
} & (NumberField | { kind: 'text'; maxlength: number } | { kind: 'switch' } | { kind: 'password' })

export const settingsFields: readonly SettingField[] = [
  { section: 'general', key: 'site_name', label: '平台名称', kind: 'text', maxlength: 60,
    help: '显示在登录页、侧边栏和浏览器标签页。' },
  { section: 'general', key: 'deploy_enabled', label: '应用发布', kind: 'switch',
    help: '关闭后隐藏发布与审批入口，并取消尚未下发的发布任务。' },
  { section: 'build', key: 'max_concurrent', label: '最大并发', kind: 'number', min: 1, max: 20, unit: '个任务', presets: [1, 2, 4, 8],
    help: '同时执行的构建任务数。同一目标镜像仓库的任务串行执行。' },
  { section: 'build', key: 'max_upload_mb', label: '上传上限', kind: 'number', min: 1, max: 102400, unit: 'MiB', presets: [512, 1024, 2048, 5120, 10240],
    help: '单个 JAR 或 ZIP 构建制品可上传的最大容量。' },
  { section: 'build', key: 'timeout_seconds', label: '构建超时', kind: 'number', min: 30, max: 86400, unit: '秒', presets: [600, 1800, 3600, 7200],
    help: '超过时限仍未完成的构建任务将终止，并标记为失败。' },
  { section: 'security', key: 'password_min_length', label: '密码最少长度', kind: 'number', min: 10, max: 128, unit: '位', presets: [10, 12, 16],
    help: '新密码还须同时包含字母和数字。' },
  { section: 'security', key: 'initial_password_hours', label: '初始密码有效期', kind: 'number', min: 1, max: 720, unit: '小时', presets: [24, 72, 168],
    help: '新建、导入或重置账号后，超过此期限未改密需由管理员再次重置。' },
  { section: 'security', key: 'initial_password', label: '默认初始密码', kind: 'password',
    help: '用于新建和批量导入普通账号，首次登录须修改。' },
  { section: 'security', key: 'session_hours', label: '会话有效期', kind: 'number', min: 1, max: 720, unit: '小时', presets: [4, 8, 24, 168],
    help: '普通登录会话的有效时间。调整后对新登录生效。' },
  { section: 'security', key: 'remember_hours', label: '记住登录有效期', kind: 'number', min: 1, max: 720, unit: '小时', presets: [24, 168, 720],
    help: '勾选“记住登录”后的有效时间，至少与普通会话一样长。' },
  { section: 'security', key: 'max_login_failures', label: '登录失败次数', kind: 'number', min: 3, max: 20, unit: '次',
    help: '同一账号在同一来源连续登录失败达到此次数时锁定。' },
  { section: 'security', key: 'lock_minutes', label: '锁定时长', kind: 'number', min: 1, max: 1440, unit: '分钟',
    help: '触发登录锁定后，再次尝试前需要等待的时间。' },
]

export function settingValue(settings: LiveSettingsView, field: SettingField): SettingValue {
  if (field.kind === 'password') return ''
  const value = (settings[field.section] as Record<string, unknown>)[field.key]
  if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') return value
}

export function formatSettingNumber(value: number, unit: string) {
  if (unit === 'MiB' && value % 1024 === 0) return `${value / 1024} GiB`
  if (unit === '秒' && value % 3600 === 0) return `${value / 3600} 小时`
  if (unit === '秒' && value % 60 === 0) return `${value / 60} 分钟`
  if (unit === '小时' && value % 24 === 0) return `${value / 24} 天`
  return `${value} ${unit}`
}

export function settingDisplay(settings: LiveSettingsView, field: SettingField): {
  text: string; tone?: 'success' | 'info' | 'warning'
} {
  if (field.kind === 'password') {
    if (settings.security.initial_password_usable) return { text: '已设置', tone: 'success' }
    if (settings.security.initial_password_set) return { text: '不可用', tone: 'warning' }
    return { text: '未设置', tone: 'info' }
  }
  const value = settingValue(settings, field)
  if (value === undefined) return { text: '—' }
  if (field.kind === 'switch') return value ? { text: '已启用', tone: 'success' } : { text: '已关闭', tone: 'info' }
  if (field.kind === 'number' && typeof value === 'number') return { text: formatSettingNumber(value, field.unit) }
  return { text: String(value) }
}
