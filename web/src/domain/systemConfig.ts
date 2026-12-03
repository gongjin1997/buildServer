// Environment / unit configuration rows (GET /api/environments/{id}/system-config) and the pure rules the
// configuration page applies to them.

export type SystemConfigView = 'global' | 'unit' | 'sensitive' | 'certificates'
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
  /** Preset value offered while the key is empty; never rendered by itself. */
  preset_value?: string | null
  /** Value observed in the cluster snapshot and not confirmed yet. */
  observed?: boolean
  output_file?: string
  target_path?: string
  can_recycle?: boolean
  /** 全局配置: the values projects set for this key in the environment (项目值); secret values are not sent. */
  project_values?: ProjectConfigValue[]
}

/** A project's own value of a global key (项目值), which wins over the environment value for that project's units. */
export interface ProjectConfigValue {
  project_id: number
  project_name: string
  enabled: boolean
  has_value: boolean
  secret?: boolean
  value?: unknown
}
/** Extra figures of a configuration page: rows the list leaves out unless asked for. */
export interface SystemConfigPageExtras {
  /** Unit views: read-only 集群快照 rows, shown with snapshot=1. */
  snapshot_count?: number
  /** 全局配置: preset keys nobody filled in, shown with unset=1 (or any search, state or key filter). */
  unset_count?: number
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
  referenced?: boolean
  inherit?: boolean
  groups?: string[]
  flows?: string[]
  filename?: string
  mount_path?: string
}

/** Editor state of one row of the list. */
export interface SystemConfigDraft {
  description: string
  groupsText: string
  valueMode: 'keep' | 'replace'
  value: string
  enabled: boolean
  referenced: boolean
}

/** One line of the add panel: a configuration item to create. `id` only tells the lines apart. */
export interface SystemConfigNewItem {
  id: number
  key: string
  kind: string
  value: string
  description: string
  groupsText: string
  filename: string
  mount_path: string
  /** Why the item was not saved; it stays in the panel until it is. */
  error?: string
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
/** Status filter of the lists. 已覆盖 and 必需项 only mean something for a deployment unit's rows. */
export const configStateChoices: ReadonlyArray<{ value: string; label: string; unit?: boolean; global?: boolean }> = [
  { value: 'pending', label: '待填写' }, { value: 'enabled', label: '已启用' }, { value: 'disabled', label: '未启用' },
  { value: 'project', label: '按项目取值', global: true },
  { value: 'overridden', label: '已覆盖', unit: true }, { value: 'required', label: '必需项', unit: true },
]
// snapshot / unset bring back the rows a list leaves out by default (集群快照 rows of a unit, unfilled preset keys).
export const configFilterKeys = ['q', 'category', 'kind', 'flow', 'group', 'key', 'description', 'value', 'state', 'snapshot', 'unset'] as const
export type ConfigFilterKey = typeof configFilterKeys[number]
/**
 * Conditions the filter row has no field for. Links from other pages set them (a key to fill in, the structure
 * parameters of a unit); the list shows each one as a tag that removes it.
 */
export const configLinkedFilters: ReadonlyArray<{ key: ConfigFilterKey; label: string }> = [
  { key: 'key', label: '配置键' },
  { key: 'category', label: '配置分类' },
  { key: 'kind', label: '类型' },
  { key: 'group', label: '分组' },
  { key: 'flow', label: '业务流程类型' },
  { key: 'description', label: '描述' },
  { key: 'value', label: '值' },
]
/** How a linked condition reads on its tag. */
export function linkedFilterValue(key: ConfigFilterKey, value: string) {
  const named: ReadonlyArray<{ value: string; label: string }> = key === 'category' ? configCategories : key === 'kind' ? configKinds : []
  return named.find((item) => item.value === value)?.label || value
}

export const isUnitScopedView = (view: SystemConfigView) => view !== 'global'

export function kindLabel(row: SystemConfigRow) {
  if (row.category === 'structure') return '部署结构'
  return configKinds.find((item) => item.value === row.kind)?.label || '配置项'
}
export function secretRow(row: SystemConfigRow) {
  return !!row.secret || String(row.kind).startsWith('secret_')
}
/** Row status: an enabled key without a value renders nothing, so it reads as 待填写 rather than 已启用. */
export function rowState(row: SystemConfigRow): { label: string; tone: 'success' | 'warning' | 'primary' | 'info' } {
  if (row.observed && !row.enabled) return { label: '待确认', tone: 'primary' }
  // Projects set their own value and the environment has none in use: units take their project's value.
  if (row.project_values?.length && !(row.enabled && row.has_value)) return { label: '按项目取值', tone: 'primary' }
  if (!row.enabled) return { label: '未启用', tone: 'info' }
  return row.has_value ? { label: '已启用', tone: 'success' } : { label: '待填写', tone: 'warning' }
}
/** How the project values of a global row read: 项目名 值, secrets and unset values by their state. */
export function projectValuesLabel(row: SystemConfigRow) {
  return (row.project_values || []).map((item) => item.project_name + '：' + (
    !item.has_value ? '未填写' : item.secret ? '已配置' : item.value === '' ? '空字符串'
      : typeof item.value === 'object' ? JSON.stringify(item.value) : String(item.value ?? '—')
  ) + (item.enabled ? '' : '（未启用）')).join('；')
}
export function valueLabel(view: SystemConfigView, row: SystemConfigRow) {
  if (view === 'sensitive' || secretRow(row)) return row.has_value ? '已配置' : '未配置'
  if (!row.has_value) return '未配置'
  if (row.value === '') return '空字符串'
  return typeof row.value === 'object' ? JSON.stringify(row.value) : String(row.value ?? '—')
}
const sourceLabels: Record<string, string> = {
  unit: '部署单元', override: '部署单元覆盖', environment: '环境值',
  global: '环境值', default: '环境默认',
  preset: '环境预置', resource: '资源引用', inherited: '环境默认',
}
export function sourceLabel(row: SystemConfigRow, unitId?: number) {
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

export function rowDraft(view: SystemConfigView, row: SystemConfigRow): SystemConfigDraft {
  return {
    description: row.description || '', groupsText: (row.groups || []).join('、'), valueMode: 'keep',
    value: initialRowValue(view, row), enabled: !!row.enabled, referenced: !!row.referenced,
  }
}
export function newItem(id: number, kind = 'env', key = ''): SystemConfigNewItem {
  return { id, key, kind, value: '', description: '', groupsText: '', filename: '', mount_path: '' }
}
/** A new item copied from a row: its value, description, groups and file settings under the row's key plus _COPY. */
export function copiedItem(id: number, row: SystemConfigRow): SystemConfigNewItem {
  const value = row.has_value && row.value != null ? row.value : ''
  return {
    ...newItem(id, row.kind, row.key + '_COPY'),
    value: typeof value === 'object' ? JSON.stringify(value) : String(value),
    description: row.description || '', groupsText: (row.groups || []).join('、'),
    filename: row.filename || '', mount_path: row.mount_path || '',
  }
}
/** A line the user never typed into; saving skips it. */
export const untouchedItem = (item: SystemConfigNewItem) =>
  ![item.key, item.value, item.description, item.groupsText, item.filename, item.mount_path].some((text) => text.trim())
/** Same rule as the server: a letter or underscore first, then letters, digits, `_`, `.` or `-`, 128 at most. */
export const configKeyPattern = /^[A-Za-z_][A-Za-z0-9_.-]{0,127}$/
