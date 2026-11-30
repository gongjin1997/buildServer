<script setup lang="ts">
import SearchForm from '@/components/SearchForm.vue'
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, ApiError } from '@/api/http'
import type { EnvironmentNamespaceCandidates, NamespaceCandidate } from '@/api/generated'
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
const nsOpen = ref(false),
  ns = ref<LegacyFields>({}),
  clusters = ref<LegacyFields[]>([]),
  error = ref(''),
  busy = ref(false)
const boundCluster = ref<number>()
const candidates = ref<NamespaceCandidate[]>([])
const candidateLoading = ref(false)
const candidateError = ref('')
const candidateAttempt = ref(0)
const candidateLabels: Record<string, string> = {
  associated: '本环境已关联',
  associate: '可关联',
  register: '可登记',
}
const selectedCandidate = computed(() => candidates.value.find((item) => item.name === ns.value.selection))
const canSaveRegistration = computed(() => {
  if (!ns.value.cluster_id) return false
  if (ns.value.mode === 'manual') return session.global('cluster.manage') && Boolean(ns.value.name?.trim())
  if (candidateLoading.value) return false
  const kind = selectedCandidate.value?.kind
  return kind === 'associate' || (kind === 'register' && session.global('cluster.manage'))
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
      if (ns.value.selection && !result.items.some((item) => item.name === ns.value.selection && item.kind !== 'associated')) {
        ns.value.selection = undefined
      }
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
  ns.value = {}
  error.value = ''
  clean()
}
async function cancelNs() {
  if (dirty.value && !(await allowed())) return
  closeNs()
}
async function editRegistration(row: LegacyFields) {
  if (busy.value || allocationBusy.value || !session.global('cluster.manage') || !await allowed()) return
  allocation.value = undefined
  ns.value = { id: row.id, name: row.name, mode: 'edit' }
  error.value = ''
  clean()
  await nextTick()
  input.value?.focus()
}
async function openNs() {
  if (busy.value || allocationBusy.value || !session.global('environment.config') || !await allowed()) return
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
    if (boundCluster.value && !clusters.value.some((item) => item.id === boundCluster.value)) {
      clusters.value = [{ id: boundCluster.value, name: '环境已选集群' }]
    }
    ns.value = {
      mode: 'select',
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
  if (ns.value.mode === 'edit' ? !session.global('cluster.manage') : !session.global('environment.config')) return
  const name = ns.value.name?.trim()
  if (ns.value.mode === 'edit' && !name) {
    error.value = '请填写命名空间名称'
    return
  }
  if (ns.value.mode !== 'edit' && !canSaveRegistration.value) return
  const selected = selectedCandidate.value
  busy.value = true
  error.value = ''
  try {
    if (ns.value.mode === 'edit') {
      await api.put(registrationPath.value, {
        name,
        tier: props.environment.tier,
        environment_id: props.environment.id,
      })
    } else if (ns.value.mode === 'select' && selected?.kind === 'associate') {
      await api.post(base.value + '/namespaces', { namespace_id: selected.namespace_id, cluster_id: ns.value.cluster_id })
    } else {
      const manual = ns.value.mode === 'manual'
      await api.post(base.value + '/namespace-registrations', {
        name: manual ? name : selected?.name,
        cluster_id: ns.value.cluster_id,
        mode: manual ? 'manual' : 'discover',
      })
    }
    closeNs()
    await table.value?.reload()
    emit('updated')
    ElMessage.success('命名空间登记已保存')
  } catch (e) {
    error.value = errorMessage(e, '保存命名空间登记失败')
    if (ns.value.mode === 'select' && e instanceof ApiError && e.status === 409) candidateAttempt.value++
  } finally {
    busy.value = false
  }
}
async function removeRegistration(id = ns.value.id) {
  if (busy.value || allocationBusy.value || !session.global('cluster.manage') || !(await allowed()) || !(await recycleObject('namespace', id))) return
  closeNs()
  allocation.value = undefined
  await table.value?.reload()
  emit('updated')
}
</script>
<template>
  <div class="stack">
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
        <el-button v-if="session.global('environment.config')" type="primary" :disabled="busy || allocationBusy" @click="openNs">登记或关联命名空间</el-button>
        <RouterLink v-if="session.can('namespace.view', 'environment.config')" :to="{ query: { ...route.query, tab: 'infra', panel: 'preparations' } }">环境准备</RouterLink>
      </template>
      <template #actions="{ row }">
        <template v-if="registrationId === row.id">
          <el-button link type="primary" :loading="busy" :disabled="!dirty" @click="saveNs">保存</el-button>
          <el-button link :disabled="busy" @click="cancelNs">取消</el-button>
        </template>
        <div v-else class="row-icons">
          <el-button v-if="session.global('project.manage')" link type="primary" :icon="Connection" title="分配项目" :aria-label="'分配项目 ' + row.name" :disabled="busy || allocationBusy || rowId === row.id" @click="openAllocation(row)" />
          <el-button v-if="session.scoped('namespace', row.id, 'namespace.view')" link type="primary" :icon="Camera" title="采集现状快照" :aria-label="'采集现状快照 ' + row.name" :disabled="busy || allocationBusy" @click="openSnapshot(row)" />
          <el-button v-if="session.global('cluster.manage')" link :icon="EditPen" title="编辑登记" :aria-label="'编辑登记 ' + row.name" :disabled="busy || allocationBusy" @click="editRegistration(row)" />
          <RouterLink v-if="session.scoped('namespace', row.id, 'namespace.view')" :to="'/environments/' + environment.id + '/namespaces/' + row.id" title="部署档案" :aria-label="'部署档案 ' + row.name"><el-icon><Document /></el-icon></RouterLink>
          <el-dropdown v-if="session.global('cluster.manage')" trigger="click">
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
        <el-button v-if="session.global('environment.config')" @click="openNs">登记或关联命名空间</el-button>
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
            :disabled="busy || !!boundCluster" no-data-text="暂无适用集群连接" @change="ns.selection = undefined">
            <el-option v-for="c in clusters" :key="c.id" :label="c.name" :value="c.id" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="session.global('cluster.manage')">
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
            <el-select v-model="ns.selection" aria-label="命名空间候选" filterable clearable
              :disabled="busy || !ns.cluster_id" :loading="candidateLoading" loading-text="正在加载命名空间"
              :placeholder="ns.cluster_id ? '搜索命名空间' : '请先选择集群'" no-data-text="当前集群暂无命名空间候选">
              <el-option v-for="item in candidates" :key="item.name" :value="item.name" :disabled="item.kind === 'associated'"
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
.allocation-return { display: flex; align-items: center; flex-wrap: wrap; gap: 14px; }
.namespace-editor-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.namespace-editor-actions .el-button { margin: 0; }
.registration-error { color: var(--el-color-danger); white-space: normal; }
</style>
