<script setup lang="ts">
import { Close, Search } from '@element-plus/icons-vue'
import type { AppOption, UnitOption } from '@/composables/useEnvironmentUnits'
import type { ConfigFilterKey, SystemConfigView } from '@/domain/systemConfig'
import EnvironmentUnitPicker from './EnvironmentUnitPicker.vue'
import SearchForm from './SearchForm.vue'

// Filter row of a configuration list, as on 基础设施配置项: keyword and status apply as they change. The 部署单元
// panel puts its application and unit pickers first; 敏感配置 can narrow the list to one unit's references.
// Conditions brought by a link follow the row as tags. The page owns the values and applies them to the URL.
defineProps<{
  view: SystemConfigView
  fixedUnit?: number
  showFields: boolean
  appOptions: AppOption[]
  eligibleUnits: UnitOption[]
  unitOptions: UnitOption[]
  unitLoading: boolean
  states: ReadonlyArray<{ value: string; label: string }>
  linked: ReadonlyArray<{ key: ConfigFilterKey; label: string; value: string }>
}>()
const keyword = defineModel<string>('keyword', { required: true })
const state = defineModel<string>('state', { required: true })
const unitDraft = defineModel<number | undefined>('unit')
const appDraft = defineModel<number | undefined>('app')
const emit = defineEmits<{ submit: []; reset: []; changeApp: []; drop: [key: ConfigFilterKey] }>()
</script>

<template>
  <SearchForm label="配置查询条件" :values="[keyword.trim(), state, unitDraft, appDraft]"
    :active="[keyword.trim(), state].filter(Boolean).length + linked.length" @submit="emit('submit')" @reset="emit('reset')">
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
        <el-input id="config-q" v-model="keyword" :prefix-icon="Search" placeholder="搜索配置键、分组或描述" clearable />
      </div>
      <div>
        <label for="config-state">配置状态</label>
        <el-select id="config-state" v-model="state" placeholder="全部状态" clearable>
          <el-option v-for="item in states" :key="item.value" :value="item.value" :label="item.label" />
        </el-select>
      </div>
      <EnvironmentUnitPicker v-if="view === 'sensitive' && !fixedUnit" id="config-unit" :value="unitDraft" :units="unitOptions"
        placeholder="查看整个环境" :loading="unitLoading" @change="unitDraft = $event" />
    </template>
  </SearchForm>
  <div v-if="linked.length && showFields" class="config-linked" role="group" aria-label="链接带入的筛选条件">
    <button v-for="item in linked" :key="item.key" type="button" :aria-label="'移除筛选条件 ' + item.label + '：' + item.value"
      :title="item.label + '：' + item.value" @click="emit('drop', item.key)">
      <span>{{ item.label }}：{{ item.value }}</span><el-icon aria-hidden="true"><Close /></el-icon>
    </button>
  </div>
</template>

<style scoped>
.config-linked { display: flex; flex-wrap: wrap; gap: 6px; width: 100%; }
.config-linked button {
  display: inline-flex; align-items: center; gap: 4px; max-width: 100%; min-height: 24px; padding: 0 8px;
  border: 1px solid var(--el-color-primary-light-7); border-radius: var(--hi-radius-sm); background: var(--el-color-primary-light-9);
  color: var(--el-color-primary); font: inherit; font-size: var(--hi-type-caption); cursor: pointer;
}
.config-linked button > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.config-linked button:hover, .config-linked button:focus-visible { border-color: var(--el-color-primary); }
</style>
