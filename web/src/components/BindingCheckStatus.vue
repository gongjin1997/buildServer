<script setup lang="ts">
import { computed } from 'vue'
import { formatValue } from '@/domain/format'

const props = defineProps<{
  name: string
  version: number | string
  status?: string
  message?: string
  checkedAt?: string
  canCheck?: boolean
  checking?: boolean
  disabled?: boolean
  unsaved?: boolean
  error?: string
}>()
const emit = defineEmits<{ check: [] }>()
const metadataCheck = computed(() => props.status === 'success' && (props.message === '资源版本已核对' || props.message === '非网络资源，已核对类型、作用域及固定版本（无需网络探测）'))
const label = computed(() => props.unsaved ? '待保存' : ({
  success: metadataCheck.value ? '资源版本已核对' : '检测通过', failed: '检测异常', untested: '未检测',
}[props.status || 'untested'] || '未检测'))
const style = computed(() => props.unsaved ? 'warning' : props.status === 'success' ? 'success' : props.status === 'failed' ? 'danger' : 'info')
</script>

<template>
  <div class="binding-check" role="group" :aria-label="name + ' v' + version + '检测状态'">
    <div class="binding-check-line">
      <el-tag size="small" :type="style" aria-live="polite">{{ label }}</el-tag>
      <time v-if="!unsaved && checkedAt" :datetime="checkedAt" class="muted">{{ formatValue('checked_at', checkedAt) }}</time>
      <el-button v-if="canCheck && !unsaved" type="primary" link :loading="checking" :disabled="disabled"
        :aria-label="'检测资源 ' + name + '（v' + version + '）'" @click="emit('check')">检测</el-button>
    </div>
    <p v-if="!unsaved && message && !metadataCheck" class="binding-check-message" :class="{ 'check-failed': status === 'failed' }">{{ message }}</p>
    <p v-if="!unsaved && error" class="binding-check-message check-failed" role="alert">{{ error }}</p>
  </div>
</template>

<style scoped>
.binding-check { flex: 0 0 100%; min-width: 0; }
.binding-check-line { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 10px; }
.binding-check-line > time { font-size: 12px; }
.binding-check-message { color: var(--hi-text-2); font-size: 12px; margin: 4px 0 0; overflow-wrap: anywhere; }
.check-failed { color: var(--el-color-danger-dark-2); }
@media (max-width: 767px) { .binding-check-line > .el-button { min-height: 36px; } }
</style>
