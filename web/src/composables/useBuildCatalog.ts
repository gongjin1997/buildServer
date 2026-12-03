import { computed, onScopeDispose, shallowRef } from 'vue'
import { useRoute } from 'vue-router'
import { api, request } from '@/api/http'
import type { BuildEnvironment, BuildTarget, BuildTargets, BuildVersionCatalog } from '@/api/generated'
import type { AppRecord, NamedRecord } from '@/api/models'
import type { PageResult, Query } from '@/api/types'
import { buildSelectionId } from '@/domain/build'
import { safeStorage } from '@/domain/storage'
import { requestErrorText } from '@/domain/format'
import { useSession } from '@/stores/session'

interface CatalogHooks {
  busy(): boolean
  changeApplication(): void
  changeTarget(): void
  checkFiles(): void
}

export function useBuildCatalog(hooks: CatalogHooks) {
  const route = useRoute()
  const session = useSession()
  const routeProjectId = computed(() => buildSelectionId(route.query.project_id))
  const routeAppId = computed(() => buildSelectionId(route.query.app_id) ?? buildSelectionId(route.query.app))
  const routeEnvironmentId = computed(() => buildSelectionId(route.query.environment_id))
  const projectId = shallowRef<number>()
  const appId = shallowRef<number>()
  const projects = shallowRef<NamedRecord[]>([])
  const apps = shallowRef<AppRecord[]>([])
  const app = computed(() => apps.value.find(row => row.id === appId.value))
  const erp = computed(() => app.value?.build_profile === 'erp')
  const environmentId = shallowRef<number>()
  const environments = shallowRef<BuildEnvironment[]>([])
  const environment = computed(() => environments.value.find(row => row.id === environmentId.value))
  const scopeEdited = shallowRef(false)
  const catalogError = shallowRef('')
  const loadingProjects = shallowRef(false)
  const loadingApps = shallowRef(false)
  const versionPlan = shallowRef<BuildVersionCatalog>()
  const baselineTags = computed(() => erp.value
    ? (versionPlan.value?.base_candidates ?? []).map(candidate => candidate.tag)
    : versionPlan.value?.tags ?? [])
  const versionsLoading = shallowRef(false)
  const versionsError = shallowRef('')
  const refreshing = computed(() => loadingProjects.value || loadingApps.value || versionsLoading.value)
  const registryOptions=shallowRef<BuildTarget[]>([])
  const targetKey=shallowRef('')
  const optionKey=(row: BuildTarget) => String(row.id)+'/'+String(row.organization)
  const registryTarget=computed(()=>registryOptions.value.find(r=>optionKey(r)===targetKey.value))
  // What the server found when it looked for the organization holding the app's image (ERP builds); cleared when the
  // user picks an organization or another environment.
  const located = shallowRef<BuildVersionCatalog>()
  const rootError = computed(() => versionPlan.value?.root_error || registryTarget.value?.root_error)
  const expectedBase = computed(() => erp.value ? environment.value?.erp_base_image : app.value?.base_image)
  function chooseRegistry(value:string){
    if(value===targetKey.value)return
    targetKey.value=value
    located.value = undefined
    resetVersionSelection()
    void loadVersionCatalog()
  }
  function chooseEnvironment(value?: number) {
    if (hooks.busy() || value === environmentId.value) return
    environmentId.value = value
    targetKey.value = ''
    located.value = undefined
    registryOptions.value = []
    resetVersionSelection()
    void loadVersions(false)
  }
  function resetVersionSelection() {
    versionPlan.value = undefined
    hooks.changeTarget()
  }
  const canBuild = computed(() => !!app.value && !!registryTarget.value && !loadingProjects.value && !loadingApps.value &&
    (!erp.value || !!environment.value && !versionsLoading.value && !rootError.value) &&
    session.scoped('project', app.value.project_id, 'build.run'))
  const repository = computed(() => versionPlan.value?.image_repo || [app.value?.organization, app.value?.repository].filter(Boolean).join('/'))
  let catalogController: AbortController | undefined
  let versionsController: AbortController | undefined
  onScopeDispose(() => {
    catalogController?.abort()
    versionsController?.abort()
  })
  async function loadAll<T>(path: string, params: Query, signal: AbortSignal): Promise<T[]> {
    const rows: T[] = []
    let total = 1
    while (rows.length < total && !signal.aborted) {
      const result = await api.get<PageResult<T>>(path, { ...params, limit: 100, offset: rows.length }, signal)
      if (!result.items.length) break
      rows.push(...result.items)
      total = result.total
    }
    return rows
  }
  function startCatalogLoad() {
    catalogController?.abort()
    versionsController?.abort()
    catalogController = new AbortController()
    catalogError.value = ''
    loadingApps.value = false
    return catalogController.signal
  }
  // Remembered build choices are kept per account, so a shared browser does not hand them to the next user.
  const rememberKey = (name: string) => `swr-v4:${session.user?.id ?? 'anonymous'}:${name}`
  function rememberSelection(id: number, selectedApp?: number) {
    safeStorage.set(rememberKey('last-build-project'), String(id))
    if (selectedApp) {
      safeStorage.set(rememberKey(`last-build-app:${id}`), String(selectedApp))
      safeStorage.set(rememberKey('last-build-app'), String(selectedApp))
    }
  }
  function applyApp(id: number | undefined) {
    if (appId.value === id) return
    appId.value = id
    registryOptions.value=[];targetKey.value=''
    environmentId.value = undefined
    environments.value = []
    versionsController?.abort()
    versionsLoading.value = false
    versionsError.value = ''
    resetVersionSelection()
    hooks.changeApplication()
  }
  function applyProject(id: number | undefined) {
    if (id === projectId.value) return
    projectId.value = id
    apps.value = []
    applyApp(undefined)
  }
  async function loadProjectApps(id: number, signal: AbortSignal, wanted?: number, required = false) {
    applyProject(id)
    loadingApps.value = true
    try {
      const rows = await loadAll<AppRecord>('/api/apps', { project_id: id }, signal)
      if (signal.aborted) return
      apps.value = rows.filter(row => row.project_id === id)
      const preferred = wanted ?? buildSelectionId(safeStorage.get(rememberKey(`last-build-app:${id}`)))
      const match = apps.value.find(row => row.id === preferred)
      if (required && !match) catalogError.value = '链接中的应用不在当前项目中，或已无法访问。请重新选择应用。'
      const next = match?.id ?? (required ? undefined : apps.value[0]?.id)
      applyApp(next)
      rememberSelection(id, next)
      if (next) {
        if (erp.value) hooks.checkFiles()
        void loadVersions()
      }
      return apps.value.length !== 0
    } catch (e) {
      if (!signal.aborted) catalogError.value = e instanceof Error ? e.message : '应用加载失败'
    } finally {
      if (!signal.aborted) loadingApps.value = false
    }
  }
  async function refreshCatalog(fromRoute = false) {
    if (hooks.busy() && !fromRoute) return
    const signal = startCatalogLoad()
    const explicitProject = scopeEdited.value ? undefined : routeProjectId.value
    const explicitApp = scopeEdited.value ? undefined : routeAppId.value
    // Current form selection takes precedence during a refresh, unless reopening a deep link.
    const activeProject = fromRoute ? undefined : projectId.value
    const activeApp = fromRoute ? undefined : appId.value
    loadingProjects.value = true
    try {
      const rows = await loadAll<NamedRecord>('/api/projects', {}, signal)
      if (signal.aborted) return
      projects.value = rows.filter(row => session.scoped('project', row.id, 'build.run'))
      if (!projects.value.length) {
        applyProject(undefined)
        return
      }
      let candidateProject = activeProject ?? explicitProject ?? buildSelectionId(safeStorage.get(rememberKey('last-build-project')))
      let candidateApp = activeApp ?? explicitApp
      if (!activeProject && !explicitProject && (explicitApp || !candidateProject)) {
        // Older links and saved choices can contain just an application ID.
        const appOnly = explicitApp ?? buildSelectionId(safeStorage.get(rememberKey('last-build-app')))
        if (appOnly) {
          try {
            const resolved = await api.get(`/api/apps/${appOnly}`, {}, signal)
            if (signal.aborted) return
            if (resolved.id === appOnly && projects.value.some(row => row.id === resolved.project_id)) {
              candidateProject = resolved.project_id
              candidateApp = appOnly
            } else if (explicitApp) {
              candidateProject = undefined
            }
          } catch {
            if (signal.aborted) return
            if (explicitApp) candidateProject = undefined
          }
        }
      }
      const available = projects.value.find(row => row.id === candidateProject)
      if (!available && (explicitProject || explicitApp || activeProject)) {
        applyProject(undefined)
        catalogError.value = '链接或先前选择的构建范围已无法访问。请重新选择项目。'
        return
      }
      loadingProjects.value = false
      if (available) {
        await loadProjectApps(available.id, signal, candidateApp, !!candidateApp && (!!explicitApp || !!activeApp))
        return
      }
      for (const project of projects.value) {
        if (await loadProjectApps(project.id, signal) !== false || signal.aborted) return
      }
      const first = projects.value[0]!.id
      applyProject(first)
      rememberSelection(first)
    } catch (e) {
      if (!signal.aborted) catalogError.value = e instanceof Error ? e.message : '项目加载失败'
    } finally {
      if (!signal.aborted) loadingProjects.value = false
    }
  }
  function selectProject(id: number) {
    if (hooks.busy() || id === projectId.value || !projects.value.some(row => row.id === id)) return
    scopeEdited.value = true
    void loadProjectApps(id, startCatalogLoad())
  }
  function selectApp(id: number) {
    if (hooks.busy() || id === appId.value || !projectId.value || !apps.value.some(row => row.id === id)) return
    scopeEdited.value = true
    catalogError.value = ''
    applyApp(id)
    if (erp.value) hooks.checkFiles()
    rememberSelection(projectId.value, id)
    void loadVersions()
  }
  async function fetchVersionCatalog(selected: AppRecord, target: BuildTarget, signal: AbortSignal) {
    const params = new URLSearchParams({
      registry_id: String(target.id), registry_version: String(target.version), organization: target.organization,
    })
    if (erp.value && environmentId.value) params.set('environment_id', String(environmentId.value))
    const catalog = await request<BuildVersionCatalog>(`/api/apps/${selected.id}/build-versions?${params}`, { signal, timeoutMs: Math.max(60, 2 * (Number(target.timeout) || 30)) * 1000 })
    if (signal.aborted) return
    versionPlan.value = catalog
    versionsError.value = catalog.warning || catalog.suggestion_error || ''
  }
  async function loadVersionCatalog() {
    const selected = app.value
    const target = registryTarget.value
    if (!selected || !target) return
    versionsController?.abort()
    versionsController = new AbortController()
    const signal = versionsController.signal
    versionsLoading.value = true
    versionsError.value = ''
    try {
      await fetchVersionCatalog(selected, target, signal)
    } catch (e) {
      if (!signal.aborted) {
        versionPlan.value = undefined
        versionsError.value = requestErrorText(e, '应用镜像版本读取失败')
      }
    } finally {
      if (!signal.aborted) versionsLoading.value = false
    }
  }
  async function loadVersions(refreshEnvironments = true) {
    const selected = app.value
    if (!selected) return
    versionsController?.abort()
    versionsController = new AbortController()
    const signal = versionsController.signal
    versionsLoading.value = true
    versionsError.value = ''
    try {
      const path = `/api/apps/${selected.id}/build-targets` as const
      let prefetched: BuildTargets | undefined
      if (erp.value && refreshEnvironments) {
        const scope = await request<BuildTargets>(path, { signal })
        if (signal.aborted) return
        environments.value = scope.environments ?? []
        if (!environment.value) {
          environmentId.value = environments.value.find(row => row.id === routeEnvironmentId.value)?.id ??
            (environments.value.length === 1 ? environments.value[0]?.id : undefined)
        }
        if (scope.items && scope.environment && scope.environment.id === environmentId.value) {
          prefetched = scope
        }
      }
      if (erp.value && !environmentId.value) {
        registryOptions.value = []
        versionsLoading.value = false
        return
      }
      const options = prefetched
        ? { items: prefetched.items!, environment: prefetched.environment }
        : erp.value
          ? await api.get<BuildTargets>(path, { environment_id: environmentId.value }, signal)
          : await request<BuildTargets>(path, { signal })
      if(signal.aborted)return
      if ('environment' in options && options.environment) {
        const current = options.environment
        if (current?.id === environmentId.value) {
          environments.value = environments.value.map(row => row.id === current.id ? { ...row, ...current } : row)
        }
      }
      registryOptions.value = options.items
      const fallback = options.items.find(row => row.default)
      if (!registryTarget.value && erp.value && fallback) {
        // No organization chosen yet: the server starts from the default and, when it has no image of this app,
        // selects the granted organization that does (else it stays on the default).
        const params = new URLSearchParams({ environment_id: String(environmentId.value), locate: '1' })
        let catalog: BuildVersionCatalog
        try {
          catalog = await request<BuildVersionCatalog>(`/api/apps/${selected.id}/build-versions?${params}`,
            { signal, timeoutMs: Math.max(60, 2 * (Number(fallback.timeout) || 30)) * 1000 })
        } catch (e) {
          // The registry could not be read: keep the default selected and show why; 重新读取 tries again.
          if (!signal.aborted) targetKey.value = optionKey(fallback)
          throw e
        }
        if (signal.aborted) return
        const pick = options.items.find(row => row.id === catalog.registry_id && row.organization === catalog.organization)
        if (pick) {
          targetKey.value = optionKey(pick)
          located.value = catalog
          versionPlan.value = catalog
          versionsError.value = catalog.warning || catalog.suggestion_error || ''
          return
        }
      }
      if(!registryTarget.value){
        const preferredOrg = (erp.value && environment.value?.tier && selected.tier_organizations?.[environment.value.tier]) || selected.organization
        const matches=options.items.filter(r =>preferredOrg && r.organization===preferredOrg)
        const only = options.items.find(row => row.default)
          ?? (options.items.length===1?options.items[0]:matches.length===1?matches[0]:undefined)
        targetKey.value=only?optionKey(only):''
      }

      const target = registryTarget.value
      if (!target) {
        resetVersionSelection()
        return
      }
      await fetchVersionCatalog(selected, target, signal)
    } catch (e) {
      if (!signal.aborted) {
        versionPlan.value = undefined
        versionsError.value = requestErrorText(e, '应用镜像版本读取失败')
      }
    } finally {
      if (!signal.aborted) versionsLoading.value = false
    }
  }

  return {
    projectId, appId, environmentId, projects, apps, environments, app, erp, environment, scopeEdited,
    routeProjectId, routeAppId, routeEnvironmentId, registryOptions, targetKey, registryTarget, optionKey, located,
    rootError, expectedBase, canBuild, versionPlan, versionsLoading, versionsError, baselineTags, repository,
    catalogError, loadingProjects, loadingApps, refreshing, refreshCatalog, selectProject, selectApp,
    chooseEnvironment, chooseRegistry, applyProject, loadVersions,
  }
}
