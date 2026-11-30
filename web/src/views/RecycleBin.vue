<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { RecycleRecord, RecyclePage, RestorePreview, RestoreRequest, RecycleResult } from '@/api/generated'
import { ApiError, api } from '@/api/http'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import ListSearch from '@/components/ListSearch.vue'
import PageHeader from '@/components/PageHeader.vue'
import StatusFilter from '@/components/StatusFilter.vue'
import { useListLocation } from '@/composables/useListLocation'
import { recycleTargetKey, recycleTypeNames } from '@/composables/useRecycle'
import { errorMessage } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { useWorkspaceStore } from '@/stores/workspace'

type View = 'batches' | 'objects'
const list = useListLocation()
const table = ref<TableHandle>()
const search = ref(list.value('q'))
const view = computed<View>({
  get: () => (list.value('view') === 'objects' || list.value('batch') ? 'objects' : 'batches'),
  set: value => { void list.filter({ view: value === 'objects' ? 'objects' : undefined, batch: undefined }) },
})
const views: { key: View; title: string }[] = [{ key: 'batches', title: '按删除批次' }, { key: 'objects', title: '按对象' }]
const batchFilter = computed(() => Number(list.value('batch')) || 0)
const filters = computed(() => ({
  q: list.value('q'), type: list.value('type'),
  ...(view.value === 'batches' ? { view: 'batches' } : batchFilter.value ? { batch_id: batchFilter.value } : {}),
}))
const typeDraft = ref(list.value('type'))
watch(() => [list.value('q'), list.value('type')], ([q, type]) => { search.value = q!; typeDraft.value = type! })
const selected = ref<RecycleRecord[]>([])
const selectionKeys = computed(() => new Set(selected.value.map(recycleTargetKey)))
watch(view, () => { selected.value = [] })
const restore = ref<{ request: RestoreRequest; key: string }>()
const preview = ref<RestorePreview>()
const error = ref('')
const loading = ref(false)
const saving = ref(false)
const collecting = ref<number>()
const confirmationStale = ref(false)
let generation = 0
const columns = computed(() => view.value === 'batches'
  ? [
      { field: 'name', title: '删除内容', minWidth: 260, overflowTooltip: false },
      { field: 'deleted_by', title: '操作人', minWidth: 110 },
      { field: 'deleted_at', title: '删除时间', minWidth: 160 },
    ]
  : [
      { field: 'selection', title: '选择', minWidth: 64 },
      { field: 'name', title: '对象', minWidth: 180 },
      { field: 'type', title: '类型', minWidth: 108 },
      { field: 'batch_id', title: '回收批次', minWidth: 100 },
      { field: 'deleted_by', title: '操作人', minWidth: 100 },
      { field: 'deleted_at', title: '删除时间', minWidth: 160 },
    ])

const rowRecordKey = (row: RecycleRecord) => row.type + '/' + row.id
function companions(row: RecycleRecord) {
  const parts = (row.batch_types ?? []).map(item => `${item.count} 个${recycleTypeNames[item.type] || item.type}`)
  return parts.length ? `连同 ${parts.join('、')}` : ''
}
function choose(row: RecycleRecord, value: boolean) {
  if (value) selected.value = [...selected.value, row]
  else selected.value = selected.value.filter(item => recycleTargetKey(item) !== rowRecordKey(row))
}
function isSelectable(row: RecycleRecord) {
  return row.can_restore && row.batch_id > 0 && (selected.value.length === 0 || selected.value[0]?.batch_id === row.batch_id)
}
function openRestore(rows: RecycleRecord[]) {
  const first = rows[0]
  if (!first) return
  restore.value = { request: { batch_id: first.batch_id, items: rows.map(({ type, id }) => ({ type, id })) }, key: requestId() }
  void refreshPreview()
}
// A whole batch is restored together; the list shows its root, so fetch every object in the batch first.
async function restoreBatch(row: RecycleRecord) {
  if (row.batch_id <= 0 || (row.batch_size ?? 1) <= 1) {
    openRestore([row])
    return
  }
  if (collecting.value) return
  collecting.value = row.batch_id
  try {
    const items: RecycleRecord[] = []
    let total = 1
    while (items.length < total) {
      const page = await api.get<RecyclePage>('/api/recycle', { batch_id: row.batch_id, limit: 100, offset: items.length })
      if (!page.items.length) break
      items.push(...page.items)
      total = page.total
    }
    openRestore(items)
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '读取回收批次失败'))
  } finally {
    collecting.value = undefined
  }
}
function showBatch(row: RecycleRecord) {
  void list.filter({ view: 'objects', batch: String(row.batch_id), q: undefined, type: undefined })
}
async function refreshPreview() {
  const current = restore.value
  if (!current) return
  const version = ++generation
  error.value = ''
  confirmationStale.value = false
  loading.value = true
  try {
    const data = await api.post<RestorePreview>('/api/recycle/restore/preview', current.request)
    if (version === generation) preview.value = data
  } catch (reason) {
    if (version === generation) {
      confirmationStale.value = true
      error.value = errorMessage(reason, '恢复预览失败')
    }
  } finally {
    if (version === generation) loading.value = false
  }
}
function close() {
  generation++
  loading.value = false
  restore.value = undefined
  preview.value = undefined
}
async function apply() {
  const current = restore.value
  if (!current || saving.value || loading.value || !preview.value?.can_apply || confirmationStale.value) return
  saving.value = true
  error.value = ''
  try {
    await api.post<RecycleResult>('/api/recycle/restore', { ...current.request, preview_token: preview.value.token }, { 'Idempotency-Key': current.key })
    for (const item of current.request.items) {
      selected.value = selected.value.filter(row => recycleTargetKey(row) !== recycleTargetKey(item))
    }
    useWorkspaceStore().invalidate()
    ElMessage.success(current.request.items.length > 1 ? `已恢复 ${current.request.items.length} 个对象` : '已恢复所选对象')
    close()
    await table.value?.reload()
  } catch (reason) {
    confirmationStale.value = !(reason instanceof ApiError) || reason.status !== 0
    error.value = errorMessage(reason, '恢复未完成')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="stack collection-page">
    <PageHeader title="回收站" :refresh="() => table?.reload()" />
    <!-- @vue-generic {RecycleRecord} -->
    <DataTable :key="view" ref="table" endpoint="/api/recycle" :params="filters" :columns="columns" :action-width="view === 'batches' ? 150 : 92"
      :row-key="rowRecordKey" :current-page="list.page.value" :page-size="list.size.value"
      :mobile-fields="view === 'batches' ? ['name', 'deleted_by', 'deleted_at'] : undefined"
      :empty-title="batchFilter ? '此批次没有可恢复的对象' : '回收站暂无记录'" @paginate="list.paginate">
      <template #filters>
        <div class="recycle-filters">
          <ListSearch v-model="search" label="搜索回收记录" placeholder="搜索对象名称或编号"
            @submit="list.filter({ q: $event || undefined, type: typeDraft || undefined })"
            @reset="typeDraft = ''; list.filter({ q: undefined, type: undefined, batch: undefined })">
            <label><span>对象类型</span><el-select v-model="typeDraft" placeholder="全部对象类型" clearable aria-label="对象类型">
              <el-option v-for="(label, type) in recycleTypeNames" :key="type" :label="label" :value="type" />
            </el-select></label>
          </ListSearch>
          <div class="recycle-filter-row">
            <StatusFilter v-model="view" label="展示方式" :items="views" />
            <el-tag v-if="batchFilter" closable @close="list.filter({ batch: undefined })">回收批次 #{{ batchFilter }}</el-tag>
            <span v-if="view === 'batches'" class="muted">一次删除连带移入回收站的对象归为一个批次，可整批恢复。</span>
          </div>
        </div>
      </template>
      <template v-if="view === 'objects'" #operations>
        <el-button type="primary" :disabled="selected.length === 0" @click="openRestore(selected)">恢复所选</el-button>
        <el-button v-if="selected.length" link @click="selected = []">取消选择（{{ selected.length }}）</el-button>
      </template>
      <template #cell-selection="{ row }">
        <el-tooltip
          v-if="row.batch_id > 0"
          :disabled="isSelectable(row)"
          :content="row.can_restore ? '批量恢复仅支持勾选同一回收批次的对象' : '当前账号无此对象的恢复权限'"
          placement="right"
        >
          <span>
            <el-checkbox :disabled="!isSelectable(row)"
              :model-value="selectionKeys.has(rowRecordKey(row))" :aria-label="'选择 ' + row.name"
              @change="choose(row, $event === true)" />
          </span>
        </el-tooltip>
      </template>
      <template #cell-name="{ row }">
        <div v-if="view === 'batches'" class="recycle-batch">
          <span class="recycle-type">{{ recycleTypeNames[row.type] || row.type }}</span>
          <span class="recycle-batch-text">
            <strong>{{ row.name }}</strong>
            <small>{{ companions(row) || (row.batch_id > 0 ? '单个对象' : '早期删除记录，需单独恢复') }}</small>
          </span>
        </div>
        <template v-else><strong>{{ row.name }}</strong><small class="muted recycle-id">#{{ row.id }}</small></template>
      </template>
      <template #cell-type="{ value }">{{ recycleTypeNames[String(value)] || value }}</template>
      <template #cell-batch_id="{ value }">{{ Number(value) > 0 ? '#' + value : '旧记录' }}</template>
      <template #actions="{ row }">
        <template v-if="view === 'batches'">
          <el-button link type="primary" :disabled="!row.can_restore" :loading="collecting === row.batch_id" @click="restoreBatch(row)">
            {{ (row.batch_size ?? 1) > 1 ? '恢复整批' : '恢复' }}
          </el-button>
          <el-button v-if="(row.batch_size ?? 1) > 1" link type="primary" @click="showBatch(row)">查看对象</el-button>
        </template>
        <el-button v-else link type="primary" :disabled="!row.can_restore" @click="openRestore([row])">恢复</el-button>
      </template>
    </DataTable>
    <EditorDialog :model-value="!!restore" title="预览恢复影响" :confirm-text="restore && restore.request.items.length > 1 ? `恢复 ${restore.request.items.length} 个对象` : '确认恢复'"
      :busy="saving" :error="error" :confirm-disabled="!preview?.can_apply || loading || confirmationStale" @update:model-value="close" @save="apply">
      <div v-loading="loading" class="restore-preview" :aria-busy="loading">
        <ul v-if="preview">
          <li v-for="item in preview.items" :key="recycleTargetKey(item)">
            <strong>{{ item.name }}</strong> · {{ recycleTypeNames[item.type] || item.type }}
            <p v-for="check in preview.online_checks.filter(entry => recycleTargetKey(entry.target) === recycleTargetKey(item))"
              :key="check.state">{{ check.message }}</p>
            <p v-for="blocker in preview.blockers.filter(entry => recycleTargetKey(entry.target) === recycleTargetKey(item) &&
              !preview?.online_checks.some(check => check.message === entry.message && recycleTargetKey(check.target) === recycleTargetKey(item)))"
              :key="blocker.message" class="restore-conflict">{{ blocker.message }}</p>
          </li>
        </ul>
      </div>
      <template v-if="confirmationStale || preview && !preview.can_apply" #footer-leading>
        <el-button :disabled="saving || loading" @click="refreshPreview">重新预览</el-button>
      </template>
    </EditorDialog>
  </div>
</template>

<style scoped>
.recycle-filters { display: grid; gap: 12px; width: 100%; min-width: 0; }
.recycle-filter-row { display: flex; flex-wrap: wrap; align-items: center; gap: 10px 16px; }
.recycle-id { display: block; }
.recycle-batch { display: flex; align-items: center; gap: 10px; min-width: 0; }
.recycle-type {
  flex: none; min-width: 64px; padding: 2px 8px; border-radius: 4px; background: var(--hi-bg-soft);
  color: var(--hi-text-2); font-size: var(--hi-type-caption); text-align: center;
}
.recycle-batch-text { display: grid; min-width: 0; }
.recycle-batch-text strong { overflow: hidden; font-weight: 500; text-overflow: ellipsis; white-space: nowrap; }
.recycle-batch-text small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.restore-preview { min-height: 48px; max-height: min(60vh, 520px); overflow: auto; }
.restore-preview ul { margin: 0; padding-left: 1.4rem; }
.restore-preview li + li { margin-top: 12px; }
.restore-preview p { margin: 4px 0 0; }
.restore-conflict { color: var(--el-color-danger); }
</style>
