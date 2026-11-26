<script setup lang="ts">
const page = defineModel<number>('page', { required: true }),
  size = defineModel<number>('size', { required: true })
defineProps<{ total: number; showControls?: boolean }>()
const emit = defineEmits<{ change: [] }>()
function changePage(value: number) {
  page.value = value
  emit('change')
}
function changeSize(value: number) {
  size.value = value
  page.value = 1
  emit('change')
}
</script>
<template>
  <footer v-if="total > 0" class="list-pager">
    <span>共 {{ total }} 条</span
    ><el-pagination
      v-if="showControls || total > 20"
      :current-page="page"
      :page-size="size"
      :total="total"
      :page-sizes="[20, 50, 100]"
      :pager-count="5"
      layout="prev, pager, next, sizes"
      @update:current-page="changePage"
      @update:page-size="changeSize"
    />
  </footer>
</template>
<style scoped>
.list-pager {
  border-top: 1px solid var(--hi-border-light);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
  padding-top: 12px;
  margin-top: 12px;
  font-size: 12px;
  color: var(--hi-text-3);
  font-variant-numeric: tabular-nums;
}
@media (max-width: 599px) {
  .list-pager :deep(.el-pagination) {
    flex-wrap: wrap;
  }
  .list-pager :deep(.el-pagination__sizes) {
    margin-left: 0;
  }
}
</style>
