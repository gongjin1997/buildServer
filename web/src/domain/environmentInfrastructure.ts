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
