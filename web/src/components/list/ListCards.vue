<script setup lang="ts">
import { computed } from 'vue'
import type { TableColumn } from '@/components/dataTable'
import { useListContext, type Row } from './context'
import ListCell, { cellEditorMode } from './ListCell'
import ListRowActions from './ListRowActions'
import ListRowPanel from './ListRowPanel'

// The rows as cards on narrow screens, with the same cells, editors, actions and panels as the grid.
const props = defineProps<{ fields?: string[]; skeleton?: boolean }>()
const list = useListContext()
const columns = computed<TableColumn[]>(() => props.fields
  ? props.fields.flatMap(field => list.columns.value.filter(column => column.field === field))
  : list.columns.value)
/** While a row is edited every editable column shows, even one the card normally leaves out. */
function cardColumns(row: Row) {
  const editor = list.editor()
  if (!props.fields || !editor?.isEditing(row)) return columns.value
  const extra = list.columns.value.filter(column => !columns.value.includes(column) && editor.cellMode(row, column))
  return [...columns.value, ...extra]
}
function cardClass(row: Row) {
  const editor = list.editor()
  return {
    'editing-record': !!editor?.isEditing(row),
    'is-changed': !!editor?.batch.active.value && editor.rowDirty(row),
    'is-selected': list.selection.enabled.value && list.selection.isSelected(row),
    'is-fresh': list.fresh(row),
  }
}
function onKey(event: KeyboardEvent, row: Row) {
  const editor = list.editor()
  if (editor?.isEditing(row)) editor.onKeydown(event)
}
</script>

<template>
  <div v-if="skeleton" class="mobile-records" aria-hidden="true">
    <div v-for="n in 3" :key="n" class="mobile-record is-skeleton">
      <span class="list-skeleton-bar" style="width: 55%" /><span class="list-skeleton-bar" style="width: 80%" /><span class="list-skeleton-bar" style="width: 40%" />
    </div>
  </div>
  <div v-else class="mobile-records" role="list" :aria-label="list.label()">
    <article v-for="(row, position) in list.rows.value" :key="list.keyOf(row)" class="mobile-record" :class="cardClass(row)"
      role="listitem" :data-row-key="list.keyOf(row)" @keydown="onKey($event, row)">
      <el-checkbox v-if="list.selection.enabled.value" class="mobile-select" :model-value="list.selection.isSelected(row)"
        :disabled="!list.selection.canSelect(row)" :aria-label="'选择第 ' + list.indexOf(position) + ' 条'"
        @update:model-value="list.selection.toggle(row, !!$event)">选择</el-checkbox>
      <dl>
        <div v-for="column in cardColumns(row)" :key="column.field" :class="{ 'has-editor': !!cellEditorMode(list, row, column) }" :data-field="column.field">
          <dt>{{ column.title }}</dt>
          <dd><ListCell :row="row" :column="column" /></dd>
        </div>
      </dl>
      <div v-if="list.hasActions.value" class="row-actions" :data-record-key="list.keyOf(row)"><ListRowActions :row="row" /></div>
      <ListRowPanel v-if="list.hasPanel(row)" :row="row" />
    </article>
  </div>
</template>

<style scoped>
.mobile-record { padding: 13px 0; border-bottom: 1px solid var(--hi-border-light); }
.mobile-record:last-child { border: 0; }
.mobile-record + .mobile-record { margin-top: 4px; }
.mobile-record dl { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 15px; margin: 0; }
.mobile-record dl > div:first-child { grid-column: 1 / -1; }
.mobile-record dl > div:first-child dd { font-size: var(--hi-type-body); font-weight: 600; }
.mobile-record dt { margin-bottom: 3px; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.mobile-record dd { margin: 0; overflow-wrap: anywhere; font-size: var(--hi-type-label); }
.mobile-record .row-actions:not(:empty) { margin-top: 10px; }
.mobile-record.editing-record { border-color: var(--el-color-primary-light-5); background: var(--hi-bg-hover); }
.mobile-record.is-selected { background: var(--el-color-primary-light-9); }
/* An editor takes the whole width of the card. */
.mobile-record.editing-record dl > div, .mobile-record dl > div.has-editor, .mobile-record [data-field="value"] { grid-column: 1 / -1; }
.mobile-record dd :deep(.el-input), .mobile-record dd :deep(.el-select) { min-width: 0; max-width: 100%; }
.mobile-record.is-fresh { animation: record-fresh-card 2.6s ease-out; }
@keyframes record-fresh-card {
  0%, 35% { background-color: var(--el-color-primary-light-9); }
  100% { background-color: transparent; }
}
@media (prefers-reduced-motion: reduce) { .mobile-record.is-fresh { animation: none; background-color: var(--el-color-primary-light-9); } }
.mobile-select { margin-bottom: 6px; }
.mobile-record :deep(.table-record-editor) { margin-top: 12px; }
.mobile-record.is-skeleton { display: grid; gap: 12px; }
.mobile-record.is-skeleton .list-skeleton-bar { display: block; height: 10px; border-radius: 5px; background: var(--el-fill-color); }
</style>
