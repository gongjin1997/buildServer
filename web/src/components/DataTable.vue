<script setup lang="ts" generic="T extends object, D extends object = Record<string, unknown>">
import { computed, inject, onBeforeUnmount, provide, reactive, ref, shallowRef, useAttrs, useSlots, watch } from 'vue'
import type { PageResult, Query } from '@/api/types'
import { environmentIdentityKey } from '@/composables/environmentIdentity'
import { useListData } from '@/composables/list/useListData'
import { useNarrowScreen, useSheetHeight } from '@/composables/list/useListLayout'
import { useListSelection } from '@/composables/list/useListSelection'
import type { RowEditor } from '@/composables/list/useRowEditor'
import { confirmDiscard } from '@/composables/workflow'
import { defaultRowKey, type EditMode, type RowKey, type TableColumn, type TableHandle } from './dataTable'
import { listContextKey, type ListContext } from './list/context'
import EmptyState from './EmptyState.vue'
import ListBatchBar from './list/ListBatchBar.vue'
import ListCards from './list/ListCards.vue'
import ListGrid from './list/ListGrid.vue'
import ListPager from './ListPager.vue'
import ListSelectionBar from './list/ListSelectionBar.vue'

// A server-paged list: filters and actions above, the rows as a grid (cards on narrow screens), the pager below.
// Selection and editing are built in: pass `selectable` for a selection column with its action bar, and an
// `editor` (useRowEditor) for row editing and batch mode. The pieces live in ./list and composables/list.
const props = withDefaults(
  defineProps<{
    endpoint: string
    params?: Query
    title?: string
    emptyTitle?: string
    columns: TableColumn<T, D>[]
    hideIndex?: boolean
    inactive?: boolean
    actions?: boolean
    actionWidth?: number
    /** Puts the 操作 column right after 序号 instead of at the end. */
    actionsFirst?: boolean
    currentPage?: number
    pageSize?: number
    mobileFields?: string[]
    rowKey?: (row: T) => RowKey
    /** Adds a selection column; rows for which it returns false cannot be selected. */
    selectable?: (row: T) => boolean
    /** What the selection counts, as in 已选择 3 条授权. */
    selectionNoun?: string
    /** Rows to flash briefly, such as records just created. */
    highlightKeys?: RowKey[]
    /** Row and batch editing of this list. */
    editor?: RowEditor<T, D>
    /** Key of the row whose `row-detail` panel is open. */
    detailKey?: RowKey | null
  }>(),
  { actions: true, selectionNoun: '项' },
)
/** The selected rows on the current page. Reloading or paging clears the selection. */
const selected = defineModel<T[]>('selected', { default: () => [] })
const emit = defineEmits<{ paginate: [page: number, size: number]; loaded: [result: PageResult<T>] }>()
type EditSlot = (props: {
  row: T; draft: D; mode: EditMode; error?: string; disabled: boolean
  commit: () => Promise<boolean>; cancel: () => Promise<boolean>
}) => unknown
defineSlots<{
  [cell: `cell-${string}`]: (props: { row: T; value: unknown }) => unknown
  [edit: `edit-${string}`]: EditSlot
  actions?: (props: { row: T }) => unknown
  /** Extra buttons before 取消 and 保存 in the row being edited. */
  'editing-actions'?: (props: { row: T; draft: D; busy: boolean }) => unknown
  /** A form under the row being edited, for what does not fit in cells. */
  'row-editor'?: (props: { row: T; draft: D; busy: boolean }) => unknown
  /** A panel under the row named by `detailKey`. */
  'row-detail'?: (props: { row: T }) => unknown
  /** Actions on the selected rows. */
  selection?: (props: { rows: T[]; clear: () => void }) => unknown
  /** Extra content in the batch bar, before 放弃 and 保存. */
  batch?: () => unknown
  toolbar?: () => unknown
  filters?: () => unknown
  operations?: () => unknown
  feedback?: () => unknown
  empty?: () => unknown
}>()
const slots = useSlots()
const attrs = useAttrs()
const environmentList = !!inject(environmentIdentityKey, undefined)
const getRowKey = (row: T): RowKey => props.rowKey?.(row) ?? defaultRowKey(row)
const keyOf = (row: T) => String(getRowKey(row))

// ---- rows ----
const { rows, total, page, size, loading, error, latest, reload, findRowPage } = useListData<T>(
  { endpoint: () => props.endpoint, params: () => props.params, inactive: () => props.inactive, currentPage: () => props.currentPage, pageSize: () => props.pageSize },
  getRowKey,
  {
    corrected: (correctedPage, correctedSize) => emit('paginate', correctedPage, correctedSize),
    // Other rows are coming: what was open or staged belongs to the rows that leave.
    changed: () => {
      const editor = props.editor
      if (!editor) return
      editor.close()
      if (editor.batch.count.value) editor.batch.discard()
    },
  },
)
watch(latest, (result) => { if (result) emit('loaded', result) })
// Page and size as last shown, to go back to when the user keeps unsaved edits instead of paging.
const shown = { page: page.value, size: size.value }
watch(rows, () => {
  Object.assign(shown, { page: page.value, size: size.value })
  const editing = props.editor?.key.value
  if (editing !== undefined && !rows.value.some(row => keyOf(row) === editing)) props.editor!.close()
})
async function paginate() {
  if (props.currentPage !== undefined) {
    emit('paginate', page.value, size.value)
    page.value = props.currentPage
    size.value = props.pageSize ?? size.value
  } else if (props.editor && !await props.editor.leave()) {
    page.value = shown.page
    size.value = shown.size
  } else void reload()
}
const filterKeys = ['q', 'name', 'status', 'state', 'category', 'kind', 'type', 'tier', 'level', 'group', 'key', 'value', 'flow', 'description', 'actor', 'module', 'object_type', 'object_id', 'result', 'from', 'to', 'source', 'check']
const filtered = computed(() => filterKeys.some((key) => {
  const value = props.params?.[key]
  return value != null && value !== ''
}))
const empty = computed(() => (filtered.value ? '没有匹配的记录' : props.emptyTitle || '暂无记录'))
// First load: no rows to keep on screen yet, so the frame shows placeholder rows instead of a spinner.
const firstLoad = computed(() => loading.value && !rows.value.length)

// ---- selection, flashing, layout ----
const selection = useListSelection<T>(rows, selected, getRowKey, () => props.selectable)
const flashed = ref(new Set<string>())
const flashTimers = new Set<ReturnType<typeof setTimeout>>()
function flash(key: string) {
  flashed.value = new Set(flashed.value).add(key)
  const timer = setTimeout(() => {
    flashTimers.delete(timer)
    const next = new Set(flashed.value)
    next.delete(key)
    flashed.value = next
  }, 2600)
  flashTimers.add(timer)
}
const fresh = (row: T) => flashed.value.has(keyOf(row)) || !!props.highlightKeys?.some(key => String(key) === keyOf(row))
const mobile = useNarrowScreen()
const panelElement = ref<HTMLElement>()
const resultsElement = ref<HTMLElement>()
const sheetHeight = useSheetHeight(panelElement, resultsElement, () => environmentList && !mobile.value)
const grid = shallowRef<InstanceType<typeof ListGrid>>()
watch([page, size], () => grid.value?.scrollToTop(), { flush: 'post' })

// What the toolbar holds, read from its content: a toolbar whose filters and actions render nothing is hidden, and the
// search button steps back when the actions bring their own primary button. (Edge/Chrome before 105 lack :has, so
// this cannot be left to the style sheet.)
const toolbarElement = ref<HTMLElement>()
const toolbar = reactive({ empty: false, primaryAction: false })
function readToolbar() {
  const element = toolbarElement.value
  if (!element) return
  const filled = (part: string) => !!element.querySelector(':scope > ' + part)?.children.length
  toolbar.empty = !filled('.table-filters') && !filled('.table-actions')
  toolbar.primaryAction = !!element.querySelector(':scope > .table-actions .el-button--primary')
}
let toolbarWatch: MutationObserver | undefined
watch(toolbarElement, (element) => {
  toolbarWatch?.disconnect()
  toolbarWatch = undefined
  if (!element) return
  readToolbar()
  toolbarWatch = new MutationObserver(readToolbar)
  toolbarWatch.observe(element, { childList: true, subtree: true, attributes: true, attributeFilter: ['class'] })
}, { flush: 'post' })

// ---- editing ----
const hasPanel = (row: T) => {
  const editor = props.editor
  return !!editor?.rowError(row) || (!!editor?.isEditing(row) && !!slots['row-editor'])
    || (props.detailKey != null && String(props.detailKey) === keyOf(row) && !!slots['row-detail'])
}
let unbind: (() => void) | undefined
watch(() => props.editor, (editor) => {
  unbind?.()
  unbind = editor?.bind({
    rows, rowKey: getRowKey, columns: () => props.columns, hasSlot: name => !!slots[name],
    reload, element: () => panelElement.value, flash,
  })
}, { immediate: true })
onBeforeUnmount(() => {
  unbind?.()
  toolbarWatch?.disconnect()
  flashTimers.forEach(clearTimeout)
})
const batchActive = computed(() => !!props.editor?.batch.active.value)
async function discardBatch() {
  if (props.editor?.batch.count.value && await confirmDiscard()) props.editor.batch.discard()
}

provide(listContextKey, {
  slots,
  // Pages name the list with an aria-label on <DataTable>; the heading names it otherwise.
  label: () => typeof attrs['aria-label'] === 'string' ? attrs['aria-label'] : props.title,
  columns: computed(() => props.columns),
  rows,
  keyOf,
  editor: () => props.editor,
  selection,
  hasActions: computed(() => props.actions && (!!slots.actions || !!props.editor)),
  actionWidth: computed(() => props.actionWidth ?? (environmentList ? 136 : 168)),
  actionsFirst: computed(() => !!props.actionsFirst),
  showIndex: computed(() => environmentList && !props.hideIndex),
  indexOf: (position: number) => (page.value - 1) * size.value + position + 1,
  environment: environmentList,
  fresh,
  detailKey: () => props.detailKey == null ? undefined : String(props.detailKey),
  hasPanel,
  loading: () => loading.value,
} satisfies ListContext)

const handle: TableHandle = {
  reload,
  findRowPage,
  clearSelection: selection.clear,
  focusRow: key => grid.value?.focusRow(String(key)),
}
defineExpose(handle)
</script>

<template>
  <section ref="panelElement" class="hi-card table-panel" :class="{ 'env-table': environmentList, 'is-batch': batchActive }" :aria-label="title">
    <div v-if="title" class="panel-heading">
      <h2>{{ title }}</h2>
      <div v-if="!inactive && $slots.operations && !$slots.toolbar && !$slots.filters" class="table-actions"><slot name="operations" /></div>
    </div>
    <div v-if="$slots.toolbar || $slots.filters || (!title && !inactive && $slots.operations)" ref="toolbarElement" class="table-toolbar"
      :class="{ 'is-empty': toolbar.empty, 'has-primary-action': toolbar.primaryAction }">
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
      <div ref="resultsElement" class="table-results" v-loading="loading && rows.length > 0" :aria-busy="loading">
        <Transition name="selection-bar">
          <ListSelectionBar v-if="selected.length" :count="selected.length" :noun="selectionNoun" :all="selection.all.value"
            :some="selection.some.value" :overlay="!mobile" @clear="selection.clear()" @toggle-all="selection.toggleAll($event)">
            <slot name="selection" :rows="selected" :clear="selection.clear" />
          </ListSelectionBar>
        </Transition>
        <ListCards v-if="mobile && (rows.length || firstLoad)" :fields="mobileFields" :skeleton="firstLoad" />
        <ListGrid v-else-if="!mobile" ref="grid" :max-height="sheetHeight" :skeleton="firstLoad" />
        <EmptyState v-if="!rows.length && !loading" :title="empty"><slot name="empty" /></EmptyState>
      </div>
    </template>
    <div v-if="!inactive && (!error || rows.length)" class="list-footer" :class="{ 'is-sticky': batchActive || total > size }">
      <ListBatchBar v-if="batchActive" :count="editor!.batch.count.value" :busy="editor!.batch.busy.value" :error="editor!.batch.error.value"
        @save="editor!.batch.save()" @discard="discardBatch"><slot name="batch" /></ListBatchBar>
      <ListPager v-model:page="page" v-model:size="size" :total="total" @change="paginate" />
    </div>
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
  position: relative;
  display: flex;
  flex: 1 0 auto;
  flex-direction: column;
  min-width: 0;
  min-height: 85px;
}
/* Keep the empty state near the header on tall screens instead of centring it in the filled panel. */
.table-results > .empty-state { flex: 1 0 auto; justify-content: flex-start; padding-top: clamp(32px, 10vh, 88px); }
.table-inline-error { margin-bottom: 12px; }
.list-footer { background: var(--hi-bg-card); }
.list-footer.is-sticky { position: sticky; bottom: 0; z-index: 3; }
.selection-bar-enter-active, .selection-bar-leave-active { transition: opacity .16s ease; }
.selection-bar-enter-from, .selection-bar-leave-to { opacity: 0; }
@supports (width: 1cqi) {
  .table-results { container-type: inline-size; }
}

/* A wide action group moves below the filters before individual fields become cramped. */
.table-panel .table-toolbar { flex-wrap: wrap; }
.table-panel .table-toolbar > .table-filters { flex: 1 1 min(100%, 27rem); }
.table-panel .table-toolbar > .table-actions { flex: 0 1 auto; flex-wrap: wrap; }
@container record-list (max-width: 800px) {
  .table-toolbar > .table-filters ~ .table-actions { margin-inline-start: 0; }
}
@container record-list (max-width: 580px) {
  .table-panel .table-toolbar > .table-filters { flex-basis: 100%; }
  .table-actions { justify-content: flex-start; }
}
</style>
