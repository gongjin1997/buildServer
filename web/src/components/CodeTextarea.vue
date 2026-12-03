<script setup lang="ts">
import { computed, ref } from 'vue'

// A plain-text editor for configuration files: monospace, line numbers in a gutter that scrolls with the text,
// no wrapping (long property values scroll sideways), Tab inserts two spaces.
const props = withDefaults(defineProps<{ modelValue: string; label: string; disabled?: boolean; readonly?: boolean; minRows?: number }>(), { minRows: 18 })
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const area = ref<HTMLTextAreaElement>(), gutter = ref<HTMLElement>()
const lines = computed(() => Math.max(props.modelValue.split('\n').length, props.minRows))
function sync() {
  if (gutter.value && area.value) gutter.value.scrollTop = area.value.scrollTop
}
function input(event: Event) {
  emit('update:modelValue', (event.target as HTMLTextAreaElement).value)
}
function tab(event: KeyboardEvent) {
  const field = area.value
  if (!field || props.readonly || props.disabled || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return
  event.preventDefault()
  const { selectionStart: start, selectionEnd: end, value } = field
  field.value = value.slice(0, start) + '  ' + value.slice(end)
  field.selectionStart = field.selectionEnd = start + 2
  emit('update:modelValue', field.value)
}
defineExpose({ focus: () => area.value?.focus() })
</script>

<template>
  <div class="code-textarea" :class="{ disabled }">
    <div ref="gutter" class="code-gutter" aria-hidden="true"><span v-for="n in lines" :key="n">{{ n }}</span></div>
    <textarea ref="area" :value="modelValue" :aria-label="label" :disabled="disabled" :readonly="readonly" spellcheck="false" wrap="off"
      autocomplete="off" autocapitalize="off" @input="input" @scroll="sync" @keydown.tab="tab" />
  </div>
</template>

<style scoped>
.code-textarea {
  --code-line: 21px;
  display: flex; min-height: 0; height: 100%; overflow: hidden;
  border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); background: var(--hi-bg-card);
  font: 13px/var(--code-line) var(--hi-font-mono);
}
.code-textarea:focus-within { border-color: var(--el-color-primary); box-shadow: 0 0 0 1px var(--el-color-primary-light-7); }
.code-textarea.disabled { background: var(--hi-bg-soft); }
.code-gutter {
  flex: none; display: flex; flex-direction: column; min-width: 48px; padding: 10px 8px 10px 0; overflow: hidden;
  border-right: 1px solid var(--hi-border-light); background: var(--hi-bg-soft); color: var(--hi-text-3);
  text-align: right; user-select: none; font-variant-numeric: tabular-nums;
}
.code-gutter span { height: var(--code-line); flex: none; }
textarea {
  flex: 1; min-width: 0; margin: 0; padding: 10px 12px; border: 0; outline: 0; resize: none; overflow: auto;
  background: transparent; color: var(--hi-text-1); font: inherit; white-space: pre; tab-size: 2;
}
textarea:disabled { color: var(--hi-text-2); cursor: not-allowed; }
</style>
