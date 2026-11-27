<script setup lang="ts">
import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { operationKeys, useDraft } from '@/composables/workflow'
import { useSession } from '@/stores/session'
import { invalidateWorkspace } from '@/stores/workspace'
import { appLabel, errorMessage } from '@/domain/format'
import TaskWizard from '@/components/TaskWizard.vue'
import { useServiceTemplate } from '@/composables/useServiceTemplate'
import ServiceTemplateSummary from '@/components/ServiceTemplateSummary.vue'

type WorkloadKind = 'Deployment' | 'DaemonSet'
interface Named { id: number; name: string }
interface Application extends Named { project_id: number; repository?: string }
interface Namespace extends Named { cluster_name?: string; permissions?: Record<string, boolean> }
interface Resource extends Named { type: string; version?: number; scope_type?: string; scope_id?: number }
interface Binding {
  resource_id: number
  alias?: string
  version?: number
  name?: string
  type?: string
  requirement?: string
}
interface BindingDraft { key: number; resource_id?: number; alias: string; version?: number }
interface Catalog {
  projects: Named[]
  apps: Application[]
  namespaces: Namespace[]
  project_namespaces: { project_id: number; namespace_id: number }[]
  resources: Resource[]
  defaults: { namespace_id: number; bindings: Binding[] }[]
}
interface ManagedPreview {
  name: string
  workload_kind: WorkloadKind
  bindings: Binding[]
  missing: string[]
  ready: boolean
  objects: { kind: string; metadata: { name: string } }[]
  preview_token: string
}
interface ImportedContainer {
  name: string
  image: string
  registry_host?: string
  registry_id?: number
  registry_name?: string
  organization?: string
  repository?: string
  tag?: string
  matched_app_id?: number
  matched_app_name?: string
  matched_project_id?: number
}
interface ImportedWorkload {
  kind: WorkloadKind
  name: string
  containers: ImportedContainer[]
}
interface ImportPreview {
  items: ImportedWorkload[]
  source_hash: string
}
interface ManagedRequest {
  project_id: number
  app_id: number
  namespace_id: number
  name?: string
  workload_kind?: WorkloadKind
  bindings?: Binding[]
}

const route = useRoute()
const router = useRouter()
const session = useSession()
const operation = operationKeys()

function routeId(value: unknown) {
  return typeof value === 'string' && /^[1-9]\d*$/.test(value) ? Number(value) : undefined
}

const importing = computed(() => route.params.method === 'import')
const title = computed(() => importing.value ? '纳管已有服务' : '新增托管服务')
const fromBindings = computed(() => route.query.from === 'bindings')
const environmentId = shallowRef(routeId(route.query.environment_id))
const step = shallowRef(0)
const steps = computed(() => importing.value
  ? ['方式与归属', '发现工作负载', '选择容器', '预览与纳管']
  : ['方式与归属', '工作负载', '服务配置', '预览与创建'])
const form = ref({
  project_id: routeId(route.query.project_id),
  app_id: routeId(route.query.app_id),
  namespace_id: routeId(route.query.namespace_id),
  name: '',
  workload_kind: undefined as WorkloadKind | undefined,
})
const catalog = shallowRef<Catalog>()
const environments = shallowRef<Named[]>([])
const scope = shallowRef<{ projects: Named[]; apps: Application[] }>()
const scopeLoading = shallowRef(true)
const scopeError = shallowRef('')
const unavailableTarget = shallowRef(false)
const loadError = shallowRef('')
const loading = shallowRef(false)
const error = shallowRef('')
const busy = shallowRef(false)
const source = shallowRef<'cluster' | 'yaml'>('cluster')
const yaml = shallowRef('')
const importPreview = shallowRef<ImportPreview>()
const managedPreview = shallowRef<ManagedPreview>()
const workloadKey = shallowRef('')
const container = shallowRef('')
const bindings = ref<BindingDraft[]>([])
const editingBindings = shallowRef(false)
let bindingKey = 0
let active = true
onScopeDispose(() => { active = false })

const projects = computed(() => catalog.value?.projects || scope.value?.projects || [])
const apps = computed(() => (catalog.value?.apps || scope.value?.apps || []).filter(app => app.project_id === form.value.project_id))
const selectedApp = computed(() => apps.value.find(app => app.id === form.value.app_id))
const { summary: template, loading: templateLoading, error: templateError, retry: retryTemplate } = useServiceTemplate(computed(() => environments.value.find(env => env.id === environmentId.value)?.id), computed(() => selectedApp.value?.id), importing)
const templateLink = computed(() => ({path: '/environments/' + environmentId.value, query: { tab: 'application-resources', panel: 'templates', app_id: form.value.app_id }}))
const declaredConfig = computed(() => [
  { label: '必需参数', values: template.value?.parameters || [] },
  { label: '敏感引用', values: template.value?.secrets || [] },
  { label: '挂载证书', values: template.value?.certificates || [] },
])
const namePlaceholder = computed(() => {
  if (importing.value) return '默认沿用工作负载名称'
  const repository = selectedApp.value?.repository?.split('/').filter(Boolean).at(-1)
  return repository ? '默认使用 ' + repository : '留空使用应用默认名称'
})
const namespaces = computed(() => {
  const assigned = new Set(catalog.value?.project_namespaces
    .filter(link => link.project_id === form.value.project_id)
    .map(link => link.namespace_id))
  return catalog.value?.namespaces.filter(namespace =>
    assigned.has(namespace.id) &&
    (namespace.permissions?.['service.create'] ?? session.scoped('namespace', namespace.id, 'service.create')),
  ) || []
})
const selectedNamespace = computed(() => namespaces.value.find(namespace => namespace.id === form.value.namespace_id))
const resources = computed(() => catalog.value?.resources || [])
const candidates = computed(() => resources.value.filter(resource =>
  resource.scope_type !== 'namespace' || resource.scope_id === selectedNamespace.value?.id,
))
const defaults = computed(() =>
  catalog.value?.defaults.find(item => item.namespace_id === selectedNamespace.value?.id)?.bindings || [],
)
function bindingValues(input: { resource_id?: number; alias?: string; version?: number }) {
  return { resource_id: input.resource_id, alias: input.alias?.trim() || undefined, version: input.version }
}
const bindingOverrides = computed(() => {
  if (!editingBindings.value) return
  const draft = bindings.value.map(bindingValues)
  const inherited = defaults.value.map(bindingValues)
  return JSON.stringify(draft) !== JSON.stringify(inherited) ? draft : undefined
})
const workload = computed(() =>
  importPreview.value?.items.find(item => workloadIdentity(item) === workloadKey.value),
)
const selectedContainer = computed(() =>
  workload.value?.containers.find(item => item.name === container.value),
)
const matchedApp = computed(() => {
  const id = selectedContainer.value?.matched_app_id
  return id && id !== form.value.app_id ? apps.value.find(item => item.id === id) : undefined
})

const selectionReady = computed(() => !!(environmentId.value && selectedApp.value && selectedNamespace.value))
const serviceName = computed(() => form.value.name.trim() || (importing.value ? workload.value?.name : managedPreview.value?.name || selectedApp.value?.repository?.split('/').filter(Boolean).at(-1)) || '')
const nameInvalid = computed(() => !!form.value.name.trim() && !/^[a-z0-9](?:[a-z0-9.-]{0,61}[a-z0-9])?$/.test(form.value.name.trim()))
const targetSummary = computed(() => [
  { label: '项目 / 应用', value: [projects.value.find(item => item.id === form.value.project_id)?.name, selectedApp.value?.name].filter(Boolean).join(' / ') },
  { label: '环境 / 命名空间', value: [environments.value.find(item => item.id === environmentId.value)?.name, selectedNamespace.value?.name].filter(Boolean).join(' / ') },
  { label: '服务名称', value: serviceName.value },
])
const canAdvance = computed(() => {
  if (busy.value || loading.value || scopeLoading.value || !selectionReady.value || nameInvalid.value) return false
  if (!importing.value) return step.value !== 3 || !!managedPreview.value?.preview_token
  if (step.value === 1) return source.value === 'cluster' || !!yaml.value.trim()
  return step.value === 0 || !!(workload.value && container.value && importPreview.value?.source_hash)
})
const confirmText = computed(() => {
  if (step.value === 3) return importing.value ? '确认纳管' : managedPreview.value?.ready ? '创建托管服务' : '登记待补服务'
  if (step.value === 1 && importing.value) return '分析工作负载'
  if (step.value === 2) return importing.value ? '预览纳管' : '预览清单'
  return '下一步'
})
const { clean } = useDraft(computed(() => ({
  environment: environmentId.value, form: form.value, source: source.value, yaml: yaml.value,
  workload: workloadKey.value, container: container.value, overrides: bindingOverrides.value,
})))
function soleOrSelected<T extends Named>(items: T[], id?: number) {
  return items.some(item => item.id === id) ? id : items.length === 1 ? items[0]!.id : undefined
}
function chooseProject(id: number) {
  form.value.project_id = id
  form.value.app_id = soleOrSelected(apps.value)
  form.value.namespace_id = soleOrSelected(namespaces.value)
}
function changeMode(method: 'new' | 'import') {
  if (!busy.value && route.params.method !== method) void router.replace({path: '/services/' + method, query: route.query})
}
watch(importing, () => { step.value = 0; error.value = ''; invalidate() })
function invalidate() {
  managedPreview.value = undefined
  importPreview.value = undefined
  workloadKey.value = ''
  container.value = ''
}
watch([environmentId, () => form.value.namespace_id, source, yaml], invalidate, {flush: 'sync'})
watch(() => form.value.app_id, () => { managedPreview.value = undefined }, {flush: 'sync'})
function copyDefaults() {
  bindings.value = defaults.value.map(binding => ({
    key: ++bindingKey,
    resource_id: binding.resource_id,
    alias: binding.alias || '',
    version: binding.version,
  }))
}
function restoreDefaults() {
  copyDefaults()
  editingBindings.value = false
}
watch([environmentId, () => form.value.namespace_id], restoreDefaults)
function editBindings() {
  copyDefaults()
  editingBindings.value = true
}
function addBinding() {
  bindings.value.push({ key: ++bindingKey, alias: '' })
}
function chooseResource(binding: BindingDraft, id: number) {
  binding.resource_id = id
  binding.version = candidates.value.find(item => item.id === id)?.version
}
function bindingLabel(binding: Binding) {
  const resource = resources.value.find(item => item.id === binding.resource_id)
  return binding.name || resource?.name || '资源 #' + binding.resource_id
}
function namespaceLabel(namespace: Namespace) {
  return namespace.cluster_name ? namespace.cluster_name + ' / ' + namespace.name : namespace.name
}
function workloadIdentity(item: ImportedWorkload) {
  return item.kind + '/' + item.name
}
function chooseWorkload(key: string) {
  workloadKey.value = key
  const containers = workload.value?.containers || []
  container.value = containers.length === 1 ? containers[0]!.name : ''
}


let scopeController: AbortController | undefined, loadController: AbortController | undefined
let initializing = true
async function loadScope() {
  scopeController?.abort()
  const controller = new AbortController()
  scopeController = controller
  scopeLoading.value = true
  scopeError.value = ''
  try {
    const result = await api.get<{ projects: Named[]; apps: Application[]; environments: Named[]; namespaces: (Namespace & {environment_id: number})[] }>(
      '/api/workspace/context', {}, controller.signal)
    if (controller.signal.aborted) return
    scope.value = result
    const available = new Set(result.namespaces.filter(ns => session.scoped('namespace', ns.id, 'service.create')).map(ns => ns.environment_id))
    environments.value = result.environments.filter(env => session.global('service.create') || available.has(env.id))
    const requestedEnvironment = routeId(route.query.environment_id)
    unavailableTarget.value = !!requestedEnvironment && !environments.value.some(env => env.id === requestedEnvironment)
    if (fromBindings.value && unavailableTarget.value) {
      throw new Error('当前环境不可接入服务')
    }
    if (!form.value.project_id && form.value.app_id) form.value.project_id = result.apps.find(app => app.id === form.value.app_id)?.project_id
    if (!result.projects.some(project => project.id === form.value.project_id)) {
      const withApps = new Set(result.apps.map(app => app.project_id))
      form.value.project_id = soleOrSelected(result.projects.filter(project => withApps.has(project.id))) ?? soleOrSelected(result.projects)
    }
    form.value.app_id = soleOrSelected(apps.value, form.value.app_id)
    const initialEnvironment = environmentId.value || result.namespaces.find(ns => ns.id === form.value.namespace_id)?.environment_id
    environmentId.value = unavailableTarget.value ? undefined : soleOrSelected(environments.value, initialEnvironment)
    if (!environmentId.value) { clean(); initializing = false }
  } catch (reason) {
    if (!controller.signal.aborted) scopeError.value = reason instanceof Error ? reason.message : '读取服务归属失败'
  } finally {
    if (!controller.signal.aborted) scopeLoading.value = false
  }
}
async function load() {
  loadController?.abort()
  const id = environmentId.value
  catalog.value = undefined
  loading.value = false
  loadError.value = ''
  if (!scope.value || !id || scopeError.value) return
  const current = new AbortController()
  loadController = current
  loading.value = true
  try {
    const result = await api.get<Catalog>('/api/environments/' + id + '/app-bindings', {}, current.signal)
    if (current.signal.aborted) return
    catalog.value = result
    form.value.project_id = soleOrSelected(projects.value, form.value.project_id)
    form.value.app_id = soleOrSelected(apps.value, form.value.app_id)
    form.value.namespace_id = soleOrSelected(namespaces.value, form.value.namespace_id)
    if (initializing) { clean(); initializing = false }
  } catch (reason) {
    if (!current.signal.aborted) loadError.value = reason instanceof Error ? reason.message : '读取目标环境失败'
  } finally {
    if (!current.signal.aborted) loading.value = false
  }
}
void loadScope()
watch([environmentId, scope], load)
onScopeDispose(() => { scopeController?.abort(); loadController?.abort() })
function workspaceLink(tab: 'bindings' | 'resources', panel?: string, unitId?: number) {
  return {
    path: '/environments/' + environmentId.value,
    query: {
      tab,
      panel,
      project_id: form.value.project_id,
      app_id: form.value.app_id,
      unit_id: unitId,
    },
  }
}
function managedRequest(): ManagedRequest {
  const { project_id, app_id, namespace_id, name, workload_kind } = form.value
  if (!project_id || !app_id || !namespace_id || !selectionReady.value) {
    throw new Error('请选择应用及项目已获分配的目标命名空间')
  }
  const overrides = bindingOverrides.value?.map(binding => {
    if (!binding.resource_id || !candidates.value.some(resource => resource.id === binding.resource_id)) {
      throw new Error('请为每条绑定选择当前命名空间可用的资源')
    }
    return { ...binding, resource_id: binding.resource_id }
  })
  return {
    project_id,
    app_id,
    namespace_id,
    name: name.trim() || undefined,
    workload_kind,
    bindings: overrides,
  }
}
function importSource() {
  return { source: source.value === 'cluster' ? 'cluster' : yaml.value.trim() }
}

function goStep(index: number) {
  if (index < 0 || index > 3) return
  step.value = index
  error.value = ''
}
function previous(index = step.value - 1) {
  if (busy.value || index >= step.value) return
  if (index < 3) managedPreview.value = undefined
  goStep(index)
}
async function advance() {
  if (!canAdvance.value) return
  if (step.value === 3) { await save(); return }
  const analyzeWorkload = importing.value && step.value === 1
  const previewManifest = !importing.value && step.value === 2
  if (!analyzeWorkload && !previewManifest) { goStep(step.value + 1); return }
  error.value = ''
  busy.value = true
  try {
    if (analyzeWorkload) {
      const result = await api.post<ImportPreview>('/api/namespaces/' + form.value.namespace_id + '/imports/analyze', importSource())
      if (!active) return
      const previousKey = workloadKey.value, previousContainer = container.value
      importPreview.value = result
      if (!result.items.length) { error.value = '没有找到 Deployment 或 DaemonSet。请检查命名空间或更换工作负载来源。'; return }
      const found = result.items.find(item => workloadIdentity(item) === previousKey) || (result.items.length === 1 ? result.items[0] : undefined)
      chooseWorkload(found ? workloadIdentity(found) : '')
      if (found?.containers.some(item => item.name === previousContainer)) container.value = previousContainer
    } else {
      const result = await api.post<ManagedPreview>('/api/environments/' + environmentId.value + '/app-bindings/preview', managedRequest())
      if (!active) return
      managedPreview.value = result
    }
    goStep(step.value + 1)
  } catch (reason) {
    if (active) error.value = reason instanceof Error ? reason.message : '预览失败'
  } finally {
    busy.value = false
  }
}
// 纳管完成后的配置建议（只建议、不自动写入，需具备相应权限的用户逐项确认）。
interface ImportSuggestion {
  type: 'app_tier_target' | 'project_registry_grant' | 'environment_slot'
  allowed?: boolean
  app_id?: number; app_name?: string; tier?: string; organization?: string; repository?: string
  current_organization?: string; current_repository?: string
  project_id?: number; registry_id?: number; registry_name?: string
  environment_id?: number; requirement?: string; target_name?: string
  done?: boolean
}
const importedServiceId = ref<number>()
const importSuggestions = ref<ImportSuggestion[]>([])
const tierNames: Record<string, string> = { dev: '开发', test: '测试', prod: '生产' }
async function applySuggestion(item: ImportSuggestion) {
  if (busy.value || !item.allowed) return
  busy.value = true
  error.value = ''
  try {
    if (item.type === 'app_tier_target') {
      await api.put(`/api/apps/${item.app_id}/tier-targets/${item.tier}`, { organization: item.organization, repository: item.repository || '' })
    } else if (item.type === 'project_registry_grant') {
      await api.post(`/api/projects/${item.project_id}/registry-orgs/grant`, { registry_id: item.registry_id, organization: item.organization })
    }
    item.done = true
    invalidateWorkspace()
  } catch (e) {
    error.value = errorMessage(e, '操作失败')
  } finally {
    busy.value = false
  }
}
async function save() {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try {
    let unitId: number
    if (importing.value) {
      const selected = workload.value
      if (!importPreview.value || !selected || !container.value) throw new Error('请选择工作负载和目标容器')
      const result = await api.post<{ items: { service_id?: number; message?: string; detected_organization?: string; suggestions?: ImportSuggestion[] }[] }>(
        '/api/namespaces/' + form.value.namespace_id + '/imports/apply',
        {
          ...importSource(),
          source_hash: importPreview.value.source_hash,
          selections: [{
            kind: selected.kind,
            name: selected.name,
            service_name: form.value.name.trim() || selected.name,
            container: container.value,
            app_id: form.value.app_id,
          }],
        },
      )
      if (!result.items[0]?.service_id) throw new Error(result.items[0]?.message || '纳管失败')
      unitId = result.items[0].service_id
      if (active) ElMessage.success('服务已纳管')
      const suggestions = result.items[0].suggestions || []
      if (active && suggestions.length) {
        clean()
        invalidateWorkspace()
        importedServiceId.value = unitId
        importSuggestions.value = suggestions
        return
      }
    } else {
      if (!managedPreview.value?.preview_token) throw new Error('请重新预览托管清单')
      const path = '/api/environments/' + environmentId.value + '/app-bindings'
      const payload = { ...managedRequest(), preview_token: managedPreview.value.preview_token }
      const result = await api.post<{ id?: number; service_id?: number; ready: boolean }>(path, payload, {
        'Idempotency-Key': operation.key(path, payload),
      })
      unitId = Number(result.service_id || result.id)
      if (!unitId) throw new Error('登记未返回部署单元，请重试')
      operation.done(path, payload)
      if (active) ElMessage.success(result.ready ? '托管服务已登记' : '服务已登记，补齐所需资源后可发布')
    }
    if (!active) return
    clean()
    invalidateWorkspace()
    await router.push(fromBindings.value ? workspaceLink('bindings', undefined, unitId) : '/services/' + unitId)
  } catch (e) {
    error.value = e instanceof Error ? e.message : '保存失败'
  } finally {
    busy.value = false
  }
}

function leave() {
  if (busy.value) return
  void router.push(fromBindings.value && environmentId.value ? workspaceLink('bindings') : { path: '/services', query: {
    project_id: route.query.project_id, app_id: route.query.app_id, environment_id: route.query.environment_id, namespace_id: route.query.namespace_id,
  } })
}
</script>

<template>
  <section v-if="importedServiceId" class="hi-card stack import-done" aria-label="纳管完成">
    <h2 class="section-title">服务已纳管，建议补齐以下配置</h2>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <div v-for="(item, index) in importSuggestions" :key="index" class="suggestion">
      <span v-if="item.type === 'app_tier_target'">应用 {{ item.app_name }} 的{{ tierNames[item.tier || ''] || item.tier }}镜像位置设为
        <b class="mono">{{ item.organization }}/{{ item.repository || item.current_repository }}</b>
        <small class="muted">（当前 {{ item.current_organization || '未配置' }}/{{ item.current_repository }}）</small></span>
      <span v-else-if="item.type === 'project_registry_grant'">项目授权使用「{{ item.registry_name }}」的组织 <b class="mono">{{ item.organization }}</b></span>
      <span v-else>环境尚未绑定{{ item.requirement === 'cluster' ? '集群' : '目标镜像仓库' }}{{ item.target_name ? '（' + item.target_name + '）' : '' }}</span>
      <el-tag v-if="item.done" size="small" type="success" effect="light">已完成</el-tag>
      <el-button v-else-if="item.type === 'environment_slot' && item.allowed" link type="primary"
        @click="router.push({ path: '/environments/' + item.environment_id, query: { tab: 'resources', panel: 'slots' } })">去环境预制资源</el-button>
      <el-button v-else-if="item.allowed" type="primary" plain size="small" :loading="busy" @click="applySuggestion(item)">{{ item.type === 'project_registry_grant' ? '授权' : '应用' }}</el-button>
      <small v-else class="muted">需要{{ item.type === 'app_tier_target' ? '应用管理' : item.type === 'project_registry_grant' ? '项目管理' : '环境配置' }}权限</small>
    </div>
    <div class="table-actions">
      <el-button type="primary" @click="router.push('/services/' + importedServiceId)">进入服务详情</el-button>
    </div>
  </section>
  <TaskWizard v-else class="service-wizard" :title="title" :steps="steps" :step="step" :busy="busy" :disabled="!canAdvance"
    step-label="服务接入步骤" :body-heading="step === 0 ? '方式' : undefined" :confirm-text="confirmText" :cancel-text="fromBindings ? '返回资源绑定' : '返回服务管理'"
    @submit="advance" @previous="previous" @cancel="leave">
        <el-alert v-if="scopeError || loadError" :title="scopeError || loadError" type="error" :closable="false" show-icon>
          <el-button link type="primary" @click="scopeError ? loadScope() : load()">重试</el-button>
        </el-alert>

        <template v-if="step === 0">
          <div role="radiogroup" aria-label="服务接入方式" class="method-options">
            <label v-for="method in [
              { value: 'new' as const, name: '托管新服务', detail: '按环境和应用模板创建工作负载及配套资源。' },
              { value: 'import' as const, name: '纳管已有服务', detail: '关联集群中的工作负载，发布时更新指定容器镜像。' },
            ]" :key="method.value" :class="{ selected: importing === (method.value === 'import') }">
              <input type="radio" name="access-method" :checked="importing === (method.value === 'import')" @change="changeMode(method.value)" />
              <span><strong>{{ method.name }}</strong><small>{{ method.detail }}</small></span>
            </label>
          </div>
          <el-form label-position="top" class="wizard-targets" :disabled="scopeLoading || !!scopeError">
            <el-form-item label="项目" required>
              <el-select :model-value="form.project_id" @update:model-value="chooseProject" aria-label="项目" placeholder="选择项目" filterable>
                <el-option v-for="p in projects" :key="p.id" :label="p.name" :value="p.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="应用（镜像仓库）" required>
              <el-select v-model="form.app_id" aria-label="应用" :placeholder="form.project_id ? '选择应用' : '先选择项目'" :disabled="!form.project_id" filterable>
                <el-option v-for="a in apps" :key="a.id" :label="a.repository ? appLabel(a) + ' · ' + a.repository : appLabel(a)" :value="a.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="目标环境" required>
              <el-select v-model="environmentId" aria-label="目标环境" placeholder="选择环境" :disabled="fromBindings" filterable>
                <el-option v-for="env in environments" :key="env.id" :value="env.id" :label="env.name" />
              </el-select>
            </el-form-item>
            <el-form-item label="目标命名空间" required>
              <el-select v-model="form.namespace_id" aria-label="目标命名空间" :loading="loading"
                :placeholder="!environmentId ? '先选择环境' : !form.project_id ? '先选择项目' : '选择已分配的命名空间'"
                :disabled="loading || !namespaces.length" filterable>
                <el-option v-for="ns in namespaces" :key="ns.id" :label="namespaceLabel(ns)" :value="ns.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="服务名称" :error="nameInvalid ? '请使用 1–63 位小写字母、数字、点或连字符，首尾为字母或数字' : ''">
              <el-input v-model="form.name" aria-label="服务名称" maxlength="63" :placeholder="namePlaceholder" />
            </el-form-item>
          </el-form>
          <p v-if="!scopeLoading && !scopeError && !environments.length" class="empty-target">暂无可接入服务的环境。<RouterLink to="/environments">查看环境</RouterLink></p>
          <p v-else-if="unavailableTarget && !environmentId && !scopeError" class="empty-target">原先选定的环境不可用，请重新选择目标环境。</p>
          <p v-else-if="catalog && form.project_id && !namespaces.length" class="empty-target">当前项目在该环境中没有可创建服务的命名空间。<RouterLink :to="workspaceLink('resources', 'namespaces')">查看命名空间分配</RouterLink></p>
          <p v-if="!scopeLoading && !scopeError && !projects.length" class="empty-target">当前账号没有可选项目。</p>
          <p v-else-if="!scopeLoading && form.project_id && !apps.length" class="empty-target">该项目尚无可选应用。<RouterLink :to="{path: '/products', query:{ project_id:form.project_id }}">查看应用管理</RouterLink></p>
          <template v-if="!importing">
            <h3>部署模板</h3>
            <ServiceTemplateSummary :summary="template" :link="templateLink" :loading="templateLoading" :error="templateError" @retry="retryTemplate" />
          </template>
          <p v-else class="import-note">支持纳管 Deployment / DaemonSet，自动识别容器所属镜像仓库与组织。</p>
        </template>

        <template v-else-if="step === 1">
          <dl class="wizard-facts">
            <div><dt>目标集群</dt><dd>{{ selectedNamespace?.cluster_name || '—' }}</dd></div>
            <div><dt>命名空间</dt><dd>{{ selectedNamespace?.name }}</dd></div>
            <div><dt>应用</dt><dd>{{ selectedApp?.name }}</dd></div>
          </dl>
          <template v-if="importing">
            <h3>工作负载来源</h3>
            <div role="radiogroup" aria-label="工作负载来源" class="method-options">
              <label :class="{selected:source === 'cluster'}"><input v-model="source" type="radio" name="workload-source" value="cluster" :disabled="busy" /><span><strong>从集群发现</strong><small>读取目标命名空间中的工作负载与容器镜像。</small></span></label>
              <label :class="{selected:source === 'yaml'}"><input v-model="source" type="radio" name="workload-source" value="yaml" :disabled="busy" /><span><strong>导入 YAML</strong><small>从 Kubernetes 清单解析工作负载。</small></span></label>
            </div>
            <el-input v-if="source === 'yaml'" v-model="yaml" type="textarea" aria-label="Kubernetes 工作负载清单" :rows="9" :disabled="busy" placeholder="粘贴 Deployment、DaemonSet 或包含两者的 List 清单" />
          </template>
          <template v-else>
            <h3>工作负载类型</h3>
            <div role="radiogroup" aria-label="工作负载类型" class="method-options kind-options">
              <label v-for="option in [
                { kind: undefined, title: '继承模板', detail: '由环境与应用模板决定工作负载类型。' },
                { kind: 'Deployment' as const, title: 'Deployment', detail: '按副本数运行，支持滚动更新。' },
                { kind: 'DaemonSet' as const, title: 'DaemonSet', detail: '在符合调度条件的每个节点上运行。' },
              ]" :key="option.title" :class="{selected:form.workload_kind === option.kind}">
                <input type="radio" name="workload-kind" :checked="form.workload_kind === option.kind" @change="form.workload_kind = option.kind" />
                <span><strong>{{ option.title }}</strong><small>{{ option.detail }}</small></span>
              </label>
            </div>
            <h3>生效模板</h3>
            <ServiceTemplateSummary :summary="template" :link="templateLink" :loading="templateLoading" :error="templateError" @retry="retryTemplate" />
          </template>
        </template>

        <template v-else-if="step === 2 && importing && importPreview">
          <el-form class="container-select" label-position="top">
            <el-form-item label="工作负载" required>
              <el-select :model-value="workloadKey" aria-label="工作负载" filterable placeholder="选择已解析的工作负载" @update:model-value="chooseWorkload">
                <el-option v-for="item in importPreview.items" :key="workloadIdentity(item)" :value="workloadIdentity(item)" :label="item.kind + ' / ' + item.name" />
              </el-select>
            </el-form-item>
          </el-form>
          <h3>目标容器</h3>
          <div v-if="workload?.containers.length" class="container-list" role="radiogroup" aria-label="目标容器">
            <label v-for="item in workload.containers" :key="item.name" :class="{ selected: container === item.name }">
              <input v-model="container" type="radio" name="target-container" :value="item.name" />
              <span>
                <strong>{{ item.name }}</strong>
                <small>{{ item.image }}</small>
                <small v-if="item.organization || item.registry_name || item.repository">
                  <template v-if="item.registry_name">仓库 {{ item.registry_name }}</template>
                  <template v-else-if="item.registry_host">仓库 {{ item.registry_host }}</template>
                  <template v-if="item.organization">{{ (item.registry_name || item.registry_host) ? ' · ' : '' }}组织 {{ item.organization }}</template>
                  <template v-if="item.repository">{{ (item.registry_name || item.registry_host || item.organization) ? ' · ' : '' }}路径 {{ item.repository }}</template>
                </small>
              </span>
            </label>
          </div>
          <p v-else class="muted">{{ workload ? '此工作负载没有可纳管的容器，请选择其他工作负载。' : '选择工作负载后可查看容器及当前镜像。' }}</p>
          <el-alert v-if="matchedApp" type="info" show-icon :closable="false" :title="`检测到镜像路径匹配应用「${matchedApp.name}」`">
            <el-button link type="primary" @click="form.app_id = matchedApp.id">切换至「{{ matchedApp.name }}」</el-button>
          </el-alert>
        </template>

        <template v-else-if="step === 2">
          <h3>应用配置要求</h3>
          <el-alert v-if="templateError" :title="templateError" type="warning" :closable="false"><el-button link @click="retryTemplate">重新加载模板</el-button></el-alert>
          <dl v-else class="wizard-facts">
            <div v-for="entry in declaredConfig" :key="entry.label"><dt>{{ entry.label }}</dt><dd>{{ templateLoading ? '读取中…' : entry.values.join('、') || '未指定' }}</dd></div>
          </dl>
        <div class="binding-header">
          <h3>资源绑定</h3>
          <el-button v-if="editingBindings" :disabled="busy" @click="restoreDefaults">恢复环境默认</el-button>
          <el-button v-else-if="candidates.length" :disabled="busy" @click="editBindings">调整绑定</el-button>
        </div>
        <template v-if="editingBindings">
          <div v-for="(binding, index) in bindings" :key="binding.key" class="binding-row">
            <el-select
              :model-value="binding.resource_id"
              @update:model-value="chooseResource(binding, $event)"
              :aria-label="'资源 ' + (index + 1)"
              placeholder="选择资源"
              filterable
              :disabled="busy"
            >
              <el-option v-for="item in candidates" :key="item.id" :value="item.id" :label="item.name + ' · ' + item.type" />
            </el-select>
            <el-input v-model="binding.alias" :aria-label="'资源用途 ' + (index + 1)" placeholder="资源别名（可选）" maxlength="63" :disabled="busy" />
            <span class="muted">{{ binding.version ? 'v' + binding.version : '—' }}</span>
            <el-button link type="danger" :disabled="busy" @click="bindings.splice(index, 1)">移除</el-button>
          </div>
          <el-button link type="primary" :disabled="busy" @click="addBinding">新增资源绑定</el-button>
        </template>
        <ul v-else-if="defaults.length" class="binding-summary">
          <li v-for="binding in defaults" :key="binding.resource_id + ':' + binding.alias">
            <span>{{ bindingLabel(binding) }}</span>
            <small v-if="binding.alias || binding.requirement || binding.type" class="muted">{{ binding.alias || binding.requirement || binding.type }}</small>
            <el-tag v-if="binding.version" size="small" type="info">v{{ binding.version }}</el-tag>
          </li>
        </ul>
        <p v-else class="muted no-bindings">该命名空间暂无默认资源绑定。<RouterLink :to="workspaceLink('resources', 'catalog')">查看资源台账</RouterLink></p>
        </template>

        <template v-else-if="step === 3">
          <dl class="wizard-facts">
            <div v-for="entry in targetSummary" :key="entry.label"><dt>{{ entry.label }}</dt><dd>{{ entry.value || '—' }}</dd></div>
          </dl>
          <template v-if="importing && workload">
            <h3>工作负载与镜像</h3>
            <dl class="wizard-facts">
              <div><dt>工作负载</dt><dd>{{ workload.kind }} / {{ workload.name }}</dd></div>
              <div><dt>目标容器</dt><dd>{{ container }}</dd></div>
              <div><dt>当前镜像</dt><dd>{{ selectedContainer?.image }}</dd></div>
              <div v-if="selectedContainer?.registry_name || selectedContainer?.registry_host"><dt>镜像仓库</dt><dd>{{ selectedContainer.registry_name || selectedContainer.registry_host }}</dd></div>
              <div v-if="selectedContainer?.organization"><dt>镜像组织</dt><dd>{{ selectedContainer.organization }}</dd></div>
            </dl>
            <p class="import-note">确认后登记镜像发布关系，并自动同步识别出的镜像组织。</p>
          </template>
          <template v-else-if="managedPreview">
            <el-alert v-if="!managedPreview.ready" title="必需资源待补，暂不可发布" type="warning" show-icon :closable="false">
              <ul v-if="managedPreview.missing?.length" class="missing-list"><li v-for="item in new Set(managedPreview.missing)" :key="item">{{ item }}</li></ul>
              <p>可以先登记服务，补齐资源后再发布。</p>
            </el-alert>
            <h3>待发布清单 <small>{{ managedPreview.workload_kind }}</small></h3>
            <p v-if="!managedPreview.objects?.length" class="muted">当前预览未生成资源对象。</p>
            <details v-for="object in managedPreview.objects" :key="object.kind + '/' + object.metadata.name" class="manifest-object">
              <summary>{{ object.kind }} / {{ object.metadata.name }}</summary><pre class="code">{{ JSON.stringify(object, null, 2) }}</pre>
            </details>
            <h3 v-if="managedPreview.bindings?.length">生效资源绑定</h3>
            <ul v-if="managedPreview.bindings?.length" class="binding-summary">
              <li v-for="binding in managedPreview.bindings" :key="binding.resource_id + ':' + binding.alias">
                <span>{{ bindingLabel(binding) }}</span><small>{{ binding.alias || binding.requirement || binding.type }}</small>
                <el-tag v-if="binding.version" size="small" type="info">v{{ binding.version }}</el-tag>
              </li>
            </ul>
          </template>
        </template>
        <el-alert v-if="error" :title="error" type="error" role="alert" :closable="false" show-icon />
  </TaskWizard>
</template>

<style scoped>
.service-wizard { min-width: 0; color: var(--hi-text-1); }
.service-wizard h3 { margin: 0; font-size: 14px; }
.method-options { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.kind-options { grid-template-columns: repeat(3, minmax(0, 1fr)); }
.method-options label, .container-list label { display: flex; align-items: flex-start; gap: 10px; padding: 14px 16px; border: 1px solid var(--hi-border); border-radius: 5px; cursor: pointer; }
.method-options .selected, .container-list .selected { border-color: var(--el-color-primary); }
.method-options .selected strong, .container-list .selected strong { color: var(--el-color-primary); }
.service-wizard input[type=radio] { margin: 3px 0 0; flex: none; accent-color: var(--el-color-primary); }
.method-options small, .container-list small { display: block; font-size: 12px; color: var(--hi-text-2); margin-top: 5px; line-height: 1.5; overflow-wrap: anywhere; }
.wizard-targets { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr)); align-items: start; gap: 16px; }
.wizard-targets .el-form-item, .container-select .el-form-item { margin: 0; min-width: 0; }
.wizard-targets .el-form-item.is-error { margin-bottom: 16px; }
.wizard-targets :deep(.el-select), .container-select :deep(.el-select) { width: 100%; }
.wizard-facts { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 16px; margin: 0; background: var(--hi-bg-soft); padding: 14px 16px; border-radius: 4px; }
.wizard-facts dt { font-size: 12px; color: var(--hi-text-2); }
.wizard-facts dd { margin: 6px 0 0; overflow-wrap: anywhere; }
.import-note { margin: 0; border-left: 3px solid var(--el-color-primary-light-5); background: var(--hi-bg-soft); padding: 13px 16px; }
.import-note p { margin: 6px 0 0; color: var(--hi-text-2); }
.container-select { max-width: 620px; }
.container-list { display: grid; gap: 8px; }
.empty-target, .missing-list, .no-bindings { margin: 0; }
.binding-header, .binding-row { display: flex; align-items: center; gap: 12px; }
.binding-header { justify-content: space-between; }
.binding-row .el-select { flex: 2; }
.binding-row .el-input { flex: 1; }
.binding-summary { display: flex; flex-wrap: wrap; gap: 8px; margin: 0; padding: 0; list-style: none; }
.binding-summary li { display: flex; align-items: center; gap: 6px; border: 1px solid var(--hi-border-light); padding: 5px 8px; border-radius: 4px; overflow-wrap: anywhere; }
.manifest-object { border: 1px solid var(--hi-border-light); border-radius: 4px; }
.manifest-object summary { cursor: pointer; padding: 9px 12px; overflow-wrap: anywhere; }
.manifest-object pre { margin: 0; }
@media (max-width: 1199px) { .wizard-targets { grid-template-columns: repeat(3, minmax(0, 1fr)); } }
@media (max-width: 767px) {
  .wizard-targets { grid-template-columns: minmax(0, 1fr); }
  .method-options, .kind-options, .wizard-facts { grid-template-columns: 1fr; gap: 8px; }
  .method-options label { padding: 10px 12px; }
  .binding-row { flex-wrap: wrap; }
  .binding-row .el-select { flex-basis: 100%; }
}
@media (max-width: 479px) { .wizard-targets { gap: 10px; } .wizard-targets .el-form-item:last-child { grid-column: 1 / -1; } }
@media (max-width: 339px) { .wizard-targets { grid-template-columns: 1fr; } }
.import-done { max-width: 960px; }
.suggestion { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; padding: 10px 0; border-bottom: 1px solid var(--hi-border-light); }
.suggestion .mono { overflow-wrap: anywhere; }
</style>
