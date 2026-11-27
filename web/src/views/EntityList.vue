<script setup lang="ts">
import { clone, validateFields } from "@/domain/forms";
import { Plus, Upload } from "@element-plus/icons-vue";
import AccountImportDialog from "@/components/AccountImportDialog.vue";
import PageHeader from "@/components/PageHeader.vue";
import EditorDialog from "@/components/EditorDialog.vue";
import EditorActions from "@/components/EditorActions.vue";
import EntityRecordFields from "@/components/EntityRecordFields.vue";
import type { AccountPasswordStatus, Row } from "@/api/types";
import type { Field } from "@/components/Fields.vue";
import { computed, nextTick, onScopeDispose, ref, shallowRef, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage as message } from "element-plus";
import { api, optionsFor } from "@/api/http";
import type { WorkspaceContext } from "@/composables/useWorkspace";
import { useWorkspaceStore } from "@/stores/workspace";
import { validateRepositoryName } from "@/domain/build";
import { errorMessage } from "@/domain/format";
import { entities } from "@/domain/entities";
import { useSession } from "@/stores/session";
import StatusTag from '@/components/StatusTag.vue';
import ListSearch from "@/components/ListSearch.vue";
import WorkspaceFilters from "@/components/WorkspaceFilters.vue";

import { contextKeys, useContextQuery } from "@/composables/useWorkspace";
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
const title = computed(() => props.entity === "presets" ? "环境预置" : props.entity === "clusters" ? "集群" : String(route.meta.title));
const context=useContextQuery();
const list = useListLocation();
const canEdit = (permission?: string) => !!permission && (['presets', 'users', 'roles', 'projects', 'namespaces', 'clusters'].includes(key.value)
  ? session.global(permission) : session.can(permission))
const contextual=computed(()=>['projects','apps','services','jobs','namespaces'].includes(key.value));
const filterFields=computed(()=>key.value==='projects'?['environment_id']:key.value==='apps'?['project_id','environment_id']:key.value==='jobs'?['project_id','environment_id','app_id']:key.value==='namespaces'?['project_id','environment_id']:['project_id','environment_id','app_id','namespace_id']);
const columns=computed(()=>key.value==='apps'?[{field:'name',title:'应用名称'},{field:'display_name',title:'中文名称'},{field:'project_name',title:'所属项目'},{field:'repository',title:'镜像仓库'},{field:'platform',title:'架构'},{field:'default_mode',title:'构建方式'}]:key.value==='services'?[{field:'name',title:'服务名称'},{field:'project_name',title:'项目'},{field:'app_name',title:'应用'},{field:'environment_name',title:'环境'},{field:'namespace_name',title:'命名空间'},{field:'latest_image',title:'最近镜像版本'},{field:'deployment_status',title:'最近发布'}]:key.value==='jobs'?[{field:'id',title:'构建编号'},{field:'app_name',title:'应用'},{field:'project_name',title:'项目'},{field:'new_tag',title:'版本'},{field:'status',title:'状态'},{field:'created_at',title:'创建时间'}]:definition.value.columns);
const registryOptions=ref<Row[]>([])
const table = ref<InstanceType<typeof DataTable>>(),
  query = ref(String(route.query.q || "")),
  draft = ref<Row>({}),
  fields = ref<Field[]>([]),
  editing = shallowRef<Row>(),
  error = ref(""),
  saving = ref(false),
  testingClusterId = ref<number>();
const editLoading = ref(false), editorReady = ref(false), createVisible = ref(false);
const rowEditorHeading = ref<HTMLHeadingElement>();
const rowEditorError = ref<HTMLElement>();
watch(rowEditorHeading, heading => heading?.focus(), { flush: 'post' });
watch(rowEditorError, alert => alert?.scrollIntoView({ block: 'nearest' }), { flush: 'post' });
const rowKey = (row: Row) => row.id ?? row.code;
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
const importOpen = ref(false);
const passwordDefaults = ref<AccountPasswordStatus>();
const catalog=ref<Record<string,Row>>({}), roles=ref<Row[]>([]), scopeChoices=ref<WorkspaceContext>()
const viewedRole=ref<Row | null>(null)
const roleScope = computed(() => list.value('scope_type'))
const roleScopeDraft = ref(roleScope.value)
watch(roleScope, value => { roleScopeDraft.value = value })
function queryRecords(reset = false) {
  if (reset) { query.value = ''; roleScopeDraft.value = '' }
  void list.filter({ q: query.value.trim() || undefined, ...(key.value === 'roles' && {scope_type: roleScopeDraft.value || undefined}) })
}
const editorFields=computed(()=>fields.value.flatMap((f):Field[]=>{
  const scope=draft.value.scope_type
  if(key.value==='users' && f.key==='password'){
    const useDefault = !draft.value.platform_admin && !!passwordDefaults.value?.initial_password_usable;
    return [{
      ...f,
      required: !useDefault,
      placeholder: useDefault ? '留空使用默认初始密码' : '请输入初始密码',
      help: '账号首次登录须修改密码。',
    }];
  }
  if(key.value==='roles' && f.key==='permissions'){
    return [{...f,options:Object.values(catalog.value).filter(p=>p.grantable && p.scopes.includes(scope) && (session.global('platform.admin') || session.can(p.code))).map(p=>({label:p.label,value:p.code}))}]
  }
  if(key.value!=='bindings')return [f]
  if(f.key==='role')return [{...f,options:roles.value.filter(r=>r.enabled && r.scope_type===scope).map(r=>({label:r.name,value:r.code}))}]
  if(f.key==='scope_id'){
    if(scope==='global')return []
    const records=scope==='project'?scopeChoices.value?.projects:scopeChoices.value?.namespaces
    return [{...f,type:'select',required:true,allowCreate:true,label:scope==='project'?'授权项目':'授权命名空间',placeholder:'选择对象或输入编号',options:(records||[]).map(r=>({label:r.cluster_name?r.cluster_name+' / '+r.name:r.name,value:r.id}))}]
  }
  return [f]
}))
watch(()=>draft.value.scope_type,()=>{
  if (!createVisible.value || !editorReady.value) return;
  if(key.value==='bindings'){draft.value.role=undefined;draft.value.scope_id=undefined}
  if(key.value==='roles'){const options=editorFields.value.find(f=>f.key==='permissions')?.options||[];draft.value.permissions=(draft.value.permissions||[]).filter((code:string)=>options.some(p=>p.value===code))}
})
async function inspectRole(row:Row){
  try {if(!Object.keys(catalog.value).length)catalog.value=(await api.get('/api/roles',{limit:1})).permission_catalog
    viewedRole.value=row
  }catch(e){message.error(errorMessage(e))}
}
const searchHint=computed(()=>({users:'用户名、显示名称或邮箱',roles:'角色名称或编码',bindings:'账号、角色或授权范围',audit:'操作、操作人或对象',presets:'预置名称或说明',clusters:'集群名称'} as Record<string,string>)[key.value] || '搜索名称或编码')
function canEditRow(row: Row) {
  if (row.builtin || ['services', 'bindings'].includes(key.value)) return false;
  if (key.value === 'apps') return session.scoped('project', row.project_id, 'app.manage');
  if (key.value === 'users' && row.platform_admin && !session.global('platform.admin')) return false;
  return canEdit(definition.value.permission);
}
const fieldSources: Record<string, string> = {
  project_id: '/api/projects', cluster_id: '/api/clusters', environment_id: '/api/environments',
  namespace_id: '/api/namespaces', app_id: '/api/apps', subject_id: '/api/users',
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

async function edit(row?: Row, event?: Event) {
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

async function loadEditor(row?: Row) {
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
    const [record, registryData, roleData, scopes, defaults] = await Promise.all([
      row && ['apps', 'projects', 'presets'].includes(entity) ? api.get(`${endpoint}/${row.id}`, {}, signal) : row,
      entity === 'projects' ? api.get('/api/projects/registry-options', {}, signal) : undefined,
      ['bindings', 'roles'].includes(entity) ? api.get('/api/roles', {}, signal) : undefined,
      entity === 'bindings' ? useWorkspaceStore().ensure() : undefined,
      entity === 'users' && !row ? api.get<AccountPasswordStatus>('/api/users/initial-password', {}, signal).catch(() => undefined) : undefined,
    ]);
    if (signal.aborted) return;
    if (record && !canEditRow(record)) throw new Error('当前账号没有此记录的编辑权限');
    const editable = entity === 'apps' ? appEditorFields(entityFields, record?.build_profile === 'erp') : entityFields;
    const loadedFields = await Promise.all(editable.filter(f => entity !== 'users' ||
      !(row && f.key === 'password') && (f.key !== 'platform_admin' || session.global('platform.admin'))).map(async f => {
      const field = { ...f };
      const source = fieldSources[f.key];
      if (entity === 'apps' && f.key === 'project_id' && row) {
        field.options = [{label: row.project_name || String(record?.project_id), value: record?.project_id}];
      } else if (source) {
        field.options = await optionsFor(source, signal);
      }
      if (row && (['username', 'code', 'project_id', 'cluster_id'].includes(f.key) || entity === 'roles' && f.key === 'scope_type')) field.disabled = true;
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
    if (roleData) {
      roles.value = roleData.items;
      catalog.value = roleData.permission_catalog;
    }
    scopeChoices.value = scopes;
    passwordDefaults.value = defaults;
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
  if(key.value==='bindings' && draft.value.scope_type!=='global' && !/^[1-9]\d*$/.test(String(draft.value.scope_id))) {error.value='请选择授权对象或输入有效编号';return}
  const record = editing.value;
  if (record && !canEditRow(record)) {
    error.value = '当前账号没有此记录的编辑权限';
    return;
  }
  const data: Row = {};
  for (const f of editorFields.value)
    if (draft.value[f.key] !== undefined) data[f.key] = draft.value[f.key];
  if (key.value === 'bindings') data.scope_id = draft.value.scope_type === 'global' ? 0 : Number(draft.value.scope_id);
  if (key.value === 'projects') {
    const grants = draft.value.registry_orgs || [];
    if (grants.some((g: Row) => g.registry_id == null || !String(g.namespace || '').trim())) {
      error.value = '请为每条授权选择仓库并填写组织';
      return;
    }
    data.registry_orgs = grants.map((g: Row) => ({ registry_id: g.registry_id, namespace: String(g.namespace).trim(), base_prefixes: g.base_prefixes || [] }));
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
      const id = key.value === 'roles' ? record.code : rowKey(record);
      await api.put(`${definition.value.endpoint}/${encodeURIComponent(id)}`, data);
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
function detailLink(row: Row) {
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
  users: 'user', roles: 'role', presets: 'preset', clusters: 'cluster' };
function canRecycle(row: Row) {
  if (!recyclableTypes[key.value] || row.builtin || key.value === 'users' && (row.platform_admin || row.id === session.user?.id)) return false;
  if (key.value === 'services') return !!row.permissions?.['service.delete'];
  if (key.value === 'apps') return session.scoped('project', row.project_id, 'app.manage');
  return canEdit(definition.value.permission);
}
async function remove(row: Row) {
  const kind = recyclableTypes[key.value];
  if (kind && await recycleObject(kind, row.id)) {
    useWorkspaceStore().invalidate();
    await table.value?.reload();
  }
}
async function testCluster(row: Row) {
  if (testingClusterId.value === row.id) return;
  testingClusterId.value = row.id;
  try {
    await api.post(`/api/clusters/${row.id}/test`);
    message.success("集群连接正常");
    await table.value?.reload();
  } catch (e) {
    message.error(errorMessage(e, "连接失败"));
  } finally {
    if (testingClusterId.value === row.id) testingClusterId.value = undefined;
  }
}
watch([key, () => route.query.create, () => route.query.edit], async ([entity, create, id], _previous, onCleanup) => {
  if (key.value === 'services' && route.query.create) {
    const { create: _create, edit: _edit, ...query } = route.query
    await router.replace({ path: '/services/new', query })
    return
  }
  
  const validId = typeof id === 'string' && (entity === 'roles' ? /^[A-Za-z0-9_.@-]+$/.test(id) : /^[1-9]\d*$/.test(id));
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
    const row: Row | undefined = entity === 'roles'
      ? (await api.get(endpoint, { q: id }, signal)).items.find((item: Row) => item.code === id || String(item.id) === id)
      : await api.get(endpoint + '/' + encodeURIComponent(id), {}, signal);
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
    <DataTable :key="key" ref="table" :current-page="list.page.value" :page-size="list.size.value" :editing-row-key="editingRowKey" @paginate="list.paginate"
      :mobile-fields="key === 'services' ? ['name', 'environment_name', 'latest_image', 'deployment_status'] : undefined" :empty-title="key === 'jobs' ? '暂无构建记录' : key === 'services' ? '暂无服务' : '暂无'+title+'记录'" :actions="key==='roles' || !!definition.detail || canEdit(definition.permission)" :endpoint="definition.endpoint" :columns="columns" :params="{...context,q:route.query.q,status:route.query.status,...(key==='roles' && {scope_type:roleScope})}">
      
      <template #operations>
        <el-button v-if="key==='users' && canEdit(definition.permission)" :icon="Upload" @click="importOpen = true">批量导入</el-button>
        <el-button v-if="key==='services'&&session.can('service.create')" @click="router.push({path:'/services/import',query:context})">纳管已有服务</el-button>
        <el-button v-if="canEdit(definition.permission)" :icon="Plus" type="primary" :disabled="!!editing || saving" @click="edit()">{{key==='services'?'新增托管服务':'新增'+title}}</el-button>
        <el-button v-if="key==='jobs'&&session.can('build.run')" type="primary" @click="router.push({ path: '/build', query: context })">构建镜像</el-button>
      </template>
      <template #toolbar><WorkspaceFilters v-if="contextual" :fields="filterFields" :pinned-fields="key === 'services' ? ['project_id','environment_id'] : []" :statuses="key==='jobs'?['active','queued','running','success','failed','unknown','cancelled']:[]" :placeholder="key==='jobs'?'应用、版本、镜像或操作人':'名称或编码'"/><ListSearch v-else v-model="query" label="搜索记录" :placeholder="searchHint" @submit="queryRecords()" @reset="queryRecords(true)">
        <label v-if="key==='roles'"><span>角色作用域</span><el-select v-model="roleScopeDraft" aria-label="角色作用域" clearable placeholder="全部作用域">
          <el-option label="全平台" value="global" /><el-option label="项目" value="project" /><el-option label="命名空间" value="namespace" />
        </el-select></label>
      </ListSearch>
      </template>
      <template #cell-id="{row}"><RouterLink v-if="definition.detail" :to="'/'+key+'/'+row.id">#{{row.id}}</RouterLink><span v-else>#{{row.id}}</span></template>
      <template #cell-username="{row}">
        <RouterLink v-if="key==='users'" class="record-name" :title="'查看 '+row.username+' 的授权'"
          :to="{path:'/bindings',query:{user_id:String(row.id),user_name:row.display_name||row.username}}">{{row.username}}</RouterLink>
        <strong v-else class="record-name">{{row.username}}</strong>
      </template>
      <template #cell-enabled="{row,value}"><el-tag :type="value?'success':'info'" size="small">{{value?'已启用':'已停用'}}</el-tag>
        <el-tag v-if="key === 'users' && row.platform_admin" type="info" size="small" class="admin-tag">平台管理员</el-tag>
      </template>
      <template #cell-builtin="{value}"><span>{{value?'内置':'自定义'}}</span></template>
      <template #cell-role="{row}">{{row.role_name||row.role}}</template>
      <template #cell-scope_id="{row}">{{row.scope_type==='global'?'全平台':row.scope_name||'#'+row.scope_id}}</template>
      <template #cell-detail="{value}"><span class="audit-detail">{{typeof value==='object' && value!==null ? JSON.stringify(value) : value || '—'}}</span></template>
      <template #cell-name="{row}">
        <RouterLink class="record-name" v-if="definition.detail" :to="detailLink(row)">{{row.name}}</RouterLink>
        <RouterLink v-else-if="key==='roles'" class="record-name" :title="'查看「'+row.name+'」获授权账号'"
          :to="{path:'/bindings',query:{role:row.code,role_name:row.name}}">{{row.name}}</RouterLink>
        <span v-else>{{row.name}}</span>
      </template>
      <template #cell-app_name="{row}"><RouterLink v-if="session.scoped('project',row.project_id,'app.view')" :to="`/apps/${row.app_id}`">{{row.app_name}}</RouterLink><span v-else>{{row.app_name}}</span><small v-if="row.app_display_name" class="app-cn">{{row.app_display_name}}</small></template>
      <template #cell-project_name="{row}"><RouterLink v-if="session.scoped('project',row.project_id,'project.view')" :to="`/projects/${row.project_id}`">{{row.project_name}}</RouterLink><span v-else>{{row.project_name}}</span></template>
      <template #cell-latest_image="{row}"><span :title="row.latest_image || ''">{{ imageVersion(row.latest_image) }}</span></template>
      <template #cell-deployment_status="{row}"><StatusTag v-if="row.deployment_status" :status="row.deployment_status"/><span v-else>尚未发布</span><div v-if="row.config_pending" class="muted">配置待发布</div></template>
      <template #actions="{row}"><el-button v-if="key==='roles'" link type="primary" @click="inspectRole(row)">查看权限</el-button><el-button v-if="definition.detail" link type="primary" @click="router.push(detailLink(row))">详情</el-button><RouterLink v-if="key==='services' && row.mode !== 'image_only' && row.environment_id && row.permissions?.['service.config']"
        :to="{ path: '/environments/' + row.environment_id, query: { tab:'system', panel:'unit', project_id: row.project_id, app_id: row.app_id, unit_id: row.id } }">单元配置</RouterLink><el-button v-if="key==='clusters'" link type="primary" :loading="testingClusterId === row.id" :disabled="!!editing" @click="testCluster(row)">测试连接</el-button><el-button v-if="canEditRow(row)" link type="primary" :aria-expanded="rowKey(row) === editingRowKey" :disabled="!!editing || saving" @click="edit(row, $event)">编辑</el-button><el-dropdown v-if="canRecycle(row)" trigger="click" :disabled="!!editing">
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
    <EditorDialog :model-value="!!viewedRole" :title="(viewedRole?.name || '')+' · 角色权限'" :can-save="false" @update:model-value="viewedRole=null">
      <div v-if="viewedRole" class="role-permissions"><span v-for="code in viewedRole.effective_permissions" :key="code">{{catalog[code]?.label || code}}</span><p v-if="!viewedRole.effective_permissions?.length" class="muted">此角色暂无权限</p></div>
      <RouterLink v-if="viewedRole" class="grant-link" :to="{path:'/bindings',query:{role:viewedRole.code,role_name:viewedRole.name}}">查看获授权账号</RouterLink>
    </EditorDialog>
    
    <AccountImportDialog v-if="importOpen" v-model="importOpen" @imported="table?.reload()" />
    <EditorDialog :model-value="createVisible" :title="'新增' + title" :size="key === 'users' ? 'small' : key === 'projects' || key === 'roles' ? 'large' : 'medium'"
      :busy="saving" :error="error" :before-close="allowed" :confirm-disabled="!editorReady" @update:model-value="closeEditor" @save="save">
      <p v-if="editLoading" class="muted" role="status">正在加载表单</p>
      <el-button v-else-if="error && !editorReady" link type="primary" @click="loadEditor()">重试</el-button>
      <EntityRecordFields v-if="editorReady" v-model="draft" :entity="key" :fields="editorFields" :registry-options="registryOptions" :disabled="saving" />
    </EditorDialog>
  </div>
</template>
<style scoped>
.record-name{font-weight:600}.audit-detail{font-size:12px;overflow-wrap:anywhere}.role-permissions{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));gap:8px}.role-permissions span{background:var(--hi-bg-soft);padding:8px 10px;border-radius:6px;font-size:13px}.admin-tag{margin-inline-start:6px}.grant-link{display:inline-block;margin-top:14px}
.entity-row-editor { display: grid; gap: 12px; }
.entity-row-editor > :is(h3, p) { margin: 0; }
.entity-row-editor :deep(.form-section) { border: 0; border-radius: 0; box-shadow: none; background: transparent; padding: 0; }
.app-cn { display: block; color: var(--hi-text-3); font-size: 12px; }
</style>
