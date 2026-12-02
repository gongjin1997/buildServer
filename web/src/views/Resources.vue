<script setup lang="ts">
import { Search } from '@element-plus/icons-vue'
import SearchForm from '@/components/SearchForm.vue'
import { clone, validateFields } from "@/domain/forms";
import { errorMessage } from "@/domain/format";
import { useWorkspaceStore } from "@/stores/workspace";
import PageHeader from "@/components/PageHeader.vue";
import EditorDialog from "@/components/EditorDialog.vue";
import ResourceEntryFields from "@/components/ResourceEntryFields.vue";
import ResourceConfigKeys from "@/components/ResourceConfigKeys.vue";
import EnvironmentSlotDialog from "@/components/EnvironmentSlotDialog.vue";
import { slotState, type InfrastructureKey, type LedgerRow, type ResourceTypeDefinition, type SlotState } from "@/domain/environmentInfrastructure";
import type { LegacyFields } from "@/api/legacy"
import type { Field } from "@/components/Fields.vue";
import { computed, onMounted, onScopeDispose, ref, watch } from "vue";
import { ElMessage as message } from "element-plus";
import { api } from "@/api/http";
import { useSession } from "@/stores/session";
import { useDraft } from "@/composables/workflow";
import { recycleObject } from "@/composables/useRecycle"
import type { TableHandle } from '@/components/dataTable'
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
  ...(props.environmentId ? { service_id: context.value.service_id, app_id: location.value('ledger_app'), project_id: location.value('ledger_project'), include_requirements: '1' } : context.value), ...fixedScope.value, q:route.query.q, type:route.query.type,
}));
const columns = computed(() => props.environmentId ? [
  { field: 'type', title: '资源项', minWidth: 160 }, { field: 'name', title: '实例名称', minWidth: 180 },
  { field: 'scope_name', title: '所属范围', minWidth: 104 }, { field: 'bound_services', title: '绑定项目 / 应用', minWidth: 160 },
  { field: 'link_status', title: '状态', minWidth: 92 }, { field: 'version', title: '版本', minWidth: 60 }, { field: 'updated_at', title: '最近更新', minWidth: 140 },
] : [
  { field: 'name', title: '资源名称' }, { field: 'type', title: '资源类型' }, { field: 'scope_type', title: '作用域' },
  { field: 'scope_name', title: '范围对象' }, { field: 'bound_services', title: '已绑定服务', minWidth: 240 }, { field: 'version', title: '版本' },
]);
const search = ref(String(route.query.q || ''));
watch(() => route.query.q, value => { search.value = String(value || '') });
const typeFilter = ref(location.value('type'));
const serviceFilter = ref<number | undefined>();
watch(() => [route.query.type, context.value.service_id], () => {
  typeFilter.value = location.value('type');
  serviceFilter.value = Number(context.value.service_id) || undefined;
}, { immediate: true });
const ledgerProject = ref<number>(), ledgerApp = ref<number>()
watch(() => [route.query.ledger_project,route.query.ledger_app], () => {
  ledgerProject.value = Number(route.query.ledger_project) || undefined
  ledgerApp.value = Number(route.query.ledger_app) || undefined
}, {immediate:true})
const ledgerApps = computed(() => workspace.data.value.apps.filter(app => !ledgerProject.value || app.project_id === ledgerProject.value))
function applyQuery(reset = false) {
  if (reset) { search.value = ''; typeFilter.value = ''; serviceFilter.value = undefined; ledgerProject.value=undefined; ledgerApp.value=undefined }
  void location.filter({ q: search.value.trim() || undefined, type: typeFilter.value || undefined,
    service_id: props.environmentId ? undefined : serviceFilter.value?.toString(), ledger_project: ledgerProject.value?.toString(), ledger_app: ledgerApp.value?.toString() })
}
const session = useSession(),
  table = ref<TableHandle>(),
  types = ref<Record<string, LegacyFields>>({}),
  configKeys = ref<Record<string, InfrastructureKey[]>>({}),
  draft = ref<LegacyFields>({ attributes: {} }),
  editing = ref<LegacyFields | null>(null),
  error = ref(""),
  dependencyCandidates=ref<LegacyFields[]>([]),
  parents = computed(() => dependencyCandidates.value
    .filter(r => r.type === types.value[draft.value.type]?.parent && withinDraftScope(r))
    .map(r => ({label: r.name, value: r.id}))),
  busy = ref(false),
  checkingId = ref<number>();
const keyType=ref(''), keysOpen=ref(false)
function showKeys(type: string) { keyType.value=type; keysOpen.value=true }
// Ledger rows are either a registered instance or a resource item that has no instance yet.
const canEditSlots = computed(() => !!props.environmentId && session.environment(props.environmentId, 'environment.config'))
const addingSlot = ref(false)
function itemLabel(row: LedgerRow) {
  const type = row.type || ''
  return row.slot_key ? row.readiness?.label || row.type_label || type : types.value[type]?.label || row.type_label || type
}
function instanceName(row: LedgerRow) {
  const r = row.readiness
  if (!row.slot_key || !r) return row.name
  if (r.namespace_count || r.prepared_namespace_count !== undefined) return r.reason
  return r.target || ''
}
function ledgerState(row: LedgerRow): SlotState {
  if (row.slot_key && row.readiness) return slotState({ type: row.type || '', selected_id: row.selected_id, readiness: row.readiness })
  if (row.check_status === 'failed') return { label: '检测失败', tone: 'danger' }
  if (row.check_status === 'success') return { label: '检测通过', tone: 'success' }
  return row.requirement_keys?.length ? { label: '已关联', tone: 'primary' } : { label: '已登记', tone: 'info' }
}
function slotLink(key: string) {
  return { path: '/environments/' + props.environmentId, query: { ...route.query, tab: 'infra', panel: 'resources', mode: undefined, slot: key } }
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
    const result = await api.post<LegacyFields>(`/api/resources/${row.id}/check`);
    if (result?.status === 'failed' || result?.ok === false) message.error(result.message || '资源连通检测失败');
    else message.success(result?.message || '资源连通检测正常');
  } catch (e) {
    message.error(errorMessage(e, '资源连通检测失败'));
  } finally {
    if (checkingId.value === row.id) checkingId.value = undefined;
  }
}
function withinDraftScope(resource: LegacyFields) {
  if (resource.scope_type === "platform" ||
    (resource.scope_type === draft.value.scope_type && resource.scope_id === draft.value.scope_id)) {
    return true;
  }
  if (draft.value.scope_type === "namespace" && resource.scope_type === "environment" && draft.value.scope_id) {
    const ns = workspace.data.value.namespaces.find(n => n.id === Number(draft.value.scope_id));
    return !!ns && ns.environment_id === resource.scope_id;
  }
  return false;
}
const creationDependencies = computed(() => dependencyCandidates.value.filter(r =>
  types.value[draft.value.type]?.dependencies?.includes(r.type) && withinDraftScope(r)
))
const writable = (row: LegacyFields) => {
  if (props.environmentId && !environmentOwnsScope(workspace.data.value, props.environmentId, row)) return false;
  if(row.type==='swr' && row.scope_type==='platform')return false
  if (row.scope_type === 'namespace') return session.scoped('namespace', Number(row.scope_id), 'resource.manage')
  return session.environment(row.scope_type === 'environment' ? Number(row.scope_id) : undefined, 'resource.manage')
};
const platformRegistryDraft=computed(()=>draft.value.scope_type==='platform' && draft.value.type==='swr' && !editing.value)
const canCreate = computed(() => session.environment(props.environmentId, 'resource.manage') || (!platformOnly.value && workspace.data.value.namespaces.some(n =>
  (!props.environmentId || n.environment_id === props.environmentId) && session.scoped('namespace', n.id, 'resource.manage'))));
const { clean, allowed } = useDraft(draft, {
  canNavigate: () => !busy.value,
  watchQuery: key => ['q','type','service_id','project_id','app_id','environment_id','scope_type','page','size','tab','panel'].includes(key),
});
const opening = ref(false)
let editorRequest: AbortController | undefined
onScopeDispose(() => editorRequest?.abort())
function dismissRegistration() {
  closeEditor()
  if (slotRegistration.value && props.environmentId) {
    void router.replace({ path: '/environments/' + props.environmentId, query: { tab: 'infra', panel: 'resources', project_id: route.query.project_id, app_id: route.query.app_id } })
  }
}
function closeEditor() {
  editorRequest?.abort()
  visible.value = false
  editing.value = null
  draft.value = { attributes: {} }
  clean()
}
function inlineKey(event: KeyboardEvent, row: LedgerRow) {
  if (busy.value || event.isComposing) return
  if (event.key === 'Escape') {
    event.preventDefault()
    void cancelEditor()
  } else if (event.key === 'Enter' && (event.ctrlKey || event.metaKey) && writable(row)) {
    event.preventDefault()
    void save()
  }
}
async function cancelEditor() {
  if (busy.value) return
  if (await allowed()) closeEditor()
}
watch(() => [JSON.stringify(listParams.value), location.page.value, location.size.value], () => {
  if (opening.value || visible.value) closeEditor()
})
const visible = ref(false);
const attrFields = computed<Field[]>(() =>
  Object.entries(types.value[draft.value.type]?.attributes || {}).map(([key, v]) => {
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
    if (!editing.value && nextType) {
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
  if (slot && can) void edit(undefined, slot.name)
}, { immediate: true, flush: 'post' })
async function edit(row?: LegacyFields, name = '') {
  if (busy.value || opening.value) return
  opening.value = true
  const request = new AbortController()
  try {
    if (visible.value && !await allowed()) return
    closeEditor()
    editorRequest = request
    if (!Object.keys(types.value).length) types.value = (await api.get<LegacyFields>('/api/resource-types', {}, request.signal)).types
    const detail = row ? await api.get<LegacyFields>('/api/resources/' + row.id, {}, request.signal) : undefined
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
        const page = await api.get<LegacyFields>('/api/resources', { ...fixedScope.value, offset: candidates.length, limit: 100 }, request.signal)
        candidates.push(...page.items)
        total = page.total
        if (!page.items.length) break
      } while (candidates.length < total)
    }
    if (request.signal.aborted) return
    dependencyCandidates.value = candidates
    editing.value = row || null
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
  busy.value = true;
  error.value = "";
  try {
    if (!String(draft.value.name || '').trim()) throw new Error('请填写资源名称');
    if(draft.value.scope_type!=='platform'&&!draft.value.scope_id)throw new Error('请选择资源所属范围对象');
    if (!writable(draft.value)) throw new Error('请选择当前范围内可维护的资源对象');
    const attrDefs = types.value[draft.value.type]?.attributes || {};
    const requiredFields = attrFields.value.filter(f => f.required && !(editing.value && (attrDefs[f.key] as LegacyFields)?.secret));
    const missing = validateFields(requiredFields, draft.value.attributes || {});
    if (missing) throw new Error(missing);
    for (const [k, def] of Object.entries(attrDefs)) {
      const val = draft.value.attributes?.[k];
      if ((def as LegacyFields).type === 'map' && typeof val === 'string' && val.trim()) {
        try {
          const parsed = JSON.parse(val);
          if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('invalid');
        } catch {
          throw new Error(`${(def as LegacyFields).label || k} 需填写合法的 JSON 对象`);
        }
      }
    }
    const d = draft.value,
      body = {
        name: String(d.name).trim(),
        type: d.type,
        scope_type: d.scope_type,
        scope_id: Number(d.scope_id),
        parent_id: d.parent_id,
        description: d.description || "",
        attributes: d.attributes,
        dependency_ids: d.dependency_ids,
        base_version: editing.value?.version || 0,
      };
    const slot = !editing.value && slotRegistration.value
    let created: { id: number } | undefined
    if (editing.value) await api.put(`/api/resources/${editing.value.id}`, body);
    else created = await api.post<{ id: number }>("/api/resources", body);
    closeEditor();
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
  <!-- @vue-generic {LegacyFields} -->
  <DataTable ref="table" :current-page="location.page.value" :page-size="location.size.value" @paginate="location.paginate"
    :aria-label="environmentId ? '资源台账' : '资源管理'" :action-width="environmentId ? 150 : 210"
    :endpoint="environmentId ? '/api/environments/' + environmentId + '/resources' : '/api/resources'" :params="listParams"
    :editing-row-key="visible ? editing?.id : undefined" :columns="columns" :mobile-fields="environmentId ? ['type','name','scope_name','bound_services','link_status','version'] : undefined">
    <template #toolbar>
      <SearchForm v-if="environmentId" label="资源查询条件" :values="[search.trim(), typeFilter, ledgerProject, ledgerApp]"
        :active="[search.trim(), typeFilter, ledgerProject, ledgerApp].filter(Boolean).length" @submit="applyQuery()" @reset="applyQuery(true)">
          <div class="search-keyword"><label for="ledger-name">关键词</label><el-input id="ledger-name" v-model="search" :prefix-icon="Search" clearable placeholder="搜索实例名称或资源项" /></div>
        <div><label for="ledger-type">资源类型</label><el-select id="ledger-type" v-model="typeFilter" placeholder="全部类型" clearable filterable>
          <el-option v-for="(item,key) in types" :key="key" :label="item.label" :value="key" />
          <el-option v-for="(label,key) in {cluster:'目标集群',namespace:'命名空间',image_secret:'镜像拉取 Secret'}" :key="key" :label="label" :value="key" />
        </el-select></div>
        
        <div><label for="ledger-project">绑定项目</label><el-select id="ledger-project" v-model="ledgerProject" clearable filterable placeholder="全部项目" @change="ledgerApp=undefined">
          <el-option v-for="project in workspace.data.value.projects" :key="project.id" :value="project.id" :label="project.name" />
        </el-select></div>
        <div><label for="ledger-app">绑定应用</label><el-select id="ledger-app" v-model="ledgerApp" clearable filterable placeholder="全部应用">
          <el-option v-for="app in ledgerApps" :key="app.id" :value="app.id" :label="app.name" />
        </el-select></div>
        </SearchForm>
      <template v-else>
        <WorkspaceFilters v-if="!platformOnly" :extra-filters="[{key:'type', title:'资源类型', options: Object.entries(types).map(([value, item]) => ({value, label:item.label}))}]" />
        <ListSearch v-else v-model="search" label="搜索资源名称" placeholder="搜索资源名称"
          @submit="applyQuery()" @reset="applyQuery(true)">
          <label><span>资源类型</span><el-select v-model="typeFilter" placeholder="全部资源类型" aria-label="筛选资源类型" clearable>
            <el-option v-for="(item,key) in types" :key="key" :label="item.label" :value="key" />
          </el-select></label>
        </ListSearch>
      </template>
    </template>
    <template #cell-bound_services="{row}"><div class="binding-links">
      <RouterLink v-for="app in row.bound_apps || []" :key="'app-' + app.app_id" :to="{path:'/environments/' + environmentId,query:{tab:'units',panel:'units',project_id:app.project_id,app_id:app.app_id}}">{{ app.project_name }} / {{ app.app_name }}</RouterLink>
      <RouterLink v-for="svc in row.bound_services || []" :key="svc.id" :to="environmentId ? { path: '/environments/' + environmentId, query: { tab: 'units', panel: 'units', project_id: svc.project_id, app_id: svc.app_id, unit_id: svc.id } } : { path: '/services/' + svc.id, query: { tab: 'bindings' } }">{{ environmentId ? svc.project_name + ' / ' + svc.app_name : svc.name + ' · ' + (svc.environment_name || svc.namespace_name) }}</RouterLink>
      <span v-if="!row.bound_services?.length && !row.bound_apps?.length" class="muted">{{ environmentId ? '—' : '当前范围内无服务绑定' }}</span>
    </div></template>
    <template #operations>
      <el-button v-if="canCreate" type="primary" :disabled="opening || busy" @click="edit()">登记资源</el-button>
      <EnvironmentConfigTransfer v-if="environmentId" :environment-id="environmentId" view="resources" target="资源台账" compact
        :query="location.value('q')" :resource-type="location.value('type')" :service-id="context.service_id" :project-id="Number(location.value('ledger_project')) || undefined" :app-id="Number(location.value('ledger_app')) || undefined"
        :writable="canCreate" @applied="table?.reload()">
        <template #menu>
          <el-dropdown-item v-if="canEditSlots" divided @click="addingSlot = true">添加资源项</el-dropdown-item>
          <el-dropdown-item v-if="session.global('platform.admin')" @click="router.push({ path: '/environments/' + environmentId, query: { tab: 'tools', panel: 'cce-baseline' } })">导入集群快照</el-dropdown-item>
        </template>
      </EnvironmentConfigTransfer>
    </template>
    <template v-if="!environmentId" #empty><el-button v-if="canCreate && !route.query.q && !route.query.type" link type="primary" @click="edit()">登记首个资源</el-button></template>
    <template v-if="environmentId" #cell-name="{row}">
      <span v-if="instanceName(row)">{{ instanceName(row) }}</span><span v-else class="empty-dash">—</span>
    </template>
    <template #cell-type="{row,value}">
      <template v-if="environmentId">
        <span class="ledger-item">{{ itemLabel(row) }}</span>
        <small v-if="row.requirement_keys?.length" class="ledger-key">{{ row.requirement_keys.join('、') }}</small>
      </template>
      <template v-else>{{ types[String(value)]?.label || row.type_label || value }}</template>
    </template>
    <template v-if="environmentId" #cell-version="{row}">{{ row.version ?? '—' }}</template>
    <template v-if="environmentId" #cell-link_status="{row}"><el-tag size="small" effect="light" :type="ledgerState(row).tone" disable-transitions>{{ ledgerState(row).label }}</el-tag></template>
    <template #actions="{row}">
      <RouterLink v-if="row.slot_key" :to="slotLink(row.slot_key)">{{ row.readiness?.status === 'configured' ? '查看' : row.type === 'image_secret' ? '准备' : '关联' }}</RouterLink>
      <template v-else-if="visible && editing?.id === row.id">
        <el-button v-if="writable(draft)" link type="primary" :loading="busy" @click="save">保存</el-button>
        <el-button link :disabled="busy" @click="cancelEditor">{{ writable(draft) ? '取消' : '关闭' }}</el-button>
      </template>
      <template v-else>
        <el-button link type="primary" :disabled="opening || busy" :aria-label="(writable(row) ? '编辑资源 ' : '查看资源 ') + row.name" @click="edit(row)">{{ writable(row) ? '编辑' : '查看' }}</el-button>
        <el-button link type="primary" :loading="checkingId === row.id" :disabled="opening || busy || (checkingId != null && checkingId !== row.id)" :aria-label="'连通检测 ' + row.name" @click="checkResource(row)">检测</el-button>
        <RouterLink v-if="!environmentId && row.type==='swr' && row.scope_type==='platform' && session.global('settings.manage')" :to="{path:'/connections',query:{tab:'registry',edit:row.id}}">维护连接</RouterLink>
        <el-button v-if="!environmentId" link :aria-label="'查看引用 ' + row.name" @click="showUsage(row)">引用</el-button>
        <el-dropdown v-if="environmentId || writable(row)" trigger="click">
          <el-button link :aria-label="'更多 ' + row.name + ' 操作'">更多</el-button>
          <template #dropdown><el-dropdown-menu>
            <template v-if="environmentId">
              <el-dropdown-item v-for="key in row.requirement_keys || []" :key="key" @click="router.push(slotLink(key))">更换关联{{ row.requirement_keys.length > 1 ? ' · ' + key : '' }}</el-dropdown-item>
              <el-dropdown-item v-if="types[row.type] || configKeys[row.type]?.length" @click="showKeys(row.type)">查看配置键</el-dropdown-item>
              <el-dropdown-item v-if="row.scope_type !== 'platform'" @click="showUsage(row)">查看引用</el-dropdown-item>
              <el-dropdown-item v-if="row.type==='swr' && row.scope_type==='platform' && session.global('settings.manage')"
                @click="router.push({path:'/connections',query:{tab:'registry',edit:row.id,return_environment:environmentId,return_panel:'catalog',project_id:route.query.project_id,app_id:route.query.app_id}})">维护连接</el-dropdown-item>
            </template>
            <el-dropdown-item v-if="writable(row)" :divided="!!environmentId" class="danger-item" @click="remove(row)">删除资源</el-dropdown-item>
          </el-dropdown-menu></template>
        </el-dropdown>
      </template>
    </template>
    <template #row-editor="{ row }">
      <section class="resource-inline" :aria-label="(writable(row) ? '编辑资源 ' : '查看资源 ') + row.name" @keydown="inlineKey($event, row)">
        <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
        <ResourceEntryFields v-model="draft" :editing="editing" :environment-id="environmentId" :platform-only="platformOnly"
        :busy="busy" :can-create="canCreate" :platform-registry-draft="platformRegistryDraft" :types="types" :parents="parents"
        :creation-dependencies="creationDependencies" :attr-fields="attrFields" :writable="writable" />
        <!-- The form can be taller than the screen; its actions follow the last field as well as the row. -->
        <footer class="resource-inline-actions">
          <el-button v-if="writable(row)" type="primary" :loading="busy" @click="save">保存</el-button>
          <el-button :disabled="busy" @click="cancelEditor">{{ writable(row) ? '取消' : '关闭' }}</el-button>
          <span v-if="writable(row)" class="muted">Ctrl + 回车保存，Esc 取消</span>
        </footer>
      </section>
    </template>
  </DataTable>
  <EditorDialog :model-value="visible && !editing" title="登记资源" size="large" :busy="busy" :error="error"
    :can-save="canCreate && !platformRegistryDraft" :before-close="allowed" @update:model-value="open => { if (!open) dismissRegistration() }" @save="save">
    <ResourceEntryFields v-model="draft" :slot-registration="slotRegistration" :editing="editing" :environment-id="environmentId" :platform-only="platformOnly"
        :busy="busy" :can-create="canCreate" :platform-registry-draft="platformRegistryDraft" :types="types" :parents="parents"
        :creation-dependencies="creationDependencies" :attr-fields="attrFields" :writable="writable" />
  </EditorDialog>
<EnvironmentSlotDialog v-if="environmentId && canEditSlots" v-model="addingSlot" :environment-id="environmentId" :types="types as Record<string, ResourceTypeDefinition>" @added="slotAdded" />
<el-dialog v-model="keysOpen" :title="(types[keyType]?.label || keyType) + ' · 配置键'" width="min(560px, 94vw)" append-to-body>
    <ResourceConfigKeys expanded :items="configKeys[keyType] || []" :definition="types[keyType] as ResourceTypeDefinition" />
  </el-dialog>
<EditorDialog v-model="usageOpen" title="资源引用与删除影响" :can-save="false"><p v-if="usage">当前有 {{usage.total}} 项引用。</p><el-table :data="usage?.items||[]" empty-text="此资源没有可见引用"><el-table-column prop="kind" label="来源"><template #default="{ row }">{{ usageKindNames[row.kind] || row.kind }}</template></el-table-column><el-table-column prop="name" label="对象名称"/></el-table></EditorDialog>
</div></template>

<style scoped>
.resource-inline-actions { display: flex; align-items: center; gap: 8px; margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--hi-border-light); }
.resource-inline-actions .el-button + .el-button { margin-left: 0; }
.resource-inline-actions .muted { margin-left: 4px; font-size: var(--hi-type-caption); }
.ledger-item { font-weight: 500; }
.ledger-key { display: block; overflow-wrap: anywhere; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 18px; }
.resource-inline { display: grid; gap: 12px; min-width: 0; }
.resource-inline :deep(.form-section) { background: transparent; box-shadow: none; border: 0; padding: 0; }
.resource-inline :deep(.form-section-heading) { margin-bottom: 8px; }
.resource-inline :deep(.form-grid) { grid-template-columns: repeat(auto-fit, minmax(min(100%, 180px), 1fr)); }
</style>
