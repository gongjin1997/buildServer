<script setup lang="ts">
import { computed } from 'vue'
import { ElMessage } from 'element-plus'
import { extractError } from '@/domain/format'

const props = defineProps<{
  error: unknown
  fallback?: string
  retryable?: boolean
}>()
defineEmits<{ retry: [] }>()

const info = computed(() => extractError(props.error, props.fallback))

async function copyRequestId() {
  if (!info.value.requestId) return
  try {
    await navigator.clipboard.writeText(info.value.requestId)
    ElMessage.success('已复制请求编号')
  } catch {
    ElMessage.info(info.value.requestId)
  }
}
</script>

<template>
  <el-alert v-if="error" :title="info.message" type="error" show-icon :closable="false">
    <div v-if="info.hint || info.requestId || retryable" class="api-error-extra">
      <p v-if="info.hint" class="api-error-hint">{{ info.hint }}</p>
      <div class="api-error-actions">
        <el-button v-if="info.requestId" link size="small" @click="copyRequestId">
          请求编号：{{ info.requestId }}（复制）
        </el-button>
        <el-button v-if="retryable" link type="primary" size="small" @click="$emit('retry')">重试</el-button>
      </div>
    </div>
  </el-alert>
</template>

<style scoped>
.api-error-extra { display: grid; gap: 4px; margin-top: 4px; }
.api-error-hint { margin: 0; font-size: 12px; color: var(--hi-text-2); line-height: 1.5; }
.api-error-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
</style>
