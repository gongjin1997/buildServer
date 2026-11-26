<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api, request } from '@/api/http'
import type { ArtifactEditor, ConfigArtifactInfo } from '@/api/generated'
import { useDraft } from '@/composables/workflow'

type Group = 'config_global' | 'config_secret'
type Change = { text: string; bytes?: Uint8Array }
const props = defineProps<{ appId?: number }>()
const emit = defineEmits<{ registered: [edition: ConfigArtifactInfo] }>()
const endpoint = computed(() => props.appId ? '/api/apps/' + props.appId + '/config-artifact-draft' : '/api/config-artifact-template')
const current = shallowRef<ArtifactEditor>()
const source = ref('')
const group = ref<Group>('config_global')
const changes = shallowRef<Partial<Record<Group, Change | null>>>({})
const versionLabel = ref(''), error = ref(''), loading = ref(false), busy = ref(false)
const input = ref<HTMLInputElement>(), heading = ref<HTMLElement>()
const fileNames = { config_global: 'application-global.properties', config_secret: 'application-secret.properties' }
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
const hasFiles = computed(() => present('config_global') || present('config_secret'))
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
  versionLabel.value = ''
  try {
    const result = await request<ArtifactEditor>(address(), { signal: active.signal })
    if (!active.signal.aborted) {
      current.value = result
      group.value = result.files.config_global ? 'config_global' : 'config_secret'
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
defineExpose({ openSource, reload: () => openSource(source.value) })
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
      const kind = (Object.keys(fileNames) as Group[]).find(k => fileNames[k] === file.name.toLowerCase()) || (picked.length === 1 ? group.value : undefined)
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
async function save(register: boolean) {
  if (busy.value || !current.value || !hasFiles.value) return
  const label = versionLabel.value.trim()
  if (register && !/^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,99}$/.test(label)) {
    error.value = '请填写 1 至 100 位版本号，以英文字母或数字开头，可包含点、下划线、加号或连字符'
    return
  }
  busy.value = true; error.value = ''
  const url = endpoint.value
  try {
    if (!register || changed.value || source.value || current.value.version === 0) {
      const files: Partial<Record<Group, string | null>> = {}
      for (const k of Object.keys(changes.value) as Group[]) {
        const change = changes.value[k]
        if (change === null) files[k] = null
        else if (change) {
          const bytes = change.bytes || new TextEncoder().encode(change.text)
          if (bytes.length > maxFile) throw Error(fileNames[k] + ' 超过 512 KiB')
          files[k] = btoa(binary(bytes))
        }
      }
      const result = await api.put<ArtifactEditor>(address(), { ...revision.value, files })
      if (url !== endpoint.value) return
      current.value = result; source.value = ''; changes.value = {}; clean()
    }
    if (register) {
      const edition = await api.post<ConfigArtifactInfo>(url + '/publish', { ...revision.value, version: label })
      if (url !== endpoint.value) return
      versionLabel.value = ''
      emit('registered', edition)
      ElMessage.success('已登记配置制品 ' + edition.version)
    } else ElMessage.success(props.appId ? '应用草稿已保存' : '平台模板已保存')
  } catch (e) { if (url === endpoint.value) error.value = e instanceof Error ? e.message : '保存失败' }
  finally { busy.value = false }
}
</script>

<template>
  <section class="artifact-editor stack" :aria-label="appId ? '应用制品草稿' : 'ERP 应用配置制品模板'" v-loading="loading">
    <div class="panel-heading">
      <div><h2 ref="heading" tabindex="-1">{{ appId ? '应用制品草稿' : 'ERP 应用配置制品模板' }}</h2>
        <p v-if="current" class="field-help">{{ current.origin }}<template v-if="current.template_version"> · 标准 v{{ current.template_version }}</template><template v-if="appId && current.version"> · 草稿 v{{ current.version }}</template></p>
      </div>
      <el-button v-if="appId && current && current.version > 0" :disabled="busy" @click="openSource('template')">从平台模板派生</el-button>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon><el-button link @click="openSource(source)">重新载入</el-button></el-alert>
    <template v-if="current">
      <div class="artifact-file-tools">
        <el-radio-group v-model="group" aria-label="配置文件类型" :disabled="busy">
          <el-radio-button value="config_global">普通配置</el-radio-button><el-radio-button value="config_secret">敏感配置</el-radio-button>
        </el-radio-group>
        <input ref="input" type="file" accept=".properties" multiple hidden aria-label="选择 properties 文件" @change="picked">
        <el-button :disabled="busy" @click="input?.click()">上传 properties</el-button>
      </div>
      <div class="source-heading"><code>{{ fileNames[group] }}</code>
        <el-button v-if="present(group)" link :disabled="busy" @click="changes = { ...changes, [group]: null }">移除此文件</el-button>
      </div>
      <el-input v-if="present(group) && selectedText != null" type="textarea" resize="vertical" :rows="9" :disabled="busy" :model-value="selectedText" :aria-label="fileNames[group]" spellcheck="false" class="source-text" @update:model-value="replaceText" />
      <div v-else class="source-placeholder">
        <p>{{ present(group) ? '已保留原文件，其内容包含敏感配置。' : '当前草稿未包含此文件。' }}</p>
        <el-button v-if="present(group) && current.can_reveal" :disabled="busy" @click="reveal">查看原文</el-button>
        <el-button :disabled="busy" @click="replaceText('')">{{ present(group) ? '重新填写' : '添加文件' }}</el-button>
      </div>
      <div class="source-actions">
        <el-button :type="appId ? 'default' : 'primary'" :disabled="busy || !hasFiles || (!changed && !source && (current.version > 0 || !appId))" @click="save(false)">{{ appId ? '保存草稿' : '保存平台模板' }}</el-button>
        <form v-if="appId" @submit.prevent="save(true)">
          <label><span>制品版本</span><el-input v-model="versionLabel" aria-label="制品版本" placeholder="例如 1.0.0" maxlength="100" :disabled="busy" /></label>
          <el-button native-type="submit" type="primary" :disabled="!hasFiles || !versionLabel.trim()" :loading="busy">确认登记版本</el-button>
        </form>
      </div>
    </template>
  </section>
</template>
<style scoped>
.artifact-editor{min-width:0;padding:16px;border:1px solid var(--hi-border);border-radius:var(--hi-radius-sm);background:var(--el-bg-color)}
.artifact-editor h2{font-size:17px;margin:0}.artifact-editor .field-help{margin:4px 0 0}
.artifact-file-tools,.source-heading,.source-actions,.source-actions form,.source-actions label{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.artifact-file-tools,.source-heading,.source-actions{justify-content:space-between}.source-heading code{font-size:13px;overflow-wrap:anywhere}
.source-text :deep(textarea){font-family:var(--el-font-family-monospace,monospace);font-size:13px;line-height:1.65;padding:10px 12px}
.source-placeholder{padding:16px;border:1px dashed var(--hi-border);border-radius:4px}.source-placeholder p{margin:0 0 10px}
.source-actions form{margin-left:auto}.source-actions label{font-size:13px}.source-actions .el-input{width:150px}
@media(max-width:600px){.artifact-editor{padding:12px}.source-actions form{width:100%;margin:0}.source-actions label{flex:1;min-width:116px}.source-actions .el-input{width:100%}.source-actions form{align-items:flex-end}}
</style>
