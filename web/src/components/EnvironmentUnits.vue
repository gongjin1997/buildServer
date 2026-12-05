<script setup lang="ts">
import type { ProductApp } from '@/api/generated'
import type { CatalogUnit } from '@/api/models'
import { computed, nextTick, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Plus, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api/http'
import { useSession } from '@/stores/session'
import { useEnvironmentUnits } from '@/composables/useEnvironmentUnits'
import { unitLifecycle, unitLifecycles } from '@/domain/environment'
import { errorMessage } from '@/domain/format'
import EmptyState from './EmptyState.vue'
import UnitDeployArchitecture from './UnitDeployArchitecture.vue'
import type { DeploymentUnit } from '@/api/services'
import EnvironmentConfigTransfer from './EnvironmentConfigTransfer.vue'

const props = defineProps<{ environmentId: number }>()
const route = useRoute(), router = useRouter(), session = useSession()
const { catalog, loading, error, reload: reloadUnits } = useEnvironmentUnits(() => props.environmentId)
interface SnapshotUnitPlan {
  create: number
  creatable: number
  plan_hash: string
  items: { action: string; workload: string; reason?: string; kind?: string; name?: string }[]
}
const snapshot = shallowRef<SnapshotUnitPlan>()
const registering = shallowRef(false)
const registerOpen = shallowRef(false)
const verifying = shallowRef<number>()

async function loadSnapshot() {
  try {
    snapshot.value = await api.get<SnapshotUnitPlan>('/api/environments/' + props.environmentId + '/snapshot-units')
  } catch {
    snapshot.value = undefined
  }
}
async function reload() {
  await Promise.all([reloadUnits(), loadSnapshot(), loadDetail()])
}
watch(() => props.environmentId, () => { snapshot.value = undefined; void loadSnapshot() }, { immediate: true })
defineExpose({ reload })

const search = ref(typeof route.query.units_q === 'string' ? route.query.units_q : '')
const lifecycleFilter = computed({
  get: () => typeof route.query.units_lifecycle === 'string' ? route.query.units_lifecycle : '',
  set: (value: string) => { void router.replace({ query: { ...route.query, units_lifecycle: value || undefined } }) },
})
const showEmptyApps = computed({
  get: () => route.query.units_all !== '0',
  set: (value: boolean) => { void router.replace({ query: { ...route.query, units_all: value ? undefined : '0' } }) },
})
let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(search, (term) => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    if ((route.query.units_q || '') !== term) void router.replace({ query: { ...route.query, units_q: term || undefined } })
  }, 180)
})
const term = computed(() => search.value.trim().toLocaleLowerCase())
const hit = (...values: unknown[]) => !term.value || values.some((v) => String(v || '').toLocaleLowerCase().includes(term.value))

const units = computed(() => catalog.value?.units || [])
const counts = computed(() => {
  const out: Record<string, number> = {}
  for (const u of units.value) out[u.lifecycle_mode || 'managed'] = (out[u.lifecycle_mode || 'managed'] || 0) + 1
  return out
})
const groups = computed(() => {
  const c = catalog.value
  if (!c) return []
  const projectsWithNamespaces = new Set(c.project_namespaces.map((l) => l.project_id))
  return c.projects.flatMap((project) => {
    const apps = c.apps.filter((app) => app.project_id === project.id).flatMap((app) => {
      const all = units.value.filter((u) => u.app_id === app.id)
      const shown = all.filter((u) => (!lifecycleFilter.value || (u.lifecycle_mode || 'managed') === lifecycleFilter.value)
        && hit(project.name, app.name, app.display_name, u.name, u.namespace_name, u.workload_name))
      if (shown.length) return [{ app, units: shown, total: all.length }]
      if (!all.length && showEmptyApps.value && !lifecycleFilter.value && hit(project.name, app.name, app.display_name)) return [{ app, units: [], total: 0 }]
      return []
    })
    const relevant = apps.length && (projectsWithNamespaces.has(project.id) || apps.some((a) => a.total))
    return relevant ? [{ project, apps, total: apps.reduce((n, a) => n + a.units.length, 0) }] : []
  })
})
const emptyApps = computed(() => {
  const c = catalog.value
  if (!c) return 0
  const projectsWithNamespaces = new Set(c.project_namespaces.map((l) => l.project_id))
  return c.apps.filter((app) => projectsWithNamespaces.has(app.project_id) && !units.value.some((u) => u.app_id === app.id)).length
})
function projectNamespaces(projectId: number) {
  return (catalog.value?.namespaces || []).filter((ns) => catalog.value?.project_namespaces.some((l) => l.project_id === projectId && l.namespace_id === ns.id))
}
function canCreate(app: ProductApp) {
  return session.scoped('project', app.project_id, 'app.view') && projectNamespaces(app.project_id).some((ns) => ns.permissions?.['service.create'] ?? session.scoped('namespace', ns.id, 'service.create'))
}
function createLink(app: ProductApp, mode: 'new' | 'import') {
  return { path: '/services/' + mode, query: { from: 'bindings', environment_id: props.environmentId, project_id: app.project_id, app_id: app.id } }
}
function unitLink(unit: CatalogUnit) {
  return { path: '/environments/' + props.environmentId + '/services/' + unit.id }
}
function readiness(unit: CatalogUnit) {
  const mode = unit.lifecycle_mode || 'managed'
  if (mode === 'draft') return { label: '核验后可发布', type: 'warning' as const, title: '在线核验确认线上对象后可发布镜像' }
  if (mode === 'image_only') return { label: '镜像发布', type: 'info' as const, title: '只更新指定容器的镜像' }
  if (unit.ready === false) return { label: '待补 ' + new Set(unit.missing || []).size + ' 项', type: 'danger' as const, title: [...new Set(unit.missing || [])].join('、') }
  return { label: '就绪', type: 'success' as const, title: '' }
}
// The tree follows the 部署配置 tree: 项目 → 应用 (产品) → 部署单元.
interface BindingNode {
  id: string
  label: string
  projectId: number
  app?: ProductApp
  units?: CatalogUnit[]
  unit?: CatalogUnit
  children?: BindingNode[]
}
const tree = ref<{ setCurrentKey: (value: string) => void }>()
const nodes = computed<BindingNode[]>(() => groups.value.map(({ project, apps }) => ({
  id: 'project-' + project.id, label: project.name, projectId: project.id,
  children: apps.map(({ app, units }) => ({
    id: 'app-' + app.id, label: app.display_name || app.name, projectId: project.id, app, units,
    children: units.map(unit => ({ id: 'unit-' + unit.id, label: unit.name, projectId: project.id, app, units, unit })),
  })),
})))
const activeNode = computed(() => {
  const apps = nodes.value.flatMap(project => project.children || [])
  const unitId = Number(route.query.unit_id)
  const unitApp = unitId && apps.find(node => node.units?.some(unit => unit.id === unitId))
  if (unitApp) return unitApp
  const project = nodes.value.find(node => node.projectId === Number(route.query.project_id))
  const app = (project?.children || apps).find(node => node.app?.id === Number(route.query.app_id))
  return app || project || apps.find(node => node.units?.length) || apps[0]
})
const activeUnit = computed(() => {
  const matching = activeNode.value?.units || []
  return matching.find(unit => unit.id === Number(route.query.unit_id)) || matching[0]
})
const createApp = computed(() => {
  const app = activeNode.value?.app
  return app && canCreate(app) ? app : undefined
})
const currentKey = computed(() => activeUnit.value ? 'unit-' + activeUnit.value.id : activeNode.value?.id)
// The other units of the active unit's application the user may configure: targets for copying its 部署架构.
const siblings = computed(() => {
  const unit = activeUnit.value
  if (!unit) return []
  return units.value.filter(u => u.app_id === unit.app_id && u.id !== unit.id && (u.permissions?.['service.config'] ?? session.scoped('namespace', u.namespace_id, 'service.config')))
})
async function selectNode(node: BindingNode) {
  await router.push({ query: { ...route.query, project_id: String(node.projectId), app_id: node.app ? String(node.app.id) : undefined,
    unit_id: node.unit ? String(node.unit.id) : undefined, tree_app: undefined, tree_product: undefined } })
  await nextTick()
  if (currentKey.value) tree.value?.setCurrentKey(currentKey.value)
}
const detail = shallowRef<DeploymentUnit>(), detailError = ref('')
let detailRequest: AbortController | undefined
async function loadDetail() {
  detailRequest?.abort()
  const unit = activeUnit.value
  detail.value = undefined
  detailError.value = ''
  if (!unit) return
  const request = new AbortController()
  detailRequest = request
  try {
    const value = await api.get<DeploymentUnit>('/api/environments/' + props.environmentId + '/units/' + unit.id, {}, request.signal)
    if (!request.signal.aborted) detail.value = value
  } catch (e) { if (!request.signal.aborted) detailError.value = errorMessage(e, '加载部署单元失败') }
}
watch([() => props.environmentId, () => activeUnit.value?.id], loadDetail, { immediate: true })
onScopeDispose(() => { detailRequest?.abort(); clearTimeout(searchTimer) })
async function saved() { await Promise.all([loadDetail(), reloadUnits()]) }
const canRegister = computed(() => (snapshot.value?.creatable || 0) > 0)
const pendingSnapshot = computed(() => (snapshot.value?.items || []).filter(i => i.action !== 'keep'))
const actionText: Record<string, string> = { create: '将登记', keep: '已登记', pending: '需确认' }
async function register() {
  if (registering.value || !snapshot.value) return
  registering.value = true
  try {
    const result = await api.post<{ created: number; registered?: number }>('/api/environments/' + props.environmentId + '/snapshot-units', { plan_hash: snapshot.value.plan_hash })
    registerOpen.value = false
    ElMessage.success(`已登记 ${result.created} 个待核验部署单元`)
    await reload()
  } catch (e) {
    ElMessage.error(errorMessage(e, '登记快照工作负载失败'))
    await loadSnapshot()
  } finally {
    registering.value = false
  }
}
async function verify(unit: CatalogUnit) {
  if (verifying.value) return
  verifying.value = unit.id
  const path = '/api/environments/' + props.environmentId + '/units/' + unit.id + '/verify'
  try {
    try {
      await api.post(path, {})
    } catch (e) {
      if (!(e instanceof ApiError) || e.code !== 'UNIT_WORKLOAD_REPLACED') throw e
      await ElMessageBox.confirm(e.message + '。继续将以线上对象为准完成核验。', '线上工作负载已变化', { type: 'warning', confirmButtonText: '按线上对象核验', cancelButtonText: '取消' })
      await api.post(path, { accept_replaced: true })
    }
    ElMessage.success(unit.name + ' 已在线核验，转为纳管')
    await reloadUnits()
  } catch (e) {
    if (e !== 'cancel' && e !== 'close') ElMessage.error(errorMessage(e, '在线核验失败'))
  } finally {
    verifying.value = undefined
  }
}
function canVerify(unit: CatalogUnit) {
  return unit.lifecycle_mode === 'draft' && session.scoped('namespace', unit.namespace_id, 'service.create')
}
</script>

<template>
  <div class="stack environment-units" v-loading="loading && !catalog">
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button link type="primary" @click="reload">重试</el-button>
    </el-alert>
    <template v-if="catalog">
      <div class="unit-layout">
        <aside aria-label="部署配置" class="unit-tree">
          <div class="unit-tree-tools env-tool-group">
            <EnvironmentConfigTransfer :environment-id="environmentId" view="bindings" target="部署架构表（DeployArch）" export-format="deploy-arch"
              :writable="session.can('service.config', 'service.create')" @applied="reload" />
          </div>
          <el-input v-model="search" :prefix-icon="Search" clearable placeholder="搜索应用、部署单元或命名空间" aria-label="搜索部署单元" />
          <div class="unit-tree-filters">
            <el-select v-model="lifecycleFilter" clearable placeholder="全部生命周期" aria-label="按生命周期筛选">
              <el-option v-for="(item, key) in unitLifecycles" :key="key" :value="key" :label="`${item.label}（${counts[key] || 0}）`" />
            </el-select>
            <el-checkbox v-if="emptyApps" v-model="showEmptyApps">显示未部署的应用（{{ emptyApps }}）</el-checkbox>
          </div>
          <div class="unit-tree-head">
            <h2>部署配置</h2>
            <span class="unit-summary" aria-label="生命周期统计">共 <b>{{ units.length }}</b> 个<template v-for="(item, key) in unitLifecycles" :key="key"><template v-if="counts[key]"> · {{ item.label }} {{ counts[key] }}</template></template></span>
            <el-dropdown v-if="createApp" trigger="click">
              <el-button link type="primary" :icon="Plus" aria-label="新增部署单元" title="新增部署单元" />
              <template #dropdown><el-dropdown-menu>
                <el-dropdown-item @click="router.push(createLink(createApp,'new'))">新增托管单元</el-dropdown-item>
                <el-dropdown-item @click="router.push(createLink(createApp,'import'))">登记已有工作负载</el-dropdown-item>
              </el-dropdown-menu></template>
            </el-dropdown>
          </div>
          <el-tree v-if="groups.length" ref="tree" class="unit-navigation-tree" aria-label="项目、应用与部署单元" :data="nodes" node-key="id" default-expand-all highlight-current
            :current-node-key="currentKey" :expand-on-click-node="false" @node-click="selectNode">
            <template #default="{ data }"><span :class="{ 'unit-leaf': data.unit }" :title="data.label">{{ data.label }}</span><small v-if="data.children?.length" class="num">{{ data.children.length }}</small></template>
          </el-tree>
          <EmptyState v-else :title="term || lifecycleFilter ? '没有匹配的部署单元' : '当前环境还没有部署单元'">
            <el-button v-if="term || lifecycleFilter" link type="primary" @click="search = ''; lifecycleFilter = ''">清除筛选</el-button>
            <el-button v-else-if="emptyApps" link type="primary" @click="showEmptyApps = true">显示可绑定资源的应用</el-button>
          </EmptyState>
          <el-button v-if="canRegister" link type="primary" class="unit-tree-register" @click="registerOpen = true">登记快照工作负载（{{ snapshot?.creatable }}）</el-button>
          <el-button v-else-if="pendingSnapshot.length" link type="primary" class="unit-tree-register" @click="registerOpen = true">快照工作负载待确认（{{ pendingSnapshot.length }}）</el-button>
        </aside>
        <section class="unit-pane" :aria-label="activeNode?.label">
          <template v-if="activeNode?.app">
            <header class="unit-pane-head">
              <h2>{{ activeNode.label }}</h2>
            </header>
            <template v-if="activeUnit">
            <div class="unit-instance">
              <div class="unit-instance-main">
                <div class="unit-instance-name">
                  <strong>{{ activeUnit.name }}</strong>
                  <el-tag :type="unitLifecycle(activeUnit.lifecycle_mode).type" size="small" effect="light">{{ unitLifecycle(activeUnit.lifecycle_mode).label }}</el-tag>
                </div>
                <p class="unit-instance-meta">
                  <span>命名空间 {{ activeUnit.namespace_name }}</span>
                  <span :title="readiness(activeUnit).title">{{ readiness(activeUnit).label }}</span>
                </p>
                <p v-if="activeUnit.latest_image || activeUnit.observed_image" class="unit-image mono" :title="activeUnit.latest_image || activeUnit.observed_image">{{ activeUnit.latest_image || activeUnit.observed_image }}</p>
              </div>
              <div class="unit-instance-actions">
                <el-button v-if="canVerify(activeUnit)" type="primary" :loading="verifying === activeUnit.id" @click="verify(activeUnit)">在线核验</el-button>
                <el-button @click="router.push({ query: { ...route.query, tab: 'config', panel: 'unit', unit_id: String(activeUnit.id) } })">单元配置</el-button>
                <el-button link type="primary" @click="router.push(unitLink(activeUnit))">单元详情</el-button>
              </div>
            </div>
            <el-alert v-if="detailError" :title="detailError" type="error" :closable="false"><el-button link @click="loadDetail">重试</el-button></el-alert>
            <UnitDeployArchitecture v-if="detail" :key="activeUnit.id" :environment-id="environmentId" :unit="detail" :resources="catalog.resources"
              :siblings="siblings" :writable="detail.permissions?.['service.config'] ?? session.scoped('namespace', detail.namespace_id, 'service.config')" @saved="saved" />
            </template>
            <p v-else class="muted unit-empty">该应用暂无部署实例。</p>
          </template>
          <template v-else-if="activeNode">
            <h2>{{ activeNode.label }}</h2>
            <p class="muted">选择项目下的应用查看资源绑定。</p>
          </template>
        </section>
      </div>
    </template>
    <el-dialog v-model="registerOpen" title="登记快照工作负载" width="min(760px, 94vw)" append-to-body>
      <el-table :data="snapshot?.items || []" max-height="420" size="small">
        <el-table-column prop="name" label="工作负载" min-width="200" />
        <el-table-column prop="namespace" label="命名空间" min-width="140" />
        <el-table-column prop="app_name" label="应用" min-width="110" />
        <el-table-column label="处理" min-width="160"><template #default="{ row }">
          <el-tag size="small" :type="row.action === 'create' ? 'warning' : row.action === 'keep' ? 'success' : 'info'" effect="light">{{ actionText[row.action] || row.action }}</el-tag>
          <small v-if="row.action !== 'create'" class="muted reason">{{ row.reason }}</small>
        </template></el-table-column>
      </el-table>
      <p v-if="pendingSnapshot.length && snapshot?.creatable !== snapshot?.create" class="muted">部分工作负载所在命名空间你没有创建权限，将保持未登记。</p>
      <template #footer>
        <el-button @click="registerOpen = false">取消</el-button>
        <el-button v-if="canRegister" type="primary" :loading="registering" @click="register">登记 {{ snapshot?.creatable }} 个部署单元</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.unit-pane-head, .unit-create, .unit-instance-name { display: flex; gap: 8px 16px; align-items: center; flex-wrap: wrap; }
.unit-pane-head { justify-content: space-between; }
.unit-summary { flex: 1 1 auto; min-width: 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.unit-summary b { color: var(--hi-text-1); font-weight: 600; }
.unit-layout { display: grid; grid-template-columns: minmax(220px, 26%) minmax(0, 1fr); align-items: start; gap: 16px; }
.unit-tree, .unit-pane { min-width: 0; border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); }
.unit-tree { display: grid; gap: 8px; padding: 12px 10px 8px; }
.unit-tree-tools { display: flex; gap: 8px; }
.unit-tree-tools :deep(.el-button) { flex: 1 1 0; margin-left: 0; }
.unit-tree-filters { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; }
.unit-tree-filters .el-select { flex: 1 1 140px; }
.unit-tree-head { display: flex; align-items: center; gap: 8px; margin-top: 4px; padding: 0 4px; }
.unit-tree-register { justify-self: start; }
.unit-pane { display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; padding: 16px 18px; }
.unit-tree h2 { margin: 0; color: var(--hi-text-1); font-size: var(--hi-type-label); font-weight: 600; white-space: nowrap; }
.unit-pane h2 { margin: 0; font-size: var(--hi-type-title); overflow-wrap: anywhere; }
.unit-create { gap: 6px 18px; font-size: var(--hi-type-label); }
.unit-instance {
  display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px 20px;
  padding: 14px 16px; border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft);
}
.unit-instance-main { display: grid; gap: 6px; flex: 1 1 320px; min-width: 0; }
.unit-instance-name { min-width: 0; gap: 8px 10px; overflow-wrap: anywhere; }
.unit-instance-name strong { font-size: var(--hi-type-body); font-weight: 600; }
.unit-instance-name .el-select { width: min(100%, 340px); }
.unit-instance-meta { display: flex; flex-wrap: wrap; gap: 4px 16px; margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-caption); }
.unit-instance-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.unit-instance-actions .el-button + .el-button { margin-left: 0; }
.unit-image { overflow: hidden; margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); text-overflow: ellipsis; white-space: nowrap; }
.unit-empty { margin: 0; }
.app-bindings { min-width: 0; }
.app-bindings h3 { margin: 0 0 10px; }
.unit-fold { border-top: 1px solid var(--hi-border-light); padding-top: 10px; }
.unit-fold summary { cursor: pointer; color: var(--hi-text-1); font-weight: 600; padding: 2px 0; }
.unit-fold[open] summary { margin-bottom: 10px; }
.unit-tree :deep(.el-tree-node__content) { min-height: 34px; border-radius: var(--hi-radius-sm); }
.unit-tree :deep(.el-tree-node__content > span) { overflow: hidden; text-overflow: ellipsis; }
.unit-tree small { color: var(--hi-text-3); margin-left: 6px; }
.unit-navigation-tree {
  max-height: min(62vh, 40rem);
  overflow: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
}
.unit-navigation-tree :deep(.el-tree-node:focus-visible > .el-tree-node__content) {
  outline: 2px solid var(--el-color-primary);
  outline-offset: -2px;
}
@container environment (max-width: 720px) {
  .unit-layout { grid-template-columns: minmax(0, 1fr); }
  .unit-navigation-tree { max-height: min(34vh, 16rem); }
}
</style>
