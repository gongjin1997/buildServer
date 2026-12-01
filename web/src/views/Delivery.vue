<script setup lang="ts">
import type { DeploymentRecord } from '@/api/models'
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useContextQuery } from '@/composables/useWorkspace'
import { usePolling } from '@/composables/workflow'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import { useListLocation } from '@/composables/useListLocation'
import PageHeader from '@/components/PageHeader.vue'
import WorkspaceFilters from '@/components/WorkspaceFilters.vue'

const route = useRoute(), router = useRouter(), list = useListLocation()
const context = useContextQuery(), table = ref<TableHandle>()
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
const poll = usePolling(async () => { await table.value?.reload(true); return true }, 15000, { immediate: false, backoff: true })
onMounted(poll.start)
</script>
<template>
  <div class="stack collection-page">
    <PageHeader title="发布记录" :refresh="() => table?.reload()" />
    <!-- @vue-generic {DeploymentRecord} -->
    <DataTable ref="table" empty-title="暂无发布记录"
      endpoint="/api/deployments" :params="params" :columns="columns" :action-width="148"
      :current-page="list.page.value" :page-size="list.size.value" @paginate="list.paginate">
      <template #toolbar>
        <div class="queue-controls">
          <WorkspaceFilters :fields="['project_id', 'app_id', 'service_id', 'environment_id']"
            :pinned-fields="['project_id', 'app_id', 'service_id']" :statuses="statuses" />
          <el-tag v-if="route.query.job_id" closable class="mt-12" @close="list.filter({ job_id: undefined })">构建 #{{ route.query.job_id }}</el-tag>
        </div>
      </template>
      <template #cell-service_name="{ row }">{{ row.service_name || row.target_name || '—' }}</template>
      <template #cell-environment_name="{ row }">{{ row.environment_name || '未关联环境' }}<div class="muted">{{ row.namespace_name }}</div></template>
      <template #cell-id="{ row }">#{{ row.id }} <el-tag v-if="row.is_current" size="small" type="success" effect="plain">当前生效</el-tag></template>
      <template #cell-image="{ value }"><span class="mono">{{ value || '—' }}</span></template>
      <template #actions="{ row }">
        <el-button link type="primary" @click="router.push({ path: '/releases/' + row.id, state: { releaseList: route.fullPath } })">发布详情</el-button>
        <el-button v-if="row.can_approve || row.can_reject" link type="primary"
          @click="router.push({ path: '/inbox', query: { ...context, review: row.id } })">审批</el-button>
      </template>
    </DataTable>
  </div>
</template>
<style scoped>
.queue-controls { width: 100%; min-width: 0; }
</style>
