<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ArrowDown } from '@element-plus/icons-vue'

const props = defineProps<{ label: string; expandable?: boolean; appliedAdvanced?: number; filledAdvanced?: number }>()
const emit = defineEmits<{ submit: []; reset: [] }>()
const expanded = ref(false)
const hiddenConditions = computed(() => props.filledAdvanced ?? props.appliedAdvanced ?? 0)
watch(() => props.appliedAdvanced, count => { if (count) expanded.value = true }, { immediate: true })
</script>

<template>
  <form class="search-form" role="search" :aria-label="label" @submit.prevent="emit('submit')">
    <div class="search-layout" :data-compact="expandable && !expanded">
      <div class="search-fields"><slot :expanded="expanded" /></div>
      <div class="search-actions">
        <button v-if="expandable" type="button" class="search-more" :aria-expanded="expanded" @click="expanded = !expanded">
          {{ expanded ? '收起条件' : '更多条件' }}<span v-if="!expanded && hiddenConditions">（{{ hiddenConditions }}）</span>
          <el-icon><ArrowDown /></el-icon>
        </button>
        <el-button native-type="button" @click="emit('reset')">重置</el-button>
        <el-button type="primary" native-type="submit">查询</el-button>
      </div>
    </div>
  </form>
</template>

<style scoped>
.search-form { container: search / inline-size; width: 100%; min-width: 0; }
.search-layout { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: end; gap: 10px 14px; }
.search-fields {
  display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 154px), 1fr));
  align-items: end; gap: 10px 12px; min-width: 0;
}
.search-layout:where(:has(.search-fields > :last-child:nth-child(2))) { max-width: 660px; }
.search-layout:where(:has(.search-fields > :last-child:nth-child(3))) { max-width: 960px; }
.search-fields > :deep(*) { display: grid; min-width: 0; gap: 5px; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.search-fields :deep(:is(.el-input, .el-select)) { width: 100%; min-width: 0; }
.search-actions { display: flex; align-items: center; justify-content: flex-end; gap: 8px; }
.search-actions .el-button { min-width: 62px; margin: 0; }
.search-more {
  display: inline-flex; align-items: center; gap: 4px; min-height: 32px;
  border: 0; padding: 0 4px; color: var(--el-color-primary); background: transparent; font: inherit; white-space: nowrap;
}
.search-more[aria-expanded=true] .el-icon { transform: rotate(180deg); }
.search-layout:where(:has(> .search-fields > :only-child)) {
  grid-template-columns: minmax(150px, 300px) max-content; justify-content: start;
}
.search-layout:has(> .search-fields > .search-keyword:only-child) :deep(.keyword-label) {
  position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%);
}
@container search (max-width: 780px) {
  .search-fields { grid-template-columns: repeat(auto-fit, minmax(min(100%, 125px), 1fr)); gap: 10px; }
  .search-actions { gap: 6px; }
  .search-actions .el-button { min-width: 54px; padding-inline: 10px; }
}
@container search (max-width: 470px) {
  .search-layout[data-compact="true"] .search-fields > :deep([data-secondary]:not([data-active="true"])) { display: none; }
  .search-layout { grid-template-columns: minmax(0, 1fr); }
  .search-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .search-fields :deep(.search-keyword) { grid-column: 1/-1; }
  .search-more { margin-right: auto; }
  .search-layout:where(:has(> .search-fields > :only-child)) { grid-template-columns: minmax(0, 1fr) auto; gap: 8px; }
  .search-fields:has(> :only-child) { grid-template-columns: minmax(0, 1fr); }
}
@container search (max-width: 455px) {
  .search-layout:has(.search-more) { grid-template-columns: minmax(0, 1fr); }
}
@container search (max-width: 280px) {
  .search-layout:where(:has(> .search-fields > :only-child)), .search-fields { grid-template-columns: minmax(0, 1fr); }
  .search-actions { flex-wrap: wrap; }
}
/* The table reserves its right edge for business actions. Typical PC filters stay on the same baseline. */
@media (min-width: 768px) {
  @container search (min-width: 390px) {
    .search-layout { grid-template-columns: minmax(0, 1fr) max-content; gap: 10px; }
    .search-fields:has(> :last-child:nth-child(2)) { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .search-fields:has(> :last-child:nth-child(3)) { grid-template-columns: repeat(3, minmax(0, 1fr)); }
    /* A leading keyword box holds free text, so it gets more room than the selects beside it. */
    .search-fields:has(> .search-keyword:first-child):has(> :last-child:nth-child(2)) { grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr); }
    .search-fields:has(> .search-keyword:first-child):has(> :last-child:nth-child(3)) { grid-template-columns: minmax(0, 1.6fr) repeat(2, minmax(0, 1fr)); }
  }
}
@media (max-width: 767px) {
  .search-actions :is(.el-button, .search-more), .search-fields :deep(:is(.el-input__wrapper, .el-select__wrapper)) { min-height: 44px; }
}
@media (min-width: 768px) {
  @container search (min-width: 250px) and (max-width: 540px) {
    .search-layout:has(> .search-fields > :last-child:nth-child(2)) {
      grid-template-columns: minmax(0, 1fr) max-content; gap: 8px;
    }
    .search-fields:has(> :last-child:nth-child(2)) :deep(.search-keyword) { grid-column: auto; }
    .search-fields:has(> :last-child:nth-child(2)) {
      grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr); gap: 7px;
    }
    .search-actions { flex-wrap: nowrap; }
    .search-actions .el-button { padding-inline: 9px; min-width: 44px; }
  }
}
</style>
