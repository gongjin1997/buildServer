<script setup lang="ts">
import type { ArtifactSelection, ConfigArtifactInfo } from '@/api/generated'
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage, formatValue } from '@/domain/format'
import ListPager from './ListPager.vue'
import EditorDialog from './EditorDialog.vue'
import ArtifactSourceEditor from './ArtifactSourceEditor.vue'

// The configuration artifact a deployment unit uses: the one its application published last, or the unit's own
// copy, adjusted from it. compact shows the summary line only (on the unit's object preview).
const props = defineProps<{ serviceId: number; compact?: boolean }>()
const emit = defineEmits<{ saved: [] }>()
const endpoint = computed(() => '/api/services/' + props.serviceId + '/config-artifact')
const state = ref<ArtifactSelection>()
const busy = ref(false), error = ref(''), reload = ref(0)
const editorOpen = ref(false), sourcesOpen = ref(false)
const editor = ref<InstanceType<typeof ArtifactSourceEditor>>()
const sources = ref<Record<string, string>>({}), filter = ref(''), page = ref(1), pageSize = ref(10)
const { clean, allowed } = useDraft(sources)
const own = computed(() => state.value?.mode === 'own')
const references = computed<string[]>(() => (state.value?.artifact?.manifest?.ordinary_refs || [])
  .filter((key) => key.toLowerCase().includes(filter.value.trim().toLowerCase())))
const visible = computed(() => references.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const summary = computed(() => {
  const value = state.value
  if (!value) return ''
  if (own.value) return value.artifact ? formatValue('created_at', value.artifact.created_at) + ' 保存' : '不使用配置制品'
  return value.artifact ? '使用应用 ' + formatValue('created_at', value.artifact.created_at) + ' 发布的配置制品' : '应用尚未发布配置制品，使用通用配置'
})
// The application published after the unit took its own copy (artifact ids grow with time).
const behind = computed(() => own.value && !!state.value?.app_artifact && state.value.app_artifact.id > (state.value.artifact?.id ?? 0))
watch(filter, () => { page.value = 1 })
watch([endpoint, reload], async ([url], _, cleanup) => {
  const c = new AbortController(); cleanup(() => c.abort()); error.value = ''
  try { const result = await api.get<ArtifactSelection>(url, {}, c.signal); if (!c.signal.aborted) state.value = result }
  catch (reason) { if (!c.signal.aborted) error.value = errorMessage(reason, '加载服务配置制品失败') }
}, { immediate: true })
function counts(row?: ConfigArtifactInfo | null) {
  return row ? '普通 ' + row.manifest.global_count + ' 项 · 敏感 ' + row.manifest.secret_count + ' 项' : ''
}
async function change(body: Record<string, unknown>, message: string) {
  if (busy.value || !state.value) return false
  const url = endpoint.value
  busy.value = true; error.value = ''
  try {
    const result = await api.put<ArtifactSelection>(url, { base_version: state.value.base_version, ...body })
    if (url !== endpoint.value) return false
    state.value = result; ElMessage.success(message); emit('saved')
    return true
  } catch (reason) { if (url === endpoint.value) error.value = errorMessage(reason, '保存服务配置制品失败'); return false }
  finally { busy.value = false }
}
async function follow() {
  if (!await confirmAction('恢复跟随应用？', '此部署单元将改用应用最新发布的配置制品，服务专属配置保留在历史中，可再次恢复。')) return
  await change({ mode: 'follow' }, '已恢复跟随应用')
}
async function restore(row: ConfigArtifactInfo) {
  if (!await confirmAction('恢复此内容？', '此部署单元将使用 ' + formatValue('created_at', row.created_at) + ' 保存的服务专属配置。')) return
  await change({ config_artifact_version_id: row.id }, '已恢复服务专属配置')
}
function openSources() {
  sources.value = { ...state.value?.runtime_sources }; filter.value = ''; page.value = 1; clean(); sourcesOpen.value = true
}
function setSource(key: string, value: string) { if (value) sources.value[key] = value; else delete sources.value[key] }
async function saveSources() {
  if (await change({ runtime_sources: sources.value }, '已保存运行期来源')) { clean(); sourcesOpen.value = false }
}
async function closeEditor() { return !editor.value || await editor.value.allowed() }
function edited() { editorOpen.value = false; reload.value++; emit('saved') }
</script>
<template>
  <section class="unit-artifact" :class="{ compact }">
    <div class="unit-artifact-head">
      <div class="unit-artifact-state">
        <strong>配置制品</strong>
        <el-tag v-if="state" :type="own ? 'warning' : 'success'" effect="light" size="small">{{ own ? '服务专属' : '跟随应用' }}</el-tag>
        <span class="muted">{{ summary }}</span>
        <span v-if="state?.artifact && !compact" class="muted">{{ counts(state.artifact) }}</span>
      </div>
      <div v-if="state?.can_edit" class="unit-artifact-actions">
        <el-button :disabled="busy" @click="editorOpen = true">{{ own ? '编辑服务配置' : '为此单元微调' }}</el-button>
        <el-button v-if="own" :disabled="busy" @click="follow">恢复跟随应用</el-button>
        <el-button v-if="!compact && state.artifact?.manifest.ordinary_refs.length" :disabled="busy" @click="openSources">运行期来源</el-button>
      </div>
    </div>
    <p v-if="behind && !compact" class="field-help">应用已发布更新的配置制品（{{ formatValue('created_at', state?.app_artifact?.created_at) }}），此单元仍使用自己的配置。</p>
    <el-alert v-if="error" type="error" :title="error" :closable="false"><el-button link @click="reload++">重试</el-button></el-alert>
    <details v-if="!compact && state?.history.length" class="unit-artifact-history">
      <summary>服务专属配置历史（{{ state.history.length }}）</summary>
      <ol>
        <li v-for="row in state.history" :key="row.id">
          <span>{{ formatValue('created_at', row.created_at) }}</span>
          <el-tag v-if="own && row.id === state.artifact?.id" size="small" effect="plain">使用中</el-tag>
          <span class="muted">{{ counts(row) }}</span>
          <el-button v-if="state.can_edit && !(own && row.id === state.artifact?.id)" link type="primary" :disabled="busy" @click="restore(row)">恢复此内容</el-button>
        </li>
      </ol>
    </details>
    <EditorDialog v-model="editorOpen" presentation="page" size="wide" :title="own ? '编辑服务专属配置' : '为此部署单元微调配置'"
      :can-save="false" cancel-text="关闭" :before-close="closeEditor">
      <ArtifactSourceEditor v-if="editorOpen" ref="editor" :service-id="serviceId" @saved="edited" />
    </EditorDialog>
    <EditorDialog v-model="sourcesOpen" title="运行期来源" :before-close="allowed" :busy="busy" :error="error" confirm-text="保存" @save="saveSources">
      <p class="field-help">默认由当前环境与绑定资源提供取值。由应用、镜像或外部配置中心提供的值，可在此标明来源。</p>
      <el-input v-model="filter" placeholder="搜索引用键" aria-label="搜索普通配置引用" clearable />
      <div v-for="key in visible" :key="key" class="ref-row"><code>{{ key }}</code>
        <el-select :model-value="sources[key] || ''" :aria-label="key + ' 取值来源'" @change="setSource(key, $event)">
          <el-option label="环境或绑定资源" value="" /><el-option label="应用运行期" value="app" /><el-option label="镜像内置" value="image" /><el-option label="外部配置中心" value="external" />
        </el-select></div>
      <ListPager v-model:page="page" v-model:size="pageSize" :page-sizes="[10, 20, 50]" :total="references.length" />
    </EditorDialog>
  </section>
</template>
<style scoped>
.unit-artifact { display: grid; gap: 10px; padding: 14px 16px; border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius-sm); background: var(--hi-bg-card); }
.unit-artifact.compact { padding: 10px 14px; }
.unit-artifact-head { display: flex; align-items: center; justify-content: space-between; gap: 10px 16px; flex-wrap: wrap; }
.unit-artifact-state { display: flex; align-items: center; gap: 8px 12px; flex-wrap: wrap; min-width: 0; }
.unit-artifact-actions { display: flex; gap: 8px; flex-wrap: wrap; }
.unit-artifact .field-help { margin: 0; }
.unit-artifact-history summary { cursor: pointer; color: var(--el-color-primary); font-size: 13px; }
.unit-artifact-history ol { display: grid; gap: 4px; margin: 8px 0 0; padding: 0; list-style: none; }
.unit-artifact-history li { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; padding: 6px 0; border-bottom: 1px solid var(--hi-border-light); }
.ref-row { display: grid; grid-template-columns: minmax(0, 1fr) 160px; gap: 12px; align-items: center; padding: 7px 0; border-bottom: 1px solid var(--el-border-color-lighter); }
.ref-row code { overflow-wrap: anywhere; }
@media (max-width: 550px) { .ref-row { grid-template-columns: minmax(0, 1fr) 118px; gap: 6px; } }
</style>
