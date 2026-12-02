<script setup lang="ts" generic="T extends object">
import { computed, inject, onMounted, onBeforeUnmount, ref, watch, watchPostEffect } from 'vue'
import type { TableInstance } from 'element-plus'
import type { PageResult, Query } from '@/api/types'
import { api } from '@/api/http'
import { environmentIdentityKey } from '@/composables/environmentIdentity'
import { useTable } from '@/composables/useTable'
import { formatValue } from '@/domain/format'
import StatusTag from './StatusTag.vue'
import EmptyState from './EmptyState.vue'
import ListPager from './ListPager.vue'
const props = withDefaults(
  defineProps<{
    endpoint: string
    params?: Query
    title?: string
    emptyTitle?: string
    columns: { field: string; title: string; minWidth?: number; overflowTooltip?: boolean }[]
    hideIndex?: boolean
    inactive?: boolean
    actions?: boolean
    actionWidth?: number
    currentPage?: number
    pageSize?: number
    mobileFields?: string[]
    inlineEdit?: boolean
    editingRowKey?: string | number | null
    rowKey?: (row: T) => string | number
    /** Adds a selection column; rows for which it returns false cannot be selected. */
    selectable?: (row: T) => boolean
    /** Rows to flash briefly, such as records just created. */
    highlightKeys?: (string | number)[]
  }>(),
  { actions: true },
)
/** The selected rows on the current page. Reloading or paging clears the selection. */
const selected = defineModel<T[]>('selected', { default: () => [] })
const environmentList = !!inject(environmentIdentityKey, undefined)
const operationWidth = computed(() => props.actionWidth ?? (environmentList ? 136 : 168))
const emit = defineEmits<{ paginate: [page: number, size: number]; loaded: [result: PageResult<T>] }>()
type RowSlot = (props: { row: T }) => unknown
defineSlots<{
  [cell: `cell-${string}`]: (props: { row: T; value: unknown }) => unknown
  actions?: RowSlot
  'row-editor'?: RowSlot
  toolbar?: () => unknown
  filters?: () => unknown
  operations?: () => unknown
  feedback?: () => unknown
  empty?: () => unknown
}>()
// Element Plus types table rows loosely; rows here are always the T loaded from the endpoint.
const asRow = (row: unknown) => row as T
const cellSlot = (name: string): `cell-${string}` => `cell-${name}`
const mobileColumns = computed(() => props.mobileFields ? props.mobileFields.flatMap(field => props.columns.filter(c => c.field === field)) : props.columns)
const field = (row: T, name: string): unknown => (row as Record<string, unknown>)[name]
const getRowKey = (row: T): string | number => props.rowKey?.(row) ?? (field(row, 'id') as number | undefined) ?? String(field(row, 'code') ?? '')
const { rows, total, page, size, loading, error, load, clear, latest } = useTable<T>((p, s) =>
  api.get<PageResult<T>>(props.endpoint, p, s),
)
watch(rows, () => { if (selected.value.length) selected.value = [] })
watch(latest, (result) => { if (result) emit('loaded', result) })
const isEditing = (row: T) => props.editingRowKey != null && String(getRowKey(row)) === String(props.editingRowKey)
// Only the record action opens the editor. The marker column supplies Element Plus's expanded-row slot.
function editorCellSpan({ column }: { column: { type: string; property?: string } }) {
  if (column.type === 'expand') return [0, 0]
  const lastField = props.columns[props.columns.length - 1]?.field
  if (lastField && column.property === lastField) return [1, 2]
  return [1, 1]
}
const highlighted = (row: T) => !!props.highlightKeys?.some(key => String(key) === String(getRowKey(row)))
function editingRowClass({ row }: { row: T }) { return [isEditing(row) ? 'editing-record' : '', highlighted(row) ? 'is-fresh' : ''].filter(Boolean).join(' ') }
const isSelected = (row: T) => selected.value.some(item => getRowKey(item) === getRowKey(row))
function toggleRow(row: T, on: boolean) {
  selected.value = on ? [...selected.value.filter(item => getRowKey(item) !== getRowKey(row)), row] : selected.value.filter(item => getRowKey(item) !== getRowKey(row))
}
function clearSelection() {
  desktopTable.value?.clearSelection()
  selected.value = []
}
const expandedKeys = computed(() => props.inlineEdit ? [] : rows.value.filter(isEditing).map(row => String(getRowKey(row))))
async function findRowPage(key: string | number, signal?: AbortSignal) {
  const matches = (row: T) => String(getRowKey(row)) === String(key)
  if (!loading.value && rows.value.some(matches)) return page.value
  const limit = size.value
  const params = { ...props.params }
  const endpoint = props.endpoint
  for (let offset = 0; !signal?.aborted; offset += limit) {
    const result = await api.get<PageResult<T>>(endpoint, { ...params, limit, offset }, signal)
    if (result.items.some(matches)) return Math.floor(offset / limit) + 1
    if (result.items.length < limit || offset + limit >= result.total) return
  }
}
async function reload(silent = false) {
  if (props.inactive) return clear()
  const corrected = await load(props.params, silent)
  if (corrected !== undefined && props.currentPage !== undefined) emit('paginate', corrected, size.value)
}
watch(
  [() => props.endpoint, () => JSON.stringify(props.params || {}), () => props.currentPage, () => props.pageSize, () => props.inactive],
  () => {
    page.value = props.currentPage ?? 1
    if (props.pageSize) size.value = props.pageSize
    void reload()
  },
  { immediate: true },
)
function paginate() {
  if (props.currentPage !== undefined) {
    emit('paginate', page.value, size.value)
    page.value = props.currentPage
    size.value = props.pageSize ?? size.value
  } else void reload()
}
const filterKeys = ['q', 'name', 'status', 'state', 'category', 'kind', 'type', 'tier', 'level', 'group', 'key', 'value', 'flow', 'description', 'actor', 'module', 'object_type', 'object_id', 'result', 'from', 'to']
const filtered = computed(() => filterKeys.some(key => {
  const value = props.params?.[key]
  return value != null && value !== ''
}))
const empty = computed(() => (filtered.value ? '没有匹配的记录' : props.emptyTitle || '暂无记录'))
const media = window.matchMedia('(max-width: 767px)'),
  mobile = ref(media.matches)
const panelElement = ref<HTMLElement>()
const resultsElement = ref<HTMLElement>()
const desktopTable = ref<TableInstance>()
watch([page, size], () => desktopTable.value?.setScrollTop(0), { flush: 'post' })
const sheetHeight = ref<number>()
watchPostEffect((cleanup) => {
  const panel = panelElement.value
  const results = resultsElement.value
  const main = panel?.closest('main')
  const surface = panel?.closest('.env-work-surface')
  if (!environmentList || mobile.value || !main || !surface || !results || !panel) { sheetHeight.value = undefined; return }
  // Keep the table header, pager and step navigation in view as the filters wrap.
  let rafId = 0
  function measure() {
    if (!panel!.getClientRects().length) return
    const pager = panel!.querySelector('.list-pager')
    const compactConfig = main!.clientHeight <= 740 && panel!.closest('[data-step="system"]')
    const footer = compactConfig ? null : surface!.querySelector('.step-travel')
    const reserve = (pager?.getBoundingClientRect().height ?? 0) + (footer?.getBoundingClientRect().height ?? 0) + (compactConfig ? 16 : 38)
    sheetHeight.value = Math.max(148, Math.floor(main!.getBoundingClientRect().bottom - results!.getBoundingClientRect().top - main!.scrollTop - reserve))
  }
  function scheduleMeasure() {
    if (rafId) return
    rafId = requestAnimationFrame(() => {
      rafId = 0
      measure()
    })
  }
  measure()
  const observer = new ResizeObserver(scheduleMeasure)
  for (const el of [main, ...panel.children, ...surface.children, ...surface.parentElement!.children]) observer.observe(el)
  window.addEventListener('resize', scheduleMeasure)
  cleanup(() => {
    cancelAnimationFrame(rafId)
    observer.disconnect()
    window.removeEventListener('resize', scheduleMeasure)
  })
})
function resize() {
  mobile.value = media.matches
}
onMounted(() => media.addEventListener('change', resize))
onBeforeUnmount(() => media.removeEventListener('change', resize))
defineExpose({ reload, findRowPage, clearSelection })
</script>
<template>
  <section ref="panelElement" class="hi-card table-panel" :class="{ 'env-table': environmentList }" :aria-label="title">
    <div v-if="title" class="panel-heading">
      <h2>{{ title }}</h2>
      <div v-if="!inactive && $slots.operations && !$slots.toolbar && !$slots.filters" class="table-actions"><slot name="operations" /></div>
    </div>
    <div v-if="$slots.toolbar || $slots.filters || (!title && !inactive && $slots.operations)" class="table-toolbar">
      <div v-if="$slots.toolbar || $slots.filters" class="filter-bar table-filters">
        <slot name="toolbar" /><slot name="filters" />
      </div>
      <div v-if="!inactive && $slots.operations" class="table-actions"><slot name="operations" /></div>
    </div>
    <slot v-if="!inactive" name="feedback" />
    <div v-if="inactive" class="table-inactive"><slot name="empty" /></div>
    <el-alert v-else-if="error && !rows.length" :title="error" type="error" :closable="false" show-icon
      ><el-button link type="primary" @click="reload()">重试</el-button></el-alert
    >
    <template v-else>
      <el-alert v-if="error" :title="error" type="warning" :closable="false" show-icon class="table-inline-error"
        ><el-button link type="primary" @click="reload()">重试</el-button></el-alert
      >
      <div ref="resultsElement" class="table-results" v-loading="loading" :aria-busy="loading">
      <div v-if="mobile && rows.length" class="mobile-records">
        <article v-for="row in rows" :key="getRowKey(row)" class="mobile-record"
          :class="{ 'editing-record': isEditing(row), 'is-fresh': highlighted(row) }">
          <el-checkbox v-if="selectable" class="mobile-select" :model-value="isSelected(row)" :disabled="!selectable(row)"
            @update:model-value="toggleRow(row, !!$event)">选择</el-checkbox>
          <dl>
            <div v-for="col in mobileColumns" :key="col.field" :data-field="col.field">
              <dt>{{ col.title }}</dt>
              <dd>
                <slot :name="cellSlot(col.field)" :row="row" :value="field(row, col.field)"
                  ><StatusTag v-if="col.field === 'status'" :status="String(field(row, 'status') ?? '')" /><template v-else>{{
                    formatValue(col.field, field(row, col.field))
                  }}</template></slot
                >
              </dd>
            </div>
          </dl>
          <div v-if="actions && $slots.actions" class="row-actions" :data-record-key="getRowKey(row)"><slot name="actions" :row="row" /></div>
          <div v-if="$slots['row-editor'] && isEditing(row)" class="table-record-editor"><slot name="row-editor" :row="row" /></div>
        </article>
      </div>
      <el-table
        v-if="!mobile" ref="desktopTable"
        :class="{ 'table-head-only': !rows.length, 'inline-edit-table': inlineEdit }"
        :stripe="environmentList" :max-height="sheetHeight"
        :data="rows"
        :row-key="(row: T) => String(getRowKey(row))"
        :expand-row-keys="expandedKeys"
        :row-expandable="isEditing"
        :span-method="$slots['row-editor'] ? editorCellSpan : undefined"
        :row-class-name="editingRowClass"
        style="width: 100%"
        @selection-change="(value: T[]) => selected = value"
      >
        <el-table-column v-if="selectable" type="selection" width="44" :selectable="(row: T) => selectable!(asRow(row))"
          :fixed="mobile ? false : 'left'" class-name="record-select-column" />
        <el-table-column v-if="environmentList && !hideIndex" type="index" label="序号" :index="(i: number) => (page - 1) * size + i + 1" :width="60" :fixed="mobile ? false : 'left'" />
        <el-table-column
          v-for="col in columns"
          :key="col.field"
          :prop="col.field"
          :label="col.title"
          :min-width="col.minWidth || 120"
          :show-overflow-tooltip="col.overflowTooltip !== false"
          ><template #default="{ row }"
            ><slot :name="cellSlot(col.field)" :row="asRow(row)" :value="field(asRow(row), col.field)"
              ><StatusTag v-if="col.field === 'status'" :status="String(field(asRow(row), 'status') ?? '')" /><span v-else>{{
                formatValue(col.field, field(asRow(row), col.field))
              }}</span></slot
            ></template
          ></el-table-column
        >
        <el-table-column v-if="$slots['row-editor']" type="expand" width="1" class-name="record-expander" label-class-name="record-expander">
          <template #default="{ row }"><div v-if="isEditing(asRow(row))" class="table-record-editor"><slot name="row-editor" :row="asRow(row)" /></div></template>
        </el-table-column>
        <el-table-column v-if="actions && $slots.actions" label="操作" :width="operationWidth" :fixed="mobile ? false : 'right'"
          align="center" header-align="center" class-name="record-actions-column">
          <template #default="{ row }"
            ><div class="row-actions" :data-record-key="getRowKey(asRow(row))" :class="{'env-row-actions': environmentList}"><slot name="actions" :row="asRow(row)" /></div></template
        ></el-table-column>
      </el-table>
      <EmptyState v-if="!rows.length && !loading" :title="empty"><slot name="empty" /></EmptyState>
    </div>
    </template>
    <ListPager sticky v-if="!inactive && (!error || rows.length)" v-model:page="page" v-model:size="size" :total="total" @change="paginate" />
  </section>
</template>
<style scoped>
.table-panel {
  container: record-list / inline-size;
  display: flex;
  flex-direction: column;
  min-width: 0;
  max-width: 100%;
}
.table-results {
  display: flex;
  flex: 1 0 auto;
  flex-direction: column;
  min-width: 0;
  min-height: 85px;
}
/* Keep the empty state near the header on tall screens instead of centring it in the filled panel. */
.table-results > .empty-state { flex: 1 0 auto; justify-content: flex-start; padding-top: clamp(32px, 10vh, 88px); }
.table-inline-error { margin-bottom: 12px; }
.table-head-only :deep(.el-table__empty-block) { display: none; }
/* A header-only table cannot be scrolled, so drop the fixed-column edge shadows. */
.el-table.table-head-only { --el-table-fixed-left-column: none; --el-table-fixed-right-column: none; }
.mobile-record {
  padding: 13px 0;
  border-bottom: 1px solid var(--hi-border-light);
}
.mobile-record:last-child {
  border: 0;
}
.mobile-record dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 15px;
  margin: 0;
}
.mobile-record dl > div:first-child {
  grid-column: 1/-1;
}
.mobile-record dl > div:first-child dd {
  font-size: var(--hi-type-body);
  font-weight: 600;
}
.mobile-record dt {
  font-size: var(--hi-type-caption);
  color: var(--hi-text-3);
  margin-bottom: 3px;
}
.mobile-record dd {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: var(--hi-type-label);
}
.mobile-record .row-actions:not(:empty) {
  margin-top: 10px;
}
.mobile-record + .mobile-record {
  margin-top: 4px;
}
.table-panel :deep(.record-expander) { padding: 0; pointer-events: none; }
.table-panel :deep(.record-expander .cell) { display: none; }
.table-panel :deep(.editing-record > td.el-table__cell) { background: var(--hi-bg-hover); }
.inline-edit-table :deep(.row-actions) { flex-wrap: wrap; justify-content: flex-end; gap: 6px; white-space: nowrap; }
.inline-edit-table :deep(.row-actions > .el-button) { margin-inline-start: 0; }
.table-panel :deep(td.el-table__expanded-cell) { padding: 0; background: var(--hi-bg-soft); }
.table-record-editor {
  box-sizing: border-box; position: sticky; left: 0; width: min(100%, var(--editor-surface-width, 100%));
  padding: 14px 16px; border-inline-start: 3px solid var(--el-color-primary); color: var(--hi-text-1);
  white-space: normal; text-align: left; font-size: var(--hi-type-body);
}
.mobile-record .table-record-editor { margin-top: 12px; }
@supports (width: 1cqi) {
  .table-results { container-type: inline-size; }
  .table-record-editor { --editor-surface-width: 100cqi; }
}

/* A wide action group moves below the filters before individual fields become cramped. */
.table-panel .table-toolbar { flex-wrap: wrap; }
.table-panel .table-toolbar > .table-filters { flex: 1 1 min(100%, 27rem); }
.table-panel .table-toolbar > .table-actions { flex: 0 1 auto; flex-wrap: wrap; }
@container record-list (max-width: 800px) {
  .table-toolbar:has(.table-filters) > .table-actions { margin-inline-start: 0; }
}
@container record-list (max-width: 580px) {
  .table-panel .table-toolbar > .table-filters { flex-basis: 100%; }
  .table-actions { justify-content: flex-start; }
}
.mobile-record.editing-record {
  border-color: var(--el-color-primary-light-5);
  background: var(--hi-bg-hover);
}
.mobile-record.editing-record dl > div,
.mobile-record [data-field="value"] { grid-column: 1 / -1; }
.mobile-record dd :deep(.el-input),
.mobile-record dd :deep(.el-select) { min-width: 0; max-width: 100%; }
.table-panel :deep(.el-table .record-actions-column > .cell) { padding-inline: 12px; text-align: center; }
/* Records just created flash once so they can be found in the list. */
.table-panel :deep(.el-table__row.is-fresh > td.el-table__cell),
.mobile-record.is-fresh { animation: record-fresh 2.6s ease-out; }
@keyframes record-fresh {
  0%, 35% { background-color: var(--el-color-primary-light-9); }
  100% { background-color: transparent; }
}
@media (prefers-reduced-motion: reduce) {
  .table-panel :deep(.el-table__row.is-fresh > td.el-table__cell),
  .mobile-record.is-fresh { animation: none; background-color: var(--el-color-primary-light-9); }
}
.mobile-select { margin-bottom: 6px; }
.table-panel :deep(.el-table .record-actions-column .row-actions) { display: flex; justify-content: center; gap: 8px; }
.table-panel :deep(.el-table .record-actions-column .el-button + .el-button) { margin-inline-start: 0; }
</style>
