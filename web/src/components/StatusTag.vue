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
        : ['running', 'uploading', 'applying', 'verifying', 'queued'].includes(props.status || '')
          ? 'primary'
          : 'info',
)
</script>
<template>
  <el-tag :type="tone" size="small" effect="light" disable-transitions>{{
    formatValue('status', status)
  }}</el-tag>
</template>
