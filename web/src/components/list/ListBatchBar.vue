<script setup lang="ts">
// The footer of batch mode: how many rows hold unsaved changes, with 保存 and 放弃. It stays in view.
defineProps<{ count: number; busy: boolean; error?: string }>()
defineEmits<{ save: []; discard: [] }>()
</script>

<template>
  <div class="list-batch-bar" :class="{ 'has-changes': count > 0 }" role="region" aria-label="批量修改">
    <span class="batch-count" aria-live="polite">
      <template v-if="count">已修改 <strong>{{ count }}</strong> 项</template>
      <template v-else>尚无修改</template>
    </span>
    <span v-if="error" class="batch-error" role="alert">{{ error }}</span>
    <span class="batch-actions">
      <slot />
      <el-button :disabled="busy || !count" @click="$emit('discard')">放弃</el-button>
      <el-button type="primary" :loading="busy" :disabled="!count" @click="$emit('save')">保存</el-button>
    </span>
  </div>
</template>

<style scoped>
.list-batch-bar {
  display: flex; flex-wrap: wrap; align-items: center; gap: 8px 14px; margin-top: 10px; padding: 8px 12px;
  border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft);
  color: var(--hi-text-2); font-size: var(--hi-type-label);
}
.list-batch-bar.has-changes { border-color: var(--el-color-primary-light-5); background: var(--el-color-primary-light-9); color: var(--hi-text-1); }
.batch-count strong { color: var(--el-color-primary); font-weight: 600; font-variant-numeric: tabular-nums; }
.batch-error { color: var(--el-color-danger); }
.batch-actions { display: flex; align-items: center; gap: 8px; margin-inline-start: auto; }
.batch-actions :deep(.el-button + .el-button) { margin-inline-start: 0; }
</style>
