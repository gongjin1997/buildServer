<script setup lang="ts">
import SearchForm from '@/components/SearchForm.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { useRevealedSecrets } from '@/composables/revealedSecrets'
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import { useSession } from '@/stores/session'
import { useListLocation } from '@/composables/useListLocation'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { recycleObject } from '@/composables/useRecycle'
import DataTable from './DataTable.vue'
import EditorDialog from './EditorDialog.vue'
import EmptyState from './EmptyState.vue'
import EnvironmentCertificateReferences from './EnvironmentCertificateReferences.vue'
import EnvironmentConfigCopyDialog from './EnvironmentConfigCopyDialog.vue'
import EnvironmentConfigTransfer from './EnvironmentConfigTransfer.vue'
import EnvironmentConfigValueField from './EnvironmentConfigValueField.vue'
import EnvironmentUnitPicker from './EnvironmentUnitPicker.vue'
import Certificates from '@/views/Certificates.vue'

const props = defineProps<{
  environmentId: number
  view: 'global' | 'control' | 'unit' | 'sensitive' | 'certificates'
  // Embedded in a deployment unit's page: the unit is fixed and the unit pickers are hidden.
  fixedUnit?: number
}>()
const session = useSession()
const route = useRoute()
const router = useRouter()
const base = computed(() => '/api/environments/' + props.environmentId)
const endpoint = computed(() => base.value + '/system-config')
const list = useListLocation(() => 'system_' + props.view + '_')
const query = computed(() => list.value('q'))
const category = computed(() => list.value('category'))
const filterKeys = ['q', 'category', 'kind', 'flow', 'group', 'key', 'description', 'value', 'state'] as const
type FilterKey = typeof filterKeys[number]
const filters = ref<Partial<Record<FilterKey, string>>>({})
const textFilters = [
  { key: 'flow', label: '业务流程类型' },
  { key: 'group', label: '分组' },
  { key: 'key', label: '键' },
  { key: 'value', label: '值' },
  { key: 'description', label: '描述' },
] as const
const visibleTextFilters = computed(() => props.view === 'sensitive' ? textFilters.filter(({ key }) => key !== 'value') : textFilters)
const stateChoices = [
  { value: 'locked', label: '管控项' }, { value: 'enabled', label: '已启用' },
  { value: 'pending', label: '待配置' }, { value: 'required', label: '必需项' },
  { value: 'overridden', label: '已覆盖' },
]
const unitId = computed(() => props.view === 'global' || props.view === 'control' ? undefined
  : props.fixedUnit || Number(route.query.unit_id) || undefined)
const unitDraft = ref<number>()
const appDraft = ref<number>()

const assignments = ref<Row>({ projects: [], apps: [], namespaces: [], units: [] })
const unitLoading = shallowRef(false)
const unitError = shallowRef('')
const units = computed<Row[]>(() => assignments.value.units || [])
const choice = computed(() => units.value.find((row) => row.id === unitId.value))
const unitOptions = computed(() => units.value.map((row) => {
  const app = assignments.value.apps?.find((item: Row) => item.id === row.app_id)
  const project = assignments.value.projects?.find((item: Row) => item.id === row.project_id)
  const namespace = assignments.value.namespaces?.find((item: Row) => item.id === row.namespace_id)
  const path = [project?.name, app?.name, row.name, row.namespace_name || namespace?.name].filter(Boolean)
  return { value: row.id, label: path.join(' / '), appId: row.app_id, projectId: row.project_id }
}))
const appOptions = computed(() => (assignments.value.apps || [])
  .filter((app: Row) => units.value.some((unit) => unit.app_id === app.id))
  .map((app: Row) => ({
    value: app.id,
    label: [assignments.value.projects?.find((project: Row) => project.id === app.project_id)?.name, app.name].filter(Boolean).join(' / '),
  })))
const eligibleUnits = computed(() => !appDraft.value ? unitOptions.value
  : unitOptions.value.filter((unit) => unit.appId === appDraft.value))
watch([() => props.view, unitId, ...filterKeys.map((key) => () => list.value(key))], () => {
  filters.value = Object.fromEntries(filterKeys.map((key) => [key, list.value(key) || undefined]))
  unitDraft.value = unitId.value
  appDraft.value = choice.value?.app_id || Number(route.query.app_id) || undefined
}, { immediate: true })
watch(choice, (row) => {
  if (unitDraft.value === unitId.value && row?.app_id) appDraft.value = row.app_id
})
const unitFetchKey = computed(() => props.view !== 'global' && props.view !== 'control' ? props.environmentId : 0)
const unitReload = shallowRef(0)
watch([unitFetchKey, unitReload], async ([id], _, onCleanup) => {
  if (!id) return
  const request = new AbortController()
  onCleanup(() => request.abort())
  unitError.value = ''
  unitLoading.value = true
  try {
    const result = await api.get('/api/environments/' + id + '/app-bindings', {}, request.signal)
    if (!request.signal.aborted) assignments.value = result
  } catch (e) {
    if (!request.signal.aborted) unitError.value = e instanceof Error ? e.message : '部署单元加载失败'
  } finally {
    if (!request.signal.aborted) unitLoading.value = false
  }
}, { immediate: true })
watch(() => props.environmentId, () => {
  assignments.value = { projects: [], apps: [], namespaces: [], units: [] }
}, { flush: 'sync' })

function changeApp() {
  if (!eligibleUnits.value.some((unit) => unit.value === unitDraft.value)) unitDraft.value = undefined
}
async function applyFilters(reset = false) {
  const next: LocationQueryRaw = { ...route.query }
  const prefix = 'system_' + props.view + '_'
  for (const key of filterKeys) {
    const enabled = !(props.view === 'sensitive' && key === 'value')
    next[prefix + key] = enabled && !reset ? filters.value[key]?.trim() || undefined : undefined
  }
  if (props.view !== 'global' && props.view !== 'control' && !props.fixedUnit) {
    if (reset) {
      if (props.view === 'sensitive') next.unit_id = undefined
    } else {
      next.unit_id = unitDraft.value || undefined
      const selected = units.value.find(row => row.id === unitDraft.value)
      next.app_id = selected?.app_id || appDraft.value || undefined
      next.project_id = selected?.project_id || assignments.value.apps?.find((row: Row) => row.id === appDraft.value)?.project_id || next.project_id
    }
  }
  next[prefix + 'page'] = undefined
  const failure = await router.replace({ query: next })
  if (reset && (!failure || isNavigationFailure(failure, NavigationFailureType.duplicated))) {
    filters.value = {}
    unitDraft.value = props.view === 'sensitive' ? undefined : unitId.value
    appDraft.value = choice.value?.app_id || Number(route.query.app_id) || undefined
  }
}
const globalWrite = computed(() => session.global('environment.config'))
const unitWrite = computed(() => !!choice.value && session.scoped('namespace', choice.value.namespace_id, 'service.config'))
const editable = computed(() => unitId.value ? unitWrite.value : globalWrite.value)
const validView = computed(() => (props.view !== 'unit' && !unitId.value) || !!choice.value)
const imageOnly = computed(() => choice.value?.mode === 'image_only' || choice.value?.mode === 'image-only')
const canWriteConfig = computed(() =>
  editable.value && !imageOnly.value &&
  (props.view !== 'sensitive' || !!unitId.value || session.global('secret.manage')),
)
const certificateWrite = computed(() => globalWrite.value && session.can('certificate.manage'))
const certificateView = computed(() => session.can('certificate.view'))
const certificateTransferWrite = computed(() => certificateView.value && (unitId.value
  ? unitWrite.value : globalWrite.value || session.can('service.config')))
const table = ref<InstanceType<typeof DataTable>>()
const certificateTable = ref<InstanceType<typeof Certificates>>()
const certificateRefs = ref<InstanceType<typeof EnvironmentCertificateReferences>>()
async function reload() {
  if (selected.value) {
    if (!await confirmEditorChange()) return
    closeEditor()
  }
  if (props.view !== 'global' && props.view !== 'control') unitReload.value++
  await Promise.all([table.value?.reload(), certificateTable.value?.reload(), certificateRefs.value?.reload()])
}
defineExpose({ reload })

const categories = [
  { value: 'runtime', label: '应用运行' },
  { value: 'structure', label: '部署结构' },
]
const kinds = [
  { value: 'env', label: '环境变量' },
  { value: 'file', label: '配置文件' },
  { value: 'secret_env', label: '敏感环境变量' },
  { value: 'secret_file', label: '敏感文件' },
]
const kindChoices = computed(() => kinds.filter((kind) => (props.view === 'sensitive') === kind.value.startsWith('secret_')))
const columns = computed(() => [
  { field: 'key', title: '配置键', minWidth: 200 },
  { field: 'value', title: '值', minWidth: 238 },
  { field: 'enabled', title: props.view === 'sensitive' && unitId.value ? '引用状态' : '状态', minWidth: 90 },
  { field: 'source', title: '来源与用途', minWidth: 124 },
  { field: 'groups', title: '分组与流程', minWidth: 148 },
])
const params = computed(() => ({
  view: props.view, unit_id: unitId.value,
  ...Object.fromEntries(filterKeys
    .filter((key) => !(props.view === 'sensitive' && key === 'value'))
    .map((key) => [key, list.value(key) || undefined])),
}))
const label = computed(() => ({
  global: '全局配置',
  control: '控制配置（锁定）',
  unit: '部署单元配置',
  sensitive: '敏感配置',
  certificates: '环境证书',
})[props.view])
const detailedKeys = computed<FilterKey[]>(() => [
  ...visibleTextFilters.value.map(field => field.key), ...(props.view === 'global' || props.view === 'control' ? ['kind' as const] : props.view === 'unit' ? ['kind' as const, 'category' as const] : ['category' as const]),
  ...(props.view === 'unit' || props.view === 'sensitive' ? ['state' as const] : []),
])
const activeAdvanced = computed(() => detailedKeys.value.filter(key => list.value(key)).length)
const filledAdvanced = computed(() => detailedKeys.value.filter(key => filters.value[key]?.trim()).length)
const transferView = computed<'global' | 'unit' | 'sensitive' | undefined>(() =>
  props.view === 'certificates' ? undefined : props.view === 'control' ? 'global' : props.view,
)
const copyView = computed<'global' | 'control' | 'sensitive' | undefined>(() =>
  props.view === 'global' || props.view === 'control' || (props.view === 'sensitive' && !unitId.value) ? props.view : undefined,
)
const copyDialogOpen = shallowRef(false)
const canCopyFromEnv = computed(() => !!copyView.value && globalWrite.value && (props.view !== 'sensitive' || session.global('secret.manage')))
const canEffectConfig = computed(() => !!session.user?.deploy_enabled && session.global('environment.config'))
function openConfigEffect() {
  if (props.fixedUnit) void router.push({ path: '/environments/' + props.environmentId, query: { tab: 'release', panel: 'releases', open_preview: '1' } })
  else void router.push({ query: { ...route.query, tab: 'release', panel: 'releases', open_preview: '1' } })
}
const selectedUnitLabel = computed(() => unitOptions.value.find((item) => item.value === unitId.value)?.label)
const transferTarget = computed(() => {
  return selectedUnitLabel.value ? label.value + ' · ' + selectedUnitLabel.value : label.value
})

function kindLabel(row: Row) {
  if (row.category === 'structure') return '部署结构'
  return kinds.find((item) => item.value === row.kind)?.label || '配置项'
}
function secretRow(row: Row) {
  return !!row.secret || String(row.kind).startsWith('secret_')
}
function valueLabel(row: Row) {
  if (props.view === 'sensitive' || secretRow(row)) return row.has_value ? '已配置' : '未配置'
  if (!row.has_value) return '未配置'
  if (row.value === '') return '空字符串'
  return typeof row.value === 'object' ? JSON.stringify(row.value) : String(row.value ?? '—')
}
function sourceLabel(row: Row) {
  if (row.locked) return '环境锁定'
  const labels: Record<string, string> = {
    unit: '部署单元', override: '部署单元覆盖', environment: '环境值',
    global: '环境值', default: '环境默认', locked: '环境锁定',
    preset: '环境预置', resource: '资源引用', inherited: '环境默认',
  }
  return labels[row.source] || row.source || (row.overridden ? '部署单元覆盖' : unitId.value ? '环境默认' : '环境值')
}

const selected = ref<Row>()
const draft = ref<Row>({})
const visible = shallowRef(false)
const busy = shallowRef(false)
const error = shallowRef('')
const changingEditor = shallowRef(false)
const { values: revealedValues, show: showRevealed, hide: hideRevealedRow, hideAll: hideRevealed } = useRevealedSecrets()
const revealingId = shallowRef<number>()
const canRevealSecret = computed(() =>
  unitId.value && choice.value
    ? session.scoped('namespace', choice.value.namespace_id, 'secret.view')
    : session.global('secret.view'),
)
const controlsDisabled = computed(() => busy.value || changingEditor.value || batchBusy.value)
const isEditing = (row: Row) => selected.value?.id === row.id
const batchMode = shallowRef(false)
const batchChanges = ref<Array<{ key: string; label: string; body: Row }>>([])
const batchError = shallowRef('')
const batchBusy = shallowRef(false)
const { clean, allowed } = useDraft(draft, {
  watchQuery: (key) => !!selected.value && key.startsWith('system_' + props.view + '_'),
  canNavigate: () => !busy.value && !changingEditor.value && !batchBusy.value,
})
const batchDraft = useDraft(batchChanges)
const canBatch = computed(() => canWriteConfig.value && (props.view === 'global' || props.view === 'control' || props.view === 'unit'))
const copying = shallowRef(false)
const isReference = computed(() => props.view === 'sensitive' && !!unitId.value)
const isSecret = computed(() => props.view === 'sensitive' || !!selected.value && secretRow(selected.value))
const isInventory = computed(() => selected.value?.support === 'inventory')
const maySetUnitSecret = computed(() => isReference.value && !!choice.value
  && session.scoped('namespace', choice.value.namespace_id, 'secret.manage'))
const unitSecretOverride = (row: Row) => row.source === '部署单元' || row.source === 'unit'
const addable = computed(() => canWriteConfig.value && (!isReference.value || maySetUnitSecret.value))
const selectedFile = computed(() => ['file', 'secret_file'].includes(String(draft.value.kind || selected.value?.kind)))
const canRestore = computed(() => !!unitId.value && selected.value?.overridden && !selected.value.locked
  && (!isReference.value || maySetUnitSecret.value && unitSecretOverride(selected.value)))
const contextKey = computed(() => [props.environmentId, props.view, unitId.value].join('/'))
const valueChoices = computed(() => (selected.value?.choices || []).map((choice: Row | string) =>
  typeof choice === 'string' ? { label: choice, value: choice } : choice,
))
const editorContext = shallowRef('')
watch(contextKey, () => {
  closeEditor()
  hideRevealed()
  batchMode.value = false
  batchChanges.value = []
  batchError.value = ''
  batchDraft.clean()
})
watch(() => JSON.stringify([list.page.value, list.size.value, params.value]), () => {
  hideRevealed()
  if (selected.value) closeEditor()
})

function closeEditor() {
  visible.value = false
  selected.value = undefined
  draft.value = {}
  error.value = ''
  clean()
}
async function cancelEditor() {
  if (await confirmEditorChange()) closeEditor()
}
async function revealSecret(row: Row) {
  if (!canRevealSecret.value || revealingId.value === row.id) return
  if (row.id in revealedValues.value) {
    hideRevealedRow(row.id)
    return
  }
  revealingId.value = row.id
  try {
    const revealPath = endpoint.value + '/' + row.id + '/reveal' + (unitId.value ? '?unit_id=' + unitId.value : '')
    const res = await api.post<{ value: string }>(revealPath, { unit_id: unitId.value })
    showRevealed(row.id, res.value ?? '')
  } catch (e) {
    ElMessage.error(errorMessage(e, '无法读取敏感配置明文'))
  } finally {
    if (revealingId.value === row.id) revealingId.value = undefined
  }
}
function splitList(raw: string): string[] {
  return raw.split(/[,，、\s]+/).map(s => s.trim()).filter(Boolean)
}
async function confirmEditorChange() {
  if (busy.value || batchBusy.value || changingEditor.value) return false
  changingEditor.value = true
  try { return await allowed() }
  finally { changingEditor.value = false }
}
function initialRowValue(row: Row) {
  if (props.view === 'sensitive' || secretRow(row) || !row.has_value || row.value == null) return ''
  if (typeof row.value === 'object') return JSON.stringify(row.value)
  return row.type === 'boolean' ? String(row.value) : row.value
}
function updateRowValue(value: string | number | boolean | undefined) {
  const row = selected.value
  if (!row) return
  draft.value.value = value ?? ''
  draft.value.valueMode = row.has_value && String(draft.value.value) === String(initialRowValue(row)) ? 'keep' : 'replace'
}
function keepRowValue() {
  if (!selected.value) return
  draft.value.value = initialRowValue(selected.value)
  draft.value.valueMode = 'keep'
}
async function open(row?: Row) {
  if (row && (!canWriteConfig.value || !editableRow(row) || selected.value?.id === row.id)) return
  if (!await confirmEditorChange()) return
  copying.value = false
  editorContext.value = contextKey.value
  selected.value = row
  draft.value = row
    ? {
        valueMode: 'keep', value: initialRowValue(row), enabled: !!row.enabled, locked: !!row.locked, referenced: !!row.referenced,
        description: row.description || '', groupsText: (row.groups || []).join('、'), flowsText: (row.flows || []).join('、'),
      }
    : { key: String(route.query.artifact_key === list.value('key') ? (route.query.artifact_key || '') : ''), kind: kindChoices.value[0]?.value, description: '', groupsText: '', flowsText: '', valueMode: 'replace', value: '', enabled: true, locked: props.view === 'control', filename: '', mount_path: '' }
  const pending = batchMode.value && row ? batchChanges.value.find((item) => item.key === 'id/' + row.id)?.body : undefined
  if (pending && !pending.inherit) {
    if ('value' in pending) Object.assign(draft.value, { valueMode: 'replace', value: pending.value })
    if ('enabled' in pending) draft.value.enabled = pending.enabled
    if ('locked' in pending) draft.value.locked = pending.locked
  }
  error.value = ''
  clean()
  visible.value = !row
  return true
}
async function copy(row: Row) {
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
function stage(key: string, label: string, body: Row) {
  const change = { key, label, body }
  const index = batchChanges.value.findIndex((item) => item.key === key)
  if (index < 0) batchChanges.value.push(change)
  else batchChanges.value.splice(index, 1, change)
}
const inlineEditable = (row: Row) => batchMode.value && canBatch.value && editableRow(row) && !secretRow(row) && row.support !== 'inventory'
const pendingBody = (row: Row) => batchChanges.value.find((item) => item.key === 'id/' + row.id)?.body
function setInline(row: Row, field: 'value' | 'enabled', value: string | boolean) {
  const key = 'id/' + row.id
  const body: Row = { id: row.id, unit_id: unitId.value, base_version: versionFor(row), ...pendingBody(row) }
  delete body.inherit
  const same = field === 'enabled' ? value === !!row.enabled : row.has_value && String(value) === String(row.value ?? '')
  if (same) delete body[field]
  else body[field] = value
  if ('enabled' in body || 'value' in body || 'locked' in body) stage(key, row.key, body)
  else {
    const index = batchChanges.value.findIndex((item) => item.key === key)
    if (index >= 0) batchChanges.value.splice(index, 1)
  }
}
async function stopBatch() {
  if (selected.value || batchBusy.value || !await batchDraft.allowed()) return
  batchMode.value = false
  batchChanges.value = []
  batchDraft.clean()
}
async function saveBatch() {
  if (!canBatch.value || selected.value || batchBusy.value || !batchChanges.value.length) return
  batchBusy.value = true
  batchError.value = ''
  try {
    const result = await api.put(endpoint.value + '/batch', { items: batchChanges.value.map(({ body }) => body) })
    batchChanges.value = []
    batchDraft.clean()
    batchMode.value = false
    await table.value?.reload()
    ElMessage.success('已保存 ' + result.saved + ' 项配置')
  } catch (reason) {
    batchError.value = errorMessage(reason, '批量保存失败')
  } finally {
    batchBusy.value = false
  }
}
function versionFor(row: Row) {
  return row.base_version ?? row.version
}
function editableRow(row: Row) {
  if (row.read_only_source) return false
  if (isReference.value) return row.support !== 'inventory' && (!row.required || maySetUnitSecret.value && !row.locked)
  return !unitId.value || (!row.locked && row.support !== 'inventory')
}
async function persist(inherit = false) {
  if (busy.value || changingEditor.value || !canWriteConfig.value || editorContext.value !== contextKey.value) return
  const row = selected.value
  if (row && !editableRow(row)) return
  const input = draft.value
  const unit = unitId.value
  const body: Row = { unit_id: unit }
  error.value = ''
  if (row) {
    body.base_version = versionFor(row)
    if (inherit) {
      body.inherit = true
      if (isReference.value) body.referenced = true
    }
    else if (isReference.value) {
      body.referenced = row.required || input.referenced
      if (maySetUnitSecret.value && !row.locked && input.value) {
        body.value = input.value
        body.referenced = true
      }
    }
    else {
      if (input.valueMode === 'replace') {
        if (isSecret.value && !input.value) {
          error.value = '请填写新的敏感值'
          return
        }
        body.value = input.value
      }
      if (input.enabled !== !!row.enabled) body.enabled = input.enabled
      if (!unit && input.locked !== !!row.locked) body.locked = input.locked
      if (!unit && String(input.description || '').trim() !== String(row.description || '').trim()) {
        body.description = String(input.description || '').trim()
      }
      if (!unit && input.groupsText !== (row.groups || []).join('、')) {
        body.groups = splitList(String(input.groupsText || ''))
      }
      if (!unit && input.flowsText !== (row.flows || []).join('、')) {
        body.flows = splitList(String(input.flowsText || ''))
      }
      if (Object.keys(body).length === 2) {
        const index = batchMode.value ? batchChanges.value.findIndex((item) => item.key === 'id/' + row.id) : -1
        if (index >= 0) batchChanges.value.splice(index, 1)
        closeEditor()
        return
      }
    }
  } else {
    const key = input.key.trim()
    if (!key) {
      error.value = '请填写配置键'
      return
    }
    if (selectedFile.value && (!input.filename.trim() || !input.mount_path.trim().startsWith('/'))) {
      error.value = '请填写文件名和绝对挂载路径'
      return
    }
    if (isSecret.value && !input.value) {
      error.value = '请填写敏感值'
      return
    }
    Object.assign(body, {
      key, kind: input.kind, description: input.description.trim(), value: input.value,
      enabled: input.enabled,
      ...(input.groupsText?.trim() ? { groups: splitList(input.groupsText) } : {}),
      ...(input.flowsText?.trim() ? { flows: splitList(input.flowsText) } : {}),
    })
    if (!unit) body.locked = input.locked
    if (isReference.value) body.referenced = true
    if (selectedFile.value) {
      body.filename = input.filename.trim()
      body.mount_path = input.mount_path.trim()
    }
  }
  if (batchMode.value && canBatch.value) {
    stage(row ? 'id/' + row.id : 'new/' + body.key, row?.key || body.key, { ...(row && { id: row.id }), ...body })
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
async function restore() {
  const title = isReference.value ? '恢复环境敏感引用？' : '恢复环境继承？'
  if (await confirmAction(title, '将移除该部署单元对此项的覆盖。')) await persist(true)
}
async function recycleField(row: Row) {
  if (row.can_recycle && !batchMode.value && await allowed() && await recycleObject('config_field', row.id)) await reload()
}
</script>

<template>
  <div class="stack">
    <template v-if="view === 'certificates'">
      <Certificates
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
            <el-button link type="primary" @click="unitReload++">重试</el-button>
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
    <DataTable
      v-else
      :key="contextKey"
      ref="table"
      :aria-label="label"
      :endpoint="endpoint"
      :params="params"
      :columns="columns"
      :action-width="view !== 'global' && unitId ? 208 : 144"
      :inactive="!validView || imageOnly"
      :current-page="list.page.value"
      :page-size="list.size.value"
      :editing-row-key="selected?.id"
      inline-edit
      empty-title="暂无配置项"
      @paginate="list.paginate"
    >
      <template #filters>
        <SearchForm v-if="view !== 'unit' || units.length || unitLoading" label="配置查询条件"
          :expandable="validView && !imageOnly" :applied-advanced="activeAdvanced" :filled-advanced="filledAdvanced"
          @submit="applyFilters()" @reset="applyFilters(true)" v-slot="{ expanded }">
          <div v-if="view === 'unit' && !fixedUnit">
            <label for="config-app">应用</label>
            <el-select id="config-app" v-model="appDraft" placeholder="全部应用" clearable filterable :loading="unitLoading" @change="changeApp">
              <el-option v-for="app in appOptions" :key="app.value" :value="app.value" :label="app.label" />
            </el-select>
          </div>
          <EnvironmentUnitPicker v-if="view === 'unit' && !fixedUnit" id="config-unit" :value="unitDraft" :units="eligibleUnits"
            placeholder="选择部署单元" :loading="unitLoading" @change="unitDraft = $event" />
          <template v-if="view !== 'unit' || validView && !imageOnly">
            <div class="search-keyword">
              <label for="config-q">关键词</label>
              <el-input id="config-q" v-model="filters.q" placeholder="配置键、分组或描述" clearable />
            </div>
            <div v-if="view === 'sensitive' || expanded">
              <label for="config-kind">类型</label>
              <el-select id="config-kind" v-model="filters.kind" placeholder="全部类型" clearable>
                <el-option v-for="item in kindChoices" :key="item.value" :value="item.value" :label="item.label" />
              </el-select>
            </div>
            <EnvironmentUnitPicker v-if="view === 'sensitive' && !fixedUnit" id="config-unit" :value="unitDraft" :units="unitOptions"
              placeholder="查看整个环境" :loading="unitLoading" @change="unitDraft = $event" />
            <div v-if="view === 'global' || expanded && (view === 'unit' || filters.category)">
              <label for="config-category">配置分类</label>
              <el-select id="config-category" v-model="filters.category" placeholder="全部分类" clearable>
                <el-option v-for="item in categories" :key="item.value" :value="item.value" :label="item.label" />
              </el-select>
            </div>
            <div v-if="view === 'global' || expanded">
              <label for="config-state">配置状态</label>
              <el-select id="config-state" v-model="filters.state" placeholder="全部状态" clearable>
                <el-option v-for="state in stateChoices" :key="state.value" :value="state.value" :label="state.label" />
              </el-select>
            </div>
            <template v-if="expanded">
              <div v-for="field in visibleTextFilters" :key="field.key">
                <label :for="'config-' + field.key">{{ field.label }}</label>
                <el-input :id="'config-' + field.key" v-model="filters[field.key]" :placeholder="'按' + field.label + '筛选'" clearable />
              </div>
            </template>
          </template>
        </SearchForm>
        <el-alert v-if="unitError && validView && !imageOnly" :title="unitError" type="error" :closable="false" show-icon>
          <el-button link type="primary" @click="unitReload++">重试</el-button>
        </el-alert>
      </template>
      <template #empty v-if="!validView || imageOnly">
        <el-alert v-if="unitError" :title="unitError" type="error" :closable="false" show-icon>
          <el-button link type="primary" @click="unitReload++">重试</el-button>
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
          <el-button v-if="addable" type="primary" :disabled="batchBusy" @click="open()">新增配置项</el-button>
          <el-button v-if="canBatch && !batchMode" :disabled="!!selected" @click="batchMode = true">批量修改</el-button>
          <template v-if="batchMode">
            <el-button :disabled="batchBusy || !!selected" @click="stopBatch">退出批量</el-button>
            <el-button :disabled="!batchChanges.length || visible || !!selected" :loading="batchBusy" @click="saveBatch">保存 {{ batchChanges.length }} 项</el-button>
          </template>
        </div>
        <div v-if="transferView" class="env-tool-group" role="group" aria-label="配置工具与生效">
          <el-button v-if="canCopyFromEnv" :disabled="batchMode || !!selected" @click="copyDialogOpen = true">跨环境复制</el-button>
          <EnvironmentConfigTransfer :environment-id="environmentId" :view="transferView"
            :target="transferTarget" :unit-id="unitId" :category="category" :query="query"
            :flow="list.value('flow')" :group="list.value('group')" :config-key="list.value('key')"
            :description="list.value('description')" :state="view === 'control' ? 'locked' : list.value('state')"
            :kind="view === 'sensitive' ? list.value('kind') : undefined"
            :config-value="view !== 'sensitive' ? list.value('value') : undefined"
            :writable="canWriteConfig && !batchMode && !selected" @applied="reload" />
          <el-button v-if="canEffectConfig" type="success" plain :disabled="batchMode || !!selected" @click="openConfigEffect">配置生效</el-button>
        </div>
      </template>
      <template #feedback>
        <el-alert v-if="selected && error" class="config-feedback" :title="error" type="error" show-icon :closable="false" />
        <div v-if="batchMode" class="batch-feedback">
          <el-alert v-if="batchError" type="error" :title="batchError" :closable="false" />
          <span v-if="!batchChanges.length" class="muted">编辑或复制配置项，将变更加入待保存列表。</span>
          <div v-else class="env-tool-group" aria-label="待保存配置">
            <el-tag v-for="(change, index) in batchChanges" :key="change.key" :closable="!batchBusy" @close="batchChanges.splice(index, 1)">{{ change.label }}</el-tag>
          </div>
        </div>
      </template>

      <template #cell-key="{ row }">
        <span class="config-key">{{ row.key }}</span>
        <span v-if="row.label || row.description" class="config-group muted">{{ [row.label, row.description].filter(Boolean).join(' · ') }}</span>
      </template>
      <template #cell-groups="{ row }">
        <code v-if="isEditing(row) && row.mount_path" :title="'挂载路径 ' + row.mount_path">{{ row.mount_path }}</code>
        <template v-else>
          {{ row.groups?.join('、') || '—' }}
          <span v-if="row.flows?.length" class="config-group muted">{{ row.flows.join('、') }}</span>
        </template>
      </template>
      <template #cell-value="{ row }">
        <div v-if="isEditing(row)" class="config-controls">
          <template v-if="isReference">
            <el-input v-if="maySetUnitSecret && !row.locked" v-model="draft.value" type="password" autocomplete="new-password"
              aria-label="单元敏感值" placeholder="留空保留当前值" :disabled="controlsDisabled" />
            <span v-else>{{ valueLabel(row) }}</span>
          </template>
          <template v-else-if="isSecret">
            <el-select v-model="draft.valueMode" aria-label="值操作" :disabled="controlsDisabled">
              <el-option :label="'保留 · ' + valueLabel(row)" value="keep" />
              <el-option :label="unitId && !row.overridden ? '填写覆盖值' : '填写新值'" value="replace" />
            </el-select>
            <EnvironmentConfigValueField v-if="draft.valueMode === 'replace'" v-model="draft.value" inline
              :choices="valueChoices" :type="row.type" secret :disabled="controlsDisabled" />
          </template>
          <template v-else>
            <EnvironmentConfigValueField inline :model-value="draft.value" :choices="valueChoices" :type="row.type"
              :placeholder="draft.value === '' ? (row.has_value || draft.valueMode === 'replace' ? '空字符串' : '待填写') : undefined"
              :disabled="controlsDisabled" @update:model-value="updateRowValue" />
            <el-button v-if="draft.valueMode === 'replace'" link type="primary" :disabled="controlsDisabled" @click="keepRowValue">还原输入</el-button>
            <el-button v-else-if="!row.has_value && !valueChoices.length && row.type !== 'boolean'"
              link type="primary" :disabled="controlsDisabled" @click="draft.valueMode = 'replace'">设为空字符串</el-button>
            <el-button v-else-if="unitId && !row.overridden && row.has_value"
              link type="primary" :disabled="controlsDisabled" @click="draft.valueMode = 'replace'">设为覆盖值</el-button>
          </template>
        </div>
        <EnvironmentConfigValueField v-else-if="inlineEditable(row)" inline
          :model-value="pendingBody(row)?.value ?? (row.has_value ? (row.type === 'boolean' ? String(row.value) : row.value ?? '') : '')"
          :choices="(row.choices || []).map((c: Row | string) => typeof c === 'string' ? { label: c, value: c } : c)"
          :type="row.type"
          :label="row.key + ' 配置值'" :disabled="batchBusy" @update:model-value="setInline(row, 'value', String($event ?? ''))" />
        <template v-else>
          <template v-if="secretRow(row) && row.id in revealedValues">
            <code class="mono">{{ revealedValues[row.id] || '（空字符串）' }}</code>
          </template>
          <template v-else>
            <span v-if="view === 'sensitive' && row.has_value" class="secret-mask" aria-hidden="true">••••••••</span>{{ valueLabel(row) }}
          </template>
          <el-button
            v-if="secretRow(row) && row.has_value && canRevealSecret"
            link
            type="primary"
            class="reveal-secret-btn"
            :loading="revealingId === row.id"
            @click="revealSecret(row)"
          >{{ row.id in revealedValues ? '隐藏' : '查看明文' }}</el-button>
        </template>
      </template>
      <template #cell-source="{ row }">
        <el-switch v-if="isEditing(row) && !unitId && !isInventory" v-model="draft.locked"
          aria-label="锁定环境值" active-text="锁定" title="锁定值在此环境的所有部署单元生效" :disabled="controlsDisabled" />
        <template v-else>{{ sourceLabel(row) }}<span class="config-group muted">{{ kindLabel(row) }}</span></template>
      </template>
      <template #cell-enabled="{ row }">
        <template v-if="isEditing(row)">
          <el-switch v-if="isReference" v-model="draft.referenced" aria-label="引用环境敏感配置"
            :title="row.required ? '预置要求引用' : row.has_value ? '发布时读取敏感值' : '敏感值补齐后才能发布该部署单元'"
            :disabled="controlsDisabled || row.required" />
          <el-switch v-else v-model="draft.enabled" aria-label="启用" :disabled="controlsDisabled || isInventory" />
        </template>
        <el-switch v-else-if="inlineEditable(row)" :model-value="pendingBody(row)?.enabled ?? !!row.enabled"
          :aria-label="row.key + ' 启用'" :disabled="batchBusy" @update:model-value="setInline(row, 'enabled', !!$event)" />
        <el-tag v-else-if="row.support === 'inventory'" type="info" size="small">登记项</el-tag>
        <el-tag v-else-if="isReference" :type="row.referenced ? 'success' : 'info'" size="small">
          {{ row.referenced ? unitSecretOverride(row) ? '单元敏感值' : '已引用' : '未引用' }}
        </el-tag>
        <el-tag v-else :type="row.enabled ? 'success' : 'info'" size="small">
          {{ row.enabled ? '已启用' : '未启用' }}
        </el-tag>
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
        <el-button v-if="selected?.id !== row.id && canBatch && !batchBusy && !secretRow(row) && !row.locked && !row.read_only_source && row.support !== 'inventory' && row.category !== 'structure' && ['file', 'env'].includes(row.kind)"
          link type="primary" @click="copy(row)">复制</el-button>
        <el-dropdown v-if="selected?.id !== row.id && row.can_recycle && !batchMode" trigger="click">
          <el-button link :aria-label="'更多 ' + row.key + ' 操作'">更多</el-button>
          <template #dropdown><el-dropdown-menu>
            <el-dropdown-item class="danger-item" @click="recycleField(row)">删除配置项</el-dropdown-item>
          </el-dropdown-menu></template>
        </el-dropdown>
      </template>
    </DataTable>
    <EditorDialog
      :model-value="visible"
      :title="copying ? '复制配置项' : '新增配置项'"
      :size="selectedFile ? 'large' : 'medium'"
      :confirm-text="batchMode ? '加入待保存' : '保存'"
      :busy="busy"
      :error="error"
      :before-close="allowed"
      @update:model-value="closeEditor"
      @save="persist()"
    >
      <el-form label-position="top" :disabled="busy" class="form-grid">
        <el-form-item label="配置键" required>
          <el-input v-model="draft.key" aria-label="配置键" />
        </el-form-item>
        <el-form-item label="用途" required>
          <el-select v-model="draft.kind" aria-label="用途">
            <el-option v-for="kind in kindChoices" :key="kind.value" :value="kind.value" :label="kind.label" />
          </el-select>
        </el-form-item>
        <el-form-item label="说明" class="wide">
          <el-input v-model="draft.description" aria-label="说明" />
        </el-form-item>
        <el-form-item label="分组（可选）">
          <el-input v-model="draft.groupsText" aria-label="分组" placeholder="多个分组用顿号或逗号分隔" />
        </el-form-item>
        <el-form-item label="业务流程类型（可选）">
          <el-input v-model="draft.flowsText" aria-label="业务流程类型" placeholder="多个流程用顿号或逗号分隔" />
        </el-form-item>
        <el-form-item v-if="selectedFile" label="文件名" required>
          <el-input v-model="draft.filename" aria-label="文件名" />
        </el-form-item>
        <el-form-item v-if="selectedFile" label="挂载路径" required>
          <el-input v-model="draft.mount_path" aria-label="挂载路径" placeholder="/etc/app/config" />
        </el-form-item>
        <EnvironmentConfigValueField v-model="draft.value" class="wide" :secret="isSecret" :file="selectedFile" />
        <el-form-item label="启用">
          <el-switch v-model="draft.enabled" aria-label="启用" />
        </el-form-item>
        <el-form-item v-if="!unitId" label="锁定环境值">
          <el-switch v-model="draft.locked" aria-label="锁定环境值" />
          <p class="field-help">锁定值在此环境的所有部署单元生效。</p>
        </el-form-item>
      </el-form>
    </EditorDialog>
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
.config-key { font-family: var(--hi-font-mono); overflow-wrap: anywhere; }
.config-group { display: block; line-height: 17px; overflow: hidden; text-overflow: ellipsis; }
.secret-mask { margin-inline-end: 6px; letter-spacing: .05em; }
.reveal-secret-btn { margin-inline-start: 8px; }
.config-controls { display: flex; align-items: center; gap: 8px; }
.config-controls > .el-select { flex: 1 1 0; min-width: 0; }
.config-feedback { margin-bottom: 12px; }
.batch-feedback { display: grid; gap: 8px; margin-bottom: 12px; }
</style>
