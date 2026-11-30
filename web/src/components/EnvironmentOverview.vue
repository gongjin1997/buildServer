<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ArrowRight, Box, Collection, Connection, Tickets } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import { errorMessage, formatValue } from '@/domain/format'
import StatusTag from '@/components/StatusTag.vue'

// The overview follows the delivery main line: infrastructure ready → units arranged → configuration
// complete → released. Each card links to the tab where the gap is fixed.
interface ReadinessItem {
  key: string; type: string; label: string; status: string; required?: boolean; check_status?: string; reason?: string; target?: string
}
interface EnvironmentOverview {
  units?: Partial<Record<'total' | 'managed' | 'image_only' | 'attention' | 'draft', number>>
  config?: Partial<Record<'enabled' | 'locked' | 'sensitive_pending', number>>
  resources?: Partial<Record<'total' | 'failed' | 'unchecked', number>>
  certificates?: Record<string, number>
  readiness: ReadinessItem[]; namespaces: {id: number; name: string; cluster_name?: string; projects: number}[]
  config_releases: {id: number; status: string; remark?: string; created_at: string}[]
  deployments: {id: number; status: string; service_name?: string; kind: string; created_at: string}[]
}
const props = defineProps<{ environmentId: number }>()
const route = useRoute()
const data = ref<EnvironmentOverview>()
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
    const result = await api.get<EnvironmentOverview>(`/api/environments/${props.environmentId}/overview`, {}, current.signal)
    if (!current.signal.aborted) {
      data.value = { ...result, readiness: result.readiness || [], namespaces: result.namespaces || [],
        config_releases: result.config_releases || [], deployments: result.deployments || [] }
    }
  } catch (e) {
    if (!current.signal.aborted) error.value = errorMessage(e, '环境概览加载失败')
  } finally {
    if (!current.signal.aborted) loading.value = false
  }
}
watch(() => props.environmentId, reload, { immediate: true })
defineExpose({ reload })

function at(tab: string, panel?: string) {
  return { query: { ...route.query, tab, panel } }
}
const metrics = computed(() => {
  const d = data.value
  if (!d) return []
  const units = d.units || {}, config = d.config || {}, resources = d.resources || {}, certs = d.certificates || {}
  return [
    { key: 'units', label: '部署单元', value: units.total ?? 0, icon: Box, tone: 'indigo', to: at('units', 'units'),
      detail: `托管 ${units.managed ?? 0} · 纳管 ${units.image_only ?? 0}${units.draft ? ` · 待核验 ${units.draft}` : ''}${units.attention ? ` · 待处理 ${units.attention}` : ''}`,
      alert: !!units.attention || !!units.draft },
    { key: 'config', label: '已启用配置', value: config.enabled ?? 0, icon: Tickets, tone: 'teal', to: at('config', config.sensitive_pending ? 'sensitive' : 'global'),
      detail: `锁定 ${config.locked ?? 0}${config.sensitive_pending ? ` · 敏感待补 ${config.sensitive_pending}` : ''}`, alert: !!config.sensitive_pending },
    { key: 'resources', label: '中间件资源', value: resources.total ?? 0, icon: Connection, tone: 'blue', to: at('infra', 'resources'),
      detail: resources.failed ? `检测失败 ${resources.failed}` : resources.unchecked ? `未检测 ${resources.unchecked}` : '均已检测', alert: !!resources.failed },
    { key: 'certificates', label: '证书', value: certs.total ?? 0, icon: Collection, tone: 'amber', to: at('infra', 'certificates'),
      detail: certs.expiring ? `30 天内到期 ${certs.expiring}` : '无临期证书', alert: !!certs.expiring },
  ]
})
const readinessText: Record<string, string> = { configured: '已就绪', missing: '待配置', optional: '可选', unsupported: '暂不支持' }
function readinessType(item: ReadinessItem) {
  if (item.status === 'configured') return item.check_status === 'failed' ? 'warning' : 'success'
  return item.status === 'missing' && item.required ? 'danger' : 'info'
}
function fixLink(item: ReadinessItem) {
  if (item.type === 'image_secret') return at('infra', 'preparations')
  if (item.type === 'swr') return at('infra', 'registry')
  if (item.type === 'cluster' || item.type === 'namespace') return at('infra', 'namespaces')
  return at('infra', 'resources')
}
const pending = computed(() => (data.value?.readiness || []).filter((item: ReadinessItem) => item.required && item.status !== 'configured').length)
</script>

<template>
  <div class="environment-overview stack" v-loading="loading && !data">
    <el-alert v-if="error" type="error" show-icon :title="error" :closable="false"><el-button link @click="reload">重试</el-button></el-alert>
    <template v-if="data">
      <div class="overview-metrics">
        <RouterLink v-for="m in metrics" :key="m.key" class="overview-metric" :data-tone="m.tone" :to="m.to">
          <span class="metric-icon"><el-icon><component :is="m.icon" /></el-icon></span>
          <span class="metric-body">
            <span class="metric-label">{{ m.label }}</span>
            <b class="metric-value">{{ m.value }}</b>
            <small :class="{ attention: m.alert }">{{ m.detail }}</small>
          </span>
          <el-icon class="metric-arrow"><ArrowRight /></el-icon>
        </RouterLink>
      </div>
      <div class="overview-pair">
        <section class="hi-card overview-readiness" aria-labelledby="overview-readiness-title">
          <div class="panel-heading">
            <h3 id="overview-readiness-title">交付就绪</h3>
            <span class="muted">{{ pending ? `${pending} 项必需资源待处理` : '必需资源均已就绪' }}</span>
          </div>
          <ul v-if="data.readiness.length" class="readiness-list">
            <li v-for="item in data.readiness" :key="item.key">
              <div class="readiness-name">
                <b>{{ item.label }}</b>
                <small v-if="item.required" class="muted">必需</small>
              </div>
              <span class="readiness-target" :title="item.target || ''">{{ item.target || '—' }}</span>
              <el-tag size="small" effect="light" :type="readinessType(item)" disable-transitions>
                {{ readinessText[item.status] || item.status }}
              </el-tag>
              <span class="readiness-reason muted">{{ item.check_status === 'failed' ? '连通检测失败' : item.reason }}</span>
              <RouterLink v-if="item.status !== 'configured' || item.check_status === 'failed'" class="readiness-fix" :to="fixLink(item)">去处理</RouterLink>
            </li>
          </ul>
          <p v-else class="muted">当前环境没有资源要求。</p>
        </section>
        <section class="hi-card overview-namespaces" aria-labelledby="overview-namespaces-title">
          <div class="panel-heading">
            <h3 id="overview-namespaces-title">命名空间</h3>
            <RouterLink :to="at('infra', 'namespaces')">管理</RouterLink>
          </div>
          <ul v-if="data.namespaces.length" class="namespace-list">
            <li v-for="ns in data.namespaces" :key="ns.id">
              <b class="mono">{{ ns.name }}</b>
              <span class="muted">{{ ns.cluster_name }} · 授权项目 {{ ns.projects }}</span>
            </li>
          </ul>
          <p v-else class="muted">尚未关联命名空间。<RouterLink :to="at('infra', 'namespaces')">去关联</RouterLink></p>
        </section>
      </div>
      <div class="overview-pair">
        <section class="hi-card" aria-labelledby="overview-releases-title">
          <div class="panel-heading">
            <h3 id="overview-releases-title">最近配置生效</h3>
            <RouterLink :to="at('release', 'releases')">查看全部</RouterLink>
          </div>
          <ul v-if="data.config_releases.length" class="activity-list">
            <li v-for="r in data.config_releases" :key="r.id">
              <span>批次 #{{ r.id }}<template v-if="r.remark"> · {{ r.remark }}</template></span>
              <StatusTag :status="r.status" />
              <span class="muted">{{ formatValue('created_at', r.created_at) }}</span>
            </li>
          </ul>
          <p v-else class="muted">暂无配置生效记录。</p>
        </section>
        <section class="hi-card" aria-labelledby="overview-deployments-title">
          <div class="panel-heading">
            <h3 id="overview-deployments-title">最近发布</h3>
            <RouterLink to="/releases">发布中心</RouterLink>
          </div>
          <ul v-if="data.deployments.length" class="activity-list">
            <li v-for="d in data.deployments" :key="d.id">
              <RouterLink :to="`/releases/${d.id}`">{{ d.service_name }} · {{ formatValue('kind', d.kind) }}</RouterLink>
              <StatusTag :status="d.status" />
              <span class="muted">{{ formatValue('created_at', d.created_at) }}</span>
            </li>
          </ul>
          <p v-else class="muted">暂无发布记录。</p>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.overview-metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
  gap: 14px;
}
.overview-metric {
  --metric-color: var(--el-color-primary);
  --metric-bg: var(--el-color-primary-light-9);
  display: grid;
  grid-template-columns: auto 1fr auto;
  gap: 12px;
  align-items: center;
  min-width: 0;
  padding: 18px;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius);
  color: var(--hi-text-2);
  text-decoration: none;
  transition: border-color 0.15s, box-shadow 0.2s;
}
.overview-metric[data-tone='indigo'] { --metric-color: #5b4fe0; --metric-bg: #efedfd; }
.overview-metric[data-tone='teal'] { --metric-color: #0b8585; --metric-bg: #e3f4f3; }
.overview-metric[data-tone='amber'] { --metric-color: #d26a0b; --metric-bg: #fef1e2; }
.overview-metric:hover { border-color: var(--el-color-primary-light-7); box-shadow: var(--hi-shadow-hover); }
.metric-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  border-radius: 10px;
  background: var(--metric-bg);
  color: var(--metric-color);
  font-size: 20px;
}
.metric-body { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.metric-label { font-size: 13px; }
.metric-value { font-size: 24px; line-height: 30px; color: var(--hi-text-1); font-weight: 600; }
.metric-body small { font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.metric-body small.attention { color: var(--el-color-danger); }
.metric-arrow { color: var(--hi-text-3); }
.overview-pair {
  display: grid;
  grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr);
  gap: 14px;
}
.overview-pair > .hi-card { min-width: 0; }
.readiness-list, .namespace-list, .activity-list { list-style: none; margin: 0; padding: 0; }
.readiness-list li {
  display: grid;
  grid-template-columns: minmax(110px, 0.9fr) minmax(0, 1fr) auto minmax(0, 1.4fr) auto;
  gap: 10px;
  align-items: center;
  padding: 10px 0;
  border-top: 1px solid var(--hi-border-light);
}
.readiness-list li:first-child, .namespace-list li:first-child, .activity-list li:first-child { border-top: 0; }
.readiness-name { display: flex; align-items: baseline; gap: 6px; min-width: 0; }
.readiness-target, .readiness-reason { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
.readiness-fix { white-space: nowrap; }
.namespace-list li, .activity-list li {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 12px;
  padding: 10px 0;
  border-top: 1px solid var(--hi-border-light);
}
.activity-list li > :first-child { flex: 1 1 200px; min-width: 0; }
@media (max-width: 960px) {
  .overview-pair { grid-template-columns: 1fr; }
}
@media (max-width: 767px) {
  .overview-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
  .overview-metric { grid-template-columns: minmax(0, 1fr); padding: 12px; gap: 6px; }
  .overview-metric .metric-icon, .overview-metric .metric-arrow { display: none; }
  .metric-value { font-size: 20px; line-height: 26px; }
  .readiness-list li { grid-template-columns: minmax(0, 1fr) auto; }
  .readiness-target, .readiness-reason { grid-column: 1 / -1; white-space: normal; }
}
</style>
