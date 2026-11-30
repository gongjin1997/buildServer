<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, fetchAll } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import EnvironmentRequirements from './EnvironmentRequirements.vue'
import EnvironmentResourceSelection from './EnvironmentResourceSelection.vue'
import EnvironmentCatalog from './EnvironmentCatalog.vue'
import EnvironmentConfigCopyDialog from './EnvironmentConfigCopyDialog.vue'
import ClusterSnapshotDialog from './ClusterSnapshotDialog.vue'

interface RequestEntry { id: number; key: string; description: string; value: string; secret: boolean }
const props = withDefaults(defineProps<{ environmentId: number; mode?: 'parameters' | 'resources' }>(), { mode: 'parameters' })
const emit = defineEmits<{ saved: [] }>()
const route = useRoute()
const router = useRouter()
const directory = useTemplateRef<InstanceType<typeof EnvironmentCatalog>>('directory')
const editor = useTemplateRef<HTMLElement>('editor')
defineExpose({ reload: () => Promise.all([load(true), directory.value?.reload()]) })

const session = useSession()
const state = ref<LegacyFields>({ items: [], entries: [], selections: {} })
const slots = ref<LegacyFields[]>([])
const pendingSlots = computed(() => slots.value.length ? slots.value.filter(slot => slot.status === 'pending').length
  : state.value.items.filter((slot: LegacyFields) => !slot.target?.id).length)
const requestDraft = ref({ base_version: 0, refresh_versions: {}, target_organization: '', selections: {} })
const entries = ref<RequestEntry[]>([])
const editing = ref<'parameters' | 'resources'>()
const focused = ref('')
const error = ref('')
const loadError = ref('')
const ready = ref(false)
const busy = ref(false)
const checkingKey = ref('')
const changingEditor = ref(false)
const copyDialogOpen = ref(false)
const snapshotOpen = ref(false)
const boundClusterSlot = computed(() =>
  slots.value.find((s) => s.key === 'cluster' && s.target?.id)
  || (state.value.items || []).find((s: LegacyFields) => s.key === 'cluster' && s.target?.id),
)
let nextEntryId = 0
let retainedEntries: LegacyFields[] = []
let request: AbortController | undefined
const slotStatus: Record<string, string> = { pending: '待申请', linked: '已关联', ready: '已就绪' }
const { clean, allowed, dirty } = useDraft(computed(() => ({ request: requestDraft.value, entries: entries.value })), {
  canNavigate: () => !busy.value && !changingEditor.value,
})
const writable = computed(() => session.global('environment.config'))
const writeSecret = computed(() => session.global('secret.manage'))
const path = computed(() => '/api/environments/' + props.environmentId + '/resource-request')
onScopeDispose(() => request?.abort())

const slotMetaByKey = computed(() => new Map<string, LegacyFields>((state.value.items || []).map((item: LegacyFields) => [String(item.key), item])))
function slotVersionDrift(slot: LegacyFields): { pinned: number; current: number } | undefined {
  if (slot.type === 'swr' || slot.type === 'cluster') return undefined
  const meta = slotMetaByKey.value.get(String(slot.key))
  const pinned = Number(meta?.target?.version ?? slot.target?.version ?? 0)
  const current = Number(meta?.target?.current_version ?? slot.target?.current_version ?? 0)
  if (pinned > 0 && current > pinned) return { pinned, current }
}
async function load(silent = false) {
  request?.abort()
  const controller = new AbortController()
  request = controller
  loadError.value = ''
  if (!silent) ready.value = false
  try {
    const [requestData, slotData] = await Promise.allSettled([
      api.get<LegacyFields>(path.value, {}, controller.signal),
      fetchAll<LegacyFields>('/api/environments/' + props.environmentId + '/resource-slots', {}, controller.signal),
    ])
    if (requestData.status === 'rejected') throw requestData.reason
    if (!controller.signal.aborted) {
      state.value = requestData.value
      slots.value = slotData.status === 'fulfilled' ? slotData.value : []
      ready.value = true
    }
  } catch (e) {
    if (!controller.signal.aborted) loadError.value = errorMessage(e, '资源申请加载失败')
  }
}
async function reloadSlotsOnly() {
  try {
    slots.value = await fetchAll<LegacyFields>('/api/environments/' + props.environmentId + '/resource-slots')
  } catch { /* keep existing slots */ }
}
watch(() => props.environmentId, () => {
  ready.value = false
  slots.value = []
  state.value = { items: [], entries: [], selections: {} }
  closeEditor()
  void load()
}, { immediate: true })
watch([ready, () => route.query.focus_slot], ([isReady, focusKey]) => {
  if (!isReady || props.mode !== 'resources' || !writable.value || typeof focusKey !== 'string' || !focusKey) return
  const slot = slots.value.find(item => item.key === focusKey)
  if (!slot) return
  const drift = slotVersionDrift(slot)
  void edit('resources', focusKey, !!drift)
  const { focus_slot: _, ...rest } = route.query
  void router.replace({ query: rest })
}, { immediate: true })

function addEntry() {
  entries.value.push({ id: nextEntryId++, key: '', description: '', value: '', secret: false })
}
function closeEditor() {
  editing.value = undefined
  focused.value = ''
  error.value = ''
  entries.value = []
  clean()
}
async function cancelEditor() {
  if (dirty.value && !(await allowed())) return
  closeEditor()
}
async function edit(kind: 'parameters' | 'resources', key = '', precheckRefresh = false) {
  if (!ready.value || !writable.value || busy.value || changingEditor.value || (editing.value === kind && focused.value === key)) return
  const editPath = path.value
  changingEditor.value = true
  try {
    if (editing.value && !await allowed()) return
    if (directory.value && !await directory.value.leaveEdit()) return
    if (editPath !== path.value) return
  } finally {
    changingEditor.value = false
  }
  retainedEntries = state.value.entries.map((row: LegacyFields) => ({
    key: row.key, description: row.description, secret: !!row.secret,
    ...(row.secret ? { keep: !!row.has_value } : { value: row.value }),
  }))
  requestDraft.value = {
    base_version: state.value.version,
    refresh_versions: {},
    target_organization: state.value.items.find((row: LegacyFields) => row.key === 'swr')?.target_organization || '',
    selections: { ...state.value.selections },
  }
  entries.value = []
  if (kind === 'parameters') addEntry()
  editing.value = kind
  focused.value = key
  error.value = ''
  clean()
  if (precheckRefresh && key) {
    requestDraft.value = {
      ...requestDraft.value,
      refresh_versions: { ...requestDraft.value.refresh_versions, [key]: true },
    }
  }
  await nextTick()
  if (kind === 'parameters') editor.value?.querySelector<HTMLInputElement>('input')?.focus()
}
function newParameters() {
  const seen = new Set(retainedEntries.map(row => row.key))
  return entries.value.map(({ key, description, value, secret }) => {
    key = key.trim()
    if (!/^[A-Za-z_][A-Za-z0-9_.-]{0,127}$/.test(key))
      throw new Error('参数名需以字母或下划线开头，最多 128 个字符，可包含字母、数字、下划线、点和短横线。')
    if (seen.has(key)) throw new Error('参数名已存在：' + key)
    if (secret && (!value || !writeSecret.value)) throw new Error('请填写敏感参数值：' + key)
    seen.add(key)
    return { key, description, value, secret }
  })
}
async function save() {
  if (busy.value || changingEditor.value || !writable.value || !editing.value || !dirty.value) return
  const savePath = path.value
  busy.value = true
  error.value = ''
  try {
    const next = editing.value === 'parameters' ? newParameters() : []
    if (editing.value === 'parameters' && !next.length) return
    const result = await api.put<LegacyFields>(savePath, { ...requestDraft.value, entries: [...retainedEntries, ...next] })
    if (path.value !== savePath) return
    state.value = result
    closeEditor()
    emit('saved')
    await Promise.all([reloadSlotsOnly(), directory.value?.reload()])
    ElMessage.success(next.length ? '申请参数已保存' : '资源申请已保存')
  } catch (e) {
    if (path.value === savePath) error.value = errorMessage(e, '资源申请保存失败')
  } finally {
    busy.value = false
  }
}
async function check(key: string) {
  if (busy.value || checkingKey.value || editing.value || !writable.value) return
  checkingKey.value = key
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<LegacyFields>('/api/environments/' + props.environmentId + '/checks', { requirement: key })
    await load(true)
    if (result.status === 'failed') ElMessage.error(result.message)
    else ElMessage.success(result.message)
  } catch (e) {
    error.value = errorMessage(e, '资源检测失败')
  } finally {
    checkingKey.value = ''
    busy.value = false
  }
}
</script>

<template>
  <div class="stack">
    <el-alert v-if="loadError" :title="loadError" type="error" show-icon :closable="false">
      <el-button link type="primary" @click="load()">重试</el-button>
    </el-alert>
    <el-alert v-if="error && !editing" :title="error" type="error" show-icon :closable="false" />
    <section v-if="mode === 'resources'" class="hi-card resource-slot-sheet">
      <div class="panel-heading">
        <div class="flex gap-8"><h2>预制资源</h2><span v-if="ready" class="muted">待配置 {{ pendingSlots }} 项</span></div>
        <div class="table-actions">
          <el-button v-if="boundClusterSlot && session.global('cluster.manage')" @click="snapshotOpen = true">采集集群现状</el-button>
          <RouterLink :to="{ query: { ...$route.query, tab: 'infra', panel: 'resources' } }">查看资源台账</RouterLink>
          <el-button v-if="writable" type="primary" :disabled="!ready || busy || changingEditor || editing === 'resources' && !focused" @click="edit('resources')">选择已有资源</el-button>
        </div>
      </div>
      <el-form v-if="editing === 'resources' && !focused" class="request-editor" label-position="top" :disabled="busy" @submit.prevent="save">
        <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
        <EnvironmentResourceSelection :environment-id="environmentId" :items="state.items"
          v-model:selections="requestDraft.selections" v-model:organization="requestDraft.target_organization" v-model:refresh="requestDraft.refresh_versions" />
        <div class="request-editor-actions">
          <el-button @click="cancelEditor">取消</el-button>
          <el-button native-type="submit" type="primary" :loading="busy" :disabled="!dirty">保存</el-button>
        </div>
      </el-form>
      <div v-if="slots.length" class="env-sheet-scroll"><table class="env-sheet slot-table">
        <thead><tr><th scope="col">资源要求</th><th scope="col">关联资源</th><th scope="col">状态</th><th scope="col">最近检测</th><th v-if="writable" scope="col" class="action-column">操作</th></tr></thead>
        <tbody>
          <template v-for="slot in slots" :key="slot.id || slot.key">
            <tr>
              <th scope="row"><span>{{ slot.label || slot.name }}</span><small v-if="slot.required">必需</small></th>
              <td data-label="关联资源">
                <span>{{ slot.target?.name || '待选择' }}</span>
                <small v-if="slot.key === 'swr' && slot.target?.id" class="slot-org-note">
                  目标组织：{{ slot.target_organization || '沿用应用/构建组织' }}
                </small>
                <el-tag v-if="slotVersionDrift(slot)" type="warning" size="small" class="slot-drift-tag">
                  v{{ slotVersionDrift(slot)!.pinned }} → 可更新至 v{{ slotVersionDrift(slot)!.current }}
                </el-tag>
              </td>
              <td data-label="状态"><el-tag size="small" :type="slot.status === 'ready' ? 'success' : slot.status === 'pending' ? 'warning' : 'info'">{{ slotStatus[slot.status] || slot.status }}</el-tag></td>
              <td data-label="最近检测">{{ slot.check?.message || '—' }}</td>
              <td v-if="writable" data-label="操作"><div class="env-row-actions">
                <span v-if="focused === slot.key" class="muted">编辑中</span>
                <template v-else>
                  <el-button v-if="slotVersionDrift(slot)" link type="warning" :disabled="busy || changingEditor" @click="edit('resources', slot.key, true)">更新版本</el-button>
                  <el-button v-if="slot.candidates?.length || slot.target?.id && slot.type !== 'image_secret'" link type="primary" :disabled="busy || changingEditor" @click="edit('resources', slot.key)">{{ slot.target?.id ? '更换' : '选择资源' }}</el-button>
                  <el-button v-if="slot.target?.id" link type="primary" :loading="checkingKey === slot.key" :disabled="(busy && checkingKey !== slot.key) || !!editing" @click="check(slot.key)">检测</el-button>
                  <span v-else-if="!slot.candidates?.length" class="muted">—</span>
                </template>
              </div></td>
            </tr>
            <tr v-if="editing === 'resources' && focused === slot.key">
              <td colspan="5" class="resource-editor-cell">
                <el-form class="request-editor" :aria-label="'编辑 ' + (slot.label || slot.name)" label-position="top" :disabled="busy" @submit.prevent="save">
                  <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
                  <EnvironmentResourceSelection :environment-id="environmentId" :items="state.items" :only-key="focused"
                    v-model:selections="requestDraft.selections" v-model:organization="requestDraft.target_organization" v-model:refresh="requestDraft.refresh_versions" />
                  <div class="request-editor-actions">
                    <el-button @click="cancelEditor">取消</el-button>
                    <el-button native-type="submit" type="primary" :loading="busy" :disabled="!dirty">保存</el-button>
                  </div>
                </el-form>
              </td>
            </tr>
          </template>
        </tbody>
      </table></div>
      <EnvironmentRequirements v-else :items="state.items" :selections="state.selections" :editable="false" :can-check="writable" @check="check" />
    </section>
    <EnvironmentCatalog v-else ref="directory" :environment-id="environmentId" fixed-category="request" :editing-request="!!editing" @saved="load">
      <template #operations>
        <el-button v-if="writable" type="primary" :disabled="!ready || busy || changingEditor || editing === 'parameters'" @click="edit('parameters')" aria-label="新增自定义申请参数" title="新增自定义申请参数">新增<span class="visually-hidden">自定义申请</span>参数</el-button>
        <el-button v-if="writable" :disabled="!ready || busy || changingEditor || editing === 'resources'" @click="edit('resources')">选择资源</el-button>
        <el-button v-if="writable" :disabled="!ready || busy || changingEditor || !!editing" @click="copyDialogOpen = true">跨环境复制</el-button>
      </template>
      <template #feedback>
        <section v-if="editing" ref="editor" class="request-editor-frame" :aria-label="editing === 'parameters' ? '新增自定义申请参数' : '选择资源'">
          <el-form class="request-editor" label-position="top" :disabled="busy" @submit.prevent="save">
            <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
            <EnvironmentResourceSelection v-if="editing === 'resources'" :environment-id="environmentId" :items="state.items"
              v-model:selections="requestDraft.selections" v-model:organization="requestDraft.target_organization" v-model:refresh="requestDraft.refresh_versions" />
            <RouterLink v-if="editing === 'resources' && ready" class="resource-summary-link" :to="{ query: { ...$route.query, tab: 'infra', panel: 'registry' } }">预制资源 · {{ pendingSlots ? pendingSlots + ' 项待配置' : '均已关联' }}</RouterLink>
            <div v-for="(entry, index) in entries" :key="entry.id" class="request-entry">
              <el-input v-model="entry.key" aria-label="申请参数名称" placeholder="参数名" :maxlength="128" />
              <el-checkbox v-model="entry.secret" :disabled="!writeSecret" @change="entry.value = ''">敏感</el-checkbox>
              <el-input v-model="entry.value" :type="entry.secret ? 'password' : 'text'" placeholder="参数值"
                aria-label="申请参数值" :autocomplete="entry.secret ? 'new-password' : 'off'" />
              <el-input v-model="entry.description" placeholder="说明" aria-label="申请参数说明" />
              <el-button v-if="entries.length > 1" link type="danger" @click="entries.splice(index, 1)">移除</el-button>
            </div>
            <div class="request-editor-actions">
              <el-button v-if="editing === 'parameters'" class="request-add-entry" @click="addEntry">再添加一项</el-button>
              <el-button @click="cancelEditor">取消</el-button>
              <el-button native-type="submit" type="primary" :loading="busy" :disabled="!dirty">保存</el-button>
            </div>
          </el-form>
        </section>
      </template>
    </EnvironmentCatalog>
    <EnvironmentConfigCopyDialog v-model="copyDialogOpen" :environment-id="environmentId" view="request" @copied="load(true); directory?.reload()" />
    <ClusterSnapshotDialog
      v-if="boundClusterSlot?.target?.id"
      v-model="snapshotOpen"
      :cluster-id="Number(boundClusterSlot.target.id)"
      :cluster-name="String(boundClusterSlot.target.name || '')"
    />
  </div>
</template>

<style scoped>
.slot-table small { margin-left: 8px; color: var(--hi-text-3); font-weight: 400; }
.slot-org-note { display: block; margin-left: 0 !important; margin-top: 2px; font-size: 12px; }
.slot-drift-tag { margin-left: 8px; }
.resource-summary-link { font-size: 13px; }
.visually-hidden { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.request-editor-frame { margin-bottom: 12px; }
.request-editor {
  display: grid;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--hi-border);
  border-radius: 4px;
  background: var(--hi-bg-soft);
}
.request-editor-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.request-editor-actions .el-button { margin: 0; }
.request-editor-actions .request-add-entry { margin-inline-end: auto; }
.request-entry {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1.2fr) minmax(0, 1fr) auto;
  gap: 8px;
  align-items: center;
}
.request-entry .el-checkbox { margin-inline-end: 0; }
@media (max-width: 767px) {
  .resource-editor-cell { grid-column: 1 / -1; }
  .resource-editor-cell::before { display: none; }
  .request-entry { grid-template-columns: 1fr auto; }
  .request-entry > .el-input:nth-of-type(n + 2) { grid-column: 1 / -1; }
  .request-entry > .el-button { justify-self: start; }
}
</style>
