import { computed, onScopeDispose, shallowRef } from 'vue'
import { api } from '@/api/http'
import { workloadIdentity, type ImportPreview } from '@/domain/serviceOnboarding'

export function useWorkloadImport() {
  const source = shallowRef<'cluster' | 'yaml'>('cluster')
  const yaml = shallowRef('')
  const importPreview = shallowRef<ImportPreview>()
  const workloadKey = shallowRef('')
  const container = shallowRef('')
  const workload = computed(() => importPreview.value?.items.find(item => workloadIdentity(item) === workloadKey.value))
  const selectedContainer = computed(() => workload.value?.containers.find(item => item.name === container.value))
  let controller: AbortController | undefined
  const importSource = () => ({ source: source.value === 'cluster' ? 'cluster' : yaml.value.trim() })

  function clear() {
    controller?.abort()
    importPreview.value = undefined
    workloadKey.value = container.value = ''
  }
  function chooseWorkload(key: string) {
    workloadKey.value = key
    const containers = workload.value?.containers ?? []
    container.value = containers.length === 1 ? containers[0].name : ''
  }
  async function analyze(namespaceId: number) {
    controller?.abort()
    const current = new AbortController()
    controller = current
    try {
      const result = await api.post<ImportPreview>(`/api/namespaces/${namespaceId}/imports/analyze`, importSource(), undefined, current.signal)
      if (current.signal.aborted) return false
      const previous = container.value
      importPreview.value = result
      if (!result.items.length) throw new Error('没有找到 Deployment 或 DaemonSet。请检查命名空间或更换工作负载来源。')
      const found = workload.value ?? (result.items.length === 1 ? result.items[0] : undefined)
      chooseWorkload(found ? workloadIdentity(found) : '')
      if (found?.containers.some(item => item.name === previous)) container.value = previous
      return true
    } catch (reason) {
      if (current.signal.aborted) return false
      throw reason
    }
  }
  onScopeDispose(() => controller?.abort())
  return { source, yaml, importPreview, workloadKey, container, workload, selectedContainer, chooseWorkload, clear, analyze, importSource }
}
