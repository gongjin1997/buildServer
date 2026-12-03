<script setup lang="ts">
import type { WorkloadTemplateInfo, WorkloadTemplateVersion } from '@/api/generated'
import { computed, shallowRef, watch } from 'vue'
import { api } from '@/api/http'
import { listWorkloadTemplates } from '@/domain/workload-template-meta'
import { errorMessage } from '@/domain/format'

// Chooses a workload template. A reference always renders the template's latest published version, so the value
// is the template's current version id and there is no version to choose; earlier versions are history kept in
// the template library.
const props = defineProps<{ environmentId: number; modelValue?: number; label?: string; disabled?: boolean; inherit?: boolean; placeholder?: string }>()
const emit = defineEmits<{ 'update:modelValue': [id: number]; 'change': [version?: WorkloadTemplateVersion] }>()
const templates = shallowRef<WorkloadTemplateInfo[]>([])
const loading = shallowRef(false)
const error = shallowRef('')
const published = computed(() => templates.value.filter((template) => !!template.version_id))
const selected = computed(() => published.value.find((template) => template.version_id === props.modelValue))

watch(() => props.environmentId, async (environmentId, _, onCleanup) => {
  const request = new AbortController()
  onCleanup(() => request.abort())
  templates.value = []
  error.value = ''
  loading.value = true
  try {
    const result = await listWorkloadTemplates(environmentId, request.signal)
    if (!request.signal.aborted) templates.value = result
  } catch (reason) {
    if (!request.signal.aborted) error.value = errorMessage(reason, '加载模板列表失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}, { immediate: true })
function origin(template: WorkloadTemplateInfo) {
  return template.environment_id ? '环境' : template.builtin ? '内置' : '平台'
}
async function choose(templateId?: number) {
  error.value = ''
  const template = published.value.find((row) => row.id === templateId)
  if (!template?.version_id) {
    emit('update:modelValue', 0)
    emit('change')
    return
  }
  try {
    const version = await api.get<WorkloadTemplateVersion>('/api/workload-templates/' + template.id + '/versions/' + template.version_id)
    emit('update:modelValue', template.version_id)
    emit('change', version)
  } catch (reason) {
    error.value = errorMessage(reason, '读取模板失败')
  }
}
</script>

<template>
  <div class="template-picker">
    <el-select :model-value="selected?.id" :aria-label="label || '工作负载模板'" :placeholder="placeholder || '选择模板'" filterable
      :disabled="disabled" :loading="loading" no-data-text="暂无已发布的模板" @update:model-value="choose">
      <el-option v-for="template in published" :key="template.id" :value="template.id" :label="template.name + ' · ' + origin(template)" />
    </el-select>
    <el-button v-if="inherit && modelValue" :disabled="disabled" link type="primary" @click="choose()">恢复继承</el-button>
    <p v-if="error" class="picker-error" role="alert">{{ error }}</p>
  </div>
</template>

<style scoped>
.template-picker { display: flex; width: 100%; flex-wrap: wrap; align-items: center; gap: 8px; }
.template-picker > .el-select { flex: 1 1 220px; min-width: 0; }
.picker-error { width: 100%; color: var(--el-color-danger); margin: 0; }
</style>
