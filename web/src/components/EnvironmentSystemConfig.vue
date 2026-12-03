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
import { useRowEditor } from '@/composables/list/useRowEditor'
import { useRevealedSecrets } from '@/composables/revealedSecrets'
import { confirmAction, useDraft } from '@/composables/workflow'
import { recycleObject } from '@/composables/useRecycle'
import { errorMessage } from '@/domain/format'
import {
  choiceOptions, configKeyPattern, configKinds, copiedItem, initialRowValue, isFileKind, isUnitScopedView, kindLabel, newItem,
  projectValuesLabel, rowDraft, rowState, secretRow, sourceLabel, splitList, unitSecretOverride, untouchedItem, valueLabel, versionFor,
  type SystemConfigDraft, type SystemConfigNewItem, type SystemConfigPageExtras, type SystemConfigRow, type SystemConfigView,
  type SystemConfigWrite,
} from '@/domain/systemConfig'
import type { SystemFieldsSaved } from '@/api/generated'
import type { TableColumn, TableHandle } from '@/components/dataTable'
import DataTable from './DataTable.vue'
import EmptyState from './EmptyState.vue'
import EnvironmentCertificateReferences from './EnvironmentCertificateReferences.vue'
import EnvironmentConfigCopyDialog from './EnvironmentConfigCopyDialog.vue'
import EnvironmentConfigTransfer from './EnvironmentConfigTransfer.vue'
import EnvironmentConfigValueField from './EnvironmentConfigValueField.vue'
import SystemConfigAddPanel from './SystemConfigAddPanel.vue'
import SystemConfigSearch from './SystemConfigSearch.vue'
import Certificates from '@/views/Certificates.vue'

// Configuration of one environment, or of one deployment unit in it, worked like 基础设施配置项: filters that apply
// as they change (state in the URL, useSystemConfigFilters), new items added in a panel above the list, and rows
// edited in the list, one at a time or the page's rows together in batch mode. Unit choices come from the
// environment's unit catalog (useEnvironmentUnits).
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
const { keyword, state, unitDraft, appDraft, eligibleUnits, states, linked, params } = search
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
  if (!await editor.leave()) return
  if (unitScoped.value) void unitCatalog.reload()
  await Promise.all([table.value?.reload(), certificateTable.value?.reload(), certificateRefs.value?.reload()])
}
defineExpose({ reload })

const kindChoices = computed(() => configKinds.filter((kind) => (props.view === 'sensitive') === kind.value.startsWith('secret_')))
// In batch mode the value and the switch of a row are edited in place; the other fields open with the row.
const columns: TableColumn<SystemConfigRow, SystemConfigDraft>[] = [
  { field: 'key', title: '配置键', minWidth: 230 },
  { field: 'value', title: '值', minWidth: 180, editor: {
    type: 'custom', props: ['value', 'valueMode'],
    when: (row, mode) => mode === 'row' || (!secretRow(row) && row.support !== 'inventory'),
  } },
  { field: 'enabled', title: '状态', minWidth: 92, editor: {
    type: 'custom', props: ['enabled', 'referenced'],
    when: (row, mode) => mode === 'row' || selectable(row),
  } },
  { field: 'description', title: '描述', minWidth: 210, editor: { type: 'text', batch: false, when: () => !unitId.value } },
  { field: 'groups', title: '分组', minWidth: 110, editor: {
    type: 'text', prop: 'groupsText', batch: false, placeholder: '多个分组用逗号分隔', when: row => !unitId.value && !row.has_common,
  } },
]
const label = computed(() => ({
  global: '全局配置',
  unit: '部署单元配置',
  sensitive: '敏感配置',
  certificates: '证书配置',
})[props.view])
const transferView = computed<'global' | 'unit' | 'sensitive' | undefined>(() =>
  props.view === 'certificates' ? undefined : props.view,
)
const copyView = computed<'global' | 'sensitive' | undefined>(() =>
  props.view === 'global' || (props.view === 'sensitive' && !unitId.value) ? props.view : undefined,
)
const copyDialogOpen = shallowRef(false)
const canCopyFromEnv = computed(() => !!copyView.value && globalWrite.value && (props.view !== 'sensitive' || session.environment(props.environmentId, 'secret.manage')))
const canEffectConfig = computed(() => !!session.user?.deploy_enabled && session.environment(props.environmentId, 'environment.config'))
function openConfigEffect() {
  if (props.fixedUnit) void router.push({ path: '/environments/' + props.environmentId, query: { tab: 'release', panel: 'releases', open_preview: '1' } })
  else void router.push({ query: { ...route.query, tab: 'release', panel: 'releases', open_preview: '1' } })
}
/**
 * Room the filter row keeps on one line in the environment page: keyword and status, the unit pickers of the panel,
 * and 清空筛选. When the tools do not fit beside it they move under it, so the row neither squeezes onto two lines
 * nor jumps when a condition is set.
 */
const filterRoom = computed(() => props.fixedUnit ? undefined
  : props.view === 'unit' ? '61rem' : props.view === 'sensitive' || props.view === 'certificates' ? '50rem' : '32rem')
const selectedUnitLabel = computed(() => unitOptions.value.find((item) => item.value === unitId.value)?.label)
const transferTarget = computed(() => selectedUnitLabel.value ? label.value + ' · ' + selectedUnitLabel.value : label.value)
const rowValueLabel = (row: SystemConfigRow) => valueLabel(props.view, row)
// A snapshot value read from the namespace's shared files is the same for every unit of that namespace.
const sharedFileRow = (row: SystemConfigRow) => /application-(global|iac)\.properties/.test(row.description || '')
const rowSourceLabel = (row: SystemConfigRow) => sourceLabel(row, unitId.value)

const busy = shallowRef(false)
const { values: revealedValues, show: showRevealed, hide: hideRevealedRow, hideAll: hideRevealed } = useRevealedSecrets()
const revealingId = shallowRef<number>()
const canRevealSecret = computed(() =>
  unitId.value && choice.value
    ? session.scoped('namespace', choice.value.namespace_id, 'secret.view')
    : session.environment(props.environmentId, 'secret.view'),
)
const isReference = computed(() => props.view === 'sensitive' && !!unitId.value)
const secretValue = (row?: SystemConfigRow) => props.view === 'sensitive' || !!row && secretRow(row)
const maySetUnitSecret = computed(() => isReference.value && !!choice.value
  && session.scoped('namespace', choice.value.namespace_id, 'secret.manage'))
const addable = computed(() => canWriteConfig.value && (!isReference.value || maySetUnitSecret.value))
const canBatch = computed(() => validView.value && canWriteConfig.value && props.view !== 'certificates')
const contextKey = computed(() => [props.environmentId, props.view, unitId.value].join('/'))
function editableRow(row: SystemConfigRow) {
  if (row.read_only_source) return false
  if (isReference.value) return row.support !== 'inventory' && (!row.required || maySetUnitSecret.value)
  return !unitId.value || row.support !== 'inventory'
}
/** Rows whose switch (启用, or 引用 for a unit's secrets) can change, alone or through the selection. */
const selectable = (row: SystemConfigRow) => editableRow(row) && row.support !== 'inventory' && !(isReference.value && row.required)
// New items are typed into lines above the list; while that panel is open the rows wait, as on 基础设施配置项.
const adding = shallowRef(false)
const newItems = ref<SystemConfigNewItem[]>([])
const addError = shallowRef('')
let nextItemId = 0
/** Environment items take 分组; the server keeps none for a unit's own items. */
const newGroups = computed(() => !unitId.value)
/** The write body of an edited row, or what is wrong with the draft. No body: nothing to write. */
function rowBody(row: SystemConfigRow, input: SystemConfigDraft): { body?: SystemConfigWrite; problem?: string } {
  const unit = unitId.value
  const body: SystemConfigWrite = { unit_id: unit, base_version: versionFor(row) }
  if (isReference.value) {
    body.referenced = row.required || input.referenced
    if (maySetUnitSecret.value && input.value) {
      body.value = input.value
      body.referenced = true
    }
    return { body }
  }
  if (input.valueMode === 'replace') {
    if (secretValue(row) && !input.value) return { problem: '请填写新的敏感值' }
    body.value = input.value
  }
  if (input.enabled !== !!row.enabled) body.enabled = input.enabled
  if (!unit && input.description.trim() !== String(row.description || '').trim()) body.description = input.description.trim()
  if (!unit && input.groupsText !== (row.groups || []).join('、')) body.groups = splitList(input.groupsText)
  return { body: Object.keys(body).length === 2 ? undefined : body }
}
const editor = useRowEditor<SystemConfigRow, SystemConfigDraft>({
  editable: row => !adding.value && canWriteConfig.value && editableRow(row),
  draft: (row) => {
    const draft = rowDraft(props.view, row)
    // A secret without a value has nothing to keep: the editor opens on the new value.
    if (secretRow(row) && !row.has_value && !isReference.value) draft.valueMode = 'replace'
    return draft
  },
  guardQuery: key => key.startsWith('system_' + props.view + '_'),
  validate: ({ row, draft }) => rowBody(row, draft).problem,
  save: async ({ row, draft }) => {
    const { body } = rowBody(row, draft)
    if (!body) return
    await api.put(endpoint.value + '/' + row.id, body)
    hideRevealedRow(row.id)
  },
  saved: () => ElMessage.success('配置已保存'),
  saveBatch: async (items) => {
    const bodies = items.flatMap(({ row, draft }) => {
      const { body } = rowBody(row, draft)
      return body ? [{ id: row.id, ...body }] : []
    })
    if (bodies.length) await api.put<SystemFieldsSaved>(endpoint.value + '/batch', { items: bodies })
  },
  batchSaved: ({ saved }) => ElMessage.success('已保存 ' + saved + ' 项配置'),
})
const batchMode = editor.batch.active
const editing = editor.row
const working = shallowRef(false)
const controlsDisabled = computed(() => busy.value || working.value || editor.busy.value || editor.batch.busy.value)
const canRestore = (row: SystemConfigRow) => !!unitId.value && !!row.overridden && !batchMode.value
  && (!isReference.value || maySetUnitSecret.value && unitSecretOverride(row))
const canRestoreCommon = (row: SystemConfigRow) => !unitId.value && globalWrite.value && !!row.has_common && !row.inherits_common && !batchMode.value
function canCopyRow(row: SystemConfigRow) {
  return addable.value && !batchMode.value && !secretRow(row) && !row.read_only_source && row.support !== 'inventory'
    && row.category !== 'structure' && ['file', 'env'].includes(row.kind)
}
/** Whether the open row has actions besides 取消 and 保存; they take a line of their own in a wider column. */
const hasRowExtras = (row?: SystemConfigRow) => !!row && (canRestore(row) || canRestoreCommon(row) || canCopyRow(row))

const readyToAdd = computed(() => newItems.value.some(item => !untouchedItem(item)))
const { clean, allowed, dirty: addDirty } = useDraft(newItems, { canNavigate: () => !busy.value })
watch(contextKey, () => {
  editor.reset()
  closeAdd()
  hideRevealed()
})
watch(() => JSON.stringify([list.page.value, list.size.value, params.value]), hideRevealed)

function closeAdd() {
  adding.value = false
  newItems.value = []
  addError.value = ''
  clean()
}
async function cancelAdd() {
  if (busy.value || addDirty.value && !await allowed()) return
  closeAdd()
}
/** Opens the panel with one empty line, or with a copy of a row. An open row editor is left first. */
async function openAdd(from?: SystemConfigRow) {
  if (!addable.value || controlsDisabled.value || adding.value || !await editor.leave()) return
  // A link from an object preview names the missing key: the new line starts with it.
  const artifactKey = route.query.artifact_key === list.value('key') ? String(route.query.artifact_key || '') : ''
  newItems.value = [from ? copiedItem(nextItemId++, from) : newItem(nextItemId++, kindChoices.value[0]?.value, artifactKey)]
  addError.value = ''
  adding.value = true
  clean()
}
function addLine() {
  newItems.value.push(newItem(nextItemId++, kindChoices.value[0]?.value))
}
/** The write body of a new item, or what is wrong with it. */
function newBody(input: SystemConfigNewItem): { body?: SystemConfigWrite; problem?: string } {
  const key = input.key.trim()
  if (!key) return { problem: '请填写配置键' }
  if (!configKeyPattern.test(key)) return { problem: '配置键需以字母或下划线开头，最多 128 个字符，可包含字母、数字、下划线、点和短横线' }
  const file = isFileKind(input.kind)
  if (file && (!input.filename.trim() || !input.mount_path.trim().startsWith('/'))) return { problem: '请填写文件名和绝对挂载路径' }
  if (secretValue() && !input.value) return { problem: '请填写敏感值' }
  const body: SystemConfigWrite = {
    unit_id: unitId.value, key, kind: input.kind, description: input.description.trim(), value: input.value, enabled: true,
    ...(newGroups.value && input.groupsText.trim() ? { groups: splitList(input.groupsText) } : {}),
  }
  if (isReference.value) body.referenced = true
  if (file) {
    body.filename = input.filename.trim()
    body.mount_path = input.mount_path.trim()
  }
  return { body }
}
/**
 * Checks every line, then creates the items one by one. Saved lines leave the panel and the list reloads; a line
 * that failed stays with the reason, and the panel closes once nothing is left.
 */
async function saveNew() {
  if (busy.value || !addable.value || !adding.value) return
  addError.value = ''
  const lines = newItems.value.filter(item => !untouchedItem(item))
  if (!lines.length) return
  const bodies = new Map<number, SystemConfigWrite>()
  const seen = new Set<string>()
  for (const item of lines) {
    const { body, problem } = newBody(item)
    const key = item.key.trim()
    const repeated = !problem && seen.has(key)
    if (key) seen.add(key)
    item.error = problem || (repeated ? '与上面的配置键重复' : undefined)
    if (body && !repeated) bodies.set(item.id, body)
  }
  if (bodies.size !== lines.length) return
  const target = contextKey.value
  let saved = 0
  busy.value = true
  try {
    for (const item of lines) {
      if (target !== contextKey.value) return
      try {
        await api.post(endpoint.value, bodies.get(item.id))
        saved++
        newItems.value = newItems.value.filter(other => other.id !== item.id)
      } catch (e) {
        item.error = errorMessage(e, '配置保存失败')
      }
    }
  } finally {
    busy.value = false
  }
  if (target !== contextKey.value) return
  // What is left are the items that failed; empty lines go with the saved ones.
  newItems.value = newItems.value.filter(item => !untouchedItem(item))
  if (!newItems.value.length) closeAdd()
  else if (saved) addError.value = '已保存 ' + saved + ' 项，其余配置项未保存'
  if (!saved) return
  await table.value?.reload()
  ElMessage.success(saved > 1 ? '已新增 ' + saved + ' 项配置' : '配置已保存')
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
/** Typing a value means writing it; putting the saved value back means keeping it. */
function setValue(row: SystemConfigRow, draft: SystemConfigDraft, value: string | number | boolean | undefined) {
  draft.value = String(value ?? '')
  draft.valueMode = row.has_value && draft.value === initialRowValue(props.view, row) ? 'keep' : 'replace'
}
function keepValue(row: SystemConfigRow, draft: SystemConfigDraft) {
  draft.value = initialRowValue(props.view, row)
  draft.valueMode = 'keep'
}
const pageRows = shallowRef<SystemConfigRow[]>([])
// One key, one place: a unit's list leaves out its read-only 集群快照 rows and 全局配置 leaves out the preset keys nobody
// filled in; the note under the toolbar counts them and brings them back (snapshot=1 / unset=1 in the URL).
const extras = shallowRef<SystemConfigPageExtras>({})
function loaded(result: { items: SystemConfigRow[] } & SystemConfigPageExtras) {
  pageRows.value = result.items
  extras.value = { snapshot_count: result.snapshot_count, unset_count: result.unset_count }
}
const showSnapshot = computed(() => list.value('snapshot') === '1')
const showUnset = computed(() => list.value('unset') === '1')
const precedence = computed(() => props.view === 'global' || props.view === 'unit')
const snapshotNote = computed(() => unitScoped.value && validView.value && (showSnapshot.value || !!extras.value.snapshot_count))
const unsetNote = computed(() => props.view === 'global' && (showUnset.value || !!extras.value.unset_count))
const commonDefaultsLink = computed(() => session.global('platform.admin') ? { path: '/templates', query: { tab: 'common-defaults' } } : undefined)
async function toggleHidden(key: 'snapshot' | 'unset', show: boolean) {
  if (await editor.leave()) list.filter({ [key]: show ? '1' : undefined })
}
const checked = ref<SystemConfigRow[]>([])
/** Turns the switch of the selected rows on or off; the changes wait in the batch like any other. */
function switchSelected(rows: SystemConfigRow[], on: boolean) {
  editor.batch.patch(rows, (draft) => {
    if (isReference.value) draft.referenced = on
    else draft.enabled = on
  })
}
/** Writes the open row right away, then closes it: the restore actions of the row's editing state. */
async function writeOpenRow(row: SystemConfigRow, body: object, done: string, failed: string) {
  const target = contextKey.value
  working.value = true
  editor.error.value = ''
  try {
    await api.put(endpoint.value + '/' + row.id, body)
    hideRevealedRow(row.id)
    if (target !== contextKey.value) return
    editor.close()
    await table.value?.reload()
    ElMessage.success(done)
  } catch (e) {
    if (target === contextKey.value) editor.error.value = errorMessage(e, failed)
  } finally {
    working.value = false
  }
}
/** Drops the unit's override of the open row, so the unit follows the environment again. */
async function restore(row: SystemConfigRow) {
  if (controlsDisabled.value || !canRestore(row)) return
  if (!await confirmAction(isReference.value ? '恢复环境敏感引用？' : '恢复环境继承？', '将移除该部署单元对此项的覆盖。')) return
  await writeOpenRow(row, { unit_id: unitId.value, base_version: versionFor(row), inherit: true, ...(isReference.value ? { referenced: true } : {}) },
    '已恢复环境继承', '配置保存失败')
}
/** Puts the environment's value back to the public default the row comes from. */
async function restoreCommon(row: SystemConfigRow) {
  if (controlsDisabled.value || !canRestoreCommon(row) || !await confirmAction('恢复公共默认值？', row.key)) return
  await writeOpenRow(row, { base_version: versionFor(row), inherit_common: true }, '已恢复公共默认值', '恢复公共默认失败')
}
async function recycleField(row: SystemConfigRow) {
  if (row.can_recycle && !batchMode.value && !adding.value && await editor.leave() && await recycleObject('config_field', row.id)) await reload()
}
</script>

<template>
  <div class="stack config-lists" :style="filterRoom && { '--config-filter-room': filterRoom }">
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
            <EnvironmentConfigTransfer :environment-id="environmentId" view="certificates" :unit-id="unitId"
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
    <!-- @vue-generic {SystemConfigRow, SystemConfigDraft} -->
    <DataTable
      v-else
      :key="contextKey"
      ref="table"
      v-model:selected="checked"
      :aria-label="label"
      :endpoint="endpoint"
      :params="params"
      hide-index
      @loaded="loaded"
      :columns="columns"
      :action-width="hasRowExtras(editing) ? 220 : 136"
      :inactive="!validView || imageOnly && view !== 'unit'"
      :current-page="list.page.value"
      :page-size="list.size.value"
      :editor="editor"
      :selectable="batchMode ? selectable : undefined"
      :empty-title="unitId && view === 'unit' ? '此部署单元没有自己的值，取项目值或环境值' : '暂无配置项'"
      @paginate="list.paginate"
    >
      <template #filters>
        <SystemConfigSearch v-if="view !== 'unit' || units.length || unitLoading"
          v-model:keyword="keyword" v-model:state="state" v-model:unit="unitDraft" v-model:app="appDraft"
          :view="view" :fixed-unit="fixedUnit" :show-fields="view !== 'unit' || validView" :app-options="appOptions"
          :eligible-units="eligibleUnits" :unit-options="unitOptions" :unit-loading="unitLoading" :states="states" :linked="linked"
          @submit="search.apply()" @reset="search.apply(true)" @change-app="search.changeApp" @drop="search.drop" />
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
      <!-- 新增 first, then the flat tools of 基础设施配置项; batch mode keeps only its way out, its changes show in the bar under the list. -->
      <template #operations>
        <RouterLink v-if="route.query.artifact_key && unitId" :to="{path:'/environments/'+environmentId+'/services/'+unitId,query:{tab:'workload',sub:'manifest'}}">返回对象预览</RouterLink>
        <template v-if="!batchMode">
          <el-button v-if="addable" type="primary" :disabled="controlsDisabled || adding" @click="openAdd()">新增配置项</el-button>
          <el-button v-if="canCopyFromEnv" :disabled="!!editing || adding" @click="copyDialogOpen = true">跨环境复制</el-button>
          <div v-if="transferView" class="env-tool-group" role="group" aria-label="配置导入导出">
            <EnvironmentConfigTransfer :environment-id="environmentId" :view="transferView"
              :target="transferTarget" :unit-id="unitId" :category="list.value('category')" :query="list.value('q')"
              :flow="list.value('flow')" :group="list.value('group')" :config-key="list.value('key')"
              :description="list.value('description')" :state="list.value('state')"
              :kind="view === 'sensitive' ? list.value('kind') : undefined"
              :config-value="view !== 'sensitive' ? list.value('value') : undefined"
              :writable="canWriteConfig && !editing && !adding" @applied="reload" />
          </div>
          <el-button v-if="canBatch" :disabled="!!editing || adding" @click="editor.batch.start()">批量修改</el-button>
          <el-button v-if="canEffectConfig" type="primary" plain :disabled="!!editing" @click="openConfigEffect">配置生效</el-button>
        </template>
        <el-button v-else :disabled="controlsDisabled || !!editing" @click="editor.batch.stop()">退出批量</el-button>
      </template>
      <template #feedback>
        <p v-if="(precedence || snapshotNote || unsetNote) && validView && !(imageOnly && view !== 'unit')" class="config-notes" aria-label="取值说明">
          <span v-if="precedence">取值顺序：部署单元值 › 项目值 › 环境值 ›
            <RouterLink v-if="commonDefaultsLink" :to="commonDefaultsLink">公共默认值</RouterLink><template v-else>公共默认值</template>
          </span>
          <span v-if="unsetNote">{{ showUnset ? '已显示无人填写的预置键' : `另有 ${extras.unset_count} 个预置键无人填写，未列出` }}
            <el-button link type="primary" :disabled="!!editing || adding" @click="toggleHidden('unset', !showUnset)">{{ showUnset ? '收起' : '显示' }}</el-button>
          </span>
          <span v-if="snapshotNote">{{ showSnapshot ? '已显示集群快照（只读参考）' : `集群快照 ${extras.snapshot_count} 项为只读参考，未列出` }}
            <el-button link type="primary" :disabled="!!editing || adding" @click="toggleHidden('snapshot', !showSnapshot)">{{ showSnapshot ? '收起' : '显示' }}</el-button>
          </span>
        </p>
        <SystemConfigAddPanel v-if="adding" v-model:items="newItems" :kinds="kindChoices" :secret="secretValue()" :groups="newGroups"
          :busy="busy" :ready="readyToAdd" :error="addError" @add="addLine" @cancel="cancelAdd" @save="saveNew" />
      </template>
      <template #selection="{ rows, clear }">
        <el-button :disabled="controlsDisabled || !!editing" @click="switchSelected(rows, true); clear()">{{ isReference ? '批量引用' : '批量启用' }}</el-button>
        <el-button :disabled="controlsDisabled || !!editing" @click="switchSelected(rows, false); clear()">{{ isReference ? '取消引用' : '批量停用' }}</el-button>
      </template>

      <template #cell-key="{ row }"><span class="config-key">{{ row.key }}</span></template>
      <template #cell-description="{ row }"><span>{{ row.description || (row.label !== row.key && row.label) || '—' }}</span></template>
      <template #cell-groups="{ row }"><span :title="row.flows?.join('、')">{{ row.groups?.join('、') || '—' }}</span></template>
      <template #edit-value="{ row, draft, mode, disabled }">
        <div class="config-controls">
          <template v-if="isReference">
            <el-input v-if="maySetUnitSecret" v-model="draft.value" type="password" autocomplete="new-password"
              aria-label="单元敏感值" placeholder="留空保留当前值" :disabled="disabled" />
            <span v-else>{{ rowValueLabel(row) }}</span>
          </template>
          <template v-else-if="secretValue(row)">
            <el-select v-if="row.has_value" v-model="draft.valueMode" aria-label="值操作" :disabled="disabled">
              <el-option :label="'保留 · ' + rowValueLabel(row)" value="keep" />
              <el-option :label="unitId && !row.overridden ? '填写覆盖值' : '填写新值'" value="replace" />
            </el-select>
            <EnvironmentConfigValueField v-if="draft.valueMode === 'replace'" v-model="draft.value" inline
              :choices="choiceOptions(row)" :type="row.type" secret :disabled="disabled" />
          </template>
          <template v-else>
            <EnvironmentConfigValueField inline :model-value="draft.value" :choices="choiceOptions(row)" :type="row.type"
              :label="mode === 'batch' ? row.key + ' 配置值' : undefined"
              :placeholder="draft.value === '' ? (row.has_value || draft.valueMode === 'replace' ? '空字符串' : '待填写') : undefined"
              :disabled="disabled" @update:model-value="setValue(row, draft, $event)" />
            <template v-if="mode === 'row'">
              <el-button v-if="row.preset_value && draft.value !== row.preset_value" link type="primary" :disabled="disabled"
                :title="row.preset_value" @click="setValue(row, draft, row.preset_value)">采用预置值</el-button>
              <el-button v-if="draft.valueMode === 'replace'" link type="primary" :disabled="disabled" @click="keepValue(row, draft)">还原输入</el-button>
              <el-button v-else-if="!row.has_value && !choiceOptions(row).length && row.type !== 'boolean'"
                link type="primary" :disabled="disabled" @click="draft.valueMode = 'replace'">设为空字符串</el-button>
              <el-button v-else-if="unitId && !row.overridden && row.has_value"
                link type="primary" :disabled="disabled" @click="draft.valueMode = 'replace'">设为覆盖值</el-button>
            </template>
          </template>
        </div>
      </template>
      <template #cell-value="{ row }">
        <SystemConfigValueCell :row="row" :view="view" :can-reveal-secret="canRevealSecret" :revealed="revealedValues[row.id]"
          :revealing="revealingId === row.id" @reveal="revealSecret(row)" />
        <small v-if="row.project_values?.length" class="project-values" :title="projectValuesLabel(row)">项目值 · {{ projectValuesLabel(row) }}</small>
      </template>
      <template #edit-enabled="{ row, draft, mode, disabled }">
        <el-switch v-if="isReference" v-model="draft.referenced" :aria-label="mode === 'batch' ? row.key + ' 引用' : '引用环境敏感配置'"
          :title="row.required ? '预置要求引用' : row.has_value ? '发布时读取敏感值' : '敏感值补齐后才能发布该部署单元'"
          :disabled="disabled || row.required" />
        <el-switch v-else v-model="draft.enabled" class="config-switch" :aria-label="mode === 'batch' ? row.key + ' 启用' : '启用'"
          inline-prompt active-text="启用" inactive-text="停用" :disabled="disabled || row.support === 'inventory'" />
      </template>
      <template #cell-enabled="{ row }">
        <el-tag v-if="row.support === 'inventory'" type="info" size="small">登记项</el-tag>
        <el-tag v-else-if="isReference" :type="row.referenced ? 'success' : 'info'" size="small">
          {{ row.referenced ? unitSecretOverride(row) ? '单元敏感值' : '已引用' : '未引用' }}
        </el-tag>
        <el-tag v-else-if="row.source === '集群快照'" size="small" type="info">{{ !row.has_value ? '待核对' : sharedFileRow(row) ? '共享文件值' : '快照值' }}</el-tag>
        <el-tag v-else :type="rowState(row).tone" size="small">{{ rowState(row).label }}</el-tag>
        <small v-if="row.inherits_common || row.observed || unitId || row.read_only_source" class="config-group muted" :title="kindLabel(row)">{{ row.observed ? '集群快照值' : rowSourceLabel(row) }}</small>
      </template>
      <!-- Less common actions wait in the row's editing state, on their own line above 取消 and 保存. -->
      <template #editing-actions="{ row }">
        <span v-if="hasRowExtras(row)" class="config-row-extra">
          <el-button v-if="canRestore(row)" link type="primary" :disabled="controlsDisabled" @click="restore(row)">{{ isReference ? '恢复环境引用' : '恢复继承' }}</el-button>
          <el-button v-if="canRestoreCommon(row)" link type="primary" :disabled="controlsDisabled" @click="restoreCommon(row)">恢复公共默认</el-button>
          <el-button v-if="canCopyRow(row)" link type="primary" :disabled="controlsDisabled" @click="openAdd(row)">复制为新配置项</el-button>
        </span>
      </template>
      <template #actions="{ row }">
        <RouterLink v-if="row.read_only_source && row.source_url" :to="row.source_url">查看来源</RouterLink>
        <span v-else-if="row.read_only_source" class="muted">来源只读</span>
        <template v-else>
          <el-button v-if="canWriteConfig && editableRow(row)" link type="primary" :disabled="controlsDisabled || adding" @click="editor.open(row)">
            {{ isReference ? maySetUnitSecret && row.required ? '设置敏感值' : '设置引用' : '编辑' }}
          </el-button>
          <span v-else-if="canWriteConfig" class="muted">{{ isReference && row.required ? '预置要求引用' : row.support === 'inventory' ? '仅供登记' : '只读' }}</span>
          <el-button v-if="row.can_recycle && !batchMode" link class="quiet-danger" :aria-label="'删除 ' + row.key"
            :disabled="controlsDisabled || adding" @click="recycleField(row)">删除</el-button>
        </template>
      </template>
    </DataTable>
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
.config-group { display: block; line-height: 17px; overflow: hidden; text-overflow: ellipsis; }
/* The value-mode select and the new value share a line when the column is wide enough, and stack otherwise. */
.config-controls { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 8px; }
.config-controls > .el-select { flex: 1 1 7.5em; min-width: 7.5em; }
.config-controls > .inline-value { flex: 1 1 9em; }
.config-row-extra { display: flex; flex: 1 0 100%; flex-wrap: wrap; justify-content: center; gap: 4px 8px; }
.config-lists :deep(.table-panel .table-toolbar > .table-filters) { flex-basis: min(100%, var(--config-filter-room, 27rem)); }
.config-row-extra .el-button + .el-button { margin-left: 0; }
.config-notes { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 16px; margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.config-notes > span { display: inline-flex; flex-wrap: wrap; align-items: center; gap: 4px; }
.project-values { display: block; margin-top: 2px; overflow: hidden; color: var(--hi-text-2); line-height: 17px; text-overflow: ellipsis; white-space: nowrap; }
</style>
