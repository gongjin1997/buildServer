<script setup lang="ts">
import type { NamedRecord } from '@/api/models'
import { clone, validateFields, type EntityDraft, type FormValues } from "@/domain/forms";
import { Plus } from "@element-plus/icons-vue";
import PageHeader from "@/components/PageHeader.vue";
import EditorDialog from "@/components/EditorDialog.vue";
import EntityRecordFields from "@/components/EntityRecordFields.vue";
import type { LegacyFields } from "@/api/legacy"
import type { Field } from "@/components/Fields.vue";
import { computed, nextTick, onScopeDispose, ref, shallowRef, watch } from "vue";
import { useRowEditor } from "@/composables/list/useRowEditor";
import { useRoute, useRouter } from "vue-router";
import { ElMessage as message } from "element-plus";
import { api, optionsFor } from "@/api/http";
import { useWorkspaceStore } from "@/stores/workspace";
import { validateRepositoryName } from "@/domain/build";
import { errorMessage } from "@/domain/format";
import { entities } from "@/domain/entities";
import { unitLifecycle } from "@/domain/environment";
import { useSession } from "@/stores/session";
import StatusTag from '@/components/StatusTag.vue';
import ListSearch from "@/components/ListSearch.vue";
import WorkspaceFilters from "@/components/WorkspaceFilters.vue";

import { contextKeys, useContextQuery } from "@/composables/useWorkspace";
import type { TableHandle } from '@/components/dataTable'
import DataTable from "@/components/DataTable.vue";
import { useListLocation } from "@/composables/useListLocation";
import { appEditorFields } from "@/domain/editor";
import { useDraft } from "@/composables/workflow";
import { recycleObject } from "@/composables/useRecycle";
const props = defineProps<{ entity?: string }>();
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  key = computed(() => props.entity || String(route.name)),
  definition = computed(() => entities[key.value]!);
const title = computed(() => props.entity === "presets" ? "环境预置" : String(route.meta.title));
const context=useContextQuery();
const list = useListLocation();
const canEdit = (permission?: string) => !!permission && (['presets', 'projects', 'namespaces'].includes(key.value)
  ? session.global(permission) : session.can(permission))
const contextual=computed(()=>['projects','apps','services','jobs','namespaces'].includes(key.value));
const filterFields=computed(()=>key.value==='projects'?['environment_id']:key.value==='apps'?['project_id','environment_id']:key.value==='jobs'?['project_id','environment_id','app_id']:key.value==='namespaces'?['project_id','environment_id']:['project_id','app_id','service_id','environment_id','namespace_id']);
const columns=computed(()=>key.value==='apps'?[{field:'name',title:'应用名称'},{field:'display_name',title:'中文名称'},{field:'project_name',title:'所属项目'},...(session.platformAdmin ? [{field:'repository',title:'镜像仓库'},{field:'platform',title:'架构'},{field:'default_mode',title:'构建方式'}] : [])]:key.value==='services'?[{field:'project_name',title:'项目',minWidth:112},{field:'app_name',title:'应用',minWidth:132},{field:'name',title:'服务（部署单元）',minWidth:190},{field:'environment_name',title:'环境',minWidth:112},{field:'namespace_name',title:'命名空间',minWidth:132},{field:'lifecycle_mode',title:'生命周期',minWidth:92},{field:'latest_image',title:'最近镜像版本',minWidth:112},{field:'deployment_status',title:'最近发布',minWidth:96}]:key.value==='jobs'?[{field:'id',title:'构建编号'},{field:'app_name',title:'应用'},{field:'project_name',title:'项目'},{field:'new_tag',title:'版本'},{field:'status',title:'状态'},{field:'created_at',title:'创建时间'}]:definition.value.columns);
const registryOptions=ref<NamedRecord[]>([])
const table = ref<TableHandle>(),
  query = ref(String(route.query.q || "")),
  draft = ref<EntityDraft>({}),
  fields = ref<Field[]>([]),
  error = ref(""),
  saving = ref(false);
// A new record is filled in a dialog; an existing one is edited in a form under its row.
const editLoading = ref(false), editorReady = ref(false), createVisible = ref(false);
const rowKey = (row: LegacyFields) => row.id ?? row.code;
let editorRequest: AbortController | undefined;
onScopeDispose(() => editorRequest?.abort());
const filterKeys = [...contextKeys, 'q', 'status', 'scope_type', 'page', 'size', 'tab'];
const { clean, allowed } = useDraft(draft, { canNavigate: () => !saving.value, watchQuery: queryKey => filterKeys.includes(queryKey) });
watch(() => route.query.q, value => { query.value = String(value || "") });
function queryRecords(reset = false) {
  if (reset) query.value = ''
  void list.filter({ q: query.value.trim() || undefined })
}
const editorFields = computed<Field[]>(() => fields.value)
const searchHint=computed(()=>({presets:'预置名称或说明'} as Record<string,string>)[key.value] || '搜索名称或编码')
function canEditRow(row: LegacyFields) {
  if (row.builtin || key.value === 'services') return false;
  if (key.value === 'apps') return session.scoped('project', row.project_id, 'app.manage');
  return canEdit(definition.value.permission);
}
const fieldSources: Record<string, string> = {
  project_id: '/api/projects', cluster_id: '/api/clusters', environment_id: '/api/environments',
  namespace_id: '/api/namespaces', app_id: '/api/apps',
};

function closeCreate() {
  editorRequest?.abort();
  createVisible.value = false;
  editLoading.value = false;
  editorReady.value = false;
  error.value = '';
  draft.value = {};
  clean();
}
watch(() => [key.value, ...filterKeys.map(queryKey => route.query[queryKey])], (current, previous) => {
  if (createVisible.value && current.some((value, i) => value !== previous[i])) closeCreate();
});

/** Loads what the form of a record (or of a new one) needs: the full record, its fields and their options. */
async function loadForm(row: LegacyFields | undefined, signal: AbortSignal) {
  const entity = key.value;
  const { endpoint, fields: entityFields } = definition.value;
  const [record, registryData] = await Promise.all([
    row && ['apps', 'projects', 'presets'].includes(entity) ? api.get<LegacyFields>(`${endpoint}/${row.id}`, {}, signal) : row,
    entity === 'projects' && session.platformAdmin ? api.get<{items: NamedRecord[]}>('/api/projects/registry-options', {}, signal) : undefined,
  ]);
  if (signal.aborted) return undefined;
  if (record && !canEditRow(record)) throw new Error('当前账号没有此记录的编辑权限');
  const editable = entity === 'apps' ? appEditorFields(entityFields, record?.build_profile === 'erp') : entityFields;
  const loadedFields = await Promise.all(editable.map(async f => {
    const field = { ...f };
    const source = fieldSources[f.key];
    if (entity === 'apps' && f.key === 'project_id' && row) {
      field.options = [{label: row.project_name || String(record?.project_id), value: record?.project_id}];
    } else if (source) {
      field.options = await optionsFor(source, signal);
    }
    if (row && ['project_id', 'cluster_id'].includes(f.key)) field.disabled = true;
    return field;
  }));
  if (signal.aborted) return undefined;
  const data: EntityDraft = record ? clone(record) : {
    project_id: Number(route.query.project_id) || undefined,
    enabled: true, tier: 'test', scope_type: 'project', scope_id: 0,
  };
  if (registryData) {
    registryOptions.value = registryData.items;
    data.registry_orgs ??= [];
  }
  fields.value = loadedFields;
  return { record, data };
}
/** The request body of a draft, or what is wrong with it. `record` is the saved record when editing. */
function bodyOf(data: EntityDraft, record?: LegacyFields): { body?: FormValues; problem?: string } {
  const invalid = validateFields(editorFields.value, data) ||
    (key.value === 'apps' ? validateRepositoryName(String(data.repository || '')) : '');
  if (invalid) return { problem: invalid };
  if (record && !canEditRow(record)) return { problem: '当前账号没有此记录的编辑权限' };
  const body: FormValues = {};
  for (const f of editorFields.value)
    if (data[f.key] !== undefined) body[f.key] = data[f.key];
  if (key.value === 'projects' && session.platformAdmin) {
    const grants = data.registry_orgs || [];
    if (grants.some(g => g.registry_id == null || !String(g.namespace || '').trim()))
      return { problem: '请为每条授权选择仓库并填写组织' };
    body.registry_orgs = grants.map(g => ({ registry_id: g.registry_id, namespace: String(g.namespace).trim(), base_prefixes: g.base_prefixes || [] }));
  }
  if (record) {
    if (key.value === 'apps') body.build_config_version = record.build_config_version;
    else {
      body.base_version = record.version;
      body.base_revision = record.current_revision_id;
    }
    if (key.value === 'presets') {
      body.profile_template = record.profile_template;
      body.default_config_sets = record.default_config_sets;
      body.required_resources = record.required_resources;
    }
  }
  return { body };
}
// The list row is a summary; the form edits the full record loaded when the row opens.
const record = shallowRef<LegacyFields>();
const rowEditor = useRowEditor<LegacyFields, EntityDraft>({
  editable: canEditRow,
  draft: row => clone(row),
  guardQuery: queryKey => filterKeys.includes(queryKey),
  prepare: async (row, signal) => {
    const form = await loadForm(row, signal);
    record.value = form?.record;
    return form?.data;
  },
  validate: ({ draft: data }) => bodyOf(data, record.value).problem,
  save: ({ draft: data }) => api.put(`${definition.value.endpoint}/${encodeURIComponent(rowKey(record.value!))}`, bodyOf(data, record.value).body),
  saved: () => {
    useWorkspaceStore().invalidate();
    message.success("已保存");
  },
  closed: () => { record.value = undefined },
});
async function openCreate() {
  if (saving.value || createVisible.value || !canEdit(definition.value.permission)) return;
  if (['services', 'apps'].includes(key.value)) {
    await router.push({path: '/' + key.value + '/new', query: context.value});
    return;
  }
  if (!await rowEditor.leave()) return;
  createVisible.value = true;
  await loadCreateForm();
}
async function loadCreateForm() {
  editorRequest?.abort();
  const request = new AbortController();
  editorRequest = request;
  editLoading.value = true;
  editorReady.value = false;
  error.value = "";
  try {
    const form = await loadForm(undefined, request.signal);
    if (!form) return;
    draft.value = form.data;
    clean();
    editorReady.value = true;
  } catch (e) {
    if (!request.signal.aborted) error.value = e instanceof Error ? e.message : '加载失败';
  } finally {
    if (!request.signal.aborted) editLoading.value = false;
  }
}
async function saveNew() {
  if (saving.value || !editorReady.value) return;
  const { body, problem } = bodyOf(draft.value);
  error.value = problem || "";
  if (!body) return;
  saving.value = true;
  try {
    await api.post(definition.value.endpoint, body);
  } catch (e) {
    error.value = e instanceof Error ? e.message : "保存失败";
    return;
  } finally {
    saving.value = false;
  }
  closeCreate();
  useWorkspaceStore().invalidate();
  await table.value?.reload();
  message.success("已保存");
}
function detailLink(row: LegacyFields) {
  return {path:'/' + key.value + '/' + row.id, state:key.value === 'services' ? {serviceList:route.fullPath} : {}}
}
function imageVersion(image?: string) {
  if (!image) return '—'
  const [reference, digest] = image.split('@')
  const last = reference?.split('/').pop() || ''
  const tag = last.includes(':') ? last.substring(last.indexOf(':') + 1) : ''
  return tag || (digest ? digest.slice(0, 19) : last)
}
const recyclableTypes: Record<string, string> = { projects: 'project', apps: 'app', namespaces: 'namespace', services: 'service',
  presets: 'preset' };
function canRecycle(row: LegacyFields) {
  if (!recyclableTypes[key.value] || row.builtin) return false;
  if (key.value === 'services') return !!row.permissions?.['service.delete'];
  if (key.value === 'apps') return session.scoped('project', row.project_id, 'app.manage');
  return canEdit(definition.value.permission);
}
async function remove(row: LegacyFields) {
  const kind = recyclableTypes[key.value];
  if (kind && await recycleObject(kind, row.id)) {
    useWorkspaceStore().invalidate();
    await table.value?.reload();
  }
}
watch([key, () => route.query.create, () => route.query.edit], async ([entity, create, id], _previous, onCleanup) => {
  if (key.value === 'services' && route.query.create) {
    const { create: _create, edit: _edit, ...query } = route.query
    await router.replace({ path: '/services/new', query })
    return
  }
  
  const validId = typeof id === 'string' && /^[1-9]\d*$/.test(id);
  if ((!create && !validId) || !canEdit(definition.value.permission)) return;
  const request = new AbortController();
  onCleanup(() => request.abort());
  const { signal } = request;
  try {
    if (!validId || entity === 'services') {
      await openCreate();
      return;
    }
    const endpoint = definition.value.endpoint;
    const row: LegacyFields | undefined = await api.get<LegacyFields>(endpoint + '/' + encodeURIComponent(id), {}, signal);
    if (signal.aborted) return;
    if (!row || !canEditRow(row)) throw new Error('当前账号没有此记录的编辑权限');
    await nextTick();
    const page = await table.value?.findRowPage(rowKey(row), signal);
    if (signal.aborted) return;
    if (!page) throw new Error('当前筛选条件下找不到要编辑的记录');
    if (page !== list.page.value) await list.paginate(page, list.size.value);
    if (!signal.aborted) await rowEditor.open(row);
  } catch (e) {
    if (!signal.aborted) message.error(e instanceof Error ? e.message : '加载失败');
  } finally {
    if (!signal.aborted) void router.replace({ query: { ...route.query, create: undefined, edit: undefined } });
  }
}, { immediate: true, flush: 'post' });
defineExpose({ reload: () => table.value?.reload() });
</script>
<template>
  <div class="stack" :class="{ 'collection-page': !entity }"><PageHeader v-if="!entity" :title="title" :refresh="()=>table?.reload()"/> 
    <!-- @vue-generic {LegacyFields, EntityDraft} -->
    <DataTable :key="key" ref="table" :current-page="list.page.value" :page-size="list.size.value" :editor="rowEditor" @paginate="list.paginate"
      :action-width="key === 'services' ? 132 : undefined"
      :mobile-fields="key === 'services' ? ['project_name', 'app_name', 'name', 'environment_name', 'latest_image', 'deployment_status'] : undefined" :empty-title="key === 'jobs' ? '暂无构建记录' : key === 'services' ? '暂无部署单元' : '暂无'+title+'记录'" :actions="!!definition.detail || canEdit(definition.permission)" :endpoint="definition.endpoint" :columns="columns" :params="{...context,order: key === 'services' ? 'hierarchy' : undefined,q: route.query.q,status: route.query.status}">
      
      <template #operations>
        <el-button v-if="key==='services'&&session.can('service.create')" @click="router.push({path:'/services/import',query:context})">纳管已有工作负载</el-button>
        <el-button v-if="canEdit(definition.permission)" :icon="Plus" type="primary" :disabled="saving || rowEditor.busy.value" @click="openCreate()">{{key==='services'?'新增部署单元':'新增'+title}}</el-button>
        <el-button v-if="key==='jobs'&&session.can('build.run')" type="primary" @click="router.push({ path: '/build', query: context })">构建镜像</el-button>
      </template>
      <template #toolbar><WorkspaceFilters v-if="contextual" :fields="filterFields" :pinned-fields="key === 'services' ? ['project_id','app_id','service_id'] : []" :statuses="key==='jobs'?['active','queued','running','success','failed','unknown','cancelled']:[]" :placeholder="key==='jobs'?'应用、版本、镜像或操作人':'名称或编码'"/><ListSearch v-else v-model="query" label="搜索记录" :placeholder="searchHint" @submit="queryRecords()" @reset="queryRecords(true)" />
      </template>
      <template #cell-id="{row}"><RouterLink v-if="definition.detail" :to="'/'+key+'/'+row.id">#{{row.id}}</RouterLink><span v-else>#{{row.id}}</span></template>
      <template #cell-name="{row}">
        <RouterLink class="record-name" v-if="definition.detail" :to="detailLink(row)">{{row.name}}</RouterLink>
        <span v-else>{{row.name}}</span>
      </template>
      <template #cell-app_name="{row}"><RouterLink v-if="session.scoped('project',row.project_id,'app.view')" :to="`/apps/${row.app_id}`">{{row.app_name}}</RouterLink><span v-else>{{row.app_name}}</span><small v-if="row.app_display_name" class="app-cn" :title="row.app_display_name">{{row.app_display_name}}</small></template>
      <template #cell-project_name="{row}"><RouterLink v-if="session.scoped('project',row.project_id,'project.view')" :to="`/projects/${row.project_id}`">{{row.project_name}}</RouterLink><span v-else>{{row.project_name}}</span></template>
      <template #cell-lifecycle_mode="{row}"><el-tag size="small" effect="light" :type="unitLifecycle(row.lifecycle_mode).type">{{ unitLifecycle(row.lifecycle_mode).label }}</el-tag></template>
      <template #cell-latest_image="{row}"><span :title="row.latest_image || ''">{{ imageVersion(row.latest_image) }}</span></template>
      <template #cell-deployment_status="{row}"><StatusTag v-if="row.deployment_status" :status="row.deployment_status"/><span v-else>尚未发布</span><div v-if="row.config_pending" class="muted">配置待发布</div></template>
      <template #actions="{row}"><el-button v-if="definition.detail" link type="primary" @click="router.push(detailLink(row))">详情</el-button><RouterLink v-if="session.platformAdmin && key==='services' && row.mode !== 'image_only' && row.environment_id && row.permissions?.['service.config']"
        :to="{ path: '/services/' + row.id, query: { tab: 'config' } }">配置</RouterLink><el-button v-if="canEditRow(row)" link type="primary" :loading="rowEditor.isOpening(row)" :disabled="saving || rowEditor.busy.value" @click="rowEditor.open(row)">编辑</el-button><el-dropdown v-if="canRecycle(row)" trigger="click" :disabled="rowEditor.busy.value">
        <el-button link :aria-label="'更多 ' + (row.name || row.username || row.code) + ' 操作'">更多</el-button>
        <template #dropdown><el-dropdown-menu><el-dropdown-item class="danger-item" @click="remove(row)">删除</el-dropdown-item></el-dropdown-menu></template>
      </el-dropdown></template>
      <template #row-editor="{ row, draft: rowDraft, busy }">
        <section class="entity-row-editor" aria-label="编辑记录" :aria-busy="busy">
          <h3 class="section-title">编辑{{ title }} · {{ row.name || row.username || row.code }}</h3>
          <EntityRecordFields :model-value="rowDraft" :entity="key" :fields="editorFields" :registry-options="registryOptions" :disabled="busy"
            @update:model-value="rowEditor.update" />
        </section>
      </template>
    </DataTable>
    <EditorDialog :model-value="createVisible" :title="'新增' + title" :size="key === 'projects' ? 'large' : 'medium'"
      :busy="saving" :error="error" :before-close="allowed" :confirm-disabled="!editorReady" @update:model-value="closeCreate" @save="saveNew">
      <p v-if="editLoading" class="muted" role="status">正在加载表单</p>
      <el-button v-else-if="error && !editorReady" link type="primary" @click="loadCreateForm()">重试</el-button>
      <EntityRecordFields v-if="editorReady" v-model="draft" :entity="key" :fields="editorFields" :registry-options="registryOptions" :disabled="saving" />
    </EditorDialog>
  </div>
</template>
<style scoped>
.record-name{font-weight:500}
.entity-row-editor { display: grid; gap: 12px; }
.entity-row-editor > :is(h3, p) { margin: 0; }
.entity-row-editor :deep(.form-section) { border: 0; border-radius: 0; box-shadow: none; background: transparent; padding: 0; }
.app-cn { display: block; color: var(--hi-text-3); font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
