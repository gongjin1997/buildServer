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
  version_available?: boolean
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
    base_version: data.version, selections: { ...data.selections }, refresh_versions: {},
    target_organization: data.items.find(item => item.key === 'swr')?.target_organization || '',
    entries: data.entries.map(entry => ({
      key: entry.key, description: entry.description, secret: !!entry.secret,
      ...(entry.secret ? { keep: !!entry.has_value } : { value: entry.value }),
    })),
  }
}

export interface ResourceTypeDefinition {
  label: string
  attributes: Record<string, { label: string; required?: boolean }>
}

export function registrationFields(definition?: ResourceTypeDefinition) {
  return Object.values(definition?.attributes || {}).filter(field => field.required).map(field => field.label).join('、')
}

/** A ledger row: a registered instance, or a resource item that has no instance yet (`slot_key`). */
export interface LedgerRow {
  name?: string
  type?: string
  type_label?: string
  slot_key?: string
  selected_id?: number
  readiness?: ReadinessItem
  requirement_keys?: string[]
  check_status?: string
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
