import { onScopeDispose, shallowRef, watch } from 'vue'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import { errorMessage } from '@/domain/format'

// The deployment units of one environment with their projects, applications, namespaces and bindable resources.
export interface EnvironmentUnitCatalog {
  projects: Row[]
  apps: Row[]
  units: Row[]
  namespaces: Row[]
  project_namespaces: Row[]
  resources: Row[]
}

export function useEnvironmentUnits(environmentId: () => number | undefined) {
  const catalog = shallowRef<EnvironmentUnitCatalog>()
  const loading = shallowRef(false)
  const error = shallowRef('')
  let controller: AbortController | undefined
  onScopeDispose(() => controller?.abort())
  async function reload() {
    controller?.abort()
    const id = environmentId()
    if (!id) {
      catalog.value = undefined
      return
    }
    const current = new AbortController()
    controller = current
    loading.value = true
    error.value = ''
    try {
      const value = await api.get<EnvironmentUnitCatalog>('/api/environments/' + id + '/app-bindings', {}, current.signal)
      if (!current.signal.aborted) catalog.value = value
    } catch (e) {
      if (!current.signal.aborted) error.value = errorMessage(e, '部署单元加载失败')
    } finally {
      if (!current.signal.aborted) loading.value = false
    }
  }
  watch(environmentId, (next, previous) => {
    if (next !== previous) catalog.value = undefined
    void reload()
  }, { immediate: true })
  return { catalog, loading, error, reload }
}
