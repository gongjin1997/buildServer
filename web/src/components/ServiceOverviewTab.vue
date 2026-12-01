<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import type { DeploymentUnit, ServiceRecord } from '@/api/services'
import { useSession } from '@/stores/session'
import { formatValue } from '@/domain/format'
import UnitIdentity from './UnitIdentity.vue'

const props = defineProps<{ record: ServiceRecord; unit?: DeploymentUnit; environmentId: number; canReadRuntime: boolean; canViewHistory: boolean }>()
const emit = defineEmits<{ saved: [unit: Partial<DeploymentUnit>]; runtime: [sub: string] }>()
const session = useSession()
const router = useRouter()
const imageOnly = computed(() => props.record.mode === 'image_only')
const managed = computed(() => !imageOnly.value)
const isDraft = computed(() => props.record.lifecycle_mode === 'draft')
const environmentUnit = computed(() => !!props.record.environment_bound && props.environmentId > 0)
const workloadKind = computed(() => props.record.workload_kind || (imageOnly.value ? props.record.spec?.target?.kind : props.record.spec?.workload?.kind || 'Deployment'))
const narrow = window.matchMedia("(max-width: 767px)"),
  mobile = ref(narrow.matches);
const followNarrow = (e: MediaQueryListEvent) => { mobile.value = e.matches };
narrow.addEventListener("change", followNarrow);
onBeforeUnmount(() => narrow.removeEventListener("change", followNarrow));
</script>

<template>
  <div class="stack">
    <el-alert v-if="managed && record.current_revision_id !== record.deployed_revision_id"
      :title="record.deployed_revision_id ? '当前修订有待发布的变更。' : '尚无成功发布记录。'" type="warning" :closable="false" />
    <div class="service-facts">
      <div><span>当前规格</span><b>修订 {{ record.revision }}</b></div>
      <div><span>已发布修订</span><b>{{ record.deployed_revision ? `修订 ${record.deployed_revision}` : record.deployed_revision_id ? '修订号未取得' : '尚未发布' }}</b></div>
      <div v-if="session.platformAdmin || imageOnly"><span>{{ imageOnly ? '纳管容器' : '目标规模' }}</span>
        <b>{{ imageOnly ? record.container_name || record.spec?.target?.container : workloadKind === 'DaemonSet' ? '按节点调度' : record.spec?.replicas == null ? '继承环境规格' : record.spec.replicas + ' 个副本' }}</b></div>
      <div><span>最近发布</span><RouterLink v-if="record.latest_deployment_id && canViewHistory" :to="`/releases/${record.latest_deployment_id}`">#{{ record.latest_deployment_id }}</RouterLink><b v-else>{{ record.latest_deployment_id ? '#' + record.latest_deployment_id : '尚未发布' }}</b></div>
    </div>
    <el-descriptions :column="mobile ? 1 : 2" border class="unit-target">
      <el-descriptions-item label="集群 / 命名空间">{{ record.cluster_name }} / {{ record.namespace_name }}</el-descriptions-item>
      <el-descriptions-item label="工作负载">{{ workloadKind }}<template v-if="imageOnly"> / {{ record.workload_name || record.spec?.target?.name }}</template></el-descriptions-item>
      <el-descriptions-item :label="record.latest_image || managed ? '最近发布镜像' : isDraft ? '快照记录的镜像' : '线上镜像'">
        <span class="mono">{{ record.latest_image || record.observed_image || record.spec?.target?.image || (managed ? '尚未发布' : isDraft ? '快照未记录，核验后读取' : '暂无') }}</span>
      </el-descriptions-item>
      <el-descriptions-item label="更新时间">{{ formatValue('updated_at', record.updated_at) }}</el-descriptions-item>
    </el-descriptions>
    <UnitIdentity v-if="session.platformAdmin && environmentUnit && unit" :environment-id="environmentId" :unit="unit"
      :writable="managed && !!record.permissions?.['service.config']" @saved="emit('saved',$event)" />
    <el-descriptions v-else-if="session.platformAdmin && (record.origin_du || record.real_du_name)" :column="1" border>
      <el-descriptions-item label="XAC 部署单元">{{ [record.origin_du, record.real_du_name].filter(Boolean).join(' → ') }}</el-descriptions-item>
    </el-descriptions>
    <div class="table-actions">
      <el-button v-if="session.scoped('project', record.project_id, 'build.run')"
        @click="router.push({ path: '/build', query: { project_id: record.project_id, app_id: record.app_id, environment_id: record.environment_id || undefined } })">为此应用构建</el-button>
      <el-button v-if="session.scoped('project', record.project_id, 'app.view')" @click="router.push('/apps/' + record.app_id + '?tab=units')">应用的全部部署实例</el-button>
      <el-button v-if="canReadRuntime" @click="emit('runtime', session.platformAdmin && imageOnly ? 'live' : 'status')">{{ session.platformAdmin && imageOnly ? '查看线上配置' : '查看运行状态' }}</el-button>
    </div>
  </div>
</template>

<style scoped>
.service-facts {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  padding: 16px 20px;
  background: var(--hi-bg-soft);
  border: 1px solid var(--hi-border-light);
  border-radius: 8px;
}
.service-facts > div { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.service-facts span { font-size: 12px; color: var(--hi-text-3); }
.service-facts b { font-size: 16px; font-weight: 500; color: var(--hi-text-1); overflow-wrap: anywhere; }
@media (max-width: 900px) {
  .service-facts { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .unit-target :deep(.el-descriptions__body .el-descriptions__table) { table-layout: fixed; }
}
</style>
