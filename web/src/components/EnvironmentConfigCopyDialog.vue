<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api, ApiError } from '@/api/http'
import type { Row } from '@/api/types'
import type { ConfigCopyPreview } from '@/api/generated'
import { errorMessage, formatValue } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'

const props = defineProps<{
  modelValue: boolean
  environmentId: number
  view: 'global' | 'control' | 'sensitive' | 'request'
}>()
const emit = defineEmits<{
  'update:modelValue': [boolean]
  copied: []
}>()

const environments = ref<Row[]>([])
const loadingEnvs = ref(false)
const sourceEnvId = ref<number>()
const mode = ref<'missing_only' | 'overwrite'>('missing_only')
const preview = ref<ConfigCopyPreview>()
const selectedKeys = ref<string[]>([])
const busy = ref(false)
const error = ref('')

const viewLabels: Record<string, string> = {
  global: '全局配置',
  control: '控制配置（锁定）',
  sensitive: '敏感配置',
  request: '申请参数',
}
const actionLabels: Record<string, { label: string; type: 'success' | 'primary' | 'info' | 'warning' }> = {
  create: { label: '新增', type: 'success' },
  update: { label: '更新', type: 'primary' },
  skip: { label: '跳过', type: 'warning' },
  unchanged: { label: '无变化', type: 'info' },
}

const actionableItems = computed<Row[]>(() =>
  (preview.value?.items || []).filter((item: Row) => item.action === 'create' || item.action === 'update'),
)
const allChecked = computed(() => actionableItems.value.length > 0 && selectedKeys.value.length === actionableItems.value.length)

watch(
  () => [props.modelValue, props.environmentId, props.view],
  async ([open]) => {
    if (!open) return
    error.value = ''
    preview.value = undefined
    selectedKeys.value = []
    sourceEnvId.value = undefined
    mode.value = 'missing_only'
    loadingEnvs.value = true
    try {
      const res = await api.get<{ items: Row[] }>('/api/environments', { limit: 100 })
      environments.value = (res.items || []).filter((e) => e.id !== props.environmentId)
    } catch (e) {
      error.value = errorMessage(e, '加载环境列表失败')
    } finally {
      loadingEnvs.value = false
    }
  },
)

watch([sourceEnvId, mode], () => {
  preview.value = undefined
  selectedKeys.value = []
  error.value = ''
})

function toggleAll(checked: boolean) {
  selectedKeys.value = checked ? actionableItems.value.map((r) => String(r.key)) : []
}
function toggleKey(key: string, checked: boolean) {
  if (checked) {
    if (!selectedKeys.value.includes(key)) selectedKeys.value = [...selectedKeys.value, key]
  } else {
    selectedKeys.value = selectedKeys.value.filter((k) => k !== key)
  }
}

async function runPreview() {
  if (!sourceEnvId.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const res = await api.post<ConfigCopyPreview>(`/api/environments/${props.environmentId}/config-copy/preview`, {
      source_environment_id: sourceEnvId.value,
      view: props.view,
      mode: mode.value,
    })
    preview.value = res
    selectedKeys.value = (res.items || [])
      .filter((item: Row) => item.action === 'create' || item.action === 'update')
      .map((item: Row) => String(item.key))
  } catch (e) {
    error.value = errorMessage(e, '预览跨环境复制失败')
  } finally {
    busy.value = false
  }
}

async function submit() {
  if (!preview.value) {
    await runPreview()
    return
  }
  if (!sourceEnvId.value || !selectedKeys.value.length || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const res = await api.post<{ applied: number }>(`/api/environments/${props.environmentId}/config-copy`, {
      source_environment_id: sourceEnvId.value,
      view: props.view,
      mode: mode.value,
      keys: selectedKeys.value,
      preview_token: preview.value.preview_token,
    })
    ElMessage.success(`已从来源环境复制 ${res.applied} 项${viewLabels[props.view]}`)
    emit('update:modelValue', false)
    emit('copied')
  } catch (e) {
    error.value = errorMessage(e, '执行跨环境复制失败')
    if (e instanceof ApiError && ['CONFIG_COPY_PLAN_CHANGED', 'CONFIG_COPY_PREVIEW_REQUIRED'].includes(e.code)) {
      preview.value = undefined
      selectedKeys.value = []
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <EditorDialog
    :model-value="modelValue"
    presentation="modal"
    :title="`跨环境复制 · ${viewLabels[view] || view}`"
    :size="preview ? 'wide' : 'medium'"
    :busy="busy"
    :error="error"
    :confirm-text="preview ? `确认复制（${selectedKeys.length} 项）` : '预览差异'"
    :confirm-disabled="!sourceEnvId || (!!preview && !selectedKeys.length)"
    @update:model-value="emit('update:modelValue', $event)"
    @save="submit"
  >
    <div class="stack copy-dialog">
      <el-form label-position="top" :disabled="busy" class="copy-form">
        <el-form-item label="来源环境" required>
          <el-select v-model="sourceEnvId" filterable :loading="loadingEnvs" placeholder="选择要复制配置的来源环境" aria-label="来源环境">
            <el-option v-for="env in environments" :key="env.id" :value="env.id"
              :label="`${env.name} (${env.code}) · ${formatValue('tier', env.tier)}`" />
          </el-select>
        </el-form-item>
        <el-form-item label="合并策略">
          <el-radio-group v-model="mode" aria-label="复制合并策略">
            <el-radio-button value="missing_only">仅补缺（保留目标环境已有值）</el-radio-button>
            <el-radio-button value="overwrite">覆盖目标环境已有值</el-radio-button>
          </el-radio-group>
        </el-form-item>
      </el-form>

      <template v-if="preview">
        <div class="copy-summary">
          <el-tag type="success" effect="light">新增 {{ preview.counts?.create || 0 }}</el-tag>
          <el-tag type="primary" effect="light">更新 {{ preview.counts?.update || 0 }}</el-tag>
          <el-tag type="warning" effect="light">跳过 {{ preview.counts?.skip || 0 }}</el-tag>
          <el-tag type="info" effect="light">无变化 {{ preview.counts?.unchanged || 0 }}</el-tag>
          <el-checkbox v-if="actionableItems.length" :model-value="allChecked" class="select-all-box" @update:model-value="toggleAll($event === true)">
            全选可复制项（{{ selectedKeys.length }} / {{ actionableItems.length }}）
          </el-checkbox>
        </div>
        <el-alert v-if="!actionableItems.length" title="所选来源环境没有可复制到当前环境的差异项。" type="info" :closable="false" />
        <el-table v-else :data="preview.items || []" max-height="360">
          <el-table-column width="54">
            <template #default="{ row }">
              <el-checkbox
                v-if="row.action === 'create' || row.action === 'update'"
                :model-value="selectedKeys.includes(row.key)"
                :aria-label="'选择复制 ' + row.key"
                @update:model-value="toggleKey(row.key, $event === true)"
              />
            </template>
          </el-table-column>
          <el-table-column prop="key" label="配置键" min-width="180" show-overflow-tooltip />
          <el-table-column label="变更" width="84">
            <template #default="{ row }">
              <el-tag size="small" :type="actionLabels[row.action]?.type || 'info'">{{ actionLabels[row.action]?.label || row.action }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="当前值" min-width="130" show-overflow-tooltip>
            <template #default="{ row }">{{ row.before || '—' }}</template>
          </el-table-column>
          <el-table-column label="来源值" min-width="140" show-overflow-tooltip>
            <template #default="{ row }">{{ row.after || '—' }}</template>
          </el-table-column>
          <el-table-column prop="reason" label="说明" min-width="150" show-overflow-tooltip />
        </el-table>
      </template>
    </div>
  </EditorDialog>
</template>

<style scoped>
.copy-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.copy-summary { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.select-all-box { margin-inline-start: auto; }
@media (max-width: 767px) { .copy-form { grid-template-columns: 1fr; } }
</style>
