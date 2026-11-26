<script setup lang="ts">
import SearchForm from '@/components/SearchForm.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Download, Upload, UploadFilled } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import type { UploadFile } from 'element-plus'
import type { Row } from '@/api/types'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { recycleObject } from "@/composables/useRecycle"
import { useListLocation } from '@/composables/useListLocation'
import { downloadFile, type DownloadFile } from '@/domain/download'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import EnvironmentUnitPicker from '@/components/EnvironmentUnitPicker.vue'
import Fields from '@/components/Fields.vue'
import FormSection from '@/components/FormSection.vue'
import PageHeader from '@/components/PageHeader.vue'

const props = withDefaults(defineProps<{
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
watch([filterQuery, filterKind, selectedUnit], ([name, kind, unit]) => {
  nameDraft.value = name
  kindDraft.value = kind
  unitDraft.value = unit
}, { immediate: true })
const kinds = [
  { value: 'x509', label: 'X.509 证书' },
  { value: 'key', label: '私钥' },
  { value: 'pkcs12', label: 'PKCS#12' },
  { value: 'jks', label: 'JKS' },
  { value: 'file', label: '其他文件' },
]
const columns = computed(() => [
  { field: 'name', title: '证书名称', minWidth: 168 },
  { field: 'kind', title: '证书类型', minWidth: 108 },
  ...(props.embedded ? [{ field: 'mounts', title: '应用与部署单元', minWidth: 150 }] : []),
  { field: 'version', title: '当前版本', minWidth: 100 },
  { field: 'not_after', title: '到期时间', minWidth: 150 },
  { field: 'description', title: '描述', minWidth: 156 },
  { field: 'size', title: '字节数', minWidth: 96 },
])
const params = computed(() => ({
  q: filterQuery.value || undefined,
  kind: filterKind.value || undefined,
  unit_id: selectedUnit.value,
}))
function queryCertificates(reset = false) {
  if (reset) {
    nameDraft.value = ''
    kindDraft.value = ''
    unitDraft.value = selectedUnit.value
  }
  const name = nameDraft.value.trim() || undefined
  const kind = kindDraft.value || undefined
  if (!props.embedded) {
    void list.filter({ q: name, kind })
    return
  }
  const selected = props.units?.find(item => item.value === unitDraft.value)
  void router.replace({ query: {
    ...route.query, project_id: selected?.projectId || route.query.project_id, app_id: selected?.appId || route.query.app_id, certificates_q: name, certificates_kind: kind, certificates_page: undefined, unit_id: unitDraft.value,
  } })
}
const session = useSession()
const managed = computed(() => props.canManage ?? session.can('certificate.manage'))
const canDownload = computed(() => session.global('secret.view') && session.global('certificate.view'))
const table = ref<InstanceType<typeof DataTable>>()
const draft = ref<Row>({})
const editing = ref<Row>()
const error = shallowRef('')
const busy = shallowRef(false)
const reading = shallowRef(false)
const visible = shallowRef(false)
const { clean, allowed } = useDraft(draft)
const reload = () => table.value?.reload()
defineExpose({ reload })

const detail = ref<Row>()
const versionsOpen = shallowRef(false)
const versionError = shallowRef('')
const versionLoading = shallowRef(false)
const mounts = shallowRef<Row>()
const mountsOpen = shallowRef(false)
const downloading = shallowRef<number>()
const deleting = shallowRef<number>()
async function download(row: Row) {
  if (!canDownload.value || downloading.value) return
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
async function remove(row: Row) {
  if (!managed.value || deleting.value) return
  const endpoint = props.endpoint
  deleting.value = row.id
  try {
    if (await recycleObject('certificate', row.id) && endpoint === props.endpoint) await reload()
  } finally {
    deleting.value = undefined
  }
}
let fileTicket = 0
function open(row?: Row) {
  fileTicket++
  reading.value = false
  editing.value = row
  draft.value = { name: row?.name || '', base_version: row?.version }
  error.value = ''
  clean()
  visible.value = true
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
    let content = ''
    for (const byte of bytes) content += String.fromCharCode(byte)
    draft.value.filename = file.name
    draft.value.content_base64 = btoa(content)
  } catch {
    if (ticket === fileTicket) error.value = '无法读取证书文件'
  } finally {
    if (ticket === fileTicket) reading.value = false
  }
}
async function save() {
  if (busy.value || reading.value || !managed.value) return
  if (!draft.value.content_base64) {
    error.value = '请选择证书文件'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const path = editing.value ? props.endpoint + '/' + editing.value.id + '/rotate' : props.endpoint
    await api.post(path, draft.value)
    clean()
    visible.value = false
    await reload()
    ElMessage.success('证书已保存，既有引用仍使用固定版本')
  } catch (e) {
    error.value = e instanceof Error ? e.message : '上传失败'
  } finally {
    busy.value = false
  }
}
async function openVersions(row: Row) {
  detail.value = row
  versionsOpen.value = true
  versionError.value = ''
  versionLoading.value = true
  try {
    const result = await api.get(props.endpoint + '/' + row.id)
    if (detail.value?.id === row.id) detail.value = result
  } catch (e) {
    if (detail.value?.id === row.id) versionError.value = e instanceof Error ? e.message : '版本加载失败'
  } finally {
    if (detail.value?.id === row.id) versionLoading.value = false
  }
}
</script>

<template>
  <div class="stack" :class="{ 'collection-page': !embedded }">
    <PageHeader v-if="!embedded" title="证书管理" :refresh="reload" />
    <DataTable
      ref="table"
      aria-label="证书列表"
      empty-title="暂无证书"
      :endpoint="endpoint"
      :params="params"
      :columns="columns"
      :mobile-fields="embedded ? ['name', 'kind', 'mounts', 'version', 'not_after', 'description'] : ['name', 'kind', 'version', 'not_after', 'description']"
      :action-width="embedded ? 148 : managed && canDownload ? 216 : 140"
      :actions="managed || canDownload"
      :current-page="list.page.value"
      :page-size="list.size.value"
      :inactive="embedded && !!selectedUnit && (unitsLoading || invalidUnit)"
      @paginate="list.paginate"
    >
      <template #filters>
        <SearchForm label="证书查询条件" @submit="queryCertificates()" @reset="queryCertificates(true)">
          <div class="search-keyword">
            <label for="certificate-name">证书名称</label>
            <el-input id="certificate-name" v-model="nameDraft" placeholder="请输入证书名称" clearable />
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
      <template #operations>
        <el-button v-if="managed" type="primary" @click="open()">上传证书</el-button>
        <slot name="operations" />
      </template>
      <template v-if="invalidUnit" #empty><slot name="filter-status" /></template>
      <template #cell-name="{ row }">
        <el-button link type="primary" class="certificate-name" :title="row.name + ' · 版本记录'" @click="openVersions(row)">{{ row.name }}</el-button>
      </template>
      <template #cell-kind="{ row }">{{ kinds.find((kind) => kind.value === row.kind)?.label || '—' }}</template>
      <template #cell-version="{ row }">{{ row.version ? 'v' + row.version : '—' }}</template>
      <template #cell-mounts="{ row }">
        <el-button v-if="row.mounts?.length" link type="primary" @click="mounts = row; mountsOpen = true">{{ row.mounts.length }} 处挂载</el-button>
        <span v-else class="muted">—</span>
      </template>
      <template #actions="{ row }">
        <el-button v-if="managed" :icon="embedded ? Upload : undefined" link type="primary" title="上传新版本"
          aria-label="上传新版本" :disabled="deleting === row.id" @click="open(row)"><span v-if="!embedded">上传新版本</span></el-button>
        <el-button v-if="canDownload" :icon="embedded ? Download : undefined" link type="primary" title="下载原文件" aria-label="下载原文件"
          :loading="downloading === row.id" :disabled="!!downloading && downloading !== row.id" @click="download(row)"><span v-if="!embedded">下载原文件</span></el-button>
        <el-dropdown v-if="managed" trigger="click">
          <el-button link :disabled="!!deleting" :aria-label="'更多 ' + row.name + ' 操作'">更多</el-button>
          <template #dropdown><el-dropdown-menu><el-dropdown-item @click="remove(row)">删除证书</el-dropdown-item></el-dropdown-menu></template>
        </el-dropdown>
      </template>
    </DataTable>
    <EditorDialog
      v-model="visible"
      :title="editing ? '上传证书新版本' : '上传证书'"
      :busy="busy"
      :confirm-disabled="reading"
      :error="error"
      :before-close="allowed"
      @save="save"
    >
      <div class="stack">
        <FormSection title="证书信息">
          <Fields v-model="draft" :disabled="busy" :fields="[
            { key: 'name', label: '证书名称', disabled: !!editing },
            { key: 'description', label: '说明', disabled: !!editing },
            { key: 'note', label: '版本说明', wide: true },
          ]" />
        </FormSection>
        <FormSection title="证书文件" description="文件最大 512 KiB。已有引用继续使用固定版本。">
          <el-upload drag :disabled="busy" :auto-upload="false" :limit="1" :on-change="readFile" :on-remove="removeFile">
            <div class="certificate-drop"><el-icon :size="28"><UploadFilled /></el-icon><p>拖入证书文件，或 <b>点击选择</b></p></div>
          </el-upload>
        </FormSection>
      </div>
    </EditorDialog>
    <EditorDialog v-model="mountsOpen" :title="(mounts?.name || '证书') + ' · 应用与单元挂载'" :can-save="false">
      <ul class="mount-list">
        <li v-for="(mount, index) in mounts?.mounts || []" :key="index">
          <strong>{{ [mount.project_name, mount.app_name, mount.unit_name].filter(Boolean).join(' / ') }}</strong>
          <span><code>{{ mount.mount_path }}</code> · v{{ mount.version }}</span>
        </li>
      </ul>
    </EditorDialog>
    <EditorDialog
      v-model="versionsOpen"
      :title="(detail?.name || '证书') + ' · 版本记录'"
      :error="versionError"
      :can-save="false"
    >
      <el-table v-loading="versionLoading" :data="detail?.versions || []" empty-text="暂无版本">
        <el-table-column prop="number" label="版本" width="76" />
        <el-table-column prop="filename" label="文件名" min-width="120" />
        <el-table-column prop="note" label="版本说明" min-width="100" />
      </el-table>
      <el-button v-if="versionError && detail" link type="primary" @click="openVersions(detail)">重试</el-button>
    </EditorDialog>
  </div>
</template>
<style scoped>
.mount-list { margin: 0; padding: 0; list-style: none; }
.mount-list li { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; padding: 8px 0; border-bottom: 1px solid var(--hi-border-light); overflow-wrap: anywhere; }
.certificate-filter-status { width: 100%; }
.certificate-filter-status:empty { display: none; }
.certificate-name { display: inline-block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; vertical-align: middle; }
</style>
