<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { PageResult } from '@/api/types'
import type { LegacyFields } from '@/api/legacy'
import { confirmAction, useDraft } from '@/composables/workflow'
import EmptyState from './EmptyState.vue'

interface CertificateReference {
  certificate_id: number
  version: number
  mount_path: string
  name?: string
  is_common?: boolean
}
const props = defineProps<{ environmentId: number; unitId: number; writable: boolean }>()
const base = computed(() => '/api/environments/' + props.environmentId)
const unitPath = computed(() => base.value + '/units/' + props.unitId)
const unit = ref<LegacyFields>()
const loadError = shallowRef('')
const loading = shallowRef(false)
const reloadCount = shallowRef(0)
watch([unitPath, reloadCount], async ([path], _, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  if (unit.value?.id !== props.unitId) unit.value = undefined
  loadError.value = ''
  loading.value = true
  try {
    const result = await api.get<LegacyFields>(path, {}, controller.signal)
    if (!controller.signal.aborted) unit.value = result
  } catch (e) {
    if (!controller.signal.aborted) loadError.value = e instanceof Error ? e.message : '证书引用加载失败'
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })
const reload = () => reloadCount.value++
defineExpose({ reload })

const certificatePath = computed(() => base.value + '/certificates')
const references = computed<CertificateReference[]>(() => unit.value?.certificates || [])
const specific = computed(() => references.value.filter(row => !row.is_common))
const draft = ref<CertificateReference>({ certificate_id: 0, version: 0, mount_path: '' })
const retained = shallowRef<CertificateReference[]>([])
const editing = shallowRef<number | 'new'>()
const confirmationPending = shallowRef(false)
const certificates = ref<LegacyFields[]>([])
const versions = ref<Record<number, LegacyFields[]>>({})
const error = shallowRef('')
const busy = shallowRef(false)
const editorVersion = shallowRef(0)
const editorPath = shallowRef('')
const { clean, allowed, dirty } = useDraft(draft, {
  canNavigate: () => !busy.value && !confirmationPending.value,
})
watch(unitPath, closeEditor)

function closeEditor() {
  editing.value = undefined
  draft.value = { certificate_id: 0, version: 0, mount_path: '' }
  retained.value = []
  error.value = ''
  clean()
}
async function cancelEditor() {
  if (dirty.value && !(await allowed())) return
  closeEditor()
}

async function loadVersions(id: number) {
  if (!id || versions.value[id]) return
  const path = certificatePath.value
  const result = await api.get<LegacyFields>(path + '/' + id)
  if (path === certificatePath.value) versions.value[id] = result.versions || []
}
async function changeCertificate(id: number) {
  draft.value.version = 0
  error.value = ''
  try {
    await loadVersions(id)
  } catch (e) {
    error.value = e instanceof Error ? e.message : '证书版本加载失败'
  }
}
async function open(certificateId?: number) {
  const source = unit.value
  const row = references.value.find(item => item.certificate_id === certificateId)
  if (!source || !props.writable || busy.value || confirmationPending.value) return
  const path = certificatePath.value
  const target = unitPath.value
  confirmationPending.value = true
  try {
    if (!await allowed() || target !== unitPath.value) return
  } finally {
    confirmationPending.value = false
  }
  editorPath.value = target
  editorVersion.value = source.version
  retained.value = specific.value.map(({ certificate_id, version, mount_path }) => ({ certificate_id, version, mount_path }))
  draft.value = row
    ? { certificate_id: row.certificate_id, version: row.version, mount_path: row.mount_path }
    : { certificate_id: 0, version: 0, mount_path: '' }
  editing.value = row?.certificate_id ?? 'new'
  clean()
  error.value = ''
  versions.value = {}
  certificates.value = []
  busy.value = true
  try {
    const items: LegacyFields[] = []
    let total = 1
    while (items.length < total) {
      const page = await api.get<PageResult<LegacyFields>>(path, { limit: 100, offset: items.length, versioned_only: 1 })
      if (!page.items.length) break
      items.push(...page.items)
      total = page.total
    }
    if (target !== unitPath.value) return
    certificates.value = items
    if (row) await loadVersions(row.certificate_id)
  } catch (e) {
    if (target === unitPath.value) error.value = e instanceof Error ? e.message : '证书库加载失败'
  } finally {
    busy.value = false
  }
}
const availableCertificates = computed(() => certificates.value.filter(certificate =>
  certificate.id === editing.value || !retained.value.some(row => row.certificate_id === certificate.id),
))
const editingCertificateName = computed(() => references.value.find(row => row.certificate_id === editing.value)?.name)
async function save() {
  if (busy.value || !props.writable || !editing.value || editorPath.value !== unitPath.value) return
  const pin = { ...draft.value, mount_path: draft.value.mount_path.trim() }
  const pins = editing.value === 'new' || !retained.value.some(row => row.certificate_id === editing.value) ? [...retained.value, pin]
    : retained.value.map(row => row.certificate_id === editing.value ? pin : row)
  if (pins.some(row => !row.certificate_id || !row.version || !row.mount_path.startsWith('/'))) {
    error.value = '每条引用都需要选择证书和固定版本，并填写绝对挂载路径'
    return
  }
  if (new Set(pins.map(row => row.mount_path)).size !== pins.length) {
    error.value = '同一挂载路径只能引用一份证书'
    return
  }
  if (new Set(pins.map(row => row.certificate_id)).size !== pins.length) {
    error.value = '每个部署单元对同一证书只能固定一个版本'
    return
  }
  await persist({ certificates: pins })
}
async function remove(certificateId: number) {
  const row = references.value.find(item => item.certificate_id === certificateId)
  if (!row || !unit.value || !props.writable || busy.value || confirmationPending.value) return
  const target = unitPath.value
  const version = unit.value.version
  const pins = specific.value.filter(item => item.certificate_id !== row.certificate_id).map(
    ({ certificate_id, version, mount_path }) => ({ certificate_id, version, mount_path }),
  )
  confirmationPending.value = true
  try {
    if (!await allowed() || !await confirmAction('移除证书引用？', row.mount_path) || target !== unitPath.value) return
  } finally {
    confirmationPending.value = false
  }
  editorPath.value = target
  editorVersion.value = version
  await persist({ certificates: pins })
}
async function persist(change: LegacyFields) {
  const path = editorPath.value
  busy.value = true
  error.value = ''
  try {
    await api.put(path + '/certificates', { base_version: editorVersion.value, ...change })
    if (path !== unitPath.value) return
    closeEditor()
    reload()
    ElMessage.success(change.inherit ? '已恢复应用模板证书' : '证书引用已保存')
  } catch (e) {
    if (path === unitPath.value) error.value = e instanceof Error ? e.message : '证书引用保存失败'
  } finally {
    busy.value = false
  }
}
async function restore() {
  if (!unit.value || !props.writable || busy.value || confirmationPending.value) return
  const target = unitPath.value
  const version = unit.value.version
  confirmationPending.value = true
  try {
    if (!await allowed() || !await confirmAction('恢复应用模板证书？', '此部署单元将使用当前应用部署模板中声明的固定版本。')
      || target !== unitPath.value) return
  } finally {
    confirmationPending.value = false
  }
  editorPath.value = target
  editorVersion.value = version
  await persist({ inherit: true })
}
</script>

<template>
  <section class="hi-card stack" v-loading="loading" aria-label="部署单元证书引用">
    <div class="panel-heading">
      <div>
        <h2>部署单元证书引用</h2>
        <p v-if="unit && specific.length" class="muted reference-source">{{ unit.own_certificate_refs ? '部署单元覆盖' : '继承应用部署模板' }}</p>
      </div>
      <div v-if="writable && unit" class="env-tool-group">
        <el-button v-if="unit.own_certificate_refs" :disabled="busy || confirmationPending || loading" @click="restore">恢复模板引用</el-button>
        <el-button type="primary" :disabled="busy || confirmationPending || loading || editing === 'new'" @click="open()">添加证书引用</el-button>
      </div>
    </div>
    <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" show-icon>
      <el-button link type="primary" @click="reload">重试</el-button>
    </el-alert>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <el-form v-if="editing === 'new'" class="certificate-pin" label-position="top" :disabled="busy || confirmationPending" @submit.prevent="save">
      <el-form-item label="证书" required>
        <el-select v-model="draft.certificate_id" aria-label="证书" filterable no-data-text="没有可添加的环境证书" @change="changeCertificate">
          <el-option v-for="certificate in availableCertificates" :key="certificate.id" :value="certificate.id" :label="certificate.name" />
        </el-select>
      </el-form-item>
      <el-form-item label="固定版本" required>
        <el-select v-model="draft.version" aria-label="固定版本" :disabled="!draft.certificate_id" placeholder="选择版本">
          <el-option v-for="version in versions[draft.certificate_id]" :key="version.number" :value="version.number" :label="'v' + version.number" />
        </el-select>
      </el-form-item>
      <el-form-item label="挂载路径" required>
        <el-input v-model="draft.mount_path" aria-label="证书挂载路径" placeholder="/etc/app/tls.pem" />
      </el-form-item>
      <div class="pin-actions">
        <el-button @click="cancelEditor">取消</el-button>
        <el-button native-type="submit" type="primary" :loading="busy" :disabled="!dirty">保存</el-button>
      </div>
    </el-form>
    <el-table v-if="references.length && !loadError" :data="references" row-key="certificate_id" stripe aria-label="已挂载的证书">
      <el-table-column label="证书名称" min-width="160">
        <template #default="{ row }">
          <el-select v-if="editing === row.certificate_id" v-model="draft.certificate_id" aria-label="证书" filterable :disabled="busy || confirmationPending" @change="changeCertificate">
            <el-option v-if="draft.certificate_id === editing && !availableCertificates.some(item => item.id === editing)" :value="editing"
              :label="editingCertificateName || '证书 ' + editing" />
            <el-option v-for="certificate in availableCertificates" :key="certificate.id" :value="certificate.id" :label="certificate.name" />
          </el-select>
          <template v-else>{{ row.name || '证书 ' + row.certificate_id }}</template>
        </template>
      </el-table-column>
      <el-table-column label="固定版本" min-width="120">
        <template #default="{ row }">
          <el-select v-if="editing === row.certificate_id" v-model="draft.version" aria-label="固定版本" :disabled="busy || confirmationPending">
            <el-option v-if="draft.version && !versions[draft.certificate_id]?.some(item => item.number === draft.version)" :value="draft.version" :label="'v' + draft.version" />
            <el-option v-for="version in versions[draft.certificate_id]" :key="version.number" :value="version.number" :label="'v' + version.number + (version.note ? ' · ' + version.note : '')" />
          </el-select>
          <template v-else><el-tag type="info" size="small">v{{ row.version }}</el-tag><small v-if="row.is_common" class="muted"> 环境公共</small></template>
        </template>
      </el-table-column>
      <el-table-column label="挂载路径" min-width="180">
        <template #default="{ row }">
          <el-input v-if="editing === row.certificate_id" v-model="draft.mount_path" aria-label="证书挂载路径" :disabled="busy || confirmationPending" @keydown.enter.prevent="save" />
          <code v-else>{{ row.mount_path }}</code>
        </template>
      </el-table-column>
      <el-table-column fixed="right" v-if="writable" label="操作" align="center" header-align="center" class-name="operation-column" width="140">
        <template #default="{ row }">
          <div class="pin-actions">
            <template v-if="editing === row.certificate_id">
              <el-button link type="primary" :loading="busy" :disabled="(!dirty && !row.is_common) || confirmationPending" @click="save">保存</el-button>
              <el-button link :disabled="busy || confirmationPending" @click="cancelEditor">取消</el-button>
            </template>
            <template v-else>
              <el-button link type="primary" :disabled="busy || confirmationPending || loading" @click="open(row.certificate_id)">{{ row.is_common ? '固定版本' : '编辑' }}</el-button>
              <el-button v-if="!row.is_common" link type="danger" :disabled="busy || confirmationPending || loading" @click="remove(row.certificate_id)">移除引用</el-button>
            </template>
          </div>
        </template>
      </el-table-column>
    </el-table>
    <EmptyState v-else-if="!loading && !loadError && editing !== 'new'" title="暂无证书引用" />
  </section>
</template>

<style scoped>
.reference-source { margin: 4px 0 0; }
.el-table code { font-family: var(--hi-font-mono); }
.certificate-pin { display: grid; grid-template-columns: minmax(0, 1fr) 110px minmax(150px, 1.2fr) auto; gap: 12px; align-items: end; padding: 12px; border: 1px solid var(--hi-border); border-radius: 4px; }
.certificate-pin .el-form-item { margin: 0; }
.pin-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.pin-actions .el-button { margin: 0; }
.certificate-pin .el-select { width:100%; }
@media (max-width: 650px) {
  .certificate-pin { grid-template-columns:minmax(0, 1fr) 105px; padding-bottom:8px; }
  .certificate-pin > :nth-child(3) { grid-column:1 / -1; }
  .certificate-pin > .pin-actions { grid-column: 1 / -1; justify-content: flex-end; }
}
</style>
