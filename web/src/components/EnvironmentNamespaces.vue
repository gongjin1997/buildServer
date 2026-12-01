<script setup lang="ts">
import SearchForm from '@/components/SearchForm.vue'
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, ApiError } from '@/api/http'
import type { EnvironmentNamespaceBatch, EnvironmentNamespaceBatchResult, EnvironmentNamespaceCandidates, NamespaceCandidate } from '@/api/generated'
import { useDraft, confirmAction } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { recycleObject } from '@/composables/useRecycle'
import type { LegacyFields } from '@/api/legacy'
import { useWorkspaceContext } from '@/composables/useWorkspace'
import { useSession } from '@/stores/session'
import type { TableHandle } from '@/components/dataTable'
import DataTable from './DataTable.vue'
import { EditPen, Connection, Document, Camera } from '@element-plus/icons-vue'
import { useListLocation } from '@/composables/useListLocation'
import EditorDialog from './EditorDialog.vue'
import ClusterSnapshotDialog from './ClusterSnapshotDialog.vue'
const props = defineProps<{ environment: LegacyFields }>(),
  emit = defineEmits<{ updated: [] }>()
const base = computed(() => '/api/environments/' + props.environment.id),
  session = useSession(),
  route = useRoute(),
  workspace = useWorkspaceContext()
const table = ref<TableHandle>()
const location = useListLocation('namespace_')
const search = ref('')
const query = computed(() => location.value('q'))
watch(query, (value) => { search.value = value }, { immediate: true })
const allocation = ref<LegacyFields>(), selectedProject = ref<number>()
const allocationError = ref(''), allocationBusy = ref(false)
const snapshotNS = ref<LegacyFields>(), snapshotOpen = ref(false)
function openSnapshot(row: LegacyFields) {
  snapshotNS.value = row
  snapshotOpen.value = true
}
const allocatedProjects = computed(() => workspace.data.value.projects.filter((project) =>
  workspace.data.value.project_namespaces.some((link) =>
    link.project_id === project.id && link.namespace_id === allocation.value?.id,
  ),
))
const unallocatedProjects = computed(() => workspace.data.value.projects.filter(
  (project) => !allocatedProjects.value.some((item) => item.id === project.id),
))
async function openAllocation(row: LegacyFields) {
  if (busy.value || allocationBusy.value || !await allowed()) return
  closeNs()
  allocation.value = row
  const project = Number(route.query.project_id)
  selectedProject.value = unallocatedProjects.value.some((p) => p.id === project) ? project : undefined
  allocationError.value = ''
}
async function updateAllocation(project: LegacyFields | undefined, remove = false) {
  const namespace = allocation.value
  if (!namespace || allocationBusy.value || !project) return
  if (remove && !(await confirmAction('取消项目的命名空间分配？', project.name + ' / ' + namespace.name))) return
  allocationBusy.value = true
  allocationError.value = ''
  try {
    const path = '/api/projects/' + project.id + '/namespaces'
    if (remove) await api.del(path + '/' + namespace.id)
    else await api.post(path, { namespace_id: namespace.id })
    selectedProject.value = undefined
    await workspace.load()
    ElMessage.success(remove ? '已取消分配' : '命名空间已分配')
  } catch (e) {
    allocationError.value = errorMessage(e, '更新命名空间分配失败')
  } finally {
    allocationBusy.value = false
  }
}
function assignedNames(namespaceId: number) {
  const links = workspace.data.value.project_namespaces
  return workspace.data.value.projects.filter((p) => links.some((l) => l.project_id === p.id && l.namespace_id === namespaceId)).map((p) => p.name)
}
const filteredProject = computed(() => workspace.data.value.projects.find((p) => p.id === Number(route.query.project_id)))
const bindingLink = computed(() => ({
  query: { tab: 'units', panel: 'units', project_id: route.query.project_id, app_id: route.query.app_id },
}))
interface NamespaceDraft {
  id?: number
  name?: string
  mode?: 'select' | 'manual' | 'edit'
  cluster_id?: number
  selection: string[]
}
const nsOpen = ref(false),
  ns = ref<NamespaceDraft>({ selection: [] }),
  clusters = ref<LegacyFields[]>([]),
  error = ref(''),
  busy = ref(false)
const boundCluster = ref<number>()
const unavailableCluster = ref(false)
const candidates = ref<NamespaceCandidate[]>([])
const candidateLoading = ref(false)
const candidateError = ref('')
const candidateAttempt = ref(0)
const candidateLabels: Record<string, string> = {
  associated: '本环境已关联',
  associate: '可关联',
  register: '可登记',
}
function selectable(item: NamespaceCandidate) {
  return item.kind === 'associate' || (item.kind === 'register' && session.environment(props.environment.id, 'cluster.manage'))
}
const selectedCandidates = computed(() => {
  const selected = new Set(ns.value.selection)
  return candidates.value.filter(item => selected.has(item.name) && selectable(item))
})
const canSaveRegistration = computed(() => {
  if (!ns.value.cluster_id) return false
  if (ns.value.mode === 'manual') return session.environment(props.environment.id, 'cluster.manage') && Boolean(ns.value.name?.trim())
  return !candidateLoading.value && selectedCandidates.value.length > 0 && selectedCandidates.value.length === ns.value.selection.length
})
watch([base, () => nsOpen.value && ns.value.mode === 'select' ? ns.value.cluster_id : undefined, candidateAttempt],
  async ([path, clusterId], _, onCleanup) => {
    candidates.value = []
    candidateError.value = ''
    candidateLoading.value = false
    if (!clusterId) return
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    candidateLoading.value = true
    try {
      const result = await api.get<EnvironmentNamespaceCandidates>(path + '/namespace-candidates', { cluster_id: clusterId }, controller.signal)
      if (controller.signal.aborted) return
      candidates.value = result.items
      candidateError.value = result.discovery_error || ''
      const available = new Set(result.items.filter(selectable).map(item => item.name))
      ns.value.selection = ns.value.selection.filter(name => available.has(name))
    } catch (e) {
      if (!controller.signal.aborted) candidateError.value = e instanceof Error ? e.message : '加载命名空间候选失败'
    } finally {
      if (!controller.signal.aborted) candidateLoading.value = false
    }
  },
)
const input = useTemplateRef<{ focus: () => void }>('registrationInput')
const { clean, allowed, dirty } = useDraft(ns, {
  watchQuery: (key) => Boolean(ns.value.mode === 'edit' && key.startsWith('namespace_')),
  canNavigate: () => !busy.value && !allocationBusy.value,
})
const registrationPath = computed(
  () => '/api/namespaces/' + ns.value.id + '?environment_id=' + props.environment.id,
)
const registrationId = computed(() => ns.value.mode === 'edit' ? ns.value.id : undefined)
const rowId = computed(() => allocation.value?.id)
watch(base, closeNs, { flush: 'sync' })
watch([base, query, location.page, location.size], () => {
  if (registrationId.value) closeNs()
  allocation.value = undefined
})
function closeNs() {
  nsOpen.value = false
  ns.value = { selection: [] }
  error.value = ''
  clean()
}
async function cancelNs() {
  if (dirty.value && !(await allowed())) return
  closeNs()
}
async function editRegistration(row: LegacyFields) {
  if (busy.value || allocationBusy.value || !session.environment(props.environment.id, 'cluster.manage') || !await allowed()) return
  allocation.value = undefined
  ns.value = { id: row.id, name: row.name, mode: 'edit', selection: [] }
  error.value = ''
  clean()
  await nextTick()
  input.value?.focus()
}
async function openNs() {
  if (busy.value || allocationBusy.value || !session.environment(props.environment.id, 'environment.config') || !await allowed()) return
  closeNs()
  allocation.value = undefined
  const path = base.value
  busy.value = true
  try {
    const req = await api.get<LegacyFields>(path + '/resource-request')
    if (path !== base.value) return
    const cluster = req.items.find((r: LegacyFields) => r.key === 'cluster')
    boundCluster.value = req.selections.cluster || undefined
    clusters.value = cluster?.options || []
    unavailableCluster.value = !!boundCluster.value && !clusters.value.some((item) => item.id === boundCluster.value)
    if (unavailableCluster.value) {
      clusters.value = [{ id: boundCluster.value, name: '环境已选集群' }]
    }
    ns.value = {
      mode: 'select', selection: [],
      cluster_id: boundCluster.value || cluster?.target?.id || (clusters.value.length === 1 ? clusters.value[0].id : undefined),
    }
    clean()
    nsOpen.value = true
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e, '加载集群列表失败')
  } finally {
    busy.value = false
  }
}
async function saveNs() {
  if (busy.value || !ns.value.mode) return
  if (ns.value.mode === 'edit' ? !session.environment(props.environment.id, 'cluster.manage') : !session.environment(props.environment.id, 'environment.config')) return
  const name = ns.value.name?.trim()
  if (ns.value.mode === 'edit' && !name) {
    error.value = '请填写命名空间名称'
    return
  }
  if (ns.value.mode !== 'edit' && !canSaveRegistration.value) return
  const path = base.value
  let notice = '命名空间登记已保存'
  busy.value = true
  error.value = ''
  try {
    if (ns.value.mode === 'edit') {
      await api.put(registrationPath.value, {
        name,
        tier: props.environment.tier,
        environment_id: props.environment.id,
      })
    } else if (ns.value.mode === 'select') {
      if (!ns.value.cluster_id) return
      const body: EnvironmentNamespaceBatch = {
        cluster_id: ns.value.cluster_id,
        items: selectedCandidates.value.map(({ name, namespace_id }) => ({ name, namespace_id })),
      }
      const result = await api.post<EnvironmentNamespaceBatchResult>(path + '/namespaces/batch', body)
      notice = result.associated ? `已关联 ${result.associated} 个命名空间` : '所选命名空间均已关联'
    } else {
      await api.post(path + '/namespace-registrations', { name, cluster_id: ns.value.cluster_id, mode: 'manual' })
    }
    if (path !== base.value) return
    closeNs()
    await table.value?.reload()
    emit('updated')
    ElMessage.success(notice)
  } catch (e) {
    if (path !== base.value) return
    error.value = errorMessage(e, '保存命名空间登记失败')
    if (ns.value.mode === 'select' && e instanceof ApiError && e.status === 409) candidateAttempt.value++
  } finally {
    busy.value = false
  }
}
async function removeRegistration(id: number) {
  if (busy.value || allocationBusy.value || !session.environment(props.environment.id, 'cluster.manage') || !(await allowed()) || !(await recycleObject('namespace', id))) return
  closeNs()
  allocation.value = undefined
  await table.value?.reload()
  emit('updated')
}
</script>
<template>
  <div class="stack">
    <p class="namespace-intro">命名空间是 Kubernetes 集群内放置工作负载和配置的范围。一个环境可以关联多个命名空间，每个部署单元选择其中一个。</p>
    <el-alert v-if="error && !nsOpen && !registrationId" type="error" :title="error" :closable="false" />
    <!-- @vue-generic {LegacyFields} -->
    <DataTable
      v-if="session.can('namespace.view', 'project.manage')"
      ref="table"
      endpoint="/api/namespaces"
      aria-label="环境命名空间" :action-width="152"
      empty-title="当前环境尚无命名空间"
      :params="{ environment_id: environment.id, q: query }"
      :editing-row-key="rowId"
      :current-page="location.page.value" :page-size="location.size.value" @paginate="location.paginate"
      :columns="[
        { field: 'name', title: '命名空间' },
        { field: 'cluster_name', title: '集群' },
        { field: 'tier', title: '级别' },
        { field: 'projects', title: '已分配项目' },
      ]"
    >
      <template #toolbar>
        <SearchForm label="命名空间查询条件" @submit="location.filter({ q: search.trim() || undefined })" @reset="search = ''; location.filter({ q: undefined })">
          <div><label for="namespace-search">命名空间或集群</label><el-input id="namespace-search" v-model="search" clearable placeholder="输入名称" /></div>
        </SearchForm>
      </template>
      <template #cell-name="{ row }">
        <template v-if="registrationId === row.id">
          <el-input ref="registrationInput" v-model="ns.name" aria-label="登记命名空间名称" :disabled="busy" @keydown.enter.prevent="saveNs" />
          <p v-if="error" class="field-help registration-error" role="alert">{{ error }}</p>
        </template>
        <template v-else>{{ row.name }}</template>
      </template>
      <template #cell-projects="{ row }">{{ assignedNames(row.id).join('、') || '尚未分配' }}</template>
      <template #operations>
        <el-button v-if="session.environment(props.environment.id, 'environment.config')" type="primary" :disabled="busy || allocationBusy" @click="openNs">登记或关联命名空间</el-button>
        <RouterLink v-if="session.can('namespace.view', 'environment.config')" :to="{ query: { ...route.query, tab: 'infra', panel: 'preparations' } }">集群准备记录</RouterLink>
      </template>
      <template #actions="{ row }">
        <template v-if="registrationId === row.id">
          <el-button link type="primary" :loading="busy" :disabled="!dirty" @click="saveNs">保存</el-button>
          <el-button link :disabled="busy" @click="cancelNs">取消</el-button>
        </template>
        <div v-else class="row-icons">
          <el-button v-if="session.scoped('namespace', row.id, 'project.manage')" link type="primary" :icon="Connection" title="分配项目" :aria-label="'分配项目 ' + row.name" :disabled="busy || allocationBusy || rowId === row.id" @click="openAllocation(row)" />
          <el-button v-if="session.scoped('namespace', row.id, 'namespace.view')" link type="primary" :icon="Camera" title="采集现状快照" :aria-label="'采集现状快照 ' + row.name" :disabled="busy || allocationBusy" @click="openSnapshot(row)" />
          <el-button v-if="session.environment(props.environment.id, 'cluster.manage')" link :icon="EditPen" title="编辑登记" :aria-label="'编辑登记 ' + row.name" :disabled="busy || allocationBusy" @click="editRegistration(row)" />
          <RouterLink v-if="session.scoped('namespace', row.id, 'namespace.view')" :to="'/environments/' + environment.id + '/namespaces/' + row.id" title="部署档案" :aria-label="'部署档案 ' + row.name"><el-icon><Document /></el-icon></RouterLink>
          <el-dropdown v-if="session.environment(props.environment.id, 'cluster.manage')" trigger="click">
            <el-button link :aria-label="'更多 ' + row.name + ' 操作'">更多</el-button>
            <template #dropdown><el-dropdown-menu>
              <el-dropdown-item class="danger-item" @click="removeRegistration(row.id)">删除本地登记</el-dropdown-item>
            </el-dropdown-menu></template>
          </el-dropdown>
        </div>
      </template>
      <template #row-editor="{ row }">
        <section class="stack" :aria-label="'分配命名空间 ' + row.name">
          <el-alert v-if="allocationError" :title="allocationError" type="error" show-icon :closable="false" />
          <el-form label-position="top" @submit.prevent="updateAllocation(unallocatedProjects.find((p) => p.id === selectedProject))">
            <el-form-item label="分配给项目">
              <el-select v-model="selectedProject" aria-label="分配给项目" placeholder="选择项目" filterable clearable
                :disabled="allocationBusy" no-data-text="没有可分配的项目">
                <el-option v-for="project in unallocatedProjects" :key="project.id" :label="project.name" :value="project.id" />
              </el-select>
            </el-form-item>
            <div class="namespace-editor-actions">
              <el-button :disabled="allocationBusy" @click="allocation = undefined">关闭</el-button>
              <el-button native-type="submit" type="primary" :loading="allocationBusy" :disabled="!selectedProject">分配</el-button>
            </div>
          </el-form>
          <el-table :data="allocatedProjects" empty-text="尚未分配给项目">
            <el-table-column prop="name" label="已分配项目" />
            <el-table-column fixed="right" label="操作" width="120"><template #default="{ row: project }">
              <el-button link type="danger" :disabled="allocationBusy" @click="updateAllocation(project, true)">取消分配</el-button>
            </template></el-table-column>
          </el-table>
        </section>
      </template>
    </DataTable>
    <section v-else class="hi-card">
      <div class="panel-heading">
        <h2>环境命名空间</h2>
        <el-button v-if="session.environment(props.environment.id, 'environment.config')" @click="openNs">登记或关联命名空间</el-button>
      </div>
      <el-table :data="environment.namespaces" empty-text="当前环境尚无命名空间"
        ><el-table-column prop="name" label="命名空间"
      /></el-table>
    </section>
    <section v-if="filteredProject" class="hi-card allocation-return">
      <span class="muted">{{ filteredProject.name }}</span>
      <RouterLink :to="bindingLink">返回资源绑定</RouterLink>
    </section>
    <EditorDialog
      :model-value="nsOpen"
      title="登记或关联命名空间"
      description="选择同一集群中的一个或多个命名空间，追加到当前环境。"
      :confirm-text="ns.mode === 'select' ? (ns.selection.length ? `关联所选（${ns.selection.length}）` : '关联所选') : '保存'"
      size="small"
      :before-close="allowed"
      :error="error"
      :busy="busy"
      :confirm-disabled="!canSaveRegistration"
      @save="saveNs"
      @update:model-value="closeNs"
    >
      <el-form label-position="top" @submit.prevent="saveNs">
        <el-form-item label="集群">
          <el-select v-model="ns.cluster_id" aria-label="登记目标集群" filterable placeholder="选择集群"
            :disabled="busy || !!boundCluster" no-data-text="暂无适用集群连接" @change="ns.selection = []">
            <el-option v-for="c in clusters" :key="c.id" :label="c.name" :value="c.id" />
          </el-select>
        </el-form-item>
        <p v-if="unavailableCluster" class="field-help">环境原先选择的集群当前不可用。
          <RouterLink :to="{ query: { ...route.query, tab: 'infra', panel: 'resources', focus_slot: 'cluster' } }">调整环境目标集群</RouterLink>
        </p>
        <el-form-item v-if="session.environment(props.environment.id, 'cluster.manage')">
          <el-radio-group v-model="ns.mode" aria-label="命名空间登记方式" :disabled="busy" @change="error = ''">
            <el-radio-button value="select">选择命名空间</el-radio-button>
            <el-radio-button value="manual">手工预登记</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <template v-if="ns.mode === 'select'">
          <el-alert v-if="candidateError" type="warning" :title="candidateError" show-icon :closable="false">
            <el-button link type="primary" :disabled="busy" @click="candidateAttempt++">重试</el-button>
          </el-alert>
          <el-form-item label="命名空间">
            <el-select v-model="ns.selection" aria-label="命名空间候选" multiple filterable clearable collapse-tags collapse-tags-tooltip :max-collapse-tags="3"
              :disabled="busy || !ns.cluster_id" :loading="candidateLoading" loading-text="正在加载命名空间"
              :placeholder="ns.cluster_id ? '选择命名空间（可多选）' : '请先选择集群'" no-data-text="当前集群暂无命名空间候选">
              <el-option v-for="item in candidates" :key="item.name" :value="item.name" :disabled="!selectable(item)"
                :label="item.name + ' · ' + candidateLabels[item.kind]" />
            </el-select>
          </el-form-item>
        </template>
        <el-form-item v-else label="命名空间名称">
          <el-input v-model="ns.name" aria-label="登记命名空间名称" :disabled="busy" />
          <p class="field-help">先在平台保存登记，可在环境准备中创建集群命名空间。</p>
        </el-form-item>
      </el-form>
    </EditorDialog>
    <ClusterSnapshotDialog
      v-if="snapshotNS"
      v-model="snapshotOpen"
      :namespace-id="Number(snapshotNS.id)"
      :namespace-name="String(snapshotNS.name || '')"
    />
  </div>
</template>

<style scoped>
.namespace-intro { margin: 0; color: var(--hi-text-2); font-size: 13px; line-height: 1.6; }
.allocation-return { display: flex; align-items: center; flex-wrap: wrap; gap: 14px; }
.namespace-editor-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.namespace-editor-actions .el-button { margin: 0; }
.registration-error { color: var(--el-color-danger); white-space: normal; }
</style>
