<script setup lang="ts">
import { computed, onScopeDispose, ref, watch, type Component } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowRight, Box, Check, CircleCheck, CircleClose, Clock, Document, InfoFilled, Warning } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { errorMessage, formatValue } from '@/domain/format'
import { xacArchitecture } from '@/domain/deployArchitecture'
import EnvironmentReadiness, { type EnvironmentPanelLink, type ReadinessItem } from './EnvironmentReadiness.vue'
import StatusTag from './StatusTag.vue'

interface Overview {
  units?: Partial<Record<'total' | 'managed' | 'image_only' | 'draft' | 'deployed' | 'in_flight' | 'attention', number>>
  config?: Partial<Record<'enabled' | 'locked' | 'sensitive_pending', number>>
  resources?: Partial<Record<'total' | 'failed' | 'unchecked', number>>
  certificates?: Partial<Record<'total' | 'expiring' | 'pending_common', number>>
  architecture?: { units: number; info_complete: number; resources_complete: number; missing: Record<string, number>; failed_resources: number }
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

// XAC's 部署配置 walks four steps: 资源申请 → 资源绑定 → 系统配置 → 应用资源. SWR's environment follows the same
// main line (基础设施 → 部署单元 → 配置 → 发布); each step says where it stands and links to its next piece of work.
type Tone = 'success' | 'warning' | 'danger' | 'neutral'
interface Step {
  key: string
  title: string
  xac: string
  tone: Tone
  state: string
  facts: { label: string; value: string; tone?: Tone }[]
  action?: { label: string; to: NonNullable<ReturnType<EnvironmentPanelLink>> }
}
const icons: Record<Tone, Component> = { success: CircleCheck, warning: Warning, danger: CircleClose, neutral: InfoFilled }
function act(label: string, to: ReturnType<EnvironmentPanelLink>) {
  return to ? { label, to } : undefined
}
const at = (tone: Tone, state: string) => ({ tone, state })
const steps = computed<Step[]>(() => {
  const d = data.value
  if (!d) return []
  const { units = {}, config = {}, resources = {}, certificates = {} } = d
  const required = (d.readiness || []).filter(item => item.required)
  const linked = required.filter(item => item.status === 'configured').length
  const checked = required.filter(item => item.status === 'configured' && item.check_status === 'success').length
  const failed = required.filter(item => item.check_status === 'failed').length + (resources.failed || 0)
  const pending = required.filter(item => item.status !== 'configured').length
  const infra: Step = {
    key: 'infra', title: '基础设施', xac: '资源申请',
    ...(failed ? at('danger', '检测失败') : pending ? at('warning', pending + ' 项待配置') : !required.length ? at('neutral', '无必需资源')
      : checked === required.length ? at('success', '已完成') : at('neutral', (required.length - checked) + ' 项待检测')),
    facts: [
      { label: '必需资源', value: required.length ? `${linked} / ${required.length} 已关联` : '无要求' },
      { label: '检测通过', value: `${checked} / ${required.length}` },
      { label: '资源台账', value: (resources.total ?? 0) + ' 项' + (resources.failed ? ` · ${resources.failed} 项检测失败` : ''), tone: resources.failed ? 'danger' : undefined },
      { label: '命名空间', value: (d.namespaces?.length ?? 0) + ' 个' },
    ],
    action: act(failed || pending ? '处理资源申请' : '查看资源台账', props.panelLink('infra', 'resources')),
  }
  const arch = d.architecture
  const total = units.total || 0
  const infoGap = arch ? arch.units - arch.info_complete : 0
  const unitsStep: Step = {
    key: 'units', title: '部署单元', xac: '资源绑定',
    ...(!total ? at('warning', '待创建') : arch?.failed_resources || units.attention ? at('danger', '需处理异常')
      : units.draft || infoGap ? at('warning', '待完善') : at('success', '已完成')),
    facts: [
      { label: '部署单元', value: total + ' 个' + (units.managed || units.image_only ? `（托管 ${units.managed || 0} · 纳管 ${units.image_only || 0}）` : '') },
      ...(arch && total ? [
        { label: '部署单元信息', value: `${arch.info_complete} / ${arch.units} 已填写`, tone: infoGap ? 'warning' as const : undefined },
        { label: '绑定资源检测', value: arch.failed_resources ? arch.failed_resources + ' 个失败' : '无失败', tone: arch.failed_resources ? 'danger' as const : undefined },
      ] : []),
      ...(units.draft ? [{ label: '待核验', value: units.draft + ' 个', tone: 'warning' as const }] : []),
    ],
    action: units.draft && !infoGap
      ? act('核验部署单元', props.panelLink('units', 'units', { units_lifecycle: 'draft', units_q: undefined }))
      : act(total ? '前往资源绑定' : '创建部署单元', props.panelLink('units', 'units', { units_q: undefined, units_lifecycle: undefined })),
  }
  const configGaps = (config.sensitive_pending || 0) + (certificates.pending_common || 0) + (certificates.expiring || 0)
  const configStep: Step = {
    key: 'config', title: '配置', xac: '系统配置',
    ...(configGaps ? at('warning', configGaps + ' 项待处理') : !config.enabled ? at('neutral', '未启用配置') : at('success', '已完成')),
    facts: [
      { label: '全局配置', value: (config.enabled ?? 0) + ' 项启用' + (config.locked ? ` · ${config.locked} 项锁定` : '') },
      { label: '敏感配置', value: config.sensitive_pending ? config.sensitive_pending + ' 项待补' : '无待补', tone: config.sensitive_pending ? 'warning' : undefined },
      { label: '证书', value: (certificates.total ?? 0) + ' 份' + (certificates.expiring ? ` · ${certificates.expiring} 份将到期` : '')
        + (certificates.pending_common ? ` · ${certificates.pending_common} 个公共 KEY 待上传` : ''), tone: certificates.expiring || certificates.pending_common ? 'warning' : undefined },
    ],
    action: config.sensitive_pending ? act('补充敏感配置', props.panelLink('config', 'sensitive'))
      : certificates.expiring || certificates.pending_common ? act('处理证书', props.panelLink('config', 'certificates'))
        : act('查看全局配置', props.panelLink('config', 'global', { system_global_state: 'enabled' })),
  }
  const last = d.config_releases?.[0]
  const releaseStep: Step = {
    key: 'release', title: '发布', xac: '配置生效',
    ...(units.attention || last?.status === 'failed' ? at('danger', '发布异常') : units.in_flight ? at('neutral', units.in_flight + ' 个进行中')
      : !total ? at('neutral', '未开始') : !last ? at('warning', '尚未生效') : at('success', '已生效')),
    facts: [
      { label: '最近生效', value: last ? `批次 #${last.id} · ${formatValue('status', last.status)}` : '暂无', tone: last?.status === 'failed' ? 'danger' : undefined },
      { label: '已发布单元', value: `${units.deployed ?? 0} / ${total}` },
      ...(units.attention ? [{ label: '发布异常', value: units.attention + ' 个单元', tone: 'danger' as const }] : []),
    ],
    action: act(last ? '前往配置生效' : '生效配置', props.panelLink('release', 'releases')),
  }
  return [infra, unitsStep, configStep, releaseStep]
})
// The step to work on next, as XAC highlights its current step.
const current = computed(() => steps.value.find(step => step.tone !== 'success')?.key)

// 部署架构 coverage: per XAC resource type, how many units bind it, in XAC's order (a meter list).
const coverage = computed(() => {
  const arch = data.value?.architecture
  if (!arch?.units) return []
  const types = xacArchitecture.filter(item => item.type && item.type in (arch.missing || {}))
  return [
    { key: 'info', name: '部署单元信息', label: '项目ID · OP账号 · 模板租户', value: arch.info_complete, verb: '已填写' },
    ...types.map(item => ({ key: item.key, name: item.key, label: item.label, value: arch.units - (arch.missing[item.type!] || 0), verb: '已关联' })),
  ].map(row => ({ ...row, share: Math.round((row.value / arch.units) * 100) }))
})
const unitsLink = computed(() => props.panelLink('units', 'units', { units_q: undefined, units_lifecycle: undefined }))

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
      <ol class="overview-steps" aria-label="交付进度">
        <li v-for="(step, index) in steps" :key="step.key" class="overview-step" :class="{ current: step.key === current }"
          :data-state="step.tone" :aria-current="step.key === current ? 'step' : undefined" :aria-labelledby="'step-' + step.key">
          <header>
            <span class="step-index" aria-hidden="true"><el-icon v-if="step.tone === 'success'"><Check /></el-icon><template v-else>{{ index + 1 }}</template></span>
            <h2 :id="'step-' + step.key">{{ step.title }}<small>XAC {{ step.xac }}</small></h2>
            <span class="step-state" :data-tone="step.tone"><el-icon aria-hidden="true"><component :is="icons[step.tone]" /></el-icon>{{ step.state }}</span>
          </header>
          <dl class="step-facts">
            <div v-for="fact in step.facts" :key="fact.label">
              <dt>{{ fact.label }}</dt><dd :data-tone="fact.tone">{{ fact.value }}</dd>
            </div>
          </dl>
          <RouterLink v-if="step.action" :to="step.action.to" class="step-action" :aria-label="step.title + '，' + step.action.label">
            {{ step.action.label }}<el-icon aria-hidden="true"><ArrowRight /></el-icon>
          </RouterLink>
        </li>
      </ol>
      <div class="overview-columns">
        <div class="overview-main">
          <EnvironmentReadiness :environment-id="environmentId" :items="data.readiness" :panel-link="panelLink" />
          <section v-if="coverage.length" class="overview-card" aria-labelledby="architecture-title">
            <div class="card-heading">
              <h2 id="architecture-title">部署架构<span class="num">{{ data.architecture?.units }}</span></h2>
              <RouterLink v-if="unitsLink" :to="unitsLink">前往资源绑定</RouterLink>
            </div>
            <p class="card-note">每个部署单元的 XAC 部署单元信息与关联资源。未关联的类型若单元不使用可保持空缺。</p>
            <ul class="coverage-list" aria-label="部署架构完成度">
              <li v-for="row in coverage" :key="row.key">
                <span class="coverage-name"><span>{{ row.name }}</span><small>{{ row.label }}</small></span>
                <span class="coverage-bar" role="meter" aria-valuemin="0" :aria-valuemax="data.architecture?.units" :aria-valuenow="row.value"
                  :aria-label="`${row.name} ${row.verb} ${row.value} / ${data.architecture?.units} 个部署单元`" :title="row.share + '%'">
                  <span :style="{ width: row.share + '%' }" />
                </span>
                <span class="coverage-figure num">{{ row.value }} / {{ data.architecture?.units }}</span>
              </li>
            </ul>
          </section>
        </div>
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
.overview-steps {
  display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px; margin: 0; padding: 0; list-style: none; counter-reset: step;
}
.overview-step {
  position: relative; display: grid; grid-template-rows: auto 1fr auto; gap: 12px; min-width: 0; padding: 16px 18px 14px;
  background: var(--hi-bg-card); border: 1px solid var(--hi-border); border-radius: var(--hi-radius); box-shadow: var(--hi-shadow);
}
.overview-step.current { border-color: var(--el-color-primary-light-5); box-shadow: 0 0 0 1px var(--el-color-primary-light-7), var(--hi-shadow); }
.overview-step header { display: grid; grid-template-columns: auto minmax(0, 1fr); grid-template-areas: 'index title' 'index state'; column-gap: 10px; row-gap: 2px; align-items: center; }
.step-index {
  grid-area: index; display: inline-grid; place-items: center; width: 28px; height: 28px; border-radius: 50%;
  border: 1px solid var(--hi-border); color: var(--hi-text-2); font: 600 13px/1 var(--hi-font-num);
}
.overview-step.current .step-index { border-color: var(--el-color-primary); background: var(--el-color-primary); color: #fff; }
.overview-step[data-state='success'] .step-index { border-color: var(--el-color-success); color: var(--el-color-success-dark-2); }
.overview-step h2 { grid-area: title; display: flex; align-items: baseline; gap: 8px; margin: 0; color: var(--hi-text-1); font-size: 15px; line-height: 1.4; }
.overview-step h2 small { color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: 400; }
.step-state { grid-area: state; display: inline-flex; align-items: center; gap: 4px; font-size: var(--hi-type-caption); }
.step-facts { display: grid; gap: 6px; margin: 0; align-content: start; }
.step-facts div { display: flex; justify-content: space-between; gap: 10px; min-width: 0; font-size: var(--hi-type-label); line-height: 1.5; }
.step-facts dt { flex: none; color: var(--hi-text-3); }
.step-facts dd { margin: 0; min-width: 0; color: var(--hi-text-1); text-align: right; overflow-wrap: anywhere; }
.step-action { display: inline-flex; align-items: center; gap: 3px; width: fit-content; min-height: 28px; font-size: var(--hi-type-label); }
[data-tone='success'] { color: var(--el-color-success-dark-2); }
[data-tone='warning'] { color: var(--hi-warning-text); }
[data-tone='danger'] { color: var(--el-color-danger-dark-2); }
.step-state[data-tone='neutral'] { color: var(--hi-text-3); }
.overview-columns { display: grid; grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr); gap: 14px; align-items: start; }
.overview-main, .overview-side { display: grid; gap: 14px; min-width: 0; }
.overview-card { min-width: 0; padding: 18px clamp(16px, 1.6vw, 24px); background: var(--hi-bg-card); border: 1px solid var(--hi-border); border-radius: var(--hi-radius); box-shadow: var(--hi-shadow); }
.overview-card :deep(h2) { display: flex; align-items: center; gap: 8px; margin: 0; color: var(--hi-text-1); font-size: 16px; line-height: 1.5; }
.card-heading { display: flex; justify-content: space-between; align-items: baseline; flex-wrap: wrap; gap: 6px 14px; margin-bottom: 8px; }
.card-heading nav { display: flex; gap: 14px; font-size: var(--hi-type-label); }
.card-heading > a { font-size: var(--hi-type-label); }
.card-heading .num {
  min-width: 22px; padding: 0 7px; border-radius: 999px; background: var(--hi-bg-soft); color: var(--hi-text-2);
  font-size: 12px; font-weight: 500; line-height: 20px; text-align: center;
}
.card-note { margin: 0 0 6px; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 1.6; }
.coverage-list { list-style: none; margin: 0; padding: 0; }
.coverage-list li { display: grid; grid-template-columns: minmax(150px, 1.1fr) minmax(80px, 2fr) 64px; align-items: center; gap: 12px; padding: 7px 0; }
.coverage-list li + li { border-top: 1px solid var(--hi-border-light); }
.coverage-name { display: grid; min-width: 0; font-size: var(--hi-type-label); }
.coverage-name small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.coverage-bar { display: block; height: 8px; border-radius: 999px; background: var(--el-color-primary-light-9); overflow: hidden; }
.coverage-bar span { display: block; height: 100%; border-radius: 999px; background: var(--el-color-primary); }
.coverage-figure { color: var(--hi-text-2); font-size: var(--hi-type-label); font-variant-numeric: tabular-nums; text-align: right; }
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
@container environment (max-width: 1100px) {
  .overview-steps { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@container environment (max-width: 900px) {
  .overview-columns { grid-template-columns: minmax(0, 1fr); }
}
@container environment (max-width: 500px) {
  .environment-overview, .overview-columns, .overview-side, .overview-main, .overview-steps { gap: 10px; }
  .overview-steps { grid-template-columns: minmax(0, 1fr); }
  .overview-card, .overview-step { padding: 14px; }
  .coverage-list li { grid-template-columns: minmax(0, 1fr) 56px; }
  .coverage-bar { grid-column: 1 / -1; grid-row: 2; }
}
</style>
