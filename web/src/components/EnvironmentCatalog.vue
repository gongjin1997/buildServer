<script setup lang="ts">
import { Search } from '@element-plus/icons-vue'
import SearchForm from '@/components/SearchForm.vue'
import { computed, onScopeDispose, ref, watch } from 'vue'
import { isNavigationFailure, NavigationFailureType } from 'vue-router'
import { useListLocation } from '@/composables/useListLocation'
import { api } from '@/api/http'
import type { UnitBinding } from '@/api/services'
import type { LegacyFields } from '@/api/legacy'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { recycleObject } from '@/composables/useRecycle'
import { useSession } from '@/stores/session'
import { useResourceTypes } from '@/composables/useResourceTypes'
import type { TableHandle } from '@/components/dataTable'
import DataTable from './DataTable.vue'
import EnvironmentConfigTransfer from './EnvironmentConfigTransfer.vue'
import EnvironmentConfigValueField from './EnvironmentConfigValueField.vue'
const props = defineProps<{ environmentId: number; fixedCategory?: 'request' | 'architecture'; editingRequest?: boolean; fixedApp?: number; fixedProject?: number; instanceBindings?: UnitBinding[] }>(),
  session = useSession()
const tables = {
  request: '初始化参数',
  runtime: '应用运行',
  structure: 'Kubernetes 部署',
  architecture: '部署架构',
}
const levels: Record<string, string> = { global: '环境全局', default: '环境默认', application: '环境内应用' }
const { label: resourceLabel } = useResourceTypes()
const aliases: Record<string, string> = { redis_cluster: 'redis', cce_cluster: 'cluster', ingress_elb: 'elb', iam: 'iam_endpoint' }
const location = useListLocation(() => props.fixedApp ? 'app_bindings_' : 'catalog_')
const category = computed(() => props.fixedCategory || (Object.keys(tables).includes(location.value('category')) ? location.value('category') : ''))
const q = computed(() => location.value('q'))
const state = computed(() => ['enabled','pending'].includes(location.value('state')) ? location.value('state') : '')
const queryDraft = ref('')
const categoryDraft = ref('')
const stateDraft = ref('')
const table = ref<TableHandle>()
watch([q, category, state], ([nextQuery, nextCategory, nextState]) => {
  queryDraft.value = nextQuery
  categoryDraft.value = nextCategory
  stateDraft.value = nextState
}, { immediate: true })
async function search(reset = false) {
  const failure = await location.filter({
    q: reset ? undefined : queryDraft.value.trim() || undefined,
    state: reset ? undefined : stateDraft.value || undefined,
    ...(!props.fixedCategory && { category: reset ? undefined : categoryDraft.value || undefined }),
  })
  if (reset && (!failure || isNavigationFailure(failure, NavigationFailureType.duplicated))) {
    queryDraft.value = ''
    categoryDraft.value = ''
    stateDraft.value = ''
  }
}
async function leaveEdit() {
  if (selected.value) {
    if (!await confirmEditorChange()) return false
    closeEdit()
  }
  return true
}
async function reload() {
  if (await leaveEdit()) await table.value?.reload()
}
defineExpose({ reload, leaveEdit })
const base = computed(() => '/api/environments/' + props.environmentId + '/catalog')
const selected = ref<LegacyFields>(),
  busy = ref(false),
  changingEditor = ref(false),
  loadingOptions = ref(false),
  error = ref(''),
  optionsError = ref(''),
  options = ref<LegacyFields>({ targets: [], apps: [], types: {} })
const source = ref('value'),
  field = ref(''),
  value = ref(''),
  parameterKey = ref(''),
  description = ref(''),
  secret = ref(false),
  enabled = ref(false),
  appId = ref(0),
  targetKeys = ref<string[]>([]),
  refreshKeys = ref<string[]>([])
const { clean, allowed, dirty } = useDraft(computed(() => ({
  source: source.value, field: field.value, value: value.value, enabled: enabled.value,
  key: parameterKey.value, description: description.value, secret: secret.value,
  appId: appId.value, targets: targetKeys.value, refresh: refreshKeys.value,
})), {
  watchQuery: (key) => !!selected.value && key.startsWith('catalog_'),
  canNavigate: () => !busy.value && !changingEditor.value,
})
const customRequest = computed(() => selected.value?.category === 'request' && selected.value.groups?.includes('自定义'))
const managesSecrets = computed(() => session.environment(props.environmentId, 'secret.manage'))
const controlsDisabled = computed(() => busy.value || changingEditor.value)
const isEditing = (row: LegacyFields) => selected.value?.id === row.id
function changeSecret() {
  value.value = ''
  field.value = ''
  targetKeys.value = []
  refreshKeys.value = []
  source.value = selected.value?.resource ? 'binding' : 'value'
}
watch(source, (mode) => { if (mode === 'unset') enabled.value = false })
const targetKey = (r: LegacyFields) => r.type + '/' + r.id
const possible = computed(() =>
  options.value.targets.filter((r: LegacyFields) => {
    const want = selected.value?.resource
    return want ? r.type === (aliases[want] || want) : r.type !== 'certificate' || secret.value
  }),
)
function originalPin(target: LegacyFields): LegacyFields | undefined {
  return selected.value?.bindings.find((pin: LegacyFields) => targetKey(pin) === targetKey(target))
}
function retainedPin(target: LegacyFields) {
  const pin = originalPin(target)
  return pin && appId.value === selected.value?.app_id && (pin.field || '') === field.value
    && !refreshKeys.value.includes(targetKey(target)) ? pin : undefined
}
const updatedTargets = computed(() => possible.value.filter((target: LegacyFields) => {
  const pin = originalPin(target)
  return pin && targetKeys.value.includes(targetKey(target)) && String(pin.version) !== String(target.version)
}))
function toggleVersion(target: LegacyFields) {
  const key = targetKey(target)
  refreshKeys.value = refreshKeys.value.includes(key) ? refreshKeys.value.filter(k => k !== key) : [...refreshKeys.value, key]
}
const emit = defineEmits<{ saved: [] }>()
const writable = (row: LegacyFields) => session.environment(props.environmentId, 'environment.config') && (!row.secret || managesSecrets.value)
async function onTransferred() {
  await table.value?.reload()
  emit('saved')
}
const columns = [
  { field: 'key', title: '配置键', minWidth: 210 },
  { field: 'groups', title: '分组 / 值来源', minWidth: 130 },
  { field: 'value', title: '当前值', minWidth: 220 },
  { field: 'description', title: '描述', minWidth: 200 },
  { field: 'category', title: '分类', minWidth: 110 },
  { field: 'level', title: '归属', minWidth: 120 },
  { field: 'enabled', title: '状态', minWidth: 96 },
]
const instanceNames = computed(() => {
  const out = new Map<string,string[]>()
  for (const pin of props.instanceBindings || []) {
    if (pin.architecture || !pin.type || !pin.name) continue
    const list = out.get(pin.type) || []
    list.push(pin.name + ' · v' + pin.version)
    out.set(pin.type,list)
  }
  return out
})
const localNames = (row:LegacyFields) => instanceNames.value.get(aliases[row.resource] || row.resource) || []
// For one application the whole list fits on a page; say how much of it is linked before the rows.
const pageRows = ref<LegacyFields[]>([]), pageTotal = ref(0)
function pageLoaded(result: { items: LegacyFields[]; total: number }) {
  pageRows.value = result.items
  pageTotal.value = result.total
}
const bindingSummary = computed(() => {
  if (!props.fixedApp || !pageRows.value.length || pageTotal.value > pageRows.value.length) return undefined
  const linked = pageRows.value.filter(row => row.enabled && row.bindings?.length || localNames(row).length).length
  return { linked, pending: pageRows.value.length - linked, total: pageRows.value.length }
})
const activeColumns = computed(() => props.fixedApp ? [
  {field:'binding_category',title:'类别',minWidth:88}, {field:'resource',title:'资源类型',minWidth:170},
  {field:'value',title:'资源名称',minWidth:200}, {field:'enabled',title:'状态',minWidth:96},
] : props.fixedCategory
  ? ['key','value','enabled','description','groups'].map(field => { const column = columns.find(c => c.field === field)!; return { ...column, title: field === 'groups' ? '分组' : field === 'value' ? '值' : column.title } })
  : category.value ? columns.filter((column) => column.field !== 'category') : columns)
const availableFields = computed(() => {
  const r = possible.value.find((r: LegacyFields) => targetKeys.value.includes(targetKey(r)))
  return Object.entries(options.value.types[r?.type]?.attributes || {})
    .filter(([, f]) => !(f as LegacyFields).secret || secret.value)
    .map(([n]) => n)
})
let optionsRequest: AbortController | undefined
onScopeDispose(() => optionsRequest?.abort())
watch([base, q, category, state, location.page, location.size], () => {
  if (selected.value) closeEdit()
})
function closeEdit() {
  optionsRequest?.abort()
  selected.value = undefined
  loadingOptions.value = false
  value.value = ''
  error.value = ''
  optionsError.value = ''
  clean()
}
async function confirmEditorChange() {
  if (busy.value || changingEditor.value) return false
  changingEditor.value = true
  try { return await allowed() }
  finally { changingEditor.value = false }
}
async function edit(row: LegacyFields) {
  if (props.editingRequest || selected.value?.id === row.id || !writable(row) || !await confirmEditorChange()) return
  selected.value = row
  error.value = ''
  value.value = row.secret ? '' : row.value ?? ''
  parameterKey.value = row.key
  description.value = row.description || ''
  secret.value = !!row.secret
  enabled.value = row.enabled || props.fixedCategory === 'request' && !row.has_value
  appId.value = props.fixedApp || row.app_id
  source.value =
    row.bindings.length || row.resource ? 'binding' : row.secret && row.has_value ? 'keep' : 'value'
  field.value = row.bindings[0]?.field || ''
  targetKeys.value = row.bindings.map(targetKey)
  refreshKeys.value = []
  clean()
  options.value = {targets:[], apps:[], types:{}}
  await loadOptions()
}
async function loadOptions() {
  optionsRequest?.abort()
  const request = new AbortController()
  optionsRequest = request
  loadingOptions.value = true
  optionsError.value = ''
  try {
    const res = await api.get<LegacyFields>(base.value + '/options', {}, request.signal)
    if (!request.signal.aborted) options.value = res
  } catch (e) {
    if (!request.signal.aborted) optionsError.value = e instanceof Error ? e.message : '资源选项加载失败'
  } finally {
    if (!request.signal.aborted) loadingOptions.value = false
  }
}
async function removeParameter() {
  if (!customRequest.value || !selected.value || busy.value || changingEditor.value) return
  changingEditor.value = true
  try {
    if (!await confirmAction('移除申请参数？', '该参数将从当前环境的申请中停用。')) return
  } finally {
    changingEditor.value = false
  }
  await save(true)
}
async function recycleField(row: LegacyFields) {
  if (props.editingRequest || !writable(row) || !row.can_recycle || !await confirmEditorChange()) return
  if (await recycleObject('config_field', row.id)) {
    await table.value?.reload()
    emit('saved')
  }
}
async function save(remove = false) {
  const r = selected.value
  if (!r || !writable(r) || controlsDisabled.value || loadingOptions.value || !remove && optionsError.value) return
  const path = base.value
  busy.value = true
  error.value = ''
  try {
    const body: LegacyFields = {
      enabled: props.fixedApp ? targetKeys.value.length > 0 : !remove && enabled.value,
      app_id: appId.value, project_id: props.fixedProject,
      base_version: appId.value && appId.value !== r.app_id ? 0 : r.version,
    }
    if (!remove) {
      if (customRequest.value) {
        if (!parameterKey.value.trim()) throw new Error('请填写申请参数名称。')
        if (parameterKey.value.trim() !== r.key) body.key = parameterKey.value.trim()
        if (description.value !== (r.description || '')) body.description = description.value
        if (secret.value !== !!r.secret) body.secret = secret.value
      }
      if (source.value === 'binding') {
        const preserveBinding = refreshKeys.value.length === 0 && appId.value === r.app_id && targetKeys.value.length === r.bindings.length
          && r.bindings.every((binding: LegacyFields) => targetKeys.value.includes(targetKey(binding)) && (binding.field || '') === field.value)
        if (!preserveBinding) {
          const byKey = new Map(possible.value.map((target: LegacyFields) => [targetKey(target),target]))
          const targets = targetKeys.value.map(key => byKey.get(key) as LegacyFields).filter(Boolean)
          if ((!props.fixedApp && !targets.length) || targets.length !== targetKeys.value.length)
            throw new Error('请选择当前可用的资源版本。')
          body.bindings = targets.map((target: LegacyFields) => {
            const pin = retainedPin(target)
            return { type: target.type, id: target.id, version: pin?.version ?? target.version, field: field.value, ...(pin ? { keep: true } : {}) }
          })
        }
      } else if (source.value !== 'keep') body.value = source.value === 'unset' ? null : value.value
    }
    await api.put(path + '/' + r.id, body)
    if (path !== base.value || selected.value?.id !== r.id) return
    closeEdit()
    await table.value?.reload()
    emit('saved')
  } catch (e) {
    if (path === base.value && selected.value?.id === r.id) error.value = errorMessage(e, '参数保存失败')
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <div class="stack">
    <!-- @vue-generic {LegacyFields} -->
    <DataTable
      ref="table"
      :endpoint="base"
      :params="{ category, q, state, binding_app_id: fixedApp, binding_project_id: fixedProject }"
      :columns="activeColumns" :hide-index="!!fixedCategory"
      :aria-label="fixedCategory === 'architecture' ? '应用资源绑定' : fixedCategory ? '申请参数' : '环境配置目录'"
      :current-page="location.page.value" :page-size="location.size.value"
      @paginate="location.paginate"
      :actions="session.environment(props.environmentId, 'environment.config')"
      :action-width="fixedCategory === 'request' ? 180 : 124"
      inline-edit
      :editing-row-key="selected?.id"
      @loaded="pageLoaded"
    >
      <template v-if="fixedCategory === 'request'" #operations>
        <slot name="operations" />
        <div class="env-tool-group">
          <EnvironmentConfigTransfer :environment-id="environmentId" view="request" target="申请参数"
            :query="q" :state="state" :writable="session.environment(props.environmentId, 'environment.config') && !selected && !editingRequest" @applied="onTransferred" />
        </div>
      </template>
      <template v-if="!fixedApp" #filters>
        <SearchForm label="配置目录查询条件" :values="[queryDraft.trim(), fixedCategory ? '' : categoryDraft, stateDraft]"
          :active="[queryDraft.trim(), fixedCategory ? '' : categoryDraft, stateDraft].filter(Boolean).length" @submit="search()" @reset="search(true)">
          <div class="search-keyword">
            <label for="catalog-query">关键词</label>
            <el-input id="catalog-query" v-model="queryDraft" :prefix-icon="Search" :placeholder="fixedCategory ? '搜索参数名或分组' : '搜索配置键或分组'" clearable />
          </div>
          <div v-if="!fixedCategory">
            <label for="catalog-category">配置分类</label>
            <el-select id="catalog-category" v-model="categoryDraft" placeholder="全部分类" clearable>
              <el-option v-for="(name, key) in tables" :key="key" :value="key" :label="name" />
            </el-select>
          </div>
          <div>
            <label for="catalog-state">配置状态</label>
            <el-select id="catalog-state" v-model="stateDraft" placeholder="全部状态" clearable>
              <el-option label="待填写" value="pending" />
              <el-option label="已启用" value="enabled" />
            </el-select>
          </div>
        </SearchForm>
      </template>
      <template #feedback>
        <slot name="feedback" />
        <p v-if="bindingSummary" class="binding-summary" role="status">
          <span><strong>{{ bindingSummary.linked }}</strong> 项已关联</span>
          <span v-if="bindingSummary.pending" class="is-pending"><strong>{{ bindingSummary.pending }}</strong> 项待关联</span>
          <span class="muted">共 {{ bindingSummary.total }} 项</span>
        </p>
        <el-alert v-if="error || optionsError" class="catalog-feedback" :title="error || optionsError" type="error" show-icon :closable="false">
          <el-button v-if="optionsError" link type="primary" :disabled="controlsDisabled" @click="loadOptions">重新加载资源选项</el-button>
        </el-alert>
      </template>
      <template #cell-key="{ row }">
        <el-input v-if="isEditing(row) && customRequest" v-model="parameterKey" aria-label="申请参数名称" :disabled="controlsDisabled" />
        <span v-else class="config-key">{{ row.key }}</span>
      </template>
      <template #cell-binding_category="{row}">{{ row.key.startsWith('application::') ? '应用资源' : '基础设施' }}</template>
      <template #cell-resource="{row}">
        <template v-if="resourceLabel(row.resource)">{{ resourceLabel(row.resource) }}<small class="type-key">{{ row.resource }}</small></template>
        <template v-else>{{ row.resource }}</template>
      </template>
      <template #cell-category="{ row }">{{ tables[row.category as keyof typeof tables] }}</template>
      <template #cell-groups="{ row }"><span>{{ row.groups.join('、') || '—' }}</span></template>
      <template #cell-level="{ row }">
        <el-select v-if="isEditing(row) && row.category !== 'request'" v-model="appId" aria-label="适用应用"
          :disabled="controlsDisabled || !!row.app_id" filterable>
          <el-option :label="row.level === 'application' ? '待映射应用' : '整个环境'" :value="0" />
          <el-option v-for="app in options.apps" :key="app.id" :label="app.name" :value="app.id" />
        </el-select>
        <span v-else>{{ row.app_name || levels[row.level] }}</span>
      </template>
      <template #cell-value="{ row }">
        <div v-if="isEditing(row)" class="request-value-editor">
          <!-- How the value is supplied sits next to the value it decides. -->
          <el-select v-model="source" aria-label="值来源" class="request-source" :disabled="controlsDisabled">
            <el-option v-if="row.has_value && row.secret && secret" label="保留原值" value="keep" />
            <el-option v-if="!row.resource" label="填写值" value="value" />
            <el-option label="绑定资源" value="binding" />
            <el-option label="设为待填写" value="unset" />
          </el-select>
          <EnvironmentConfigValueField v-if="source === 'value'" inline :model-value="value" :secret="secret"
            :type="row.type" :choices="(row.choices || []).map((c: LegacyFields | string) => typeof c === 'string' ? { label: c, value: c } : c)"
            label="申请参数值" :disabled="controlsDisabled" @update:model-value="value = String($event ?? '')" />
          <div v-else-if="source === 'binding'" class="catalog-controls">
            <el-select v-model="targetKeys" aria-label="资源版本" multiple filterable collapse-tags
              :disabled="controlsDisabled" :loading="loadingOptions" :multiple-limit="row.category === 'architecture' ? 0 : 1">
              <el-option v-for="item in possible" :key="targetKey(item)" :value="targetKey(item)"
                :label="item.name + ' · ' + item.type + ' · ' + (retainedPin(item)?.version ?? item.version)" />
            </el-select>
            <el-select v-if="availableFields.length && row.category !== 'architecture'" v-model="field" aria-label="资源属性"
              :disabled="controlsDisabled" clearable placeholder="资源名称">
              <el-option v-for="item in availableFields" :key="item" :value="item" />
            </el-select>
            <div v-if="updatedTargets.length" class="catalog-versions">
              <el-button v-for="target in updatedTargets" :key="targetKey(target)" link type="primary"
                :disabled="controlsDisabled" :title="target.name + ' · 已固定 ' + originalPin(target)?.version + '，可用 ' + target.version"
                @click="toggleVersion(target)">{{ refreshKeys.includes(targetKey(target)) ? '保留固定版本' : '使用当前版本' }}</el-button>
            </div>
          </div>
          <span v-else class="muted">{{ source === 'keep' ? '已设置' : '待填写' }}</span>
        </div>
        <span v-else-if="fixedApp && !row.bindings.length && localNames(row).length">{{ localNames(row).join('、') }}</span>
        <span v-else-if="!row.bindings.length && (fixedApp || !row.has_value)" class="empty-dash">—</span>
        <template v-else>{{ row.bindings.length
          ? row.bindings.map((b: LegacyFields) => b.name + ' · ' + b.version).join('、')
          : row.secret ? '已设置' : row.value === '' ? '空字符串' : row.value }}</template>
      </template>
      <template #cell-description="{ row }">
        <div v-if="isEditing(row) && customRequest" class="catalog-controls">
          <EnvironmentConfigValueField inline :model-value="description" label="申请参数说明" placeholder="说明"
            :disabled="controlsDisabled" @update:model-value="description = String($event ?? '')" />
          <el-switch v-model="secret" aria-label="敏感参数" active-text="敏感"
            :disabled="controlsDisabled || !managesSecrets" @change="changeSecret" />
        </div>
        <span v-else>{{ row.description || '—' }}</span>
      </template>
      <template #cell-enabled="{ row }">
        <el-tag v-if="fixedApp" size="small" effect="light" disable-transitions
          :type="row.enabled && row.bindings.length ? 'success' : localNames(row).length ? 'primary' : 'info'">{{ row.enabled && row.bindings.length ? '应用已关联' : localNames(row).length ? '实例已关联' : '待关联' }}</el-tag>
        <el-switch v-else-if="isEditing(row)" v-model="enabled" aria-label="启用" :disabled="controlsDisabled" />
        <el-tag v-else size="small" effect="light" disable-transitions
          :type="row.support === 'inventory' ? 'info' : !row.enabled ? 'info' : row.has_value || row.bindings.length ? 'success' : 'warning'">{{ row.support === 'inventory' ? '登记项' : !row.enabled ? '未启用' : row.has_value || row.bindings.length ? '已启用' : '待填写' }}</el-tag>
      </template>
      <template #actions="{ row }">
        <template v-if="isEditing(row)">
          <el-button v-if="customRequest && row.enabled" link type="danger" aria-label="移除申请参数" title="移除申请参数"
            :disabled="controlsDisabled || loadingOptions" @click="removeParameter">移除</el-button>
          <el-button size="small" :disabled="controlsDisabled" @click="closeEdit">取消</el-button>
          <el-button size="small" type="primary" :loading="busy" :disabled="!dirty || loadingOptions || !!optionsError || changingEditor" @click="save()">保存</el-button>
        </template>
        <template v-else-if="writable(row)">
          <el-button link type="primary" :disabled="controlsDisabled || editingRequest" @click="edit(row)">
            {{ fixedApp ? '编辑关联' : fixedCategory === 'request' ? '编辑' : '配置' }}
          </el-button>
          <el-button v-if="row.can_recycle && !fixedApp" link class="quiet-danger" :disabled="controlsDisabled || editingRequest" @click="recycleField(row)">删除</el-button>
        </template>
      </template>
    </DataTable>
  </div>
</template>

<style scoped>
.binding-summary { display: flex; flex-wrap: wrap; gap: 4px 16px; margin: 0 0 10px; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.binding-summary strong { color: var(--hi-text-1); font-weight: 600; font-variant-numeric: tabular-nums; }
.binding-summary .is-pending, .binding-summary .is-pending strong { color: var(--hi-warning-text); }
.request-value-editor { display: flex; align-items: flex-start; gap: 6px; min-width: 0; }
.request-value-editor > .request-source { flex: none; width: 112px; }
.request-value-editor > :not(.request-source) { flex: 1; min-width: 0; }
.catalog-feedback { margin-bottom: 12px; }
.type-key { display: block; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 18px; }
.catalog-controls { display: flex; align-items: center; gap: 8px; }
.catalog-controls > .el-select { flex: 1 1 0; min-width: 0; }
.catalog-versions { display: flex; flex-wrap: wrap; gap: 6px; }
.catalog-versions .el-button { margin: 0; }
</style>
