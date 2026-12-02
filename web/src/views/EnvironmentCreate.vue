<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRouter, useRoute, onBeforeRouteLeave } from 'vue-router'
import { ElMessage as message } from 'element-plus'
import { useSession } from '@/stores/session'
import { api, optionsFor } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { configDeliveryLabel, defaultERPBaseImage, descriptionField, environmentExtendedFields, editableEnvironmentFields, platformName } from '@/domain/environment'
import { errorMessage, formatValue } from '@/domain/format'
import { validateFields } from '@/domain/forms'
import { requestId } from '@/domain/request-id'
import { useDraft } from '@/composables/workflow'
import { useWorkspaceStore } from '@/stores/workspace'
import Fields from '@/components/Fields.vue'
import EnvironmentRequirements from '@/components/EnvironmentRequirements.vue'
import TaskWizard from '@/components/TaskWizard.vue'
import ERPBaseImageFields from '@/components/ERPBaseImageFields.vue'
import type { Environment } from '@/api/generated'
const router = useRouter(),
  route = useRoute()
const draft = ref<LegacyFields>({
  tier: 'test', platform: 'cce', arch: 'arm64',
  erp_base_image: defaultERPBaseImage, selections: {},
})
const step = ref(0),
  busy = ref(false),
  error = ref(''),
  plan = ref<LegacyFields | null>(null)
const presets = ref<Awaited<ReturnType<typeof optionsFor>>>([])
const session = useSession()
const { clean } = useDraft(draft)
let createKey = ''
let submittedPayload = ''
let loadController: AbortController | undefined
onScopeDispose(() => loadController?.abort())
const destinationQuery = computed(() => {
  const { env_q, env_tier, env_sort, ...scope } = route.query
  return route.query.tab ? scope : {}
})
const steps = ['基本信息', '资源要求', '配置预置', '确认']
const basicFields = computed(() => [
  { key: 'code', label: '环境编码', required: true, placeholder: '例如 sit15，创建后不可修改' },
  ...editableEnvironmentFields(session.environment(undefined, 'environment.config', 'prod')),
  ...environmentExtendedFields,
  { key: 'preset_id', label: '环境预置', type: 'select' as const, options: presets.value, placeholder: '不套用预置' },
  descriptionField,
])
// The first step is laid out in three groups; validation still covers every field.
const fieldGroups = computed(() => {
  const pick = (...keys: string[]) => keys.flatMap(key => basicFields.value.filter(field => field.key === key))
  return [
    { key: 'identity', title: '环境标识', hint: '名称与级别决定审批规则和镜像组织映射', fields: pick('code', 'name', 'tier', 'description') },
    { key: 'runtime', title: '运行环境', hint: '对应 XAC 的架构、切片与 docker_env，用于部署单元命名和路径', fields: pick('arch', 'region', 'slice', 'docker_env') },
    { key: 'preset', title: '镜像与预置', hint: '构建 ERP 镜像使用的基础镜像，以及创建时套用的环境预置', fields: pick('preset_id') },
  ]
})
const selectedPresetLabel = computed(() => presets.value.find(p => p.value === draft.value.preset_id)?.label)
const missingLabels = computed(() =>
  (plan.value?.readiness?.items || [])
    .filter((r: LegacyFields) => plan.value?.missing?.includes(r.key))
    .map((r: LegacyFields) => r.label)
    .join('、'),
)
onMounted(async () => {
  loadController = new AbortController()
  try {
    const items = await optionsFor('/api/presets', loadController.signal)
    if (!loadController.signal.aborted) presets.value = items
  } catch (e) {
    if (!loadController.signal.aborted) error.value = errorMessage(e, '预置列表加载失败')
  }
})
watch(
  () => draft.value.preset_id,
  () => {
    delete draft.value.preset_version
  },
)
onBeforeRouteLeave(() => !busy.value)
function previous(index: number) {
  step.value = index
  error.value = ''
}
async function next() {
  if (busy.value) return
  if (step.value === 0) {
    const invalid = validateFields(basicFields.value, draft.value)
    if (invalid) {
      error.value = invalid
      return
    }
  }
  busy.value = true
  error.value = ''
  try {
    if (draft.value.preset_id && !draft.value.preset_version) {
      const p = await api.get<LegacyFields>(`/api/presets/${draft.value.preset_id}`)
      draft.value.preset_version = p.version
    }
    plan.value = await api.post<LegacyFields>('/api/environments/preview', draft.value)
    step.value = Math.min(3, step.value + 1)
  } catch (e) {
    error.value = errorMessage(e, '检查失败')
  } finally {
    busy.value = false
  }
}
async function create() {
  if (busy.value) return
  if (step.value !== 3) {
    await next()
    return
  }
  busy.value = true
  error.value = ''
  try {
    const body = { ...draft.value, catalog_version: plan.value?.catalog?.version }
    const fingerprint = JSON.stringify(body)
    if (!createKey || submittedPayload !== fingerprint) {
      submittedPayload = fingerprint
      createKey = requestId()
    }
    const result = await api.post<Environment>(
      '/api/environments',
      body,
      { 'Idempotency-Key': createKey },
    )
    clean()
    useWorkspaceStore().invalidate()
    message.success('环境已创建，请继续关联命名空间与配置资源')
    busy.value = false
    await router.replace({ path: '/environments/' + result.id, query: destinationQuery.value })
  } catch (e) {
    error.value = errorMessage(e, '创建失败')
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <TaskWizard title="新增环境" :steps="steps" :step="step" :busy="busy" step-label="创建环境步骤"
    :confirm-text="step < 3 ? '下一步' : '创建环境'" @previous="previous" @submit="create"
    @cancel="router.push({ path: '/environments', query: route.query })">
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
    <template v-if="step === 0">
      <section v-for="group in fieldGroups" :key="group.key" class="create-group" :aria-labelledby="'create-' + group.key">
        <header class="create-group-head">
          <h3 :id="'create-' + group.key">{{ group.title }}</h3>
          <p>{{ group.hint }}</p>
        </header>
        <ERPBaseImageFields v-if="group.key === 'preset'" v-model="draft" :disabled="busy" />
        <Fields v-model="draft" :disabled="busy" :fields="group.fields" />
      </section>
    </template>
    <template v-else-if="step === 1">
      <EnvironmentRequirements :items="plan?.readiness?.items || []" v-model:selections="draft.selections" editable />
      <el-form v-if="draft.selections?.swr" label-position="top" class="mt-16">
        <el-form-item label="目标镜像组织（可选）">
          <el-input v-model="draft.target_organization" aria-label="目标镜像组织" placeholder="例如 metaerp_sdk；留空沿用应用分环境组织或构建产物组织" clearable />
        </el-form-item>
      </el-form>
    </template>
    <template v-else-if="step === 2">
      <el-descriptions v-if="plan?.catalog" title="环境基础目录" :column="2" border>
        <el-descriptions-item label="全部字段">{{ plan.catalog.total }}</el-descriptions-item>
        <el-descriptions-item label="已生成初值">{{ plan.catalog.generated }}</el-descriptions-item>
        <el-descriptions-item label="待填写">{{ plan.catalog.pending }}</el-descriptions-item>
        <el-descriptions-item label="待绑定">{{ plan.catalog.binding }}</el-descriptions-item>
      </el-descriptions>
      <el-descriptions v-for="set in plan?.config_sets || []" :key="set.name" :title="set.name" :column="2" border>
        <el-descriptions-item label="类型">{{ formatValue('kind', set.kind) }}</el-descriptions-item>
        <el-descriptions-item label="条目">{{ set.entries?.length || 0 }}</el-descriptions-item>
      </el-descriptions>
    </template>
    <template v-else>
      <el-alert v-if="missingLabels" type="warning" :closable="false"
        :title="'创建后待补齐：' + missingLabels" />
      <el-descriptions :column="1" border>
        <el-descriptions-item label="名称">{{ draft.name }}</el-descriptions-item>
        <el-descriptions-item label="编码">{{ draft.code }}</el-descriptions-item>
        <el-descriptions-item label="默认基础镜像"><span class="mono">{{ draft.erp_base_image }}</span></el-descriptions-item>
        <el-descriptions-item label="平台">{{ platformName(draft.platform) }}</el-descriptions-item>
        <el-descriptions-item label="级别">{{ formatValue('tier', draft.tier) }}</el-descriptions-item>
        <el-descriptions-item label="配置交付模式">{{ configDeliveryLabel }}</el-descriptions-item>
        <el-descriptions-item v-if="draft.arch" label="CPU 架构">{{ String(draft.arch).toUpperCase() }}</el-descriptions-item>
        <el-descriptions-item v-if="draft.slice" label="环境切片">{{ draft.slice }}</el-descriptions-item>
        <el-descriptions-item v-if="draft.target_organization" label="目标镜像组织">{{ draft.target_organization }}</el-descriptions-item>
        <el-descriptions-item v-if="draft.region" label="区域">{{ draft.region }}</el-descriptions-item>
        <el-descriptions-item v-if="selectedPresetLabel" label="环境预置">{{ selectedPresetLabel }}</el-descriptions-item>
        <el-descriptions-item v-if="draft.description" label="说明">{{ draft.description }}</el-descriptions-item>
      </el-descriptions>
    </template>
  </TaskWizard>
</template>

<style scoped>
.create-group { display: grid; grid-template-columns: 220px minmax(0, 1fr); gap: 12px 32px; padding: 20px 0; border-top: 1px solid var(--hi-border-light); }
.create-group:first-of-type { padding-top: 4px; border-top: 0; }
.create-group-head h3 { margin: 0 0 6px; font-size: var(--hi-type-body); font-weight: 600; color: var(--hi-text-1); }
.create-group-head p { margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 1.6; }
.create-group > :not(.create-group-head) { grid-column: 2; min-width: 0; }
@media (max-width: 900px) {
  .create-group { grid-template-columns: minmax(0, 1fr); gap: 10px; }
  .create-group > :not(.create-group-head) { grid-column: 1; }
}
</style>
