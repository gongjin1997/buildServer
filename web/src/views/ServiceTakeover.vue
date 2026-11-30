<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { api } from '@/api/http'
import { confirmAction } from '@/composables/workflow'
import { errorMessage, formatValue } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { useWorkspaceStore } from '@/stores/workspace'
import PageHeader from '@/components/PageHeader.vue'
import TaskActions from '@/components/TaskActions.vue'
import FormSection from '@/components/FormSection.vue'
interface TakeoverPreview {
  plan_hash: string; container?: string; image?: string; digest?: string; manifest_digest?: string
  external_dependencies: { object: string; purpose: string; action: string }[]
  objects: { object: string; action: string; version: number; changes: {path: string; to: unknown}[]; keys: string[] }[]
}
const route = useRoute(),
  router = useRouter(),
  base = computed(() => '/api/services/' + route.params.id)
const report = ref<TakeoverPreview>(),
  busy = ref(false),
  staged = ref(false),
  error = ref(''),
  key = ref(requestId())
let controller: AbortController | undefined
onBeforeUnmount(() => controller?.abort())
async function preview() {
  controller?.abort()
  const current = new AbortController()
  controller = current
  busy.value = true
  error.value = ''
  staged.value = false
  report.value = undefined
  try {
    const data = await api.post<TakeoverPreview>(base.value + '/takeover/preview', {}, undefined, current.signal)
    if (current.signal.aborted) return
    report.value = data
    key.value = requestId()
  } catch (e) {
    if (!current.signal.aborted) error.value = errorMessage(e, '接管预览失败')
  } finally {
    if (controller === current) busy.value = false
  }
}
async function submit() {
  if (!report.value || busy.value) return
  const ok = staged.value
    ? await confirmAction('提交接管发布？', '将以平台托管配置发布并接管目标工作负载，仍遵循审批与发布窗口策略。')
    : await confirmAction('确认生成待接管修订？', '将依据预览结果保存托管规格与配置修订，尚未修改集群对象。')
  if (!ok) return
  busy.value = true
  error.value = ''
  try {
    if (!staged.value) {
      await api.post(base.value + '/takeover', { plan_hash: report.value.plan_hash })
      staged.value = true
    } else {
      const r = await api.post<{id: number}>(
        base.value + '/adopt',
        { plan_hash: report.value.plan_hash },
        { 'Idempotency-Key': key.value },
      )
      useWorkspaceStore().invalidate()
      window.dispatchEvent(new Event('swr-v4:inbox-changed'))
      await router.push('/releases/' + r.id)
    }
  } catch (e) {
    error.value = errorMessage(e, '接管操作失败')
  } finally {
    busy.value = false
  }
}
onMounted(preview)
</script>
<template>
  <div v-loading="busy" class="stack task-page collection-page task-form-page">
    <PageHeader title="整套配置接管" :refresh="preview" /><el-alert
      v-if="error"
      type="error"
      :title="error"
      :closable="false"
      show-icon
    /><el-alert
      v-if="staged"
      type="success"
      title="待接管修订已保存，请点击下方「提交接管发布」以正式接管线上工作负载。"
      :closable="false"
      show-icon
    /><FormSection v-if="report" title="线上目标"
      ><dl class="summary">
        <dt>目标容器</dt>
        <dd>{{ report.container }}</dd>
        <dt>沿用镜像</dt>
        <dd class="mono">{{ report.image }}</dd>
        <dt>运行摘要</dt>
        <dd class="mono">{{ report.digest }}</dd>
        <dt v-if="report.manifest_digest">仓库清单摘要</dt>
        <dd v-if="report.manifest_digest" class="mono">{{ report.manifest_digest }}</dd>
      </dl></FormSection
    >
    <FormSection v-if="report?.external_dependencies?.length" title="现场依赖">
      <div v-for="dep in report.external_dependencies" :key="dep.object" class="object"><b>{{dep.object}}</b><span>{{dep.purpose}} · {{formatValue('action', dep.action)}}</span></div>
    </FormSection>
    <FormSection v-if="report" title="接管对象"
      ><div v-for="o in report.objects" :key="o.object" class="object">
        <b>{{ o.object }}</b
        ><span>{{ formatValue('action', o.action) }} · 版本 {{ o.version }}</span
        ><small v-for="change in o.changes" :key="change.path">{{ change.path }} → {{ change.to }}</small
        ><small v-if="o.keys.length">配置键　{{ o.keys.join('、') }}</small>
      </div></FormSection
    >
    <TaskActions :busy="busy" cancel-text="返回服务" :confirm-text="report ? (staged ? '提交接管发布' : '确认待接管修订') : undefined"
      @cancel="router.push('/services/' + route.params.id)" @submit="submit" />
  </div>
</template>
<style scoped>
.summary {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 8px 16px;
}
.summary dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.object {
  padding: 10px 0;
  display: grid;
  gap: 3px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
.object span,
.object small {
  color: var(--el-text-color-secondary);
}
</style>
