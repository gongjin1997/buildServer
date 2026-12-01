<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, useTemplateRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { RequestParameter } from '@/api/generated'
import { editableRequest, type ResourceRequestState } from '@/domain/environmentInfrastructure'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import EnvironmentCatalog from './EnvironmentCatalog.vue'
import EnvironmentConfigCopyDialog from './EnvironmentConfigCopyDialog.vue'

interface RequestEntry { id: number; key: string; description: string; value: string; secret: boolean }
const props = defineProps<{ environmentId: number }>()
const emit = defineEmits<{ saved: [] }>()
const directory = useTemplateRef<InstanceType<typeof EnvironmentCatalog>>('directory')
const editor = useTemplateRef<HTMLElement>('editor')
defineExpose({ reload: () => Promise.all([load(true), directory.value?.reload()]) })

const session = useSession()
const state = ref<ResourceRequestState>({ version: 0, items: [], entries: [], selections: {} })
const requestDraft = ref({ base_version: 0, refresh_versions: {}, target_organization: '', selections: {} })
const entries = ref<RequestEntry[]>([])
const editing = ref(false)
const error = ref('')
const loadError = ref('')
const ready = ref(false)
const busy = ref(false)
const changingEditor = ref(false)
const copyDialogOpen = ref(false)
let nextEntryId = 0
let retainedEntries: RequestParameter[] = []
let request: AbortController | undefined
const { clean, allowed, dirty } = useDraft(computed(() => ({ request: requestDraft.value, entries: entries.value })), {
  canNavigate: () => !busy.value && !changingEditor.value,
})
const writable = computed(() => session.environment(props.environmentId, 'environment.config'))
const writeSecret = computed(() => session.environment(props.environmentId, 'secret.manage'))
const path = computed(() => '/api/environments/' + props.environmentId + '/resource-request')
onScopeDispose(() => request?.abort())

async function load(silent = false) {
  request?.abort()
  const controller = new AbortController()
  request = controller
  loadError.value = ''
  if (!silent) ready.value = false
  try {
    const data = await api.get<ResourceRequestState>(path.value, {}, controller.signal)
    if (!controller.signal.aborted) {
      state.value = data
      ready.value = true
    }
  } catch (e) {
    if (!controller.signal.aborted) loadError.value = errorMessage(e, '初始化参数加载失败')
  }
}
watch(() => props.environmentId, () => {
  ready.value = false
  state.value = { version: 0, items: [], entries: [], selections: {} }
  closeEditor()
  void load()
}, { immediate: true })
function addEntry() {
  entries.value.push({ id: nextEntryId++, key: '', description: '', value: '', secret: false })
}
function closeEditor() {
  editing.value = false
  error.value = ''
  entries.value = []
  clean()
}
async function cancelEditor() {
  if (dirty.value && !(await allowed())) return
  closeEditor()
}
async function edit() {
  if (!ready.value || !writable.value || busy.value || changingEditor.value || editing.value) return
  const editPath = path.value
  changingEditor.value = true
  try {
    if (directory.value && !await directory.value.leaveEdit()) return
    if (editPath !== path.value) return
  } finally {
    changingEditor.value = false
  }
  const { entries: retained, ...copy } = editableRequest(state.value)
  retainedEntries = retained
  requestDraft.value = { ...copy, refresh_versions: copy.refresh_versions || {}, target_organization: copy.target_organization || '' }
  entries.value = []
  addEntry()
  editing.value = true
  error.value = ''
  clean()
  await nextTick()
  editor.value?.querySelector<HTMLInputElement>('input')?.focus()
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
    const next = newParameters()
    if (!next.length) return
    const result = await api.put<ResourceRequestState>(savePath, { ...requestDraft.value, entries: [...retainedEntries, ...next] })
    if (path.value !== savePath) return
    state.value = result
    closeEditor()
    emit('saved')
    await directory.value?.reload()
    ElMessage.success('初始化参数已保存')
  } catch (e) {
    if (path.value === savePath) error.value = errorMessage(e, '初始化参数保存失败')
  } finally {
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
    <header class="init-heading"><h2>基础设施配置项</h2><p>区域、云账号和资源空间用于资源申请。实例连接键见资源台账。</p></header>
    <EnvironmentCatalog ref="directory" :environment-id="environmentId" fixed-category="request" :editing-request="!!editing" @saved="load">
      <template #operations>
        <el-button v-if="writable" type="primary" :disabled="!ready || busy || changingEditor || editing" @click="edit()" aria-label="新增自定义申请参数" title="新增自定义申请参数">新增<span class="visually-hidden">自定义申请</span>参数</el-button>
        <el-button v-if="writable" :disabled="!ready || busy || changingEditor || !!editing" @click="copyDialogOpen = true">跨环境复制</el-button>
      </template>
      <template #feedback>
        <section v-if="editing" ref="editor" class="request-editor-frame" aria-label="新增自定义申请参数">
          <el-form class="request-editor" label-position="top" :disabled="busy" @submit.prevent="save">
            <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
            <div v-for="(entry, index) in entries" :key="entry.id" class="request-entry">
              <el-input v-model="entry.key" aria-label="申请参数名称" placeholder="参数名" :maxlength="128" />
              <el-checkbox v-model="entry.secret" :disabled="!writeSecret" @change="entry.value = ''">敏感</el-checkbox>
              <el-input v-model="entry.value" :type="entry.secret ? 'password' : 'text'" placeholder="参数值"
                aria-label="申请参数值" :autocomplete="entry.secret ? 'new-password' : 'off'" />
              <el-input v-model="entry.description" placeholder="说明" aria-label="申请参数说明" />
              <el-button v-if="entries.length > 1" link type="danger" @click="entries.splice(index, 1)">移除</el-button>
            </div>
            <div class="request-editor-actions">
              <el-button class="request-add-entry" @click="addEntry">再添加一项</el-button>
              <el-button @click="cancelEditor">取消</el-button>
              <el-button native-type="submit" type="primary" :loading="busy" :disabled="!dirty">保存</el-button>
            </div>
          </el-form>
        </section>
      </template>
    </EnvironmentCatalog>
    <EnvironmentConfigCopyDialog v-model="copyDialogOpen" :environment-id="environmentId" view="request" @copied="load(true); directory?.reload()" />
  </div>
</template>

<style scoped>
.init-heading h2 { margin: 0; font-size: 18px; }
.init-heading p { margin: 4px 0 0; color: var(--hi-text-2); font-size: 13px; }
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
  .request-entry { grid-template-columns: 1fr auto; }
  .request-entry > .el-input:nth-of-type(n + 2) { grid-column: 1 / -1; }
  .request-entry > .el-button { justify-self: start; }
}
</style>
