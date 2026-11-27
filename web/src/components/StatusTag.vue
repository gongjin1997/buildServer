<script setup lang="ts">
import { computed } from 'vue'
import { formatValue } from '@/domain/format'
const props = defineProps<{ status?: string }>()
const tone = computed(() =>
  ['success', 'connected', 'approved', 'ready', 'completed'].includes(props.status || '')
    ? 'success'
    : ['failed', 'rejected', 'disconnected'].includes(props.status || '')
      ? 'danger'
      : ['pending_approval', 'unknown'].includes(props.status || '')
        ? 'warning'
        : ['active', 'running', 'uploading', 'applying', 'verifying', 'queued', 'waiting', 'deploying'].includes(props.status || '')
          ? 'primary'
          : 'info',
)
// Work that is executing right now (not merely queued) gets a pulsing dot.
const live = computed(() => ['active', 'running', 'uploading', 'applying', 'verifying', 'deploying'].includes(props.status || ''))
</script>
<template>
  <el-tag class="status-tag" :class="{ 'is-live': live }" :type="tone" size="small" effect="light" disable-transitions>{{
    formatValue('status', status)
  }}</el-tag>
</template>
<style scoped>
.status-tag {
  gap: 5px;
  font-weight: 500;
}
.status-tag::before {
  content: '';
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--el-tag-hover-color);
}
.status-tag.is-live::before {
  animation: status-pulse 1.8s ease-out infinite;
}
@keyframes status-pulse {
  0% { box-shadow: 0 0 0 0 rgba(29, 99, 240, 0.45); }
  70%, 100% { box-shadow: 0 0 0 4px rgba(29, 99, 240, 0); }
}
</style>
