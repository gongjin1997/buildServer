<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import { useRoute, useRouter, onBeforeRouteLeave } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, optionsFor } from '@/api/http'
import type { Row } from '@/api/types'
import { useDraft } from '@/composables/workflow'
import { entities } from '@/domain/entities'
import { appBuildFields, appEditorFields, appOwnershipFields, editorSections } from '@/domain/editor'
import { validateFields } from '@/domain/forms'
import { erpArtifactPath, erpDockerfileRecipe, extractRepositoryPath, repositoryHasRegistryPrefix, validateRepositoryName } from '@/domain/build'
import { errorMessage } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { useSession } from '@/stores/session'
import { invalidateWorkspace } from '@/stores/workspace'
import Fields from '@/components/Fields.vue'
import SectionNav from '@/components/SectionNav.vue'
import PageHeader from '@/components/PageHeader.vue'
import TaskActions from '@/components/TaskActions.vue'
import TaskWizard from '@/components/TaskWizard.vue'

const route = useRoute(),
  router = useRouter(),
  session = useSession()
const id = Number(route.params.id),
  editing = !!id
const draft = ref<Row>({
  project_id: Number(route.query.project_id) || undefined,
  default_mode: 'incremental',
  initial_tag: '1.0.0',
  max_layers: 100,
  platform: 'linux/arm64',
  version_increment: 'carry',
  latest_strategy: 'version',
  build_profile: 'erp',
})
const { clean } = useDraft(draft)
let repositoryEdited = false
function validRepository(value: string) {
  return !validateRepositoryName(value)
}
const repoHasPrefix = computed(() => repositoryHasRegistryPrefix(String(draft.value.repository || '')))
const suggestedRepo = computed(() => repoHasPrefix.value ? extractRepositoryPath(String(draft.value.repository || '')) : '')
function fixRepositoryPrefix() {
  if (!suggestedRepo.value) return
  repositoryEdited = true
  draft.value = { ...draft.value, repository: suggestedRepo.value }
  if (error.value) error.value = ''
}
function updateWizard(values: Row) {
  if (values.repository !== draft.value.repository) repositoryEdited = true
  if (!repositoryEdited && values.name !== draft.value.name) {
    const slug = String(values.name || '').trim().toLowerCase()
    if (!slug || /^[a-z0-9][a-z0-9._/-]*$/.test(slug)) {
      values.repository = slug
    }
  }
  draft.value = values
}
const projects = ref<Awaited<ReturnType<typeof optionsFor>>>([]),
  busy = ref(false),
  loading = ref(true),
  ready = ref(false),
  error = ref('')
const wizardSteps = ['应用归属', '构建与版本', '确认创建']
const erp = computed(() => !editing || draft.value.build_profile === 'erp')
const fields = computed(() => appEditorFields(entities.apps!.fields, erp.value)
  .map((field) =>
    field.key === 'project_id' ? { ...field, options: projects.value, disabled: editing } :
      field.key === 'repository' && !editing && !validRepository(String(draft.value.repository || ''))
        ? { ...field, help: '请填写有效的镜像仓库名称，使用小写英文字母、数字和连接符。' } : field,
  ),
)
const step = ref(0)
const wizardFields = computed(() => [appOwnershipFields, appBuildFields].map(keys =>
  keys.flatMap(key => fields.value.filter(field => field.key === key))))
const ownerName = computed(() => projects.value.find(row => row.value === draft.value.project_id)?.label)
const wizardFacts = computed(() => wizardFields.value.flat().filter(field => {
  const value = draft.value[field.key]
  return value !== undefined && value !== null && value !== ''
}).map(field => ({
  label: field.label,
  value: field.key === 'project_id' ? ownerName.value : (field.options?.find(row => row.value === draft.value[field.key])?.label ?? draft.value[field.key]),
})))
const sections = computed(() => editorSections('apps', fields.value))
const selected = ref(0)
let createKey: string
let submittedData = ''
let loadController: AbortController | undefined
onScopeDispose(() => loadController?.abort())
async function load() {
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  loading.value = true
  error.value = ''
  try {
    const [choices, app] = await Promise.all([
      optionsFor('/api/projects', controller.signal),
      editing ? api.get('/api/apps/' + id, {}, controller.signal) : Promise.resolve(null),
    ])
    if (controller.signal.aborted) return
    projects.value = choices.filter((project) =>
      session.scoped('project', Number(project.value), 'app.manage'),
    )
    if (app) {
      if (!session.scoped('project', app.project_id, 'app.manage'))
        throw Error('当前账号没有此应用的编辑权限')
      draft.value = { ...app }
    } else if (!projects.value.some(project => project.value === draft.value.project_id)) {
      draft.value.project_id = undefined
    }
    clean()
    ready.value = true
  } catch (e) {
    if (!controller.signal.aborted) error.value = errorMessage(e, '加载失败')
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
const sectionLinks = computed(() => sections.value.map((section, key) => ({ key, title: section.title })))
onMounted(load)
onBeforeRouteLeave(() => !busy.value)
function cancel() {
  return router.push(editing ? '/apps/' + id : { path: '/products', query: route.query })
}
function previous(index: number) {
  step.value = index
  error.value = ''
}
async function next() {
  if (!ready.value || busy.value) return
  error.value = ''
  if (step.value === wizardSteps.length - 1) {
    await save()
    return
  }
  error.value = validateFields(wizardFields.value[step.value] || [], draft.value)
  if (step.value === 1 && !error.value) {
    error.value = validateRepositoryName(String(draft.value.repository || ''))
  }
  if (!error.value) step.value++
}
async function save() {
  if (!ready.value || busy.value) return
  const fieldError = validateFields(fields.value, draft.value)
  const repoError = validateRepositoryName(String(draft.value.repository || ''))
  const invalid = fieldError || repoError
  if (invalid) {
    selected.value = Math.max(
      0,
      sections.value.findIndex((s) => !!validateFields(s.fields, draft.value) || (!!repoError && s.fields.some(f => f.key === 'repository'))),
    )
    error.value = invalid
    return
  }
  busy.value = true
  error.value = ''
  try {
    const data = Object.fromEntries(
      fields.value.filter((f) => draft.value[f.key] !== undefined).map((f) => [f.key, draft.value[f.key]]),
    )
    if (!editing && submittedData !== JSON.stringify(data)) {
      submittedData = JSON.stringify(data)
      createKey = requestId()
    }
    const result = editing
      ? await api.put('/api/apps/' + id, { ...data, build_config_version: draft.value.build_config_version })
      : await api.post('/api/apps', data, { 'Idempotency-Key': createKey })
    clean()
    invalidateWorkspace()
    busy.value = false
    ElMessage.success(editing ? '应用已保存' : '应用已创建')
    await router.replace('/apps/' + (editing ? id : result.id))
  } catch (e) {
    error.value = errorMessage(e, '应用保存失败')
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <div v-if="ready && !editing" class="stack task-page">
    <TaskWizard title="新增应用" :steps="wizardSteps" :step="step" :busy="busy"
      :confirm-text="step === wizardSteps.length - 1 ? '确认创建' : '下一步'"
      :disabled="!projects.length" @previous="previous" @submit="next" @cancel="cancel">
      <el-alert v-if="error || !projects.length" :title="error || '当前账号没有可创建应用的项目'" type="error" show-icon :closable="false" />
      <Fields v-if="step < wizardSteps.length - 1" :model-value="draft" @update:model-value="updateWizard" :fields="wizardFields[step] || []" :disabled="busy" />
      <el-alert v-if="step === 1 && repoHasPrefix" type="warning" show-icon :closable="false"
        title="检测到镜像仓库名称包含域名或协议，构建目标已提供仓库域名和组织，请仅保留仓库路径。">
        <el-button v-if="suggestedRepo" link type="primary" @click="fixRepositoryPrefix">仅保留仓库名（{{ suggestedRepo }}）</el-button>
      </el-alert>
      <p v-if="step === 1" class="field-help">ERP 构建接收一个 JAR，基础镜像由构建环境提供。</p>
      <el-descriptions v-if="step === wizardSteps.length - 1" :column="1" border>
        <el-descriptions-item v-for="fact in wizardFacts" :key="fact.label" :label="fact.label">{{ fact.value }}</el-descriptions-item>
        <el-descriptions-item label="构建配置">ERP Java 镜像</el-descriptions-item>
        <el-descriptions-item label="镜像内制品路径"><code>{{ erpArtifactPath }}</code></el-descriptions-item>
      </el-descriptions>
      <section v-if="step === wizardSteps.length - 1" class="dockerfile-review" aria-label="Dockerfile">
        <h3 class="section-title">Dockerfile</h3>
        <pre class="mono">{{ erpDockerfileRecipe }}</pre>
        <p class="field-help">实际基线摘要和 JAR 文件名在构建预览时确定。</p>
      </section>
    </TaskWizard>
  </div>
  <div v-else class="stack" :class="{ 'collection-page': !ready }" v-loading="loading">
    <PageHeader :title="editing ? '编辑应用' : '新增应用'" />
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false"
      ><el-button v-if="!ready" link @click="load">重试</el-button></el-alert
    >
    <div v-if="ready" class="settings-layout">
      <h2 v-if="editing && draft.name" class="editor-object">{{ draft.name }}</h2>
      <SectionNav label="应用编辑分区" :items="sectionLinks" :selected="selected" @select="selected = $event" />
      <div class="stack settings-form">
        <section v-if="sections[selected]" class="hi-card" :aria-label="sections[selected]!.title">
          <Fields v-model="draft" :fields="sections[selected]!.fields" :disabled="busy" />
          <el-alert v-if="repoHasPrefix && sections[selected]!.fields.some(f => f.key === 'repository')" type="warning" show-icon :closable="false" class="mt-16"
            title="镜像仓库名称不应包含仓库域名或协议，请仅保留组织内仓库路径。">
            <el-button v-if="suggestedRepo" link type="primary" @click="fixRepositoryPrefix">仅保留仓库名（{{ suggestedRepo }}）</el-button>
          </el-alert>
        </section>
        <TaskActions :busy="busy" confirm-text="保存应用" @submit="save" @cancel="cancel" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.dockerfile-review pre {
  margin: 8px 0 0;
  padding: 12px;
  background: var(--hi-bg-soft);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm);
  overflow-x: auto;
}
</style>
