<script setup lang="ts">
import { Connection, Delete, EditPen, Search, View } from '@element-plus/icons-vue'
import { clone, validateFields } from "@/domain/forms";
import { errorMessage } from "@/domain/format";
import { useWorkspaceStore } from "@/stores/workspace";
import PageHeader from "@/components/PageHeader.vue";
import EditorDialog from "@/components/EditorDialog.vue";
import ResourceEntryFields from "@/components/ResourceEntryFields.vue";
import EnvironmentSlotDialog from "@/components/EnvironmentSlotDialog.vue";
import ResourceDetailDialog from "@/components/ResourceDetailDialog.vue";
import {
  ledgerCheckTag, ledgerChecks, ledgerSources, ledgerStateTag, ledgerStates, offeredTypes,
  type InfrastructureKey, type LedgerResource, type ResourceTypeDefinition,
} from "@/domain/environmentInfrastructure";
import type { LegacyFields } from "@/api/legacy"
import type { Field } from "@/components/Fields.vue";
import { computed, onMounted, onScopeDispose, ref, watch } from "vue";
import { ElMessage as message } from "element-plus";
import { api } from "@/api/http";
import { useSession } from "@/stores/session";
import { confirmAction, useDraft } from "@/composables/workflow";
import { requestId } from "@/domain/request-id";
import { recycleObject } from "@/composables/useRecycle"
import type { TableHandle } from '@/components/dataTable'
import { useRowEditor } from "@/composables/list/useRowEditor";
import DataTable from "@/components/DataTable.vue";
import WorkspaceFilters from "@/components/WorkspaceFilters.vue";
import { environmentOwnsScope, useWorkspaceContext, useContextQuery } from "@/composables/useWorkspace";
import { useRoute, useRouter } from "vue-router";
import ListSearch from "@/components/ListSearch.vue";
import EnvironmentConfigTransfer from "@/components/EnvironmentConfigTransfer.vue";
import { useListLocation } from "@/composables/useListLocation";
const props = defineProps<{environmentId?: number}>();
const route = useRoute(), router = useRouter(), context = useContextQuery(), workspace = useWorkspaceContext();
const location = useListLocation();
const platformOnly = computed(() => !props.environmentId && route.query.scope_type === 'platform');
const fixedScope = computed(() => props.environmentId ? {environment_id:props.environmentId} : platformOnly.value ? {scope_type:'platform',scope_id:0} : {});
const listParams = computed(() => ({
  ...(props.environmentId ? { service_id: context.value.service_id, app_id: location.value('ledger_app'), project_id: location.value('ledger_project'), include_requirements: '1',
    state: location.value('ledger_state'), source: location.value('ledger_source'), check: location.value('ledger_check') } : context.value),
  ...fixedScope.value, q:route.query.q, type:route.query.type,
}));
// The environment's 资源台账 follows the reference platform's 资源管理: 操作 right after 序号, then 资源名称, 资源类型,
// 状态, 检测结果, 添加方式 and who created and last saved each resource. Scope and bindings are in 查看.
const columns = computed(() => props.environmentId ? [
  { field: 'name', title: '资源名称', minWidth: 132 }, { field: 'type', title: '资源类型', minWidth: 118 },
  { field: 'state', title: '状态', minWidth: 80 }, { field: 'check', title: '检测结果', minWidth: 92 },
  { field: 'source_label', title: '添加方式', minWidth: 82 }, { field: 'created_at', title: '创建时间', minWidth: 132 },
  { field: 'created_by_name', title: '创建人', minWidth: 68 }, { field: 'updated_at', title: '最后更新时间', minWidth: 132 },
  { field: 'updated_by_name', title: '最后更新人', minWidth: 96 },
] : [
  { field: 'name', title: '资源名称' }, { field: 'type', title: '资源类型' }, { field: 'scope_type', title: '作用域' },
  { field: 'scope_name', title: '范围对象' }, { field: 'bound_services', title: '已绑定服务', minWidth: 240 }, { field: 'updated_at', title: '最近更新', minWidth: 140 },
]);
const search = ref(String(route.query.q || ''));
watch(() => route.query.q, value => { search.value = String(value || '') });
const typeFilter = ref(location.value('type'));
const serviceFilter = ref<number | undefined>();
watch(() => [route.query.type, context.value.service_id], () => {
  typeFilter.value = location.value('type');
  serviceFilter.value = Number(context.value.service_id) || undefined;
}, { immediate: true });
// The ledger's filters (资源类型, 资源名称, 状态, 添加方式, 检测结果状态) apply as they change and live in the URL.
const stateFilter = ref(''), sourceFilter = ref(''), checkFilter = ref('')
watch(() => [route.query.ledger_state, route.query.ledger_source, route.query.ledger_check], () => {
  stateFilter.value = location.value('ledger_state')
  sourceFilter.value = location.value('ledger_source')
  checkFilter.value = location.value('ledger_check')
}, { immediate: true })
// Links from other pages may narrow the ledger to a project or application; they show as removable tags.
const linkedFilters = computed(() => {
  const project = workspace.data.value.projects.find(p => p.id === Number(route.query.ledger_project))
  const app = workspace.data.value.apps.find(a => a.id === Number(route.query.ledger_app))
  return [
    ...(route.query.ledger_project ? [{ key: 'ledger_project', label: '绑定项目：' + (project?.name || route.query.ledger_project) }] : []),
    ...(route.query.ledger_app ? [{ key: 'ledger_app', label: '绑定应用：' + (app?.name || route.query.ledger_app) }] : []),
  ]
})
const filtering = computed(() => !!(location.value('q') || location.value('type') || location.value('ledger_state') || location.value('ledger_source')
  || location.value('ledger_check') || linkedFilters.value.length))
function applyQuery(reset = false) {
  if (reset) { search.value = ''; typeFilter.value = ''; serviceFilter.value = undefined; stateFilter.value = ''; sourceFilter.value = ''; checkFilter.value = '' }
  void location.filter({ q: search.value.trim() || undefined, type: typeFilter.value || undefined,
    service_id: props.environmentId ? undefined : serviceFilter.value?.toString(),
    ...(props.environmentId ? { ledger_state: stateFilter.value || undefined, ledger_source: sourceFilter.value || undefined, ledger_check: checkFilter.value || undefined } : {}),
    ...(reset ? { ledger_project: undefined, ledger_app: undefined } : {}) })
}
let searchTimer: ReturnType<typeof setTimeout> | undefined
onScopeDispose(() => clearTimeout(searchTimer))
/** The name filter applies a moment after typing stops, or at once on Enter. */
function typed(now = false) {
  clearTimeout(searchTimer)
  if (now) applyQuery()
  else searchTimer = setTimeout(() => applyQuery(), 400)
}
/** A resource being edited: its fields and attribute values as the form holds them (maps as JSON text). */
type ResourceDraft = Record<string, unknown> & {
  name?: string; type?: string; scope_type?: string; scope_id?: number | string; parent_id?: number
  description?: string; attributes?: Record<string, unknown>; dependency_ids?: number[]
}
/** Body of POST /api/resources and PUT /api/resources/{id}, before the base version is added. */
type ResourceWrite = {
  name: string; type?: string; scope_type?: string; scope_id: number; parent_id?: number
  description: string; attributes?: Record<string, unknown>; dependency_ids?: number[]
}
type CheckResult = { status?: string; ok?: boolean; message?: string }
const session = useSession(),
  table = ref<TableHandle>(),
  types = ref<Record<string, LegacyFields>>({}),
  configKeys = ref<Record<string, InfrastructureKey[]>>({}),
  // A new resource is registered in a dialog (`draft`); an existing one is edited in a form under its row.
  draft = ref<ResourceDraft>({ attributes: {} }),
  error = ref(""),
  dependencyCandidates=ref<LegacyFields[]>([]),
  busy = ref(false),
  checkingId = ref<number>();
// Ledger rows are either a registered instance or a resource item (KEY) that has no instance yet.
const canEditSlots = computed(() => !!props.environmentId && session.environment(props.environmentId, 'environment.config'))
const addingSlot = ref(false)
// New resources and items are offered only of types still in use; a retired type keeps its label on existing rows.
const typeOptions = computed(() => offeredTypes(types.value as Record<string, ResourceTypeDefinition>, typeFilter.value).map(([value, item]) => ({ value, label: item.label })))
function typeLabel(row: LedgerResource) {
  const type = row.type || ''
  return row.slot_key ? row.readiness?.label || row.type_label || type : (types.value[type] as ResourceTypeDefinition | undefined)?.label || row.type_label || type
}
/** What a resource item without an instance of its own is linked to (a cluster, the namespaces). */
function slotTarget(row: LedgerResource) {
  const r = row.readiness
  if (!r || r.status !== 'configured') return ''
  if (r.namespace_count || r.prepared_namespace_count !== undefined) return r.reason || ''
  return row.target_name || r.target || ''
}
function stateTip(row: LedgerResource) {
  if (row.missing?.length) return '待补充：' + row.missing.join('、')
  if (row.slot_key && row.state === 'pending') return row.required ? '必需的资源项，尚未登记或关联实例' : '按需的资源项，尚未登记或关联实例'
  return ''
}
function slotLink(key: string) {
  return { path: '/environments/' + props.environmentId, query: { ...route.query, tab: 'infra', panel: 'resources', mode: undefined, slot: key } }
}
const detail = ref<LedgerResource>(), detailOpen = ref(false)
function view(row: LedgerResource) { detail.value = row; detailOpen.value = true }
const selected = ref<LedgerResource[]>([])
const selectable = (row: LedgerResource) => !row.slot_key && writable(row as LegacyFields)
const batchBusy = ref(false), checkingAll = ref(false)
/** 批量删除: one confirmation for the selected resources, each then moved to the recycle bin on its own; the ones
 * that cannot go (still bound, or referenced) are reported with the reason. */
async function removeSelected() {
  const rows = selected.value.filter(selectable)
  if (!rows.length || batchBusy.value) return
  if (!await confirmAction(`将选中的 ${rows.length} 个资源移入回收站？`, '仍被部署单元绑定或被其他资源引用的资源不会删除，结果会逐项列出。')) return
  batchBusy.value = true
  const failures: string[] = []
  let removed = 0
  try {
    for (const row of rows) {
      const target = { type: 'resource', id: Number(row.id) }
      try {
        const preview = await api.post<{ can_apply: boolean; token: string; blockers: { message: string }[] }>('/api/recycle/preview', { target, selected: [] })
        if (!preview.can_apply) {
          failures.push(row.name + '：' + (preview.blockers.map(b => b.message).join('；') || '暂不能删除'))
          continue
        }
        await api.post('/api/recycle/apply', { target, selected: [], preview_token: preview.token }, { 'Idempotency-Key': requestId() })
        removed++
      } catch (e) {
        failures.push(row.name + '：' + errorMessage(e, '删除失败'))
      }
    }
  } finally {
    batchBusy.value = false
    table.value?.clearSelection()
    useWorkspaceStore().invalidate()
    await table.value?.reload()
  }
  if (failures.length) message.warning({ message: (removed ? `已移入回收站 ${removed} 个；` : '') + `${failures.length} 个未删除：` + failures.join('；'), duration: 8000, showClose: true })
  else message.success(`已将 ${removed} 个资源移入回收站`)
}
type LedgerCheck = { items: { name: string; status: string; message: string }[]; counts: Record<string, number> }
/** 一键检测: the selected resources, or every resource of the ledger when none is selected. */
async function checkAll() {
  if (!props.environmentId || checkingAll.value) return
  checkingAll.value = true
  try {
    const ids = selected.value.filter(row => !row.slot_key).map(row => Number(row.id))
    const result = await api.post<LedgerCheck>('/api/environments/' + props.environmentId + '/resources/check', ids.length ? { ids } : {})
    const { success = 0, failed = 0, skipped = 0 } = result.counts
    const failedNames = result.items.filter(item => item.status === 'failed').map(item => item.name)
    const text = `检测 ${result.items.length} 个资源：通过 ${success} 个` + (failed ? `，失败 ${failed} 个（${failedNames.join('、')}）` : '') + (skipped ? `，${skipped} 个因检测过于频繁未检测` : '')
    if (failed || skipped) message.warning({ message: text, duration: 6000, showClose: true })
    else message.success(text)
  } catch (e) {
    message.error(errorMessage(e, '一键检测失败'))
  } finally {
    checkingAll.value = false
    void table.value?.reload()
  }
}
async function slotAdded() {
  useWorkspaceStore().invalidate()
  await table.value?.reload()
  message.success('已添加资源项')
}
defineExpose({ reload: () => table.value?.reload() })
const usage=ref<LegacyFields|null>(null),usageOpen=ref(false);
const usageKindNames: Record<string, string> = {
  service_binding: '服务绑定',
  resource_parent: '下级资源',
  resource_dependency: '依赖资源',
  environment_slot: '环境预制资源',
  environment_catalog: '环境配置目录',
  application_template: '应用部署模板',
  namespace_profile: '命名空间档案',
};
async function showUsage(row:LegacyFields){try{usage.value=await api.get<LegacyFields>("/api/resources/"+row.id+"/usage");usageOpen.value=true}catch(e){message.error(errorMessage(e,'读取引用失败'))}}
async function checkResource(row: LegacyFields) {
  if (checkingId.value === row.id) return;
  checkingId.value = row.id;
  try {
    const result = await api.post<CheckResult>(`/api/resources/${row.id}/check`);
    if (result?.status === 'failed' || result?.ok === false) message.error(result.message || '资源连通检测失败');
    else message.success(result?.message || '资源连通检测正常');
    // The ledger's status column shows the probe just recorded.
    void table.value?.reload();
  } catch (e) {
    message.error(errorMessage(e, '资源连通检测失败'));
  } finally {
    if (checkingId.value === row.id) checkingId.value = undefined;
  }
}
function withinDraftScope(resource: LegacyFields) {
  const form = active.value
  if (resource.scope_type === "platform" ||
    (resource.scope_type === form.scope_type && resource.scope_id === form.scope_id)) {
    return true;
  }
  if (form.scope_type === "namespace" && resource.scope_type === "environment" && form.scope_id) {
    const ns = workspace.data.value.namespaces.find(n => n.id === Number(form.scope_id));
    return !!ns && ns.environment_id === resource.scope_id;
  }
  return false;
}
const parents = computed(() => dependencyCandidates.value
  .filter(r => r.type === types.value[active.value.type ?? '']?.parent && withinDraftScope(r))
  .map(r => ({label: r.name, value: r.id})))
const creationDependencies = computed(() => dependencyCandidates.value.filter(r =>
  types.value[active.value.type ?? '']?.dependencies?.includes(r.type) && withinDraftScope(r)
))
const writable = (row: LegacyFields) => {
  if (props.environmentId && !environmentOwnsScope(workspace.data.value, props.environmentId, row)) return false;
  if(row.type==='swr' && row.scope_type==='platform')return false
  if (row.scope_type === 'namespace') return session.scoped('namespace', Number(row.scope_id), 'resource.manage')
  return session.environment(row.scope_type === 'environment' ? Number(row.scope_id) : undefined, 'resource.manage')
};
const platformRegistryDraft=computed(()=>draft.value.scope_type==='platform' && draft.value.type==='swr')
const canCreate = computed(() => session.environment(props.environmentId, 'resource.manage') || (!platformOnly.value && workspace.data.value.namespaces.some(n =>
  (!props.environmentId || n.environment_id === props.environmentId) && session.scoped('namespace', n.id, 'resource.manage'))));
const listKeys = ['q','type','service_id','project_id','app_id','environment_id','scope_type','page','size','tab','panel','ledger_state','ledger_source','ledger_check','ledger_project','ledger_app']
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value, watchQuery: key => listKeys.includes(key) });
const opening = ref(false)
let editorRequest: AbortController | undefined
onScopeDispose(() => editorRequest?.abort())
function dismissRegistration() {
  closeRegistration()
  if (slotRegistration.value && props.environmentId) {
    void router.replace({ path: '/environments/' + props.environmentId, query: { tab: 'infra', panel: 'resources', project_id: route.query.project_id, app_id: route.query.app_id } })
  }
}
function closeRegistration() {
  editorRequest?.abort()
  visible.value = false
  draft.value = { attributes: {} }
  error.value = ''
  clean()
}
watch(() => [JSON.stringify(listParams.value), location.page.value, location.size.value], () => {
  if (opening.value || visible.value) closeRegistration()
})
const visible = ref(false);
const attrFields = computed<Field[]>(() =>
  Object.entries(types.value[active.value.type ?? '']?.attributes || {}).map(([key, v]) => {
    const d = v as LegacyFields;
    return {
      key,
      label: d.label,
      required: d.required,
      type: d.secret
        ? "password"
        : d.choices
          ? "select"
          : d.type === "integer"
            ? "number"
            : d.type === "boolean"
              ? "boolean"
              : d.type === "map"
                ? "textarea"
                : "text",
      options: d.choices?.map((x: string) => ({ label: x, value: x })),
      min: d.min,
      max: d.max,
      help: d.secret && editing.value ? "留空保留原内容" : d.hint,
    };
  }),
);
onMounted(async () => {
  try {
    const catalog = await api.get<LegacyFields>("/api/resource-types");
    types.value = catalog.types;
    configKeys.value = catalog.config_keys || {};
  } catch (e) {
    error.value = errorMessage(e, "资源类型加载失败");
  }
});
watch(
  () => draft.value.type,
  (nextType, prevType) => {
    if (nextType) {
      if (prevType && prevType !== nextType) {
        draft.value.parent_id = undefined;
        draft.value.dependency_ids = [];
      }
      draft.value.attributes = Object.fromEntries(
        Object.entries(types.value[nextType]?.attributes || {})
          .filter(([, v]) => (v as LegacyFields).default !== undefined)
          .map(([k, v]) => [k, (v as LegacyFields).type === "map" ? JSON.stringify((v as LegacyFields).default, null, 2) : (v as LegacyFields).default]),
      );
    }
  },
  { immediate: true },
);
const slotRegistration = computed(() => {
  const key = route.query.for_slot, type = route.query.type
  if (!props.environmentId || typeof key !== 'string' || typeof type !== 'string' || !types.value[type]) return
  if (key === type) return { key, type, name: '' }
  if (key.startsWith(type + '/')) return { key, type, name: key.slice(type.length + 1) }
})
watch([slotRegistration, canCreate], ([slot, can]) => {
  if (slot && can) void register(slot.name)
}, { immediate: true, flush: 'post' })
/** Loads what the form of a resource (or of a new one) needs, and returns the draft it starts from. */
async function loadForm(row: LegacyFields | undefined, name: string, signal: AbortSignal) {
  if (!Object.keys(types.value).length) types.value = (await api.get<LegacyFields>('/api/resource-types', {}, signal)).types
  const detail = row ? await api.get<LegacyFields>('/api/resources/' + row.id, {}, signal) : undefined
  const data: LegacyFields = row
    ? { ...clone(row), ...detail, dependency_ids: (detail?.dependencies || []).map((item: LegacyFields) => item.id) }
    : { name, type: route.query.type || 'gauss_db', scope_type: props.environmentId ? 'environment' : 'platform',
        scope_id: props.environmentId || 0, attributes: {}, dependency_ids: [] }
  const type = types.value[data.type]
  data.attributes = { ...(data.attributes || {}) }
  for (const [key,value] of Object.entries(data.attributes)) {
    const attribute = type?.attributes?.[key]
    if (attribute?.secret) delete data.attributes[key]
    else if (attribute?.type === 'map' && value && typeof value === 'object') data.attributes[key] = JSON.stringify(value, null, 2)
  }
  const candidates: LegacyFields[] = []
  if (type?.parent || type?.dependencies?.length || !row) {
    let total = 0
    do {
      const page = await api.get<LegacyFields>('/api/resources', { ...fixedScope.value, offset: candidates.length, limit: 100 }, signal)
      candidates.push(...page.items)
      total = page.total
      if (!page.items.length) break
    } while (candidates.length < total)
  }
  if (signal.aborted) return undefined
  dependencyCandidates.value = candidates
  return data
}
/** The request body of a draft, or what is wrong with it. */
function bodyOf(d: ResourceDraft, existing: boolean): { body?: ResourceWrite; problem?: string } {
  if (!String(d.name || '').trim()) return { problem: '请填写资源名称' };
  if (d.scope_type !== 'platform' && !d.scope_id) return { problem: '请选择资源所属范围对象' };
  if (!writable(d)) return { problem: '请选择当前范围内可维护的资源对象' };
  const attrDefs = types.value[d.type ?? '']?.attributes || {};
  const requiredFields = attrFields.value.filter(f => f.required && !(existing && (attrDefs[f.key] as LegacyFields)?.secret));
  const missing = validateFields(requiredFields, d.attributes || {});
  if (missing) return { problem: missing };
  for (const [k, def] of Object.entries(attrDefs)) {
    const val = d.attributes?.[k];
    if ((def as LegacyFields).type === 'map' && typeof val === 'string' && val.trim()) {
      try {
        const parsed = JSON.parse(val);
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('invalid');
      } catch {
        return { problem: `${(def as LegacyFields).label || k} 需填写合法的 JSON 对象` };
      }
    }
  }
  return { body: {
    name: String(d.name).trim(),
    type: d.type,
    scope_type: d.scope_type,
    scope_id: Number(d.scope_id),
    parent_id: d.parent_id,
    description: d.description || "",
    attributes: d.attributes,
    dependency_ids: d.dependency_ids,
  } };
}
const rowEditor = useRowEditor<LegacyFields, ResourceDraft>({
  // A resource item without an instance has nothing to open; everything else opens, read-only when not maintainable.
  editable: row => !row.slot_key,
  writable: row => writable(row),
  draft: row => clone(row),
  guardQuery: key => listKeys.includes(key),
  prepare: (row, signal) => loadForm(row, '', signal),
  validate: ({ draft: data }) => bodyOf(data, true).problem,
  save: ({ row, draft: data }) => api.put(`/api/resources/${row.id}`, { ...bodyOf(data, true).body, base_version: row.version || 0 }),
  saved: () => {
    useWorkspaceStore().invalidate();
    message.success("资源已保存");
  },
})
const editing = computed(() => rowEditor.row.value ?? null)
// The form in use: of the open row, or of the registration dialog.
const active = computed(() => rowEditor.draft.value ?? draft.value)
async function register(name = '') {
  if (busy.value || opening.value || !await rowEditor.leave()) return
  opening.value = true
  editorRequest?.abort()
  const request = editorRequest = new AbortController()
  try {
    if (visible.value && !await allowed()) return
    const data = await loadForm(undefined, name, request.signal)
    if (!data) return
    draft.value = data
    error.value = ''
    clean()
    visible.value = true
  } catch (reason) {
    if (!request.signal.aborted) message.error(reason instanceof Error ? reason.message : '资源加载失败')
  } finally {
    opening.value = false
  }
}
async function save() {
  if (busy.value || !visible.value) return;
  const { body, problem } = bodyOf(draft.value, false);
  error.value = problem || "";
  if (!body) return;
  busy.value = true;
  try {
    const slot = slotRegistration.value
    const created = await api.post<{ id: number }>("/api/resources", { ...body, base_version: 0 });
    closeRegistration();
    useWorkspaceStore().invalidate();
    if (slot && created?.id && props.environmentId && session.environment(props.environmentId, 'environment.config')) {
      busy.value = false
      await router.replace({ path: '/environments/' + props.environmentId, query: { tab: 'infra', panel: 'resources',
        focus_slot: slot.key, choose_resource: String(created.id), project_id: route.query.project_id, app_id: route.query.app_id } })
      message.success('实例已登记，请确认关联')
    } else {
      await table.value?.reload()
      message.success("资源已保存")
    }
  } catch (e) {
    error.value = errorMessage(e, "保存失败");
  } finally {
    busy.value = false;
  }
}
async function remove(row: LegacyFields) {
  if (await recycleObject('resource', row.id)) {
    useWorkspaceStore().invalidate();
    await table.value?.reload();
  }
}
</script>
<template><div class="stack" :class="{'collection-page':!environmentId}"><PageHeader :compact="!!environmentId" :title="platformOnly ? '平台共享资源' : '资源管理'" :refresh="()=>table?.reload()"/>
  <!-- @vue-generic {LegacyFields, ResourceDraft} -->
  <DataTable ref="table" :current-page="location.page.value" :page-size="location.size.value" @paginate="location.paginate"
    :aria-label="environmentId ? '资源台账' : '资源管理'" :action-width="environmentId ? 104 : 210" :actions-first="!!environmentId"
    :class="{ 'ledger-table': !!environmentId }" :selectable="environmentId ? selectable : undefined" v-model:selected="selected" selection-noun="个资源"
    :endpoint="environmentId ? '/api/environments/' + environmentId + '/resources' : '/api/resources'" :params="listParams"
    :editor="rowEditor" :columns="columns" :mobile-fields="environmentId ? ['name','type','state','check','source_label','updated_at'] : undefined">
    <template #toolbar>
      <div v-if="environmentId" class="ledger-filters" role="search" aria-label="资源查询条件">
        <el-select v-model="typeFilter" placeholder="资源类型" aria-label="资源类型" clearable filterable @change="applyQuery()">
          <el-option v-for="item in typeOptions" :key="item.value" :label="item.label" :value="item.value" />
          <el-option v-for="(label,key) in {cluster:'目标集群',namespace:'命名空间'}" :key="key" :label="label" :value="key" />
        </el-select>
        <el-input v-model="search" :prefix-icon="Search" clearable placeholder="资源名称" aria-label="资源名称"
          @input="typed()" @keyup.enter="typed(true)" @clear="typed(true)" />
        <el-select v-model="stateFilter" placeholder="状态" aria-label="状态" clearable @change="applyQuery()">
          <el-option v-for="item in ledgerStates" :key="item.value" :label="item.label" :value="item.value" />
        </el-select>
        <el-select v-model="sourceFilter" placeholder="添加方式" aria-label="添加方式" clearable @change="applyQuery()">
          <el-option v-for="item in ledgerSources" :key="item" :label="item" :value="item" />
        </el-select>
        <el-select v-model="checkFilter" placeholder="检测结果状态" aria-label="检测结果状态" clearable @change="applyQuery()">
          <el-option v-for="item in ledgerChecks" :key="item.value" :label="item.label" :value="item.value" />
        </el-select>
        <el-button v-if="filtering" link type="primary" @click="applyQuery(true)">重置</el-button>
        <span v-for="item in linkedFilters" :key="item.key" class="ledger-linked">
          <el-tag closable disable-transitions @close="location.filter({ [item.key]: undefined })">{{ item.label }}</el-tag>
        </span>
      </div>
      <template v-else>
        <WorkspaceFilters v-if="!platformOnly" :extra-filters="[{key:'type', title:'资源类型', options: typeOptions}]" />
        <ListSearch v-else v-model="search" label="搜索资源名称" placeholder="搜索资源名称"
          @submit="applyQuery()" @reset="applyQuery(true)">
          <label><span>资源类型</span><el-select v-model="typeFilter" placeholder="全部资源类型" aria-label="筛选资源类型" clearable>
            <el-option v-for="item in typeOptions" :key="item.value" :label="item.label" :value="item.value" />
          </el-select></label>
        </ListSearch>
      </template>
    </template>
    <template v-if="!environmentId" #cell-bound_services="{row}"><div class="binding-links">
      <RouterLink v-for="svc in row.bound_services || []" :key="svc.id" :to="{ path: '/services/' + svc.id, query: { tab: 'bindings' } }">{{ svc.name + ' · ' + (svc.environment_name || svc.namespace_name) }}</RouterLink>
      <span v-if="!row.bound_services?.length" class="muted">当前范围内无服务绑定</span>
    </div></template>
    <template #operations>
      <el-button v-if="canCreate" type="primary" :disabled="opening || busy || rowEditor.busy.value" @click="register()">{{ environmentId ? '新增' : '登记资源' }}</el-button>
      <template v-if="environmentId">
        <el-button :disabled="!selected.length || batchBusy" :loading="batchBusy" @click="removeSelected">批量删除</el-button>
        <el-button :loading="checkingAll" :title="selected.length ? '检测选中的资源' : '检测资源台账中的全部资源'" @click="checkAll">一键检测</el-button>
        <EnvironmentConfigTransfer :environment-id="environmentId" view="resources" target="资源台账"
          :query="location.value('q')" :resource-type="location.value('type')" :service-id="context.service_id" :project-id="Number(location.value('ledger_project')) || undefined" :app-id="Number(location.value('ledger_app')) || undefined"
          :writable="canCreate" @applied="table?.reload()" />
        <el-button v-if="canEditSlots" @click="addingSlot = true">添加资源项</el-button>
      </template>
    </template>
    <template v-if="!environmentId" #empty><el-button v-if="canCreate && !route.query.q && !route.query.type" link type="primary" @click="register()">登记首个资源</el-button></template>
    <template v-if="environmentId" #cell-name="{row}">
      <span class="ledger-name">{{ row.name || '—' }}</span>
      <small v-if="row.slot_key && slotTarget(row)" class="ledger-sub">关联：{{ slotTarget(row) }}</small>
      <small v-else-if="row.slot_key && row.state === 'pending'" class="ledger-sub">{{ row.required ? '必需' : '按需' }}</small>
      <small v-else-if="row.slot_names?.length" class="ledger-sub" :title="'资源项 KEY：' + row.slot_names.join('、')">KEY：{{ row.slot_names.join('、') }}</small>
    </template>
    <template #cell-type="{row,value}">
      <template v-if="environmentId">
        <span>{{ typeLabel(row) }}</span>
        <small class="ledger-sub">{{ row.type }}</small>
      </template>
      <template v-else>{{ types[String(value)]?.label || row.type_label || value }}</template>
    </template>
    <template v-if="environmentId" #cell-state="{row}">
      <el-tooltip :disabled="!stateTip(row)" :content="stateTip(row)" placement="top">
        <el-tag size="small" effect="light" :type="ledgerStateTag(row).tone" disable-transitions>{{ ledgerStateTag(row).label }}</el-tag>
      </el-tooltip>
    </template>
    <template v-if="environmentId" #cell-check="{row}">
      <el-tooltip :disabled="!row.readiness?.check_message || row.check !== 'failed'" :content="row.readiness?.check_message || ''" placement="top">
        <el-tag size="small" effect="light" :type="ledgerCheckTag(row).tone" disable-transitions>{{ ledgerCheckTag(row).label }}</el-tag>
      </el-tooltip>
    </template>
    <template #actions="{row}">
      <template v-if="environmentId">
        <el-tooltip v-if="row.slot_key" :content="row.state === 'linked' ? '查看关联' : '登记或关联实例'" placement="top">
          <el-button link type="primary" :icon="row.state === 'linked' ? View : EditPen" :aria-label="(row.state === 'linked' ? '查看关联 ' : '登记或关联实例 ') + row.name"
            @click="router.push(slotLink(row.slot_key))" />
        </el-tooltip>
        <template v-else>
          <el-tooltip v-if="writable(row)" content="编辑" placement="top">
            <el-button link type="primary" :icon="EditPen" :loading="rowEditor.isOpening(row)" :disabled="opening || busy || rowEditor.busy.value"
              :aria-label="'编辑资源 ' + row.name" @click="rowEditor.open(row)" />
          </el-tooltip>
          <el-tooltip content="查看" placement="top">
            <el-button link type="primary" :icon="View" :aria-label="'查看资源 ' + row.name" @click="view(row)" />
          </el-tooltip>
          <el-tooltip v-if="writable(row)" content="删除" placement="top">
            <el-button link class="quiet-danger" :icon="Delete" :disabled="batchBusy" :aria-label="'删除资源 ' + row.name" @click="remove(row)" />
          </el-tooltip>
          <el-tooltip content="检测" placement="top">
            <el-button link type="primary" :icon="Connection" :loading="checkingId === row.id" :disabled="opening || busy || (checkingId != null && checkingId !== row.id)"
              :aria-label="'连通检测 ' + row.name" @click="checkResource(row)" />
          </el-tooltip>
        </template>
      </template>
      <template v-else>
        <el-button link type="primary" :loading="rowEditor.isOpening(row)" :disabled="opening || busy || rowEditor.busy.value" :aria-label="(writable(row) ? '编辑资源 ' : '查看资源 ') + row.name" @click="rowEditor.open(row)">{{ writable(row) ? '编辑' : '查看' }}</el-button>
        <el-button link type="primary" :loading="checkingId === row.id" :disabled="opening || busy || (checkingId != null && checkingId !== row.id)" :aria-label="'连通检测 ' + row.name" @click="checkResource(row)">检测</el-button>
        <RouterLink v-if="row.type==='swr' && row.scope_type==='platform' && session.global('settings.manage')" :to="{path:'/connections',query:{tab:'registry',edit:row.id}}">维护连接</RouterLink>
        <el-button link :aria-label="'查看引用 ' + row.name" @click="showUsage(row)">引用</el-button>
        <el-dropdown v-if="writable(row)" trigger="click">
          <el-button link :aria-label="'更多 ' + row.name + ' 操作'">更多</el-button>
          <template #dropdown><el-dropdown-menu>
            <el-dropdown-item class="danger-item" @click="remove(row)">删除资源</el-dropdown-item>
          </el-dropdown-menu></template>
        </el-dropdown>
      </template>
    </template>
    <template #row-editor="{ row, draft: rowDraft, busy: rowBusy }">
      <section class="resource-inline" :aria-label="(writable(row) ? '编辑资源 ' : '查看资源 ') + row.name">
        <ResourceEntryFields :model-value="rowDraft" :editing="editing" :environment-id="environmentId" :platform-only="platformOnly"
          :busy="rowBusy" :can-create="canCreate" :platform-registry-draft="false" :types="types" :parents="parents"
          :creation-dependencies="creationDependencies" :attr-fields="attrFields" :writable="writable" @update:model-value="rowEditor.update" />
      </section>
    </template>
  </DataTable>
  <EditorDialog :model-value="visible" title="登记资源" size="large" :busy="busy" :error="error"
    :can-save="canCreate && !platformRegistryDraft" :before-close="allowed" @update:model-value="open => { if (!open) dismissRegistration() }" @save="save">
    <ResourceEntryFields v-model="draft" :slot-registration="slotRegistration" :editing="null" :environment-id="environmentId" :platform-only="platformOnly"
        :busy="busy" :can-create="canCreate" :platform-registry-draft="platformRegistryDraft" :types="types" :parents="parents"
        :creation-dependencies="creationDependencies" :attr-fields="attrFields" :writable="writable" />
  </EditorDialog>
<EnvironmentSlotDialog v-if="environmentId && canEditSlots" v-model="addingSlot" :environment-id="environmentId" :types="types as Record<string, ResourceTypeDefinition>" @added="slotAdded" />
<ResourceDetailDialog v-if="environmentId" v-model="detailOpen" :row="detail" :types="types as Record<string, ResourceTypeDefinition>" :config-keys="configKeys"
  :environment-id="environmentId" :writable="!!detail && writable(detail as LegacyFields)" @edit="row => rowEditor.open(row as LegacyFields)" />
<EditorDialog v-model="usageOpen" title="资源引用与删除影响" :can-save="false"><p v-if="usage">当前有 {{usage.total}} 项引用。</p><el-table :data="usage?.items||[]" empty-text="此资源没有可见引用"><el-table-column prop="kind" label="来源"><template #default="{ row }">{{ usageKindNames[row.kind] || row.kind }}</template></el-table-column><el-table-column prop="name" label="对象名称"/></el-table></EditorDialog>
</div></template>

<style scoped>
.ledger-name { font-weight: 500; }
.ledger-sub { display: block; overflow: hidden; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 18px; text-overflow: ellipsis; }
/* Filters take the first line and the toolbar the second, as on the reference platform's 资源管理. */
.ledger-table :deep(.table-toolbar) { flex-wrap: wrap; align-items: center; }
.ledger-table :deep(.table-toolbar > .table-filters) { flex-basis: 100%; }
.ledger-table :deep(.table-toolbar > .table-actions) { margin-inline-start: 0; justify-content: flex-start; flex-wrap: wrap; }
.ledger-filters { display: flex; flex: 1 1 100%; flex-wrap: wrap; align-items: center; gap: 8px 10px; min-width: 0; }
.ledger-filters > .el-select, .ledger-filters > .el-input { width: 188px; max-width: 100%; }
/* The 操作 icons of the reference platform: a little larger than text links, evenly spaced. */
.ledger-table :deep(.list-cell.is-actions.is-first .el-button) { font-size: 16px; padding: 2px; height: 24px; }
.ledger-linked { display: inline-flex; }
.resource-inline { display: grid; gap: 12px; min-width: 0; }
.resource-inline :deep(.form-section) { background: transparent; box-shadow: none; border: 0; padding: 0; }
.resource-inline :deep(.form-section-heading) { margin-bottom: 8px; }
.resource-inline :deep(.form-grid) { grid-template-columns: repeat(auto-fit, minmax(min(100%, 180px), 1fr)); }
</style>
