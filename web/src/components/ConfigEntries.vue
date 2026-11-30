<script setup lang="ts">
import { computed, ref } from 'vue'
import type { EditableEntry } from '@/domain/configuration'
import Fields from './Fields.vue'
const props=defineProps<{modelValue:EditableEntry[];kind:string;disabled?:boolean}>(),emit=defineEmits<{'update:modelValue':[EditableEntry[]]}>()
const secret=computed(()=>props.kind.startsWith('secret'))
const revealed = ref<Record<number, boolean>>({})
const byteLength = (value: unknown) => new TextEncoder().encode(String(value ?? '')).length
function change(i:number,value:EditableEntry){emit('update:modelValue',props.modelValue.map((e,n)=>n===i?value:e))}
function remove(i:number){
  const next: Record<number, boolean> = {}
  for (const [k, v] of Object.entries(revealed.value)) {
    const idx = Number(k)
    if (idx < i) next[idx] = v
    else if (idx > i) next[idx - 1] = v
  }
  revealed.value = next
  emit('update:modelValue',props.modelValue.filter((_,n)=>n!==i))
}
</script>
<template><div class="stack"><div v-for="(entry,index) in modelValue" :key="index" class="entry">
  <div class="panel-heading"><b>条目 {{index+1}}</b><div class="action-group"><el-button v-if="kind==='secret_files' && (!entry._mode || entry._mode==='value')" link type="primary" @click="revealed[index]=!revealed[index]">{{ revealed[index] ? '收起内容' : '编辑内容' }}</el-button><el-button v-if="!disabled" link type="danger" @click="remove(index)">移除</el-button></div></div>
  <Fields :model-value="entry" :disabled="disabled" @update:model-value="change(index,$event)" :fields="[{key:'key',label:kind.includes('files')?'文件名':'配置键',required:true},{key:'description',label:'说明'}]"/>
  <el-select v-if="secret" :model-value="entry._mode||'value'" class="w-full mb-12" :disabled="disabled" aria-label="敏感内容处理方式" @update:model-value="change(index,{...entry,_mode:$event})"><el-option v-for="o in [{value:'value',label:'输入新内容'},{value:'empty',label:'明确空值'},{value:'keep',label:'保留原内容'},{value:'certificate',label:'引用证书版本'},{value:'placeholder',label:'暂留占位键'}]" :key="o.value" :value="o.value" :label="o.label"/></el-select>
  <Fields v-if="entry._mode==='certificate'" :model-value="entry" :disabled="disabled" @update:model-value="change(index,$event)" :fields="[{key:'certificate_id',label:'证书编号',type:'number',min:1},{key:'certificate_version',label:'固定版本',type:'number',min:1}]"/>
  <el-input v-else-if="kind==='secret_env' && (!entry._mode || entry._mode==='value')" :model-value="entry.value" type="password" show-password autocomplete="new-password" :disabled="disabled" aria-label="配置值" placeholder="输入敏感配置值（保留空格）" @update:model-value="change(index,{...entry,value:$event})"/>
  <p v-else-if="kind==='secret_files' && (!entry._mode || entry._mode==='value') && !revealed[index]" class="muted secret-summary">{{ String(entry.value ?? '') ? '已填写 ' + byteLength(entry.value) + ' 字节，点击“编辑内容”查看或修改' : '尚未填写内容，点击“编辑内容”输入' }}</p>
  <el-input v-else-if="!secret || !entry._mode || entry._mode==='value'" :model-value="entry.value" type="textarea" :disabled="disabled" :rows="kind.includes('files')?6:2" aria-label="配置值" placeholder="保留空格与换行，允许空字符串" @update:model-value="change(index,{...entry,value:$event})"/>
  <p v-else class="muted">{{entry._mode==='keep'?'沿用原密文与引用。':entry._mode==='empty'?'保存明确的空内容。':'发布前需要补齐实际内容。'}}</p>
</div><el-button v-if="!disabled" class="self-start" @click="revealed[modelValue.length]=true;emit('update:modelValue',[...modelValue,{key:'',value:'',_mode:'value'}])">添加条目</el-button></div></template>
<style scoped>
/* Secret file content is not rendered at all until the user chooses to edit it (OLD-FE-16). */
.secret-summary { margin: 0; }
</style>
