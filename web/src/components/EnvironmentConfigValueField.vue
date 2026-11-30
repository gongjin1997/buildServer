<script setup lang="ts">
import { computed } from 'vue'
import { ElFormItem } from 'element-plus'
import type { ValueChoice } from '@/domain/systemConfig'

const props = defineProps<{
  choices?: ValueChoice[]
  type?: string
  file?: boolean
  secret?: boolean
  label?: string
  placeholder?: string
  inline?: boolean
  disabled?: boolean
}>()
const value = defineModel<string | number | boolean>()
const labelText = computed(() => props.label || (props.secret ? '新敏感值' : '配置值'))
const inlineTextarea = computed(() => props.inline && !props.secret)
const textValue = computed(() => {
  if (typeof value.value === 'boolean') return String(value.value)
  return inlineTextarea.value && typeof value.value === 'string' ? value.value.replace(/\r\n?/g, '\n') : value.value
})
function updateText(text: string) {
  if (inlineTextarea.value && typeof value.value === 'string') {
    if (text === textValue.value) return
    // Native textareas normalize line endings. Preserve the original convention when editing.
    const endings = value.value.match(/\r\n?|\n/g)
    if (endings?.[0] && endings.every(ending => ending === endings[0])) text = text.replace(/\n/g, endings[0])
  }
  value.value = text
}
</script>

<template>
  <component :is="inline ? 'div' : ElFormItem" :label="inline ? undefined : labelText" :class="{ 'inline-value': inline }">
    <el-select v-if="choices?.length" v-model="value" :aria-label="label || '配置值'" :placeholder="placeholder || '选择配置值'" :disabled="disabled">
      <el-option v-for="choice in choices" :key="choice.value" :value="choice.value" :label="choice.label" />
    </el-select>
    <el-select v-else-if="type === 'boolean'" v-model="value" :aria-label="label || '配置值'" :placeholder="placeholder || '选择配置值'" :disabled="disabled">
      <el-option value="true" label="是" />
      <el-option value="false" label="否" />
    </el-select>
    <el-input
      v-else
      :model-value="textValue"
      :aria-label="labelText"
      :type="secret ? 'password' : file || inlineTextarea ? 'textarea' : 'text'"
      :autocomplete="secret ? 'new-password' : 'off'"
      :rows="inlineTextarea ? 1 : file ? 5 : undefined"
      :wrap="inlineTextarea ? 'off' : undefined"
      :resize="inlineTextarea ? 'none' : undefined"
      :disabled="disabled"
      :inputmode="type && ['integer', 'positive', 'seconds'].includes(type) ? 'numeric' : undefined"
      :placeholder="placeholder || (type === 'quantity' ? '例如 500m 或 256Mi' : undefined)"
      @update:model-value="updateText"
    />
    <slot />
  </component>
</template>

<style scoped>
.inline-value { flex: 1 1 0; min-width: 0; }
.inline-value :deep(.el-textarea__inner) {
  height: 32px;
  line-height: 22px;
  overflow: auto;
  scrollbar-width: none;
}
</style>
