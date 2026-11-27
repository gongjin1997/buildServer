<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { RecycleRecord, RestorePreview, RestoreRequest } from '@/api/generated'
import { ApiError, api } from '@/api/http'
import type { Row } from '@/api/types'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import ListSearch from '@/components/ListSearch.vue'
import PageHeader from '@/components/PageHeader.vue'
import { useListLocation } from '@/composables/useListLocation'
import { recycleTargetKey, recycleTypeNames } from '@/composables/useRecycle'
import { errorMessage } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { useWorkspaceStore } from '@/stores/workspace'

const list = useListLocation()
const table = ref<InstanceType<typeof DataTable>>()
const search = ref(list.value('q'))
const filters = computed(() => ({ q: list.value('q'), type: list.value('type') }))
const typeDraft = ref(filters.value.type)
watch(filters, ({ q, type }) => { search.value = q; typeDraft.value = type })
const selected = ref<RecycleRecord[]>([])
const selectionKeys = computed(() => new Set(selected.value.map(recycleTargetKey)))
const restore = ref<{ request: RestoreRequest; key: string }>()
const preview = ref<RestorePreview>()
const error = ref('')
const loading = ref(false)
const saving = ref(false)
const confirmationStale = ref(false)
let generation = 0
const columns = [
  { field: 'selection', title: '选择', minWidth: 64 },
  { field: 'name', title: '对象', minWidth: 160 },
  { field: 'type', title: '类型', minWidth: 108 },
  { field: 'batch_id', title: '回收批次', minWidth: 100 },
  { field: 'deleted_by', title: '操作人', minWidth: 100 },
  { field: 'deleted_at', title: '删除时间', minWidth: 165 },
]

const rowRecordKey = (row: Row) => row.type + '/' + row.id
function choose(row: Row, value: boolean) {
  if (value) selected.value = [...selected.value, row as RecycleRecord]
  else selected.value = selected.value.filter(item => recycleTargetKey(item) !== rowRecordKey(row))
}
function isSelectable(row: Row) {
  return row.can_restore && row.batch_id > 0 && (selected.value.length === 0 || selected.value[0]?.batch_id === row.batch_id)
}
function openRestore(rows: Row[]) {
  const first = rows[0]
  if (!first) return
  restore.value = { request: { batch_id: first.batch_id, items: rows.map(({ type, id }) => ({ type, id })) }, key: requestId() }
  void refreshPreview()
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
      error.value = reason instanceof Error ? reason.message : '恢复预览失败'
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
    await api.post('/api/recycle/restore', { ...current.request, preview_token: preview.value.token }, { 'Idempotency-Key': current.key })
    for (const item of current.request.items) {
      selected.value = selected.value.filter(row => recycleTargetKey(row) !== recycleTargetKey(item))
    }
    useWorkspaceStore().invalidate()
    ElMessage.success('已恢复所选对象')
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
    <DataTable ref="table" endpoint="/api/recycle" :params="filters" :columns="columns" :action-width="92"
      :row-key="rowRecordKey" :current-page="list.page.value" :page-size="list.size.value"
      empty-title="回收站暂无记录" @paginate="list.paginate">
      <template #filters>
        <ListSearch v-model="search" label="搜索回收记录" placeholder="搜索对象名称或编号"
          @submit="list.filter({ q: $event || undefined, type: typeDraft || undefined })"
          @reset="typeDraft = ''; list.filter({ q: undefined, type: undefined })">
          <label><span>对象类型</span><el-select v-model="typeDraft" placeholder="全部对象类型" clearable aria-label="对象类型">
            <el-option v-for="(label, type) in recycleTypeNames" :key="type" :label="label" :value="type" />
          </el-select></label>
        </ListSearch>
      </template>
      <template #operations>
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
      <template #cell-name="{ row }"><strong>{{ row.name }}</strong><small class="muted">#{{ row.id }}</small></template>
      <template #cell-type="{ value }">{{ recycleTypeNames[value] || value }}</template>
      <template #cell-batch_id="{ value }">{{ value > 0 ? '#' + value : '旧记录' }}</template>
      <template #actions="{ row }">
        <el-button link type="primary" :disabled="!row.can_restore" @click="openRestore([row])">恢复</el-button>
      </template>
    </DataTable>
    <EditorDialog :model-value="!!restore" title="预览恢复影响" confirm-text="确认恢复" :busy="saving"
      :error="error" :confirm-disabled="!preview?.can_apply || loading || confirmationStale" @update:model-value="close" @save="apply">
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
small { display: block; }
.restore-preview { min-height: 48px; }
.restore-preview ul { margin: 0; padding-left: 1.4rem; }
.restore-preview li + li { margin-top: 12px; }
.restore-preview p { margin: 4px 0 0; }
.restore-conflict { color: var(--el-color-danger); }
</style>
