<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, shallowRef } from 'vue'
import type { ScrollbarInstance } from 'element-plus'
import type { TableColumn } from '@/components/dataTable'
import { useScrollEdge } from '@/composables/list/useListLayout'
import { useListContext, type Row } from './context'
import ListCell, { cellEditorMode } from './ListCell'
import ListRowActions from './ListRowActions'
import ListRowPanel from './ListRowPanel'

// The rows as a table on wide screens. Every row is a CSS grid with the same column template, so flexible
// columns share spare width in proportion to their minimum, pinned columns stay put with `position: sticky`,
// and the header stays in view when the frame scrolls.
defineProps<{ maxHeight?: number; skeleton?: boolean }>()
const list = useListContext()
// Element Plus' scrollbar keeps the thin overlay bars the rest of the tables have; its wrap is what scrolls.
const scrollbar = shallowRef<ScrollbarInstance>()
const frame = computed(() => scrollbar.value?.wrapRef)
const { edge } = useScrollEdge(frame)

const selectable = computed(() => list.selection.enabled.value)
const actionsFirst = computed(() => list.hasActions.value && list.actionsFirst.value)
// The last of the columns pinned to the left casts the shadow while the table scrolls sideways.
const pinLast = computed(() => actionsFirst.value ? 'actions' : list.showIndex.value ? 'index' : selectable.value ? 'select' : '')
const actionTrack = computed(() => ({ min: list.actionWidth.value, size: `${list.actionWidth.value}px` }))
const tracks = computed(() => [
  ...(selectable.value ? [{ min: 44, size: '44px' }] : []),
  ...(list.showIndex.value ? [{ min: 60, size: '60px' }] : []),
  ...(actionsFirst.value ? [actionTrack.value] : []),
  ...list.columns.value.map((column) => {
    const min = column.width || column.minWidth || 120
    return { min, size: column.width ? `${column.width}px` : `minmax(${min}px, ${min}fr)` }
  }),
  ...(list.hasActions.value && !actionsFirst.value ? [actionTrack.value] : []),
])
const sheet = computed(() => ({
  '--list-columns': tracks.value.map(track => track.size).join(' '),
  '--list-min-width': tracks.value.reduce((sum, track) => sum + track.min, 0) + 'px',
  '--list-index-left': selectable.value ? '44px' : '0px',
  '--list-actions-left': (selectable.value ? 44 : 0) + (list.showIndex.value ? 60 : 0) + 'px',
}))
const skeletonRows = [72, 48, 64, 40, 56, 68]

// ---- keyboard: one row of the list is in the tab order; arrows move between rows ----
const interactive = computed(() => !!list.editor() || selectable.value)
const active = shallowRef<string>()
const keys = computed(() => list.rows.value.map(list.keyOf))
const current = computed(() => active.value !== undefined && keys.value.includes(active.value) ? active.value : keys.value[0])
const rowElement = (key: string) => frame.value?.querySelector<HTMLElement>(`tr[data-row-key=${JSON.stringify(key)}]`)
function focusRow(key: string) {
  if (!keys.value.includes(key)) return
  active.value = key
  void nextTick(() => rowElement(key)?.focus())
}
const oneLine = new Set(['text', 'password', 'number', 'search', 'url', 'email', 'tel'])
function onRowKey(event: KeyboardEvent, row: Row) {
  const editor = list.editor()
  if (editor?.isEditing(row)) return editor.onKeydown(event)
  const key = list.keyOf(row)
  const position = keys.value.indexOf(key)
  if (event.target !== event.currentTarget) {
    // Batch mode: Enter in a one-line cell moves to the same column of the next row, like a spreadsheet.
    const target = event.target
    if (!editor?.batch.active.value || event.key !== 'Enter' || event.isComposing || !(target instanceof HTMLInputElement)
      || !oneLine.has(target.type) || target.closest('.el-select')) return
    const field = target.closest<HTMLElement>('[data-field]')?.dataset.field
    const next = keys.value[position + (event.shiftKey ? -1 : 1)]
    const control = next !== undefined && field
      ? rowElement(next)?.querySelector<HTMLElement>(`[data-field=${JSON.stringify(field)}] .list-edit :is(input, textarea):not([disabled])`)
      : undefined
    if (control) {
      event.preventDefault()
      control.focus()
    }
    return
  }
  const move = (to: number) => {
    const next = keys.value[Math.max(0, Math.min(keys.value.length - 1, to))]
    event.preventDefault()
    if (next !== undefined) focusRow(next)
  }
  if (event.key === 'ArrowDown') move(position + 1)
  else if (event.key === 'ArrowUp') move(position - 1)
  else if (event.key === 'Home') move(0)
  else if (event.key === 'End') move(keys.value.length - 1)
  else if ((event.key === 'Enter' || event.key === 'F2') && editor?.canEdit(row)) {
    event.preventDefault()
    void editor.open(row)
  } else if (event.key === ' ' && list.selection.canSelect(row)) {
    event.preventDefault()
    list.selection.toggle(row)
  }
}
function onRowDblclick(event: MouseEvent, row: Row) {
  const editor = list.editor()
  if (!editor || editor.isEditing(row) || !editor.canEdit(row)) return
  if (event.target instanceof Element && event.target.closest('a, button, input, textarea, select, label, [role="switch"], .el-select, .el-checkbox, .el-dropdown, .list-edit')) return
  window.getSelection()?.removeAllRanges()
  void editor.open(row)
}
// Cells and rows that hold editors carry classes for their styles: Edge/Chrome before 105 lack the :has selector.
const cellEditing = (row: Row, column: TableColumn) => !!cellEditorMode(list, row, column)
function cellChanged(row: Row, column: TableColumn) {
  return cellEditorMode(list, row, column) === 'batch' && !!list.editor()?.cellDirty(row, column)
}
function rowClass(row: Row, position: number) {
  const editor = list.editor()
  return {
    'is-alt': position % 2 === 1,
    'is-editing': !!editor?.isEditing(row),
    'has-editors': !!editor?.isEditing(row) && list.columns.value.some(column => cellEditing(row, column)),
    'is-last-with-panel': position === list.rows.value.length - 1 && list.hasPanel(row),
    'is-changed': !!editor?.batch.active.value && editor.rowDirty(row),
    'has-error': !!editor?.rowError(row),
    'is-selected': selectable.value && list.selection.isSelected(row),
    'is-fresh': list.fresh(row),
  }
}

// ---- one tooltip for every truncated cell ----
const tip = reactive({ target: undefined as HTMLElement | undefined, text: '', visible: false })
let tipTimer: ReturnType<typeof setTimeout> | undefined
function hideTip() {
  clearTimeout(tipTimer)
  tip.visible = false
  tip.target = undefined
}
function onPointerOver(event: MouseEvent) {
  const cell = event.target instanceof Element ? event.target.closest<HTMLElement>('.cell.is-ellipsis') : null
  if (cell === tip.target) return
  hideTip()
  if (!cell || cell.scrollWidth <= cell.clientWidth + 1 || cell.querySelector('.list-edit')) return
  const text = (cell.textContent || '').trim()
  if (!text) return
  tip.target = cell
  tip.text = text
  tipTimer = setTimeout(() => { tip.visible = true }, 280)
}
function onPointerOut(event: MouseEvent) {
  if (tip.target && !(event.relatedTarget instanceof Node && tip.target.contains(event.relatedTarget))) hideTip()
}
onBeforeUnmount(hideTip)

function scrollToTop() {
  scrollbar.value?.setScrollTop(0)
}
defineExpose({ focusRow, scrollToTop })
</script>

<template>
  <div class="list-grid" :class="{ 'is-env': list.environment, 'is-empty': !list.rows.value.length && !skeleton }" :data-scroll="edge"
    @mouseover="onPointerOver" @mouseout="onPointerOut">
    <el-scrollbar ref="scrollbar" class="list-grid-frame" :max-height="maxHeight" @scroll="hideTip">
      <table class="list-sheet" role="table" :style="sheet" :aria-label="list.label()" :aria-busy="list.loading() || undefined">
        <thead role="rowgroup">
          <tr class="list-head" role="row">
            <th v-if="selectable" class="list-cell is-select is-pin-left" :class="{ 'is-pin-last': pinLast === 'select' }" role="columnheader" scope="col">
              <el-checkbox :model-value="list.selection.all.value" :indeterminate="list.selection.some.value"
                :disabled="!list.selection.candidates.value.length" aria-label="选择本页全部"
                @update:model-value="list.selection.toggleAll(!!$event)" />
            </th>
            <th v-if="list.showIndex.value" class="list-cell is-index is-pin-left" :class="{ 'is-pin-last': pinLast === 'index' }" role="columnheader" scope="col"><div class="cell">序号</div></th>
            <th v-if="actionsFirst" class="list-cell is-actions is-first is-pin-left is-pin-last" role="columnheader" scope="col"><div class="cell">操作</div></th>
            <th v-for="column in list.columns.value" :key="column.field" class="list-cell" :class="column.align && 'is-' + column.align"
              role="columnheader" scope="col" :data-field="column.field"><div class="cell is-ellipsis">{{ column.title }}</div></th>
            <th v-if="list.hasActions.value && !actionsFirst" class="list-cell is-actions is-pin-right" role="columnheader" scope="col"><div class="cell">操作</div></th>
          </tr>
        </thead>
        <tbody v-if="skeleton" role="rowgroup" aria-hidden="true">
          <tr v-for="(width, position) in skeletonRows" :key="position" class="list-row is-skeleton" :class="{ 'is-alt': position % 2 === 1 }" role="row">
            <td v-for="(track, column) in tracks" :key="column" class="list-cell" role="cell">
              <div class="cell"><span class="list-skeleton-bar" :style="{ width: track.min < 70 ? '60%' : (width + column * 7) % 50 + 40 + '%' }" /></div>
            </td>
          </tr>
        </tbody>
        <tbody v-else role="rowgroup">
          <template v-for="(row, position) in list.rows.value" :key="list.keyOf(row)">
            <tr class="list-row" :class="rowClass(row, position)" role="row" :data-row-key="list.keyOf(row)"
              :tabindex="interactive ? (list.keyOf(row) === current ? 0 : -1) : undefined"
              @keydown="onRowKey($event, row)" @dblclick="onRowDblclick($event, row)" @focusin="active = list.keyOf(row)">
              <td v-if="selectable" class="list-cell is-select is-pin-left" :class="{ 'is-pin-last': pinLast === 'select' }" role="cell">
                <el-checkbox :model-value="list.selection.isSelected(row)" :disabled="!list.selection.canSelect(row)"
                  :aria-label="'选择第 ' + list.indexOf(position) + ' 行'" @update:model-value="list.selection.toggle(row, !!$event)" />
              </td>
              <td v-if="list.showIndex.value" class="list-cell is-index is-pin-left" :class="{ 'is-pin-last': pinLast === 'index' }" role="cell"><div class="cell">{{ list.indexOf(position) }}</div></td>
              <td v-if="actionsFirst" class="list-cell is-actions is-first is-pin-left is-pin-last" role="cell">
                <div class="cell"><div class="row-actions" :class="{ 'env-row-actions': list.environment }" :data-record-key="list.keyOf(row)"><ListRowActions :row="row" /></div></div>
              </td>
              <td v-for="column in list.columns.value" :key="column.field" class="list-cell"
                :class="[column.align && 'is-' + column.align, { 'is-cell-changed': cellChanged(row, column) }]" role="cell" :data-field="column.field">
                <div class="cell" :class="{ 'is-ellipsis': column.overflowTooltip !== false, 'has-editor': cellEditing(row, column) }"><ListCell :row="row" :column="column" /></div>
              </td>
              <td v-if="list.hasActions.value && !actionsFirst" class="list-cell is-actions is-pin-right" role="cell">
                <div class="cell"><div class="row-actions" :class="{ 'env-row-actions': list.environment }" :data-record-key="list.keyOf(row)"><ListRowActions :row="row" /></div></div>
              </td>
            </tr>
            <tr v-if="list.hasPanel(row)" class="list-panel-row" role="row">
              <td class="list-panel-cell" role="cell" :colspan="tracks.length"><ListRowPanel :row="row" /></td>
            </tr>
          </template>
        </tbody>
      </table>
    </el-scrollbar>
    <el-tooltip v-if="tip.target" :visible="tip.visible" :content="tip.text" placement="top" virtual-triggering
      :virtual-ref="tip.target" popper-class="list-cell-tip" :enterable="false" />
  </div>
</template>

<style scoped>
.list-grid { position: relative; min-width: 0; --list-line: var(--hi-border-light); --list-row-min: 37px; --list-pad-block: 8px; }
.list-grid.is-env { --list-line: var(--env-line, var(--hi-border)); --list-row-min: 40px; --list-pad-block: 6px; }
.list-grid-frame { border-bottom: 1px solid var(--list-line); }
.list-grid-frame :deep(.el-scrollbar__wrap) { overscroll-behavior-x: contain; }
.list-grid-frame :deep(.el-scrollbar__bar) { z-index: 4; }
.list-grid.is-empty .list-grid-frame { border-bottom: 0; }
.list-sheet {
  display: block; width: 100%; min-width: var(--list-min-width); margin: 0; border: 0; border-spacing: 0;
  color: var(--hi-text-1); font-size: var(--hi-type-label); line-height: 20px; text-align: left;
}
.list-sheet > :is(thead, tbody) { display: block; }
.list-sheet > thead { position: sticky; top: 0; z-index: 3; }
:is(.list-head, .list-row) { display: grid; grid-template-columns: var(--list-columns); }
.list-cell {
  display: flex; align-items: center; box-sizing: border-box; min-width: 0; min-height: var(--list-row-min);
  padding: var(--list-pad-block) 0; border-bottom: 1px solid var(--list-line); background: var(--hi-bg-card);
  font-weight: 400; transition: background-color .15s ease;
}
.list-row:last-child > .list-cell, .list-row.is-last-with-panel > .list-cell { border-bottom-color: transparent; }
.list-head > .list-cell { background: var(--hi-bg-soft); color: var(--hi-text-2); font-weight: 600; }
.list-cell > .cell { flex: 1 1 auto; box-sizing: border-box; min-width: 0; padding: 0 12px; overflow-wrap: anywhere; }
.list-cell > .cell.is-ellipsis { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
/* An editor needs its focus ring, its message and room for long values. */
.list-cell > .cell.has-editor { overflow: visible; white-space: normal; }
.list-cell.is-center > .cell { text-align: center; }
.list-cell.is-right > .cell { text-align: right; }
.list-cell.is-select { justify-content: center; }
.list-cell.is-select :deep(.el-checkbox) { height: 20px; margin: 0; }
.list-cell.is-index > .cell { color: var(--hi-text-2); font-variant-numeric: tabular-nums; }
.list-grid.is-env .list-row > .list-cell:first-child > .cell { color: var(--hi-text-2); }
.list-cell.is-actions > .cell { padding-inline: 12px; text-align: center; }
.list-cell.is-actions .row-actions { display: flex; flex-wrap: wrap; justify-content: center; gap: 4px 8px; }
.list-cell.is-actions .row-actions:empty { display: none; }
.list-cell.is-actions :deep(.el-button + .el-button) { margin-inline-start: 0; }
/* Pinned columns. */
.list-cell.is-pin-left { position: sticky; left: 0; z-index: 2; }
.list-cell.is-index.is-pin-left { left: var(--list-index-left); }
.list-cell.is-actions.is-first.is-pin-left { left: var(--list-actions-left); }
.list-cell.is-actions.is-first > .cell { padding-inline: 8px; }
.list-cell.is-actions.is-first .row-actions { justify-content: flex-start; flex-wrap: nowrap; gap: 2px; }
.list-cell.is-pin-right { position: sticky; right: 0; z-index: 2; }
.list-cell.is-pin-left::after, .list-cell.is-pin-right::before {
  content: ''; position: absolute; top: 0; bottom: -1px; width: 10px; pointer-events: none; opacity: 0; transition: opacity .15s ease;
}
.list-cell.is-pin-left.is-pin-last::after { right: -10px; box-shadow: inset 10px 0 10px -10px rgba(16, 24, 40, .12); }
.list-cell.is-pin-right::before { left: -10px; box-shadow: inset -10px 0 10px -10px rgba(16, 24, 40, .12); }
.list-grid:is([data-scroll="middle"], [data-scroll="end"]) .list-cell.is-pin-left::after { opacity: 1; }
.list-grid:is([data-scroll="start"], [data-scroll="middle"]) .list-cell.is-pin-right::before { opacity: 1; }
/* Row states. Each later rule wins over the ones before it. */
.list-grid.is-env .is-alt > .list-cell { background: var(--el-fill-color-lighter); }
.list-grid .list-row:hover > .list-cell { background: var(--hi-bg-hover); }
.list-grid .list-row.is-selected > .list-cell { background: var(--el-color-primary-light-9); }
.list-grid .list-row.is-editing > .list-cell { background: var(--hi-bg-hover); }
.list-row.is-editing > .list-cell:first-child { box-shadow: inset 3px 0 0 var(--el-color-primary); }
.list-row.has-error > .list-cell { border-bottom-color: transparent; }
.list-row:focus { outline: none; }
.list-grid .list-row:focus-visible > .list-cell { background: var(--hi-bg-hover); box-shadow: inset 0 1px 0 var(--el-color-primary), inset 0 -1px 0 var(--el-color-primary); }
.list-grid .list-row:focus-visible > .list-cell:first-child { box-shadow: inset 0 1px 0 var(--el-color-primary), inset 0 -1px 0 var(--el-color-primary), inset 2px 0 0 var(--el-color-primary); }
.list-grid .list-row:focus-visible > .list-cell:last-child { box-shadow: inset 0 1px 0 var(--el-color-primary), inset 0 -1px 0 var(--el-color-primary), inset -2px 0 0 var(--el-color-primary); }
.list-grid .list-row.is-fresh > .list-cell { animation: record-fresh 2.6s ease-out; }
@keyframes record-fresh {
  0%, 35% { background-color: var(--el-color-primary-light-9); }
  100% { background-color: var(--hi-bg-card); }
}
@media (prefers-reduced-motion: reduce) {
  .list-grid .list-row.is-fresh > .list-cell { animation: none; background-color: var(--el-color-primary-light-9); }
  .list-cell { transition: none; }
}
/* Batch mode: a changed cell carries a corner mark, whatever control it holds. */
.list-cell.is-cell-changed { position: relative; }
.list-cell.is-cell-changed::before {
  content: ''; position: absolute; top: 0; left: 0; border: 4px solid transparent;
  border-top-color: var(--el-color-primary); border-left-color: var(--el-color-primary);
}
/* A row with cell editors aligns to the top, so a message under one editor does not move the others; text
   beside the editors sits on the line of their content (controls are 32px high, text lines 20px). */
.list-row.is-editing.has-editors > .list-cell { align-items: flex-start; }
.list-row.is-editing.has-editors > .list-cell > .cell:not(.has-editor) { padding-top: 6px; }
.list-row.is-editing.has-editors > .list-cell.is-actions > .cell { padding-top: 4px; }
.list-row.is-editing.has-editors > .list-cell.is-select { padding-top: calc(var(--list-pad-block) + 6px); }
/* The panel under a row keeps to the visible width while the table scrolls sideways. */
.list-panel-row, .list-panel-cell { display: block; }
.list-panel-cell { padding: 0; border-bottom: 1px solid var(--list-line); background: var(--hi-bg-soft); }
.list-panel-row:last-child > .list-panel-cell { border-bottom-color: transparent; }
/* First load: the frame of the list with placeholder rows. */
.list-skeleton-bar {
  display: block; height: 10px; border-radius: 5px;
  background: linear-gradient(90deg, var(--el-fill-color) 25%, var(--el-fill-color-light) 37%, var(--el-fill-color) 63%) 0 0 / 400% 100%;
  animation: list-skeleton 1.4s ease infinite;
}
.list-grid .list-row.is-skeleton:hover > .list-cell { background: var(--hi-bg-card); }
.list-grid.is-env .list-row.is-skeleton.is-alt:hover > .list-cell { background: var(--el-fill-color-lighter); }
@keyframes list-skeleton { from { background-position: 100% 50%; } to { background-position: 0 50%; } }
@media (prefers-reduced-motion: reduce) { .list-skeleton-bar { animation: none; } }
</style>
