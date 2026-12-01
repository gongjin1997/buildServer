import type { Session } from '@/api/types'
import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api, cancelRequests } from '@/api/http'
import { useWorkspaceStore } from './workspace'
import { useInboxStore } from './inbox'
export const useSession = defineStore('swr-v4-session', () => {
  const user = ref<Session | null>(null), loaded = ref(false)
  const platformAdmin = computed(() => user.value?.platform_admin === true)
  const siteName = ref('SWR 镜像构建平台')
  const version = ref('')
  async function loadBrand() {
    const v = await api.get<{ site_name: string; version?: string }>('/api/auth/config')
    if (v.site_name) siteName.value = v.site_name
    if (v.version) version.value = v.version
  }
  let generation = 0
  function apply(value: Session) {
    if (value.site_name) siteName.value = value.site_name
    if (value.version) version.value = value.version
    user.value = value
    loaded.value = true
  }
  async function load() { const g = ++generation; const value = await api.get<Session>('/api/auth/me'); if (g === generation) apply(value); return value }
  async function login(values: unknown) { const g = ++generation; const value = await api.post<Session>('/api/auth/login', values); if (g === generation) apply(value); return value }
  function clear() { generation++; cancelRequests(); user.value = null; loaded.value = false; useWorkspaceStore().reset(); useInboxStore().reset() }
  async function logout() { await api.post('/api/auth/logout'); clear() }
  const can = (...codes: string[]) => codes.some(c => user.value?.permissions.includes(c))
  const global = (code: string) => !!user.value?.global_permissions.includes(code)
  function scoped(scope: 'project' | 'namespace', id: number, code: string) {
    const item = (scope === 'project' ? user.value?.projects : user.value?.namespaces)?.find(s => s.id === id)
    // Namespace permissions in the session already include effective global and production grants.
    if (scope === 'namespace' && user.value?.production_guards) return !!item?.perms.includes(code)
    return global(code) || !!item?.perms.includes(code)
  }
  function environment(id: number | null | undefined, code: string, tier?: string) {
    const guard = user.value?.production_guards?.[code]
    const production = tier === 'prod' || (!!id && user.value?.production_environments?.includes(id))
    return global(code) && (!production || !guard || global(guard))
  }
  return { platformAdmin, siteName, version, loadBrand, user, loaded, apply, load, login, clear, logout, can, global, scoped, environment }
})
