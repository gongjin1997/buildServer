<script setup lang="ts">
// Shown while rows are selected: how many, what can be done with them, and a way out. On wide screens it takes
// the place of the column header, so selecting a row does not move the list.
defineProps<{ count: number; noun: string; all: boolean; some: boolean; overlay?: boolean }>()
defineEmits<{ clear: []; toggleAll: [on: boolean] }>()
</script>

<template>
  <div class="list-selection-bar" :class="{ 'is-overlay': overlay }" role="toolbar" aria-label="批量操作">
    <el-checkbox class="selection-all" :model-value="all" :indeterminate="some" aria-label="选择本页全部"
      @update:model-value="$emit('toggleAll', !!$event)" />
    <span class="selection-count" aria-live="polite">已选择 <strong>{{ count }}</strong> {{ noun }}</span>
    <div class="selection-actions"><slot /></div>
    <el-button class="selection-clear" link @click="$emit('clear')">取消选择</el-button>
  </div>
</template>

<style scoped>
.list-selection-bar {
  display: flex; align-items: center; gap: 8px 12px; box-sizing: border-box; min-height: 37px; padding: 2px 12px 2px 0;
  border-bottom: 1px solid var(--el-color-primary-light-7); background: var(--el-color-primary-light-9);
  color: var(--hi-text-1); font-size: var(--hi-type-label);
}
.list-selection-bar.is-overlay { position: absolute; inset: 0 0 auto 0; z-index: 5; }
:global(.env-table) .list-selection-bar { min-height: 40px; }
.selection-all { flex: none; width: 44px; height: 20px; margin: 0; justify-content: center; }
.selection-count { flex: none; white-space: nowrap; }
.selection-count strong { font-weight: 600; font-variant-numeric: tabular-nums; }
.selection-actions { display: flex; flex: 1 1 auto; flex-wrap: wrap; align-items: center; gap: 6px 8px; min-width: 0; }
.selection-actions :deep(.el-button + .el-button) { margin-inline-start: 0; }
.selection-actions :deep(.el-button:not(.is-link)) { height: 28px; padding-inline: 11px; }
.selection-clear { flex: none; margin-inline-start: auto; }
@media (max-width: 767px) {
  .list-selection-bar { position: sticky; top: 0; z-index: 3; flex-wrap: wrap; padding: 8px 10px; border: 1px solid var(--el-color-primary-light-7); border-radius: var(--hi-radius-sm); margin-bottom: 8px; }
  .selection-all { width: auto; }
}
</style>
