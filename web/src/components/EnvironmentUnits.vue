<script setup lang="ts">
import type { ProductApp } from '@/api/generated'
import type { CatalogUnit } from '@/api/models'
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowDown, Plus, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api, ApiError } from '@/api/http'
import { useSession } from '@/stores/session'
import { useEnvironmentUnits } from '@/composables/useEnvironmentUnits'
import { unitLifecycle, unitLifecycles } from '@/domain/environment'
import { errorMessage } from '@/domain/format'
import EmptyState from './EmptyState.vue'
import StatusTag from './StatusTag.vue'
import EnvironmentConfigTransfer from './EnvironmentConfigTransfer.vue'

// The units of one environment, grouped project → application → instance, matching how the cluster runs them
// (cnnc-<app>-<instance>-app). Each unit opens its own page; workloads seen in a snapshot are registered here.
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
  await Promise.all([reloadUnits(), loadSnapshot()])
}
watch(() => props.environmentId, () => { snapshot.value = undefined; void loadSnapshot() }, { immediate: true })
defineExpose({ reload })

const search = ref(typeof route.query.units_q === 'string' ? route.query.units_q : '')
const lifecycleFilter = computed({
  get: () => typeof route.query.units_lifecycle === 'string' ? route.query.units_lifecycle : '',
  set: (value: string) => { void router.replace({ query: { ...route.query, units_lifecycle: value || undefined } }) },
})
const showEmptyApps = computed({
  get: () => route.query.units_all === '1',
  set: (value: boolean) => { void router.replace({ query: { ...route.query, units_all: value ? '1' : undefined } }) },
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
function shortImage(image?: string) {
  if (!image) return '—'
  const tail = image.split('/').pop() || image
  return tail.length > 48 ? tail.slice(0, 45) + '…' : tail
}
function readiness(unit: CatalogUnit) {
  const mode = unit.lifecycle_mode || 'managed'
  if (mode === 'draft') return { label: '核验后可发布', type: 'warning' as const, title: '在线核验确认线上对象后可发布镜像' }
  if (mode === 'inventory') return { label: '仅台账', type: 'info' as const, title: '' }
  if (mode === 'image_only') return { label: '镜像发布', type: 'info' as const, title: '只更新指定容器的镜像' }
  if (unit.ready === false) return { label: '待补 ' + new Set(unit.missing || []).size + ' 项', type: 'danger' as const, title: [...new Set(unit.missing || [])].join('、') }
  return { label: '就绪', type: 'success' as const, title: '' }
}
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
      <div class="table-toolbar units-toolbar">
        <div class="filter-bar table-filters">
          <el-input v-model="search" :prefix-icon="Search" clearable placeholder="搜索项目、应用、单元或命名空间" aria-label="搜索部署单元" />
          <el-select v-model="lifecycleFilter" clearable placeholder="全部生命周期" aria-label="按生命周期筛选">
            <el-option v-for="(item, key) in unitLifecycles" :key="key" :value="key" :label="`${item.label}（${counts[key] || 0}）`" />
          </el-select>
          <el-checkbox v-if="emptyApps" v-model="showEmptyApps">显示未部署的应用（{{ emptyApps }}）</el-checkbox>
        </div>
        <div class="table-actions">
          <el-button v-if="canRegister" type="warning" plain @click="registerOpen = true">登记快照工作负载（{{ snapshot?.creatable }}）</el-button>
          <div class="env-tool-group">
            <EnvironmentConfigTransfer :environment-id="environmentId" view="bindings" target="环境部署单元与资源绑定"
              :writable="session.can('service.config', 'service.create')" @applied="reload" />
          </div>
        </div>
      </div>
      <el-alert v-if="canRegister" type="warning" show-icon :closable="false"
        :title="`集群快照中有 ${snapshot?.creatable} 个工作负载尚未登记为部署单元`">
        <p>登记后按“项目 / 应用 / 实例”出现在下表，状态为待核验；在线核验确认线上对象后即可发布镜像，再按需整套接管。</p>
      </el-alert>
      <div class="unit-summary" aria-label="生命周期统计">
        <span>共 <b>{{ units.length }}</b> 个部署单元</span>
        <span v-for="(item, key) in unitLifecycles" v-show="counts[key]" :key="key"><el-tag size="small" :type="item.type" effect="light">{{ item.label }}</el-tag> {{ counts[key] }}</span>
      </div>
      <EmptyState v-if="!groups.length" :title="term || lifecycleFilter ? '没有匹配的部署单元' : '当前环境还没有部署单元'">
        <el-button v-if="term || lifecycleFilter" link type="primary" @click="search = ''; lifecycleFilter = ''">清除筛选</el-button>
        <el-button v-else-if="emptyApps" link type="primary" @click="showEmptyApps = true">选择应用新增部署单元</el-button>
      </EmptyState>
      <div v-else class="env-sheet-scroll">
        <table class="env-sheet units-sheet">
          <thead><tr><th scope="col">部署单元</th><th scope="col">命名空间</th><th scope="col">生命周期</th><th scope="col">发布条件</th><th scope="col">镜像</th><th scope="col">最近发布</th><th scope="col" class="action-column">操作</th></tr></thead>
          <tbody v-for="{ project, apps, total } in groups" :key="project.id">
            <tr class="project-row"><th colspan="7" scope="rowgroup">{{ project.name }}<small class="muted">{{ total }} 个单元</small></th></tr>
            <template v-for="{ app, units: rows } in apps" :key="app.id">
              <tr class="app-row">
                <th colspan="7" scope="rowgroup">
                  <span class="app-name">{{ app.name }}<small v-if="app.display_name" class="muted">{{ app.display_name }}</small></span>
                  <span v-if="canCreate(app)" class="app-actions">
                    <el-dropdown trigger="click">
                      <el-button link type="primary" :icon="Plus">新增实例<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
                      <template #dropdown><el-dropdown-menu>
                        <el-dropdown-item @click="router.push(createLink(app, 'new'))">托管：由平台渲染全部对象</el-dropdown-item>
                        <el-dropdown-item @click="router.push(createLink(app, 'import'))">纳管：登记集群中已有工作负载</el-dropdown-item>
                      </el-dropdown-menu></template>
                    </el-dropdown>
                  </span>
                </th>
              </tr>
              <tr v-if="!rows.length" class="empty-app"><td colspan="7" class="muted">尚未部署到此环境</td></tr>
              <tr v-for="unit in rows" :key="unit.id" class="unit-row">
                <th scope="row"><RouterLink :to="unitLink(unit)" class="unit-link">{{ unit.name }}</RouterLink>
                  <small v-if="unit.workload_name && unit.workload_name !== unit.name" class="muted">{{ unit.workload_kind }} / {{ unit.workload_name }}</small></th>
                <td data-label="命名空间" class="mono">{{ unit.namespace_name }}</td>
                <td data-label="生命周期"><el-tag size="small" effect="light" :type="unitLifecycle(unit.lifecycle_mode).type">{{ unitLifecycle(unit.lifecycle_mode).label }}</el-tag></td>
                <td data-label="发布条件"><el-tag size="small" effect="plain" :type="readiness(unit).type" :title="readiness(unit).title">{{ readiness(unit).label }}</el-tag></td>
                <td data-label="镜像" class="mono" :title="unit.latest_image || unit.observed_image">{{ shortImage(unit.latest_image || unit.observed_image) }}</td>
                <td data-label="最近发布">
                  <template v-if="unit.latest_deployment_id"><RouterLink :to="'/releases/' + unit.latest_deployment_id">#{{ unit.latest_deployment_id }}</RouterLink> <StatusTag :status="unit.deployment_status || undefined" /></template>
                  <span v-else class="muted">尚未发布</span>
                </td>
                <td data-label="操作" class="row-actions">
                  <el-button v-if="canVerify(unit)" link type="primary" :loading="verifying === unit.id" :disabled="!!verifying" @click="verify(unit)">在线核验</el-button>
                  <RouterLink :to="unitLink(unit)">打开</RouterLink>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </template>
    <el-dialog v-model="registerOpen" title="登记快照工作负载" width="min(760px, 94vw)" append-to-body>
      <p class="muted">以下来自本环境已铺底的集群快照。登记为待核验部署单元后会占用该工作负载，避免重复纳管；不会修改集群对象。</p>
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
        <el-button type="primary" :loading="registering" :disabled="!canRegister" @click="register">登记 {{ snapshot?.creatable }} 个部署单元</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.units-toolbar { margin: 0; }
.units-toolbar .el-input { width: min(100%, 290px); }
.units-toolbar .el-select { width: 170px; }
.environment-units .el-alert p { margin: 4px 0 0; }
.unit-summary { display: flex; flex-wrap: wrap; gap: 6px 18px; align-items: center; font-size: 13px; color: var(--hi-text-2); }
.unit-summary b { color: var(--hi-text-1); }
.units-sheet .project-row th { background: var(--hi-bg-soft); font-size: 14px; font-weight: 600; color: var(--hi-text-1); }
.units-sheet .project-row small, .app-name small { margin-inline-start: 10px; font-weight: 400; }
.units-sheet .app-row th { font-weight: 600; padding-inline-start: 22px; background: var(--hi-bg-card); }
.units-sheet .app-row th { position: relative; }
.app-name { display: inline-flex; align-items: baseline; flex-wrap: wrap; }
.app-actions { float: right; }
.units-sheet tbody tr.app-row:hover, .units-sheet tbody tr.project-row:hover { background: inherit; }
.units-sheet .unit-row th { padding-inline-start: 36px; font-weight: 500; }
.units-sheet .unit-row th small { display: block; margin-top: 2px; font-weight: 400; }
.units-sheet .empty-app td { padding-inline-start: 36px; font-size: 12px; }
.unit-link { overflow-wrap: anywhere; }
.row-actions { white-space: nowrap; }
.row-actions > * + * { margin-inline-start: 12px; }
.reason { display: block; margin-top: 2px; }
@media (max-width: 767px) {
  .units-toolbar .el-select, .units-toolbar .el-input { width: 100%; }
  .units-sheet tbody { margin-top: 12px; }
  .units-sheet tbody tr.project-row, .units-sheet tbody tr.app-row, .units-sheet tbody tr.empty-app { display: block; padding: 6px 2px; border: 0; background: none; }
  .units-sheet .app-row th, .units-sheet .unit-row th, .units-sheet .empty-app td { padding-inline-start: 0; }
  .app-actions { float: none; display: block; margin-top: 4px; }
  .units-sheet td.row-actions { grid-column: 1 / -1; }
  .units-sheet td.row-actions::before { display: none; }
}
</style>
