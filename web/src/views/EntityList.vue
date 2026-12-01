<script setup lang="ts">
import type { NamedRecord } from '@/api/models'
import { clone, validateFields } from "@/domain/forms";
import { Plus } from "@element-plus/icons-vue";
import PageHeader from "@/components/PageHeader.vue";
import EditorDialog from "@/components/EditorDialog.vue";
import EditorActions from "@/components/EditorActions.vue";
import EntityRecordFields from "@/components/EntityRecordFields.vue";
import type { LegacyFields } from "@/api/legacy"
import type { Field } from "@/components/Fields.vue";
import { computed, nextTick, onScopeDispose, ref, shallowRef, watch } from "vue";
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
import ReleaseTargetPicker from '@/components/ReleaseTargetPicker.vue';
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
const columns=computed(()=>key.value==='apps'?[{field:'name',title:'应用名称'},{field:'display_name',title:'中文名称'},{field:'project_name',title:'所属项目'},{field:'repository',title:'镜像仓库'},{field:'platform',title:'架构'},{field:'default_mode',title:'构建方式'}]:key.value==='services'?[{field:'project_name',title:'项目',minWidth:130},{field:'app_name',title:'应用',minWidth:145},{field:'name',title:'服务（部署单元）',minWidth:165},{field:'environment_name',title:'环境'},{field:'namespace_name',title:'命名空间',minWidth:140},{field:'lifecycle_mode',title:'生命周期'},{field:'latest_image',title:'最近镜像版本'},{field:'deployment_status',title:'最近发布'}]:key.value==='jobs'?[{field:'id',title:'构建编号'},{field:'app_name',title:'应用'},{field:'project_name',title:'项目'},{field:'new_tag',title:'版本'},{field:'status',title:'状态'},{field:'created_at',title:'创建时间'}]:definition.value.columns);
const registryOptions=ref<NamedRecord[]>([])
const table = ref<TableHandle>(),
  query = ref(String(route.query.q || "")),
  draft = ref<LegacyFields>({}),
  fields = ref<Field[]>([]),
  editing = shallowRef<LegacyFields>(),
  error = ref(""),
  saving = ref(false);
const editLoading = ref(false), editorReady = ref(false), createVisible = ref(false);
const rowEditorHeading = ref<HTMLHeadingElement>();
const rowEditorError = ref<HTMLElement>();
watch(rowEditorHeading, heading => heading?.focus(), { flush: 'post' });
watch(rowEditorError, alert => alert?.scrollIntoView({ block: 'nearest' }), { flush: 'post' });
const rowKey = (row: LegacyFields) => row.id ?? row.code;
const editingRowKey = computed(() => editing.value && rowKey(editing.value));
let editorRequest: AbortController | undefined;
let editTrigger: HTMLElement | undefined;
onScopeDispose(() => editorRequest?.abort());
const filterKeys = [...contextKeys, 'q', 'status', 'scope_type', 'page', 'size', 'tab'];
const { clean, allowed } = useDraft(draft, {
  canNavigate: () => !saving.value,
  watchQuery: queryKey => filterKeys.includes(queryKey),
});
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

function closeEditor() {
  editorRequest?.abort();
  editing.value = undefined;
  createVisible.value = false;
  editLoading.value = false;
  editorReady.value = false;
  error.value = '';
  draft.value = {};
  clean();
  const trigger = editTrigger;
  editTrigger = undefined;
  void nextTick(() => { if (trigger?.isConnected) trigger.focus({ preventScroll: true }); });
}
watch(() => [key.value, ...filterKeys.map(queryKey => route.query[queryKey])], (current, previous) => {
  if ((editing.value || createVisible.value) && current.some((value, i) => value !== previous[i])) closeEditor();
});

async function edit(row?: LegacyFields, event?: Event) {
  if (saving.value || (row ? !canEditRow(row) : !canEdit(definition.value.permission))) return;
  if (editing.value || createVisible.value) return;
  if (!row && ['services', 'apps'].includes(key.value)) {
    await router.push({path: '/' + key.value + '/new', query: context.value});
    return;
  }
  editTrigger = event?.currentTarget instanceof HTMLElement ? event.currentTarget : undefined;
  editing.value = row;
  createVisible.value = !row;
  await loadEditor(row);
}

async function loadEditor(row?: LegacyFields) {
  editorRequest?.abort();
  const request = new AbortController();
  editorRequest = request;
  const { signal } = request;
  const entity = key.value;
  const { endpoint, fields: entityFields } = definition.value;
  editLoading.value = true;
  editorReady.value = false;
  error.value = "";
  try {
    const [record, registryData] = await Promise.all([
      row && ['apps', 'projects', 'presets'].includes(entity) ? api.get<LegacyFields>(`${endpoint}/${row.id}`, {}, signal) : row,
      entity === 'projects' ? api.get<{items: NamedRecord[]}>('/api/projects/registry-options', {}, signal) : undefined,
    ]);
    if (signal.aborted) return;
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
    if (signal.aborted) return;
    if (record) editing.value = record;
    draft.value = record ? clone(record) : {
      project_id: Number(route.query.project_id) || undefined,
      enabled: true, tier: 'test', scope_type: 'project', scope_id: 0,
    };
    if (registryData) {
      registryOptions.value = registryData.items;
      draft.value.registry_orgs ??= [];
    }
    fields.value = loadedFields;
    clean();
    editorReady.value = true;
  } catch (e) {
    if (!signal.aborted) error.value = e instanceof Error ? e.message : '加载失败';
  } finally {
    if (!signal.aborted) editLoading.value = false;
  }
}
async function save() {
  if (saving.value || !editorReady.value) return;
  error.value = "";
  const invalid = validateFields(editorFields.value, draft.value) ||
    (key.value === 'apps' ? validateRepositoryName(String(draft.value.repository || '')) : '');
  if (invalid) { error.value=invalid; return }
  const record = editing.value;
  if (record && !canEditRow(record)) {
    error.value = '当前账号没有此记录的编辑权限';
    return;
  }
  const data: LegacyFields = {};
  for (const f of editorFields.value)
    if (draft.value[f.key] !== undefined) data[f.key] = draft.value[f.key];
  if (key.value === 'projects') {
    const grants = draft.value.registry_orgs || [];
    if (grants.some((g: LegacyFields) => g.registry_id == null || !String(g.namespace || '').trim())) {
      error.value = '请为每条授权选择仓库并填写组织';
      return;
    }
    data.registry_orgs = grants.map((g: LegacyFields) => ({ registry_id: g.registry_id, namespace: String(g.namespace).trim(), base_prefixes: g.base_prefixes || [] }));
  }
  saving.value = true;
  try {
    if (record) {
      if (key.value === 'apps') data.build_config_version = record.build_config_version;
      else {
        data.base_version = record.version;
        data.base_revision = record.current_revision_id;
      }
      if (key.value === 'presets') {
        data.profile_template = record.profile_template;
        data.default_config_sets = record.default_config_sets;
        data.required_resources = record.required_resources;
      }
      await api.put(`${definition.value.endpoint}/${encodeURIComponent(rowKey(record))}`, data);
    } else await api.post(definition.value.endpoint, data);
  } catch (e) {
    error.value = e instanceof Error ? e.message : "保存失败";
    return;
  } finally {
    saving.value = false;
  }
  closeEditor();
  useWorkspaceStore().invalidate();
  await table.value?.reload();
  message.success("已保存");
}
const pickingRelease = computed(() => key.value === 'services' && route.query.action === 'publish'
  && !!session.user?.deploy_enabled && session.can('service.deploy'))
function unitListLocation() {
  const { action, job_id, ...query } = route.query
  return { path: '/services', query }
}
function publishUnit(unitId: number, fromPicker = false) {
  const destination = {
    path: '/services/' + unitId,
    query: { action: 'publish', job_id: fromPicker ? route.query.job_id : undefined },
    state: { serviceList: router.resolve(unitListLocation()).fullPath },
  }
  return fromPicker ? router.replace(destination) : router.push(destination)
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
      await edit();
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
    if (!signal.aborted) await edit(row);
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
    <!-- @vue-generic {LegacyFields} -->
    <DataTable :key="key" ref="table" :current-page="list.page.value" :page-size="list.size.value" :action-width="key === 'services' ? 206 : undefined" :editing-row-key="editingRowKey" @paginate="list.paginate"
      :mobile-fields="key === 'services' ? ['project_name', 'app_name', 'name', 'environment_name', 'latest_image', 'deployment_status'] : undefined" :empty-title="key === 'jobs' ? '暂无构建记录' : key === 'services' ? '暂无部署单元' : '暂无'+title+'记录'" :actions="!!definition.detail || canEdit(definition.permission)" :endpoint="definition.endpoint" :columns="columns" :params="{...context,order: key === 'services' ? 'hierarchy' : undefined,q: route.query.q,status: route.query.status}">
      
      <template #operations>
        <el-button v-if="key==='services'&&session.can('service.create')" @click="router.push({path:'/services/import',query:context})">纳管已有工作负载</el-button>
        <el-button v-if="canEdit(definition.permission)" :icon="Plus" type="primary" :disabled="!!editing || saving" @click="edit()">{{key==='services'?'新增部署单元':'新增'+title}}</el-button>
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
      <template #actions="{row}"><el-button v-if="definition.detail" link type="primary" @click="router.push(detailLink(row))">详情</el-button><el-button
        v-if="key === 'services' && session.user?.deploy_enabled && row.permissions?.['service.deploy'] && row.lifecycle_mode !== 'draft'"
        link type="primary" @click="publishUnit(row.id)">发布镜像</el-button><RouterLink v-if="key==='services' && row.mode !== 'image_only' && row.environment_id && row.permissions?.['service.config']"
        :to="{ path: '/services/' + row.id, query: { tab: 'config' } }">配置</RouterLink><el-button v-if="canEditRow(row)" link type="primary" :aria-expanded="rowKey(row) === editingRowKey" :disabled="!!editing || saving" @click="edit(row, $event)">编辑</el-button><el-dropdown v-if="canRecycle(row)" trigger="click" :disabled="!!editing">
        <el-button link :aria-label="'更多 ' + (row.name || row.username || row.code) + ' 操作'">更多</el-button>
        <template #dropdown><el-dropdown-menu><el-dropdown-item class="danger-item" @click="remove(row)">删除</el-dropdown-item></el-dropdown-menu></template>
      </el-dropdown></template>
      <template #row-editor="{ row }">
        <section class="entity-row-editor" aria-label="编辑记录" :aria-busy="editLoading || saving">
          <h3 ref="rowEditorHeading" class="section-title" tabindex="-1">编辑{{ title }} · {{ row.name || row.username || row.code }}</h3>
          <p v-if="editLoading" class="muted" role="status">正在加载编辑信息</p>
          <div v-if="error" ref="rowEditorError">
            <el-alert :title="error" :closable="false" type="error" show-icon>
              <el-button v-if="!editorReady && !editLoading" link type="primary" @click="loadEditor(row)">重试</el-button>
            </el-alert>
          </div>
          <EntityRecordFields v-if="editorReady" v-model="draft" :entity="key" :fields="editorFields" :registry-options="registryOptions" :disabled="saving" />
          <EditorActions :busy="saving" :can-save="true" :confirm-disabled="!editorReady" confirm-text="保存" @close="closeEditor" @save="save" />
        </section>
      </template>
    </DataTable>
    <ReleaseTargetPicker v-if="pickingRelease" :scope="context" :job-id="Number(route.query.job_id) || undefined"
      @close="router.replace(unitListLocation())" @select="publishUnit($event, true)" />
    <EditorDialog :model-value="createVisible" :title="'新增' + title" :size="key === 'projects' ? 'large' : 'medium'"
      :busy="saving" :error="error" :before-close="allowed" :confirm-disabled="!editorReady" @update:model-value="closeEditor" @save="save">
      <p v-if="editLoading" class="muted" role="status">正在加载表单</p>
      <el-button v-else-if="error && !editorReady" link type="primary" @click="loadEditor()">重试</el-button>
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
