<script lang="ts">
import type { LocationQueryRaw, RouteLocationRaw } from 'vue-router'

export interface ReadinessItem {
  key: string
  type: string
  label: string
  required: boolean
  status: string
  check_status?: string
  reason?: string
  target?: string | null
  namespace_count?: number
  /** Associated namespaces whose latest check passed or failed. */
  checked_namespace_count?: number
  failed_namespace_count?: number
  prepared_namespace_count?: number
  default_target?: string
  default_check_status?: string
  check_message?: string
  checked_at?: string
  /** Where the cluster's check came from: an environment check or the connection test of 集群连接. */
  check_source?: 'environment' | 'connection'
}
export type EnvironmentPanelLink = (tab: string, panel: string, filters?: LocationQueryRaw) => RouteLocationRaw | undefined
</script>

<script setup lang="ts">
import { computed } from 'vue'
import { ArrowRight, CircleCheck, CircleClose, InfoFilled, Warning } from '@element-plus/icons-vue'
import { useSession } from '@/stores/session'

const props = defineProps<{ environmentId?: number; items?: ReadinessItem[]; panelLink: EnvironmentPanelLink }>()
const session = useSession()
function needsWork(item: ReadinessItem) {
  return item.status !== 'configured' || item.check_status === 'failed'
}
const required = computed(() => (props.items || []).filter(item => item.required))
const pending = computed(() => required.value.filter(needsWork).length)
const linked = computed(() => required.value.filter(item => item.status === 'configured').length)
const checked = computed(() => required.value.filter(item => item.status === 'configured' && item.check_status === 'success').length)
const allChecked = computed(() => required.value.length > 0 && checked.value === required.value.length)
const summary = computed(() => {
  if (!props.items) return '暂无发布准备数据'
  if (!required.value.length) return '当前没有必需资源要求'
  if (pending.value) return pending.value + ' 项必需资源待处理'
  return allChecked.value ? '必需资源均已通过检测' : '必需资源均已关联'
})
function state(item: ReadinessItem) {
  if (item.key === 'namespace' && item.namespace_count !== undefined) {
    const total = item.namespace_count
    if (!total) return { label: '待关联', tone: 'warning', icon: Warning }
    if (item.check_status === 'failed') return { label: '检测失败', tone: 'danger', icon: CircleClose }
    if (item.check_status === 'success') return { label: `${total} / ${total} 检测通过`, tone: 'success', icon: CircleCheck }
    return { label: `已关联 ${total} 个 · ${item.checked_namespace_count ?? 0} / ${total} 已检测`, tone: 'neutral', icon: InfoFilled }
  }
  if (item.check_status === 'failed') return { label: '检测失败', tone: 'danger', icon: CircleClose }
  if (item.key === 'image_secret' && item.prepared_namespace_count !== undefined) {
    return item.status === 'configured' ? { label: '已准备', tone: 'success', icon: CircleCheck } : { label: '待准备', tone: 'warning', icon: Warning }
  }
  if (item.status === 'configured') {
    if (item.check_status === 'success') return { label: '检测通过', tone: 'success', icon: CircleCheck }
    return { label: '已关联，未验证', tone: 'neutral', icon: InfoFilled }
  }
  if (item.status === 'unsupported') return { label: '暂不支持', tone: 'neutral', icon: InfoFilled }
  if (item.status === 'optional') return { label: '按需选择', tone: 'neutral', icon: InfoFilled }
  return { label: '待配置', tone: 'warning', icon: Warning }
}
function detail(item: ReadinessItem) {
  if (item.key === 'namespace' && item.namespace_count !== undefined) {
    if (!item.namespace_count) return '环境可以关联多个命名空间'
    if (item.check_status === 'failed') return item.check_message
    if (item.check_status === 'success') return '每个命名空间均已通过集群 API 检测'
    return ''
  }
  if (item.check_status === 'failed' && item.check_message) return (item.target ? item.target + ' · ' : '') + item.check_message
  if (item.check_source === 'connection' && item.check_status === 'success') return (item.target ? item.target + ' · ' : '') + '集群连接测试通过'
  return item.target || (['尚未选择可用资源', '按需选择'].includes(item.reason || '') ? '' : item.reason)
}
function action(item: ReadinessItem) {
  if (item.key === 'namespace' && item.namespace_count !== undefined) {
    const label = session.environment(props.environmentId, 'environment.config') ? item.namespace_count ? '管理命名空间' : '关联命名空间' : '查看命名空间'
    return { label, to: props.panelLink('infra', 'namespaces') }
  }
  if (item.status === 'unsupported' || (item.status === 'configured' && item.check_status === 'success')) return
  if (item.type === 'image_secret') {
    if (props.items?.find(row => row.key === 'namespace')?.namespace_count === 0) return { label: '先关联命名空间', to: props.panelLink('infra', 'namespaces') }
    return { label: '准备拉取凭据', to: props.panelLink('infra', 'preparations') }
  }
  const writable = session.environment(props.environmentId, 'environment.config')
  if (item.type === 'namespace' && !item.target) {
    const to = props.panelLink('infra', 'namespaces')
    if (to) return { label: writable ? '关联命名空间' : '查看命名空间', to }
  }
  const checking = item.status === 'configured'
  const slot = props.panelLink('infra', 'resources', !checking && writable ? { focus_slot: item.key } : undefined)
  if (slot) {
    if (checking) return { label: '查看检测', to: slot }
    return { label: item.type === 'cluster' ? '查看集群选择' : '查看资源选择', to: slot }
  }
  return { label: '查看资源', to: props.panelLink('infra', item.type === 'cluster' || item.type === 'namespace' ? 'namespaces' : 'resources') }
}
const groups = computed(() => [true, false].map(mandatory => {
  const items = (props.items || []).filter(item => item.required === mandatory)
    .sort((a, b) => Number(b.check_status === 'failed') - Number(a.check_status === 'failed') || Number(needsWork(b)) - Number(needsWork(a)))
    .map(item => ({
      ...item, state: state(item), action: action(item),
      detail: detail(item),
      defaultLink: item.key === 'namespace' && item.namespace_count && session.environment(props.environmentId, 'environment.config')
        ? props.panelLink('infra', 'resources', { focus_slot: 'namespace' }) : undefined,
    }))
  return { mandatory, items, hasFailure: items.some(item => item.check_status === 'failed') }
}).filter(group => group.items.length))
</script>

<template>
  <section class="overview-card readiness" aria-labelledby="readiness-title">
    <h2 id="readiness-title">资源申请<small>环境必需与可选的基础设施</small></h2>
    <div class="readiness-summary" :class="{ pending, complete: allChecked }">
      <el-icon aria-hidden="true"><Warning v-if="pending" /><CircleCheck v-else-if="allChecked" /><InfoFilled v-else /></el-icon>
      <div>
        <strong>{{ summary }}</strong>
        <p v-if="required.length && !pending && !allChecked">其中 <span class="num">{{ required.length - checked }}</span> 项尚未验证通过</p>
        <p v-else-if="required.length">已关联 <span class="num">{{ linked }} / {{ required.length }}</span> 项必需资源</p>
      </div>
    </div>
    <component :is="group.mandatory ? 'div' : 'details'" v-for="group in groups" :key="String(group.mandatory)"
      :class="{ 'optional-resources': !group.mandatory }" :open="!group.mandatory && group.hasFailure ? true : undefined">
      <summary v-if="!group.mandatory">可选资源 <span class="optional-count num">{{ group.items.length }}</span></summary>
      <ul class="check-list">
        <li v-for="item in group.items" :key="item.key">
          <el-icon class="state-icon" :data-tone="item.state.tone" aria-hidden="true"><component :is="item.state.icon" /></el-icon>
          <div class="check-copy">
            <strong>{{ item.label }}</strong>
            <p><span :data-tone="item.state.tone">{{ item.state.label }}</span><template v-if="item.detail"> · {{ item.detail }}</template> <RouterLink v-if="item.defaultLink" :to="item.defaultLink" class="default-link">设置默认检测目标</RouterLink></p>
          </div>
          <RouterLink v-if="item.action?.to" :to="item.action.to" :aria-label="item.label + '，' + item.action.label">
            {{ item.action.label }}<el-icon aria-hidden="true"><ArrowRight /></el-icon>
          </RouterLink>
        </li>
      </ul>
    </component>
  </section>
</template>

<style scoped>
.readiness h2 small { margin-left: 2px; color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: 400; }
.readiness-summary { display: flex; align-items: center; gap: 12px; margin: 15px 0 3px; padding: 14px 16px; border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.readiness-summary.pending { background: var(--el-color-warning-light-9); }
.readiness-summary.complete { background: var(--hi-ok-bg); }
.readiness-summary > .el-icon { font-size: 22px; color: var(--hi-text-2); }
.readiness-summary.pending > .el-icon, [data-tone='warning'] { color: var(--hi-warning-text); }
.readiness-summary.complete > .el-icon, [data-tone='success'] { color: var(--el-color-success-dark-2); }
[data-tone='danger'] { color: var(--el-color-danger-dark-2); }
[data-tone='neutral'] { color: var(--hi-text-3); }
.readiness-summary strong { display: block; font-size: 17px; line-height: 1.5; }
.readiness-summary p, .check-copy p { margin: 2px 0 0; color: var(--hi-text-2); font-size: 13px; line-height: 1.55; }
.check-list { list-style: none; margin: 0; padding: 0; }
.check-list li { display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: center; gap: 10px; padding: 12px 0; }
.check-list li + li, .optional-resources { border-top: 1px solid var(--hi-border-light); }
.state-icon { align-self: start; margin-top: 4px; font-size: 15px; }
.check-copy { overflow-wrap: anywhere; }
.check-copy strong { font-size: 14px; font-weight: 600; }
.check-list a { display: inline-flex; align-items: center; gap: 3px; min-height: 32px; font-size: 13px; }
.check-copy a.default-link { display: inline; min-height: 0; margin-inline-start: 4px; }
.optional-resources summary { width: fit-content; max-width: 100%; padding: 12px 2px 4px; cursor: pointer; color: var(--hi-text-2); font-weight: 500; }
.optional-count { margin-left: 4px; color: var(--hi-text-3); }
@container environment (max-width: 500px) {
  .check-list li { align-items: start; column-gap: 7px; }
  .check-list a { min-height: 36px; }
  .check-list a .el-icon { display: none; }
  .optional-resources summary { min-height: 44px; }
}
</style>
