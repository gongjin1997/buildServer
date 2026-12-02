<script setup lang="ts">
import { Search } from '@element-plus/icons-vue'
import SearchForm from './SearchForm.vue'

const term = defineModel<string>({ required: true })
const props = withDefaults(defineProps<{
  label: string; placeholder?: string; keyword?: boolean; expandable?: boolean; appliedAdvanced?: number; filledAdvanced?: number
  /** Apply the keyword (and `values`) as they change instead of through 查询. */
  instant?: boolean; values?: unknown; active?: number
}>(), { keyword: true })
const emit = defineEmits<{ submit: [term: string]; reset: [] }>()
function reset() {
  term.value = ''
  emit('reset')
}
</script>

<template>
  <SearchForm :label="label" :expandable="expandable" :applied-advanced="appliedAdvanced" :filled-advanced="filledAdvanced"
    :inline="props.instant || undefined" :values="props.instant ? [term.trim(), props.values] : undefined"
    :active="props.instant ? (props.active ?? 0) + (term.trim() ? 1 : 0) : undefined"
    @submit="emit('submit', term.trim())" @reset="reset" v-slot="{ expanded }">
    <label v-if="keyword" class="search-keyword">
      <span class="keyword-label">关键词</span>
      <el-input v-model="term" :aria-label="label" :placeholder="placeholder" :prefix-icon="Search" clearable />
    </label>
    <slot :expanded="expanded" />
  </SearchForm>
</template>
