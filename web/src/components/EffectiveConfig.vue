<script setup lang="ts">
import { ref, watch, onBeforeUnmount, computed } from 'vue'
import type { ConfigOrigin, EffectiveConfigView } from '@/api/models'
import { formatValue, errorMessage } from '@/domain/format'
import { api } from '@/api/http'
const props=defineProps<{endpoint:string}>(),data=ref<EffectiveConfigView>({}),error=ref(''),busy=ref(false)
let controller:AbortController|undefined
async function load(){controller?.abort();const c=new AbortController();controller=c;busy.value=true;error.value='';try{const r=await api.get<EffectiveConfigView>(props.endpoint,{},c.signal);if(!c.signal.aborted)data.value=r}catch(e){if(!c.signal.aborted)error.value=errorMessage(e,'无法加载有效配置')}finally{if(!c.signal.aborted)busy.value=false}}
watch(()=>props.endpoint,load,{immediate:true});onBeforeUnmount(()=>controller?.abort())
const rows=computed(()=>(['env','secret_env'] as const).flatMap(kind=>(data.value[kind]||[]).map((r)=>({...r,kind}))))
function originLabel(origin?:ConfigOrigin){
  if(!origin)return '—'
  if(origin.source_label && !origin.config_set_id) return [formatValue('scope_type',origin.scope_type)+(origin.scope_id?' #'+origin.scope_id:''),origin.source_label].filter(Boolean).join(' · ')
  return [formatValue('scope_type',origin.scope_type)+(origin.scope_id?' #'+origin.scope_id:''),formatValue('level',origin.level),origin.source_label || ('配置集 #'+origin.config_set_id),origin.version?'v'+origin.version:''].filter(Boolean).join(' · ')
}
</script>
<template><div v-loading="busy" class="stack"><div class="panel-heading"><h3>最终有效配置与来源</h3><el-button @click="load">刷新</el-button></div><el-alert v-if="error" type="error" :title="error" :closable="false" show-icon/><el-alert v-for="(w,i) in data.warnings||[]" :key="i" type="warning" :title="typeof w==='string'?w:JSON.stringify(w)" :closable="false"/><el-table :data="rows"><el-table-column prop="key" label="配置键" min-width="160"/><el-table-column label="有效值" min-width="180"><template #default="{row}">{{row.kind==='secret_env'?'••••••':row.value}}</template></el-table-column><el-table-column label="来源" min-width="220"><template #default="{row}">{{originLabel(row.origin)}}</template></el-table-column></el-table><section v-for="file in data.files||[]" :key="file.name"><div class="panel-heading"><h3>{{file.name}}</h3><span class="muted">{{originLabel(file.origin)}}</span></div><el-table :data="file.entries||[]" empty-text="暂无文件"><el-table-column prop="key" label="文件名"/><el-table-column label="内容"><template #default="{row}"><span class="mono">{{file.kind==='secret_files'?'••••••':row.value}}</span></template></el-table-column></el-table></section></div></template>
