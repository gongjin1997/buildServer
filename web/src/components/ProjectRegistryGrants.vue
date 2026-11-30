<script setup lang="ts">
import type { NamedRecord, ProjectRegistryOrg } from '@/api/models'
import { useSession } from '@/stores/session'
const props=defineProps<{ options:NamedRecord[]; disabled?:boolean }>()
const grants=defineModel<ProjectRegistryOrg[]>({required:true})
const session=useSession()
function change(index:number,field:string,value:unknown){
  grants.value=grants.value.map((g,i)=>i===index?{...g,[field]:value}:g)
}
function add(){grants.value=[...grants.value,{registry_id:props.options.length===1?props.options[0]!.id:undefined,namespace:'',base_prefixes:[]}]}
</script>
<template>
  <section class="registry-grants" aria-label="项目可用的镜像仓库">
    <header><h3>可用仓库与组织</h3><el-button :disabled="disabled || !options.length" @click="add">添加授权范围</el-button></header>
    <div v-for="(grant,i) in grants" :key="i" class="grant-row">
      <el-select :model-value="grant.registry_id || undefined" :disabled="disabled" :aria-label="'第 '+(i+1)+' 条仓库'" :placeholder="grant.registry_id===0?'原平台仓库待分配':'选择仓库'" @update:model-value="change(i,'registry_id',$event)">
        <el-option v-if="grant.registry_id && !options.some(o=>o.id===grant.registry_id)" :label="grant.registry_name || '原授权仓库'" :value="grant.registry_id" disabled/>
        <el-option v-for="o in options" :key="o.id" :label="o.name" :value="o.id"/>
      </el-select>
      <el-input :model-value="grant.namespace" :disabled="disabled" :aria-label="'第 '+(i+1)+' 条镜像组织'" placeholder="镜像组织" @update:model-value="change(i,'namespace',$event)"/>
      <el-select multiple filterable allow-create default-first-option :model-value="grant.base_prefixes || []" :disabled="disabled" :aria-label="'第 '+(i+1)+' 条仓库路径前缀'" placeholder="仓库路径前缀（留空为整个组织）" @update:model-value="change(i,'base_prefixes',$event)">
        <el-option v-for="prefix in grant.base_prefixes" :key="prefix" :label="prefix" :value="prefix" />
      </el-select>
      <el-button link type="danger" :disabled="disabled" @click="grants=grants.filter((_,j)=>j!==i)">移除</el-button>
    </div>
    <p v-if="!options.length" class="muted">当前没有可分配的仓库。<RouterLink v-if="session.global('settings.manage')" to="/connections?tab=registry">配置镜像仓库</RouterLink></p>
  </section>
</template>
<style scoped>
.registry-grants{display:grid;gap:12px}.registry-grants header{display:flex;justify-content:space-between;align-items:center}.registry-grants h3,.registry-grants p{margin:0}.grant-row{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) minmax(0,1.35fr) auto;align-items:center;gap:8px}
@media(max-width: 700px){.grant-row{grid-template-columns:1fr 1fr}}
</style>
