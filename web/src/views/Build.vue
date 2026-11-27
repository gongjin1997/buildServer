<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router'
import { Box, UploadFilled, Document, Delete } from '@element-plus/icons-vue'
import { ElMessage, type UploadUserFile, type UploadFiles } from 'element-plus'
import { api, request, upload } from '@/api/http'
import type { PageResult, Row } from '@/api/types'
import { buildPreview, buildSelectionId, buildUpload, erpArtifactPath, validERPJar, type BuildMode } from '@/domain/build'
import { formatValue, requestErrorText } from '@/domain/format'
import type { BuildVersionCatalog } from '@/api/generated'
import { requestId } from '@/domain/request-id'
import { useDraft } from '@/composables/workflow'
import { contextKeys, useContextQuery } from '@/composables/useWorkspace'
import { useSession } from '@/stores/session'
import PageHeader from '@/components/PageHeader.vue'
import BuildJobPanel from '@/components/BuildJobPanel.vue'
import BuildTargetPicker from '@/components/BuildTargetPicker.vue'
import EditorDialog from '@/components/EditorDialog.vue'

interface Draft {
  mode?: BuildMode
  tag: string
  base_tag: string
  remark: string
  files: { name: string; size?: number }[]
}
function emptyDraft(): Draft {
  return { tag: '', base_tag: '', remark: '', files: [] }
}

const router = useRouter()
const route = useRoute()
const session = useSession()
const routeContext = useContextQuery()
const routeProjectId = computed(() => buildSelectionId(route.query.project_id))
const routeAppId = computed(() => buildSelectionId(route.query.app_id) ?? buildSelectionId(route.query.app))
const routeEnvironmentId = computed(() => buildSelectionId(route.query.environment_id))
const jobId = computed(() => buildSelectionId(route.query.job))
const projectId = shallowRef<number>()
const appId = shallowRef<number>()
const projects = shallowRef<Row[]>([])
const apps = shallowRef<Row[]>([])
const app = computed(() => apps.value.find(row => row.id === appId.value))
const erp = computed(() => app.value?.build_profile === 'erp')
const environmentId = shallowRef<number>()
const environments = shallowRef<Row[]>([])
const environment = computed(() => environments.value.find(row => row.id === environmentId.value))
const scopeEdited = shallowRef(false)
const catalogError = shallowRef('')
const loadingProjects = shallowRef(false)
const loadingApps = shallowRef(false)

const draft = ref(emptyDraft())
const { clean, allowed } = useDraft(draft)
const mode = computed<BuildMode>(() => draft.value.mode ?? (app.value?.default_mode === 'full' ? 'full' : 'incremental'))
const fileList = ref<UploadUserFile[]>([])
const files = computed(() => fileList.value.flatMap(file => file.raw ? [file.raw] : []))
const totalSize = computed(() => size(files.value.reduce((count, file) => count + file.size, 0)))
const plan = shallowRef<Row>()
const versionPlan = shallowRef<BuildVersionCatalog>()
const baselineTags = computed(() => erp.value
  ? (versionPlan.value?.base_candidates ?? []).map(candidate => candidate.tag)
  : versionPlan.value?.tags ?? [])
const versionsLoading = shallowRef(false)
const versionsError = shallowRef('')
const refreshing = computed(() => loadingProjects.value || loadingApps.value || versionsLoading.value)
const previewOpen = shallowRef(false)
const previewing = shallowRef(false)
const uploading = shallowRef(false)
const progress = shallowRef(0)
const busy = computed(() => uploading.value || previewing.value)
const registryOptions=shallowRef<Row[]>([])
const targetKey=shallowRef('')
const optionKey=(row:Row)=>String(row.id)+'/'+String(row.organization)
const registryTarget=computed(()=>registryOptions.value.find(r=>optionKey(r)===targetKey.value))
const registryVersionChanged = computed(() => Number(registryTarget.value?.current_version) > Number(registryTarget.value?.version))
const rootConnection = computed(() => versionPlan.value?.root_connection || registryTarget.value?.root_connection)
const rootConnectionChanged = computed(() => Number(rootConnection.value?.current_version) > Number(rootConnection.value?.version))
const rootError = computed(() => versionPlan.value?.root_error || registryTarget.value?.root_error)
const expectedBase = computed(() => erp.value ? environment.value?.erp_base_image : app.value?.base_image)
function chooseRegistry(value:string){
  if(value===targetKey.value)return
  targetKey.value=value
  resetVersionSelection()
  void loadVersionCatalog()
}
function chooseEnvironment(value?: number) {
  if (busy.value || value === environmentId.value) return
  environmentId.value = value
  targetKey.value = ''
  registryOptions.value = []
  resetVersionSelection()
  void loadVersions(false)
}
function resetVersionSelection() {
  draft.value.base_tag = ''
  versionPlan.value = undefined
  plan.value = undefined
  previewOpen.value = false
  prepared = undefined
}
const canBuild = computed(() => !!app.value && !!registryTarget.value && !loadingProjects.value && !loadingApps.value &&
  (!erp.value || !!environment.value && !versionsLoading.value && !rootError.value) &&
  session.scoped('project', app.value.project_id, 'build.run'))
const actionError = shallowRef('')
const errorAnchor = ref<HTMLElement>()
const tagError = computed(() => {
  const tag = draft.value.tag.trim()
  if (tag && !/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/.test(tag))
    return '版本号只支持字母、数字、下划线、点和连字符，且不能以点或连字符开头'
  if (tag && versionPlan.value?.tags.includes(tag)) return '此版本已存在，请使用新的版本号'
  return ''
})
const historyQuery = computed(() => {
  const retainContext = !scopeEdited.value &&
    (!routeProjectId.value || routeProjectId.value === projectId.value) &&
    (!routeAppId.value || routeAppId.value === appId.value)
  return {
    ...(retainContext ? routeContext.value : {}),
    ...(projectId.value && { project_id: projectId.value }),
    ...(appId.value && { app_id: appId.value }),
    ...(erp.value && { environment_id: environmentId.value }),
  }
})
const repository = computed(() => versionPlan.value?.image_repo || [app.value?.organization, app.value?.repository].filter(Boolean).join('/'))
let catalogController: AbortController | undefined
let versionsController: AbortController | undefined
let actionController: AbortController | undefined
let prepared: { input: string; file?: File; plan: Row } | undefined
let previousUpload: { key: string; fingerprint: string; file?: File } | undefined

onBeforeUnmount(() => {
  catalogController?.abort()
  versionsController?.abort()
  actionController?.abort()
})
watch(actionError, async value => {
  if (!value) return
  await nextTick()
  errorAnchor.value?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
})
onBeforeRouteUpdate((to, from) => {
  const selection = (query: typeof route.query) => [
    buildSelectionId(query.project_id),
    buildSelectionId(query.app_id) ?? buildSelectionId(query.app),
    buildSelectionId(query.environment_id),
  ]
  const [nextProject, nextApp, nextEnvironment] = selection(to.query)
  const [previousProject, previousApp, previousEnvironment] = selection(from.query)
  if ((nextProject !== previousProject || nextApp !== previousApp) &&
      (nextProject !== projectId.value || nextApp !== appId.value)) return allowed()
  if (erp.value && nextEnvironment !== previousEnvironment && nextEnvironment !== environmentId.value) return allowed()
})
watch([routeProjectId, routeAppId], ([requestedProject, requestedApp], old) => {
  scopeEdited.value = false
  if (old?.length) {
    if (requestedProject === projectId.value && requestedApp === appId.value) return
    actionController?.abort()
    draft.value = emptyDraft()
    fileList.value = []
    plan.value = undefined
    previewOpen.value = false
    actionError.value = ''
    clean()
    applyProject(undefined)
  }
  void refreshCatalog(true)
}, { immediate: true })
watch(routeEnvironmentId, id => {
  if (erp.value && id && id !== environmentId.value && environments.value.some(row => row.id === id)) chooseEnvironment(id)
})

async function loadAll(path: string, params: Row, signal: AbortSignal): Promise<Row[]> {
  const rows: Row[] = []
  let total = 1
  while (rows.length < total && !signal.aborted) {
    const result = await api.get<PageResult>(path, { ...params, limit: 100, offset: rows.length }, signal)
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
function rememberSelection(id: number, selectedApp?: number) {
  localStorage.setItem('swr-v4:last-build-project', String(id))
  if (selectedApp) {
    localStorage.setItem(`swr-v4:last-build-app:${id}`, String(selectedApp))
    localStorage.setItem('swr-v4:last-build-app', String(selectedApp))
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
  draft.value.mode = undefined
  draft.value.tag = ''
  resetVersionSelection()
  if (!draft.value.files.length && !draft.value.remark) clean()
  actionError.value = ''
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
    const rows = await loadAll('/api/apps', { project_id: id }, signal)
    if (signal.aborted) return
    apps.value = rows.filter(row => row.project_id === id)
    const preferred = wanted ?? buildSelectionId(localStorage.getItem(`swr-v4:last-build-app:${id}`))
    const match = apps.value.find(row => row.id === preferred)
    if (required && !match) catalogError.value = '链接中的应用不在当前项目中，或已无法访问。请重新选择应用。'
    const next = match?.id ?? (required ? undefined : apps.value[0]?.id)
    applyApp(next)
    rememberSelection(id, next)
    if (next) {
      if (erp.value && (files.value.length > 1 || !files.value.every(validERPJar))) updateFiles([])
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
  if (busy.value && !fromRoute) return
  const signal = startCatalogLoad()
  const explicitProject = scopeEdited.value ? undefined : routeProjectId.value
  const explicitApp = scopeEdited.value ? undefined : routeAppId.value
  // Current form selection takes precedence during a refresh, unless reopening a deep link.
  const activeProject = fromRoute ? undefined : projectId.value
  const activeApp = fromRoute ? undefined : appId.value
  loadingProjects.value = true
  try {
    const rows = await loadAll('/api/projects', {}, signal)
    if (signal.aborted) return
    projects.value = rows.filter(row => session.scoped('project', row.id, 'build.run'))
    if (!projects.value.length) {
      applyProject(undefined)
      return
    }
    let candidateProject = activeProject ?? explicitProject ?? buildSelectionId(localStorage.getItem('swr-v4:last-build-project'))
    let candidateApp = activeApp ?? explicitApp
    if (!activeProject && !explicitProject && (explicitApp || !candidateProject)) {
      // Older links and saved choices can contain just an application ID.
      const appOnly = explicitApp ?? buildSelectionId(localStorage.getItem('swr-v4:last-build-app'))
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
  if (busy.value || id === projectId.value || !projects.value.some(row => row.id === id)) return
  scopeEdited.value = true
  void loadProjectApps(id, startCatalogLoad())
}
function selectApp(id: number) {
  if (busy.value || id === appId.value || !projectId.value || !apps.value.some(row => row.id === id)) return
  scopeEdited.value = true
  catalogError.value = ''
  applyApp(id)
  if (erp.value && (files.value.length > 1 || !files.value.every(validERPJar))) updateFiles([])
  rememberSelection(projectId.value, id)
  void loadVersions()
}
async function fetchVersionCatalog(selected: Row, target: Row, signal: AbortSignal) {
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
    const path = `/api/apps/${selected.id}/build-targets`
    let prefetched: { items?: Row[]; environment?: Row } | undefined
    if (erp.value && refreshEnvironments) {
      const scope = await request<{ environments: Row[]; items?: Row[]; environment?: Row }>(path, { signal })
      if (signal.aborted) return
      environments.value = scope.environments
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
        ? await api.get<{ items: Row[]; environment: Row }>(path, { environment_id: environmentId.value }, signal)
        : await request<{ items: Row[] }>(path, { signal })
    if(signal.aborted)return
    if ('environment' in options && options.environment) {
      const current = options.environment as Row
      if (current?.id === environmentId.value) {
        environments.value = environments.value.map(row => row.id === current.id ? { ...row, ...current } : row)
      }
    }
    registryOptions.value = options.items
    if(!registryTarget.value){
      const matches=options.items.filter((r:Row)=>r.organization===selected.organization)
      const only = erp.value ? options.items.find(row => row.default) : (options.items.length===1?options.items[0]:matches.length===1?matches[0]:undefined)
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
function setMode(value: BuildMode) {
  draft.value.mode = value
  if (value === 'full') draft.value.base_tag = ''
}
function size(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 ** 2) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / 1024 ** 2).toFixed(1)} MiB`
}
function destination(name: string) {
  if (erp.value) return erpArtifactPath
  const dir = String(app.value?.target_dir || '/app').replace(/\/+$/, '')
  if (app.value?.extract_zip && /\.zip$/i.test(name)) return `${dir}/（解压后合并）`
  return `${dir}/${files.value.length === 1 && app.value?.target_name ? app.value.target_name : name}`
}
function updateFiles(list: UploadUserFile[]) {
  fileList.value = list
  draft.value.files = list.map(file => ({ name: file.name, size: file.size }))
}
function selectFiles(_file: unknown, list: UploadFiles) {
  if (erp.value && (list.length !== 1 || !list[0]?.raw || !validERPJar(list[0].raw))) {
    updateFiles([])
    actionError.value = 'ERP 构建需要直接上传一个 JAR 文件'
    return
  }
  actionError.value = ''
  const unique = new Map(list.map(file => [file.name, file]))
  updateFiles([...unique.values()])
}
function removeFile(uid?: number) {
  updateFiles(fileList.value.filter(file => file.uid !== uid))
}
function replaceExceeded(selected: File[]) {
  const first = selected[0]
  if (!erp.value || !first || !validERPJar(first)) {
    actionError.value = 'ERP 构建需要直接上传一个 JAR 文件'
    return
  }
  actionError.value = ''
  updateFiles([{ name: first.name, size: first.size, uid: Date.now(), status: 'ready', raw: first as UploadUserFile['raw'] }])
}
async function runBuild(submit: boolean) {
  if (busy.value || !canBuild.value) return
  if (tagError.value) {
    actionError.value = tagError.value
    return
  }
  const controller = new AbortController()
  actionController = controller
  const { signal } = controller
  const id = appId.value
  const currentFiles = files.value
  const jar = erp.value ? currentFiles[0] : undefined
  const input = { ...draft.value, registry_id:registryTarget.value?.id, registry_version:registryTarget.value?.version, organization:registryTarget.value?.organization, app_id: id, mode: mode.value, tag: draft.value.tag.trim(),
    ...(erp.value && { build_profile: 'erp', environment_id: environmentId.value, ...(jar && { artifact: { name: jar.name, size: jar.size } }) }) }
  uploading.value = submit
  previewing.value = !submit
  progress.value = 0
  actionError.value = ''
  try {
    const legacyUpload = submit && !erp.value ? buildUpload(input, currentFiles) : undefined
    if (submit && erp.value && (currentFiles.length !== 1 || !jar || !validERPJar(jar))) {
      throw new Error('ERP 构建需要直接上传一个 JAR 文件')
    }
    const payload = buildPreview(input)
    const fingerprint = JSON.stringify([id, payload])
    const cached = submit && prepared?.input === fingerprint && (!erp.value || prepared.file === jar) ? prepared.plan : undefined
    const result = cached ?? await request<Row>(`/api/apps/${id}/preview`, { method: 'POST', data: payload, signal, timeoutMs: (Math.max(90, 3 * (Number(registryTarget.value?.timeout) || 30)) + 10) * 1000 })
    if (signal.aborted) return
    prepared = { input: fingerprint, file: jar, plan: result }
    if (!submit) {
      plan.value = result
      previewOpen.value = true
      return
    }
    let data = legacyUpload
    if (erp.value) {
      if (!result.preview_token) throw new Error('构建预览未包含制品，请重新预览')
      const uploadFingerprint = JSON.stringify([fingerprint, result.preview_token, input.remark])
      if (!previousUpload || previousUpload.fingerprint !== uploadFingerprint || previousUpload.file !== jar) {
        previousUpload = { key: requestId(), fingerprint: uploadFingerprint, file: jar }
      }
      data = buildUpload({ ...input, preview_token: result.preview_token, request_key: previousUpload.key }, currentFiles)
    }
    if (!data) return
    const job = await upload(data, percent => { if (!signal.aborted) progress.value = percent }, signal)
    if (signal.aborted) return
    updateFiles([])
    prepared = undefined
    previousUpload = undefined
    draft.value.tag = ''
    draft.value.remark = ''
    clean()
    const query = { ...route.query }
    if (scopeEdited.value) {
      for (const key of [...contextKeys, 'app']) delete query[key]
      query.project_id = String(projectId.value)
      query.app_id = String(id)
    }
    if (erp.value && environmentId.value) query.environment_id = String(environmentId.value)
    query.job = String(job.id)
    ElMessage.success(`构建任务 #${job.id} 已提交`)
    await router.replace({ query })
  } catch (e) {
    if (e && typeof e === 'object' && 'code' in e && e.code === 'BUILD_PLAN_CHANGED') prepared = undefined
    if (!signal.aborted) actionError.value = requestErrorText(e, submit ? '上传失败' : '预览失败')
  } finally {
    if (actionController === controller) {
      uploading.value = false
      previewing.value = false
      actionController = undefined
    }
  }
}
function buildFinished(job: Row) {
  if (job.status === 'success' && job.app_id === appId.value) void loadVersions()
}
</script>

<template>
  <div class="build-page">
    <PageHeader title="构建镜像" :refresh="refreshCatalog" :refreshing="refreshing" />
    <div class="build-grid">
      <section class="hi-card build-config-panel" aria-labelledby="build-form-title">
        <header class="panel-heading workspace-heading">
          <h2 id="build-form-title" class="section-title"><el-icon><Box /></el-icon>新建构建</h2>
          <RouterLink v-if="session.can('job.view')" class="build-history-link" :to="{ path: '/jobs', query: historyQuery }">构建记录</RouterLink>
        </header>
        <div class="build-form-scroll">
          <div v-if="actionError" ref="errorAnchor" class="build-action-error">
            <el-alert :title="actionError" type="error" show-icon :closable="false" />
          </div>
          <el-form label-position="top" :disabled="busy" @submit.prevent>
            <section class="build-section" aria-labelledby="build-target-title">
              <h3 id="build-target-title" class="section-title">构建目标</h3>
              <BuildTargetPicker
                :projects="projects"
                :apps="apps"
                :project-id="projectId"
                :app-id="appId"
                :loading-projects="loadingProjects"
                :loading-apps="loadingApps"
                :loading-versions="versionsLoading"
                :catalog-error="catalogError"
                @project="selectProject"
                @app="selectApp"
                @refresh="loadVersions"
              />
              <el-form-item v-if="erp" label="构建环境" required>
                <el-select :model-value="environmentId" aria-label="构建环境" placeholder="选择构建环境"
                  :loading="versionsLoading && !environments.length" no-data-text="没有可用的构建环境"
                  filterable @update:model-value="chooseEnvironment">
                  <el-option v-for="row in environments" :key="row.id" :value="row.id" :label="`${row.name} · ${formatValue('tier', row.tier)}`" />
                </el-select>
              </el-form-item>
              <el-form-item v-if="app && registryOptions.length" label="推送仓库与组织"><el-select :model-value="targetKey || undefined" aria-label="推送仓库与组织" placeholder="选择本次构建的目标" @update:model-value="chooseRegistry">
                <el-option v-for="o in registryOptions" :key="optionKey(o)" :value="optionKey(o)" :label="`${o.name} / ${o.organization} · v${o.version}${o.default ? '（环境默认）' : ''}`"/>
              </el-select></el-form-item>
              <p v-else-if="app && (!erp || environment) && !versionsLoading && !versionsError" class="field-help">项目尚未分配可用的仓库和组织。<RouterLink v-if="session.scoped('project',app.project_id,'project.view')" :to="'/projects/'+app.project_id">查看项目仓库授权</RouterLink></p>
              <div v-if="app" class="version-summary">
                <p v-if="registryTarget?.endpoint" class="field-help">实际仓库连接：<code>{{ registryTarget.endpoint }}</code> · v{{ registryTarget.version }}</p>
                <el-alert v-if="registryVersionChanged" type="warning" show-icon :closable="false" class="stale-pin-alert"
                  :title="`本环境固定使用 v${registryTarget?.version}；仓库当前为 v${registryTarget?.current_version}${registryTarget?.current_endpoint ? `（${registryTarget.current_endpoint}）` : ''}`">
                  <p>
                    当前生效连接：<code>{{ registryTarget?.endpoint }}</code>（v{{ registryTarget?.version }}）。
                    <RouterLink v-if="environmentId && session.can('environment.config')"
                      :to="{ path: '/environments/' + environmentId, query: { tab: 'resources', panel: 'slots', focus_slot: 'swr' } }">在环境配置中更新固定版本</RouterLink>
                  </p>
                </el-alert>
                <p v-if="repository" class="repository mono">{{ repository }}</p>
                <dl class="version-facts">
                  <div><dt>{{ erp ? '仓库上一版本' : '上一版本' }}</dt><dd>{{ versionsLoading ? '读取中…' : (versionPlan?.preview_required ? '预览时按创建时间确定' : versionPlan?.latest || (versionPlan ? '暂无历史版本' : '尚未读取')) }}</dd></div>
                  <div><dt>下一版本</dt><dd>{{ draft.tag.trim() || versionPlan?.new_tag || '预览时生成' }}</dd></div>
                  <div><dt>目标架构</dt><dd>{{ app.platform || '沿用基础镜像' }}</dd></div>
                </dl>
              </div>
              <el-alert v-if="versionsError" title="应用镜像版本未能完整加载" type="warning" :closable="false" show-icon class="version-alert">
                <p>{{ versionsError }}</p>
                <el-button link type="primary" @click="loadVersions()">重新读取版本</el-button>
              </el-alert>
            </section>

            <section class="build-section" aria-labelledby="build-configuration-title">
              <h3 id="build-configuration-title" class="section-title">构建配置</h3>
              <div class="form-grid build-parameter-grid">
                <el-form-item label="构建方式" class="mode-field">
                  <el-radio-group :model-value="mode" class="build-modes" aria-label="构建方式" :disabled="!canBuild" @change="setMode($event as BuildMode)">
                    <el-radio-button value="incremental">累加构建</el-radio-button>
                    <el-radio-button value="full">全量构建</el-radio-button>
                  </el-radio-group>
                  <p class="field-help">{{ mode === 'full' ? '从基础镜像重新构建。' : (erp ? '使用同一环境和推送目标下的兼容成功镜像。' : '在历史版本上叠加本次文件。无历史版本时采用全量构建。') }}</p>
                </el-form-item>
                <el-form-item label="目标版本" :error="tagError">
                  <el-input v-model="draft.tag" :disabled="!canBuild" :placeholder="versionPlan?.new_tag || '自动生成'" aria-label="目标版本" />
                  <p class="field-help">留空时按应用的版本规则生成。</p>
                </el-form-item>
                <el-form-item v-if="mode === 'incremental'" label="指定基线" class="wide">
                  <el-select
                    v-model="draft.base_tag"
                    :disabled="!canBuild"
                    :loading="versionsLoading"
                    filterable :allow-create="!erp" clearable default-first-option
                    :placeholder="erp ? '自动选择兼容基线' : (versionPlan?.latest ? `最新版本（${versionPlan.latest}）` : '默认使用上一版本')"
                    aria-label="指定基线"
                  >
                    <el-option v-for="tag in baselineTags" :key="tag" :label="tag" :value="tag" />
                  </el-select>
                  <p v-if="!erp" class="field-help">可选择仓库中已有的镜像标签。</p>
                  <p v-if="erp && versionPlan" class="field-help">{{ baselineTags.length ? '预览时校验基线镜像摘要、架构和层数。' : (versionPlan.warning ? '预览时重新核对可用基线。' : '当前环境没有兼容的成功基线，预览将使用环境基础镜像。') }}</p>
                </el-form-item>
                <el-form-item v-if="erp || mode === 'full'" :label="erp ? '环境基础镜像' : '基础镜像'" class="wide">
                  <el-input
                    :model-value="expectedBase || ''"
                    :placeholder="erp ? '选择环境后显示' : (app ? '应用尚未配置基础镜像' : '选择应用后显示')"
                    :title="expectedBase"
                    class="base-image-field mono"
                    aria-label="基础镜像"
                    readonly
                  />
                  <p v-if="!erp" class="field-help">取自应用的构建配置，预览可核对实际使用的镜像。</p>
                  <p v-else-if="rootConnection" class="field-help">
                    基础镜像读取：{{ rootConnection.name }} · v{{ rootConnection.version }} · <code>{{ rootConnection.endpoint }}</code>。
                    {{ rootConnection.selection === 'build_target' ? '与本次构建目标使用同一连接版本。' : '使用环境指定的独立拉取连接。' }}
                  </p>
                  <el-alert v-if="erp && rootConnectionChanged" type="warning" show-icon :closable="false" class="stale-pin-alert"
                    :title="`环境基础镜像拉取连接固定使用 v${rootConnection?.version}，仓库已更新至 v${rootConnection?.current_version}`">
                    <p>
                      当前生效：<code>{{ rootConnection?.endpoint }}</code>（v{{ rootConnection?.version }}）。
                      <RouterLink v-if="environmentId && session.can('environment.config')"
                        :to="rootConnection?.selection === 'build_target'
                          ? { path: '/environments/' + environmentId, query: { tab: 'resources', panel: 'slots', focus_slot: 'swr' } }
                          : { path: '/environments/' + environmentId, query: { edit_env: '1' } }">
                        更新固定版本
                      </RouterLink>
                    </p>
                  </el-alert>
                  <p v-if="erp && rootError" class="field-help" role="alert">{{ rootError }}</p>
                  <RouterLink v-if="erp && environmentId && session.can('environment.config') && (rootError || rootConnection?.selection === 'environment')"
                    :to="{ path: '/environments/' + environmentId, query: { edit_env: '1' } }">调整环境基础镜像连接</RouterLink>
                </el-form-item>
              </div>
            </section>

            <section class="build-section" aria-labelledby="build-artifacts-title">
              <h3 id="build-artifacts-title" class="section-title">上传制品</h3>
              <el-upload v-model:file-list="fileList" drag :multiple="!erp" :limit="erp ? 1 : undefined" :accept="erp ? '.jar' : undefined"
                :auto-upload="false" :show-file-list="false" :disabled="busy || !canBuild" :on-change="selectFiles"
                :on-exceed="replaceExceeded" class="build-upload" aria-label="选择构建文件">
                <el-icon :size="26"><UploadFilled /></el-icon>
                <p>将文件拖到这里，或 <em>点击选择</em></p>
                <span>{{ erp ? '直接上传一个 JAR 文件' : '支持多个文件，同名文件将替换' }}</span>
              </el-upload>
              <ul v-if="files.length" class="build-files">
                <li v-for="file in fileList" :key="file.uid">
                  <el-icon><Document /></el-icon>
                  <div><b>{{ file.name }}</b><small v-if="app">{{ destination(file.name) }}</small></div>
                  <span>{{ size(file.size || 0) }}</span>
                  <el-button text :icon="Delete" :disabled="busy" :aria-label="`移除 ${file.name}`" @click="removeFile(file.uid)" />
                </li>
              </ul>
              <p v-if="erp" class="field-help upload-hint">镜像内路径 <code>{{ erpArtifactPath }}</code></p>
              <p v-else-if="app" class="field-help upload-hint">
                目标目录 <code>{{ app.target_dir || '/app' }}</code><span v-if="app.extract_zip">，ZIP 文件将解压并合并到该目录。</span>
              </p>
              <el-form-item label="构建说明" class="remark-field">
                <el-input v-model="draft.remark" :disabled="!canBuild" type="textarea" :rows="2" maxlength="500" show-word-limit placeholder="更新内容（选填）" aria-label="构建说明" />
              </el-form-item>
            </section>
          </el-form>
        </div>
        <footer class="build-submit">
          <el-progress v-if="uploading" :percentage="progress" :format="percent => percent < 100 ? `${percent}%` : '上传完成'" />
          <div class="build-submit-actions">
            <span class="section-hint" aria-live="polite">{{ files.length ? `${files.length} 个文件 · ${totalSize}` : '尚未选择构建文件' }}</span>
            <div class="action-group">
              <el-button v-if="uploading" @click="actionController?.abort()">取消上传</el-button>
              <el-button v-if="previewing" @click="actionController?.abort()">取消预览</el-button>
              <el-button :loading="previewing" :disabled="uploading || !canBuild" @click="runBuild(false)">预览计划</el-button>
              <el-button type="primary" :icon="UploadFilled" :loading="uploading" :disabled="previewing || !canBuild" @click="runBuild(true)">上传并构建</el-button>
            </div>
          </div>
        </footer>
      </section>
      <BuildJobPanel :id="jobId" @finished="buildFinished" />
    </div>

    <EditorDialog v-model="previewOpen" title="构建计划预览" size="large" cancel-text="返回配置"
      :can-save="erp ? !!plan?.preview_token : files.length > 0" confirm-text="确认上传并构建" @save="previewOpen = false; runBuild(true)">
      <div v-if="plan" class="stack build-preview">
        <el-alert v-if="plan.mode !== plan.requested_mode" title="后端已根据版本与层数策略调整构建方式。" type="info" :closable="false" show-icon />
        <el-descriptions :column="1" border>
          <el-descriptions-item v-if="plan.environment_name" label="构建环境">{{ plan.environment_name }}</el-descriptions-item>
          <el-descriptions-item label="构建方式">{{ plan.mode === 'full' ? '全量构建' : '累加构建' }}</el-descriptions-item>
          <el-descriptions-item label="上一版本">{{ plan.latest || '首次构建' }}</el-descriptions-item>
          <el-descriptions-item :label="plan.build_profile === 'erp' ? '实际基线' : '基础镜像'"><code class="mono">{{ plan.base_image }}</code></el-descriptions-item>
          <el-descriptions-item v-if="plan.root_base_digest" label="环境基础镜像"><code>{{ plan.root_base_image }}</code><br /><code>{{ plan.root_base_digest }}</code></el-descriptions-item>
          <el-descriptions-item v-if="plan.root_connection" label="基础镜像连接">{{ plan.root_connection.name }} · v{{ plan.root_connection.version }}<br /><code>{{ plan.root_connection.endpoint }}</code></el-descriptions-item>
          <el-descriptions-item v-if="plan.base_registry_name" label="拉取连接">{{ plan.base_registry_name }} · v{{ plan.base_registry_version }}</el-descriptions-item>
          <el-descriptions-item v-if="plan.registry_name" label="推送连接">{{ plan.registry_name }} · v{{ plan.registry_version }}</el-descriptions-item>
          <el-descriptions-item label="目标镜像"><code class="mono">{{ plan.image }}</code></el-descriptions-item>
          <el-descriptions-item label="目标架构">{{ plan.platform || '沿用基础镜像' }}</el-descriptions-item>
        </el-descriptions>
        <el-alert v-for="note in plan.notes || []" :key="note" :title="note" type="warning" :closable="false" show-icon />
        <section>
          <h3 class="section-title">制品目标路径</h3>
          <ul v-if="files.length" class="preview-files">
            <li v-for="file in files" :key="file.name"><b>{{ file.name }}</b><code>{{ destination(file.name) }}</code></li>
          </ul>
          <p v-else class="section-hint">尚未选择文件，可以先检查镜像版本与构建方式。</p>
        </section>
        <section v-if="plan.dockerfile">
          <h3 class="section-title">Dockerfile</h3>
          <pre class="mono" tabindex="0" aria-label="Dockerfile">{{ plan.dockerfile }}</pre>
        </section>
        <p v-else-if="!erp" class="section-hint">任务开始后，可在构建日志面板查看实际生成的 Dockerfile。</p>
      </div>
    </EditorDialog>
  </div>
</template>

<style scoped src="./build.scss" lang="scss"></style>
