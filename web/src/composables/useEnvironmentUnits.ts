import { computed, onScopeDispose, shallowRef, watch } from 'vue'
import { api } from '@/api/http'
import type { CatalogUnit, EnvironmentUnitCatalog } from '@/api/models'
import { errorMessage } from '@/domain/format'

export type { EnvironmentUnitCatalog } from '@/api/models'

export interface UnitOption { value: number; label: string; appId: number; projectId: number }
export interface AppOption { value: number; label: string }

// The deployment units of one environment with their projects, applications, namespaces and bindable resources.
// An undefined environment id clears the catalog without a request.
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
      loading.value = false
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

  const units = computed<CatalogUnit[]>(() => catalog.value?.units || [])
  /** "project / app / unit / namespace" labels for unit pickers. */
  const unitOptions = computed<UnitOption[]>(() => units.value.map((unit) => {
    const c = catalog.value
    const app = c?.apps.find((item) => item.id === unit.app_id)
    const project = c?.projects.find((item) => item.id === unit.project_id)
    const namespace = c?.namespaces.find((item) => item.id === unit.namespace_id)
    const path = [project?.name, app?.name, unit.name, unit.namespace_name || namespace?.name].filter(Boolean)
    return { value: unit.id, label: path.join(' / '), appId: unit.app_id, projectId: unit.project_id }
  }))
  /** Applications that have at least one unit in the environment. */
  const appOptions = computed<AppOption[]>(() => (catalog.value?.apps || [])
    .filter((app) => units.value.some((unit) => unit.app_id === app.id))
    .map((app) => ({
      value: app.id,
      label: [catalog.value?.projects.find((project) => project.id === app.project_id)?.name, app.name].filter(Boolean).join(' / '),
    })))
  return { catalog, units, unitOptions, appOptions, loading, error, reload }
}
