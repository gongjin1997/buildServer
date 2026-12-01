<script setup lang="ts">
import type { DeploymentRecord } from '@/api/models'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useContextQuery } from '@/composables/useWorkspace'
import { usePolling } from '@/composables/workflow'
import { useSession } from '@/stores/session'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import { useListLocation } from '@/composables/useListLocation'
import PageHeader from '@/components/PageHeader.vue'
import WorkspaceFilters from '@/components/WorkspaceFilters.vue'
import DeploymentDialog from '@/components/DeploymentDialog.vue'
import ReleaseTargetPicker from '@/components/ReleaseTargetPicker.vue'

const route = useRoute(), router = useRouter(), session = useSession(), list = useListLocation()
const context = useContextQuery(), table = ref<TableHandle>()
const picking = ref(false), target = ref<number>(), buildId = ref<number>()
const canPublish = computed(() => session.can('service.deploy') && !!session.user?.deploy_enabled)
const params = computed(() => ({ ...context.value, order: 'hierarchy', q: route.query.q, status: route.query.status, job_id: route.query.job_id }))
const columns = [
  { field: 'project_name', title: '项目', minWidth: 130 },
  { field: 'app_name', title: '应用', minWidth: 145 },
  { field: 'service_name', title: '服务', minWidth: 150 },
  { field: 'id', title: '发布编号', minWidth: 100 },
  { field: 'environment_name', title: '环境 / 命名空间', minWidth: 180, overflowTooltip: false },
  { field: 'image', title: '镜像', minWidth: 220 },
  { field: 'status', title: '状态', overflowTooltip: false },
  { field: 'operator', title: '提交人' },
  { field: 'created_at', title: '提交时间', minWidth: 180 },
]
const statuses = ['active', 'pending_approval', 'queued', 'applying', 'verifying', 'success', 'failed', 'unknown', 'rejected', 'cancelled']
function start() {
  buildId.value = Number(route.query.job_id) || undefined
  picking.value = true
}
function choose(id: number) {
  picking.value = false
  target.value = id
}
watch(() => [route.query.action, route.query.tab, route.query.job_id, canPublish.value], () => {
  if (route.query.action === 'publish' || route.query.tab === 'services' || route.query.job_id && route.query.tab !== 'history') {
    if (canPublish.value) start()
    void router.replace({ query: { ...route.query, action: undefined, tab: 'history' } })
  }
}, { immediate: true })
const poll = usePolling(async () => { await table.value?.reload(true); return true }, 15000, { immediate: false, backoff: true })
onMounted(poll.start)
</script>
<template>
  <div class="stack collection-page">
    <PageHeader title="发布中心" :refresh="() => table?.reload()" />
    <!-- @vue-generic {DeploymentRecord} -->
    <DataTable v-if="session.can('deploy.view')" ref="table" title="发布记录" empty-title="暂无发布记录"
      endpoint="/api/deployments" :params="params" :columns="columns" :action-width="148"
      :current-page="list.page.value" :page-size="list.size.value" @paginate="list.paginate">
      <template #operations>
        <el-button @click="router.push({ path: '/inbox', query: context })">待办中心</el-button>
        <el-button v-if="canPublish" type="primary" @click="start">发起发布</el-button>
      </template>
      <template #toolbar>
        <div class="queue-controls">
          <WorkspaceFilters :fields="['project_id', 'app_id', 'service_id', 'environment_id']"
            :pinned-fields="['project_id', 'app_id', 'service_id']" :statuses="statuses" />
          <el-tag v-if="route.query.job_id" closable class="mt-12" @close="list.filter({ job_id: undefined })">构建 #{{ route.query.job_id }}</el-tag>
        </div>
      </template>
      <template #cell-service_name="{ row }">{{ row.service_name || row.target_name || '—' }}</template>
      <template #cell-environment_name="{ row }">{{ row.environment_name || '未关联环境' }}<div class="muted">{{ row.namespace_name }}</div></template>
      <template #cell-image="{ value }"><span class="mono">{{ value || '—' }}</span></template>
      <template #actions="{ row }">
        <el-button link type="primary" @click="router.push('/releases/' + row.id)">发布详情</el-button>
        <el-button v-if="row.can_approve || row.can_reject" link type="primary"
          @click="router.push({ path: '/inbox', query: { ...context, review: row.id } })">审批</el-button>
      </template>
    </DataTable>
    <section v-else-if="canPublish" class="hi-card"><el-button type="primary" @click="start">发起发布</el-button></section>
    <ReleaseTargetPicker v-if="picking" :scope="context" :job-id="buildId" @close="picking = false" @select="choose" />
    <DeploymentDialog :service-id="target" :job-id="buildId" @close="target = undefined" @submitted="table?.reload()" />
  </div>
</template>
<style scoped>
.queue-controls { width: 100%; min-width: 0; }
</style>
