<script lang="ts">export type { Field } from '@/domain/forms';</script>
<script setup lang="ts">
import type { Field } from '@/domain/forms'
import type { Row } from '@/api/types'
import { ref, useId } from 'vue'
import type { FormInstance } from 'element-plus'
const props = defineProps<{fields:Field[];modelValue:Row;disabled?:boolean;layout?:'grid'|'rows'}>()
const emit = defineEmits<{'update:modelValue':[Row]; submit:[]}>()
const form=ref<FormInstance>(), prefix=useId()
const set=(key:string,value:any)=>emit('update:modelValue',{...props.modelValue,[key]:value})
function rulesFor(f: Field) {
  if (!f.required) return []
  if (f.type === 'select') return [{ required: true, message: `请选择${f.label}`, trigger: 'change' }]
  if (f.type === 'number' || f.type === 'boolean') return [{ required: true, message: `请填写${f.label}`, trigger: 'change' }]
  return [{ required: true, whitespace: true, message: `请填写${f.label}`, trigger: 'blur' }]
}
defineExpose({ validate: () => form.value?.validate() })
</script>
<template>
  <el-form ref="form" :model="modelValue" :label-position="layout === 'rows' ? 'left' : 'top'" :disabled="disabled" :class="layout === 'rows' ? 'settings-fields' : 'form-grid'" @submit.prevent="emit('submit')">
    <el-form-item v-for="f in fields" :key="f.key" :prop="f.key" :label="f.label" :for="`${prefix}-${f.key}`" :class="{wide:f.wide}" :rules="rulesFor(f)">
      <el-select v-if="f.type==='select'" :id="`${prefix}-${f.key}`" :aria-describedby="f.help ? `${prefix}-${f.key}-help` : undefined" :model-value="modelValue[f.key]" :multiple="f.multiple" :allow-create="f.allowCreate" :default-first-option="f.allowCreate" :disabled="f.disabled" filterable clearable :placeholder="f.placeholder || `请选择${f.label}`" @update:model-value="set(f.key,$event)"><el-option v-for="o in f.options || []" :key="String(o.value)" :value="o.value" :label="o.label" /></el-select>
      <el-switch v-else-if="f.type==='boolean'" :id="`${prefix}-${f.key}`" :aria-describedby="f.help ? `${prefix}-${f.key}-help` : undefined" :model-value="!!modelValue[f.key]" :disabled="f.disabled" @update:model-value="set(f.key,$event)" />
      <el-input-number v-else-if="f.type==='number'" :id="`${prefix}-${f.key}`" :aria-describedby="f.help ? `${prefix}-${f.key}-help` : undefined" :model-value="modelValue[f.key]" :min="f.min" :max="f.max" :disabled="f.disabled" controls-position="right" @update:model-value="set(f.key,$event)" />
      <el-input v-else :id="`${prefix}-${f.key}`" :aria-describedby="f.help ? `${prefix}-${f.key}-help` : undefined" :model-value="modelValue[f.key]" :type="f.type==='textarea'?'textarea':f.type==='password'?'password':'text'" :rows="f.type==='textarea'?6:undefined" :show-password="f.type==='password'" :autocomplete="f.type==='password'?'new-password':'off'" :disabled="f.disabled" :placeholder="f.placeholder || `请输入${f.label}`" @keyup.enter="f.type !== 'textarea' && emit('submit')" @update:model-value="set(f.key,$event)" />
      <p v-if="f.help" :id="`${prefix}-${f.key}-help`" class="field-help">{{ f.help }}</p>
    </el-form-item>
  </el-form>
</template>
