<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { Box, Clock, Collection, Connection, Document, Tickets } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { errorMessage, formatValue } from '@/domain/format'
import EnvironmentReadiness, { type EnvironmentPanelLink, type ReadinessItem } from './EnvironmentReadiness.vue'
import StatusTag from './StatusTag.vue'

interface Overview {
  units?: Partial<Record<'total' | 'managed' | 'image_only' | 'draft' | 'attention', number>>
  config?: Partial<Record<'enabled' | 'locked' | 'sensitive_pending', number>>
  resources?: Partial<Record<'total' | 'failed' | 'unchecked', number>>
  certificates?: Partial<Record<'total' | 'expiring' | 'pending_common', number>>
  readiness?: ReadinessItem[]
  namespaces: { id: number; name: string; cluster_name: string; projects: number }[]
  config_releases: { id: number; status: string; remark?: string; created_at: string }[]
  deployments: { id: number; status: string; service_name: string; kind: string; created_at: string }[]
}
const props = defineProps<{ environmentId: number; panelLink: EnvironmentPanelLink }>()
const session = useSession()
const data = ref<Overview>()
const error = ref('')
const loading = ref(false)
let controller: AbortController | undefined
onScopeDispose(() => controller?.abort())
async function reload() {
  controller?.abort()
  const current = new AbortController()
  controller = current
  loading.value = true
  error.value = ''
  try {
    const result = await api.get<Overview>(`/api/environments/${props.environmentId}/overview`, {}, current.signal)
    if (!current.signal.aborted) data.value = result
  } catch (e) {
    if (!current.signal.aborted) error.value = errorMessage(e, '交付概览加载失败')
  } finally {
    if (!current.signal.aborted) loading.value = false
  }
}
watch(() => props.environmentId, () => { data.value = undefined; void reload() }, { immediate: true })
defineExpose({ reload })

const inventory = computed(() => {
  if (!data.value) return []
  const { units = {}, config = {}, resources = {}, certificates = {} } = data.value
  const unitModes = [units.managed && '托管 ' + units.managed, units.image_only && '纳管 ' + units.image_only].filter((note): note is string => typeof note === 'string')
  const unitsLink = props.panelLink('units', 'units', { units_q: undefined, units_lifecycle: undefined })
  return [
    { label: '部署单元', icon: Box, count: units.total, to: unitsLink, notes: unitModes,
      alerts: [
        { count: units.draft, label: '个待核验', to: props.panelLink('units', 'units', { units_lifecycle: 'draft', units_q: undefined }) },
        { count: units.attention, label: '个发布异常', to: unitsLink },
      ] },
    { label: '已启用全局配置', icon: Tickets, count: config.enabled, to: props.panelLink('config', 'global', { system_global_state: 'enabled' }),
      notes: config.locked ? ['已锁定 ' + config.locked] : [],
      alerts: [{ count: config.sensitive_pending, label: '项敏感配置待补', to: props.panelLink('config', 'sensitive') }] },
    { label: '资源台账', icon: Connection, count: resources.total, to: props.panelLink('infra', 'resources'),
      notes: resources.unchecked ? ['未检测 ' + resources.unchecked] : [],
      alerts: [{ count: resources.failed, label: '项检测失败', to: props.panelLink('infra', 'resources') }] },
    { label: '证书', icon: Collection, count: (certificates.total || 0) + (certificates.pending_common || 0), to: props.panelLink('config', 'certificates'),
      notes: certificates.pending_common ? [certificates.pending_common + ' 个公共 KEY 待上传'] : [],
      alerts: [{ count: certificates.expiring, label: '份已到期或将在 30 天内到期', to: props.panelLink('config', 'certificates') }] },
  ]
})
const namespaceLink = computed(() => props.panelLink('infra', 'namespaces'))
const configHistory = computed(() => props.panelLink('release', 'releases'))
const releaseHistory = computed(() => session.user?.deploy_enabled && session.can('deploy.view')
  ? { path: '/releases', query: { environment_id: String(props.environmentId), tab: 'history' } } : undefined)
const activity = computed(() => {
  const batches = (data.value?.config_releases || []).map(r => ({
    key: 'config-' + r.id, type: '配置生效', title: '批次 #' + r.id + (r.remark ? ' · ' + r.remark : ''),
    icon: Document, status: r.status, time: r.created_at, to: props.panelLink('release', 'releases', { open_batch: String(r.id) }),
  }))
  const deployments = (data.value?.deployments || []).map(d => ({
    key: 'deployment-' + d.id, type: formatValue('kind', d.kind), title: d.service_name || '发布单 #' + d.id,
    icon: Box, status: d.status, time: d.created_at, to: releaseHistory.value ? '/releases/' + d.id : undefined,
  }))
  return [...batches, ...deployments].sort((a, b) => Date.parse(b.time) - Date.parse(a.time))
})
</script>

<template>
  <div class="environment-overview" :aria-busy="loading" v-loading="loading && !data">
    <el-alert v-if="error" type="error" show-icon :title="error" :closable="false">
      <el-button link @click="reload">重试</el-button>
    </el-alert>
    <template v-if="data">
      <ul class="overview-tiles" aria-label="环境资源">
        <li v-for="row in inventory" :key="row.label" class="overview-tile">
          <component :is="row.to ? RouterLink : 'div'" :to="row.to" class="tile-main">
            <span class="tile-label"><el-icon aria-hidden="true"><component :is="row.icon" /></el-icon>{{ row.label }}</span>
            <strong class="tile-count">{{ row.count ?? '—' }}</strong>
          </component>
          <div class="tile-notes">
            <template v-for="notice in row.alerts" :key="notice.label">
              <component v-if="notice.count" :is="notice.to ? RouterLink : 'span'" :to="notice.to" class="tile-alert">{{ notice.count }} {{ notice.label }}</component>
            </template>
            <span v-for="note in row.notes" :key="note">{{ note }}</span>
            <span v-if="!row.notes.length && !row.alerts.some(a => a.count)" class="tile-ok">无待处理</span>
          </div>
        </li>
      </ul>
      <div class="overview-columns">
        <EnvironmentReadiness :environment-id="environmentId" :items="data.readiness" :panel-link="panelLink" />
        <div class="overview-side">
          <section class="overview-card activity" aria-labelledby="activity-title">
            <div class="card-heading">
              <h2 id="activity-title">最近交付</h2>
              <nav v-if="configHistory || releaseHistory" aria-label="更多交付记录">
                <RouterLink v-if="configHistory" :to="configHistory">配置生效</RouterLink>
                <RouterLink v-if="releaseHistory" :to="releaseHistory">发布记录</RouterLink>
              </nav>
            </div>
            <ul v-if="activity.length" class="activity-list">
              <li v-for="item in activity.slice(0, 6)" :key="item.key">
                <div class="activity-main">
                  <component :is="item.to ? RouterLink : 'span'" :to="item.to" class="activity-title">{{ item.title }}</component>
                  <span class="activity-meta">{{ item.type }} · <time :datetime="item.time">{{ formatValue('created_at', item.time) }}</time></span>
                </div>
                <StatusTag :status="item.status" />
              </li>
            </ul>
            <p v-else class="activity-empty"><el-icon aria-hidden="true"><Clock /></el-icon>暂无交付记录</p>
          </section>
          <section class="overview-card" aria-labelledby="namespaces-title">
            <div class="card-heading">
              <h2 id="namespaces-title">命名空间<span class="num">{{ data.namespaces?.length ?? 0 }}</span></h2>
              <RouterLink v-if="namespaceLink" :to="namespaceLink">管理</RouterLink>
            </div>
            <ul v-if="data.namespaces?.length" class="namespace-list">
              <li v-for="ns in data.namespaces" :key="ns.id">
                <strong>{{ ns.name }}</strong><span>{{ ns.cluster_name }} · 授权项目 {{ ns.projects }}</span>
              </li>
            </ul>
            <p v-else class="activity-empty">尚未关联命名空间</p>
          </section>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.environment-overview { display: grid; gap: 14px; min-height: 100px; align-content: start; }
.overview-tiles { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr)); gap: 14px; margin: 0; padding: 0; list-style: none; }
.overview-tile {
  display: grid; align-content: start; gap: 8px; min-width: 0; padding: 16px 18px;
  background: var(--hi-bg-card); border: 1px solid var(--hi-border); border-radius: var(--hi-radius); box-shadow: var(--hi-shadow);
}
.overview-tile:has(a.tile-main:hover) { border-color: var(--el-color-primary-light-7); }
.tile-main { display: flex; align-items: flex-end; justify-content: space-between; gap: 10px; color: var(--hi-text-1); }
.tile-label { display: inline-flex; align-items: center; gap: 8px; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.tile-label .el-icon {
  display: inline-grid; place-items: center; width: 28px; height: 28px; border-radius: var(--hi-radius-sm);
  background: var(--el-color-primary-light-9); color: var(--el-color-primary); font-size: 15px;
}
.tile-count { font: 600 28px/1 var(--hi-font-num); font-variant-numeric: tabular-nums; }
a.tile-main:hover .tile-count { color: var(--el-color-primary); }
.tile-notes { display: flex; flex-wrap: wrap; gap: 2px 10px; min-height: 20px; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 20px; }
.tile-alert { color: var(--hi-warning-text); }
a.tile-alert:hover { text-decoration: underline; text-underline-offset: 3px; }
.tile-ok { color: var(--el-color-success-dark-2); }
.overview-columns { display: grid; grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr); gap: 14px; align-items: start; }
.overview-side { display: grid; gap: 14px; min-width: 0; }
.overview-card { min-width: 0; padding: 18px clamp(16px, 1.6vw, 24px); background: var(--hi-bg-card); border: 1px solid var(--hi-border); border-radius: var(--hi-radius); box-shadow: var(--hi-shadow); }
.overview-card :deep(h2) { display: flex; align-items: center; gap: 8px; margin: 0; color: var(--hi-text-1); font-size: 16px; line-height: 1.5; }
.card-heading { display: flex; justify-content: space-between; align-items: baseline; flex-wrap: wrap; gap: 6px 14px; margin-bottom: 8px; }
.card-heading nav { display: flex; gap: 14px; font-size: var(--hi-type-label); }
.card-heading > a { font-size: var(--hi-type-label); }
.card-heading .num {
  min-width: 22px; padding: 0 7px; border-radius: 999px; background: var(--hi-bg-soft); color: var(--hi-text-2);
  font-size: 12px; font-weight: 500; line-height: 20px; text-align: center;
}
.activity-list, .namespace-list { list-style: none; margin: 0; padding: 0; }
.activity-list li, .namespace-list li { border-top: 1px solid var(--hi-border-light); }
.activity-list li { display: flex; align-items: center; gap: 10px; padding: 10px 0; }
.activity-main { display: grid; gap: 2px; flex: 1; min-width: 0; }
.activity-title { overflow: hidden; font-weight: 500; text-overflow: ellipsis; white-space: nowrap; }
.activity-meta { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.activity-empty { display: flex; align-items: center; gap: 8px; margin: 0; padding: 14px 0 4px; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.namespace-list li { display: grid; gap: 2px; padding: 9px 0; overflow-wrap: anywhere; }
.namespace-list strong { font-weight: 500; }
.namespace-list span { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
@container environment (max-width: 900px) {
  .overview-columns { grid-template-columns: minmax(0, 1fr); }
}
@container environment (max-width: 500px) {
  .environment-overview, .overview-columns, .overview-side, .overview-tiles { gap: 10px; }
  .overview-card, .overview-tile { padding: 14px; }
}
</style>
