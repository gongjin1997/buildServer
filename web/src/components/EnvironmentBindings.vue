<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowDown, Check, Delete, Document, EditPen, Folder, FolderOpened, Grid, Plus, Search } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import EmptyState from './EmptyState.vue'
import BindingCheckStatus from './BindingCheckStatus.vue'
import EnvironmentConfigTransfer from './EnvironmentConfigTransfer.vue'
import ServiceLiveConfig from './ServiceLiveConfig.vue'
import Fields, { type Field } from './Fields.vue'

interface BindingCatalog {
  projects: Row[]
  apps: Row[]
  units: Row[]
  namespaces: Row[]
  project_namespaces: Row[]
  resources: Row[]
}
interface Selection {
  project?: Row
  app?: Row
  unit?: Row
}
const props = defineProps<{ environmentId: number }>()
const route = useRoute(), router = useRouter(), session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId)
const catalog = ref<BindingCatalog>()
const loading = ref(false), loadError = ref('')
const editor = ref<Row>(), draft = ref<Row>({ bindings: [], attributes: {} })
const detailBusy = ref(false), busy = ref(false), error = ref('')
const pendingChecks = ref(new Set<string>())
const checkErrors = ref<Record<string, string>>({})
const { clean, dirty, allowed } = useDraft(draft)
const resourceTypeNames: Record<string, string> = {
  gauss_cluster: 'GaussDB 实例', gauss_db: 'GaussDB 数据库', gauss_user: 'GaussDB 账号', gauss_schema: 'GaussDB Schema',
  mysql: 'MySQL', postgres: 'PostgreSQL', redis: 'Redis 缓存', kafka: 'Kafka', rocketmq: 'RocketMQ',
  obs: 'OBS 对象存储', sfs: 'SFS 文件存储', elb: 'ELB 负载均衡', elb_certificate: 'ELB 证书',
  iam_endpoint: 'IAM 认证端点', nacos: 'Nacos 注册中心', elasticsearch: 'Elasticsearch',
  swr: 'SWR 镜像仓库', cluster: 'CCE 集群', custom: '自定义资源',
}
function resourceTypeLabel(type?: string) {
  return type ? resourceTypeNames[type] || type : '—'
}
const appResourceTypes = new Set(['gauss_db', 'gauss_user', 'gauss_schema', 'image_secret', 'namespace', 'kafka_app'])
function resourceCategoryLabel(type?: string) {
  if (!type) return ''
  return appResourceTypes.has(type) ? '应用资源' : '基础设施'
}
let controller: AbortController | undefined
let detail: AbortController | undefined
onScopeDispose(() => { controller?.abort(); detail?.abort(); clearTimeout(searchTimer) })

async function reload() {
  controller?.abort()
  const request = new AbortController()
  controller = request
  loading.value = true
  loadError.value = ''
  try {
    const value = await api.get<BindingCatalog>(base.value + '/app-bindings', {}, request.signal)
    if (!request.signal.aborted) catalog.value = value
  } catch (e) {
    if (!request.signal.aborted) loadError.value = errorMessage(e, '资源绑定目录加载失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
watch(base, () => {
  catalog.value = undefined
  void reload()
}, { immediate: true })
defineExpose({ reload })

const search = ref(typeof route.query.tree_q === 'string' ? route.query.tree_q : '')
let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(() => route.query.tree_q, (value) => {
  const next = typeof value === 'string' ? value : ''
  if (next !== search.value) search.value = next
})
watch(search, (term) => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    const current = typeof route.query.tree_q === 'string' ? route.query.tree_q : ''
    if (term !== current) void router.replace({ query: { ...route.query, tree_q: term || undefined } })
  }, 180)
})
const term = computed(() => search.value.trim().toLocaleLowerCase())
function matches(record: Row) {
  return [record.name, record.repository, record.slug, record.namespace_name]
    .some((value) => String(value || '').toLocaleLowerCase().includes(term.value))
}

const projects = computed(() => (catalog.value?.projects || []).map((project) => ({
  project,
  apps: (catalog.value?.apps || []).filter((app) => app.project_id === project.id).map((app) => ({
    app,
    units: (catalog.value?.units || []).filter((unit) => unit.app_id === app.id),
  })),
})))
const visibleProjects = computed(() => projects.value.flatMap(({ project, apps }) => {
  const visibleApps = matches(project) ? apps : apps.flatMap(({ app, units }) => {
    const visibleUnits = matches(app) ? units : units.filter(matches)
    return matches(app) || visibleUnits.length ? [{ app, units: visibleUnits }] : []
  })
  return matches(project) || visibleApps.length ? [{ project, apps: visibleApps }] : []
}))
const storageKey = computed(() => 'swr-v4:bindings:' + (session.user?.id ?? 'session') + ':' + props.environmentId)
function storedSelection(): { project?: number; app?: number; unit?: number } {
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey.value) || '{}')
    return typeof saved === 'number' ? { unit: saved } : saved || {}
  } catch { return {} }
}
const selection = computed<Selection>(() => {
  const hasBookmark = route.query.unit_id || route.query.project_id || route.query.app_id
  const saved = hasBookmark ? {} : storedSelection()
  const unitId = Number(route.query.unit_id) || saved.unit
  const projectId = Number(route.query.project_id) || saved.project
  const appId = Number(route.query.app_id) || saved.app
  const requested = catalog.value?.units.find((row) => row.id === unitId
    && (!projectId || row.project_id === projectId) && (!appId || row.app_id === appId))
  const project = projects.value.find((row) => row.project.id === (projectId || requested?.project_id))
    ?? projects.value.find((row) => row.apps.some(({ app }) => app.id === appId))
    ?? projects.value.find((row) => row.apps.some(({ units }) => units.length))
    ?? projects.value.find((row) => row.apps.length)
    ?? projects.value[0]
  const app = project?.apps.find((row) => row.app.id === (appId || requested?.app_id))
    ?? project?.apps.find(({ units }) => units.length) ?? project?.apps[0]
  return { project: project?.project, app: app?.app, unit: requested ?? app?.units[0] }
})
const selectedProject = computed(() => selection.value.project)
const selectedApp = computed(() => selection.value.app)
const selectedUnit = computed(() => selection.value.unit)
watch(selection, ({ project, app, unit }) => {
  if (!project) return
  try { localStorage.setItem(storageKey.value, JSON.stringify({ project: project.id, app: app?.id, unit: unit?.id })) } catch { /* Storage is optional. */ }
}, { immediate: true })
const lookup = (rows: Row[] | undefined, id: number) => rows?.find((candidate) => candidate.id === id)
const projectNamespaces = computed(() => (catalog.value?.namespaces || []).filter((namespace) =>
  catalog.value?.project_namespaces.some((link) => link.project_id === selectedProject.value?.id && link.namespace_id === namespace.id),
))
const canCreate = computed(() => !!selectedApp.value
  && session.scoped('project', selectedApp.value.project_id, 'app.view')
  && projectNamespaces.value.some((ns) => ns.permissions?.['service.create'] ?? session.scoped('namespace', ns.id, 'service.create')))
const canAllocate = computed(() => session.global('project.manage'))
async function choose(project: Row, app?: Row, unit?: Row) {
  if (busy.value) return
  if (dirty.value && !(await allowed())) return
  treeOpen.value = false
  void router.replace({ query: { ...route.query, tab: 'bindings', project_id: project.id, app_id: app?.id, unit_id: unit?.id } })
}
function flow(mode: 'create' | 'import') {
  return { path: mode === 'create' ? '/services/new' : '/services/import', query: { from: 'bindings', environment_id: props.environmentId, project_id: selectedProject.value?.id, app_id: selectedApp.value?.id } }
}
const namespacesLink = computed(() => ({
  query: { ...route.query, tab: 'resources', panel: 'namespaces', project_id: selectedProject.value?.id, app_id: selectedApp.value?.id },
}))
const systemLink = (row: Row) => ({
  query: { tab: 'system', panel: 'unit', project_id: row.project_id, app_id: row.app_id, unit_id: row.id },
})

function unitAction(action: 'config' | 'objects' | 'detail') {
  const unit = selectedUnit.value
  if (!unit) return
  if (action === 'config') void router.push(systemLink(unit))
  else if (action === 'detail') void router.push('/environments/' + props.environmentId + '/services/' + unit.id)
  else void router.push({ query: { tab: 'application-resources', panel: 'manifests', project_id: unit.project_id, app_id: unit.app_id, unit_id: unit.id } })
}
const candidates = computed(() => (catalog.value?.resources || []).filter((r) =>
  r.scope_type !== 'namespace' || r.scope_id === editor.value?.namespace_id,
))
const attributes: Field[] = [
  { key: 'appId', label: '应用标识' },
  { key: 'opAccount', label: '运维账号' },
  { key: 'templateRenterScope', label: '模板租户范围' },
  { key: 'serviceCode', label: '服务编码' },
  { key: 'containerType', label: '容器类型' },
]
const attributeFields = computed(() => attributes.map((field) => {
  const inherited = editor.value?.own_attributes && !editor.value.own_attributes[field.key]
    ? editor.value.attributes?.[field.key] : undefined
  return inherited ? { ...field, placeholder: String(inherited), help: '沿用应用部署架构' } : field
}))
const writable = computed(() => !!editor.value && editor.value.mode !== 'image_only'
  && (editor.value.permissions?.['service.config'] ?? session.scoped('namespace', editor.value.namespace_id, 'service.config')))
const inheritedBindings = computed<Row[]>(() => (editor.value?.bindings || []).filter((row: Row) => row.architecture))
const checkScope = computed(() => base.value + '/units/' + editor.value?.id + '/bindings/')
const checkingUnit = computed(() => [...pendingChecks.value].some((key) => key.startsWith(checkScope.value)))
function checkKey(binding: Row) {
  return checkScope.value + binding.resource_id + '/' + binding.version
}
function samePin(left: Row, right: Row) {
  return left.resource_id === right.resource_id && left.version === right.version
}
function savedBinding(binding: Row): Row | undefined {
  return editor.value?.bindings?.find((row: Row) => samePin(row, binding) && !!row.architecture === !!binding.architecture
    && (row.alias ?? '') === (binding.alias ?? ''))
}
function canCheck(binding: Row) {
  const sameResource = draft.value.bindings.filter((row: Row) => row.resource_id === binding.resource_id).length
  return writable.value && !!binding.version && savedBinding(binding)?.has_check_permission === true
    && sameResource === (binding.architecture ? 0 : 1)
}
function storedBindings(record: Row) {
  return (record.bindings || []).filter((row: Row) => !row.architecture)
    .map(({ resource_id, alias, version }: Row) => ({ resource_id, alias, version }))
}
function storedAttributes(record: Row) {
  return Object.fromEntries(attributes.map(({ key }) => [key, (record.own_attributes ?? record.attributes)?.[key] ?? '']))
}
const editingIndex = ref<number>()
const treeOpen = ref(false)
const bindingRows = computed(() => [...draft.value.bindings as Row[], ...inheritedBindings.value])
function addBinding() {
  draft.value.bindings.push({ resource_id: undefined, alias: '' })
  editingIndex.value = draft.value.bindings.length - 1
}
function removeBinding(index: number) {
  draft.value.bindings.splice(index, 1)
  editingIndex.value = undefined
}
function resetDraft() {
  editingIndex.value = undefined
  draft.value = { bindings: storedBindings(editor.value || {}), attributes: storedAttributes(editor.value || {}) }
  clean()
}
async function loadUnit() {
  detail?.abort()
  const row = selectedUnit.value
  editor.value = undefined
  checkErrors.value = {}
  error.value = ''
  if (!row) {
    detailBusy.value = false
    return
  }
  if (row.mode === 'image_only') {
    editor.value = row
    resetDraft()
    detailBusy.value = false
    return
  }
  const request = new AbortController()
  detail = request
  detailBusy.value = true
  try {
    const record = await api.get(base.value + '/units/' + row.id, {}, request.signal)
    if (!request.signal.aborted) {
      editor.value = { ...row, ...record }
      resetDraft()
    }
  } catch (e) {
    if (!request.signal.aborted) error.value = errorMessage(e, '加载部署单元失败')
  } finally {
    if (!request.signal.aborted) detailBusy.value = false
  }
}
watch(() => [base.value, selectedUnit.value?.id], loadUnit, { immediate: true })
function setResource(binding: Row) {
  binding.version = lookup(candidates.value, binding.resource_id)?.version
}
function resourceName(binding: Row) {
  return lookup(candidates.value, binding.resource_id)?.name
    || editor.value?.bindings?.find((row: Row) => row.resource_id === binding.resource_id)?.name
    || '资源 #' + binding.resource_id
}
async function checkBinding(binding: Row) {
  const key = checkKey(binding)
  if (busy.value || pendingChecks.value.has(key) || !canCheck(binding)) return
  const scope = checkScope.value
  const revision = { resource_id: binding.resource_id, version: binding.version }
  pendingChecks.value.add(key)
  delete checkErrors.value[key]
  try {
    const result = await api.post(scope + revision.resource_id + '/check', { version: revision.version })
    if (editor.value && checkScope.value === scope) {
      editor.value.bindings = editor.value.bindings.map((row: Row) => samePin(row, revision) ? {
        ...row, check_status: result.status, check_message: result.message, checked_at: result.checked_at,
      } : row)
    }
  } catch (reason) {
    if (checkScope.value === scope) checkErrors.value[key] = reason instanceof Error ? reason.message : '资源检测请求失败'
  } finally {
    pendingChecks.value.delete(key)
  }
}
async function save() {
  if (busy.value || checkingUnit.value || !writable.value || !editor.value || !dirty.value) return
  const current = editor.value
  const bindings = draft.value.bindings as Row[]
  if (bindings.some((binding) => !binding.resource_id)) {
    error.value = '请选择每项绑定的资源，或移除未填写的绑定。'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const body: Row = { base_version: current.base_version ?? current.version }
    if (JSON.stringify(bindings) !== JSON.stringify(storedBindings(current))) {
      body.bindings = bindings.map((binding) => ({ ...binding, alias: binding.alias?.trim() || undefined }))
    }
    if (JSON.stringify(draft.value.attributes) !== JSON.stringify(storedAttributes(current))) {
      body.attributes = Object.fromEntries(Object.entries(draft.value.attributes).filter(([, value]) => String(value).trim()))
    }
    const saved = await api.put(base.value + '/units/' + current.id, body)
    if (selectedUnit.value?.id !== current.id) return
    editor.value = { ...current, ...saved }
    resetDraft()
    await reload()
    ElMessage.success('资源绑定已保存')
  } catch (e) {
    error.value = errorMessage(e, '保存资源绑定失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="stack" v-loading="loading">
    <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" show-icon>
      <el-button link type="primary" @click="reload">重试</el-button>
    </el-alert>
    <template v-if="catalog">
    <div class="table-toolbar binding-toolbar">
      <div class="filter-bar table-filters">
        <el-input v-model="search" :prefix-icon="Search" clearable placeholder="搜索项目、应用或部署单元" aria-label="搜索项目、应用或部署单元" />
      </div>
      <div class="table-actions">
        <div v-if="canCreate" class="env-tool-group">
          <RouterLink :to="flow('create')" class="el-button el-button--primary"><el-icon><Plus /></el-icon><span>托管</span></RouterLink>
          <RouterLink :to="flow('import')" class="el-button">纳管</RouterLink>
        </div>
        <div class="env-tool-group">
          <EnvironmentConfigTransfer :environment-id="environmentId" view="bindings"
            :target="[selectedProject?.name, selectedApp?.name].filter(Boolean).join(' / ') || '环境资源绑定'"
            :project-id="selectedProject?.id" :app-id="selectedApp?.id"
            :writable="session.can('service.config', 'service.create')" @applied="reload().then(loadUnit)" />
        </div>
      </div>
    </div>
    <div class="binding-layout">
      <aside class="hi-card binding-tree" aria-label="项目、应用与部署单元">
        <div class="tree-heading"><h2>部署单元</h2>
          <button class="tree-toggle" type="button" :aria-expanded="treeOpen" aria-controls="binding-tree-content" @click="treeOpen = !treeOpen">选择部署单元<el-icon><ArrowDown /></el-icon></button>
        </div>
        <div id="binding-tree-content" :class="['binding-tree-content', { 'tree-open': treeOpen }]">
        <EmptyState v-if="!visibleProjects.length" :title="term ? '没有匹配的项目、应用或部署单元' : '暂无项目'">
          <el-button v-if="term" link type="primary" @click="search = ''">清除搜索</el-button>
          <RouterLink v-else-if="session.can('project.view', 'app.view')" to="/products">前往应用管理</RouterLink>
        </EmptyState>
        <div class="tree-scroll">
          <div v-for="{ project, apps } in visibleProjects" :key="project.id" class="tree-branch">
            <button type="button" :aria-expanded="selectedProject?.id === project.id || !!term" :disabled="busy" @click="choose(project)">
              <el-icon aria-hidden="true"><component :is="selectedProject?.id === project.id ? FolderOpened : Folder" /></el-icon>
              <span>{{ project.name }}</span>
            </button>
            <div v-if="selectedProject?.id === project.id || term" class="tree-leaves">
              <template v-for="{ app, units } in apps" :key="app.id">
                <button type="button" :aria-expanded="selectedApp?.id === app.id || !!term" :disabled="busy"
                  :aria-current="selectedApp?.id === app.id && !selectedUnit ? 'page' : undefined" @click="choose(project, app)">
                  <el-icon aria-hidden="true"><Grid /></el-icon><span>{{ app.name }}</span>
                </button>
                <div v-if="selectedApp?.id === app.id || term" class="tree-leaves">
                  <button v-for="unit in units" :key="unit.id" type="button" :disabled="busy"
                    :aria-current="selectedUnit?.id === unit.id ? 'page' : undefined" @click="choose(project, app, unit)">
                    <el-icon aria-hidden="true"><Document /></el-icon><span>{{ unit.name }}</span>
                    <small v-if="unit.namespace_name">{{ unit.namespace_name }}</small>
                  </button>
                </div>
              </template>
            </div>
          </div>
        </div>
        </div>
      </aside>
      <section class="hi-card stack binding-details" v-loading="detailBusy">
        <div class="panel-heading unit-heading">
          <div>
            <div class="unit-title"><h2>{{ selectedUnit ? '部署单元信息' : selectedApp?.name || selectedProject?.name || '环境资源绑定' }}</h2>
              <el-tag v-if="editor" size="small" :type="editor.mode === 'image_only' ? 'info' : 'primary'">{{ editor.mode === 'image_only' ? '纳管' : '托管' }}</el-tag>
              <el-tag v-if="editor && editor.mode !== 'image_only' && editor.ready !== undefined" size="small" :type="editor.ready ? 'success' : 'warning'">{{ editor.ready ? '资源就绪' : '待补资源' }}</el-tag>
            </div>
            <p v-if="selectedApp" class="muted">{{ selectedProject?.name }} / {{ selectedApp.name }}<template v-if="selectedUnit"> / {{ selectedUnit.name }} · {{ selectedUnit.namespace_name || lookup(catalog.namespaces, selectedUnit.namespace_id)?.name }}</template></p>
          </div>
          <el-dropdown v-if="selectedUnit" trigger="click" @command="unitAction">
            <el-button>单元操作<el-icon><ArrowDown /></el-icon></el-button>
            <template #dropdown><el-dropdown-menu>
              <el-dropdown-item v-if="selectedUnit.mode !== 'image_only'" command="config">单元配置</el-dropdown-item>
              <el-dropdown-item command="objects">对象预览</el-dropdown-item><el-dropdown-item command="detail">服务详情</el-dropdown-item>
            </el-dropdown-menu></template>
          </el-dropdown>
        </div>
        <el-alert v-if="selectedApp && !projectNamespaces.length" type="info"
          title="请先为此项目分配当前环境下的命名空间。" :closable="false" show-icon>
          <RouterLink v-if="canAllocate" :to="namespacesLink">分配命名空间</RouterLink>
        </el-alert>
        <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
          <el-button v-if="!editor" link type="primary" @click="loadUnit">重试</el-button>
        </el-alert>
        <EmptyState v-if="!selectedUnit" :title="selectedApp ? '此应用尚未绑定到当前环境' : selectedProject ? '此项目尚无应用' : '当前环境暂无可见部署单元'" />
        <template v-else-if="editor">
          <template v-if="editor.mode === 'image_only'">
            <el-alert type="info" title="此部署单元当前为镜像纳管模式（直接沿用集群线上配置），下方自动读取该工作负载的实际运行配置。" :closable="false">
              <div class="table-actions mt-8">
                <el-button link type="primary" @click="router.push('/services/' + editor.id + '?tab=live-config')">查看完整线上配置</el-button>
                <el-button v-if="session.scoped('namespace', editor.namespace_id, 'service.create')" link type="primary" @click="router.push('/services/' + editor.id + '/takeover')">发起整套配置接管</el-button>
              </div>
            </el-alert>
            <ServiceLiveConfig v-if="session.scoped('namespace', editor.namespace_id, 'namespace.view')" :service-id="editor.id" compact />
          </template>
          <template v-else>
            <el-alert v-if="editor.ready === false && editor.missing?.length" type="warning" :title="[...new Set(editor.missing)].join('、')" :closable="false" show-icon />
            <section class="unit-properties">
              <Fields v-model="draft.attributes" :fields="attributeFields" :disabled="busy || !writable" />
            </section>
            <section class="unit-associations">
              <div class="panel-heading"><h3>部署单元关联资源</h3>
                <el-button v-if="writable && candidates.length" :disabled="busy" :icon="Plus" @click="addBinding">添加资源</el-button>
                <RouterLink v-else-if="!candidates.length && session.can('resource.view')" :to="{ query: { ...route.query, tab:'resources',panel:'catalog' } }">前往资源管理</RouterLink>
              </div>
              <div class="env-sheet-scroll"><table class="env-sheet binding-sheet">
                <thead><tr><th scope="col">资源名称</th><th scope="col">资源类型</th><th scope="col">用途 / 别名</th><th scope="col">固定版本</th><th scope="col">检测结果</th><th v-if="writable" scope="col" class="action-column">操作</th></tr></thead>
                <tbody>
                  <tr v-for="(binding, index) in bindingRows" :key="binding.architecture ? 'app-' + binding.resource_id : 'unit-' + index">
                    <th scope="row">
                      <el-select v-if="editingIndex === index && !binding.architecture" v-model="binding.resource_id" aria-label="绑定资源" placeholder="选择资源"
                        filterable :disabled="busy || !writable" @change="setResource(binding)">
                        <el-option v-if="binding.resource_id && !lookup(candidates, binding.resource_id)" :value="binding.resource_id" :label="resourceName(binding)" disabled />
                        <el-option v-for="resource in candidates" :key="resource.id" :value="resource.id" :label="resource.name + ' · ' + resourceTypeLabel(resource.type)" />
                      </el-select>
                      <span v-else>{{ binding.resource_id ? resourceName(binding) : '待选择资源' }}</span>
                      <small v-if="binding.architecture" class="binding-origin">继承应用部署架构</small>
                    </th>
                    <td data-label="资源类型">
                      <span>{{ resourceTypeLabel(lookup(candidates, binding.resource_id)?.type || binding.type) }}</span>
                      <el-tag v-if="lookup(candidates, binding.resource_id)?.type || binding.type" size="small" effect="plain" class="ml-6">
                        {{ resourceCategoryLabel(lookup(candidates, binding.resource_id)?.type || binding.type) }}
                      </el-tag>
                    </td>
                    <td data-label="用途 / 别名"><el-input v-if="editingIndex === index && !binding.architecture" v-model="binding.alias" placeholder="用途或别名"
                      aria-label="资源用途或别名" maxlength="63" :disabled="busy || !writable" /><span v-else>{{ binding.alias || '—' }}</span></td>
                    <td data-label="固定版本"><span class="version">{{ binding.version ? 'v' + binding.version : '—' }}</span>
                      <el-button v-if="!binding.architecture && writable && lookup(candidates, binding.resource_id)?.version > (binding.version || 0)"
                        link type="primary" :disabled="busy" @click="setResource(binding)">更新版本</el-button>
                    </td>
                    <td data-label="检测结果"><BindingCheckStatus v-if="binding.resource_id && binding.version" :name="resourceName(binding)" :version="binding.version"
                      :status="savedBinding(binding)?.check_status" :message="savedBinding(binding)?.check_message"
                      :checked-at="savedBinding(binding)?.checked_at" :unsaved="!savedBinding(binding)" :can-check="canCheck(binding)"
                      :checking="pendingChecks.has(checkKey(binding))" :error="checkErrors[checkKey(binding)]" :disabled="busy" @check="checkBinding(binding)" />
                      <span v-else class="muted">待保存</span></td>
                    <td v-if="writable" data-label="操作">
                      <div v-if="!binding.architecture" class="row-icons">
                        <el-button v-if="editingIndex !== index" link :icon="EditPen" :aria-label="'编辑绑定 ' + resourceName(binding)" title="编辑绑定" :disabled="busy" @click="editingIndex = index" />
                        <el-button v-else link type="primary" :icon="Check" title="完成行编辑" aria-label="完成行编辑" :disabled="busy || !binding.resource_id" @click="editingIndex = undefined" />
                        <el-button link :icon="Delete" :aria-label="'移除绑定 ' + resourceName(binding)" title="移除绑定" :disabled="busy" @click="removeBinding(index)" />
                      </div>
                      <span v-else class="muted">由模板维护</span>
                    </td>
                  </tr>
                </tbody>
              </table></div>
              <p v-if="!bindingRows.length" class="empty-binding">尚无资源绑定</p>
            </section>
            <footer v-if="writable && dirty" class="table-actions binding-save">
              <el-button v-if="dirty" :disabled="busy" @click="resetDraft">撤销修改</el-button>
              <el-button type="primary" :disabled="!dirty || checkingUnit" :loading="busy" @click="save">保存绑定</el-button>
            </footer>
          </template>
        </template>
      </section>
    </div>
    </template>
  </div>
</template>

<style scoped>
.binding-toolbar { margin: 0; }
.binding-toolbar .el-input { width: min(100%, 290px); }
.binding-toolbar .el-icon + span { margin-inline-start: 6px; }
.binding-layout { display: grid; grid-template-columns: clamp(220px, 18%, 270px) minmax(0, 1fr); gap: 16px; }
.binding-tree, .binding-details { min-width: 0; }
.binding-tree { border-inline-end: 1px solid var(--hi-border) !important; padding-inline-end: 16px !important; }
.tree-heading { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 12px; }
.tree-heading h2, .unit-heading h2 { margin: 0; }
.tree-toggle { display: none; }
.binding-tree-content { display: flex; flex-direction: column; align-items: stretch; gap: 12px; }
.binding-tree-content > :deep(.el-dropdown) { align-self: start; }
.tree-scroll { max-height: 66vh; overflow: auto; }
.tree-branch button { display: flex; align-items: center; gap: 7px; width: 100%; min-height: 36px; margin-bottom: 2px; padding: 5px 7px; text-align: start; border: 0; border-radius: 4px; background: transparent; color: var(--hi-text-1); cursor: pointer; }
.tree-branch button span { min-width: 0; overflow-wrap: anywhere; }
.tree-branch button small { margin-inline-start: auto; color: var(--hi-text-3); overflow-wrap: anywhere; }
.tree-branch button:hover { background: var(--hi-bg-hover); }
.tree-branch button[aria-current='page'] { background: var(--hi-sider-active-bg); color: var(--el-color-primary); font-weight: 600; }
.tree-leaves { padding-inline-start: 10px; }
.binding-details { gap: 16px; align-self: start; }
.binding-details .unit-heading, .binding-details h3 { margin: 0; }
.unit-heading p { margin: 3px 0 0; overflow-wrap: anywhere; }
.unit-heading .el-button .el-icon:last-child { margin-inline-start: 5px; }
.unit-title { display: flex; align-items: center; gap: 6px 10px; flex-wrap: wrap; }
.unit-properties { border-bottom: 1px solid var(--hi-border-light); }
.unit-properties :deep(.el-form-item) { margin-bottom: 12px; }
.binding-details .unit-associations .panel-heading { margin: 0 0 12px; }
.binding-origin { display: block; margin-top: 3px; color: var(--hi-text-3); font-weight: 400; }
.binding-sheet th, .binding-sheet td { padding: 8px 10px; }
.binding-sheet tbody th { min-width: min(140px, 18vw); }
.binding-sheet :is(.el-input, .el-select) { min-width: 112px; }
.binding-sheet .version { margin-right: 6px; }
.empty-binding { margin: 0; padding: 24px 12px; text-align: center; color: var(--hi-text-3); }
.mt-8 { margin-top: 8px; }
.ml-6 { margin-left: 6px; }
.binding-save { border-top: 1px solid var(--hi-border-light); padding-top: 14px; }
@media (min-width: 1120px) { .unit-properties :deep(.form-grid) { grid-template-columns: repeat(3, minmax(0, 1fr)); } }
@media (max-width: 767px) {
  .binding-layout { grid-template-columns: 1fr; gap: 16px; }
  .binding-tree { border: 0 !important; border-bottom: 1px solid var(--hi-border) !important; padding: 0 0 10px !important; }
  .tree-heading { margin-bottom: 0; }
  .tree-toggle { display: inline-flex; align-items: center; gap: 6px; min-height: 44px; background: none; border: 0; color: var(--el-color-primary); }
  .binding-tree-content { display: none; }
  .binding-tree-content.tree-open { display: flex; }
  .tree-scroll { max-height: 36vh; }
  .tree-branch button { min-height: 44px; }
  .binding-sheet td, .binding-sheet th { padding: 0; }
  .binding-sheet td:last-child { grid-column: 1 / -1; }
}
</style>
