<script setup lang="ts">
import { computed, inject, onScopeDispose, shallowRef, useTemplateRef, watch } from 'vue'
import { Download, Upload } from '@element-plus/icons-vue'
import { ElMessage, type TableInstance } from 'element-plus'
import { api, ApiError } from '@/api/http'
import type { ConfigImportPreview } from '@/api/generated'
import { downloadFile, type DownloadFile } from '@/domain/download'
import { environmentIdentityKey } from '@/composables/environmentIdentity'
import { confirmAction } from '@/composables/workflow'
import EditorDialog from './EditorDialog.vue'
import ListPager from './ListPager.vue'

type View = 'request' | 'global' | 'unit' | 'sensitive' | 'resources' | 'bindings' | 'certificates'
type Action = 'create' | 'update' | 'unchanged' | 'skip' | 'error'
const props = defineProps<{
  environmentId: number
  view: View
  target: string
  unitId?: number
  category?: string
  query?: string
  state?: string
  flow?: string
  group?: string
  configKey?: string
  configValue?: string
  description?: string
  kind?: string
  resourceType?: string
  serviceId?: number
  projectId?: number
  appId?: number
  compact?: boolean
  writable: boolean
  /** 'deploy-arch' exports the bindings view as the DeployArch sheet (部署架构表); its import replaces what the sheet names. */
  exportFormat?: 'deploy-arch'
}>()
const emit = defineEmits<{ applied: [] }>()
const environment = inject(environmentIdentityKey, undefined)
const targetDescription = computed(() => {
  const identity = environment?.value
  return (identity ? [identity.name, identity.code].filter(Boolean).join(' · ') : '环境 #' + props.environmentId) + ' / ' + props.target
})

const base = computed(() => '/api/environments/' + props.environmentId + '/config-transfer')
const scope = computed(() => ({ view: props.view, unit_id: props.unitId }))
const filters = computed(() => ({
  ...scope.value, category: props.category, q: props.query, state: props.state,
  ...(props.flow && { flow: props.flow }), ...(props.group && { group: props.group }),
  ...(props.configKey && { key: props.configKey }), ...(props.description && { description: props.description }),
  ...((props.view === 'sensitive' || props.view === 'certificates') && props.kind && { kind: props.kind }),
  ...((props.view === 'global' || props.view === 'unit') && props.configValue && { value: props.configValue }),
  ...(props.view === 'resources' ? { type: props.resourceType, service_id: props.serviceId, project_id: props.projectId, app_id: props.appId } : {}),
  ...(props.view === 'bindings' ? { project_id: props.projectId, app_id: props.appId } : {}),
}))
const open = shallowRef(false)
const file = shallowRef<File>()
const fileInput = useTemplateRef<HTMLInputElement>('fileInput')
const previewTable = useTemplateRef<TableInstance>('previewTable')
const preview = shallowRef<ConfigImportPreview>()
const page = shallowRef(1)
const pageSize = shallowRef(20)
const actionFilter = shallowRef<Action | ''>('')
const error = shallowRef('')
const downloadError = shallowRef('')
const submitting = shallowRef(false)
const downloading = shallowRef<'export' | 'template'>()
let requestController: AbortController | undefined
let downloadController: AbortController | undefined

const xlsx = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
const actions: { key: Action; label: string; type: 'success' | 'primary' | 'info' | 'warning' | 'danger' }[] = [
  { key: 'create', label: '新增', type: 'success' },
  { key: 'update', label: '更新', type: 'primary' },
  { key: 'unchanged', label: '无变化', type: 'info' },
  { key: 'skip', label: '跳过', type: 'warning' },
  { key: 'error', label: '错误', type: 'danger' },
]
const actionLabels = Object.fromEntries(actions.map((action) => [action.key, action]))
const keyLabel = computed(() => {
  if (props.view === 'resources') return '资源名称'
  if (props.view === 'bindings') return '部署单元'
  if (props.view === 'certificates') return '证书挂载'
  return '配置键'
})
const mayApply = computed(() => !!preview.value?.can_apply && !!preview.value.token
  && !preview.value.counts.error && !preview.value.rows.some((row) => row.action === 'error'))
const mobile = window.matchMedia('(max-width: 767px)')
// `compact` (prop) asks for the menu presentation; a narrow viewport gets it too and swaps the preview table for cards.
const narrow = shallowRef(mobile.matches)
const asMenu = computed(() => props.compact || narrow.value)
const filteredRows = computed(() => {
  const rows = preview.value?.rows || []
  return actionFilter.value ? rows.filter((row) => row.action === actionFilter.value) : rows
})
const visibleRows = computed(() => filteredRows.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const handleViewport = (event: MediaQueryListEvent) => { narrow.value = event.matches }
mobile.addEventListener('change', handleViewport)
watch(preview, () => { page.value = 1; actionFilter.value = '' })
watch(actionFilter, () => { page.value = 1 })
watch([page, pageSize], () => previewTable.value?.setScrollTop(0), { flush: 'post' })

function resetImport() {
  requestController?.abort()
  requestController = undefined
  file.value = undefined
  preview.value = undefined
  error.value = ''
  submitting.value = false
  open.value = false
}

watch([base, filters, () => props.writable], () => {
  resetImport()
  downloadController?.abort()
  downloadController = undefined
  downloading.value = undefined
  downloadError.value = ''
})
onScopeDispose(() => {
  requestController?.abort()
  downloadController?.abort()
  mobile.removeEventListener('change', handleViewport)
})

function openImport() {
  if (!props.writable) return
  resetImport()
  open.value = true
}
async function closeImport() {
  return !file.value || await confirmAction('退出 Excel 导入？', '返回列表后需要重新选择工作簿。')
}
function chooseFile(event: Event) {
  const input = event.target as HTMLInputElement
  const next = input.files?.[0]
  input.value = ''
  preview.value = undefined
  file.value = undefined
  error.value = ''
  if (!next) return
  if (!/\.xlsx$/i.test(next.name) || next.size === 0 || next.size > 10 * 1024 * 1024) {
    error.value = '请选择非空的 .xlsx 文件，大小最多为 10 MiB。'
    return
  }
  file.value = next
}
async function download(kind: 'export' | 'template') {
  if (downloading.value) return
  const controller = new AbortController()
  downloadController = controller
  downloading.value = kind
  const templateFromEditor = kind === 'template' && open.value
  downloadError.value = ''
  if (templateFromEditor) error.value = ''
  try {
    const result = await api.get<DownloadFile>(
      base.value + '/' + kind, kind === 'template' ? scope.value : { ...filters.value, ...(props.exportFormat && { format: props.exportFormat }) }, controller.signal,
    )
    if (!controller.signal.aborted) downloadFile(result, xlsx)
  } catch (reason) {
    if (controller.signal.aborted) return
    const message = reason instanceof Error ? reason.message : 'Excel 下载失败'
    if (templateFromEditor && open.value) error.value = message
    else downloadError.value = message
  } finally {
    if (downloadController === controller) downloading.value = undefined
  }
}

async function submit() {
  if (!file.value || !props.writable || submitting.value) return
  const applying = !!preview.value
  if (applying && !mayApply.value) return
  const data = new FormData()
  data.append('file', file.value)
  if (applying) data.append('token', preview.value!.token)
  const controller = new AbortController()
  requestController = controller
  submitting.value = true
  error.value = ''
  try {
    if (applying) {
      const result = await api.postForm(`/api/environments/${props.environmentId}/config-transfer/apply`, data, filters.value, controller.signal)
      if (controller.signal.aborted) return
      resetImport()
      emit('applied')
      ElMessage.success('已导入 ' + result.applied + ' 项配置')
    } else {
      const result = await api.postForm(`/api/environments/${props.environmentId}/config-transfer/preview`, data, filters.value, controller.signal)
      if (!controller.signal.aborted) preview.value = result
    }
  } catch (reason) {
    if (controller.signal.aborted) return
    if (reason instanceof ApiError && reason.status === 409) {
      preview.value = undefined
      error.value = '导入预检已失效。请重新预览当前文件。'
    } else {
      error.value = reason instanceof Error ? reason.message : '导入失败'
    }
  } finally {
    if (requestController === controller) {
      requestController = undefined
      submitting.value = false
    }
  }
}
function displayValue(value: string | undefined, secret: boolean | undefined) {
  if (value === undefined) return '—'
  if (props.view === 'sensitive' || secret) return value ? '已屏蔽' : '未填写'
  return value === '' ? '空字符串' : value
}
</script>

<template>
  <el-dropdown v-if="asMenu" trigger="click">
    <el-button aria-label="更多配置操作">更多操作</el-button>
    <template #dropdown><el-dropdown-menu>
      <el-dropdown-item v-if="writable" @click="openImport">导入</el-dropdown-item>
      <el-dropdown-item :disabled="!!downloading" @click="download('export')">导出</el-dropdown-item>
      <slot name="menu" />
    </el-dropdown-menu></template>
  </el-dropdown>
  <template v-else>
  <el-button v-if="writable" :icon="Upload" @click="openImport">{{ exportFormat === 'deploy-arch' ? '覆盖导入' : '导入' }}</el-button>
  <el-button :icon="Download" :loading="downloading === 'export'" :disabled="!!downloading" @click="download('export')">导出</el-button>
  </template>
  <el-alert v-if="downloadError" class="transfer-download-error" type="error" :title="downloadError" show-icon
    @close="downloadError = ''" />
  <EditorDialog :model-value="open" presentation="modal" :title="'导入' + target" :description="targetDescription" :size="preview ? 'wide' : 'medium'" :busy="submitting" :error="error"
    :confirm-disabled="!file || !!preview && !mayApply" :confirm-text="preview ? '确认导入' : '预览导入'"
    :before-close="closeImport" @update:model-value="resetImport" @save="submit">
    <div class="stack transfer-content">
      <div class="transfer-file">
        <input ref="fileInput" type="file" :accept="'.xlsx,' + xlsx" aria-label="Excel 工作簿" hidden
          :disabled="submitting" @change="chooseFile" />
        <el-button :disabled="submitting" @click="fileInput?.click()">{{ file ? '更换工作簿' : '选择工作簿' }}</el-button>
        <el-button :loading="downloading === 'template'" :disabled="!!downloading || submitting"
          @click="download('template')">下载模板</el-button>
        <p v-if="file" class="muted transfer-file-name">{{ file.name }}</p>
      </div>
      <p v-if="!file" class="muted transfer-file-name">支持 .xlsx，最大 10 MiB。</p>
      <template v-if="preview">
        <div class="transfer-summary" role="group" aria-label="导入预检统计与筛选">
          <el-check-tag :checked="actionFilter === ''" @change="actionFilter = ''">
            全部 {{ preview.rows.length }}
          </el-check-tag>
          <el-check-tag v-for="action in actions" :key="action.key" :checked="actionFilter === action.key"
            @change="actionFilter = actionFilter === action.key ? '' : action.key">
            {{ action.label }} {{ preview.counts[action.key] || 0 }}
          </el-check-tag>
        </div>
        <el-alert v-if="preview.counts.error" title="请修正表格中的错误后重新上传。" type="warning" :closable="false" show-icon />
        <el-alert v-else-if="!mayApply" title="当前文件没有可提交的变更。" type="info" :closable="false" />
        <ul v-if="narrow && visibleRows.length" class="transfer-preview-list" aria-label="导入预览结果">
          <li v-for="row in visibleRows" :key="row.row">
            <div class="transfer-preview-row-title">
              <strong>{{ row.key }}</strong>
              <el-tag :type="actionLabels[row.action]?.type" size="small" disable-transitions>{{ actionLabels[row.action]?.label }}</el-tag>
              <small class="muted">第 {{ row.row }} 行</small>
            </div>
            <dl>
              <div><dt>当前值</dt><dd>{{ displayValue(row.before, row.secret) }}</dd></div>
              <div><dt>导入值</dt><dd>{{ displayValue(row.after, row.secret) }}</dd></div>
            </dl>
            <p v-if="row.message">{{ row.message }}</p>
          </li>
        </ul>
        <p v-else-if="!visibleRows.length" class="muted">工作簿没有可预览的行</p>
        <el-table v-else ref="previewTable" :data="visibleRows" max-height="clamp(180px, 42dvh, 420px)"
          :scrollbar-tabindex="0" aria-label="导入预览结果">
          <el-table-column prop="row" label="行号" width="64" />
          <el-table-column prop="key" :label="keyLabel" min-width="160" show-overflow-tooltip />
          <el-table-column label="变更类型" width="90">
            <template #default="{ row }">
              <el-tag :type="actionLabels[row.action as Action]?.type" size="small" disable-transitions>{{ actionLabels[row.action as Action]?.label }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="当前值" min-width="120" show-overflow-tooltip>
            <template #default="{ row }">{{ displayValue(row.before, row.secret) }}</template>
          </el-table-column>
          <el-table-column label="导入值" min-width="120" show-overflow-tooltip>
            <template #default="{ row }">{{ displayValue(row.after, row.secret) }}</template>
          </el-table-column>
          <el-table-column prop="message" label="说明" min-width="180" show-overflow-tooltip />
        </el-table>
        <ListPager v-model:page="page" v-model:size="pageSize" :total="filteredRows.length" />
      </template>
    </div>
  </EditorDialog>
</template>

<style scoped>
.transfer-download-error { flex: 1 1 100%; }
.transfer-content { gap: 12px; }
.transfer-content > .list-pager { margin-top: 0; }
.transfer-content :deep(.el-scrollbar__wrap:focus-visible) { outline: 2px solid var(--el-color-primary); outline-offset: -2px; }
.transfer-file { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.transfer-file .el-button + .el-button { margin-inline-start: 0; }
.transfer-file-name { margin: 0; overflow-wrap: anywhere; }
.transfer-file > .transfer-file-name { flex: 1 1 180px; min-width: 0; }
.transfer-summary { display: flex; flex-wrap: wrap; gap: 6px; }
.transfer-preview-list { display: grid; gap: 8px; margin: 0; padding: 0; list-style: none; }
.transfer-preview-list li { border: 1px solid var(--hi-border-light); padding: 10px; border-radius: 6px; }
.transfer-preview-row-title { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 8px; }
.transfer-preview-row-title small { margin-inline-start: auto; }
.transfer-preview-list dl { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; margin: 8px 0 0; }
.transfer-preview-list dt { color: var(--hi-text-3); font-size: 12px; }
.transfer-preview-list dd, .transfer-preview-list p { margin: 2px 0 0; overflow-wrap: anywhere; }
.transfer-preview-row-title strong { overflow-wrap: anywhere; }
</style>
