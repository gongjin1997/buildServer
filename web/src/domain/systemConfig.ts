// Environment / unit configuration rows (GET /api/environments/{id}/system-config) and the pure rules the
// configuration page applies to them.

export type SystemConfigView = 'global' | 'control' | 'unit' | 'sensitive' | 'certificates'
export type ConfigKind = 'env' | 'file' | 'secret_env' | 'secret_file'

export interface ValueChoice { label: string; value: string }

export interface SystemConfigRow {
  id: number
  key: string
  label?: string
  description?: string
  kind: string
  category?: string
  type?: string
  secret?: boolean
  has_value?: boolean
  value?: unknown
  choices?: Array<string | ValueChoice>
  enabled?: boolean
  locked?: boolean
  referenced?: boolean
  required?: boolean
  overridden?: boolean
  source?: string
  support?: string
  groups?: string[]
  flows?: string[]
  filename?: string
  mount_path?: string
  base_version?: string | number
  version?: number
  read_only_source?: boolean
  source_url?: string
  inherits_common?: boolean
  has_common?: boolean
  /** XAC preset value offered while the key is empty; never rendered by itself. */
  preset_value?: string | null
  /** Value observed in the cluster snapshot and not confirmed yet. */
  observed?: boolean
  output_file?: string
  target_path?: string
  can_recycle?: boolean
}

/** Body of a create, update or batch item. */
export interface SystemConfigWrite {
  id?: number
  unit_id?: number
  base_version?: string | number
  key?: string
  kind?: string
  description?: string
  value?: unknown
  enabled?: boolean
  locked?: boolean
  referenced?: boolean
  inherit?: boolean
  groups?: string[]
  flows?: string[]
  filename?: string
  mount_path?: string
}

/** Editor state of one row or of a new item. */
export interface SystemConfigDraft {
  key: string
  kind: string
  description: string
  groupsText: string
  flowsText: string
  valueMode: 'keep' | 'replace'
  value: string
  enabled: boolean
  locked: boolean
  referenced: boolean
  filename: string
  mount_path: string
}

export const configCategories = [
  { value: 'runtime', label: '应用运行' },
  { value: 'structure', label: '部署结构' },
]
export const configKinds: { value: ConfigKind; label: string }[] = [
  { value: 'env', label: '环境变量' },
  { value: 'file', label: '配置文件' },
  { value: 'secret_env', label: '敏感环境变量' },
  { value: 'secret_file', label: '敏感文件' },
]
export const configStateChoices = [
  { value: 'locked', label: '管控项' }, { value: 'enabled', label: '已启用' }, { value: 'disabled', label: '未启用' },
  { value: 'pending', label: '待配置' }, { value: 'required', label: '必需项' },
  { value: 'overridden', label: '已覆盖' },
]
export const configFilterKeys = ['q', 'category', 'kind', 'flow', 'group', 'key', 'description', 'value', 'state'] as const
export type ConfigFilterKey = typeof configFilterKeys[number]
export const configTextFilters = [
  { key: 'flow', label: '业务流程类型' },
  { key: 'group', label: '分组' },
  { key: 'key', label: '键' },
  { key: 'value', label: '值' },
  { key: 'description', label: '描述' },
] as const

export const isUnitScopedView = (view: SystemConfigView) => view !== 'global' && view !== 'control'

export function kindLabel(row: SystemConfigRow) {
  if (row.category === 'structure') return '部署结构'
  return configKinds.find((item) => item.value === row.kind)?.label || '配置项'
}
export function secretRow(row: SystemConfigRow) {
  return !!row.secret || String(row.kind).startsWith('secret_')
}
/** Row status: an enabled key without a value renders nothing, so it reads as 待填写 rather than 已启用. */
export function rowState(row: SystemConfigRow): { label: string; tone: 'success' | 'warning' | 'primary' | 'info' } {
  if (!row.enabled) return row.observed ? { label: '待确认', tone: 'primary' } : { label: '未启用', tone: 'info' }
  return row.has_value ? { label: '已启用', tone: 'success' } : { label: '待填写', tone: 'warning' }
}
export function valueLabel(view: SystemConfigView, row: SystemConfigRow) {
  if (view === 'sensitive' || secretRow(row)) return row.has_value ? '已配置' : '未配置'
  if (!row.has_value) return '未配置'
  if (row.value === '') return '空字符串'
  return typeof row.value === 'object' ? JSON.stringify(row.value) : String(row.value ?? '—')
}
const sourceLabels: Record<string, string> = {
  unit: '部署单元', override: '部署单元覆盖', environment: '环境值',
  global: '环境值', default: '环境默认', locked: '环境锁定',
  preset: '环境预置', resource: '资源引用', inherited: '环境默认',
}
export function sourceLabel(row: SystemConfigRow, unitId?: number) {
  if (row.locked) return '环境锁定'
  return (row.source && sourceLabels[row.source]) || row.source || (row.overridden ? '部署单元覆盖' : unitId ? '环境默认' : '环境值')
}
export function choiceOptions(row?: SystemConfigRow): ValueChoice[] {
  return (row?.choices || []).map((choice) => typeof choice === 'string' ? { label: choice, value: choice } : choice)
}
/** The value an editor starts from: secrets and unset values start empty. */
export function initialRowValue(view: SystemConfigView, row: SystemConfigRow): string {
  if (view === 'sensitive' || secretRow(row) || !row.has_value || row.value == null) return ''
  if (typeof row.value === 'object') return JSON.stringify(row.value)
  return String(row.value)
}
export function splitList(raw: string): string[] {
  return raw.split(/[,，、\s]+/).map((s) => s.trim()).filter(Boolean)
}
export const versionFor = (row: SystemConfigRow) => row.base_version ?? row.version
export const unitSecretOverride = (row: SystemConfigRow) => row.source === '部署单元' || row.source === 'unit'
export const isFileKind = (kind?: string) => kind === 'file' || kind === 'secret_file'

export function blankDraft(kind = 'env', locked = false, key = ''): SystemConfigDraft {
  return {
    key, kind, description: '', groupsText: '', flowsText: '', valueMode: 'replace', value: '',
    enabled: true, locked, referenced: false, filename: '', mount_path: '',
  }
}
export function rowDraft(view: SystemConfigView, row: SystemConfigRow): SystemConfigDraft {
  return {
    ...blankDraft(row.kind, !!row.locked, row.key),
    valueMode: 'keep', value: initialRowValue(view, row), enabled: !!row.enabled, referenced: !!row.referenced,
    description: row.description || '', groupsText: (row.groups || []).join('、'), flowsText: (row.flows || []).join('、'),
  }
}
