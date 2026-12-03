<script setup lang="ts">
import SearchForm from '@/components/SearchForm.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter } from 'vue-router'
import { Download, Search, Upload, UploadFilled } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import type { UploadFile } from 'element-plus'
import type { LegacyFields } from '@/api/legacy'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { recycleObject } from "@/composables/useRecycle"
import { useListLocation } from '@/composables/useListLocation'
import { useRowEditor } from '@/composables/list/useRowEditor'
import { downloadFile, type DownloadFile } from '@/domain/download'
import { errorMessage, formatBytes, formatValue } from '@/domain/format'
import type { TableColumn, TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import EnvironmentUnitPicker from '@/components/EnvironmentUnitPicker.vue'
import Fields from '@/components/Fields.vue'
import FormSection from '@/components/FormSection.vue'
import PageHeader from '@/components/PageHeader.vue'

interface CertificateRow {
  id?: number
  common_key?: string
  is_common?: boolean
  pending_upload?: boolean
  default_mount_path?: string
  name: string
  kind: string
  description?: string
  filename?: string
  config_group?: string
  metadata_version: number
  version?: number
  size?: number
  not_after?: string
  versions?: { number: number; filename: string; size: number; sha256?: string; note?: string; not_after?: string; created_at?: string }[]
  mounts?: { project_name?: string; app_name?: string; unit_name?: string; mount_path: string }[]
}
/** What a certificate row edits in the environment list: its description and group. */
interface CertificateDraft { description: string; group: string }
const props = withDefaults(defineProps<{
  environmentId?: number
  endpoint?: string
  embedded?: boolean
  canManage?: boolean
  units?: { value: number; label: string; appId?: number; projectId?: number }[]
  unitsLoading?: boolean
  invalidUnit?: boolean
}>(), { endpoint: '/api/certificates', canManage: undefined })
const route = useRoute()
const router = useRouter()
const list = useListLocation('certificates_')
const selectedUnit = computed(() => props.embedded ? Number(route.query.unit_id) || undefined : undefined)
const filterQuery = computed(() => list.value('q'))
const filterKind = computed(() => list.value('kind'))
const nameDraft = ref('')
const kindDraft = ref('')
const unitDraft = ref<number>()
/** Puts the filters back to what the URL applies; a keyword that only differs by spaces is still being typed. */
function syncFilters() {
  if (nameDraft.value.trim() !== filterQuery.value) nameDraft.value = filterQuery.value
  kindDraft.value = filterKind.value
  unitDraft.value = selectedUnit.value
}
watch([filterQuery, filterKind, selectedUnit], syncFilters, { immediate: true })
const kinds = [
  { value: 'x509', label: 'X.509 证书' },
  { value: 'key', label: '私钥' },
  { value: 'pkcs12', label: 'PKCS#12' },
  { value: 'jks', label: 'JKS' },
  { value: 'file', label: '其他文件' },
]
const columns = computed<TableColumn<CertificateRow, CertificateDraft>[]>(() => props.embedded ? [
  { field: 'name', title: '配置键', minWidth: 159 },
  { field: 'file', title: '值', minWidth: 144 },
  { field: 'state', title: '状态', minWidth: 108 },
  { field: 'description', title: '描述', minWidth: 144, editor: { type: 'text', label: '证书描述' } },
  { field: 'config_group', title: '分组', minWidth: 96, editor: {
    type: 'text', prop: 'group', label: '证书分组', placeholder: row => row.is_common ? '公共证书' : '按类型分组',
  } },
] : [
  { field: 'name', title: '证书名称', minWidth: 168 },
  { field: 'kind', title: '证书类型', minWidth: 108 },
  { field: 'not_after', title: '到期时间', minWidth: 185, overflowTooltip: false },
  { field: 'description', title: '描述', minWidth: 156 },
  { field: 'size', title: '大小', minWidth: 96 },
])
const params = computed(() => ({
  q: filterQuery.value || undefined,
  kind: filterKind.value || undefined,
  unit_id: selectedUnit.value,
}))
function expiryBadge(notAfter?: string): { text: string; type: 'danger' | 'warning' } | undefined {
  if (!notAfter) return undefined
  const ms = Date.parse(notAfter)
  if (!Number.isFinite(ms)) return undefined
  const diff = ms - Date.now()
  if (diff <= 0) return { text: '已过期', type: 'danger' }
  if (diff <= 30 * 86400 * 1000) return { text: '即将到期', type: 'warning' }
  return undefined
}
/** Applies the filters as they change. Clearing them keeps the unit. */
async function queryCertificates(reset = false) {
  if (reset) {
    nameDraft.value = ''
    kindDraft.value = ''
    unitDraft.value = selectedUnit.value
  }
  const name = nameDraft.value.trim()
  const kind = kindDraft.value
  const unit = props.embedded ? unitDraft.value : undefined
  if (name === filterQuery.value && kind === filterKind.value && unit === selectedUnit.value) return
  if (!props.embedded) {
    void list.filter({ q: name || undefined, kind: kind || undefined })
    return
  }
  const selected = props.units?.find(item => item.value === unit)
  const failure = await router.replace({ query: {
    ...route.query, project_id: selected?.projectId || route.query.project_id, app_id: selected?.appId || route.query.app_id,
    certificates_q: name || undefined, certificates_kind: kind || undefined, certificates_page: undefined, unit_id: unit ? String(unit) : undefined,
  } })
  // The user kept an unsaved row: the filters show what still applies.
  if (failure && !isNavigationFailure(failure, NavigationFailureType.duplicated)) syncFilters()
}
const session = useSession()
const managed = computed(() => props.canManage ?? session.can('certificate.manage'))
const canDownload = computed(() => session.environment(props.environmentId, 'secret.view') && session.global('certificate.view'))
const table = ref<TableHandle>()
const draft = ref<LegacyFields>({})
const editing = ref<LegacyFields>()
const error = shallowRef('')
const busy = shallowRef(false)
const reading = shallowRef(false)
const visible = shallowRef(false)
const { clean, allowed } = useDraft(draft)
const reload = () => table.value?.reload()
defineExpose({ reload })

const picking = shallowRef(false)
const checked = ref(new Map<number, CertificateRow>())
// In the environment a row's description and group are edited in the list; picking rows for a group waits.
const editor = useRowEditor<CertificateRow, CertificateDraft>({
  editable: row => !!props.embedded && managed.value && !!row.id && !row.pending_upload && !picking.value,
  draft: row => ({ description: row.description || '', group: row.config_group || '' }),
  guardQuery: key => key.startsWith('certificates_'),
  save: ({ row, draft }) => api.put(props.endpoint + '/batch', {
    items: [{ id: row.id, metadata_version: row.metadata_version }], group: draft.group.trim(), description: draft.description.trim(),
  }),
  saved: () => ElMessage.success('证书信息已保存'),
})
const editingRow = editor.row
async function togglePicking() {
  if (!picking.value && !await editor.leave()) return
  picking.value = !picking.value
  checked.value.clear()
}
const pageRows = shallowRef<CertificateRow[]>([])
const selectableRows = computed(() => pageRows.value.filter(row => !!row.id))
const allOnPage = computed(() => !!selectableRows.value.length && selectableRows.value.every(row => checked.value.has(row.id!)))
function selectRow(row: CertificateRow, on: boolean) {
  if (!row.id) return
  if (on) checked.value.set(row.id, row)
  else checked.value.delete(row.id)
}
const metadataOpen = shallowRef(false)
const metadataRows = shallowRef<CertificateRow[]>([])
const metadata = ref({ group: '', description: '' })
const metadataError = shallowRef('')
const metadataBusy = shallowRef(false)
const metadataDraft = useDraft(metadata, { canNavigate: () => !metadataBusy.value })
watch([() => props.endpoint, selectedUnit, filterQuery, filterKind], () => { checked.value.clear(); picking.value = false; metadataOpen.value = false; metadataDraft.clean() })
function editMetadata(rows: CertificateRow[]) {
  if (!rows.length || !managed.value) return
  metadataRows.value = rows
  metadata.value = { group: rows.length === 1 ? rows[0].config_group || '' : '', description: rows.length === 1 ? rows[0].description || '' : '' }
  metadataError.value = ''
  metadataDraft.clean()
  metadataOpen.value = true
}
async function saveMetadata() {
  if (metadataBusy.value || !metadataRows.value.length) return
  metadataBusy.value = true
  metadataError.value = ''
  try {
    await api.put(props.endpoint + '/batch', { items: metadataRows.value.map(({ id, metadata_version }) => ({ id, metadata_version })),
      group: metadata.value.group.trim(), ...(metadataRows.value.length === 1 && { description: metadata.value.description.trim() }) })
    metadataDraft.clean()
    metadataOpen.value = false
    picking.value = false
    checked.value.clear()
    await reload()
    ElMessage.success('证书信息已保存')
  } catch (reason) { metadataError.value = errorMessage(reason, '证书信息保存失败') }
  finally { metadataBusy.value = false }
}
const detail = ref<CertificateRow>()
const versionsOpen = shallowRef(false)
const versionError = shallowRef('')
const versionLoading = shallowRef(false)
const mounts = shallowRef<CertificateRow>()
const mountsOpen = shallowRef(false)
const downloading = shallowRef<number>()
const deleting = shallowRef<number>()
async function download(row: CertificateRow) {
  if (!row.id || !canDownload.value || downloading.value) return
  const endpoint = props.endpoint
  downloading.value = row.id
  try {
    const file = await api.post<DownloadFile>(endpoint + '/' + row.id + '/content')
    if (props.endpoint === endpoint && canDownload.value) downloadFile(file)
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : '证书下载失败')
  } finally {
    downloading.value = undefined
  }
}
async function remove(row: CertificateRow) {
  if (!row.id || !managed.value || deleting.value || !await editor.leave()) return
  const endpoint = props.endpoint
  deleting.value = row.id
  try {
    if (await recycleObject('certificate', row.id) && endpoint === props.endpoint) await reload()
  } finally {
    deleting.value = undefined
  }
}
/** 重新上传 from a row's editing state: the row is left first. */
async function reupload(row: CertificateRow) {
  if (await editor.leave()) open(row)
}
let fileTicket = 0
const uploadFiles = ref<UploadFile[]>([])
function open(row?: CertificateRow) {
  fileTicket++
  reading.value = false
  editing.value = row
  uploadFiles.value = []
  draft.value = { name: row?.name || '', description: row?.description || '', base_version: row?.version, ...(row?.common_key ? {common_key:row.common_key} : {}) }
  error.value = ''
  clean()
  visible.value = true
}
function replaceCertificateFile(files: File[]) {
  const first = files[0]
  if (!first) return
  const entry = { name: first.name, size: first.size, uid: Date.now(), status: 'ready', raw: first } as UploadFile
  uploadFiles.value = [entry]
  void readFile(entry)
}
function removeFile() {
  fileTicket++
  reading.value = false
  delete draft.value.filename
  delete draft.value.content_base64
}
async function readFile(item: UploadFile) {
  removeFile()
  const file = item.raw
  if (!file) return
  if (!file.size || file.size > 512 * 1024) {
    error.value = '证书文件大小应为 1 字节至 512 KiB'
    return
  }
  const ticket = fileTicket
  reading.value = true
  error.value = ''
  try {
    const bytes = new Uint8Array(await file.arrayBuffer())
    if (ticket !== fileTicket || !visible.value) return
    const chunks: string[] = []
    for (let i = 0; i < bytes.length; i += 8192) {
      chunks.push(String.fromCharCode(...bytes.subarray(i, i + 8192)))
    }
    draft.value.filename = file.name
    draft.value.content_base64 = btoa(chunks.join(''))
  } catch {
    if (ticket === fileTicket) error.value = '无法读取证书文件'
  } finally {
    if (ticket === fileTicket) reading.value = false
  }
}
async function save() {
  if (busy.value || reading.value || !managed.value) return
  if (!editing.value && !String(draft.value.name || '').trim()) {
    error.value = '请填写证书名称'
    return
  }
  if (!draft.value.content_base64) {
    error.value = '请选择证书文件'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const path = editing.value?.id ? props.endpoint + '/' + editing.value.id + '/rotate' : props.endpoint
    await api.post(path, draft.value)
    clean()
    visible.value = false
    await reload()
    ElMessage.success(editing.value?.id ? '证书已更新，引用它的部署单元经配置生效后使用新文件' : '证书已保存')
  } catch (e) {
    error.value = errorMessage(e, '上传失败')
  } finally {
    busy.value = false
  }
}
async function openVersions(row: CertificateRow) {
  if (!row.id) return
  detail.value = row
  versionsOpen.value = true
  versionError.value = ''
  versionLoading.value = true
  try {
    const result = await api.get<CertificateRow>(props.endpoint + '/' + row.id)
    if (detail.value?.id === row.id) detail.value = result
  } catch (e) {
    if (detail.value?.id === row.id) versionError.value = e instanceof Error ? e.message : '上传记录加载失败'
  } finally {
    if (detail.value?.id === row.id) versionLoading.value = false
  }
}
</script>

<template>
  <div class="stack" :class="{ 'collection-page': !embedded }">
    <PageHeader v-if="!embedded" title="证书管理" :refresh="reload" />
    <!-- @vue-generic {CertificateRow, CertificateDraft} -->
    <DataTable
      ref="table" :row-key="row => row.id || 'common-' + row.common_key"
      aria-label="证书列表"
      empty-title="暂无证书"
      :endpoint="endpoint"
      :params="params"
      :columns="columns"
      :hide-index="embedded"
      @loaded="pageRows = $event.items"
      :mobile-fields="embedded ? undefined : ['name', 'kind', 'not_after', 'description']"
      :action-width="embedded ? editingRow ? 200 : 136 : managed && canDownload ? 216 : 140"
      :actions="embedded || managed || canDownload"
      :current-page="list.page.value"
      :page-size="list.size.value"
      :inactive="embedded && !!selectedUnit && (unitsLoading || invalidUnit)"
      :editor="embedded ? editor : undefined"
      @paginate="list.paginate"
    >
      <template #filters>
        <SearchForm label="证书查询条件" :values="[nameDraft.trim(), kindDraft, unitDraft]"
          :active="[nameDraft.trim(), kindDraft].filter(Boolean).length" @submit="queryCertificates()" @reset="queryCertificates(true)">
          <div class="search-keyword">
            <label for="certificate-name">关键词</label>
            <el-input id="certificate-name" v-model="nameDraft" :prefix-icon="Search" placeholder="搜索名称、文件或分组" clearable />
          </div>
          <EnvironmentUnitPicker v-if="embedded" id="certificate-unit" :value="unitDraft" :units="units || []"
            :loading="unitsLoading" placeholder="查看整个环境" @change="unitDraft = $event" />
          <div>
            <label for="certificate-kind">证书类型</label>
            <el-select id="certificate-kind" v-model="kindDraft" placeholder="全部类型" clearable>
              <el-option v-for="kind in kinds" :key="kind.value" :value="kind.value" :label="kind.label" />
            </el-select>
          </div>
        </SearchForm>
        <div v-if="$slots['filter-status'] && !invalidUnit" class="certificate-filter-status"><slot name="filter-status" /></div>
      </template>
      <!-- 上传证书 first, then the page's import and export, then the batch switch, as in the configuration lists. -->
      <template #operations>
        <el-button v-if="managed" type="primary" @click="open()">上传证书</el-button>
        <slot name="operations" />
        <el-button v-if="embedded && managed" :disabled="!!editingRow" @click="togglePicking">{{ picking ? '退出批量' : '批量修改' }}</el-button>
      </template>
      <template v-if="invalidUnit" #empty><slot name="filter-status" /></template>
      <template #feedback v-if="picking">
        <div class="certificate-batch env-tool-group"><el-checkbox :model-value="allOnPage" :indeterminate="!allOnPage && selectableRows.some(row => checked.has(row.id!))"
          @update:model-value="selectableRows.forEach(row => selectRow(row, !!$event))">选择本页</el-checkbox>
          <span>已选 {{ checked.size }} 项</span><el-button size="small" :disabled="!checked.size" @click="editMetadata([...checked.values()])">设置分组</el-button></div>
      </template>
      <template #cell-file="{ row }"><span>{{ row.filename || '—' }}</span><small v-if="row.size" class="cert-meta">{{ formatBytes(row.size) }}</small></template>
      <template #cell-state="{ row }">
        <el-tag size="small" :type="expiryBadge(row.not_after)?.type || (row.mounts?.length ? 'success' : 'info')" :title="row.not_after && formatValue('not_after', row.not_after)">
          {{ row.pending_upload ? '待上传' : expiryBadge(row.not_after)?.text || (row.mounts?.length ? '已引用' : '已上传') }}
        </el-tag>
        <el-button v-if="row.mounts?.length" link type="primary" @click="mounts = row; mountsOpen = true">{{ row.mounts.length }} 处引用</el-button>
      </template>
      <template #cell-config_group="{ row }">{{ row.config_group || (row.is_common ? '公共证书' : '') || kinds.find(k => k.value === row.kind)?.label || '—' }}</template>
      <template #cell-name="{ row }">
        <el-checkbox v-if="picking && row.id" class="cert-check" :model-value="checked.has(row.id)" :aria-label="'选择 ' + row.name" @update:model-value="selectRow(row, !!$event)" />
        <span v-if="row.pending_upload" class="certificate-name" :title="row.common_key">{{ row.common_key }}</span>
        <el-button v-else link type="primary" class="certificate-name" :title="row.name + ' · 上传记录'" @click="openVersions(row)">{{ row.common_key || row.name }}</el-button>
        <small v-if="embedded && row.is_common && row.config_group && row.config_group !== '公共证书'" class="cert-meta">环境公共</small>
      </template>
      <template #cell-kind="{ row }">{{ kinds.find((kind) => kind.value === row.kind)?.label || '—' }}</template>
      <template #cell-not_after="{ row }">
        <span>{{ formatValue('not_after', row.not_after) }}</span>
        <el-tag v-if="expiryBadge(row.not_after)" :type="expiryBadge(row.not_after)!.type" size="small" class="expiry-tag">{{ expiryBadge(row.not_after)!.text }}</el-tag>
      </template>
      <template #cell-size="{ row }">{{ formatBytes(row.size) }}</template>
      <template #editing-actions="{ row, busy: saving }">
        <span class="certificate-row-extra">
          <el-button link type="primary" :disabled="saving" @click="reupload(row)">重新上传</el-button>
          <el-button v-if="canDownload" link type="primary" :loading="downloading === row.id"
            :disabled="saving || !!downloading && downloading !== row.id" @click="download(row)">下载原文件</el-button>
        </span>
      </template>
      <template #cell-mounts="{ row }">
        <el-button v-if="row.mounts?.length" link type="primary" @click="mounts = row; mountsOpen = true">{{ row.mounts.length }} 处挂载</el-button>
        <span v-else class="muted">—</span>
      </template>
      <template #actions="{ row }">
        <template v-if="row.pending_upload">
          <el-button v-if="managed" link type="primary" :aria-label="'上传 ' + row.common_key" @click="open(row)">上传文件</el-button>
        </template>
        <!-- In the environment: 编辑 and 删除 directly; 重新上传 and 下载原文件 wait in the row's editing state. -->
        <template v-else-if="embedded">
          <template v-if="managed">
            <el-button link type="primary" :disabled="picking" @click="editor.open(row)">编辑</el-button>
            <el-button link class="quiet-danger" :aria-label="'删除 ' + row.name" :disabled="!!deleting" @click="remove(row)">删除</el-button>
          </template>
          <el-button v-else-if="canDownload" link type="primary" :loading="downloading === row.id"
            :disabled="!!downloading && downloading !== row.id" @click="download(row)">下载原文件</el-button>
          <el-button v-else link type="primary" @click="openVersions(row)">上传记录</el-button>
        </template>
        <template v-else>
        <el-button v-if="managed" :icon="embedded ? Upload : undefined" link type="primary" title="重新上传"
          :aria-label="'重新上传 ' + row.name" :disabled="deleting === row.id" @click="open(row)"><span v-if="!embedded">重新上传</span></el-button>
        <el-button v-if="canDownload" :icon="embedded ? Download : undefined" link type="primary" title="下载原文件" :aria-label="'下载原文件 ' + row.name"
          :loading="downloading === row.id" :disabled="!!downloading && downloading !== row.id" @click="download(row)"><span v-if="!embedded">下载原文件</span></el-button>
        <el-dropdown v-if="managed" trigger="click">
          <el-button link :disabled="!!deleting" :aria-label="'更多 ' + row.name + ' 操作'">更多</el-button>
          <template #dropdown><el-dropdown-menu><el-dropdown-item class="danger-item" @click="remove(row)">删除证书</el-dropdown-item></el-dropdown-menu></template>
        </el-dropdown>
        </template>
      </template>
    </DataTable>
    <EditorDialog v-model="metadataOpen" :title="metadataRows.length === 1 ? '编辑证书配置' : '批量设置证书分组'" :busy="metadataBusy"
      :error="metadataError" :before-close="metadataDraft.allowed" @save="saveMetadata">
      <el-form label-position="top">
        <p>{{ metadataRows.length === 1 ? metadataRows[0]?.name : '所选 ' + metadataRows.length + ' 个证书' }}</p>
        <el-form-item v-if="metadataRows.length === 1" label="描述"><el-input v-model="metadata.description" aria-label="证书描述" /></el-form-item>
        <el-form-item label="分组"><el-input v-model="metadata.group" aria-label="证书分组" placeholder="留空时按证书类型分组" /></el-form-item>
      </el-form>
    </EditorDialog>
    <EditorDialog
      v-model="visible"
      :title="editing?.pending_upload ? '上传公共证书' : editing ? '重新上传证书' : '上传证书'"
      :busy="busy"
      :confirm-disabled="reading"
      :error="error"
      :before-close="allowed"
      @save="save"
    >
      <div class="stack">
        <FormSection title="证书信息">
          <p v-if="editing?.common_key" class="cert-meta">环境公共挂载路径 <code>{{ editing.default_mount_path }}/{{ editing.common_key }}</code></p>
          <Fields v-model="draft" :disabled="busy" :fields="[
            { key: 'name', label: '证书名称', required: !editing, disabled: !!editing },
            { key: 'description', label: '说明', disabled: !!editing?.id },
            { key: 'note', label: '上传说明', wide: true },
          ]" />
        </FormSection>
        <FormSection title="证书文件" description="文件最大 512 KiB。重新上传后，引用它的部署单元经配置生效使用新文件。">
          <el-upload v-model:file-list="uploadFiles" drag :disabled="busy" :auto-upload="false" :limit="1" :on-change="readFile" :on-remove="removeFile" :on-exceed="replaceCertificateFile">
            <div class="certificate-drop"><el-icon :size="28"><UploadFilled /></el-icon><p>拖入证书文件，或 <b>点击选择</b></p></div>
          </el-upload>
        </FormSection>
      </div>
    </EditorDialog>
    <EditorDialog v-model="mountsOpen" :title="(mounts?.name || '证书') + ' · 应用与单元挂载'" :can-save="false">
      <ul class="mount-list">
        <li v-for="(mount, index) in mounts?.mounts || []" :key="index">
          <strong>{{ [mount.project_name, mount.app_name, mount.unit_name].filter(Boolean).join(' / ') }}</strong>
          <span><code>{{ mount.mount_path }}</code></span>
        </li>
      </ul>
    </EditorDialog>
    <EditorDialog
      v-model="versionsOpen"
      :title="(detail?.name || '证书') + ' · 上传记录'"
      size="large"
      :error="versionError"
      :can-save="false"
    >
      <el-table v-loading="versionLoading" :data="detail?.versions || []" empty-text="暂无上传记录">
        <el-table-column label="上传时间" min-width="148"><template #default="{ row }">{{ formatValue('created_at', row.created_at) }}</template></el-table-column>
        <el-table-column prop="filename" label="文件名" min-width="130" show-overflow-tooltip />
        <el-table-column label="大小" width="88"><template #default="{ row }">{{ formatBytes(row.size) }}</template></el-table-column>
        <el-table-column label="到期时间" min-width="148"><template #default="{ row }">{{ formatValue('not_after', row.not_after) }}</template></el-table-column>
        <el-table-column label="SHA256" min-width="126"><template #default="{ row }"><code v-if="row.sha256" :title="row.sha256">{{ String(row.sha256).slice(0, 12) }}</code><span v-else>—</span></template></el-table-column>
        <el-table-column prop="note" label="上传说明" min-width="110" show-overflow-tooltip />
      </el-table>
      <el-button v-if="versionError && detail" link type="primary" @click="openVersions(detail)">重试</el-button>
    </EditorDialog>
  </div>
</template>
<style scoped>
.cert-meta { display:block; color:var(--hi-text-2); }
.cert-check { margin-right:6px; }
.certificate-batch { margin-bottom:10px; }
/* The editing row's other actions take their own line above 取消 and 保存. */
.certificate-row-extra { display: flex; flex: 1 0 100%; flex-wrap: wrap; justify-content: center; gap: 4px 8px; }
.certificate-row-extra .el-button + .el-button { margin-left: 0; }
.mount-list { margin: 0; padding: 0; list-style: none; }
.mount-list li { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; padding: 8px 0; border-bottom: 1px solid var(--hi-border-light); overflow-wrap: anywhere; }
.certificate-filter-status { width: 100%; }
.certificate-filter-status:empty { display: none; }
.certificate-name { display: inline-block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; vertical-align: middle; }
.expiry-tag { margin-inline-start: 6px; }
</style>
