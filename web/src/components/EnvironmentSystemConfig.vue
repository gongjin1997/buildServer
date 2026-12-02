<script setup lang="ts">
import SystemConfigValueCell from './SystemConfigValueCell.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { useListLocation } from '@/composables/useListLocation'
import { useEnvironmentUnits } from '@/composables/useEnvironmentUnits'
import { useSystemConfigFilters } from '@/composables/useSystemConfigFilters'
import { useConfigBatch } from '@/composables/useConfigBatch'
import { useRevealedSecrets } from '@/composables/revealedSecrets'
import { confirmAction, useDraft } from '@/composables/workflow'
import { recycleObject } from '@/composables/useRecycle'
import { errorMessage } from '@/domain/format'
import {
  blankDraft, choiceOptions, configKinds, initialRowValue, isFileKind, isUnitScopedView, kindLabel, rowDraft,
  rowState, secretRow, sourceLabel, splitList, unitSecretOverride, valueLabel, versionFor,
  type SystemConfigDraft, type SystemConfigRow, type SystemConfigView, type SystemConfigWrite,
} from '@/domain/systemConfig'
import type { TableHandle } from '@/components/dataTable'
import DataTable from './DataTable.vue'
import EmptyState from './EmptyState.vue'
import EnvironmentCertificateReferences from './EnvironmentCertificateReferences.vue'
import EnvironmentConfigCopyDialog from './EnvironmentConfigCopyDialog.vue'
import EnvironmentConfigTransfer from './EnvironmentConfigTransfer.vue'
import EnvironmentConfigValueField from './EnvironmentConfigValueField.vue'
import SystemConfigCreateDialog from './SystemConfigCreateDialog.vue'
import SystemConfigSearch from './SystemConfigSearch.vue'
import Certificates from '@/views/Certificates.vue'

// Configuration of one environment, or of one deployment unit in it. Search state lives in the URL
// (useSystemConfigFilters), unit choices come from the environment's unit catalog (useEnvironmentUnits), and
// batch edits are staged by useConfigBatch; this component keeps the row editor.
const props = defineProps<{
  environmentId: number
  view: SystemConfigView
  // Embedded in a deployment unit's page: the unit is fixed and the unit pickers are hidden.
  fixedUnit?: number
}>()
const session = useSession()
const route = useRoute()
const router = useRouter()
const base = computed(() => '/api/environments/' + props.environmentId)
const endpoint = computed(() => base.value + '/system-config')
const list = useListLocation(() => 'system_' + props.view + '_')
const unitScoped = computed(() => isUnitScopedView(props.view))
const unitId = computed(() => !unitScoped.value ? undefined : props.fixedUnit || Number(route.query.unit_id) || undefined)

const unitCatalog = useEnvironmentUnits(() => unitScoped.value ? props.environmentId : undefined)
const { units, unitOptions, appOptions } = unitCatalog
const unitLoading = unitCatalog.loading
const unitError = unitCatalog.error
const choice = computed(() => units.value.find((row) => row.id === unitId.value))
const search = useSystemConfigFilters({
  view: () => props.view, fixedUnit: () => props.fixedUnit, list, unitId, choice, units, unitOptions,
  catalog: () => unitCatalog.catalog.value,
})
const { filters, unitDraft, appDraft, eligibleUnits, visibleTextFilters, params, activeAdvanced, filledAdvanced } = search
// The unit view opens on the first unit instead of an empty page asking for one.
watch([() => props.view, () => units.value.length, unitLoading], () => {
  if (props.view !== 'unit' || props.fixedUnit || route.query.unit_id || unitLoading.value) return
  const first = eligibleUnits.value[0]?.value ?? units.value[0]?.id
  if (first) void router.replace({ query: { ...route.query, unit_id: String(first) } })
}, { immediate: true })

const globalWrite = computed(() => session.environment(props.environmentId, 'environment.config'))
const unitWrite = computed(() => !!choice.value && session.scoped('namespace', choice.value.namespace_id, 'service.config'))
const editable = computed(() => unitId.value ? unitWrite.value : globalWrite.value)
const validView = computed(() => (props.view !== 'unit' && !unitId.value) || !!choice.value)
const imageOnly = computed(() => choice.value?.mode === 'image_only' || choice.value?.mode === 'image-only')
const canWriteConfig = computed(() =>
  editable.value && !imageOnly.value &&
  (props.view !== 'sensitive' || !!unitId.value || session.environment(props.environmentId, 'secret.manage')),
)
const certificateWrite = computed(() => globalWrite.value && session.can('certificate.manage'))
const certificateView = computed(() => session.can('certificate.view'))
const certificateTransferWrite = computed(() => certificateView.value && (unitId.value
  ? unitWrite.value : globalWrite.value || session.can('service.config')))
const table = ref<TableHandle>()
const certificateTable = ref<InstanceType<typeof Certificates>>()
const certificateRefs = ref<InstanceType<typeof EnvironmentCertificateReferences>>()
async function reload() {
  if (selected.value) {
    if (!await confirmEditorChange()) return
    closeEditor()
  }
  if (unitScoped.value) void unitCatalog.reload()
  await Promise.all([table.value?.reload(), certificateTable.value?.reload(), certificateRefs.value?.reload()])
}
defineExpose({ reload })

const kindChoices = computed(() => configKinds.filter((kind) => (props.view === 'sensitive') === kind.value.startsWith('secret_')))
const columns = [
  { field: 'key', title: '配置键', minWidth: 230 },
  { field: 'value', title: '值', minWidth: 180 },
  { field: 'enabled', title: '状态', minWidth: 92 },
  { field: 'description', title: '描述', minWidth: 210 },
  { field: 'groups', title: '分组', minWidth: 110 },
]
const label = computed(() => ({
  global: '全局配置',
  control: '控制配置（锁定）',
  unit: '部署单元配置',
  sensitive: '敏感配置',
  certificates: '证书配置',
})[props.view])
const transferView = computed<'global' | 'unit' | 'sensitive' | undefined>(() =>
  props.view === 'certificates' ? undefined : props.view === 'control' ? 'global' : props.view,
)
const copyView = computed<'global' | 'control' | 'sensitive' | undefined>(() =>
  props.view === 'global' || props.view === 'control' || (props.view === 'sensitive' && !unitId.value) ? props.view : undefined,
)
const copyDialogOpen = shallowRef(false)
const canCopyFromEnv = computed(() => !!copyView.value && globalWrite.value && (props.view !== 'sensitive' || session.environment(props.environmentId, 'secret.manage')))
const canEffectConfig = computed(() => !!session.user?.deploy_enabled && session.environment(props.environmentId, 'environment.config'))
function openConfigEffect() {
  if (props.fixedUnit) void router.push({ path: '/environments/' + props.environmentId, query: { tab: 'release', panel: 'releases', open_preview: '1' } })
  else void router.push({ query: { ...route.query, tab: 'release', panel: 'releases', open_preview: '1' } })
}
const selectedUnitLabel = computed(() => unitOptions.value.find((item) => item.value === unitId.value)?.label)
const transferTarget = computed(() => selectedUnitLabel.value ? label.value + ' · ' + selectedUnitLabel.value : label.value)
const rowValueLabel = (row: SystemConfigRow) => valueLabel(props.view, row)
// A snapshot value read from the namespace's shared files is the same for every unit of that namespace.
const sharedFileRow = (row: SystemConfigRow) => /application-(global|iac)\.properties/.test(row.description || '')
const rowSourceLabel = (row: SystemConfigRow) => sourceLabel(row, unitId.value)

const selected = ref<SystemConfigRow>()
const draft = ref<SystemConfigDraft>(blankDraft())
const visible = shallowRef(false)
const busy = shallowRef(false)
const error = shallowRef('')
const changingEditor = shallowRef(false)
const { values: revealedValues, show: showRevealed, hide: hideRevealedRow, hideAll: hideRevealed } = useRevealedSecrets()
const revealingId = shallowRef<number>()
const canRevealSecret = computed(() =>
  unitId.value && choice.value
    ? session.scoped('namespace', choice.value.namespace_id, 'secret.view')
    : session.environment(props.environmentId, 'secret.view'),
)
const batch = useConfigBatch(() => endpoint.value, () => unitId.value)
const { active: batchMode, changes: batchChanges, busy: batchBusy, error: batchError, pendingBody } = batch
const controlsDisabled = computed(() => busy.value || changingEditor.value || batch.busy.value)
const isEditing = (row: SystemConfigRow) => selected.value?.id === row.id
const { clean, allowed } = useDraft(draft, {
  watchQuery: (key) => (!!selected.value || visible.value) && key.startsWith('system_' + props.view + '_'),
  canNavigate: () => !busy.value && !changingEditor.value && !batch.busy.value,
})
const canBatch = computed(() => validView.value && canWriteConfig.value && props.view !== 'certificates')
const copying = shallowRef(false)
const isReference = computed(() => props.view === 'sensitive' && !!unitId.value)
const isSecret = computed(() => props.view === 'sensitive' || !!selected.value && secretRow(selected.value))
const isInventory = computed(() => selected.value?.support === 'inventory')
const maySetUnitSecret = computed(() => isReference.value && !!choice.value
  && session.scoped('namespace', choice.value.namespace_id, 'secret.manage'))
const addable = computed(() => canWriteConfig.value && (!isReference.value || maySetUnitSecret.value))
const selectedFile = computed(() => isFileKind(draft.value.kind || selected.value?.kind))
const canRestore = computed(() => !!unitId.value && !!selected.value?.overridden && !selected.value.locked
  && (!isReference.value || maySetUnitSecret.value && unitSecretOverride(selected.value)))
const contextKey = computed(() => [props.environmentId, props.view, unitId.value].join('/'))
const valueChoices = computed(() => choiceOptions(selected.value))
const editorContext = shallowRef('')
watch(contextKey, () => {
  closeEditor()
  hideRevealed()
  batch.reset()
})
watch(() => JSON.stringify([list.page.value, list.size.value, params.value]), () => {
  hideRevealed()
  if (selected.value) closeEditor()
})

function closeEditor() {
  visible.value = false
  selected.value = undefined
  draft.value = blankDraft()
  error.value = ''
  clean()
}
function onEditorKey(event: KeyboardEvent) {
  if (!selected.value || controlsDisabled.value || event.isComposing) return
  const target = event.target as HTMLElement | null
  if (!target?.closest('.editing-record')) return
  if (event.key === 'Escape') {
    event.preventDefault()
    void cancelEditor()
  } else if (event.key === 'Enter' && !target.closest('.el-select') &&
    (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' && (event.ctrlKey || event.metaKey))) {
    // Enter saves from a one-line field; a multi-line value needs Ctrl/⌘ + Enter so Enter can add a line.
    event.preventDefault()
    void persist()
  }
}
async function cancelEditor() {
  if (await confirmEditorChange()) closeEditor()
}
async function revealSecret(row: SystemConfigRow) {
  if (!canRevealSecret.value || revealingId.value === row.id) return
  if (row.id in revealedValues.value) {
    hideRevealedRow(row.id)
    return
  }
  revealingId.value = row.id
  try {
    const revealPath = endpoint.value + '/' + row.id + '/reveal' + (unitId.value ? '?unit_id=' + unitId.value : '')
    const target = contextKey.value
    const res = await api.post<{ value?: string }>(revealPath, { unit_id: unitId.value })
    if (target === contextKey.value && pageRows.value.some(item => item.id === row.id)) showRevealed(row.id, res.value ?? '')
  } catch (e) {
    ElMessage.error(errorMessage(e, '无法读取敏感配置明文'))
  } finally {
    if (revealingId.value === row.id) revealingId.value = undefined
  }
}
async function confirmEditorChange() {
  if (busy.value || batch.busy.value || changingEditor.value) return false
  changingEditor.value = true
  try { return await allowed() }
  finally { changingEditor.value = false }
}
function updateRowValue(value: string | number | boolean | undefined) {
  const row = selected.value
  if (!row) return
  draft.value.value = String(value ?? '')
  draft.value.valueMode = row.has_value && draft.value.value === initialRowValue(props.view, row) ? 'keep' : 'replace'
}
function keepRowValue() {
  if (!selected.value) return
  draft.value.value = initialRowValue(props.view, selected.value)
  draft.value.valueMode = 'keep'
}
async function open(row?: SystemConfigRow) {
  if (row && (!canWriteConfig.value || !editableRow(row) || selected.value?.id === row.id)) return
  if (!await confirmEditorChange()) return
  copying.value = false
  editorContext.value = contextKey.value
  selected.value = row
  const artifactKey = route.query.artifact_key === list.value('key') ? String(route.query.artifact_key || '') : ''
  draft.value = row ? rowDraft(props.view, row) : blankDraft(kindChoices.value[0]?.value, props.view === 'control', artifactKey)
  if (row && secretRow(row) && !row.has_value && !isReference.value) draft.value.valueMode = 'replace'
  const pending = batch.active.value && row ? batch.pendingBody(row) : undefined
  if (pending && !pending.inherit) {
    if ('value' in pending) Object.assign(draft.value, { valueMode: 'replace', value: String(pending.value ?? '') })
    if (pending.enabled !== undefined) draft.value.enabled = pending.enabled
    if (pending.locked !== undefined) draft.value.locked = pending.locked
    if (pending.description !== undefined) draft.value.description = pending.description
    if (pending.groups !== undefined) draft.value.groupsText = pending.groups.join('、')
    if (pending.flows !== undefined) draft.value.flowsText = pending.flows.join('、')
    if (pending.referenced !== undefined) draft.value.referenced = pending.referenced
  }
  error.value = ''
  clean()
  visible.value = !row
  return true
}
async function copy(row: SystemConfigRow) {
  if (!await open()) return
  copying.value = true
  const value = row.has_value && row.value != null ? row.value : ''
  draft.value = {
    ...draft.value, key: row.key + '_COPY', kind: row.kind, description: row.description || '',
    value: typeof value === 'object' ? JSON.stringify(value) : String(value),
    enabled: !!row.enabled, filename: row.filename || '', mount_path: row.mount_path || '',
  }
  clean()
}
const inlineEditable = (row: SystemConfigRow) => batch.active.value && canBatch.value && editableRow(row) && !secretRow(row) && row.support !== 'inventory'
const inlineValue = (row: SystemConfigRow) => {
  const pending = batch.pendingBody(row)?.value
  if (pending !== undefined) return String(pending)
  return row.has_value ? String(row.value ?? '') : ''
}
const pageRows = shallowRef<SystemConfigRow[]>([])
const checked = ref(new Map<number, SystemConfigRow>())
const selectable = (row: SystemConfigRow) => editableRow(row) && row.support !== 'inventory' && !(isReference.value && row.required)
const eligiblePage = computed(() => pageRows.value.filter(selectable))
const pageSelected = computed(() => eligiblePage.value.length > 0 && eligiblePage.value.every(row => checked.value.has(row.id)))
function checkRow(row: SystemConfigRow, on: boolean) {
  if (on) checked.value.set(row.id, row)
  else checked.value.delete(row.id)
}
function stageSelected(on: boolean) {
  for (const row of checked.value.values()) batch.setInline(row, isReference.value ? 'referenced' : 'enabled', on)
  checked.value.clear()
}
watch([contextKey, batchMode, () => JSON.stringify(params.value)], () => checked.value.clear())
async function saveBatch() {
  if (!canBatch.value || selected.value) return
  const saved = await batch.save()
  if (saved === undefined) return
  await table.value?.reload()
  ElMessage.success('已保存 ' + saved + ' 项配置')
}
function editableRow(row: SystemConfigRow) {
  if (row.read_only_source) return false
  if (isReference.value) return row.support !== 'inventory' && (!row.required || maySetUnitSecret.value && !row.locked)
  return !unitId.value || (!row.locked && row.support !== 'inventory')
}
/** The write body for the open editor, or an error message. Undefined body: nothing changed. */
function editorBody(row: SystemConfigRow | undefined, inherit: boolean): { body?: SystemConfigWrite; problem?: string } {
  const input = draft.value
  const unit = unitId.value
  const body: SystemConfigWrite = { unit_id: unit }
  if (row) {
    body.base_version = versionFor(row)
    if (inherit) {
      body.inherit = true
      if (isReference.value) body.referenced = true
      return { body }
    }
    if (isReference.value) {
      body.referenced = row.required || input.referenced
      if (maySetUnitSecret.value && !row.locked && input.value) {
        body.value = input.value
        body.referenced = true
      }
      return { body }
    }
    if (input.valueMode === 'replace') {
      if (isSecret.value && !input.value) return { problem: '请填写新的敏感值' }
      body.value = input.value
    }
    if (input.enabled !== !!row.enabled) body.enabled = input.enabled
    if (!unit && input.locked !== !!row.locked) body.locked = input.locked
    if (!unit && input.description.trim() !== String(row.description || '').trim()) body.description = input.description.trim()
    if (!unit && input.groupsText !== (row.groups || []).join('、')) body.groups = splitList(input.groupsText)
    if (!unit && input.flowsText !== (row.flows || []).join('、')) body.flows = splitList(input.flowsText)
    return { body: Object.keys(body).length === 2 ? undefined : body }
  }
  const key = input.key.trim()
  if (!key) return { problem: '请填写配置键' }
  if (selectedFile.value && (!input.filename.trim() || !input.mount_path.trim().startsWith('/'))) return { problem: '请填写文件名和绝对挂载路径' }
  if (isSecret.value && !input.value) return { problem: '请填写敏感值' }
  Object.assign(body, {
    key, kind: input.kind, description: input.description.trim(), value: input.value, enabled: input.enabled,
    ...(input.groupsText.trim() ? { groups: splitList(input.groupsText) } : {}),
    ...(input.flowsText.trim() ? { flows: splitList(input.flowsText) } : {}),
  })
  if (!unit) body.locked = input.locked
  if (isReference.value) body.referenced = true
  if (selectedFile.value) {
    body.filename = input.filename.trim()
    body.mount_path = input.mount_path.trim()
  }
  return { body }
}
async function persist(inherit = false) {
  if (busy.value || changingEditor.value || !canWriteConfig.value || editorContext.value !== contextKey.value) return
  const row = selected.value
  if (row && !editableRow(row)) return
  error.value = ''
  const { body, problem } = editorBody(row, inherit)
  if (problem) {
    error.value = problem
    return
  }
  if (!body) {
    if (row && batch.active.value) batch.unstage('id/' + row.id)
    closeEditor()
    return
  }
  if (batch.active.value && canBatch.value) {
    batch.stage(row ? 'id/' + row.id : 'new/' + body.key, row?.key || body.key || '', { ...(row && { id: row.id }), ...body })
    closeEditor()
    return
  }
  busy.value = true
  try {
    if (row) await api.put(endpoint.value + '/' + row.id, body)
    else await api.post(endpoint.value, body)
    if (row) hideRevealedRow(row.id)
    if (editorContext.value !== contextKey.value) return
    closeEditor()
    await table.value?.reload()
    ElMessage.success(inherit ? '已恢复环境继承' : '配置已保存')
  } catch (e) {
    if (editorContext.value === contextKey.value) error.value = e instanceof Error ? e.message : '配置保存失败'
  } finally {
    busy.value = false
  }
}
async function restoreCommon(row: SystemConfigRow) {
  if (busy.value || !globalWrite.value || !row.has_common || !await confirmAction('恢复公共默认值？', row.key)) return
  busy.value = true
  try { await api.put(endpoint.value + '/' + row.id, { base_version: row.base_version, inherit_common: true }); await table.value?.reload(); ElMessage.success('已恢复公共默认值') }
  catch (e) { error.value = errorMessage(e, '恢复公共默认失败') }
  finally { busy.value = false }
}
function canCopyRow(row: SystemConfigRow) {
  return canBatch.value && !batch.busy.value && !secretRow(row) && !row.locked && !row.read_only_source && row.support !== 'inventory' && row.category !== 'structure' && ['file','env'].includes(row.kind)
}
async function restore() {
  const title = isReference.value ? '恢复环境敏感引用？' : '恢复环境继承？'
  if (await confirmAction(title, '将移除该部署单元对此项的覆盖。')) await persist(true)
}
async function recycleField(row: SystemConfigRow) {
  if (row.can_recycle && !batch.active.value && await allowed() && await recycleObject('config_field', row.id)) await reload()
}
</script>

<template>
  <div class="stack" @keydown="onEditorKey">
    <template v-if="view === 'certificates'">
      <Certificates
        :environment-id="environmentId"
        v-if="certificateView"
        ref="certificateTable"
        :endpoint="base + '/certificates'"
        :can-manage="certificateWrite"
        :units="unitOptions"
        :units-loading="unitLoading"
        :invalid-unit="!!unitId && !unitLoading && !choice"
        embedded
      >
        <template #filter-status>
          <el-alert v-if="unitError" :title="unitError" type="error" :closable="false" show-icon>
            <el-button link type="primary" @click="unitCatalog.reload()">重试</el-button>
          </el-alert>
          <el-alert v-else-if="!unitLoading && unitId && !choice" title="该部署单元不在此环境或不可访问" type="warning" :closable="false" />
          <el-alert v-else-if="imageOnly" title="镜像纳管单元使用线上证书引用。" type="info" :closable="false" />
        </template>
        <template #operations>
          <div v-if="validView && !imageOnly" class="env-tool-group" role="group" aria-label="证书挂载导入导出">
            <EnvironmentConfigTransfer :environment-id="environmentId" view="certificates" compact :unit-id="unitId"
              :target="selectedUnitLabel ? '证书挂载 · ' + selectedUnitLabel : '环境内的证书挂载'"
              :query="typeof route.query.certificates_q === 'string' ? route.query.certificates_q : undefined"
              :kind="typeof route.query.certificates_kind === 'string' ? route.query.certificates_kind : undefined"
              :writable="certificateTransferWrite" @applied="reload" />
          </div>
        </template>
      </Certificates>
      <EmptyState v-else title="当前账号没有证书查看权限" />
      <EnvironmentCertificateReferences
        v-if="certificateView && choice && !imageOnly"
        ref="certificateRefs"
        :environment-id="environmentId"
        :unit-id="choice.id"
        :writable="unitWrite && session.can('certificate.view')"
      />
    </template>
    <!-- @vue-generic {SystemConfigRow} -->
    <DataTable
      v-else
      :key="contextKey"
      ref="table"
      :aria-label="label"
      :endpoint="endpoint"
      :params="params"
      hide-index
      @loaded="pageRows = $event.items"
      :columns="columns"
      :action-width="selected ? 174 : 128"
      :inactive="!validView || imageOnly && view !== 'unit'"
      :current-page="list.page.value"
      :page-size="list.size.value"
      :editing-row-key="selected?.id"
      inline-edit
      empty-title="暂无配置项"
      @paginate="list.paginate"
    >
      <template #filters>
        <SystemConfigSearch v-if="view !== 'unit' || units.length || unitLoading"
          v-model:filters="filters" v-model:unit="unitDraft" v-model:app="appDraft"
          :view="view" :fixed-unit="fixedUnit" :expandable="validView && (!imageOnly || view === 'unit')"
          :applied-advanced="activeAdvanced" :filled-advanced="filledAdvanced"
          :show-fields="view !== 'unit' || validView" :app-options="appOptions" :eligible-units="eligibleUnits"
          :unit-options="unitOptions" :unit-loading="unitLoading" :kinds="kindChoices" :text-filters="visibleTextFilters"
          @submit="search.apply()" @reset="search.apply(true)" @change-app="search.changeApp" />
        <el-alert v-if="unitError && validView && !imageOnly" :title="unitError" type="error" :closable="false" show-icon>
          <el-button link type="primary" @click="unitCatalog.reload()">重试</el-button>
        </el-alert>
      </template>
      <template #empty v-if="!validView || imageOnly && view !== 'unit'">
        <el-alert v-if="unitError" :title="unitError" type="error" :closable="false" show-icon>
          <el-button link type="primary" @click="unitCatalog.reload()">重试</el-button>
        </el-alert>
        <el-alert v-else-if="imageOnly" title="此部署单元已纳管镜像。可在部署单元页发起整套配置接管。" type="info" :closable="false" show-icon />
        <EmptyState
          v-else-if="!unitLoading"
          :title="unitId ? '该部署单元不在此环境或不可访问' : units.length ? '选择部署单元查看配置' : '当前环境暂无部署单元'"
        >
          <RouterLink v-if="!units.length && !fixedUnit" :to="{ query: { ...route.query, tab: 'units', panel: 'units' } }">前往部署单元</RouterLink>
        </EmptyState>
      </template>
      <template #operations>
        <RouterLink v-if="route.query.artifact_key && unitId" :to="{path:'/environments/'+environmentId+'/services/'+unitId,query:{tab:'workload',sub:'manifest'}}">返回对象预览</RouterLink>
        <div v-if="addable || canBatch" class="env-tool-group" role="group" aria-label="配置修改">
          <el-button v-if="addable && !batchMode" type="primary" :disabled="batchBusy" @click="open()">新增配置项</el-button>
          <el-button v-if="canBatch && !batchMode" :disabled="!!selected" @click="batchMode = true">批量修改</el-button>
          <!-- Batch mode keeps only its own actions, so the page shows what will be saved and how to leave. -->
          <template v-if="batchMode">
            <el-button type="primary" :disabled="!batchChanges.length || visible || !!selected" :loading="batchBusy" @click="saveBatch">保存 {{ batchChanges.length }} 项修改</el-button>
            <el-button :disabled="batchBusy || !!selected" @click="batch.stop()">退出批量</el-button>
          </template>
        </div>
        <div v-if="transferView && !batchMode" class="env-tool-group" role="group" aria-label="配置工具与生效">
          <EnvironmentConfigTransfer :environment-id="environmentId" :view="transferView" compact
            :target="transferTarget" :unit-id="unitId" :category="list.value('category')" :query="list.value('q')"
            :flow="list.value('flow')" :group="list.value('group')" :config-key="list.value('key')"
            :description="list.value('description')" :state="view === 'control' ? 'locked' : list.value('state')"
            :kind="view === 'sensitive' ? list.value('kind') : undefined"
            :config-value="view !== 'sensitive' ? list.value('value') : undefined"
            :writable="canWriteConfig && !batchMode && !selected" @applied="reload">
            <template #menu>
              <el-dropdown-item v-if="canCopyFromEnv" :disabled="batchMode || !!selected" @click="copyDialogOpen = true">跨环境复制</el-dropdown-item>
              <el-dropdown-item @click="router.push({path:'/environments/'+environmentId,query:{tab:'tools',panel:'inputs',unit_id:unitId}})">查看渲染模板</el-dropdown-item>
            </template>
          </EnvironmentConfigTransfer>
          <el-button v-if="canEffectConfig" type="primary" plain :disabled="batchMode || !!selected" @click="openConfigEffect">配置生效</el-button>
        </div>
      </template>
      <template #feedback>
        <el-alert v-if="selected && error" class="config-feedback" :title="error" type="error" show-icon :closable="false" />
        <div v-if="batchMode" class="batch-feedback">
          <el-alert v-if="batchError" type="error" :title="batchError" :closable="false" />
          <div class="env-tool-group batch-select">
            <el-checkbox :model-value="pageSelected" :indeterminate="!pageSelected && eligiblePage.some(row => checked.has(row.id))" :disabled="batchBusy || !eligiblePage.length"
              @update:model-value="eligiblePage.forEach(row => checkRow(row, !!$event))">选择本页</el-checkbox>
            <span>已选 {{ checked.size }} 项</span>
            <el-button size="small" :disabled="!checked.size || batchBusy || !!selected" @click="stageSelected(true)">{{ isReference ? '批量引用' : '批量启用' }}</el-button>
            <el-button size="small" :disabled="!checked.size || batchBusy || !!selected" @click="stageSelected(false)">{{ isReference ? '取消引用' : '批量停用' }}</el-button>
          </div>
          <div v-if="batchChanges.length" class="env-tool-group" aria-label="待保存配置">
            <el-tag v-for="(change, index) in batchChanges" :key="change.key" :closable="!batchBusy" @close="batchChanges.splice(index, 1)">{{ change.label }}</el-tag>
          </div>
        </div>
      </template>

      <template #cell-key="{ row }">
        <div class="key-line">
          <el-checkbox v-if="batchMode && selectable(row)" :model-value="checked.has(row.id)" :aria-label="'选择 ' + row.key"
            :disabled="batchBusy" @update:model-value="checkRow(row, !!$event)" />
          <span class="config-key">{{ row.key }}</span>
        </div>
      </template>
      <template #cell-description="{ row }">
        <el-input v-if="isEditing(row) && !unitId" v-model="draft.description" aria-label="描述" :disabled="controlsDisabled" />
        <span v-else>{{ row.description || (row.label !== row.key && row.label) || '—' }}</span>
      </template>
      <template #cell-groups="{ row }">
        <el-input v-if="isEditing(row) && !unitId && !row.has_common" v-model="draft.groupsText" aria-label="分组" placeholder="多个分组用逗号分隔" :disabled="controlsDisabled" />
        <span v-else :title="row.flows?.join('、')">{{ row.groups?.join('、') || '—' }}</span>
      </template>
      <template #cell-value="{ row }">
        <div v-if="isEditing(row)" class="config-controls">
          <template v-if="isReference">
            <el-input v-if="maySetUnitSecret && !row.locked" v-model="draft.value" type="password" autocomplete="new-password"
              aria-label="单元敏感值" placeholder="留空保留当前值" :disabled="controlsDisabled" />
            <span v-else>{{ rowValueLabel(row) }}</span>
          </template>
          <template v-else-if="isSecret">
            <el-select v-if="row.has_value" v-model="draft.valueMode" aria-label="值操作" :disabled="controlsDisabled">
              <el-option :label="'保留 · ' + rowValueLabel(row)" value="keep" />
              <el-option :label="unitId && !row.overridden ? '填写覆盖值' : '填写新值'" value="replace" />
            </el-select>
            <EnvironmentConfigValueField v-if="draft.valueMode === 'replace'" v-model="draft.value" inline
              :choices="valueChoices" :type="row.type" secret :disabled="controlsDisabled" />
          </template>
          <template v-else>
            <EnvironmentConfigValueField inline :model-value="draft.value" :choices="valueChoices" :type="row.type"
              :placeholder="draft.value === '' ? (row.has_value || draft.valueMode === 'replace' ? '空字符串' : '待填写') : undefined"
              :disabled="controlsDisabled" @update:model-value="updateRowValue" />
            <el-button v-if="row.preset_value && draft.value !== row.preset_value" link type="primary" :disabled="controlsDisabled"
              :title="row.preset_value" @click="updateRowValue(row.preset_value)">采用预置值</el-button>
            <el-button v-if="draft.valueMode === 'replace'" link type="primary" :disabled="controlsDisabled" @click="keepRowValue">还原输入</el-button>
            <el-button v-else-if="!row.has_value && !valueChoices.length && row.type !== 'boolean'"
              link type="primary" :disabled="controlsDisabled" @click="draft.valueMode = 'replace'">设为空字符串</el-button>
            <el-button v-else-if="unitId && !row.overridden && row.has_value"
              link type="primary" :disabled="controlsDisabled" @click="draft.valueMode = 'replace'">设为覆盖值</el-button>
          </template>
        </div>
        <SystemConfigValueCell v-else :row="row" :view="view" :batch-value="inlineEditable(row) ? inlineValue(row) : undefined"
          :batch-busy="batchBusy" :can-reveal-secret="canRevealSecret" :revealed="revealedValues[row.id]"
          :revealing="revealingId === row.id" @reveal="revealSecret(row)" @stage="batch.setInline(row, 'value', $event)" />
      </template>
      <template #cell-enabled="{ row }">
        <template v-if="isEditing(row)">
          <el-switch v-if="isReference" v-model="draft.referenced" aria-label="引用环境敏感配置"
            :title="row.required ? '预置要求引用' : row.has_value ? '发布时读取敏感值' : '敏感值补齐后才能发布该部署单元'"
            :disabled="controlsDisabled || row.required" />
          <el-switch v-else v-model="draft.enabled" class="config-switch" aria-label="启用" inline-prompt active-text="启用" inactive-text="停用" :disabled="controlsDisabled || isInventory" />
        </template>
        <el-switch v-else-if="inlineEditable(row)" :model-value="pendingBody(row)?.enabled ?? !!row.enabled"
          :aria-label="row.key + ' 启用'" :disabled="batchBusy" @update:model-value="batch.setInline(row, 'enabled', !!$event)" />
        <el-tag v-else-if="row.support === 'inventory'" type="info" size="small">登记项</el-tag>
        <el-tag v-else-if="isReference" :type="row.referenced ? 'success' : 'info'" size="small">
          {{ row.referenced ? unitSecretOverride(row) ? '单元敏感值' : '已引用' : '未引用' }}
        </el-tag>
        <el-tag v-else-if="row.source === '集群快照'" size="small" type="info">{{ !row.has_value ? '待核对' : sharedFileRow(row) ? '共享文件值' : '快照值' }}</el-tag>
        <el-tag v-else :type="rowState(row).tone" size="small">{{ rowState(row).label }}</el-tag>
        <el-switch v-if="isEditing(row) && !unitId && !isInventory" v-model="draft.locked" class="config-switch" aria-label="锁定环境值" inline-prompt active-text="锁定" inactive-text="未锁"
          title="锁定后部署单元不能覆盖此值" :disabled="controlsDisabled" />
        <small v-else-if="row.locked || row.inherits_common || row.observed || unitId || row.read_only_source" class="config-group muted" :title="kindLabel(row)">{{ row.observed && !row.locked ? '集群快照值' : rowSourceLabel(row) }}</small>
      </template>
      <template #actions="{ row }">
        <RouterLink v-if="row.read_only_source && row.source_url" :to="row.source_url">查看来源</RouterLink>
        <span v-else-if="row.read_only_source" class="muted">来源只读</span>
        <template v-else-if="isEditing(row)">
          <el-button v-if="canRestore" link type="primary" :disabled="controlsDisabled" @click="restore">{{ isReference ? '恢复环境引用' : '恢复继承' }}</el-button>
          <el-button size="small" :disabled="controlsDisabled" @click="cancelEditor">取消</el-button>
          <el-button size="small" type="primary" :loading="busy" :disabled="changingEditor || batchBusy" @click="persist()">{{ batchMode ? '加入待保存' : '保存' }}</el-button>
        </template>
        <el-button v-else-if="canWriteConfig && editableRow(row)" link type="primary" :disabled="busy || batchBusy || changingEditor" @click="open(row)">
          {{ isReference ? maySetUnitSecret && row.required ? '设置敏感值' : '设置引用' : '编辑' }}
        </el-button>
        <span v-else-if="canWriteConfig" class="muted">{{ isReference && row.required ? '预置要求引用' : row.support === 'inventory' ? '仅供登记' : '环境已锁定' }}</span>
        <el-dropdown v-if="selected?.id !== row.id && !batchMode && !row.read_only_source && (canCopyRow(row) || row.can_recycle || !unitId && globalWrite && editableRow(row))" trigger="click">
          <el-button link :aria-label="'更多 ' + row.key + ' 操作'">更多</el-button>
          <template #dropdown><el-dropdown-menu>
            <el-dropdown-item v-if="row.has_common" @click="router.push({path:'/environments/'+environmentId,query:{tab:'tools',panel:'common',common_q:row.key}})">公共默认值</el-dropdown-item>
            <el-dropdown-item @click="router.push({path:'/environments/'+environmentId,query:{tab:'tools',panel:'governance',reference_key:row.key}})">查看引用与废弃规则</el-dropdown-item>
            <el-dropdown-item v-if="canCopyRow(row)" @click="copy(row)">复制配置项</el-dropdown-item>
            <el-dropdown-item v-if="!unitId && globalWrite && row.has_common && !row.inherits_common" @click="restoreCommon(row)">恢复公共默认</el-dropdown-item>
            <el-dropdown-item v-if="row.can_recycle" divided class="danger-item" @click="recycleField(row)">删除配置项</el-dropdown-item>
          </el-dropdown-menu></template>
        </el-dropdown>
      </template>
    </DataTable>
    <SystemConfigCreateDialog
      v-model:draft="draft"
      :open="visible" :copying="copying" :batch="batchMode" :busy="busy" :error="error"
      :kinds="kindChoices" :secret="isSecret" :file="selectedFile" :unit-scoped="!!unitId" :before-close="allowed"
      @close="closeEditor" @save="persist()"
    />
    <EnvironmentConfigCopyDialog
      v-if="copyView"
      v-model="copyDialogOpen"
      :environment-id="environmentId"
      :view="copyView"
      @copied="reload"
    />
  </div>
</template>

<style scoped>
/* The editing row stacks its switches so both labels stay readable in the narrow status column. */
.config-switch { display: flex; width: fit-content; margin: 2px 0; }
.key-line { display:flex; align-items:center; gap:8px; }
.key-line .el-checkbox { margin:0; height:auto; }
.batch-select { flex-wrap:wrap; }
.config-group { display: block; line-height: 17px; overflow: hidden; text-overflow: ellipsis; }
.config-controls { display: flex; align-items: center; gap: 8px; }
.config-controls > .el-select { flex: 1 1 0; min-width: 0; }
.config-feedback { margin-bottom: 12px; }
.batch-feedback { display: grid; gap: 8px; margin-bottom: 12px; }
</style>
