<script setup lang="ts">
import { Search } from '@element-plus/icons-vue'
import type { AppOption, UnitOption } from '@/composables/useEnvironmentUnits'
import { configCategories, configStateChoices, type ConfigFilterKey, type SystemConfigView } from '@/domain/systemConfig'
import EnvironmentUnitPicker from './EnvironmentUnitPicker.vue'
import SearchForm from './SearchForm.vue'

// Search form of the configuration list. The page owns the drafts and applies them to the URL.
defineProps<{
  view: SystemConfigView
  fixedUnit?: number
  expandable: boolean
  appliedAdvanced: number
  filledAdvanced: number
  showFields: boolean
  appOptions: AppOption[]
  eligibleUnits: UnitOption[]
  unitOptions: UnitOption[]
  unitLoading: boolean
  kinds: { value: string; label: string }[]
  textFilters: ReadonlyArray<{ key: ConfigFilterKey; label: string }>
}>()
const filters = defineModel<Partial<Record<ConfigFilterKey, string>>>('filters', { required: true })
const unitDraft = defineModel<number | undefined>('unit')
const appDraft = defineModel<number | undefined>('app')
const emit = defineEmits<{ submit: []; reset: []; changeApp: [] }>()
</script>

<template>
  <SearchForm label="配置查询条件" :expandable="expandable" :applied-advanced="appliedAdvanced" :filled-advanced="filledAdvanced"
    :values="[filters, unitDraft, appDraft]" :active="Object.values(filters).filter(value => !!String(value ?? '').trim()).length"
    @submit="emit('submit')" @reset="emit('reset')" v-slot="{ expanded }">
    <div v-if="view === 'unit' && !fixedUnit">
      <label for="config-app">应用</label>
      <el-select id="config-app" v-model="appDraft" placeholder="全部应用" clearable filterable :loading="unitLoading" @change="emit('changeApp')">
        <el-option v-for="app in appOptions" :key="app.value" :value="app.value" :label="app.label" />
      </el-select>
    </div>
    <EnvironmentUnitPicker v-if="view === 'unit' && !fixedUnit" id="config-unit" :value="unitDraft" :units="eligibleUnits"
      placeholder="选择部署单元" :loading="unitLoading" @change="unitDraft = $event" />
    <template v-if="showFields">
      <div class="search-keyword">
        <label for="config-q">关键词</label>
        <el-input id="config-q" v-model="filters.q" :prefix-icon="Search" placeholder="搜索配置键、分组或描述" clearable />
      </div>
      <div v-if="view === 'sensitive' || expanded">
        <label for="config-kind">类型</label>
        <el-select id="config-kind" v-model="filters.kind" placeholder="全部类型" clearable>
          <el-option v-for="item in kinds" :key="item.value" :value="item.value" :label="item.label" />
        </el-select>
      </div>
      <EnvironmentUnitPicker v-if="view === 'sensitive' && !fixedUnit" id="config-unit" :value="unitDraft" :units="unitOptions"
        placeholder="查看整个环境" :loading="unitLoading" @change="unitDraft = $event" />
      <div v-if="view === 'global' || expanded && (view === 'unit' || filters.category)" data-secondary :data-active="!!filters.category">
        <label for="config-category">配置分类</label>
        <el-select id="config-category" v-model="filters.category" placeholder="全部分类" clearable>
          <el-option v-for="item in configCategories" :key="item.value" :value="item.value" :label="item.label" />
        </el-select>
      </div>
      <div v-if="view === 'global' || expanded" data-secondary :data-active="!!filters.state">
        <label for="config-state">配置状态</label>
        <el-select id="config-state" v-model="filters.state" placeholder="全部状态" clearable>
          <el-option v-for="state in configStateChoices" :key="state.value" :value="state.value" :label="state.label" />
        </el-select>
      </div>
      <template v-if="expanded">
        <div v-for="field in textFilters" :key="field.key">
          <label :for="'config-' + field.key">{{ field.label }}</label>
          <el-input :id="'config-' + field.key" v-model="filters[field.key]" :placeholder="'按' + field.label + '筛选'" clearable />
        </div>
      </template>
    </template>
  </SearchForm>
</template>
