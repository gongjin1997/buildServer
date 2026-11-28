<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { request } from '@/api/http'
import type { Row } from '@/api/types'
import { requestErrorText } from '@/domain/format'

const props = defineProps<{ serviceId: number }>()
const data = ref<Row>()
const loading = ref(false)
const error = ref('')
let controller: AbortController | undefined

onBeforeUnmount(() => controller?.abort())

async function load() {
  if (!props.serviceId) return
  controller?.abort()
  controller = new AbortController()
  const signal = controller.signal
  loading.value = true
  error.value = ''
  try {
    const res = await request<Row>(`/api/services/${props.serviceId}/live-drift`, { signal, timeoutMs: 40000 })
    if (!signal.aborted) data.value = res
  } catch (e) {
    if (!signal.aborted) {
      error.value = requestErrorText(e, '线上漂移对比失败')
      data.value = undefined
    }
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

watch(() => props.serviceId, () => {
  data.value = undefined
  void load()
}, { immediate: true })

const diffs = computed<Row[]>(() => data.value?.diffs || [])
const statusType = computed(() => {
  if (!data.value) return 'info'
  return data.value.in_sync ? 'success' : 'warning'
})

function severityTag(severity?: string): { type: 'danger' | 'warning' | 'info'; text: string } {
  switch (severity) {
    case 'high':
    case 'critical':
      return { type: 'danger', text: '高风险' }
    case 'medium':
    case 'warning':
      return { type: 'warning', text: '存在漂移' }
    default:
      return { type: 'info', text: '提示' }
  }
}

defineExpose({ reload: load })
</script>

<template>
  <div v-loading="loading" class="stack live-drift">
    <div class="panel-heading">
      <div class="drift-badges">
        <h3>线上配置漂移检测（期望渲染 vs 集群实态）</h3>
        <el-tag v-if="data" :type="statusType" effect="light">
          {{ data.in_sync ? '配置一致（无漂移）' : `检测到 ${data.drifted_count ?? diffs.length} 项漂移` }}
        </el-tag>
      </div>
      <el-button :icon="Refresh" :loading="loading" @click="load">重新对比</el-button>
    </div>

    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false">
      <el-button link type="primary" @click="load">重试</el-button>
    </el-alert>

    <template v-if="data">
      <el-alert v-for="(warn, idx) in data.warnings || []" :key="idx" :title="warn" type="info" show-icon :closable="false" />
      <el-alert
        v-if="data.in_sync && !(data.warnings || []).length"
        title="线上工作负载与平台期望渲染结果一致（敏感键仅核对键集合，不回传明文）。"
        type="success"
        show-icon
        :closable="false"
      />
      <el-alert
        v-else-if="!data.in_sync"
        :title="`线上集群对象与当前平台渲染配置存在 ${data.drifted_count ?? diffs.length} 处差异，请确认是否手工修改过集群对象或存在待发布变更。`"
        type="warning"
        show-icon
        :closable="false"
      />

      <el-table v-if="diffs.length" :data="diffs" size="small">
        <el-table-column prop="object" label="Kubernetes 对象" min-width="180" />
        <el-table-column prop="field" label="字段 / 键" min-width="180">
          <template #default="{ row }"><code class="mono">{{ row.field }}</code></template>
        </el-table-column>
        <el-table-column label="级别" width="100">
          <template #default="{ row }">
            <el-tag size="small" :type="severityTag(row.severity).type" effect="plain">
              {{ severityTag(row.severity).text }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="期望值" min-width="180">
          <template #default="{ row }"><code class="mono">{{ row.desired ?? '—' }}</code></template>
        </el-table-column>
        <el-table-column label="线上实际值" min-width="180">
          <template #default="{ row }"><code class="mono">{{ row.live ?? '—' }}</code></template>
        </el-table-column>
      </el-table>
    </template>
  </div>
</template>

<style scoped>
.drift-badges { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.drift-badges h3 { margin: 0; font-size: 15px; }
</style>
