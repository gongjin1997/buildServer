<script setup lang="ts">
import { computed, provide, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { confirmAction, useDraft } from '@/composables/workflow'
import { recycleObject } from '@/composables/useRecycle'
import { editorReturnLabel } from '@/composables/useEditorPages'
import { useWorkspaceContext } from '@/composables/useWorkspace'
import { commonFields, listWorkloadTemplates, readObjectFields, templateBases, updateObjectField, type ObjectField, type TemplateDefinition, type TemplateObject } from '@/domain/workload-template'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import EditorDialog from './EditorDialog.vue'
import PublishedWorkload from './PublishedWorkload.vue'
import EmptyState from './EmptyState.vue'
import WorkloadTemplateVersionPicker from './WorkloadTemplateVersionPicker.vue'

const props = defineProps<{ environmentId?: number; units?: LegacyFields[] }>()
provide(editorReturnLabel, computed(() => props.environmentId ? '环境模板库' : '工作负载模板库'))
const emit = defineEmits<{ published: [] }>()
const session = useSession()
const workspace = useWorkspaceContext()
const base = '/api/workload-templates'
const templates = shallowRef<LegacyFields[]>([])
const loading = shallowRef(false)
const listError = shallowRef('')
const active = shallowRef<LegacyFields>()
const draft = ref<TemplateDefinition>()
const { clean, dirty, allowed } = useDraft(draft)
const open = shallowRef(false)
const createOpen = shallowRef(false)
const inspectLoading = shallowRef(false)
const busy = shallowRef(false)
const error = shallowRef('')
const revision = shallowRef<number>()
const edition = shallowRef<LegacyFields>()
const canEdit = computed(() => !!active.value && !active.value.builtin && (active.value.environment_id ? session.environment(active.value.environment_id, 'environment.config') : session.global('config.manage')))
const activeObject = shallowRef(0)
const editorTab = shallowRef('fields')
const yamlError = shallowRef('')
const fieldInput = ref<Record<string, string>>({})
const newName = shallowRef('')
const sourceVersion = shallowRef<number>()
const sourceChoice = shallowRef<'new' | 'derived'>('new')
const previewUnit = shallowRef<number>()
const previewEnvironment = shallowRef<number>()
const platformUnits = shallowRef<LegacyFields[]>([])
const preview = shallowRef<LegacyFields>()
const draftWritable = computed(() => {
  if (!active.value || active.value.builtin || revision.value) return false
  return active.value.environment_id ? session.environment(active.value.environment_id, 'environment.config') : session.global('config.manage')
})
const canCreate = computed(() => props.environmentId ? session.environment(props.environmentId, 'environment.config') : session.global('config.manage'))
const previewUnits = computed(() => (props.environmentId ? props.units || [] : platformUnits.value)
  .filter((row) => row.mode === 'managed' && session.scoped('namespace', row.namespace_id, 'service.config')))
const object = computed(() => draft.value?.objects[activeObject.value])
const optionalBases = new Set<TemplateObject['base']>(['service', 'ingress', 'hpa'])
watch([activeObject, editorTab], () => { fieldInput.value = {}; yamlError.value = '' })
const parameterNames = computed(() => (draft.value?.parameters || []).filter((p) => p.name && p.type === 'boolean').map((p) => p.name))
const fields = computed(() => {
  if (!object.value) return { values: [], fields: [], error: '' }
  const specs = commonFields[object.value.base]
  try { return { values: readObjectFields(object.value.yaml, specs), fields: specs, error: '' } }
  catch (reason) { return { values: [], fields: specs, error: errorMessage(reason, 'YAML 字段读取失败') } }
})
const list = computed(() => templates.value)
let request: AbortController | undefined
let editRequest: AbortController | undefined
onScopeDispose(() => { request?.abort(); editRequest?.abort() })
async function reload() {
  request?.abort()
  const controller = new AbortController()
  request = controller
  listError.value = ''
  loading.value = true
  try {
    const result = await listWorkloadTemplates(props.environmentId, controller.signal)
    if (!controller.signal.aborted) templates.value = result
  } catch (reason) {
    if (!controller.signal.aborted) listError.value = errorMessage(reason, '加载模板列表失败')
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
watch(() => props.environmentId, reload, { immediate: true })
defineExpose({ reload })
function fill(definition?: TemplateDefinition) {
  const data = structuredClone(definition ?? { parameters: [], objects: [] })
  draft.value = { ...data, parameters: data.parameters || [], objects: data.objects || [] }
  activeObject.value = Math.max(0, draft.value.objects.findIndex((item) => item.base === 'workload'))
  editorTab.value = 'fields'
  clean()
}
async function inspect(row: LegacyFields) {
  editRequest?.abort()
  const controller = new AbortController()
  editRequest = controller
  active.value = row
  draft.value = undefined
  revision.value = undefined
  edition.value = undefined
  preview.value = undefined
  previewUnit.value = undefined
  open.value = true
  inspectLoading.value = true
  error.value = ''
  try {
    const result = await api.get<LegacyFields>(base + '/' + row.id, {}, controller.signal)
    if (controller.signal.aborted) return
    active.value = result
    if (result.version_id) {
      const published = await api.get<LegacyFields>(base + '/' + row.id + '/versions/' + result.version_id, {}, controller.signal)
      if (controller.signal.aborted) return
      revision.value = published.id
      edition.value = published
      fill(published.definition)
    } else fill(result.definition)
  } catch (reason) {
    if (!controller.signal.aborted) error.value = errorMessage(reason, '加载模板详情失败')
  } finally {
    if (!controller.signal.aborted) inspectLoading.value = false
  }
}
function createDialog(version?: number) {
  newName.value = ''
  sourceVersion.value = version
  sourceChoice.value = version ? 'derived' : 'new'
  error.value = ''
  createOpen.value = true
}
async function createBeforeClose() {
  if (!newName.value.trim()) return true
  return confirmAction('放弃新建模板？', '当前输入尚未保存，关闭后将丢失。')
}
async function create() {
  if (!canCreate.value || busy.value || !newName.value.trim() || (sourceChoice.value === 'derived' && !sourceVersion.value)) return
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<LegacyFields>(base, {
      name: newName.value.trim(), environment_id: props.environmentId,
      source_version_id: sourceChoice.value === 'derived' ? sourceVersion.value : undefined,
    })
    createOpen.value = false
    await reload()
    await inspect(result)
  } catch (reason) {
    error.value = errorMessage(reason, '创建模板失败')
  } finally {
    busy.value = false
  }
}
async function chooseRevision(id?: number) {
  if (!active.value || busy.value) return
  if (dirty.value && !await confirmAction('放弃未保存的修改？', '切换版本会丢弃尚未保存的草稿修改。')) return
  error.value = ''
  preview.value = undefined
  busy.value = true
  try {
    const path = base + '/' + active.value.id
    if (id) {
      const result = await api.get<LegacyFields>(path + '/versions/' + id)
      edition.value = result
      fill(result.definition)
    } else {
      edition.value = undefined
      const result = await api.get<LegacyFields>(path)
      active.value = result
      fill(result.definition)
    }
    revision.value = id
  } catch (reason) {
    error.value = errorMessage(reason, '切换版本失败')
  } finally {
    busy.value = false
  }
}
function addObject() {
  if (!draft.value) return
  draft.value.objects.push({ key: '', base: 'custom', yaml: '' })
  activeObject.value = draft.value.objects.length - 1
}
async function removeParameter(index: number) {
  const param = draft.value?.parameters[index]
  if (!param) return
  if (param.name && !(await confirmAction(`移除参数「${param.name}」？`, '移除后引用此参数的条件和配置将失效。'))) return
  draft.value?.parameters.splice(index, 1)
}
async function removeObject() {
  if (!object.value) return
  const label = titleFor(object.value, activeObject.value)
  if (!(await confirmAction(`移除对象「${label}」？`, '移除后保存草稿生效，此对象将不再由模板生成。'))) return
  draft.value?.objects.splice(activeObject.value, 1)
  activeObject.value = Math.max(0, activeObject.value - 1)
}
function writeField(field: ObjectField, value: string) {
  if (!object.value) return
  fieldInput.value[field.label] = value
  yamlError.value = ''
  try {
    object.value.yaml = updateObjectField(object.value.yaml, field, value)
    delete fieldInput.value[field.label]
  }
  catch (reason) { yamlError.value = errorMessage(reason, 'YAML 字段更新失败') }
}
function setDefault(parameter: TemplateDefinition['parameters'][number], value: string | number | boolean | null | undefined) {
  if (value === null || value === undefined) delete parameter.default
  else parameter.default = value
}
function chooseType(parameter: TemplateDefinition['parameters'][number], type: TemplateDefinition['parameters'][number]['type']) {
  parameter.type = type
  delete parameter.default
}
function titleFor(item: TemplateObject, index: number) {
  return item.key || (templateBases.find((type) => type.value === item.base)?.label || '对象') + ' ' + (index + 1)
}
function chooseBase(item: TemplateObject, base: TemplateObject['base']) {
  item.base = base
  if (!optionalBases.has(base)) delete item.enabled
}
function conditionFor(item: TemplateObject) {
  if (item.when) return 'parameter/' + item.when
  if (!optionalBases.has(item.base)) return 'always'
  if (item.enabled === true) return 'always'
  return item.enabled === false ? 'off' : 'follow'
}
function setCondition(item: TemplateObject, value: string) {
  delete item.when
  delete item.enabled
  if (value.startsWith('parameter/')) item.when = value.slice('parameter/'.length)
  else if (optionalBases.has(item.base) && value !== 'follow') item.enabled = value === 'always'
}
async function saveDraft() {
  if (!active.value || !draft.value || !draftWritable.value || busy.value || yamlError.value) return
  busy.value = true
  error.value = ''
  try {
    const saved = await api.put<LegacyFields>(base + '/' + active.value.id + '/draft', {
      base_version: active.value.draft_version, definition: draft.value,
    })
    active.value = { ...active.value, ...saved }
    if (saved.definition) {
      const selected = activeObject.value
      fill(saved.definition)
      activeObject.value = Math.min(selected, Math.max(0, (draft.value?.objects.length || 1) - 1))
    } else clean()
    await reload()
    ElMessage.success('草稿已保存')
  } catch (reason) {
    error.value = errorMessage(reason, '保存草稿失败')
  } finally {
    busy.value = false
  }
}
async function publish() {
  if (!active.value || !draftWritable.value || dirty.value || busy.value) return
  if (!await confirmAction('发布模板版本？', '已发布版本可由环境或部署单元选择。')) return
  busy.value = true
  error.value = ''
  try {
    await api.post(base + '/' + active.value.id + '/versions', { base_version: active.value.draft_version })
    const result = await api.get<LegacyFields>(base + '/' + active.value.id)
    active.value = result
    fill(result.definition)
    await reload()
    emit('published')
    ElMessage.success('模板版本已发布')
  } catch (reason) {
    error.value = errorMessage(reason, '发布模板版本失败')
  } finally {
    busy.value = false
  }
}
watch(draft, () => { preview.value = undefined }, { deep: true })
watch(previewUnit, () => { preview.value = undefined })
watch(previewEnvironment, async (id, _, onCleanup) => {
  previewUnit.value = undefined
  platformUnits.value = []
  if (!id || props.environmentId) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const result = await api.get<LegacyFields>('/api/environments/' + id + '/app-bindings', {}, controller.signal)
    if (!controller.signal.aborted) platformUnits.value = result.units || []
  } catch (reason) {
    if (!controller.signal.aborted) error.value = errorMessage(reason, '加载部署单元失败')
  }
})
async function renderDraft() {
  const env = props.environmentId || previewEnvironment.value
  if (!active.value || !draft.value || !previewUnit.value || !env || busy.value) return
  busy.value = true
  error.value = ''
  try {
    preview.value = await api.post<LegacyFields>(base + '/' + active.value.id + '/preview', {
      environment_id: env, unit_id: previewUnit.value, definition: draft.value,
    })
  } catch (reason) {
    error.value = errorMessage(reason, '模板预览失败')
  } finally {
    busy.value = false
  }
}
function canRecycle(row: LegacyFields) {
  return !row.builtin && (row.environment_id ? session.environment(row.environment_id, 'environment.config') : session.global('config.manage'))
}
async function remove(row: LegacyFields) {
  if (await recycleObject('workload_template', row.id)) await reload()
}
</script>

<template>
  <section class="hi-card stack" v-loading="loading">
    <div class="panel-heading">
      <h2>{{ environmentId ? '环境模板库' : '工作负载模板库' }}</h2>
      <div v-if="canCreate" class="table-actions">
        <el-button v-if="environmentId" @click="createDialog(); sourceChoice = 'derived'">从发布版本派生</el-button>
        <el-button type="primary" @click="createDialog()">新建模板</el-button>
      </div>
    </div>
    <el-alert v-if="listError" :title="listError" type="error" :closable="false"><el-button link @click="reload">重试</el-button></el-alert>
    <div v-if="list.length" class="env-sheet-scroll"><table class="env-sheet" aria-label="工作负载模板">
      <thead><tr><th scope="col">模板名称</th><th scope="col">来源</th><th scope="col">最新版本</th><th scope="col" class="action-column">操作</th></tr></thead>
      <tbody><tr v-for="row in list" :key="row.id">
        <th scope="row">{{ row.name }}</th>
        <td data-label="来源">{{ row.environment_id ? '当前环境' : row.builtin ? '平台内置' : '平台' }}</td>
        <td data-label="最新版本">{{ row.version ? 'v' + row.version : '草稿' }}</td>
        <td data-label="操作"><div class="env-row-actions">
          <el-button link type="primary" @click="inspect(row)">查看模板</el-button>
          <el-button v-if="environmentId && canCreate && row.version_id" link type="primary" @click="createDialog(row.version_id)">派生</el-button>
          <el-dropdown v-if="canRecycle(row)" trigger="click">
            <el-button link :aria-label="'更多 ' + row.name + ' 操作'">更多</el-button>
            <template #dropdown><el-dropdown-menu>
              <el-dropdown-item class="danger-item" @click="remove(row)">删除模板</el-dropdown-item>
            </el-dropdown-menu></template>
          </el-dropdown>
        </div></td>
      </tr></tbody>
    </table></div>
    <EmptyState v-else-if="!loading && !listError" title="暂无工作负载模板" />
    <EditorDialog v-model="createOpen" :title="sourceChoice === 'derived' ? '派生环境模板' : '新建工作负载模板'" size="small" :busy="busy" :error="error"
      :before-close="createBeforeClose" :can-save="canCreate" :confirm-disabled="!newName.trim() || sourceChoice === 'derived' && !sourceVersion" confirm-text="创建草稿" @save="create">
      <el-form label-position="top">
        <el-form-item label="模板名称" required><el-input v-model="newName" aria-label="模板名称" maxlength="100" /></el-form-item>
        <el-form-item v-if="sourceChoice === 'derived' && environmentId" label="来源版本" required>
          <span v-if="sourceVersion" class="muted">已选发布版本 #{{ sourceVersion }}</span>
          <WorkloadTemplateVersionPicker v-model="sourceVersion" :environment-id="environmentId" :disabled="busy" />
        </el-form-item>
      </el-form>
    </EditorDialog>
    <EditorDialog presentation="page" v-model="open" :title="active?.name || '工作负载模板'" size="wide" :busy="busy" :error="createOpen ? '' : error"
      :before-close="allowed" :can-save="draftWritable" :confirm-disabled="!dirty || !!yamlError" confirm-text="保存草稿" @save="saveDraft">
      <div v-loading="inspectLoading" class="stack">
        <div class="filter-bar">
          <el-select :model-value="revision" aria-label="版本历史" placeholder="当前草稿" :disabled="busy" @update:model-value="chooseRevision">
            <el-option v-if="canEdit" :value="0" label="当前草稿" />
            <el-option v-for="v in active?.versions || []" :key="v.id" :value="v.id" :label="'v' + v.number" />
          </el-select>
          <el-tooltip v-if="draftWritable" :disabled="!dirty" content="请先保存草稿后再发布新版本" placement="top">
            <span><el-button :disabled="dirty || busy" @click="publish">发布新版本</el-button></span>
          </el-tooltip>
        </div>
        <PublishedWorkload v-if="edition && draft" :edition="edition" :definition="draft" :environment-id="environmentId" :units="units" />
        <template v-else-if="draft">
          <div class="template-policies">
            <div><label for="workload-list-merge">YAML 列表合并</label>
              <el-select id="workload-list-merge" :model-value="draft.list_merge || 'position'" aria-label="YAML 列表合并"
              :disabled="!draftWritable || busy" @update:model-value="draft.list_merge = $event">
                <el-option value="identity" label="按容器名、挂载路径等标识" />
                <el-option value="position" label="按列表位置（兼容旧版本）" />
              </el-select>
            </div>
            <div><label for="workload-pre-stop">退出等待方式</label>
              <el-select id="workload-pre-stop" :model-value="draft.pre_stop_action || 'sleep'" :disabled="!draftWritable || busy" @update:model-value="draft.pre_stop_action = $event">
                <el-option value="exec" label="容器内执行 sleep（ERP 标准）" />
                <el-option value="sleep" label="Kubernetes 原生 sleep" />
              </el-select>
            </div>
            <div><label for="workload-java-opts">JAVA_OPTS 引用</label>
              <el-switch id="workload-java-opts" v-model="draft.java_opts_refs" :disabled="!draftWritable || busy" active-text="写入运行配置" />
            </div>
          </div>
          <div class="panel-heading"><h3>模板参数</h3>
            <el-button v-if="draftWritable" :disabled="busy" @click="draft.parameters.push({ name: '', type: 'string' })">添加参数</el-button>
          </div>
          <p v-if="!draft.parameters.length" class="muted">暂无模板参数</p>
          <div v-for="(p, index) in draft.parameters" :key="index" class="parameter-row">
            <el-input v-model="p.name" placeholder="参数名称" aria-label="参数名称" :disabled="!draftWritable || busy" />
            <el-select :model-value="p.type" aria-label="参数类型" :disabled="!draftWritable || busy" @update:model-value="chooseType(p, $event)">
              <el-option value="string" label="字符串" /><el-option value="integer" label="整数" /><el-option value="boolean" label="布尔值" />
            </el-select>
            <el-input v-model="p.source" placeholder="配置来源键" aria-label="配置来源键" :disabled="!draftWritable || busy" />
            <el-input-number v-if="p.type === 'integer'" :model-value="typeof p.default === 'number' ? p.default : undefined" :precision="0"
              :controls="false" aria-label="参数默认值" :disabled="!draftWritable || busy" @update:model-value="setDefault(p, $event)" />
            <el-select v-else-if="p.type === 'boolean'" :model-value="p.default" clearable placeholder="默认值" aria-label="参数默认值"
              :disabled="!draftWritable || busy" @update:model-value="setDefault(p, $event)">
              <el-option :value="true" label="是" /><el-option :value="false" label="否" />
            </el-select>
            <el-input v-else :model-value="typeof p.default === 'string' ? p.default : undefined" placeholder="默认值" aria-label="参数默认值"
              :disabled="!draftWritable || busy" @update:model-value="setDefault(p, $event)" />
            <el-checkbox v-model="p.required" :disabled="!draftWritable || busy">必需</el-checkbox>
            <el-button v-if="draftWritable" link type="danger" :disabled="busy" @click="removeParameter(index)">移除参数</el-button>
          </div>
          <div class="panel-heading"><h3>对象定义</h3>
            <el-button v-if="draftWritable" :disabled="busy" @click="addObject">添加对象</el-button>
          </div>
          <div v-if="draft.objects.length" class="object-editor">
            <nav class="object-select" aria-label="模板对象">
              <button v-for="(item, index) in draft.objects" :key="index" type="button"
                :aria-current="index === activeObject ? 'true' : undefined" @click="activeObject = index; yamlError = ''">{{ titleFor(item, index) }}</button>
            </nav>
            <div v-if="object" class="stack edit-content">
              <el-form label-position="top" :disabled="!draftWritable || busy" class="object-fields">
                <el-form-item label="对象键" required><el-input v-model="object.key" aria-label="对象键" /></el-form-item>
                <el-form-item label="基础对象" required><el-select :model-value="object.base" aria-label="基础对象" @update:model-value="chooseBase(object, $event)">
                  <el-option v-for="item in templateBases" :key="item.value" :value="item.value" :label="item.label" />
                </el-select></el-form-item>
                <el-form-item label="生成条件"><el-select :model-value="conditionFor(object)" aria-label="生成条件" @update:model-value="setCondition(object, $event)">
                  <el-option v-if="optionalBases.has(object.base)" value="follow" label="跟随部署配置" />
                  <el-option value="always" label="始终生成" />
                  <el-option v-if="optionalBases.has(object.base)" value="off" label="停用" />
                  <el-option v-for="name in parameterNames" :key="name" :value="'parameter/' + name" :label="'布尔参数 · ' + name" />
                </el-select></el-form-item>
              </el-form>
              <el-tabs v-model="editorTab">
                <el-tab-pane name="fields" label="常用字段">
                  <el-alert v-if="fields.error || yamlError" :title="fields.error || yamlError" type="error" :closable="false" />
                  <el-form v-if="!fields.error && fields.fields.length" label-position="top" :disabled="!draftWritable || busy" class="object-fields">
                    <el-form-item v-for="(field, index) in fields.fields" :key="field.label" :label="field.label">
                      <el-input :model-value="fieldInput[field.label] ?? fields.values[index]" :aria-label="field.label" placeholder="沿用基础对象值"
                        @update:model-value="writeField(field, $event)" />
                    </el-form-item>
                  </el-form>
                  <p v-else-if="!fields.error" class="muted">在对象 YAML 中维护此类型的字段。</p>
                </el-tab-pane>
                <el-tab-pane name="yaml" label="对象 YAML">
                  <el-input v-model="object.yaml" class="yaml-editor" type="textarea" :rows="14" aria-label="对象 YAML"
                    :readonly="!draftWritable || busy" placeholder="沿用基础对象，当前没有额外的 YAML 字段" spellcheck="false" />
                </el-tab-pane>
              </el-tabs>
              <el-button v-if="draftWritable" class="remove-object" link type="danger" :disabled="busy" @click="removeObject">移除此对象</el-button>
            </div>
          </div>
          <p v-else class="muted">暂无对象定义</p>
          <template v-if="draftWritable && (environmentId ? previewUnits.length : workspace.data.value.environments.length)">
            <div class="filter-bar">
              <el-select v-if="!environmentId" v-model="previewEnvironment" filterable placeholder="选择预览环境" aria-label="模板预览环境" :disabled="busy">
                <el-option v-for="env in workspace.data.value.environments" :key="env.id" :value="env.id" :label="env.name" />
              </el-select>
              <el-select v-model="previewUnit" filterable placeholder="选择预览部署单元" aria-label="模板预览部署单元" :disabled="busy || !previewUnits.length">
                <el-option v-for="unit in previewUnits" :key="unit.id" :value="unit.id" :label="[unit.name, unit.namespace_name].filter(Boolean).join(' / ')" />
              </el-select>
              <el-button :disabled="!previewUnit" :loading="busy" @click="renderDraft">预览模板</el-button>
            </div>
            <div v-if="preview" class="stack">
              <el-alert v-if="preview.missing?.length" :title="preview.missing.join('、')" type="warning" :closable="false" />
              <details v-for="row in preview.resources || []" :key="row.kind + '/' + row.name">
                <summary>{{ row.kind }} / {{ row.name }}</summary><pre class="code">{{ row.yaml }}</pre>
              </details>
            </div>
          </template>
        </template>
      </div>
    </EditorDialog>
  </section>
</template>
<style scoped>
.template-policies { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr)); gap: 12px 20px; }
.template-policies > div { display: grid; align-content: start; gap: 5px; min-width: 0; }
.template-policies label { color: var(--hi-text-2); font-size: var(--hi-type-label); }
.parameter-row { display: grid; align-items: center; grid-template-columns: minmax(130px, 1.2fr) 100px minmax(135px, 1fr) minmax(95px, 1fr) auto auto; gap: 8px; }
.parameter-row .el-input-number { width: 100%; }
.object-editor { display: grid; grid-template-columns: minmax(140px, 23%) minmax(0, 1fr); gap: var(--hi-gap); }
.object-select { display: grid; gap: 4px; align-content: start; }
.object-select button { background: var(--hi-bg-soft); border: 0; border-radius: 4px; color: var(--hi-text-1); text-align: start; cursor: pointer; padding: 8px; overflow-wrap: anywhere; }
.object-select button[aria-current='true'] { background: var(--hi-sider-active-bg); color: var(--el-color-primary); }
.object-fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 8px; }
.edit-content { min-width: 0; }
.yaml-editor :deep(textarea) { font-family: var(--hi-font-mono); }
.remove-object { align-self: flex-start; }
.filter-bar > .el-select { width: min(100%, 310px); }
@media (max-width: 767px) {
  .object-editor { grid-template-columns: 1fr; }
  .object-select { max-height: 160px; overflow: auto; }
  .parameter-row { grid-template-columns: repeat(2, minmax(0, 1fr)); border-top: 1px solid var(--hi-border-light); padding-top: 8px; }
}
</style>
