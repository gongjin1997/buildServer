<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import type { DeploymentRecord } from '@/api/models'
import type { TableHandle } from './dataTable'
import DataTable from './DataTable.vue'
import ServiceRevisions from './ServiceRevisions.vue'

defineProps<{
  id: number; currentRevision?: number; deployedRevision?: number | null; activeDeployment?: number | null
  canDeploy: boolean; unavailableResources: boolean; canRestart: boolean; canOperate: boolean
  canRollback: boolean; deployEnabled: boolean; isDraft: boolean; busy: boolean
}>()
const sub = defineModel<string>('sub', { required: true })
const emit = defineEmits<{ publish: []; restart: []; abort: [id: number]; rollback: [id: number] }>()
const router = useRouter()
const history = ref<TableHandle>()
defineExpose({ reload: () => history.value?.reload() })
</script>

<template>
  <div class="stack">
    <nav class="section-menu is-pill" aria-label="发布视图">
      <button type="button" :aria-current="sub === 'history' ? 'true' : undefined" @click="sub = 'history'">发布记录</button>
      <button type="button" :aria-current="sub === 'revisions' ? 'true' : undefined" @click="sub = 'revisions'">规格修订</button>
    </nav>
    <ServiceRevisions v-if="sub === 'revisions'" :id="id" :current="currentRevision" :deployed="deployedRevision ?? undefined" />
    <template v-else>
      <div class="table-actions">
        <el-button v-if="canDeploy" type="primary" :disabled="unavailableResources" @click="emit('publish')">选择版本发布</el-button>
        <el-button v-if="canRestart"
          :disabled="busy || !deployedRevision" @click="emit('restart')">重新发布</el-button>
      </div>
      <el-alert v-if="isDraft" title="待核验部署单元不能发布，请先在线核验。" type="info" :closable="false" />
      <el-alert v-if="!deployEnabled" title="发布模块未启用" type="info" :closable="false" />
      <!-- @vue-generic {DeploymentRecord} -->
      <DataTable v-else ref="history" endpoint="/api/deployments" :params="{ service_id: id }"
        :columns="[{ field: 'id', title: '发布编号', minWidth: 90 }, { field: 'image', title: '镜像', minWidth: 250 }, { field: 'status', title: '状态' }, { field: 'operator', title: '提交人' }, { field: 'created_at', title: '时间', minWidth: 180 }]">
        <template #actions="{ row }">
          <el-button link type="primary" @click="router.push(`/releases/${row.id}`)">详情</el-button>
          <el-button v-if="row.status === 'verifying' && (row.can_abort_rollout || canOperate)" link type="danger" :disabled="busy" @click="emit('abort', row.id)">中止滚动</el-button>
          <el-tag v-if="row.id === activeDeployment" size="small" type="success" effect="plain">当前生效</el-tag>
          <el-button v-else-if="row.status === 'success' && canRollback" link type="warning" :disabled="busy" @click="emit('rollback', row.id)">回滚到此</el-button>
        </template>
      </DataTable>
    </template>
  </div>
</template>
