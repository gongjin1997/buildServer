<script setup lang="ts">
import { computed, onScopeDispose, ref, watch, type Component } from 'vue'
import { RouterLink } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowRight, Box, Check, CircleCheck, CircleClose, Clock, Document, InfoFilled, Warning } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import { useSession } from '@/stores/session'
import { errorMessage, formatValue } from '@/domain/format'
import type { ApprovalHours } from '@/domain/approvalHours'
import EnvironmentReadiness, { type EnvironmentPanelLink, type ReadinessItem } from './EnvironmentReadiness.vue'
import StatusTag from './StatusTag.vue'

interface OverviewNamespace {
  id: number
  name: string
  cluster_name: string
  projects: number
  tier?: string
  /** The namespace's latest cluster API check. */
  check_status?: string
  check_message?: string
  checked_at?: string
  /** Approvals a release into the namespace needs (production always needs at least one). */
  approvals?: number
  admin_approval?: boolean
  /** Set when approval applies only to releases submitted within these 工作时间 (never on production). */
  approval_hours?: ApprovalHours
}
interface Overview {
  units?: Partial<Record<'total' | 'managed' | 'image_only' | 'draft' | 'deployed' | 'in_flight' | 'attention', number>>
  config?: Partial<Record<'enabled' | 'sensitive_pending', number>>
  resources?: Partial<Record<'total' | 'failed' | 'unchecked', number>>
  certificates?: Partial<Record<'total' | 'expiring' | 'pending_common', number>>
  architecture?: { units: number; info_complete: number; resources_complete: number; missing: Record<string, number>; failed_resources: number }
  readiness?: ReadinessItem[]
  namespaces: OverviewNamespace[]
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

// 检测 on the 基础设施 step checks every configured required resource and each associated namespace at once.
const canCheck = computed(() => session.environment(props.environmentId, 'environment.config'))
const checkable = computed(() => !!data.value && (!!data.value.namespaces?.length ||
  (data.value.readiness || []).some(item => item.required && item.status === 'configured')))
const checking = ref(false)
const checkHint = computed(() => !canCheck.value ? '需要环境配置权限' : !checkable.value ? '尚未关联集群、命名空间或必需资源' : '检测集群、全部命名空间和已关联的必需资源')
async function runChecks() {
  if (checking.value || !canCheck.value || !checkable.value) return
  checking.value = true
  try {
    const result = await api.post(`/api/environments/${props.environmentId}/checks/run`)
    const parts = [result.success + ' 项通过', ...(result.failed ? [result.failed + ' 项失败'] : []), ...(result.skipped ? [result.skipped + ' 项因检测过于频繁未执行'] : [])]
    ElMessage({ type: result.failed ? 'warning' : result.skipped ? 'info' : 'success', message: '检测完成：' + parts.join('，') })
    await reload()
  } catch (e) {
    ElMessage.error(errorMessage(e, '检测失败'))
  } finally {
    checking.value = false
  }
}

// The environment's main line has four steps (基础设施 → 部署单元 → 配置 → 发布), each with the work it covers (资源申请,
// 资源绑定, 系统配置, 配置生效); each step says where it stands and links to its next piece of work.
type Tone = 'success' | 'warning' | 'danger' | 'neutral'
interface Fact {
  label: string
  value: string
  tone?: Tone
  /** A second line under the fact, such as why a check failed; cut to one line, in full on hover. */
  detail?: string
  title?: string
  to?: ReturnType<EnvironmentPanelLink>
}
interface Step {
  key: string
  title: string
  /** The work the step covers. */
  hint: string
  tone: Tone
  state: string
  facts: Fact[]
  action?: { label: string; to: NonNullable<ReturnType<EnvironmentPanelLink>> }
}
const icons: Record<Tone, Component> = { success: CircleCheck, warning: Warning, danger: CircleClose, neutral: InfoFilled }
function act(label: string, to: ReturnType<EnvironmentPanelLink>) {
  return to ? { label, to } : undefined
}
const at = (tone: Tone, state: string) => ({ tone, state })
const checkedTime = (value?: string) => value ? '检测于 ' + formatValue('checked_at', value) : undefined
// One line per required resource: whether it is linked and what its latest check found, with the reason under it. The
// namespace line covers every associated namespace; the cluster line may come from the connection test of 集群连接.
function requirementFact(item: ReadinessItem): Fact {
  const label = item.label
  const checkedAt = checkedTime(item.checked_at)
  if (item.key === 'namespace' && item.namespace_count !== undefined) {
    const total = item.namespace_count, checked = item.checked_namespace_count ?? 0
    if (!total) return { label, value: '尚未关联', tone: 'warning' }
    if (item.check_status === 'failed') return { label, value: `检测失败（${item.failed_namespace_count ?? 1} / ${total}）`, tone: 'danger', detail: item.check_message || '原因未记录' }
    if (item.check_status === 'success') return { label, value: `${total} / ${total} 检测通过`, tone: 'success' }
    return { label, value: `${checked} / ${total} 已检测` }
  }
  if (item.status !== 'configured') {
    return { label, value: item.status === 'unsupported' ? '暂不支持' : '待配置', tone: 'warning',
      detail: item.reason && item.reason !== '尚未选择可用资源' ? item.reason : undefined }
  }
  if (item.check_status === 'failed') return { label, value: '检测失败', tone: 'danger', detail: item.check_message || '原因未记录', title: checkedAt }
  if (item.check_status === 'success') {
    return { label, value: '检测通过', tone: 'success', detail: item.check_source === 'connection' ? '集群连接测试通过' : undefined, title: checkedAt }
  }
  return { label, value: '未检测' }
}
const steps = computed<Step[]>(() => {
  const d = data.value
  if (!d) return []
  const { units = {}, config = {}, resources = {}, certificates = {} } = d
  const required = (d.readiness || []).filter(item => item.required)
  const checked = required.filter(item => item.status === 'configured' && item.check_status === 'success').length
  const failed = required.filter(item => item.check_status === 'failed').length + (resources.failed || 0)
  const pending = required.filter(item => item.status !== 'configured').length
  const infra: Step = {
    key: 'infra', title: '基础设施', hint: '资源申请',
    ...(failed ? at('danger', '检测失败') : pending ? at('warning', pending + ' 项待配置') : !required.length ? at('neutral', '无必需资源')
      : checked === required.length ? at('success', '已完成') : at('neutral', (required.length - checked) + ' 项待检测')),
    facts: [
      ...(required.length ? required.slice(0, 3).map(requirementFact) : [{ label: '必需资源', value: '无要求' }]),
      ...(required.length > 3 ? [{ label: '其他必需资源', value: `${required.slice(3).filter(item => item.check_status === 'success').length} / ${required.length - 3} 检测通过` }] : []),
      { label: '资源台账', value: (resources.total ?? 0) + ' 项' + (resources.failed ? ` · ${resources.failed} 项检测失败` : ''), tone: resources.failed ? 'danger' : undefined },
    ],
    action: act(failed || pending ? '处理资源申请' : '查看资源台账', props.panelLink('infra', 'resources')),
  }
  const arch = d.architecture
  const total = units.total || 0
  const infoGap = arch ? arch.units - arch.info_complete : 0
  const unitsStep: Step = {
    key: 'units', title: '部署单元', hint: '资源绑定',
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
    key: 'config', title: '配置', hint: '系统配置',
    ...(configGaps ? at('warning', configGaps + ' 项待处理') : !config.enabled ? at('neutral', '未启用配置') : at('success', '已完成')),
    facts: [
      { label: '全局配置', value: (config.enabled ?? 0) + ' 项启用' },
      { label: '敏感配置', value: config.sensitive_pending ? config.sensitive_pending + ' 项待补' : '无待补', tone: config.sensitive_pending ? 'warning' : undefined },
      { label: '证书', value: (certificates.total ?? 0) + ' 份' + (certificates.expiring ? ` · ${certificates.expiring} 份将到期` : '')
        + (certificates.pending_common ? ` · ${certificates.pending_common} 个公共 KEY 待上传` : ''), tone: certificates.expiring || certificates.pending_common ? 'warning' : undefined },
    ],
    action: config.sensitive_pending ? act('补充敏感配置', props.panelLink('config', 'sensitive'))
      : certificates.expiring || certificates.pending_common ? act('处理证书', props.panelLink('config', 'certificates'))
        : act('查看全局配置', props.panelLink('config', 'global', { system_global_state: 'enabled' })),
  }
  const last = d.config_releases?.[0]
  const namespaces = d.namespaces || []
  const approvals = namespaces.filter(ns => (ns.approvals ?? 0) > 0).length
  const byHours = namespaces.filter(ns => (ns.approvals ?? 0) > 0 && ns.approval_hours).length
  const releaseStep: Step = {
    key: 'release', title: '发布', hint: '配置生效',
    ...(units.attention || last?.status === 'failed' ? at('danger', '发布异常') : units.in_flight ? at('neutral', units.in_flight + ' 个进行中')
      : !total ? at('neutral', '未开始') : !last ? at('warning', '尚未生效') : at('success', '已生效')),
    facts: [
      { label: '最近生效', value: last ? `批次 #${last.id} · ${formatValue('status', last.status)}` : '暂无', tone: last?.status === 'failed' ? 'danger' : undefined },
      { label: '已发布单元', value: `${units.deployed ?? 0} / ${total}` },
      ...(namespaces.length ? [{ label: '发布审批', value: `${approvals} / ${namespaces.length} 个命名空间需审批` + (byHours ? `（${byHours} 个仅工作时间）` : ''), to: props.panelLink('release', 'approvals') }] : []),
      ...(units.attention ? [{ label: '发布异常', value: units.attention + ' 个单元', tone: 'danger' as const }] : []),
    ],
    action: act(last ? '前往配置生效' : '生效配置', props.panelLink('release', 'releases')),
  }
  return [infra, unitsStep, configStep, releaseStep]
})
// The step to work on next is highlighted.
const current = computed(() => steps.value.find(step => step.tone !== 'success')?.key)


const namespaceLink = computed(() => props.panelLink('infra', 'namespaces'))
function namespaceCheck(ns: OverviewNamespace): { label: string; tone?: Tone; title?: string } {
  const title = [ns.check_message, checkedTime(ns.checked_at)].filter(Boolean).join(' · ') || undefined
  if (ns.check_status === 'success') return { label: '检测通过', tone: 'success', title }
  if (ns.check_status === 'failed') return { label: '检测失败', tone: 'danger', title }
  return { label: '未检测' }
}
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
            <h2 :id="'step-' + step.key">{{ step.title }}<small>{{ step.hint }}</small></h2>
            <span class="step-state" :data-tone="step.tone"><el-icon aria-hidden="true"><component :is="icons[step.tone]" /></el-icon>{{ step.state }}</span>
          </header>
          <dl class="step-facts">
            <div v-for="fact in step.facts" :key="fact.label">
              <dt>{{ fact.label }}</dt>
              <dd :data-tone="fact.tone" :title="fact.title || fact.value"><RouterLink v-if="fact.to" :to="fact.to">{{ fact.value }}</RouterLink><template v-else>{{ fact.value }}</template></dd>
              <dd v-if="fact.detail" class="fact-detail" :title="fact.detail">{{ fact.detail }}</dd>
            </div>
          </dl>
          <div class="step-footer">
            <RouterLink v-if="step.action" :to="step.action.to" class="step-action" :aria-label="step.title + '，' + step.action.label">
              {{ step.action.label }}<el-icon aria-hidden="true"><ArrowRight /></el-icon>
            </RouterLink>
            <el-button v-if="step.key === 'infra'" class="step-check" size="small" :loading="checking" :disabled="!canCheck || !checkable"
              :title="checkHint" aria-label="检测基础设施" @click="runChecks">{{ checking ? '检测中' : '检测' }}</el-button>
          </div>
        </li>
      </ol>
      <div class="overview-columns">
        <div class="overview-main">
          <EnvironmentReadiness :environment-id="environmentId" :items="data.readiness" :panel-link="panelLink" />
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
                <strong>{{ ns.name }}</strong>
                <span class="ns-check" :data-tone="namespaceCheck(ns).tone" :title="namespaceCheck(ns).title">{{ namespaceCheck(ns).label }}</span>
                <span class="ns-meta">{{ ns.cluster_name }} · 授权项目 {{ ns.projects }}</span>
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
.step-facts div { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 0 10px; min-width: 0; font-size: var(--hi-type-label); line-height: 1.5; }
.step-facts dt { flex: none; color: var(--hi-text-3); }
.step-facts dd { flex: 1 1 0; margin: 0; min-width: 0; overflow: hidden; text-align: right; text-overflow: ellipsis; white-space: nowrap; }
/* Values without a tone use the body text colour; the [data-tone] rules below colour the others. */
.step-facts dd:not([data-tone]) { color: var(--hi-text-1); }
.step-facts dd.fact-detail { flex-basis: 100%; color: var(--hi-text-3); font-size: var(--hi-type-caption); text-align: left; }
.step-footer { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 28px; }
.step-action { display: inline-flex; align-items: center; gap: 3px; width: fit-content; min-height: 28px; font-size: var(--hi-type-label); }
.step-check { margin-left: auto; }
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
.activity-list, .namespace-list { list-style: none; margin: 0; padding: 0; }
.activity-list li, .namespace-list li { border-top: 1px solid var(--hi-border-light); }
.activity-list li { display: flex; align-items: center; gap: 10px; padding: 10px 0; }
.activity-main { display: grid; gap: 2px; flex: 1; min-width: 0; }
.activity-title { overflow: hidden; font-weight: 500; text-overflow: ellipsis; white-space: nowrap; }
.activity-meta { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.activity-empty { display: flex; align-items: center; gap: 8px; margin: 0; padding: 14px 0 4px; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.namespace-list li { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 2px 10px; padding: 9px 0; overflow-wrap: anywhere; }
.namespace-list strong { font-weight: 500; }
.namespace-list .ns-meta { grid-column: 1 / -1; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.namespace-list .ns-check { font-size: var(--hi-type-caption); white-space: nowrap; }
.namespace-list .ns-check:not([data-tone]) { color: var(--hi-text-3); }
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
    }
</style>
