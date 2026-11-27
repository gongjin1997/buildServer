import { defineStore, getActivePinia } from 'pinia'
import { ref } from 'vue'
import { api } from '@/api/http'
import type { Row } from '@/api/types'

export interface WorkspaceContextData {
  projects: Row[]
  apps: Row[]
  environments: Row[]
  namespaces: Row[]
  services: Row[]
  project_namespaces: Row[]
}

function emptyWorkspace(): WorkspaceContextData {
  return {
    projects: [],
    apps: [],
    environments: [],
    namespaces: [],
    services: [],
    project_namespaces: [],
  }
}

const TTL_MS = 30_000

export const useWorkspaceStore = defineStore('swr-v4-workspace', () => {
  const data = ref<WorkspaceContextData>(emptyWorkspace())
  const error = ref('')
  const loading = ref(false)
  let loadedAt = 0
  let inflight: Promise<WorkspaceContextData> | undefined
  let controller: AbortController | undefined
  let generation = 0

  async function load(force = false): Promise<WorkspaceContextData> {
    if (!force && loadedAt > 0 && Date.now() - loadedAt < TTL_MS && !error.value) {
      return data.value
    }
    if (!force && inflight) {
      return inflight
    }
    controller?.abort()
    const current = new AbortController()
    controller = current
    const gen = ++generation
    loading.value = true
    error.value = ''
    const promise = api
      .get<WorkspaceContextData>('/api/workspace/context', {}, current.signal)
      .then((result) => {
        if (gen === generation && !current.signal.aborted) {
          data.value = result
          loadedAt = Date.now()
        }
        return data.value
      })
      .catch((e) => {
        if (gen === generation && !current.signal.aborted) {
          error.value = e instanceof Error ? e.message : '关联数据加载失败'
        }
        return data.value
      })
      .finally(() => {
        if (gen === generation) {
          loading.value = false
          inflight = undefined
        }
      })
    inflight = promise
    return promise
  }

  function invalidate() {
    loadedAt = 0
  }

  function reset() {
    generation++
    controller?.abort()
    controller = undefined
    inflight = undefined
    loadedAt = 0
    loading.value = false
    error.value = ''
    data.value = emptyWorkspace()
  }

  return { data, error, loading, load, ensure: () => load(false), invalidate, reset }
})

export function invalidateWorkspace() {
  if (getActivePinia()) useWorkspaceStore().invalidate()
}
