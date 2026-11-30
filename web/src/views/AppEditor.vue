<script setup lang="ts">
import type { AppRecord } from '@/api/models'
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter, onBeforeRouteLeave } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, optionsFor } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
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
import type { BuildApplication } from '@/api/generated'

const route = useRoute(),
  router = useRouter(),
  session = useSession()
const id = Number(route.params.id),
  editing = !!id
const draft = ref<LegacyFields>({
  project_id: Number(route.query.project_id) || undefined,
  organization: '',
  tier_organizations: { dev: '', test: '', prod: '' },
  tier_repositories: { dev: '', test: '', prod: '' },
  default_mode: 'incremental',
  initial_tag: '1.0.0',
  max_layers: 100,
  platform: 'linux/arm64',
  version_increment: 'carry',
  latest_strategy: 'version',
  build_profile: 'erp',
})
const tierList = [
  { key: 'dev', label: '开发' },
  { key: 'test', label: '测试' },
  { key: 'prod', label: '生产' },
] as const
const projectOrgs = ref<LegacyFields[]>([])
function ensureTier(raw?: LegacyFields) {
  return {
    dev: String(raw?.dev || ''),
    test: String(raw?.test || ''),
    prod: String(raw?.prod || ''),
  }
}
function cleanTier(raw?: LegacyFields) {
  const out: Record<string, string> = {}
  for (const { key } of tierList) {
    const val = String(raw?.[key] || '').trim()
    if (val) out[key] = val
  }
  return out
}
// 确认页摘要：开发 org/repo · 测试 org/repo；未单独配置的部分沿用默认值。
function formatTierTargets(values: LegacyFields) {
  const orgs = cleanTier(values.tier_organizations), repos = cleanTier(values.tier_repositories)
  return tierList.filter(({ key }) => orgs[key] || repos[key])
    .map(({ key, label }) => `${label}: ${orgs[key] || values.organization || '默认组织'}/${repos[key] || values.repository || ''}`)
    .join(' · ')
}
function applySuggestedOrg(org: string) {
  draft.value = { ...draft.value, organization: org }
}
watch(() => draft.value.project_id, async (pid) => {
  projectOrgs.value = []
  if (!pid || !session.scoped('project', Number(pid), 'project.view')) return
  try {
    const proj = await api.get<LegacyFields>('/api/projects/' + pid)
    if (draft.value.project_id === pid) projectOrgs.value = proj.registry_orgs || []
  } catch { /* 提示信息可选 */ }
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
function updateWizard(values: LegacyFields) {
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
      editing ? api.get<AppRecord>('/api/apps/' + id, {}, controller.signal) : Promise.resolve(null),
    ])
    if (controller.signal.aborted) return
    projects.value = choices.filter((project) =>
      session.scoped('project', Number(project.value), 'app.manage'),
    )
    if (app) {
      if (!session.scoped('project', app.project_id, 'app.manage'))
        throw Error('当前账号没有此应用的编辑权限')
      draft.value = { ...app, tier_organizations: ensureTier(app.tier_organizations), tier_repositories: ensureTier(app.tier_repositories) }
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
    const data: LegacyFields = Object.fromEntries(
      fields.value.filter((f) => draft.value[f.key] !== undefined).map((f) => [f.key, draft.value[f.key]]),
    )
    data.tier_organizations = cleanTier(draft.value.tier_organizations)
    data.tier_repositories = cleanTier(draft.value.tier_repositories)
    if (!editing && submittedData !== JSON.stringify(data)) {
      submittedData = JSON.stringify(data)
      createKey = requestId()
    }
    const result = editing
      ? await api.put<BuildApplication>('/api/apps/' + id, { ...data, build_config_version: draft.value.build_config_version })
      : await api.post<BuildApplication>('/api/apps', data, { 'Idempotency-Key': createKey })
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
      <section v-if="step === 1" class="tier-orgs-box" aria-label="分环境镜像位置">
        <strong>分环境镜像位置（可选）</strong>
        <div class="tier-grid">
          <span class="tier-head">环境级别</span><span class="tier-head">镜像组织</span><span class="tier-head">仓库路径</span>
          <template v-for="t in tierList" :key="t.key">
            <label :for="'wizard-tier-org-' + t.key">{{ t.label }}</label>
            <el-input :id="'wizard-tier-org-' + t.key" v-model="draft.tier_organizations[t.key]" :placeholder="draft.organization || '默认组织'" :disabled="busy" clearable :aria-label="t.label + '镜像组织'" />
            <el-input v-model="draft.tier_repositories[t.key]" :placeholder="draft.repository || '默认仓库路径'" :disabled="busy" clearable :aria-label="t.label + '仓库路径'" />
          </template>
        </div>
        <div v-if="projectOrgs.length" class="org-suggestions">
          <span class="muted">已授权组织：</span>
          <el-tag v-for="item in projectOrgs" :key="(item.registry_id || 0) + '/' + item.namespace" size="small" effect="plain" class="org-chip" @click="applySuggestedOrg(item.namespace)">
            {{ item.registry_name ? item.registry_name + ' / ' : '' }}{{ item.namespace }}
          </el-tag>
        </div>
      </section>
      <el-alert v-if="step === 1 && repoHasPrefix" type="warning" show-icon :closable="false"
        title="检测到镜像仓库名称包含域名或协议，请仅保留仓库路径。">
        <el-button v-if="suggestedRepo" link type="primary" @click="fixRepositoryPrefix">仅保留仓库名（{{ suggestedRepo }}）</el-button>
      </el-alert>
      <el-descriptions v-if="step === wizardSteps.length - 1" :column="1" border>
        <el-descriptions-item v-for="fact in wizardFacts" :key="fact.label" :label="fact.label">{{ fact.value }}</el-descriptions-item>
        <el-descriptions-item v-if="formatTierTargets(draft)" label="分环境镜像位置">{{ formatTierTargets(draft) }}</el-descriptions-item>
        <el-descriptions-item label="构建配置">ERP Java 镜像</el-descriptions-item>
        <el-descriptions-item label="镜像内制品路径"><code>{{ erpArtifactPath }}</code></el-descriptions-item>
      </el-descriptions>
      <section v-if="step === wizardSteps.length - 1" class="dockerfile-review" aria-label="Dockerfile">
        <h3 class="section-title">Dockerfile</h3>
        <pre class="mono">{{ erpDockerfileRecipe }}</pre>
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
          <section v-if="sections[selected]!.fields.some(f => f.key === 'organization')" class="tier-orgs-box mt-16" aria-label="分环境镜像位置">
            <strong>分环境镜像位置（开发 / 测试 / 生产）</strong>
            <div class="tier-grid">
              <span class="tier-head">环境级别</span><span class="tier-head">镜像组织</span><span class="tier-head">仓库路径</span>
              <template v-for="t in tierList" :key="t.key">
                <label :for="'edit-tier-org-' + t.key">{{ t.label }}</label>
                <el-input :id="'edit-tier-org-' + t.key" v-model="draft.tier_organizations[t.key]" :placeholder="draft.organization || '默认组织'" :disabled="busy" clearable :aria-label="t.label + '镜像组织'" />
                <el-input v-model="draft.tier_repositories[t.key]" :placeholder="draft.repository || '默认仓库路径'" :disabled="busy" clearable :aria-label="t.label + '仓库路径'" />
              </template>
            </div>
            <div v-if="projectOrgs.length" class="org-suggestions">
              <span class="muted">已授权组织：</span>
              <el-tag v-for="item in projectOrgs" :key="(item.registry_id || 0) + '/' + item.namespace" size="small" effect="plain" class="org-chip" @click="applySuggestedOrg(item.namespace)">
                {{ item.registry_name ? item.registry_name + ' / ' : '' }}{{ item.namespace }}
              </el-tag>
              <RouterLink v-if="draft.project_id && session.global('project.manage')" :to="'/projects/' + draft.project_id + '?edit_orgs=1'">管理项目组织授权</RouterLink>
            </div>
            <p v-else-if="draft.project_id && session.global('project.manage')" class="field-help">
              当前项目尚未配置允许的镜像组织。<RouterLink :to="'/projects/' + draft.project_id + '?edit_orgs=1'">前往配置项目镜像组织授权</RouterLink>
            </p>
          </section>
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
.tier-orgs-box {
  display: grid;
  gap: 10px;
  padding: 12px 14px;
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm);
  background: var(--hi-bg-soft);
}
.tier-grid { display: grid; grid-template-columns: 72px minmax(0, 1fr) minmax(0, 1fr); gap: 8px 10px; align-items: center; }
.tier-grid label, .tier-head { font-size: 13px; color: var(--hi-text-2); }
.tier-head { font-size: 12px; }
.org-suggestions { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; font-size: 12px; }
.org-chip { cursor: pointer; }
@media (max-width: 767px) { .tier-grid { grid-template-columns: 1fr; } .tier-head { display: none; } }
</style>
