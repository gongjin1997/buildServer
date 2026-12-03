import { shallowRef } from 'vue'
import { api } from '@/api/http'
import type { ResourceDefinitions } from '@/domain/environmentInfrastructure'

// The reference platform names some types differently (redis_cluster, ingress_elb …); they resolve to the registered type.
const aliases: Record<string, string> = { redis_cluster: 'redis', cce_cluster: 'cluster', ingress_elb: 'elb', iam: 'iam_endpoint' }
const builtin: Record<string, string> = { cluster: 'CCE 集群', namespace: '命名空间', image_secret: '镜像拉取 Secret' }
const definitions = shallowRef<ResourceDefinitions>()
let pending: Promise<void> | undefined

/** Display names of resource types, loaded once per page session. */
export function useResourceTypes() {
  if (!definitions.value && !pending) {
    pending = api.get<ResourceDefinitions>('/api/resource-types').then((data) => { definitions.value = data }).catch(() => { pending = undefined })
  }
  const label = (type: string) => {
    const name = aliases[type] || type
    return definitions.value?.types?.[name]?.label || builtin[name] || ''
  }
  return { definitions, label }
}
