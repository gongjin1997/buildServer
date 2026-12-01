<script setup lang="ts">
import type { DeploymentRecord } from '@/api/models'
import { computed, onMounted, ref } from 'vue'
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
import StatusTag from '@/components/StatusTag.vue'
type DeliveryListRow = DeploymentRecord & { lifecycle_mode?: string; name?: string; config_pending?: boolean; deployment_status?: string }
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  context = useContextQuery(),
  table = ref<TableHandle>(),
  target = ref<number>()
const list = useListLocation()
const tab = computed(() => (route.query.tab === 'history' ? 'history' : 'services'))
const params = computed(() => ({
  ...context.value,
  order: 'hierarchy',
  q: route.query.q,
  ...(tab.value === 'history' ? { status: route.query.status, job_id: route.query.job_id } : {}),
}))
const columns = computed(() =>
  tab.value === 'services'
    ? [
        { field: 'project_name', title: '项目', minWidth: 130 },
        { field: 'app_name', title: '应用', minWidth: 145 },
        { field: 'name', title: '服务', minWidth: 180, overflowTooltip: false },
        { field: 'environment_name', title: '环境 / 命名空间', minWidth: 180, overflowTooltip: false },
        { field: 'latest_image', title: '最近发布镜像', minWidth: 220 },
        { field: 'deployment_status', title: '发布状态', minWidth: 150, overflowTooltip: false },
      ]
    : [
        { field: 'project_name', title: '项目', minWidth: 130 },
        { field: 'app_name', title: '应用', minWidth: 145 },
        { field: 'service_name', title: '服务', minWidth: 150 },
        { field: 'id', title: '发布编号', minWidth: 100 },
        { field: 'environment_name', title: '环境 / 命名空间', minWidth: 180, overflowTooltip: false },
        { field: 'image', title: '镜像', minWidth: 220 },
        { field: 'status', title: '状态', overflowTooltip: false },
        { field: 'operator', title: '提交人' },
        { field: 'created_at', title: '提交时间', minWidth: 180 },
      ],
)
const poll = usePolling(async () => {
  await table.value?.reload(true)
  return true
}, 15000, { immediate: false, backoff: true })
onMounted(poll.start)
</script>
<template>
  <div class="stack collection-page">
    <PageHeader title="发布中心" :refresh="() => table?.reload()" />
    <!-- @vue-generic {DeliveryListRow} -->
    <DataTable
      :current-page="list.page.value" :page-size="list.size.value" @paginate="list.paginate"
      :key="tab"
      ref="table"
      :empty-title="tab === 'services' ? '暂无可发布的服务' : '暂无发布记录'"
      :endpoint="tab === 'services' ? '/api/services' : '/api/deployments'"
      :params="params"
      :columns="columns"
      :action-width="tab === 'services' ? 204 : 148"
      ><template #operations><el-button @click="router.push({ path: '/inbox', query: context })">待办中心</el-button
      ><el-button
        v-if="tab === 'services' && session.can('service.create')"
        type="primary"
        @click="router.push({ path: '/services', query: { ...context, create: '1' } })"
        >创建服务</el-button
      ></template>
      <template #toolbar
        ><div class="queue-controls">
          <el-tabs
            :model-value="tab"
            @update:model-value="
              router.replace({
                query: { ...route.query, tab: String($event), status: undefined, page: undefined },
              })
            "
            ><el-tab-pane label="发布服务" name="services" /><el-tab-pane
              label="发布记录"
              name="history" /></el-tabs
          ><WorkspaceFilters
            :fields="['project_id', 'app_id', 'service_id', 'environment_id']"
            :pinned-fields="['project_id', 'app_id', 'service_id']"
            :statuses="
              tab === 'history'
                ? [
                    'active',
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
                : []
            "
          /><el-alert
            v-if="route.query.job_id && tab === 'services'"
            :title="`正在选择构建 #${route.query.job_id} 的发布目标。仅可向该应用的服务发布。`"
            type="info"
            :closable="false"
            class="mt-12"
            ><el-button link type="primary" @click="router.replace({ query: { ...route.query, job_id: undefined } })">清除构建筛选</el-button></el-alert
          ></div></template
      ><template #cell-name="{ row }"
        ><RouterLink :to="`/services/${row.id}`">{{ row.name }}</RouterLink>
        <div v-if="row.config_pending" class="muted">当前规格有待发布变更</div></template
      ><template #cell-service_name="{ row }">{{ row.service_name || row.target_name || '—' }}</template
      ><template #cell-environment_name="{ row }"
        >{{ row.environment_name || '未关联环境' }}
        <div class="muted">{{ row.namespace_name }}</div></template
      ><template #cell-latest_image="{ value }"
        ><span class="mono">{{ value || '—' }}</span></template
      ><template #cell-image="{ value }"
        ><span class="mono">{{ value || '—' }}</span></template
      ><template #cell-deployment_status="{ row }"
        ><StatusTag v-if="row.deployment_status" :status="row.deployment_status" /><span v-else class="muted"
          >尚未发布</span
        ></template
      ><template #actions="{ row }"
        ><template v-if="tab === 'services'"
          ><el-button v-if="row.permissions?.['service.deploy'] && row.lifecycle_mode !== 'draft'" link type="primary" @click="target = row.id"
            >选择版本发布</el-button
          ><el-button link type="primary" @click="router.push(`/services/${row.id}`)"
            >部署单元</el-button
          ></template
        ><template v-else
          ><el-button link type="primary" @click="router.push(`/releases/${row.id}`)">发布详情</el-button
          ><el-button
            v-if="row.can_approve || row.can_reject"
            link
            type="primary"
            @click="
              router.push({
                path: '/inbox',
                query: { ...context, review: row.id },
              })
            "
            >审批</el-button
          ></template
        ></template
      ></DataTable
    ><DeploymentDialog
      :service-id="target"
      :job-id="Number(route.query.job_id) || undefined"
      @close="target = undefined"
      @submitted="table?.reload()"
    />
  </div>
</template>
<style scoped>
.queue-controls {
  width: 100%;
  min-width: 0;
}
</style>
