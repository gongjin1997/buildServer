<script setup lang="ts">
import type { EnvironmentTemplateSelection } from '@/api/generated'
import type { EnvironmentUnitCatalog } from '@/api/models'
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import EmptyState from './EmptyState.vue'
import EnvironmentApplicationTemplate from './EnvironmentApplicationTemplate.vue'
import WorkloadTemplateLibrary from './WorkloadTemplateLibrary.vue'
import WorkloadTemplateVersionPicker from './WorkloadTemplateVersionPicker.vue'

// Templates an environment applies to its units: the environment workload template and each application's
// deployment template. A unit's own objects are previewed on the unit's page.
const props = defineProps<{ environmentId: number }>()
const route = useRoute(), router = useRouter(), session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId)
const catalog = shallowRef<EnvironmentUnitCatalog>()
const loadError = shallowRef('')
const loading = shallowRef(false)
const updated = shallowRef(0)
function reload() { updated.value++ }
defineExpose({ reload })
const units = computed(() => catalog.value?.units || [])
const apps = computed(() => catalog.value?.apps || [])
const app = computed(() => apps.value.find((row) => row.id === Number(route.query.app_id)) || apps.value[0])
function chooseApp(id: number) {
  const selected = apps.value.find((row) => row.id === id)
  void router.replace({ query: { ...route.query, app_id: id, project_id: selected?.project_id, unit_id: undefined } })
}
watch([base, updated], async ([path], _, onCleanup) => {
  const request = new AbortController()
  onCleanup(() => request.abort())
  loadError.value = ''
  loading.value = true
  try {
    const data = await api.get<EnvironmentUnitCatalog>(path + '/app-bindings', {}, request.signal)
    if (!request.signal.aborted) catalog.value = data
  } catch (reason) {
    if (!request.signal.aborted) loadError.value = errorMessage(reason, '加载环境资源目录失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}, { immediate: true })

type TemplateSelection = Omit<EnvironmentTemplateSelection, 'template'> & {
  template?: { name?: string; template_name?: string; number?: number; template_id?: number } | null
}
const environment = shallowRef<TemplateSelection>()
const environmentError = shallowRef('')
const environmentBusy = shallowRef(false)
const environmentDraft = ref<{ versionID?: number }>({})
const { clean, dirty } = useDraft(environmentDraft)
const environmentWritable = computed(() => session.environment(props.environmentId, 'environment.config'))
const environmentEndpoint = computed(() => base.value + '/workload-template')
watch([environmentEndpoint, updated], async ([path], _, onCleanup) => {
  const request = new AbortController()
  onCleanup(() => request.abort())
  environmentError.value = ''
  try {
    const result = await api.get<TemplateSelection>(path, {}, request.signal)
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
    const saved = await api.put<TemplateSelection>(environmentEndpoint.value, {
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
  </div>
</template>
<style scoped>
.filter-bar > .el-select { width: min(100%, 470px); }
.template-selection { display: flex; align-items: start; flex-wrap: wrap; gap: 10px 16px; }
.template-selection .version-picker { flex: 1 1 360px; max-width: 740px; }
</style>
