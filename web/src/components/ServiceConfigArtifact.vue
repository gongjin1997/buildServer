<script setup lang="ts">
import type { ArtifactSelection } from '@/api/generated'
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import ListPager from './ListPager.vue'
import EditorDialog from './EditorDialog.vue'
const props = defineProps<{ serviceId: number }>()
const emit = defineEmits<{ saved: [] }>()
const endpoint = computed(() => '/api/services/' + props.serviceId + '/config-artifact')
const state = ref<ArtifactSelection>(), selected = ref(0), sources = ref<Record<string,string>>({}), filter = ref(''), editing=ref(false)
const busy=ref(false), error=ref(''), page=ref(1), reload=ref(0)
const { clean, allowed } = useDraft(computed(() => ({ selected: selected.value, sources: sources.value })))
const selectedRow = computed(() => state.value?.versions?.find(v => v.id === selected.value))
const active = computed(() => state.value?.versions?.find(v => v.id === state.value?.config_artifact_version_id))
const references = computed<string[]>(() => (selectedRow.value?.manifest?.ordinary_refs || []).filter((k:string) => k.toLowerCase().includes(filter.value.trim().toLowerCase())))
const pageSize = ref(10)
const visible = computed(() => references.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
watch([filter,selected], () => {page.value=1})
watch([endpoint,reload],async ([url],_,cleanup) => {
  const c = new AbortController();cleanup(()=>c.abort());state.value=undefined;error.value='';editing.value=false
  try {const result=await api.get<ArtifactSelection>(url,{},c.signal);if(!c.signal.aborted) state.value=result}
  catch(reason){if(!c.signal.aborted)error.value=errorMessage(reason,'加载服务配置制品失败')}
},{immediate:true})
function edit() { selected.value=state.value?.config_artifact_version_id||0;sources.value={...state.value?.runtime_sources};filter.value='';clean();editing.value=true }
function change(id: number) {sources.value=id===state.value?.config_artifact_version_id?{...state.value?.runtime_sources}:{}}
function setSource(key:string,value:string){ if(value)sources.value[key]=value;else delete sources.value[key] }
async function save(){
  if(busy.value || !state.value)return
  const url=endpoint.value
  busy.value=true;error.value=''
  try{const result=await api.put<ArtifactSelection>(url,{base_version:state.value.base_version,config_artifact_version_id:selected.value,runtime_sources:sources.value})
    if(url!==endpoint.value)return
    state.value=result;clean();editing.value=false;ElMessage.success('已保存服务配置制品');emit('saved')
  }catch(reason){if(url===endpoint.value)error.value=errorMessage(reason,'保存服务配置制品失败')}finally{busy.value=false}
}
</script>
<template>
 <section class="artifact-selection">
  <div class="panel-heading"><div><strong>配置制品</strong><span class="artifact-current">{{ active?.version || '通用配置' }}</span></div>
   <el-button v-if="state?.can_edit" @click="edit">选择配置制品</el-button></div>
  <el-alert v-if="error && !editing" type="error" :title="error" :closable="false"><el-button link @click="reload++">重试</el-button></el-alert>
  <EditorDialog v-model="editing" title="服务配置制品" :before-close="allowed" :busy="busy" :error="error" confirm-text="保存选择" @save="save">
   <el-form label-position="top" :disabled="busy">
    <el-form-item label="配置版本"><el-select v-model="selected" filterable aria-label="服务配置版本" @change="change">
     <el-option label="通用配置" :value="0"/><el-option v-for="v in state?.versions" :key="v.id" :label="v.version" :value="v.id"/>
    </el-select></el-form-item>
    <template v-if="selectedRow">
     <h3>普通配置引用</h3><p class="field-help">默认使用当前环境与绑定资源。由应用、镜像或外部配置中心提供的值，可在此标明来源。</p>
     <el-input v-model="filter" placeholder="搜索引用键" aria-label="搜索普通配置引用" clearable/>
     <div v-for="key in visible" :key="key" class="ref-row"><code>{{key}}</code>
      <el-select :model-value="sources[key] || ''" :aria-label="key+' 取值来源'" @change="setSource(key,$event)">
       <el-option label="环境或绑定资源" value=""/><el-option label="应用运行期" value="app"/><el-option label="镜像内置" value="image"/><el-option label="外部配置中心" value="external"/>
      </el-select></div>
     <ListPager v-model:page="page" v-model:size="pageSize" :page-sizes="[10, 20, 50]" :total="references.length" />
    </template>
   </el-form>
  </EditorDialog>
 </section>
</template>
<style scoped>
.artifact-selection{padding:14px 16px;border:1px solid var(--el-border-color);border-radius:6px}
.artifact-current{margin-left:12px;color:var(--hi-text-2)}.ref-row{display:grid;grid-template-columns:minmax(0,1fr) 160px;gap:12px;align-items:center;padding:7px 0;border-bottom:1px solid var(--el-border-color-lighter)}.ref-row code{overflow-wrap:anywhere}
@media(max-width:550px){.ref-row{grid-template-columns:minmax(0,1fr) 118px;gap:6px}}
</style>
