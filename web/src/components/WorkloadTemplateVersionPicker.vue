<script setup lang="ts">
import type { WorkloadTemplateVersion, WorkloadTemplateInfo } from '@/api/generated'
import { computed, shallowRef, watch } from 'vue'
import { api } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { listWorkloadTemplates } from '@/domain/workload-template-meta'
import { errorMessage } from '@/domain/format'

const props = defineProps<{ environmentId: number; modelValue?: number; templateId?: number; label?: string; disabled?: boolean; inherit?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [id: number]; 'change': [version?: LegacyFields] }>()
const templates = shallowRef<LegacyFields[]>([])
const selection = shallowRef<number>()
const versions = shallowRef<LegacyFields[]>([])
const loading = shallowRef(false)
const resolving = shallowRef(false)
const error = shallowRef('')
const published = computed(() => templates.value.filter((template) => !!template.version_id))
const selectedVersion = computed(() => versions.value.find((version) => version.id === props.modelValue))

watch(() => props.environmentId, async (environmentId, _, onCleanup) => {
  const request = new AbortController()
  onCleanup(() => request.abort())
  selection.value = undefined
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
watch([published, () => props.modelValue, () => props.templateId], async ([available, version, hint], _, onCleanup) => {
  resolving.value = false
  if (!version || !available.length || versions.value.some((row) => row.id === version)) return
  const owner = available.find((item) => item.id === hint || item.version_id === version)
  if (owner) {
    selection.value = owner.id
    return
  }
  const request = new AbortController()
  onCleanup(() => request.abort())
  resolving.value = true
  try {
    for (const template of available) {
      const record = await api.get<WorkloadTemplateInfo>('/api/workload-templates/' + template.id, {}, request.signal)
      if (request.signal.aborted || selection.value) return
      if (record.versions?.some((item: LegacyFields) => item.id === version)) {
        selection.value = template.id
        return
      }
    }
  } catch (reason) {
    if (!request.signal.aborted) error.value = errorMessage(reason, '加载模板列表失败')
  } finally {
    if (!request.signal.aborted) resolving.value = false
  }
})
watch(selection, async (id, _, onCleanup) => {
  versions.value = []
  if (!id) return
  const request = new AbortController()
  onCleanup(() => request.abort())
  error.value = ''
  try {
    const template = await api.get<WorkloadTemplateInfo>('/api/workload-templates/' + id, {}, request.signal)
    if (!request.signal.aborted) versions.value = (template.versions || []).slice().sort((a: LegacyFields, b: LegacyFields) => b.number - a.number)
  } catch (reason) {
    if (!request.signal.aborted) error.value = errorMessage(reason, '加载模板版本列表失败')
  }
})
async function choose(id: number) {
  if (!id) {
    selection.value = undefined
    emit('update:modelValue', 0)
    emit('change')
    return
  }
  const template = selection.value
  if (!template) return
  error.value = ''
  try {
    const version = await api.get<WorkloadTemplateVersion>('/api/workload-templates/' + template + '/versions/' + id)
    if (selection.value !== template) return
    emit('update:modelValue', id)
    emit('change', version)
  } catch (reason) {
    error.value = errorMessage(reason, '读取模板版本失败')
  }
}
</script>

<template>
  <div class="version-picker">
    <el-select v-model="selection" aria-label="工作负载模板" placeholder="选择模板" filterable
      :disabled="disabled" :loading="loading || resolving" no-data-text="暂无已发布的模板">
      <el-option v-for="template in published" :key="template.id" :value="template.id"
        :label="template.name + (template.environment_id ? ' · 环境' : ' · 平台')" />
    </el-select>
    <el-select :model-value="selectedVersion?.id" :aria-label="label || '工作负载模板版本'"
      placeholder="选择发布版本" :disabled="disabled || !versions.length" @update:model-value="choose">
      <el-option v-for="version in versions" :key="version.id" :value="version.id" :label="'v' + version.number" />
    </el-select>
    <el-button v-if="inherit && modelValue" :disabled="disabled" link type="primary" @click="choose(0)">恢复继承</el-button>
    <p v-if="error" class="version-error" role="alert">{{ error }}</p>
  </div>
</template>

<style scoped>
.version-picker { display: flex; width: 100%; flex-wrap: wrap; align-items: center; gap: 8px; }
.version-picker > .el-select { flex: 1 1 165px; min-width: 0; }
.version-error { width: 100%; color: var(--el-color-danger); margin: 0; }
</style>
