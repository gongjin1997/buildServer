<script setup lang="ts">
import type { RenderManifestResult, WorkloadTemplateVersion } from '@/api/generated'
import { computed, ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import ReleasePlanPreview from './ReleasePlanPreview.vue'
import type { LegacyFields } from '@/api/legacy'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import ServiceConfigArtifact from './ServiceConfigArtifact.vue'
import ImageOnlyPreview from './ImageOnlyPreview.vue'
import WorkloadTemplatePicker from './WorkloadTemplatePicker.vue'
import WorkloadObjectConditions from './WorkloadObjectConditions.vue'

const props = defineProps<{ environmentId: number; unit: LegacyFields }>()
const base = computed(() => '/api/environments/' + props.environmentId + '/units/' + props.unit.id)
const current = shallowRef<LegacyFields>()
const loading = shallowRef(false)
const busy = shallowRef(false)
const error = shallowRef('')
const updated = shallowRef(0)
const selected = shallowRef('')
const dryImage = shallowRef('')
const dryResult = shallowRef('')
const dryReport = shallowRef<LegacyFields>()
const candidate = ref<LegacyFields>({ template_version_id: undefined, parameters: {} })
const { clean, dirty, allowed } = useDraft(candidate)
const parameterDefs = shallowRef<LegacyFields[]>([])
const upgrade = shallowRef<LegacyFields>()
const upgradeOpen = shallowRef(false)
const currentResources = computed<LegacyFields[]>(() => {
  const currentRows: LegacyFields[] = current.value?.resources || []
  if (!upgrade.value) return currentRows
  if (!upgrade.value.ready) return []
  const before = new Map(currentRows.filter((row) => row.yaml).map((row) => [objectKey(row), row]))
  const next = (upgrade.value.resources || []).filter((row: LegacyFields) => row.yaml).map((row: LegacyFields) => {
    const key = objectKey(row)
    const previous = before.get(key)
    before.delete(key)
    return { ...row, change: previous ? previous.yaml === row.yaml ? 'unchanged' : 'changed' : 'added', previous_yaml: previous?.yaml }
  })
  return [...next, ...Array.from(before.values(), (row) => ({ ...row, change: 'removed', yaml: '', previous_yaml: row.yaml }))]
})
const active = computed(() => currentResources.value.find((row) => objectKey(row) === selected.value) || currentResources.value[0])
const writable = computed(() => !!(current.value?.permissions || props.unit.permissions)?.['service.config'])
const canValidate = computed(() => writable.value && current.value?.can_validate !== false && current.value?.ready)
const changeLabel: Record<string, string> = { added: '新增', changed: '有变更', unchanged: '未变更', removed: '移除' }
function objectKey(row: LegacyFields) { return [row.namespace, row.kind, row.name].join('/') }
// A missing value is filled in on the unit's own configuration view.
function gapLink(gap: LegacyFields) {
  const view = gap.secret ? 'sensitive' : 'unit'
  return { path: '/environments/' + props.environmentId + '/services/' + props.unit.id,
    query: { tab: 'config', sub: gap.secret ? 'sensitive' : 'values', ['system_' + view + '_key']: gap.key, artifact_key: gap.key } }
}

watch([base, updated], async ([path], _, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  loading.value = true
  error.value = ''
  dryResult.value = ''
  dryReport.value = undefined
  try {
    const result = await api.get<LegacyFields>(path + '/manifest', {}, controller.signal)
    if (!controller.signal.aborted) {
      current.value = result
      if (!dryImage.value && !result.placeholder) dryImage.value = result.image || ''
    }
  } catch (reason) {
    if (!controller.signal.aborted) error.value = errorMessage(reason, '加载对象预览失败')
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })
watch(candidate, () => { upgrade.value = undefined }, { deep: true })
// Units that predate templates keep the layout they were created with; it is not a template one can choose.
const legacyLayout = computed(() => current.value?.template?.builtin_key === 'erp')
const templateLabel = computed(() => legacyLayout.value ? '原有布局' : current.value?.template?.name)
// Opens with the unit's template and parameters, so the same dialog adjusts parameters or switches templates.
async function openUpgrade() {
  upgradeOpen.value = true
  upgrade.value = undefined
  candidate.value = { template_version_id: undefined, parameters: {} }
  parameterDefs.value = []
  const template = current.value?.template
  if (template?.template_id && current.value?.template_version_id && !legacyLayout.value) {
    try {
      const version = await api.get<WorkloadTemplateVersion>('/api/workload-templates/' + template.template_id + '/versions/' + current.value.template_version_id)
      candidate.value = { template_version_id: version.id, parameters: {} }
      selectVersion(version)
    } catch (reason) {
      error.value = errorMessage(reason, '读取当前模板失败')
    }
  }
  clean()
}
async function cancelUpgrade() {
  if (dirty.value && !(await allowed())) return
  upgradeOpen.value = false
  upgrade.value = undefined
  clean()
}
function selectVersion(version?: LegacyFields) {
  parameterDefs.value = version?.definition?.parameters || []
  candidate.value.parameters = Object.fromEntries(parameterDefs.value.flatMap((parameter) => {
    const old = current.value?.parameters?.[parameter.name]
    return ['string', 'number', 'boolean'].includes(typeof old) ? [[parameter.name, old]] : []
  }))
}
const hasOverride = (name: string) => Object.prototype.hasOwnProperty.call(candidate.value.parameters, name)
const parameterValue = (name: string) => hasOverride(name) ? candidate.value.parameters[name] : undefined
function updateParam(definition: LegacyFields, value: string | boolean | number | undefined) {
  if (value == null || (definition.type !== 'string' && value === '')) delete candidate.value.parameters[definition.name]
  else candidate.value.parameters = { ...candidate.value.parameters, [definition.name]: definition.type === 'integer' ? Number(value) : value }
}
async function preview() {
  if (!candidate.value.template_version_id || !current.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    upgrade.value = await api.post<LegacyFields>(base.value + '/workload-template/preview', {
      template_version_id: candidate.value.template_version_id, parameters: candidate.value.parameters, base_version: current.value.version,
    })
  } catch (reason) {
    error.value = errorMessage(reason, '预览模板变更失败')
  } finally {
    busy.value = false
  }
}
async function apply() {
  if (!upgrade.value?.ready || !upgrade.value.preview_token || !current.value || busy.value) return
  if (!await confirmAction('应用模板？', '部署单元将按此模板的最新发布渲染。可在发布影响中核对后发起发布。')) return
  busy.value = true
  error.value = ''
  try {
    await api.put(base.value + '/workload-template', {
      template_version_id: candidate.value.template_version_id, parameters: candidate.value.parameters,
      base_version: current.value.version, preview_token: upgrade.value.preview_token,
    })
    upgradeOpen.value = false
    upgrade.value = undefined
    clean()
    updated.value++
    ElMessage.success('模板已应用')
  } catch (reason) {
    error.value = errorMessage(reason, '应用模板失败')
  } finally {
    busy.value = false
  }
}
async function validateOnCluster() {
  if (busy.value || !canValidate.value || !dryImage.value.trim()) return
  busy.value = true
  error.value = ''
  dryResult.value = ''
  dryReport.value = undefined
  try {
    const result = await api.post<RenderManifestResult>('/api/services/' + props.unit.id + '/render', { dry_run: true, image: dryImage.value.trim() })
    dryReport.value = result
    dryResult.value = result.validated ? '集群预检通过' : result.message || '集群预检未通过'
  } catch (reason) {
    error.value = errorMessage(reason, '集群预检失败')
  } finally {
    busy.value = false
  }
}
function download() {
  const documents = currentResources.value.filter((row) => row.yaml && row.change !== 'removed')
  if (!documents.length) return
  const text = '# SWR 脱敏预览。以平台发布计划为准。\n' + documents.map((row) => row.yaml.trimEnd()).join('\n---\n') + '\n'
  const url = URL.createObjectURL(new Blob([text], { type: 'application/yaml' }))
  const link = document.createElement('a')
  link.href = url
  link.download = 'deployment-unit-' + props.unit.id + '-preview.yaml'
  document.body.append(link)
  try { link.click() } finally { link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000) }
}
</script>

<template>
  <section class="hi-card stack" v-loading="loading">
    <div class="panel-heading">
      <h2>对象预览</h2>
      <div class="table-actions">
        <el-button v-if="currentResources.some((row) => row.yaml && row.change !== 'removed')" @click="download">下载预览 YAML</el-button>
        <el-button v-if="current && current.mode !== 'image_only' && writable && !upgradeOpen" @click="openUpgrade">模板与参数</el-button>
      </div>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button v-if="!current" link type="primary" @click="updated++">重试</el-button>
    </el-alert>
    <ImageOnlyPreview v-if="current?.mode === 'image_only'" :key="unit.id" :unit="unit" :manifest="current" />
    <template v-else-if="current">
      <ServiceConfigArtifact compact :service-id="unit.id" @saved="updated++"/>
      <div class="manifest-meta">
        <span v-if="current.namespace">{{ current.cluster ? current.cluster + ' / ' : '' }}{{ current.namespace }}</span>
        <span v-if="templateLabel">模板 {{ templateLabel }}</span>
        <span v-if="current.image">{{ current.placeholder ? '占位镜像' : '镜像' }} <code>{{ current.image }}</code></span>
      </div>
      <el-alert v-if="current.render_error" title="对象渲染失败" type="error" :closable="false" show-icon>{{ current.render_error }}</el-alert>
      <el-alert v-else-if="current.ready === false && current.missing?.length" title="发布前需补齐配置" type="warning" :closable="false" show-icon>
        <p v-if="current.missing.filter((s:string)=>!s.startsWith('制品引用 · ')).length">{{current.missing.filter((s:string)=>!s.startsWith('制品引用 · ')).join('、')}}</p>
        <div class="gap-links"><RouterLink v-for="gap in current.missing_fields" :key="gap.key" :to="gapLink(gap)">{{gap.key}}</RouterLink></div>
      </el-alert>
      <div v-if="upgradeOpen" class="stack upgrade">
        <h3>模板与参数</h3>
        <p class="field-help">部署单元始终按所选模板的最新发布渲染。<template v-if="legacyLayout">当前为创建时的原有布局，选择模板后改由模板生成对象。</template></p>
        <WorkloadTemplatePicker v-model="candidate.template_version_id" :environment-id="environmentId" :disabled="busy" @change="selectVersion" />
        <el-form v-if="parameterDefs.length" label-position="top" class="parameter-grid">
          <el-form-item v-for="p in parameterDefs" :key="p.name" :label="p.name">
            <div class="parameter-control">
              <el-select v-if="p.type === 'boolean'" :model-value="parameterValue(p.name)" :aria-label="p.name" clearable
                :disabled="busy" placeholder="沿用配置来源" @update:model-value="updateParam(p, $event)">
                <el-option :value="true" label="是" /><el-option :value="false" label="否" />
              </el-select>
              <el-input-number v-else-if="p.type === 'integer'" :model-value="parameterValue(p.name)" :aria-label="p.name"
                :disabled="busy" :controls="false" @update:model-value="updateParam(p, $event)" />
              <el-input v-else :model-value="parameterValue(p.name)" :aria-label="p.name" :disabled="busy"
                :placeholder="hasOverride(p.name) ? '空字符串' : p.source || '沿用配置来源'" @update:model-value="updateParam(p, $event)" />
              <el-button v-if="hasOverride(p.name)" link type="primary" :aria-label="p.name + ' 恢复来源值'" :disabled="busy"
                @click="updateParam(p, undefined)">恢复来源值</el-button>
              <el-button v-else-if="p.type === 'string'" link type="primary" :aria-label="p.name + ' 设为空字符串'" :disabled="busy"
                @click="updateParam(p, '')">设为空字符串</el-button>
            </div>
          </el-form-item>
        </el-form>
        <el-alert v-if="upgrade && !upgrade.ready && upgrade.missing?.length" type="warning" :title="upgrade.missing.join('、')" :closable="false" />
        <div class="table-actions">
          <el-button @click="cancelUpgrade">取消</el-button>
          <el-button :disabled="!dirty" :loading="busy" @click="preview">预览变更</el-button>
          <el-button v-if="upgrade?.preview_token" type="primary" :disabled="!upgrade.ready" :loading="busy" @click="apply">应用</el-button>
        </div>
      </div>
      <div v-else-if="canValidate" class="filter-bar">
        <el-input v-model="dryImage" aria-label="预检镜像" placeholder="用于集群预检的镜像地址" />
        <el-button :disabled="!dryImage.trim()" :loading="busy" @click="validateOnCluster">集群预检</el-button>
        <el-tag v-if="dryResult" :type="dryReport?.validated ? 'success' : 'danger'" effect="light" role="status">{{ dryResult }}</el-tag>
      </div>
      <ReleasePlanPreview v-if="dryReport || current.dependencies?.length" :plan="{ resources: [], dependencies: dryReport?.dependencies || current.dependencies, diagnostics: dryReport?.diagnostics }" />
      <WorkloadObjectConditions :items="(upgrade || current).object_conditions" />
      <div v-if="currentResources.length" class="manifest-objects">
        <nav aria-label="Kubernetes 对象" class="object-list">
          <button v-for="row in currentResources" :key="objectKey(row)" type="button"
            :aria-current="active === row ? 'true' : undefined" @click="selected = objectKey(row)">
            <span>{{ row.kind }} / {{ row.name }}</span>
            <small v-if="row.change">{{ changeLabel[row.change] || row.change }}</small>
          </button>
        </nav>
        <div v-if="active" class="stack object-detail">
          <h3>{{ active.kind }} / {{ active.name }}</h3>
          <pre class="code">{{ active.yaml || '此对象将移除' }}</pre>
          <details v-if="active.previous_yaml && ['changed','removed'].includes(active.change)">
            <summary>{{ upgrade ? '切换前的 YAML' : '上次成功发布的 YAML' }}</summary><pre class="code">{{ active.previous_yaml }}</pre>
          </details>
          <details v-if="active.sources?.length">
            <summary>字段来源</summary>
            <dl class="object-sources"><div v-for="x in active.sources" :key="String(x.path) + '/' + x.key">
              <dt>{{ x.path }}<template v-if="x.key"> · {{ x.key }}</template></dt>
              <dd>{{ x.source }}</dd>
            </div></dl>
          </details>
        </div>
      </div>
      <p v-else-if="current.ready" class="muted">当前模板未生成对象。</p>
    </template>
  </section>
</template>

<style scoped>
.gap-links{display:flex;flex-wrap:wrap;gap:6px 14px;max-height:9rem;overflow:auto}.gap-links a{overflow-wrap:anywhere}
.manifest-meta,.object-sources > div { display: flex; flex-wrap: wrap; gap: 8px 18px; }
.manifest-meta,.object-detail,.object-sources dd { min-width: 0; overflow-wrap: anywhere; }
.filter-bar > .el-input { width: min(100%, 440px); }
.manifest-objects { display: grid; grid-template-columns: minmax(180px, 28%) minmax(0, 1fr); gap: var(--hi-gap); }
.object-list { display: grid; align-content: start; gap: 4px; }
.object-list button { display: grid; gap: 3px; border: 0; text-align: start; padding: 8px; background: var(--hi-bg-soft); color: var(--hi-text-1); border-radius: 4px; cursor: pointer; overflow-wrap: anywhere; }
.object-list button[aria-current='true'] { background: var(--hi-sider-active-bg); color: var(--el-color-primary); }
.object-detail h3,.upgrade h3 { margin: 0; }
.object-detail pre { max-height: 40vh; overflow: auto; margin: 0; }
.object-sources dd { color: var(--hi-text-2); margin: 0; }
.upgrade { border: 1px solid var(--hi-border-light); padding: 12px; border-radius: 6px; }
.parameter-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 8px; }
.parameter-control { display: grid; justify-items: start; width: 100%; gap: 4px; }
@media (max-width: 767px) { .manifest-objects { grid-template-columns: 1fr; } .object-list { max-height: 220px; overflow: auto; } }
</style>
