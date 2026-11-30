<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(defineProps<{
  page: number
  size: number
  total: number
  showControls?: boolean
  sticky?: boolean
  pageSizes?: number[]
}>(), { pageSizes: () => [20, 50, 100] })
const emit = defineEmits<{
  'update:page': [page: number]
  'update:size': [size: number]
  change: [page: number, size: number]
}>()
const pageCount = computed(() => Math.max(1, Math.ceil(props.total / props.size)))
const sizes = computed(() => [...new Set([...props.pageSizes, props.size])].sort((a, b) => a - b))
const showSize = computed(() => sizes.value.length > 1 &&
  (props.showControls || props.total > sizes.value[0] || props.size !== sizes.value[0]))
const firstRow = computed(() => (props.page - 1) * props.size + 1)
const lastRow = computed(() => Math.min(props.total, props.page * props.size))

function changePage(value: number) {
  if (props.page === value) return
  emit('update:page', value)
  emit('change', value, props.size)
}
function jump(event: Event) {
  const input = event.target as HTMLInputElement
  const requested = input.valueAsNumber
  const target = Number.isInteger(requested) ? Math.min(pageCount.value, Math.max(1, requested)) : props.page
  input.value = String(props.page)
  changePage(target)
}
function changeSize(event: Event) {
  const select = event.target as HTMLSelectElement
  const value = Number(select.value)
  if (props.size === value) return
  select.value = String(props.size)
  emit('update:size', value)
  emit('update:page', 1)
  emit('change', 1, value)
}
</script>

<template>
  <nav v-if="total > 0" aria-label="列表分页" class="list-pager" :class="{ 'pager-sticky': sticky && pageCount > 1 }">
    <span class="pager-summary" aria-live="polite" aria-atomic="true">
      <span v-if="pageCount > 1" class="pager-range">显示 {{ firstRow }}–{{ lastRow }} 条 · </span>共 {{ total }} 条
    </span>
    <div v-if="pageCount > 1 || showControls || showSize" class="pager-controls">
      <el-pagination
        v-if="pageCount > 1 || showControls"
        :current-page="page" :page-size="size" :total="total" :pager-count="5"
        layout="prev, pager, slot, next" @update:current-page="changePage"
      >
        <span class="pager-position">
          <input type="number" inputmode="numeric" min="1" :max="pageCount" :value="page"
            aria-label="跳转页码" @change="jump" @keydown.enter.prevent="jump" /> / {{ pageCount }}
        </span>
      </el-pagination>
      <select v-if="showSize" aria-label="每页条数" :value="size" @change="changeSize">
        <option v-for="option in sizes" :key="option" :value="option">{{ option }} 条/页</option>
      </select>
    </div>
  </nav>
</template>

<style scoped>
.list-pager {
  container: paging / inline-size;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  column-gap: 12px;
  row-gap: 4px;
  min-width: 0;
  margin-top: 12px;
  padding: 8px 0;
  border-top: 1px solid var(--hi-border-light);
  color: var(--hi-text-2);
  font-size: var(--hi-type-caption);
  font-variant-numeric: tabular-nums;
}
.pager-sticky {
  position: sticky;
  bottom: 0;
  z-index: 3;
  background: var(--hi-bg-card);
}
.pager-summary { white-space: nowrap; }
.pager-controls { display: flex; align-items: center; gap: 10px; min-width: 0; }
.pager-controls select {
  min-height: 32px;
  padding-inline: 7px 2px;
  color: var(--hi-text-2);
  font: inherit;
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm);
  background-color: var(--hi-bg-card);
}
.pager-position { display: none; }
.pager-position input {
  width: 3.25em; height: 32px; padding: 0 2px; appearance: textfield;
  border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm);
  color: var(--hi-text-1); background: var(--hi-bg-card); text-align: center; font: inherit;
}
.pager-position input::-webkit-inner-spin-button,
.pager-position input::-webkit-outer-spin-button { appearance: none; }
@container paging (max-width: 500px) {
  .pager-range { display: none; }
  .pager-controls { gap: 4px; }
  .pager-controls :deep(.el-pager) { display: none; }
  .pager-position { display: inline; padding-inline: 4px; white-space: nowrap; }
  .pager-controls :deep(.el-pagination button) { min-width: 32px; margin: 0; }
}
@media (max-width: 767px) {
  .pager-position input,
  .pager-controls select,
  .pager-controls :deep(.el-pagination button) { min-height: 40px; }
}
</style>
