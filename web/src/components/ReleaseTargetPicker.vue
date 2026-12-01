<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, fetchAll } from '@/api/http'
import type { BuildJob } from '@/api/generated'
import type { ServiceRecord } from '@/api/services'
import { useWorkspaceContext } from '@/composables/useWorkspace'
import { appLabel, errorMessage } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'

type ReleaseScope = Partial<Record<'project_id' | 'app_id' | 'service_id' | 'environment_id' | 'namespace_id', number>>
const props = defineProps<{ scope: ReleaseScope; jobId?: number }>()
const emit = defineEmits<{ close: []; select: [id: number] }>()
const workspace = useWorkspaceContext({ eager: false })
const project = ref<number>(), app = ref<number>(), service = ref<number>()
const loading = ref(true), loadingServices = ref(false), error = ref('')
const rows = ref<ServiceRecord[]>([]), reloadKey = ref(0)
const candidates = computed(() => workspace.data.value.services.filter(unit =>
  unit.permissions?.['service.deploy'] && (!props.scope.environment_id || unit.environment_id === props.scope.environment_id)
    && (!props.scope.namespace_id || unit.namespace_id === props.scope.namespace_id)))
const projects = computed(() => {
  const ids = new Set(candidates.value.map(unit => unit.project_id))
  return workspace.data.value.projects.filter(item => ids.has(item.id))
})
const apps = computed(() => {
  const ids = new Set(candidates.value.filter(unit => unit.project_id === project.value).map(unit => unit.app_id))
  return workspace.data.value.apps.filter(item => ids.has(item.id))
})
function chooseProject(id?: number) {
  project.value = id
  app.value = apps.value.length === 1 ? apps.value[0]!.id : undefined
}
async function initialize() {
  loading.value = true
  error.value = ''
  try {
    await workspace.load(true)
    if (workspace.error.value) throw new Error(workspace.error.value)
    const unit = candidates.value.find(item => item.id === props.scope.service_id)
    let pid = props.scope.project_id ?? unit?.project_id
    let aid = props.scope.app_id ?? unit?.app_id
    if (props.jobId && (!pid || !aid)) {
      const job = await api.get<BuildJob>('/api/jobs/' + props.jobId)
      pid = job.project_id ?? undefined
      aid = job.app_id ?? undefined
    }
    project.value = pid ?? (projects.value.length === 1 ? projects.value[0]!.id : undefined)
    app.value = aid ?? (apps.value.length === 1 ? apps.value[0]!.id : undefined)
    if (props.jobId && !apps.value.some(item => item.id === app.value)) throw new Error('此构建所属应用没有可发布的服务')
    reloadKey.value++
  } catch (reason) { error.value = errorMessage(reason, '读取发布目标失败') }
  finally { loading.value = false }
}
onMounted(initialize)
watch([project, app, reloadKey], async ([pid, aid], _, cleanup) => {
  const controller = new AbortController()
  cleanup(() => controller.abort())
  rows.value = []
  service.value = undefined
  loadingServices.value = false
  if (!pid || !aid || !reloadKey.value) return
  loadingServices.value = true
  error.value = ''
  try {
    const all = await fetchAll<ServiceRecord>('/api/services', {
      project_id: pid, app_id: aid, environment_id: props.scope.environment_id,
      namespace_id: props.scope.namespace_id, order: 'hierarchy',
    }, controller.signal, Infinity)
    if (controller.signal.aborted) return
    rows.value = all.filter(unit => unit.permissions?.['service.deploy'] && unit.lifecycle_mode !== 'draft')
    service.value = rows.value.find(unit => unit.id === props.scope.service_id)?.id
      ?? (rows.value.length === 1 ? rows.value[0]!.id : undefined)
  } catch (reason) {
    if (!controller.signal.aborted) error.value = errorMessage(reason, '读取可发布服务失败')
  } finally { if (!controller.signal.aborted) loadingServices.value = false }
})
</script>
<template>
  <EditorDialog :model-value="true" title="发起发布" presentation="modal" size="small"
    confirm-text="选择版本" :error="error" :confirm-disabled="!service || loading || loadingServices || !!error"
    @update:model-value="!$event && emit('close')" @save="service && emit('select', service)">
    <el-form label-position="top" v-loading="loading">
      <p v-if="jobId">发布构建 #{{ jobId }}</p>
      <el-form-item label="项目" required>
        <el-select :model-value="project" filterable placeholder="选择项目" aria-label="发布项目" :disabled="!!jobId" @update:model-value="chooseProject">
          <el-option v-for="item in projects" :key="item.id" :value="item.id" :label="item.name" />
        </el-select>
      </el-form-item>
      <el-form-item label="应用" required>
        <el-select v-model="app" filterable placeholder="选择应用" aria-label="发布应用" :disabled="!project || !!jobId">
          <el-option v-for="item in apps" :key="item.id" :value="item.id" :label="appLabel(item)" />
        </el-select>
      </el-form-item>
      <el-form-item label="服务" required>
        <el-select v-model="service" filterable placeholder="选择目标服务" aria-label="发布服务" :disabled="!app" :loading="loadingServices">
          <el-option v-for="unit in rows" :key="unit.id" :value="unit.id" :label="[unit.name, unit.environment_name, unit.namespace_name].filter(Boolean).join(' / ')" />
        </el-select>
      </el-form-item>
      <p v-if="!loading && !loadingServices && !error && (!projects.length || app && !rows.length)" class="muted">当前范围没有可发布的服务。</p>
      <el-button v-if="error" link type="primary" @click="initialize">重新读取发布目标</el-button>
    </el-form>
  </EditorDialog>
</template>
