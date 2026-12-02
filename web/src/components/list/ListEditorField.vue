<script setup lang="ts">
import { computed } from 'vue'
import type { EditMode, TableColumn } from '@/components/dataTable'
import type { Row } from './context'

// The built-in editor of a column: one control bound to one property of the row's draft.
const props = defineProps<{
  row: Row
  column: TableColumn
  draft: Record<string, unknown>
  mode: EditMode
  disabled?: boolean
  invalid?: boolean
  describedby?: string
}>()
const editor = computed(() => props.column.editor!)
const prop = computed(() => editor.value.prop ?? props.column.field)
// Each control reads the property as the type it edits and writes back what the user chose.
const read = () => props.draft[prop.value]
const write = (next: unknown) => { props.draft[prop.value] = next }
type Choice = string | number | boolean
const text = computed({ get: () => read() == null ? '' : String(read()), set: write })
const choice = computed({ get: () => read() as Choice | Choice[] | undefined, set: write })
const flag = computed({ get: () => !!read(), set: write })
const amount = computed({ get: () => typeof read() === 'number' ? read() as number : undefined, set: write })
const label = computed(() => {
  const given = editor.value.label
  return typeof given === 'function' ? given(props.row, props.mode) : given || props.column.title
})
const placeholder = computed(() => {
  const given = editor.value.placeholder
  return typeof given === 'function' ? given(props.row, props.draft) : given
})
const options = computed(() => {
  const given = editor.value.options
  return typeof given === 'function' ? given(props.row, props.draft) : given || []
})
const locked = computed(() => props.disabled || !!editor.value.disabled?.(props.row, props.draft))
const state = computed(() => ({ 'aria-invalid': props.invalid || undefined, 'aria-describedby': props.describedby }))
</script>

<template>
  <el-select v-if="editor.type === 'select'" v-model="choice" v-bind="state" :aria-label="label" :placeholder="placeholder || '请选择'"
    :multiple="editor.multiple" :collapse-tags="editor.multiple" :collapse-tags-tooltip="editor.multiple" :filterable="editor.filterable" :disabled="locked">
    <el-option v-for="option in options" :key="String(option.value)" :label="option.label" :value="option.value" :disabled="option.disabled" />
  </el-select>
  <el-switch v-else-if="editor.type === 'switch'" v-model="flag" v-bind="state" :aria-label="label" :disabled="locked"
    :inline-prompt="!!editor.activeText" :active-text="editor.activeText" :inactive-text="editor.inactiveText" />
  <el-input-number v-else-if="editor.type === 'number'" v-model="amount" v-bind="state" :aria-label="label"
    :placeholder="placeholder" :min="editor.min" :max="editor.max" :step="editor.step" :controls="false" :disabled="locked" />
  <el-input v-else v-model="text" v-bind="state" :aria-label="label" :placeholder="placeholder" :disabled="locked"
    :type="editor.type === 'textarea' ? 'textarea' : editor.type === 'password' ? 'password' : 'text'"
    :autosize="editor.type === 'textarea' ? { minRows: 1, maxRows: 6 } : undefined"
    :autocomplete="editor.type === 'password' ? 'new-password' : 'off'" :show-password="editor.type === 'password'" />
</template>
