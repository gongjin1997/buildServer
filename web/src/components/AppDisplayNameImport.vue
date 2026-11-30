<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { invalidateWorkspace } from '@/stores/workspace'
import EditorDialog from './EditorDialog.vue'

const props = defineProps<{ modelValue: boolean; projectId?: number }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; applied: [number] }>()
interface DisplayNameImport {
  counts: Record<string, number>
  applied?: number
  items: { app_name?: string; project_name?: string; action: string; message?: string; name?: string; display_name?: string }[]
}
const text = ref(''), preview = ref<DisplayNameImport>(), busy = ref(false), error = ref('')
const actions: Record<string, { label: string; type: 'success' | 'info' | 'warning' | 'danger' | 'primary' }> = {
  update: { label: '将更新', type: 'primary' },
  unchanged: { label: '无变化', type: 'info' },
  unmatched: { label: '未匹配', type: 'warning' },
  forbidden: { label: '无权限', type: 'danger' },
  invalid: { label: '格式错误', type: 'danger' },
}
const updates = computed(() => Number(preview.value?.counts?.update || 0))
watch(() => props.modelValue, (open) => {
  if (open) { text.value = ''; preview.value = undefined; error.value = '' }
})
watch(text, () => { preview.value = undefined })
async function send(apply: boolean) {
  if (busy.value || !text.value.trim()) return
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<DisplayNameImport>('/api/apps/display-names', { text: text.value, apply, project_id: props.projectId || undefined })
    if (apply) {
      invalidateWorkspace()
      ElMessage.success(`已更新 ${result.applied} 个应用的中文名称`)
      emit('applied', Number(result.applied))
      emit('update:modelValue', false)
    } else {
      preview.value = result
    }
  } catch (e) {
    error.value = errorMessage(e, apply ? '更新失败' : '预览失败')
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <EditorDialog :model-value="modelValue" title="批量设置应用中文名称" size="wide" :busy="busy" :error="error"
    :confirm-text="preview ? `确认更新 ${updates} 个应用` : '预览'" :confirm-disabled="!text.trim() || (!!preview && !updates)"
    @save="send(!!preview)" @update:model-value="emit('update:modelValue', $event)">
    <div class="stack">
      <el-input v-model="text" type="textarea" :rows="8" aria-label="应用名称与中文名称对照"
        placeholder="每行一个：应用名 中文名称，例如&#10;sip-ioa 集团ioa系统集成服务&#10;sip (sip-itax) 财务模块集成服务" />
      <el-table v-if="preview" :data="preview.items" size="small" max-height="360">
        <el-table-column prop="line" label="行" width="56" />
        <el-table-column prop="key" label="名称" min-width="110" />
        <el-table-column label="匹配应用" min-width="150">
          <template #default="{ row }">{{ row.app_name ? row.app_name + (row.project_name ? ' · ' + row.project_name : '') : '—' }}</template>
        </el-table-column>
        <el-table-column prop="current" label="当前中文名称" min-width="140" />
        <el-table-column prop="display_name" label="新中文名称" min-width="160" />
        <el-table-column label="状态" width="96">
          <template #default="{ row }">
            <el-tooltip :disabled="!row.message" :content="row.message" placement="top">
              <el-tag size="small" effect="light" :type="actions[row.action]?.type || 'info'">{{ actions[row.action]?.label || row.action }}</el-tag>
            </el-tooltip>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </EditorDialog>
</template>
