<script setup lang="ts">
import type { Environment } from '@/api/generated'
import { errorMessage, formatValue } from "@/domain/format";
import { clone } from "@/domain/forms";
import PageHeader from "@/components/PageHeader.vue";
import EditorDialog from "@/components/EditorDialog.vue";
import TaskActions from "@/components/TaskActions.vue";
import FormSection from "@/components/FormSection.vue";
import type { LegacyFields } from "@/api/legacy"
import { computed, onMounted, ref, watch } from "vue";
import { onBeforeRouteLeave, useRoute,useRouter } from "vue-router";
import { ElMessage as message } from "element-plus";
import { api } from "@/api/http";
import type { TableHandle } from '@/components/dataTable'
import DataTable from "@/components/DataTable.vue";
import ListSearch from "@/components/ListSearch.vue";
import ScopePicker from "@/components/ScopePicker.vue";
import { useListLocation } from "@/composables/useListLocation";
import { environmentOwnsScope, useWorkspaceContext } from "@/composables/useWorkspace";
import Fields from "@/components/Fields.vue";
import ConfigEntries from "@/components/ConfigEntries.vue";
import { editableEntries, entryPayload } from "@/domain/configuration";
import { useDraft } from "@/composables/workflow";
import { recycleObject } from "@/composables/useRecycle"
import { useSession } from "@/stores/session";
const props = defineProps<{environmentId?: number; editor?: boolean}>();
const route = useRoute(), router = useRouter(), context = useWorkspaceContext();
const location = useListLocation(() => props.environmentId ? 'config_sets_' : '');
const search = ref(location.value('q'));
watch(() => location.value('q'), value => { search.value = value });
function applySearch(reset = false) {
  if (reset) search.value = '';
  void location.filter({ q: search.value.trim() || undefined });
}
const platformOnly = computed(() => !props.environmentId && route.query.scope_type === 'platform');
const scopes = computed(() => props.environmentId ? ['environment','namespace','service'] : undefined);
const filterScope = computed({
  get: () => ({scope_type: String(route.query.scope_type || ''), scope_id: Number(route.query.scope_id) || 0}),
  set: (value: LegacyFields) => { void router.replace({query: {...route.query, scope_type: value.scope_type || undefined, scope_id: value.scope_id || undefined}}) },
});
const filterLabel = computed(() => {
  const {scope_type, scope_id} = filterScope.value;
  const data = context.data.value;
  const objects = scope_type === 'service' ? data.services : scope_type === 'namespace' ? data.namespaces : scope_type === 'environment' ? data.environments : data.projects;
  const name = objects.find(r => r.id === scope_id)?.name;
  return [formatValue('scope_type', scope_type), name].filter(Boolean).join(' · ');
});
function setFilter(key: string, value?: string) {
  void router.replace({query: {...route.query, [key]: value || undefined}});
}
const session = useSession(),
  table = ref<TableHandle>(),
  draft = ref<LegacyFields>({ entries: [] }),
  editing = ref<LegacyFields | null>(null),
  error = ref(""),
  busy = ref(false);
const { clean } = useDraft(draft);
const ready=ref(false), loading=ref(false), environmentName=ref("");
const listRoute=computed(()=>props.environmentId
  ? {path:'/environments/'+props.environmentId,query:{...route.query,tab:'tools',panel:'sets'}}
  : {path:'/configs',query:route.query})
function edit(row?:LegacyFields) {
  const base=props.environmentId?'/environments/'+props.environmentId+'/config-sets/':'/configs/'
  void router.push({path:base+(row?.id || 'new'),query:route.query})
}
onBeforeRouteLeave(()=>!busy.value)
const canWrite = computed(() => platformOnly.value ? session.global('config.manage') :
  props.environmentId ? session.environment(props.environmentId, 'environment.config') ||
    context.data.value.namespaces.some(n => n.environment_id === props.environmentId && session.scoped('namespace', n.id, 'environment.config')) ||
    context.data.value.services.some(service => service.environment_id === props.environmentId && session.scoped('namespace', service.namespace_id, 'service.config')) :
    session.can('config.manage', 'environment.config', 'service.config'));
watch(() => draft.value.scope_type, scope => {
  if (!editing.value) draft.value.level = scope === 'service' ? 'service' : scope === 'environment' && route.query.level !== 'default' ? 'global' : 'default';
},{flush:'sync'});
const levelOptions=computed(()=>draft.value.scope_type==='service'?[{label:'服务',value:'service'}]:draft.value.scope_type==='environment'?[{label:'默认',value:'default'},{label:'环境全局',value:'global'}]:[{label:'默认',value:'default'}]);
function populate(row?: LegacyFields) {
  editing.value = row || null;
  let scope = filterScope.value;
  if (props.environmentId && !environmentOwnsScope(context.data.value, props.environmentId, scope)) {
    scope = {scope_type: route.query.level === 'service' ? 'service' : 'environment',
      scope_id: route.query.level === 'service' ? 0 : props.environmentId};
  }
  if (!scope.scope_type) scope = {scope_type: 'platform', scope_id: 0};
  draft.value = row ? { ...clone(row), entries: editableEntries(row.entries || [], row.kind) } : {
    ...scope, level: scope.scope_type === 'service' ? 'service' : scope.scope_type === 'environment' && route.query.level !== 'default' ? 'global' : 'default',
    kind: route.query.sensitive === 'true' ? 'secret_env' : 'env', name: 'env', entries: [],
  };
  error.value = "";
  clean();
  ready.value = true;
}
async function loadEditor(){
  if(!props.editor)return
  loading.value=true; error.value=''
  try {
    await context.ensure()
    if(context.error.value)throw Error(context.error.value)
    if(props.environmentId)environmentName.value=(await api.get<Environment>('/api/environments/'+props.environmentId)).name
    if(route.params.setId==='new'){
      if(!canWrite.value)throw Error('当前账号没有新增配置集的权限')
      populate()
    } else {
      const row=await api.get<LegacyFields>('/api/config-sets/'+route.params.setId,{environment_id:props.environmentId})
      if(props.environmentId){
        const matches=await api.get<LegacyFields>('/api/config-sets',{environment_id:props.environmentId,scope_type:row.scope_type,scope_id:row.scope_id,limit:1})
        if(!matches.total)throw Error('配置集不属于当前环境')
      } else if(platformOnly.value && row.scope_type!=='platform'){
        throw Error('配置集不属于平台默认配置')
      }
      const data=context.data.value
      const objects=row.scope_type==='project'?data.projects:row.scope_type==='namespace'?data.namespaces:row.scope_type==='service'?data.services:data.environments
      row.scope_name=row.scope_type==='platform'?'':objects.find(o=>o.id===row.scope_id)?.name || '#'+row.scope_id
      populate(row)
    }
  }catch(e){error.value=errorMessage(e,'加载配置集失败')}
  finally{loading.value=false}
}
onMounted(loadEditor)
async function save() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    if(draft.value.scope_type!=='platform'&&!draft.value.scope_id)throw new Error('请选择配置所属范围对象');
    const d = draft.value;
    if (!writable(d)) throw new Error('请选择当前范围内可维护的配置对象');
    const body = {
      environment_id:props.environmentId, scope_type: d.scope_type,
      scope_id: Number(d.scope_id),
      name: d.name,
      kind: d.kind,
      level: d.level,
      description: d.description || "",
      entries: entryPayload(d.entries, d.kind),
      base_version: editing.value?.version || 0,
    };
    if (editing.value) await api.put(`/api/config-sets/${editing.value.id}`, body);
    else await api.post("/api/config-sets", body);
    clean();
    busy.value = false;
    await router.replace(listRoute.value);
    message.success("配置已保存，发布后生效");
  } catch (e) {
    error.value = e instanceof Error ? e.message : "保存失败";
  } finally {
    busy.value = false;
  }
}
async function remove(row: LegacyFields) {
  if (await recycleObject('config_set', row.id)) await table.value?.reload()
}
const versionsOpen=ref(false),versionId=ref(0);
function showVersions(row:LegacyFields){ versionId.value=row.id; versionsOpen.value=true }
function writable(row:LegacyFields){
 if (props.environmentId && !environmentOwnsScope(context.data.value, props.environmentId, row)) return false;
 if(row.scope_type==='platform'||row.scope_type==='project') return row.scope_type==='project'?session.scoped('project',Number(row.scope_id),'config.manage'):session.global('config.manage');
 if(row.scope_type==='namespace')return session.scoped('namespace',Number(row.scope_id),'environment.config');
 if(row.scope_type==='environment')return session.environment(Number(row.scope_id), 'environment.config');
 const svc=context.data.value.services.find(s=>s.id===Number(row.scope_id));return !!svc&&session.scoped('namespace',svc.namespace_id,'service.config');
}
</script>
<template>
  <div v-if="editor" class="stack task-page collection-page task-form-page" v-loading="loading">
    <PageHeader :title="route.params.setId==='new'?'新增配置集':'编辑配置集'" :object-heading="!!editing" />
    <div class="editor-context">
      <h1 v-if="editing">{{ editing.name }}</h1><span v-if="environmentName" class="muted">{{environmentName}}</span>
      <el-button @click="router.push(listRoute)">返回配置集</el-button>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false"><el-button v-if="!ready" link @click="loadEditor">重试</el-button></el-alert>
    <template v-if="ready">
    <FormSection title="配置定义"><p v-if="editing || platformOnly" class="muted">所属范围 · {{formatValue('scope_type',draft.scope_type)}} {{draft.scope_name}}</p><ScopePicker v-else v-model="draft" :scopes="scopes" :environment-id="environmentId" :disabled="busy||!canWrite"/><Fields v-model="draft" :disabled="!writable(draft)||busy" :fields="[{key:'name',label:'配置名称',required:true,disabled:!!editing},{key:'kind',label:'内容类型',type:'select',disabled:!!editing,options:[{label:'环境变量',value:'env'},{label:'敏感变量',value:'secret_env'},{label:'配置文件',value:'files'},{label:'敏感文件',value:'secret_files'}]},{key:'level',label:'优先级',type:'select',options:levelOptions},{key:'description',label:'说明'}]"/></FormSection>
    <FormSection title="配置条目"><el-alert title="环境全局值覆盖服务值。空字符串与未设置不同；删除条目才恢复继承。" type="info" :closable="false"/>
    <ConfigEntries v-model="draft.entries" :kind="draft.kind||'env'" :disabled="!writable(draft)||busy"/></FormSection>
      <TaskActions v-if="editing?writable(draft):canWrite" :busy="busy" confirm-text="保存配置集" @cancel="router.push(listRoute)" @submit="save"/>
    </template>
  </div>
<div v-else class="stack" :class="{'collection-page':!environmentId}"><PageHeader :compact="!!environmentId" :title="platformOnly ? '平台默认配置' : '应用配置'" :refresh="()=>table?.reload()"/>
  <!-- @vue-generic {LegacyFields} -->
  <DataTable ref="table" :title="environmentId ? '配置集' : undefined" endpoint="/api/config-sets" :current-page="location.page.value" :page-size="location.size.value" @paginate="location.paginate" :params="{scope_type:route.query.scope_type,scope_id:route.query.scope_id,environment_id:environmentId,level:route.query.level,sensitive:route.query.sensitive,q:location.value('q')||undefined}" :columns="[{field:'name',title:'配置名称'},{field:'scope_type',title:'作用域'},{field:'scope_name',title:'范围对象',minWidth:220},{field:'kind',title:'内容类型'},{field:'level',title:'优先级'},{field:'version',title:'版本'}]">
    <template #toolbar>
      <ListSearch v-model="search" label="搜索配置集" placeholder="按配置集名称搜索" @submit="applySearch()" @reset="applySearch(true)" />
      <template v-if="environmentId">
        <el-select :model-value="route.query.level || ''" placeholder="全部优先级" aria-label="配置优先级" @update:model-value="setFilter('level', $event)">
          <el-option label="全部优先级" value=""/><el-option label="环境全局" value="global"/><el-option label="服务" value="service"/><el-option label="默认" value="default"/>
        </el-select>
        <el-checkbox :model-value="route.query.sensitive === 'true'" @update:model-value="setFilter('sensitive', $event ? 'true' : undefined)">仅敏感配置</el-checkbox>
        <el-tag v-if="filterScope.scope_type" closable @close="filterScope = {scope_type:'',scope_id:0}">{{filterLabel}}</el-tag>
      </template>
      <ScopePicker v-else-if="!platformOnly" v-model="filterScope" allow-all/>
    </template>
    <template #operations><el-button v-if="canWrite && !props.environmentId" type="primary" @click="edit()">新增配置集</el-button><span v-else-if="props.environmentId" class="muted">新配置请在「系统配置」中维护</span></template>
    <template #actions="{row}">
      <el-button link type="primary" @click="edit(row)">{{writable(row)?'编辑':'查看'}}</el-button>
      <el-button link type="primary" @click="showVersions(row)">版本</el-button>
      <el-dropdown v-if="writable(row)" trigger="click">
        <el-button link :aria-label="'更多 ' + row.name + ' 操作'">更多</el-button>
        <template #dropdown><el-dropdown-menu><el-dropdown-item class="danger-item" @click="remove(row)">删除</el-dropdown-item></el-dropdown-menu></template>
      </el-dropdown>
    </template>
    
  </DataTable>
  <EditorDialog v-model="versionsOpen" title="配置历史版本" size="large" :can-save="false"><div class="stack"><DataTable v-if="versionId" :endpoint="`/api/config-sets/${versionId}/versions`" :actions="false" :columns="[{field:'version',title:'版本'},{field:'created_at',title:'创建时间'},{field:'created_by',title:'操作人'}]"/><el-alert title="历史版本只读，发布快照保持固定版本。" type="info" :closable="false"/></div></EditorDialog>
</div></template>

