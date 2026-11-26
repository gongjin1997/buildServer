<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter, onBeforeRouteLeave } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, optionsFor } from '@/api/http'
import type { Row } from '@/api/types'
import { useDraft } from '@/composables/workflow'
import { entities } from '@/domain/entities'
import { appBuildFields, appEditorFields, appOwnershipFields, editorSections } from '@/domain/editor'
import { validateFields } from '@/domain/forms'
import { erpArtifactPath, erpDockerfileRecipe } from '@/domain/build'
import { requestId } from '@/domain/request-id'
import { useSession } from '@/stores/session'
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
const repositoryPart = /^[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*$/
function validRepository(value: string) {
  return value.length <= 255 && value.split('/').every(part => repositoryPart.test(part))
}
function updateWizard(values: Row) {
  if (values.repository !== draft.value.repository) repositoryEdited = true
  if (!repositoryEdited && values.name !== draft.value.name) {
    values.repository = String(values.name || '').trim().replace(/[A-Z]/g, letter => letter.toLowerCase())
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
      field.key === 'repository' && !editing && draft.value.repository && !validRepository(draft.value.repository)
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
async function load() {
  loading.value = true
  error.value = ''
  try {
    const [choices, app] = await Promise.all([
      optionsFor('/api/projects'),
      editing ? api.get('/api/apps/' + id) : Promise.resolve(null),
    ])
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
    error.value = String(e)
  } finally {
    loading.value = false
  }
}
const sectionLinks = computed(() => sections.value.map((section, key) => ({ key, title: section.title })))
onMounted(load)
onBeforeRouteLeave(() => !busy.value)
function cancel() {
  return router.push(editing ? '/apps/' + id : { path: '/apps', query: route.query })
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
    if (!validRepository(String(draft.value.repository || '').trim())) {
      error.value = '镜像仓库名称须为小写字母、数字和有效的连接符'
    }
  }
  if (!error.value) step.value++
}
async function save() {
  if (!ready.value || busy.value) return
  const invalid = validateFields(fields.value, draft.value)
  if (invalid) {
    selected.value = Math.max(
      0,
      sections.value.findIndex((s) => !!validateFields(s.fields, draft.value)),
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
    busy.value = false
    ElMessage.success(editing ? '应用已保存' : '应用已创建')
    await router.replace('/apps/' + (editing ? id : result.id))
  } catch (e) {
    error.value = e instanceof Error ? e.message : '应用保存失败'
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
