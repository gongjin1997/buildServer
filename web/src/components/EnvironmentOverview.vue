<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowRight, Box, Clock, Collection, Connection, Document, Tickets } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { errorMessage, formatValue } from '@/domain/format'
import EnvironmentReadiness, { type EnvironmentPanelLink, type ReadinessItem } from './EnvironmentReadiness.vue'
import StatusTag from './StatusTag.vue'

interface Overview {
  units?: Partial<Record<'total' | 'managed' | 'image_only' | 'inventory' | 'draft' | 'attention', number>>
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
  const unitModes = [units.managed && '托管 ' + units.managed, units.image_only && '纳管 ' + units.image_only,
    units.inventory && 'CAE 台账 ' + units.inventory].filter((note): note is string => typeof note === 'string')
  const unitsLink = props.panelLink('units', 'units', { units_q: undefined, units_lifecycle: undefined })
  return [
    { label: '部署单元', icon: Box, count: units.total, to: unitsLink, notes: unitModes,
      alerts: [
        { count: units.draft, label: '个待核验', to: props.panelLink('units', 'units', { units_lifecycle: 'draft', units_q: undefined }) },
        { count: units.attention, label: '个发布异常', to: unitsLink },
      ] },
    { label: '已启用配置', icon: Tickets, count: config.enabled, to: props.panelLink('config', 'global'),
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
      <div class="overview-columns">
        <EnvironmentReadiness :items="data.readiness" :panel-link="panelLink" />
        <section class="overview-card" aria-labelledby="inventory-title">
          <h2 id="inventory-title">环境资源</h2>
          <ul class="inventory-list">
            <li v-for="row in inventory" :key="row.label">
              <component :is="row.to ? RouterLink : 'div'" :to="row.to" class="inventory-row">
                <el-icon class="inventory-icon" aria-hidden="true"><component :is="row.icon" /></el-icon>
                <span>{{ row.label }}</span><strong class="num">{{ row.count ?? '—' }}</strong>
                <el-icon v-if="row.to" class="inventory-arrow" aria-hidden="true"><ArrowRight /></el-icon>
              </component>
              <div v-if="row.notes.length || row.alerts.some(a => a.count)" class="inventory-notes">
                <span v-for="note in row.notes" :key="note">{{ note }}</span>
                <template v-for="notice in row.alerts" :key="notice.label">
                  <component v-if="notice.count" :is="notice.to ? RouterLink : 'span'" :to="notice.to" class="inventory-notice">
                    {{ notice.count }} {{ notice.label }}
                  </component>
                </template>
              </div>
            </li>
          </ul>
          <div class="namespace-footer">
            <details v-if="data.namespaces?.length">
              <summary>命名空间 <span class="num">{{ data.namespaces.length }}</span></summary>
              <ul class="namespace-list">
                <li v-for="ns in data.namespaces" :key="ns.id">
                  <strong class="mono">{{ ns.name }}</strong><span>{{ ns.cluster_name }} · 授权项目 {{ ns.projects }}</span>
                </li>
              </ul>
            </details>
            <span v-else>尚未关联命名空间</span>
            <RouterLink v-if="namespaceLink" :to="namespaceLink" aria-label="管理命名空间">管理命名空间</RouterLink>
          </div>
        </section>
      </div>
      <section class="overview-card activity" aria-labelledby="activity-title">
        <div class="activity-heading">
          <h2 id="activity-title">最近交付记录</h2>
          <nav v-if="configHistory || releaseHistory" aria-label="更多交付记录">
            <RouterLink v-if="configHistory" :to="configHistory">配置生效记录</RouterLink>
            <RouterLink v-if="releaseHistory" :to="releaseHistory">发布记录</RouterLink>
          </nav>
        </div>
        <ul v-if="activity.length" class="activity-list">
          <li v-for="item in activity" :key="item.key">
            <span class="activity-type"><el-icon aria-hidden="true"><component :is="item.icon" /></el-icon>{{ item.type }}</span>
            <component :is="item.to ? RouterLink : 'span'" :to="item.to" class="activity-title">{{ item.title }}</component>
            <StatusTag :status="item.status" />
            <time :datetime="item.time">{{ formatValue('created_at', item.time) }}</time>
          </li>
        </ul>
        <p v-else class="activity-empty"><el-icon aria-hidden="true"><Clock /></el-icon>当前环境暂无交付记录</p>
      </section>
    </template>
  </div>
</template>

<style scoped>
.environment-overview { display: grid; gap: 14px; min-height: 100px; align-content: start; }
.overview-columns { display: grid; grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr); gap: 14px; align-items: start; }
.overview-card { min-width: 0; padding: 20px clamp(16px, 1.65vw, 26px); background: var(--hi-bg-card); border: 1px solid var(--hi-border); border-radius: var(--hi-radius); box-shadow: var(--hi-shadow); }
.overview-card :deep(h2) { margin: 0; color: var(--hi-text-1); font-size: 18px; line-height: 1.5; }
.inventory-list, .namespace-list, .activity-list { list-style: none; margin: 0; padding: 0; }
.inventory-list { margin-top: 8px; }
.inventory-list li + li, .namespace-footer, .activity-list li, .activity-empty { border-top: 1px solid var(--hi-border-light); }
.inventory-row { display: flex; align-items: center; gap: 11px; min-height: 50px; color: var(--hi-text-1); font-weight: 500; }
a.inventory-row:hover { color: var(--el-color-primary); }
.inventory-icon { flex: none; width: 30px; height: 30px; font-size: 17px; border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); color: var(--hi-text-2); }
.inventory-row strong { margin-left: auto; font-size: 22px; line-height: 1.3; }
.inventory-arrow { color: var(--hi-text-3); font-size: 12px; }
.inventory-notes { display: flex; flex-wrap: wrap; gap: 2px 10px; margin: -4px 0 10px 41px; font-size: 13px; color: var(--hi-text-2); }
.inventory-notice { color: var(--hi-warning-text); }
a.inventory-notice { text-decoration: underline; text-underline-offset: 3px; }
.namespace-footer, .activity-heading, .activity-heading nav { display: flex; justify-content: space-between; align-items: baseline; flex-wrap: wrap; gap: 6px 14px; }
.namespace-footer { padding-top: 12px; color: var(--hi-text-2); font-size: 13px; }
.namespace-footer details { flex: 1 1 160px; min-width: 0; }
.namespace-footer summary { width: fit-content; cursor: pointer; font-weight: 500; }
.namespace-footer .num { margin-left: 3px; }
.namespace-list li { display: grid; gap: 2px; margin-top: 8px; overflow-wrap: anywhere; }
.activity-heading { margin-bottom: 12px; }
.activity-heading nav { font-size: 13px; }
.activity-list li { display: grid; grid-template-columns: 110px minmax(0, 1fr) auto 145px; align-items: center; gap: 10px; padding: 12px 0; }
.activity-list li:last-child { padding-bottom: 0; }
.activity-type, .activity-empty { display: flex; align-items: center; gap: 8px; color: var(--hi-text-2); }
.activity-type, .activity-list time { font-size: 13px; }
.activity-title { overflow-wrap: anywhere; font-weight: 500; }
.activity-list time { justify-self: end; color: var(--hi-text-2); }
.activity-empty { margin: 0; padding: 20px 0 4px; }
.activity-empty .el-icon { font-size: 18px; }
@container environment (max-width: 740px) {
  .overview-columns { grid-template-columns: minmax(0, 1fr); }
}
@container environment (max-width: 500px) {
  .environment-overview, .overview-columns { gap: 10px; }
  .overview-card { padding: 15px 14px; }
  .activity-list li { grid-template-columns: minmax(0, 1fr) auto; gap: 5px 10px; }
  .activity-type { grid-column: 1; }
  .activity-list .status-tag { grid-column: 2; grid-row: 1; }
  .activity-title { grid-column: 1 / -1; grid-row: 2; }
  .activity-list time { grid-column: 1 / -1; justify-self: start; }
  .activity-heading a, .namespace-footer a, .namespace-footer summary { display: inline-flex; align-items: center; min-height: 36px; }
  .namespace-footer summary { display: list-item; line-height: 36px; }
}
</style>
