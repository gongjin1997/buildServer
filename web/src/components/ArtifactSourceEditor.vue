<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Document, Lock, Upload, View } from '@element-plus/icons-vue'
import { api, request } from '@/api/http'
import type { ArtifactEditor, ConfigArtifactInfo } from '@/api/generated'
import { useDraft } from '@/composables/workflow'
import CodeTextarea from './CodeTextarea.vue'

// Edits an application configuration artifact's two properties files: the platform template (no ids), an
// application's draft (appId; publishing makes it the artifact the application's units follow) or a deployment
// unit's own copy (serviceId; saving it is the unit's configuration from then on).
type Group = 'config_global' | 'config_secret'
type Change = { text: string; bytes?: Uint8Array }
const props = defineProps<{ appId?: number; serviceId?: number }>()
const emit = defineEmits<{ registered: [edition: ConfigArtifactInfo]; saved: [] }>()
const mode = computed(() => props.serviceId ? 'unit' : props.appId ? 'app' : 'platform')
const endpoint = computed(() => props.serviceId ? '/api/services/' + props.serviceId + '/config-artifact-draft'
  : props.appId ? '/api/apps/' + props.appId + '/config-artifact-draft' : '/api/config-artifact-template')
const current = shallowRef<ArtifactEditor>()
const source = ref('')
const group = ref<Group>('config_global')
const changes = shallowRef<Partial<Record<Group, Change | null>>>({})
const error = ref(''), loading = ref(false), busy = ref(false)
const input = ref<HTMLInputElement>(), heading = ref<HTMLElement>()
const files: Record<Group, { name: string; title: string }> = {
  config_global: { name: 'application-global.properties', title: '普通配置' },
  config_secret: { name: 'application-secret.properties', title: '敏感配置' },
}
const maxFile = 512 * 1024
const revision = computed(() => ({ base_version: current.value?.version, template_version: current.value?.template_version }))
const changed = computed(() => Object.keys(changes.value).length > 0)
const { clean, allowed } = useDraft(changes, { canNavigate: () => !busy.value, watchQuery: key => key === 'tab' })
const selectedFile = computed(() => current.value?.files[group.value])
const selectedText = computed(() => {
  const edit = changes.value[group.value]
  return edit === undefined ? selectedFile.value?.text : edit?.text
})
function present(k: Group) {
  return Object.prototype.hasOwnProperty.call(changes.value, k) ? changes.value[k] !== null : Boolean(current.value?.files[k])
}
function lineCount(k: Group) {
  const edit = changes.value[k]
  if (edit === null) return undefined
  if (edit) return edit.text.split('\n').filter((line) => /^\s*[^#!\s]/.test(line)).length
  return current.value?.files[k]?.count
}
const hasFiles = computed(() => present('config_global') || present('config_secret'))
const savable = computed(() => hasFiles.value && (changed.value || !!source.value || (mode.value === 'app' && current.value?.version === 0)))
const title = computed(() => ({ unit: '服务专属配置', app: '应用配置制品', platform: '应用配置制品模板' })[mode.value])
const description = computed(() => ({
  unit: '保存后此部署单元使用自己的配置，不再跟随应用发布的配置制品；可随时恢复跟随。',
  app: '先保存草稿，发布后跟随应用的部署单元在下次发布时使用新配置。',
  platform: '新应用的配置制品草稿从此模板开始。敏感配置请使用 ${环境密钥} 形式的引用。',
})[mode.value])
const status = computed(() => {
  if (changed.value) return '有未保存的修改'
  if (source.value) return '已载入「' + (current.value?.origin || '来源') + '」，保存后生效'
  return current.value?.origin ? '当前内容：' + current.value.origin : ''
})
const address = (action = '') => endpoint.value + action + (source.value ? '?source=' + encodeURIComponent(source.value) : '')
let controller: AbortController | undefined
onScopeDispose(() => controller?.abort())
async function load(from = '') {
  controller?.abort()
  const active = new AbortController()
  controller = active
  loading.value = true
  error.value = ''
  current.value = undefined
  source.value = from
  changes.value = {}; clean()
  try {
    const result = await request<ArtifactEditor>(address(), { signal: active.signal })
    if (!active.signal.aborted) {
      current.value = result
      group.value = result.files.config_global || !result.files.config_secret ? 'config_global' : 'config_secret'
    }
  } catch (e) { if (!active.signal.aborted) error.value = e instanceof Error ? e.message : '读取文件失败' }
  finally { if (!active.signal.aborted) loading.value = false }
}
async function openSource(from = '') {
  if (busy.value || !await allowed()) return
  await load(from)
  await nextTick()
  heading.value?.focus({ preventScroll: true })
  heading.value?.scrollIntoView({ block: 'nearest' })
}
defineExpose({ openSource, reload: () => openSource(source.value), allowed })
watch(endpoint, () => load(), { immediate: true })

function binary(bytes: Uint8Array) {
  const slices: string[] = []
  for (let start = 0; start < bytes.length; start += 16384) slices.push(String.fromCharCode(...bytes.subarray(start, start + 16384)))
  return slices.join('')
}
function replaceText(text: string) {
  changes.value = { ...changes.value, [group.value]: { text } }
}
async function picked(event: Event) {
  const field = event.target as HTMLInputElement
  const picked = Array.from(field.files || [])
  field.value = ''
  if (busy.value || !picked.length) return
  const url = endpoint.value
  busy.value = true; error.value = ''
  try {
    const updates: Partial<Record<Group, Change>> = {}
    for (const file of picked) {
      if (!file.name.toLowerCase().endsWith('.properties') || file.size > maxFile) throw Error('请选择不超过 512 KiB 的 .properties 文件')
      const kind = (Object.keys(files) as Group[]).find(k => files[k].name === file.name.toLowerCase()) || (picked.length === 1 ? group.value : undefined)
      if (!kind || updates[kind]) throw Error('批量上传时请分别使用两份标准文件名，每种类型选择一份')
      const bytes = new Uint8Array(await file.arrayBuffer())
      let text: string
      try { text = new TextDecoder('utf-8', { fatal: true }).decode(bytes) } catch { text = binary(bytes) }
      updates[kind] = { text, bytes }
    }
    if (url !== endpoint.value) return
    changes.value = { ...changes.value, ...updates }
    group.value = (Object.keys(updates) as Group[])[0]!
  } catch (e) { if (url === endpoint.value) error.value = String(e instanceof Error ? e.message : e) }
  finally { busy.value = false }
}
async function reveal() {
  if (busy.value || !current.value?.can_reveal) return
  busy.value = true; error.value = ''
  const url = address('/reveal')
  try {
    const result = await api.post<ArtifactEditor>(url, revision.value)
    if (url === address('/reveal')) current.value = result
  } catch (e) { error.value = e instanceof Error ? e.message : '读取原文失败' }
  finally { busy.value = false }
}
function changedFiles() {
  const out: Partial<Record<Group, string | null>> = {}
  for (const k of Object.keys(changes.value) as Group[]) {
    const change = changes.value[k]
    if (change === null) out[k] = null
    else if (change) {
      const bytes = change.bytes || new TextEncoder().encode(change.text)
      if (bytes.length > maxFile) throw Error(files[k].name + ' 超过 512 KiB')
      out[k] = btoa(binary(bytes))
    }
  }
  return out
}
// publish: save pending edits as the application's draft, then publish it.
async function save(publish = false) {
  if (busy.value || !current.value || !hasFiles.value) return
  busy.value = true; error.value = ''
  const url = endpoint.value
  try {
    if (savable.value) {
      const result = await api.put<ArtifactEditor>(address(), { ...revision.value, files: changedFiles() })
      if (url !== endpoint.value) return
      current.value = result; source.value = ''; changes.value = {}; clean()
    }
    if (publish) {
      const edition = await api.post<ConfigArtifactInfo>(url + '/publish', revision.value)
      if (url !== endpoint.value) return
      emit('registered', edition)
      ElMessage.success('已发布应用配置制品')
    } else {
      emit('saved')
      ElMessage.success({ unit: '已保存服务专属配置', app: '应用草稿已保存', platform: '模板已保存' }[mode.value])
    }
  } catch (e) { if (url === endpoint.value) error.value = e instanceof Error ? e.message : '保存失败' }
  finally { busy.value = false }
}
</script>

<template>
  <section class="artifact-editor" :aria-label="title" v-loading="loading">
    <header class="artifact-editor-head">
      <div class="artifact-editor-title">
        <h2 ref="heading" tabindex="-1">{{ title }}</h2>
        <p>{{ description }}</p>
      </div>
      <div class="artifact-editor-sources">
        <template v-if="mode === 'unit'">
          <el-button :disabled="busy" @click="openSource('app')">载入应用配置</el-button>
          <el-button :disabled="busy" @click="openSource('template')">载入平台模板</el-button>
        </template>
        <el-button v-else-if="mode === 'app' && current && current.version > 0" :disabled="busy" @click="openSource('template')">从平台模板重新开始</el-button>
      </div>
    </header>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon><el-button link @click="openSource(source)">重新载入</el-button></el-alert>
    <template v-if="current">
      <div class="artifact-workbench">
        <nav class="artifact-files" aria-label="配置文件">
          <button v-for="(file, key) in files" :key="key" type="button" class="artifact-file" :title="file.name" :aria-current="group === key ? 'true' : undefined" @click="group = key">
            <el-icon><Lock v-if="key === 'config_secret'" /><Document v-else /></el-icon>
            <span><strong>{{ file.title }}</strong><small>{{ file.name }}</small></span>
            <em v-if="present(key)">{{ lineCount(key) ?? '—' }} 项</em><em v-else class="absent">未包含</em>
          </button>
          <input ref="input" type="file" accept=".properties" multiple hidden aria-label="选择 properties 文件" @change="picked">
          <el-button class="artifact-upload" :icon="Upload" :disabled="busy" @click="input?.click()">上传 properties</el-button>
        </nav>
        <div class="artifact-source">
          <div class="artifact-source-bar">
            <code>{{ files[group].name }}</code>
            <span v-if="changes[group] !== undefined" class="artifact-dirty">已修改</span>
            <el-button v-if="present(group)" link type="danger" :disabled="busy" @click="changes = { ...changes, [group]: null }">移除此文件</el-button>
          </div>
          <CodeTextarea v-if="present(group) && selectedText != null" class="artifact-code" :model-value="selectedText" :label="files[group].name"
            :disabled="busy" @update:model-value="replaceText" />
          <div v-else class="artifact-placeholder">
            <el-icon :size="28"><Lock v-if="present(group)" /><Document v-else /></el-icon>
            <p>{{ present(group) ? '文件包含敏感配置，内容已隐藏。' : '当前内容未包含此文件。' }}</p>
            <div>
              <el-button v-if="present(group) && current.can_reveal" :icon="View" :disabled="busy" @click="reveal">查看原文</el-button>
              <el-button :disabled="busy" @click="replaceText('')">{{ present(group) ? '重新填写' : '添加此文件' }}</el-button>
            </div>
          </div>
        </div>
      </div>
      <footer class="artifact-actions">
        <span class="artifact-status" :class="{ pending: changed || source }" aria-live="polite">{{ status }}</span>
        <div>
          <template v-if="mode === 'app'">
            <el-button :disabled="busy || !savable" @click="save(false)">保存草稿</el-button>
            <el-button type="primary" :loading="busy" :disabled="!hasFiles" @click="save(true)">发布</el-button>
          </template>
          <el-button v-else type="primary" :loading="busy" :disabled="!savable" @click="save(false)">{{ mode === 'unit' ? '保存服务配置' : '保存模板' }}</el-button>
        </div>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.artifact-editor { display: grid; gap: 14px; min-width: 0; padding: 18px 20px; border: 1px solid var(--hi-border); border-radius: var(--hi-radius); background: var(--hi-bg-card); }
.artifact-editor-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px 20px; flex-wrap: wrap; }
.artifact-editor-title { min-width: 0; flex: 1 1 320px; }
.artifact-editor-title h2 { margin: 0; font-size: 17px; }
.artifact-editor-title p { margin: 4px 0 0; color: var(--hi-text-2); font-size: 13px; }
.artifact-editor-sources { display: flex; gap: 8px; flex-wrap: wrap; }
.artifact-workbench { display: grid; grid-template-columns: minmax(200px, 240px) minmax(0, 1fr); gap: 14px; min-height: 0; }
.artifact-files { display: grid; align-content: start; gap: 6px; }
.artifact-file {
  display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: center; gap: 10px; width: 100%;
  padding: 10px 12px; border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius-sm);
  background: var(--hi-bg-soft); color: var(--hi-text-1); text-align: start; cursor: pointer;
}
.artifact-file[aria-current='true'] { border-color: var(--el-color-primary-light-5); background: var(--hi-sider-active-bg); color: var(--el-color-primary); }
.artifact-file span { display: grid; min-width: 0; }
.artifact-file small { color: var(--hi-text-3); font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.artifact-file em { font-style: normal; font-size: 12px; color: var(--hi-text-2); white-space: nowrap; }
.artifact-file em.absent { color: var(--hi-text-3); }
.artifact-upload { justify-self: start; margin-top: 4px; }
.artifact-source { display: grid; grid-template-rows: auto minmax(0, 1fr); gap: 8px; min-width: 0; }
.artifact-source-bar { display: flex; align-items: center; gap: 10px; min-height: 24px; }
.artifact-source-bar code { font-size: 13px; overflow-wrap: anywhere; }
.artifact-source-bar .el-button { margin-left: auto; }
.artifact-dirty { padding: 1px 8px; border-radius: 10px; background: var(--el-color-warning-light-9); color: var(--el-color-warning-dark-2); font-size: 12px; }
.artifact-code { height: clamp(280px, 52vh, 560px); }
.artifact-placeholder {
  display: grid; justify-items: center; align-content: center; gap: 10px; height: clamp(220px, 40vh, 420px); padding: 20px;
  border: 1px dashed var(--hi-border); border-radius: var(--hi-radius-sm); color: var(--hi-text-2); text-align: center;
}
.artifact-placeholder p { margin: 0; }
.artifact-actions { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding-top: 12px; border-top: 1px solid var(--hi-border-light); }
.artifact-actions > div { display: flex; gap: 8px; margin-left: auto; }
.artifact-status { color: var(--hi-text-3); font-size: 13px; }
.artifact-status.pending { color: var(--el-color-warning-dark-2); }
@media (max-width: 760px) {
  .artifact-editor { padding: 14px; }
  .artifact-workbench { grid-template-columns: 1fr; }
  .artifact-files { grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); }
}
</style>
