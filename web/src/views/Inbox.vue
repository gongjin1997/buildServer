<script setup lang="ts">
import type { DeploymentRecord } from '@/api/models'
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import WorkspaceFilters from '@/components/WorkspaceFilters.vue'
import ApprovalDialog from '@/components/ApprovalDialog.vue'
import { useListLocation } from '@/composables/useListLocation'
import PageHeader from '@/components/PageHeader.vue'
import { useContextQuery } from '@/composables/useWorkspace'
import { usePolling } from '@/composables/workflow'
const route = useRoute(),
  router = useRouter(),
  context = useContextQuery(),
  table = ref<TableHandle>()
const tabs = [
  { name: 'approvals', label: '待我审批' },
  { name: 'mine', label: '我发起的' },
  { name: 'reviewed', label: '我已处理' },
  { name: 'exceptions', label: '交付异常' },
]
const list = useListLocation()
const tab = computed(() =>
  tabs.some((t) => t.name === route.query.attention) ? String(route.query.attention) : 'approvals',
)
const params = computed(() => ({
  ...context.value,
  q: route.query.q,
  status: route.query.status,
  attention: tab.value,
}))
const poll = usePolling(async () => {
  await table.value?.reload(true)
  return true
}, 15000, { immediate: false, backoff: true })
onMounted(poll.start)
function close() {
  void router.replace({ query: { ...route.query, review: undefined } })
}
</script>
<template>
  <div class="stack collection-page">
    <PageHeader title="待办中心" :refresh="() => table?.reload()" />

    <!-- @vue-generic {DeploymentRecord} -->
    <DataTable
      :current-page="list.page.value" :page-size="list.size.value" @paginate="list.paginate"
      ref="table"
      :endpoint="'/api/deployments'"
      :params="params"
      :empty-title="tab === 'approvals' ? '暂无待审批的发布' : '暂无交付记录'"
      :columns="[
        { field: 'id', title: '发布编号', minWidth: 100 },
        { field: 'service_name', title: '服务', minWidth: 170, overflowTooltip: false },
        { field: 'project_name', title: '项目' },
        { field: 'environment_name', title: '环境 / 命名空间', minWidth: 190, overflowTooltip: false },
        { field: 'status', title: '状态', overflowTooltip: false },
        { field: 'operator', title: '提交人' },
        { field: 'created_at', title: '提交时间', minWidth: 180 },
      ]"
      ><template #toolbar
        ><div class="queue-controls">
          <el-tabs
            :model-value="tab"
            @update:model-value="
              router.replace({
                query: {
                  ...route.query,
                  attention: String($event),
                  page: undefined,
                  status: undefined,
                  review: undefined,
                },
              })
            "
            ><el-tab-pane
              v-for="item in tabs"
              :key="item.name"
              :name="item.name"
              :label="item.label" /></el-tabs
          ><WorkspaceFilters
            :statuses="
              tab === 'approvals'
                ? []
                : [
                    'pending_approval',
                    'queued',
                    'applying',
                    'verifying',
                    'success',
                    'failed',
                    'unknown',
                    'rejected',
                    'cancelled',
                  ]
            "
          /></div></template
      ><template #cell-environment_name="{ row }"
        >{{ row.environment_name || '未关联环境' }}
        <div class="muted">{{ row.namespace_name }}</div></template
      ><template #cell-service_name="{ row }"
        ><RouterLink v-if="row.service_id" :to="`/services/${row.service_id}`">{{
          row.service_name || row.target_name
        }}</RouterLink
        ><span v-else>{{ row.service_name || row.target_name || '—' }}</span>
        <div class="muted">{{ row.app_name }}</div></template
      ><template #actions="{ row }"
        ><el-button
          v-if="row.can_approve || row.can_reject"
          link
          type="primary"
          @click="router.replace({ query: { ...route.query, review: row.id } })"
          >处理审批</el-button
        ><el-button link type="primary" @click="router.push(`/releases/${row.id}`)"
          >查看详情</el-button
        ></template
      ></DataTable
    >
    <ApprovalDialog :id="Number(route.query.review) || undefined" @close="close" @changed="table?.reload()" />
  </div>
</template>
<style scoped>
.queue-controls {
  width: 100%;
  min-width: 0;
}
</style>
