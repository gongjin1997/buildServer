import type { EnvironmentRequestWrite, RequestParameter } from '@/api/generated'
import type { ReadinessItem } from '@/components/EnvironmentReadiness.vue'

export interface ResourceCandidate { id: number; name: string; version?: number | string; cluster_id?: number; cluster_name?: string }
export interface EnvironmentRequirement {
  key: string
  type: string
  label: string
  required: boolean
  status: string
  target?: ResourceCandidate | null
  selected_id?: number
  target_organization?: string
  options: ResourceCandidate[]
}
export interface EnvironmentSlot extends Omit<EnvironmentRequirement, 'options'> {
  id: number
  source: string
  candidates: ResourceCandidate[]
  readiness: ReadinessItem
}
export interface ResourceRequestState {
  version: number
  entries: (RequestParameter & { has_value?: boolean })[]
  selections: Record<string, number>
  items: EnvironmentRequirement[]
}

export function editableRequest(data: ResourceRequestState): EnvironmentRequestWrite {
  return {
    base_version: data.version, selections: { ...data.selections },
    target_organization: data.items.find(item => item.key === 'swr')?.target_organization || '',
    entries: data.entries.map(entry => ({
      key: entry.key, description: entry.description, secret: !!entry.secret,
      ...(entry.secret ? { keep: !!entry.has_value } : { value: entry.value }),
    })),
  }
}

export interface ResourceTypeDefinition {
  label: string
  attributes: Record<string, { label: string; required?: boolean; secret?: boolean; type?: string }>
  /** No longer offered for new resources or resource items; existing ones still show. */
  retired?: boolean
}

/** The resource types offered for new resources and items: retired ones are left out, except the one in use. */
export function offeredTypes<T extends object>(types: Record<string, T>, keep?: string): [string, T][] {
  return Object.entries(types).filter(([key, definition]) => !(definition as { retired?: boolean } | undefined)?.retired || key === keep)
}

export function registrationFields(definition?: ResourceTypeDefinition) {
  return Object.values(definition?.attributes || {}).filter(field => field.required).map(field => field.label).join('、')
}

/** A ledger row: a registered instance, or a resource item that has no instance yet (`slot_key`). */
export interface LedgerRow {
  id?: number | string
  name?: string
  type?: string
  type_label?: string
  slot_key?: string
  /** A resource item's KEY; on an instance, the KEYs of the items it serves (`slot_names`). */
  slot_name?: string
  slot_names?: string[]
  /** What a cluster or namespace item is linked to. */
  target_name?: string
  selected_id?: number
  readiness?: ReadinessItem
  requirement_keys?: string[]
  required?: boolean
  check_status?: string
  /** 状态: pending (待创建), registered (已登记) or linked (已关联). */
  state?: 'pending' | 'registered' | 'linked'
  /** 检测结果: untested, success or failed. */
  check?: 'untested' | 'success' | 'failed'
  source?: string
  /** 添加方式. */
  source_label?: string
  /** Labels of required attributes the resource has no value for yet. */
  missing?: string[]
  created_at?: string
  created_by_name?: string
  updated_at?: string
  updated_by_name?: string
}
/** A registered resource as the ledger lists it, with where it is used. */
export interface LedgerResource extends LedgerRow {
  scope_type?: string
  scope_id?: number
  scope_name?: string
  description?: string
  attributes?: Record<string, unknown>
  bound_apps?: { project_id: number; project_name: string; app_id: number; app_name: string }[]
  bound_services?: { id: number; name: string; project_id: number; project_name: string; app_id: number; app_name: string }[]
  version?: number
}
export type LedgerFilterOption = { value: string; label: string }
/** 状态 of the 资源台账, in the reference platform's words. */
export const ledgerStates: LedgerFilterOption[] = [
  { value: 'pending', label: '待创建' }, { value: 'registered', label: '已登记' }, { value: 'linked', label: '已关联' },
]
/** 检测结果 of the 资源台账. */
export const ledgerChecks: LedgerFilterOption[] = [
  { value: 'untested', label: '未检测' }, { value: 'success', label: '检测通过' }, { value: 'failed', label: '检测失败' },
]
/** 添加方式: the sources of resource items (presets) and of registered resources. */
export const ledgerSources = ['平台预置', '环境预置', '环境自定义', '手工录入', '部署架构', '集群快照', 'Excel 导入', '导入']
/** The 状态 tag of a ledger row. An optional item without an instance is 待创建 too, without the warning colour. */
export function ledgerStateTag(row: LedgerRow): SlotState {
  if (row.state === 'linked') return { label: row.type === 'image_secret' ? '已准备' : '已关联', tone: 'primary' }
  if (row.state === 'registered') return { label: '已登记', tone: 'info' }
  if (row.readiness?.status === 'unsupported') return { label: '暂不支持', tone: 'info' }
  return { label: '待创建', tone: row.slot_key && !row.required ? 'info' : 'warning' }
}
/** The 检测结果 tag of a ledger row. */
export function ledgerCheckTag(row: LedgerRow): SlotState {
  if (row.check === 'failed') return { label: '检测失败', tone: 'danger' }
  if (row.check === 'success') return { label: '检测通过', tone: 'success' }
  return { label: '未检测', tone: 'info' }
}
export interface SlotState { label: string; tone: 'success' | 'primary' | 'warning' | 'info' | 'danger' }
/** The one status of a resource item, shared by its ledger row and its editor. */
export function slotState(slot: { type: string; selected_id?: number; readiness: ReadinessItem }): SlotState {
  const r = slot.readiness
  if (r.check_status === 'failed') return { label: '检测失败', tone: 'danger' }
  if (r.status === 'unsupported') return { label: '暂不支持', tone: 'info' }
  if (r.status === 'configured') {
    if (r.check_status === 'success') return { label: '检测通过', tone: 'success' }
    return slot.type === 'image_secret' ? { label: '已准备', tone: 'success' } : { label: '已关联', tone: 'primary' }
  }
  if (!r.required && !slot.selected_id) return { label: '按需', tone: 'info' }
  return { label: slot.type === 'image_secret' ? '待准备' : '待关联', tone: 'warning' }
}

export interface InfrastructureKey {
  key_name: string
  source_fields: string
  output_file: string
  description: string
  sensitive: boolean
}
export interface ResourceDefinitions {
  types: Record<string, ResourceTypeDefinition>
  config_keys: Record<string, InfrastructureKey[]>
}
