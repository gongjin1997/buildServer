<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import ListSearch from './ListSearch.vue'
import { contextOptions, useWorkspaceContext } from '@/composables/useWorkspace'
import { appLabel, formatValue } from '@/domain/format'

const props = withDefaults(defineProps<{
  fields?: string[]
  statuses?: string[]
  pinnedFields?: string[]
  extraFilters?: { key: string; title: string; options: { value: string; label: string }[] }[]
  search?: boolean
  placeholder?: string
}>(), {
  fields: () => ['project_id', 'environment_id', 'app_id', 'service_id'],
  statuses: () => [], pinnedFields: () => [], extraFilters: () => [], search: true, placeholder: '名称、版本或操作人',
})
const route = useRoute(), router = useRouter(), context = useWorkspaceContext()
const query = ref('')
const draft = ref<Record<string, string | undefined>>({})
const definitions = [
  { key: 'project_id', title: '项目', source: 'projects' },
  { key: 'environment_id', title: '环境', source: 'environments' },
  { key: 'app_id', title: '应用', source: 'apps' },
  { key: 'namespace_id', title: '命名空间', source: 'namespaces' },
  { key: 'service_id', title: '服务', source: 'services' },
] as const
const orderedFields = computed(() => props.fields.flatMap(key => definitions.filter(field => field.key === key)))
const keys = computed(() => [...props.fields, ...props.extraFilters.map(f => f.key), ...(props.statuses.length ? ['status'] : [])])
const choices = computed(() => contextOptions(context.data.value, { ...route.query, ...draft.value }))
const advanced = computed(() => props.fields.some(key => !props.pinnedFields.includes(key)) || props.statuses.length)
const advancedKeys = computed(() => [...props.fields.filter(key => !props.pinnedFields.includes(key)), ...(props.statuses.length ? ['status'] : [])])
const activeAdvanced = computed(() => advancedKeys.value.filter(key => route.query[key]).length)
const filledAdvanced = computed(() => advancedKeys.value.filter(key => draft.value[key]).length)
watch(() => [route.fullPath, keys.value], () => {
  query.value = String(route.query.q || '')
  draft.value = Object.fromEntries(keys.value.map(key => [key, String(route.query[key] || '') || undefined]))
}, { immediate: true })
function choose(key: string, value?: number | string) {
  draft.value[key] = value ? String(value) : undefined
  const available = contextOptions(context.data.value, { ...route.query, ...draft.value })
  const dependents = key === 'project_id' || key === 'environment_id' ? ['app_id','namespace_id','service_id'] :
    key === 'app_id' || key === 'namespace_id' ? ['service_id'] : []
  for (const field of definitions) {
    if (dependents.includes(field.key) && keys.value.includes(field.key) && !available[field.source].some(row => row.id === Number(draft.value[field.key]))) {
      draft.value[field.key] = undefined
    }
  }
}
function submit(reset = false) {
  if (reset) { draft.value = {}; query.value = '' }
  const next: LocationQueryRaw = { ...route.query }
  for (const key of keys.value) next[key] = draft.value[key] || undefined
  if (props.search) next.q = query.value.trim() || undefined
  delete next.page
  void router.replace({ query: next })
}
</script>
<template>
  <div class="workspace-filters">
    <el-alert v-if="context.error.value" :title="context.error.value" type="error" :closable="false">
      <el-button link @click="context.load(true)">重试筛选项</el-button>
    </el-alert>
    <ListSearch v-model="query" label="搜索关键词" :placeholder="placeholder" :keyword="search"
      :expandable="search && !!advanced" :applied-advanced="activeAdvanced" :filled-advanced="filledAdvanced" @submit="submit()" @reset="submit(true)" v-slot="{ expanded }">
      <template v-for="field in orderedFields" :key="field.key">
        <label v-if="!search || expanded || pinnedFields.includes(field.key)">
          <span>{{ field.title }}</span>
          <el-select :model-value="Number(draft[field.key]) || undefined" :placeholder="'全部' + field.title"
            :aria-label="'筛选' + field.title" filterable clearable :loading="context.loading.value"
            @update:model-value="choose(field.key, $event)">
            <el-option v-for="row in choices[field.source]" :key="row.id" :value="row.id"
              :label="field.key === 'namespace_id' && 'cluster_name' in row ? row.cluster_name + ' / ' + row.name : field.key === 'app_id' ? appLabel(row) : row.name" />
          </el-select>
        </label>
      </template>
      <label v-if="statuses.length && (expanded || !search)">
        <span>状态</span>
        <el-select v-model="draft.status" aria-label="筛选状态" placeholder="全部状态" clearable>
          <el-option v-for="status in statuses" :key="status" :value="status" :label="formatValue('status', status)" />
        </el-select>
      </label>
      <label v-for="filter in extraFilters" :key="filter.key">
        <span>{{ filter.title }}</span>
        <el-select v-model="draft[filter.key]" :aria-label="'筛选' + filter.title" :placeholder="'全部' + filter.title" clearable>
          <el-option v-for="option in filter.options" :key="option.value" v-bind="option" />
        </el-select>
      </label>
    </ListSearch>
  </div>
</template>
<style scoped>
.workspace-filters { width: 100%; min-width: 0; }
.workspace-filters > .el-alert { margin-bottom: 10px; }
</style>
