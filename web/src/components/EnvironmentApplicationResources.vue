<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import EmptyState from './EmptyState.vue'
import EnvironmentApplicationTemplate from './EnvironmentApplicationTemplate.vue'
import WorkloadTemplateLibrary from './WorkloadTemplateLibrary.vue'
import WorkloadTemplateVersionPicker from './WorkloadTemplateVersionPicker.vue'
import WorkloadManifest from './WorkloadManifest.vue'

const props = defineProps<{ environmentId: number; view: 'manifests' | 'templates' }>()
const route = useRoute(), router = useRouter(), session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId)
const catalog = shallowRef<Row>({})
const loadError = shallowRef('')
const loading = shallowRef(false)
const updated = shallowRef(0)
function reload() { updated.value++ }
defineExpose({ reload })
const units = computed<Row[]>(() => catalog.value.units || [])
const apps = computed<Row[]>(() => catalog.value.apps || [])
const unit = computed(() => route.query.unit_id
  ? units.value.find(row => row.id === Number(route.query.unit_id))
  : units.value.find(row => (!route.query.app_id || row.app_id === Number(route.query.app_id)) &&
    (!route.query.project_id || row.project_id === Number(route.query.project_id))))
const app = computed(() => apps.value.find((row) => row.id === Number(route.query.app_id))
  || apps.value.find((row) => row.id === unit.value?.app_id) || apps.value[0])
function unitLabel(row: Row) {
  return [row.project_name, row.app_name, row.name, row.namespace_name].filter(Boolean).join(' / ')
}
function chooseUnit(id: number) {
  const selected = units.value.find(row => row.id === id)
  if (selected) void router.replace({ query: { ...route.query, unit_id: id, app_id: selected.app_id, project_id: selected.project_id } })
}
function chooseApp(id: number) {
  const selected = apps.value.find((row) => row.id === id)
  void router.replace({ query: { ...route.query, app_id: id, project_id: selected?.project_id, unit_id: unit.value?.app_id === id ? unit.value.id : undefined } })
}
watch([base, updated], async ([path], _, onCleanup) => {
  const request = new AbortController()
  onCleanup(() => request.abort())
  loadError.value = ''
  loading.value = true
  try {
    const data = await api.get(path + '/app-bindings', {}, request.signal)
    if (!request.signal.aborted) catalog.value = data
  } catch (reason) {
    if (!request.signal.aborted) loadError.value = errorMessage(reason, '加载环境资源目录失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}, { immediate: true })

const environment = shallowRef<Row>()
const environmentError = shallowRef('')
const environmentBusy = shallowRef(false)
const environmentDraft = ref<{ versionID?: number }>({})
const { clean, dirty } = useDraft(environmentDraft)
const environmentWritable = computed(() => session.global('environment.config'))
const environmentEndpoint = computed(() => base.value + '/workload-template')
watch([environmentEndpoint, () => props.view, updated], async ([path, tab], _, onCleanup) => {
  if (tab !== 'templates') return
  const request = new AbortController()
  onCleanup(() => request.abort())
  environmentError.value = ''
  try {
    const result = await api.get(path, {}, request.signal)
    if (!request.signal.aborted) {
      environment.value = result
      if (!dirty.value) {
        environmentDraft.value = { versionID: result.template_version_id }
        clean()
      }
    }
  } catch (reason) {
    if (!request.signal.aborted) environmentError.value = errorMessage(reason, '加载环境模板失败')
  }
}, { immediate: true })
async function saveEnvironmentTemplate() {
  if (!environment.value || !environmentWritable.value || !dirty.value || environmentBusy.value) return
  environmentBusy.value = true
  environmentError.value = ''
  try {
    const saved = await api.put(environmentEndpoint.value, {
      base_version: environment.value.version, template_version_id: environmentDraft.value.versionID,
    })
    environment.value = saved
    clean()
    reload()
    ElMessage.success('环境工作负载模板已更新')
  } catch (reason) {
    environmentError.value = errorMessage(reason, '保存环境模板失败')
  } finally {
    environmentBusy.value = false
  }
}
</script>

<template>
  <div class="stack" v-loading="loading">
    <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" show-icon>
      <el-button link type="primary" @click="reload">重试</el-button>
    </el-alert>
    <template v-if="view === 'manifests'">
      <section class="hi-card">
        <div class="filter-bar"><strong>部署单元</strong>
          <el-select :model-value="unit?.id" aria-label="预览部署单元" filterable placeholder="选择部署单元" @update:model-value="chooseUnit">
            <el-option v-for="row in units" :key="row.id" :label="unitLabel(row)" :value="row.id" />
          </el-select>
        </div>
      </section>
      <WorkloadManifest v-if="unit" :key="unit.id + '/' + updated" :environment-id="environmentId" :unit="unit" />
      <EmptyState v-else-if="!loading"  :title="route.query.unit_id ? '所选部署单元已失效或无权访问' : '当前范围尚无可预览的部署单元'">
        <RouterLink :to="{ query: { ...route.query, tab: 'bindings', panel: undefined } }">前往资源绑定</RouterLink>
      </EmptyState>
    </template>
    <template v-else>
      <section class="hi-card stack">
        <div class="panel-heading"><h2>环境工作负载模板</h2>
          <span v-if="environment" class="muted">当前模板 {{ environment.template?.name || environment.template?.template_name || '平台默认' }}
            <template v-if="environment.template?.number"> · v{{ environment.template.number }}</template>
          </span>
        </div>
        <el-alert v-if="environmentError" :title="environmentError" type="error" :closable="false" show-icon />
        <div v-if="environmentWritable && environment" class="template-selection">
          <WorkloadTemplateVersionPicker v-model="environmentDraft.versionID" :key="environmentId + '/' + updated"
            :environment-id="environmentId" :template-id="environment.template?.template_id" :disabled="environmentBusy" />
          <el-button type="primary" :disabled="!dirty" :loading="environmentBusy" @click="saveEnvironmentTemplate">保存环境模板</el-button>
        </div>
      </section>
      <section class="hi-card stack">
        <div class="panel-heading"><h2>应用部署模板</h2>
          <div v-if="app" class="filter-bar">
            <el-select :model-value="app.id" aria-label="预览应用模板" filterable placeholder="选择应用" @update:model-value="chooseApp">
              <el-option v-for="row in apps" :key="row.id" :label="row.name" :value="row.id" />
            </el-select>
            <EnvironmentApplicationTemplate v-if="session.scoped('project', app.project_id, 'app.view')"
              :key="app.id" :app-id="app.id" :app-name="app.name" :environment-id="environmentId" :standalone="false" @saved="reload" />
          </div>
        </div>
        <EmptyState v-if="!app && !loading" title="当前环境暂无可见应用" />
      </section>
      <WorkloadTemplateLibrary :environment-id="environmentId" :units="units" @published="reload" />
    </template>
  </div>
</template>
<style scoped>
.filter-bar > .el-select { width: min(100%, 470px); }
.template-selection { display: flex; align-items: start; flex-wrap: wrap; gap: 10px 16px; }
.template-selection .version-picker { flex: 1 1 360px; max-width: 740px; }
</style>
