<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRouter, useRoute, onBeforeRouteLeave } from 'vue-router'
import { ElMessage as message } from 'element-plus'
import { api, optionsFor } from '@/api/http'
import type { Row } from '@/api/types'
import { defaultERPBaseImage, descriptionField, environmentFields, platformName } from '@/domain/environment'
import { formatValue } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { useDraft } from '@/composables/workflow'
import Fields from '@/components/Fields.vue'
import EnvironmentRequirements from '@/components/EnvironmentRequirements.vue'
import TaskWizard from '@/components/TaskWizard.vue'
import ERPBaseImageFields from '@/components/ERPBaseImageFields.vue'
const router = useRouter(),
  route = useRoute()
const draft = ref<Row>({ tier: 'test', platform: 'kubernetes', erp_base_image: defaultERPBaseImage, selections: {} })
const step = ref(0),
  busy = ref(false),
  error = ref(''),
  plan = ref<Row | null>(null)
const presets = ref<Awaited<ReturnType<typeof optionsFor>>>([])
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
onMounted(async () => {
  loadController = new AbortController()
  try {
    const items = await optionsFor('/api/presets', loadController.signal)
    if (!loadController.signal.aborted) presets.value = items
  } catch (e) {
    if (!loadController.signal.aborted) error.value = e instanceof Error ? e.message : '预置列表加载失败'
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
  busy.value = true
  error.value = ''
  try {
    if (draft.value.preset_id && !draft.value.preset_version) {
      const p = await api.get(`/api/presets/${draft.value.preset_id}`)
      draft.value.preset_version = p.version
    }
    plan.value = await api.post('/api/environments/preview', draft.value)
    step.value = Math.min(3, step.value + 1)
  } catch (e) {
    error.value = e instanceof Error ? e.message : '检查失败'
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
  try {
    const body = { ...draft.value, catalog_version: plan.value?.catalog?.version }
    const fingerprint = JSON.stringify(body)
    if (!createKey || submittedPayload !== fingerprint) {
      submittedPayload = fingerprint
      createKey = requestId()
    }
    const result = await api.post(
      '/api/environments',
      body,
      { 'Idempotency-Key': createKey },
    )
    clean()
    message.success('环境已创建，请继续关联命名空间与配置资源')
    busy.value = false
    await router.replace({ path: '/environments/' + result.id, query: destinationQuery.value })
  } catch (e) {
    error.value = e instanceof Error ? e.message : '创建失败'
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
      <Fields v-model="draft" :disabled="busy" :fields="[
        { key: 'code', label: '环境编码', required: true },
        ...environmentFields,
        { key: 'preset_id', label: '环境预置', type: 'select', options: presets },
        descriptionField,
      ]" />
      <ERPBaseImageFields v-model="draft" :disabled="busy" />
    </template>
    <EnvironmentRequirements v-else-if="step === 1" :items="plan?.readiness?.items || []" v-model:selections="draft.selections" editable />
    <template v-else-if="step === 2">
      <el-descriptions v-if="plan?.catalog" title="环境基础目录" :column="2" border>
        <el-descriptions-item label="全部字段">{{ plan.catalog.total }}</el-descriptions-item>
        <el-descriptions-item label="已生成初值">{{ plan.catalog.generated }}</el-descriptions-item>
        <el-descriptions-item label="待填写">{{ plan.catalog.pending }}</el-descriptions-item>
        <el-descriptions-item label="待绑定">{{ plan.catalog.binding }}</el-descriptions-item>
      </el-descriptions>
      <el-descriptions v-for="set in plan?.config_sets || []" :key="set.name" :title="set.name" :column="2" border>
        <el-descriptions-item label="类型">{{ set.kind }}</el-descriptions-item>
        <el-descriptions-item label="条目">{{ set.entries?.length || 0 }}</el-descriptions-item>
      </el-descriptions>
    </template>
    <template v-else>
      <el-alert v-if="plan?.missing?.length" type="warning" :closable="false"
        :title="'创建后待补齐：' + plan.readiness.items.filter((r: Row) => plan?.missing.includes(r.key)).map((r: Row) => r.label).join('、')" />
      <el-descriptions :column="1" border>
        <el-descriptions-item label="名称">{{ draft.name }}</el-descriptions-item>
        <el-descriptions-item label="编码">{{ draft.code }}</el-descriptions-item>
        <el-descriptions-item label="默认基础镜像">{{ draft.erp_base_image }}</el-descriptions-item>
        <el-descriptions-item label="平台">{{ platformName(draft.platform) }}</el-descriptions-item>
        <el-descriptions-item label="级别">{{ formatValue('tier', draft.tier) }}</el-descriptions-item>
      </el-descriptions>
    </template>
  </TaskWizard>
</template>
