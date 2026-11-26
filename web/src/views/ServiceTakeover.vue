<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import { requestId } from '@/domain/request-id'
import PageHeader from '@/components/PageHeader.vue'
import TaskActions from '@/components/TaskActions.vue'
import FormSection from '@/components/FormSection.vue'
const route = useRoute(),
  router = useRouter(),
  base = computed(() => '/api/services/' + route.params.id)
const report = ref<Row>(),
  busy = ref(false),
  staged = ref(false),
  error = ref(''),
  key = ref(requestId())
async function preview() {
  busy.value = true
  error.value = ''
  staged.value = false
  report.value = undefined
  try {
    report.value = await api.post(base.value + '/takeover/preview')
    key.value = requestId()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}
async function submit() {
  if (!report.value) return
  busy.value = true
  error.value = ''
  try {
    if (!staged.value) {
      await api.post(base.value + '/takeover', { plan_hash: report.value.plan_hash })
      staged.value = true
    } else {
      const r = await api.post(
        base.value + '/adopt',
        { plan_hash: report.value.plan_hash },
        { 'Idempotency-Key': key.value },
      )
      await router.push('/releases/' + r.id)
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}
onMounted(preview)
</script>
<template>
  <div class="stack task-page collection-page task-form-page">
    <PageHeader title="整套配置接管" :refresh="preview" /><el-alert
      v-if="error"
      type="error"
      :title="error"
      :closable="false"
    /><FormSection v-if="report" title="线上目标"
      ><dl class="summary">
        <dt>目标容器</dt>
        <dd>{{ report.container }}</dd>
        <dt>沿用镜像</dt>
        <dd>{{ report.image }}</dd>
        <dt>运行摘要</dt>
        <dd>{{ report.digest }}</dd>
        <dt v-if="report.manifest_digest">仓库清单摘要</dt>
        <dd v-if="report.manifest_digest">{{ report.manifest_digest }}</dd>
      </dl></FormSection
    >
    <FormSection v-if="report?.external_dependencies?.length" title="现场依赖">
      <div v-for="dep in report.external_dependencies" :key="dep.object" class="object"><b>{{dep.object}}</b><span>{{dep.purpose}} · {{dep.action}}</span></div>
    </FormSection>
    <FormSection v-if="report" title="接管对象"
      ><div v-for="o in report.objects" :key="o.object" class="object">
        <b>{{ o.object }}</b
        ><span>{{ o.action }} · 版本 {{ o.version }}</span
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
