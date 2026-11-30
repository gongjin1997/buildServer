<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { api, request } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { templateBases, type TemplateDefinition, type TemplateObject } from '@/domain/workload-template-meta'
import { errorMessage } from '@/domain/format'
import { useWorkspaceContext } from '@/composables/useWorkspace'
import WorkloadObjectConditions from './WorkloadObjectConditions.vue'

const props = defineProps<{
  edition: LegacyFields
  definition: TemplateDefinition
  environmentId?: number
  units?: LegacyFields[]
}>()
const workspace = useWorkspaceContext()
const tab = ref<'structure' | 'unit'>('structure')
const key = ref('')
const object = computed(() => props.definition.objects.find(o => o.key === key.value)
  || props.definition.objects.find(o => o.base === 'workload') || props.definition.objects[0])
const displayObjects = computed(() => [...props.definition.objects].sort((a,b) => Number(b.base === 'workload') - Number(a.base === 'workload')))
const structure = computed(() => props.edition.structure?.[object.value?.key || ''] || '')
function label(o: TemplateObject) {
  return o.base === 'custom' ? o.key : templateBases.find(b => b.value === o.base)?.label || o.key
}
function condition(o: TemplateObject) {
  if (o.when) return '生成条件 · ' + o.when
  if (o.enabled === false) return '此版本停用该对象'
  if (o.enabled === true) return '此版本启用该对象'
  if (o.base === 'files') return '根据配置制品、文件和证书挂载生成对应对象。'
  if (['hpa', 'ingress', 'service'].includes(o.base)) return '按部署单元的启用设置生成。'
  if (o.base === 'secret') return '敏感配置按引用生成，预览仅显示键名。'
  return ''
}

const chosenEnvironment = shallowRef<number>()
const env = computed(() => props.environmentId || chosenEnvironment.value)
const remoteUnits = shallowRef<LegacyFields[]>([])
const units = computed(() => props.environmentId ? (props.units || []) : remoteUnits.value)
const unit = shallowRef<number>()
const unitRecord = computed(() => units.value.find(v => v.id === unit.value))
const image = ref('')
const result = shallowRef<LegacyFields>()
const waiting = ref(false), finding = ref(false), error = ref('')
const retry = ref(0), reload = ref(0)
const activeResource = ref('')
const resources = computed<LegacyFields[]>(() => (result.value?.resources || []).filter((v: LegacyFields) => v.change !== 'removed'))
const resource = computed(() => resources.value.find(v => resourceKey(v) === activeResource.value)
  || resources.value.find(v => ['Deployment','DaemonSet'].includes(v.kind)) || resources.value[0])
const selectedImage = shallowRef('')
function resourceKey(v: LegacyFields) { return v.kind + '/' + v.name }
watch([() => workspace.data.value.environments, () => props.environmentId], ([items, fixed]) => {
  if (!fixed && items.length === 1 && !chosenEnvironment.value) chosenEnvironment.value = items[0]?.id
}, { immediate: true })
watch([env, tab, retry], async ([id, active], _, invalidate) => {
  remoteUnits.value = []
  unit.value = undefined
  image.value = ''
  selectedImage.value = ''
  error.value = ''
  finding.value = false
  if (!id || active !== 'unit' || props.environmentId) return
  const controller = new AbortController()
  invalidate(() => controller.abort())
  finding.value = true
  try {
    const data = await api.get<LegacyFields>('/api/environments/'+id+'/app-bindings', {}, controller.signal)
    if (!controller.signal.aborted) remoteUnits.value = data.units || []
  } catch (e) {
    if (!controller.signal.aborted) error.value = errorMessage(e, '加载部署单元失败')
  } finally { if (!controller.signal.aborted) finding.value = false }
}, { immediate: true })
watch([units, tab], ([items, active]) => {
  if (active !== 'unit') return
  if (!items.some(v => v.id === unit.value)) unit.value = items.length === 1 ? items[0]?.id : undefined
}, { immediate: true })
watch(unit, () => { image.value = ''; selectedImage.value = '' })
watch([env, unit, tab, selectedImage, reload, () => props.edition.id], async ([eid, uid, active], _, invalidate) => {
  result.value = undefined
  activeResource.value = ''
  waiting.value = false
  if (!eid || !uid || active !== 'unit') return
  const controller = new AbortController()
  invalidate(() => controller.abort())
  error.value = ''
  waiting.value = true
  try {
    const data = await request<LegacyFields>('/api/workload-templates/'+props.edition.template_id+'/versions/'+props.edition.id+'/preview',
      { method:'POST', data:{ environment_id:eid, unit_id:uid, image:selectedImage.value }, signal:controller.signal })
    if (!controller.signal.aborted) result.value = data
  } catch (e) { if (!controller.signal.aborted) error.value = errorMessage(e, '模板渲染失败') }
  finally { if (!controller.signal.aborted) waiting.value = false }
}, { immediate: true })
function render() {
  if (selectedImage.value === image.value.trim()) reload.value++
  else selectedImage.value = image.value.trim()
}
function configLink(gap?: LegacyFields) {
  const panel = gap?.secret ? 'sensitive' : 'unit'
  return { path: '/environments/' + env.value, query: {
    tab: 'config', panel, unit_id: unit.value, ...(gap?.key && { ['system_' + panel + '_key']:gap.key, artifact_key:gap.key }),
  } }
}
</script>
<template>
  <div class="edition-preview">
    <nav class="section-menu" aria-label="模板查看方式">
      <button type="button" :aria-current="tab==='structure'" @click="tab='structure'">模板结构</button>
      <button type="button" :aria-current="tab==='unit'" @click="tab='unit'">按部署单元渲染</button>
    </nav>
    <template v-if="tab==='structure'">
      <div class="edition-objects">
        <el-select class="object-picker" filterable :model-value="object?.key" aria-label="选择模板对象" @update:model-value="key=$event">
          <el-option v-for="o in displayObjects" :key="o.key" :label="label(o)" :value="o.key" />
        </el-select>
        <nav aria-label="模板对象">
          <button v-for="o in displayObjects" :key="o.key" :aria-current="o.key===object?.key" @click="key=o.key">{{ label(o) }}</button>
        </nav>
        <section v-if="object" aria-label="对象 YAML">
          <div class="yaml-heading"><strong>{{ label(object) }} YAML</strong><span>基础结构 · 含运行时占位符</span></div>
          <p v-if="condition(object)" class="muted">{{ condition(object) }}</p>
          <pre class="code" tabindex="0">{{ structure }}</pre>
        </section>
      </div>
    </template>
    <template v-else>
      <div class="render-target">
        <label v-if="!environmentId">环境<el-select v-model="chosenEnvironment" aria-label="模板预览环境" filterable>
          <el-option v-for="e in workspace.data.value.environments" :key="e.id" :value="e.id" :label="e.name" /></el-select></label>
        <label>部署单元<el-select v-model="unit" aria-label="模板预览部署单元" filterable :loading="finding" :disabled="!env || !units.length">
          <el-option v-for="v in units" :key="v.id" :value="v.id" :label="[v.name,v.namespace_name].filter(Boolean).join(' / ')" /></el-select></label>
        <label v-if="unitRecord && unitRecord.mode !== 'image_only'">预览镜像<el-input v-model="image" aria-label="模板预览镜像" placeholder="沿用最近成功发布的镜像" clearable @keyup.enter="render" /></label>
        <el-button v-if="unit" :loading="waiting" @click="render">重新渲染</el-button>
      </div>
      <el-alert v-if="error || workspace.error.value" type="error" :closable="false" :title="error || workspace.error.value">
        <el-button link @click="retry++; reload++; workspace.load()">重试</el-button>
      </el-alert>
      <p v-else-if="env && !finding && !units.length" class="muted">当前环境暂无可预览的部署单元。<RouterLink :to="{path:'/environments/'+env,query:{tab:'units',panel:'units'}}">前往部署单元</RouterLink></p>
      <p v-else-if="!env" class="muted">选择环境后可查看部署单元。</p>
      <section v-if="result?.mode==='image_only'" class="render-target-info">
        <strong>镜像纳管</strong>
        <span>工作负载 {{ result.target?.kind }} / {{ result.target?.name }}</span><span>目标容器 {{ result.target?.container }}</span>
      </section>
      <template v-else-if="result">
        <el-alert v-if="result.placeholder" title="该单元尚无发布镜像，当前 YAML 使用占位镜像，可填写实际镜像重新渲染。" type="info" :closable="false" />
        <p v-else class="render-image">本次镜像 <code>{{ result.image }}</code></p>
        <el-alert v-if="result.render_error" title="对象渲染失败" type="error" :closable="false">{{ result.render_error }}</el-alert>
        <el-alert v-else-if="!result.ready" title="补齐配置后可渲染此单元" type="warning" :closable="false">
          <p>{{ result.missing?.join('、') }}</p>
          <RouterLink v-for="gap in result.missing_fields" :key="gap.key" :to="configLink(gap)">{{ gap.key }} </RouterLink>
          <RouterLink v-if="!result.missing_fields?.length" :to="configLink()">打开部署单元配置</RouterLink>
        </el-alert>
        <WorkloadObjectConditions :items="result.object_conditions" />
        <div v-if="resource" class="edition-objects">
          <el-select class="object-picker" filterable :model-value="resourceKey(resource)" aria-label="选择已渲染对象" @update:model-value="activeResource=$event">
            <el-option v-for="row in resources" :key="resourceKey(row)" :label="resourceKey(row)" :value="resourceKey(row)" />
          </el-select>
          <nav aria-label="已渲染对象">
            <button v-for="row in resources" :key="resourceKey(row)" :aria-current="resourceKey(row)===resourceKey(resource)" @click="activeResource=resourceKey(row)">
              <small>{{ row.kind }}</small>{{ row.name }}
            </button>
          </nav>
          <section aria-label="已渲染 YAML">
            <div class="yaml-heading"><strong>{{ resource.kind }} / {{ resource.name }}</strong><span>{{ resource.namespace }}</span></div>
            <details v-if="resource.sources?.length" class="render-sources"><summary>字段来源 · {{ resource.sources.length }}</summary>
              <p v-for="(v,i) in resource.sources" :key="i"><code>{{ v.path }}</code> · {{ v.source || v.level }} {{ v.key }}</p>
            </details>
            <pre class="code" tabindex="0">{{ resource.yaml }}</pre>
          </section>
        </div>
      </template>
    </template>
  </div>
</template>
<style scoped>
.edition-preview { display: grid; gap: 16px; min-width: 0; }
.edition-objects { display: grid; grid-template-columns: minmax(150px, 21%) minmax(0, 1fr); gap: 18px; }
.edition-objects nav { display:flex; flex-direction:column; align-self:start; gap:4px; }
.edition-objects nav button { border:0; background:transparent; padding:9px 12px; text-align:left; border-radius:4px; font:inherit; overflow-wrap:anywhere; color:var(--hi-text-2); }
.edition-objects nav button:hover { background:var(--hi-bg-soft); }
.edition-objects nav button[aria-current=true] { background:var(--hi-sider-active-bg); color:var(--el-color-primary); font-weight:600; }
.edition-objects nav small { display:block; }
.yaml-heading,.render-target-info { display:flex; align-items:baseline; flex-wrap:wrap; gap:6px 14px; overflow-wrap:anywhere; }
.yaml-heading span,.render-image,.render-target label { font-size:13px; color:var(--hi-text-2); }
.edition-objects section { min-width:0; }
.edition-objects .object-picker { display:none; }
.edition-objects .code { max-height:min(56dvh,680px); padding:16px; margin:10px 0 0; line-height:1.55; overflow:auto; white-space:pre; }
.render-target { display:flex; align-items:end; gap:10px; flex-wrap:wrap; }
.render-target label { display:grid; gap:5px; min-width:min(190px,100%); flex:1; }
.render-image { margin:0; overflow-wrap:anywhere; }
.render-sources { margin-top:8px; font-size:13px; overflow-wrap:anywhere; }
@media(max-width:767px){
  .edition-objects { grid-template-columns:minmax(0,1fr); gap:12px; }
  .edition-objects nav { display:none; }
  .edition-objects .object-picker { display:block; width:100%; }
  .render-target label { flex-basis:100%; }
}
</style>
