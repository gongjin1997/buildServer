<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { api } from '@/api/http'
import type { Row } from '@/api/types'

defineProps<{ disabled?: boolean }>()
const model = defineModel<Row>({ required: true })
interface Connection {
  id: number
  version: number
  name: string
  server: string
  endpoint?: string
}
const connections = shallowRef<Connection[]>([])
const error = shallowRef('')
const loading = shallowRef(false)
const host = (value: string) => value.trim().replace(/^https?:\/\//, '').split('/')[0]
const domain = computed(() => host(String(model.value.erp_base_image || '')))
const options = computed(() => connections.value.filter(row => host(row.server || '') === domain.value))
const key = (row: Connection) => `${row.id}/${row.version}`
const selected = computed(() => model.value.erp_base_registry_id
  ? `${model.value.erp_base_registry_id}/${model.value.erp_base_registry_version}`
  : undefined)
const latestForSelected = computed(() => {
  const id = Number(model.value.erp_base_registry_id || 0)
  const pinned = Number(model.value.erp_base_registry_version || 0)
  if (!id || !pinned) return undefined
  const match = options.value.find(row => row.id === id)
  return match && match.version > pinned ? match : undefined
})
function upgradeConnection() {
  if (!latestForSelected.value) return
  setConnection(key(latestForSelected.value))
}

watch([() => model.value.id, () => model.value.tier], async ([id, tier], _, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  loading.value = true
  error.value = ''
  connections.value = []
  try {
    const result = await api.get<{ items: Connection[] }>('/api/environments/erp-base-connections', {
      environment_id: id, tier,
    }, controller.signal)
    if (!controller.signal.aborted) connections.value = result.items
  } catch (e) {
    if (!controller.signal.aborted) error.value = e instanceof Error ? e.message : '拉取连接加载失败'
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })

function setImage(value: string) {
  model.value = {
    ...model.value,
    erp_base_image: value,
    ...(host(value) !== domain.value && { erp_base_registry_id: null, erp_base_registry_version: null }),
  }
}
function setConnection(value?: string) {
  const connection = options.value.find(row => key(row) === value)
  model.value = {
    ...model.value,
    erp_base_registry_id: connection?.id ?? null,
    erp_base_registry_version: connection?.version ?? null,
  }
}
</script>

<template>
  <el-form class="form-grid" label-position="top" :disabled="disabled" @submit.prevent>
    <el-form-item label="ERP 基础镜像" required class="wide">
      <el-input
        :model-value="model.erp_base_image"
        aria-label="ERP 基础镜像"
        class="mono"
        placeholder="仓库域名/组织/镜像:版本"
        @update:model-value="setImage"
      />
      <p class="field-help">用于此环境中的首次和全量 ERP 构建。</p>
    </el-form-item>
    <el-form-item label="基础镜像拉取连接" :error="error" class="wide">
      <el-select
        :model-value="selected"
        aria-label="基础镜像拉取连接"
        placeholder="按基础镜像域名自动匹配"
        filterable
        clearable
        :loading="loading"
        no-data-text="没有适用此域名的拉取连接"
        @update:model-value="setConnection"
      >
        <el-option v-for="row in options" :key="key(row)" :value="key(row)" :label="`${row.name} · v${row.version}${row.endpoint ? ' · ' + row.endpoint : ''}`" />
      </el-select>
      <p class="field-help">可选用同域的已配置连接，并锁定凭据版本。</p>
      <el-alert v-if="latestForSelected" type="warning" show-icon :closable="false" class="mt-8"
        :title="`当前锁定 v${model.erp_base_registry_version}，该仓库已更新至 v${latestForSelected.version}${latestForSelected.endpoint ? '（' + latestForSelected.endpoint + '）' : ''}`">
        <el-button link type="primary" @click="upgradeConnection">切换到最新版 v{{ latestForSelected.version }}</el-button>
      </el-alert>
    </el-form-item>
  </el-form>
</template>
