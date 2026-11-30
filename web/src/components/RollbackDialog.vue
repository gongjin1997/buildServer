<script setup lang="ts">
import type { RollbackPreview } from '@/api/generated'
import { shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, api } from '@/api/http'
import { operationKeys } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'
import ReleasePlanPreview from './ReleasePlanPreview.vue'

const props = defineProps<{ serviceId: number; deploymentId?: number }>()
const emit = defineEmits<{ close: [] }>()
const router = useRouter()
const keys = operationKeys()
const plan = shallowRef<RollbackPreview>()
const error = shallowRef('')
const loading = shallowRef(false)
const saving = shallowRef(false)
const refresh = shallowRef(0)

watch([() => props.serviceId, () => props.deploymentId, refresh], async ([service, deployment], _, cleanup) => {
  plan.value = undefined
  error.value = ''
  loading.value = !!deployment
  if (!deployment) return
  const controller = new AbortController()
  cleanup(() => controller.abort())
  try {
    const result = await api.get(`/api/services/${service}/rollback-preview`, { target_deployment_id: deployment }, controller.signal)
    if (!controller.signal.aborted) plan.value = result
  } catch (reason) {
    if (!controller.signal.aborted) error.value = errorMessage(reason, '回滚预览失败')
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })

async function submit() {
  if (!plan.value?.preview_token || !props.deploymentId || saving.value) return
  const path = '/api/services/' + props.serviceId + '/rollback'
  const body = { target_deployment_id: props.deploymentId, preview_token: plan.value.preview_token }
  saving.value = true
  error.value = ''
  try {
    const result = await api.post<{ id: number }>(path, body, { 'Idempotency-Key': keys.key(path, body) })
    keys.done(path, body)
    window.dispatchEvent(new Event('swr-v4:inbox-changed'))
    emit('close')
    await router.push('/releases/' + result.id)
  } catch (reason) {
    error.value = errorMessage(reason, '回滚提交失败')
    if (reason instanceof ApiError && reason.code === 'RELEASE_PLAN_CHANGED') plan.value = undefined
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <EditorDialog :model-value="!!deploymentId" :title="'回滚到发布 #' + (deploymentId || '')" size="large"
    :error="error" :busy="saving" :can-save="true" :confirm-disabled="!plan?.preview_token || loading" confirm-text="提交回滚" @save="submit"
    @update:model-value="!$event && emit('close')">
    <div v-loading="loading" class="stack rollback-plan">
      <template v-if="plan">
        <div>{{ plan.namespace }} · <code>{{ plan.target_image }}</code></div>
        <ReleasePlanPreview :plan="plan" />
      </template>
      <el-button v-if="error && !plan" @click="refresh++">重新预览</el-button>
    </div>
  </EditorDialog>
</template>

<style scoped>
.rollback-plan { min-height: 60px; overflow-wrap: anywhere; }
</style>
