<script lang="ts">
// Status chips with counts: a compact single-choice filter that also summarizes the list.
export interface StatusFilterItem<K extends string = string> {
  key: K
  title: string
  count?: number
  tone?: 'primary' | 'success' | 'warning' | 'danger' | 'info'
}
</script>

<script setup lang="ts" generic="Key extends string">
import { useTemplateRef } from 'vue'
const props = defineProps<{ label: string; items: ReadonlyArray<StatusFilterItem<Key>>; disabled?: boolean }>()
const selected = defineModel<Key>({ required: true })
const group = useTemplateRef<HTMLElement>('group')
function choose(key: Key) {
  if (!props.disabled && key !== selected.value) selected.value = key
}
function move(index: number, delta: number) {
  const next = (index + delta + props.items.length) % props.items.length
  const item = props.items[next]
  if (!item) return
  choose(item.key)
  group.value?.querySelectorAll<HTMLButtonElement>('button')[next]?.focus()
}
</script>

<template>
  <div ref="group" class="status-filter" role="radiogroup" :aria-label="label">
    <button v-for="(item, index) in items" :key="item.key" type="button" role="radio" :aria-checked="item.key === selected"
      :tabindex="item.key === selected ? 0 : -1" :data-tone="item.tone" :disabled="disabled"
      @click="choose(item.key)" @keydown.left.prevent="move(index, -1)" @keydown.right.prevent="move(index, 1)">
      <span class="status-filter-title">{{ item.title }}</span>
      <span v-if="item.count != null" class="status-filter-count">{{ item.count }}</span>
    </button>
  </div>
</template>

<style scoped>
.status-filter { display: flex; flex-wrap: wrap; gap: 8px; min-width: 0; }
.status-filter button {
  display: inline-flex; align-items: center; gap: 6px; min-height: 30px; padding: 4px 10px 4px 12px;
  border: 1px solid var(--hi-border); border-radius: 999px; background: var(--hi-bg-card);
  color: var(--hi-text-2); font: 500 var(--hi-type-label)/20px var(--el-font-family); cursor: pointer;
  transition: border-color .15s, background-color .15s, color .15s;
}
.status-filter button[data-tone]::before {
  content: ''; width: 6px; height: 6px; border-radius: 50%; background: var(--tone, var(--el-color-info));
}
.status-filter button[data-tone=primary] { --tone: var(--el-color-primary); }
.status-filter button[data-tone=success] { --tone: var(--el-color-success); }
.status-filter button[data-tone=warning] { --tone: var(--el-color-warning); }
.status-filter button[data-tone=danger] { --tone: var(--el-color-danger); }
.status-filter button[data-tone=info] { --tone: var(--el-color-info-light-3); }
.status-filter button:hover:not(:disabled) { border-color: var(--el-border-color-hover); color: var(--hi-text-1); }
.status-filter button[aria-checked=true] {
  border-color: var(--el-color-primary-light-5); background: var(--el-color-primary-light-9); color: var(--el-color-primary-dark-2);
}
.status-filter button:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; }
.status-filter button:disabled { cursor: not-allowed; opacity: .6; }
.status-filter-count {
  min-width: 20px; padding: 0 6px; border-radius: 999px; background: var(--hi-bg-soft);
  color: var(--hi-text-2); font: 500 var(--hi-type-caption)/18px var(--hi-font-num); font-variant-numeric: tabular-nums; text-align: center;
}
.status-filter button[aria-checked=true] .status-filter-count { background: var(--hi-bg-card); color: var(--el-color-primary-dark-2); }
@media (max-width: 767px) {
  .status-filter button { min-height: 36px; }
}
</style>
