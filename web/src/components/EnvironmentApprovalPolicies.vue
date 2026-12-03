<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api, fetchAll } from '@/api/http'
import { errorMessage } from '@/domain/format'
import {
  approvalHoursZone, approvalHourSteps, defaultApprovalHours, describeApprovalByHours, readApprovalHours, weekdayNames, type ApprovalHours,
} from '@/domain/approvalHours'
import { useDraft } from '@/composables/workflow'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'

// 发布审批: what a release into each namespace of the environment needs before it runs. The policy is stored on the
// namespace (its 部署档案 → 发布策略 edits the same record); only the approval keys below are edited here and every
// other key of the policy is sent back unchanged.
interface ReleasePolicy {
  require_approval?: boolean
  min_approvals?: number
  require_admin_approval?: boolean
  rollout_timeout?: number
  approval_hours?: unknown
  [key: string]: unknown
}
interface NamespaceRecord { id: number; name: string; tier: string; cluster_id: number; cluster_name?: string; environment_id: number; policy?: ReleasePolicy }
// 审批要求: always, only for releases submitted within the 工作时间 (approval_hours), or never.
type ApprovalMode = 'always' | 'hours' | 'never'
interface ApprovalDraft { mode: ApprovalMode; hours: ApprovalHours; min_approvals: number; require_admin_approval: boolean; rollout_timeout: number }

const modes: { value: ApprovalMode; label: string }[] = [
  { value: 'always', label: '始终审批' },
  { value: 'hours', label: '仅工作时间审批' },
  { value: 'never', label: '无需审批' },
]
const props = defineProps<{ environmentId: number }>()
const session = useSession()
const namespaces = ref<NamespaceRecord[]>([])
const drafts = ref<Record<number, ApprovalDraft>>({})
const loading = ref(false), saving = ref(false), error = ref('')
const { clean, allowed } = useDraft(drafts, { canNavigate: () => !saving.value })

const production = (ns: NamespaceRecord) => ns.tier === 'prod'
// Production (and the old staging level) needs approval at any time (delivery.RequiredApprovals): no 工作时间.
const alwaysApproved = (ns: NamespaceRecord) => production(ns) || ns.tier === 'staging'
// The defaults of an unset policy key, as the release flow reads them (delivery.Policy).
function effective(ns: NamespaceRecord): ApprovalDraft {
  const policy = ns.policy ?? {}
  const hours = readApprovalHours(policy.approval_hours)
  const asks = (policy.require_approval ?? true) || policy.require_admin_approval === true
  return {
    mode: alwaysApproved(ns) ? 'always' : !asks ? 'never' : hours ? 'hours' : 'always',
    hours: hours ?? defaultApprovalHours(),
    min_approvals: Number(policy.min_approvals) || 1,
    require_admin_approval: policy.require_admin_approval ?? false,
    rollout_timeout: Number(policy.rollout_timeout) || 600,
  }
}
const editable = (ns: NamespaceRecord) => session.scoped('namespace', ns.id, 'cluster.manage')
const changed = computed(() => namespaces.value.filter(ns => drafts.value[ns.id] && JSON.stringify(drafts.value[ns.id]) !== JSON.stringify(effective(ns))))
const readOnly = computed(() => namespaces.value.length > 0 && !namespaces.value.some(editable))
const productionNames = computed(() => namespaces.value.filter(production).map(ns => ns.name))
const offersHours = computed(() => namespaces.value.some(ns => !alwaysApproved(ns)))
// Approvals a release needs, as delivery.RequiredApprovals counts them: production (and the old staging level) always
// needs at least one.
function requiredApprovals(ns: NamespaceRecord, draft: ApprovalDraft) {
  return alwaysApproved(ns) || draft.mode !== 'never' ? Math.max(1, draft.min_approvals) : 0
}
const adminConfirmation = (draft: ApprovalDraft) => draft.mode !== 'never' && draft.require_admin_approval
function summary(ns: NamespaceRecord) {
  const draft = drafts.value[ns.id]
  if (!draft) return ''
  const count = requiredApprovals(ns, draft)
  if (!count) return '无需审批，提交后直接发布'
  if (draft.mode === 'hours' && !alwaysApproved(ns)) {
    return draft.hours.days.length ? describeApprovalByHours(draft.hours, count, adminConfirmation(draft)) : '请选择工作日'
  }
  return `发布前需 ${count} 人审批` + (adminConfirmation(draft) ? '，只计平台管理员' : '')
}
function setMode(ns: NamespaceRecord, mode: ApprovalMode) {
  const draft = drafts.value[ns.id]
  if (!draft) return
  draft.mode = mode
  if (mode === 'hours' && !draft.hours.days.length) draft.hours = defaultApprovalHours()
}
function setDays(ns: NamespaceRecord, days: (string | number)[]) {
  const draft = drafts.value[ns.id]
  if (draft) draft.hours.days = [...new Set(days.map(Number))].sort((a, b) => a - b)
}
// The policy sent back: the stored policy with the approval keys of the draft.
function policyOf(ns: NamespaceRecord, draft: ApprovalDraft): ReleasePolicy {
  const policy: ReleasePolicy = {
    ...ns.policy,
    require_approval: draft.mode !== 'never',
    min_approvals: draft.min_approvals,
    require_admin_approval: adminConfirmation(draft),
    rollout_timeout: draft.rollout_timeout,
  }
  if (draft.mode === 'hours' && !alwaysApproved(ns)) policy.approval_hours = { ...draft.hours, tz: draft.hours.tz || approvalHoursZone }
  else delete policy.approval_hours
  return policy
}

let controller: AbortController | undefined
onScopeDispose(() => controller?.abort())
async function load(keep: Record<number, ApprovalDraft> = {}) {
  controller?.abort()
  const current = new AbortController()
  controller = current
  loading.value = true
  try {
    const rows = await fetchAll<NamespaceRecord>('/api/namespaces', { environment_id: props.environmentId }, current.signal)
    if (current.signal.aborted) return
    namespaces.value = rows.sort((a, b) => Number(production(b)) - Number(production(a)) || a.name.localeCompare(b.name))
    drafts.value = Object.fromEntries(rows.map(ns => [ns.id, effective(ns)]))
    clean()
    // Rows whose save failed keep their input, and stay marked as changed.
    for (const [id, draft] of Object.entries(keep)) if (drafts.value[Number(id)]) drafts.value[Number(id)] = draft
  } catch (e) {
    if (!current.signal.aborted) error.value = errorMessage(e, '发布审批加载失败')
  } finally {
    if (!current.signal.aborted) loading.value = false
  }
}
watch(() => props.environmentId, () => { error.value = ''; void load() }, { immediate: true })
async function reload() {
  if (!saving.value && await allowed()) {
    error.value = ''
    await load()
  }
}
defineExpose({ reload })
function discard() {
  drafts.value = Object.fromEntries(namespaces.value.map(ns => [ns.id, effective(ns)]))
  clean()
  error.value = ''
}
async function save() {
  if (saving.value || !changed.value.length) return
  saving.value = true
  error.value = ''
  const failed: Record<number, ApprovalDraft> = {}
  const messages: string[] = []
  let saved = 0
  try {
    for (const ns of changed.value.filter(editable)) {
      const draft: ApprovalDraft = JSON.parse(JSON.stringify(drafts.value[ns.id]!))
      if (draft.mode === 'hours' && !alwaysApproved(ns) && !draft.hours.days.length) {
        failed[ns.id] = draft
        messages.push(ns.name + '：工作时间至少选择一天')
        continue
      }
      try {
        await api.put(`/api/namespaces/${ns.id}?environment_id=${props.environmentId}`, {
          name: ns.name, tier: ns.tier, cluster_id: ns.cluster_id, environment_id: ns.environment_id, policy: policyOf(ns, draft),
        })
        saved++
      } catch (e) {
        failed[ns.id] = draft
        messages.push(ns.name + '：' + errorMessage(e, '保存失败'))
      }
    }
    if (saved) {
      useWorkspaceStore().invalidate()
      ElMessage.success(`已保存 ${saved} 个命名空间的发布审批`)
    }
    await load(failed)
    if (messages.length) error.value = [messages.join('；'), error.value].filter(Boolean).join('；')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="hi-card approval-policies" aria-labelledby="approval-policies-title" :aria-busy="loading">
    <div class="panel-heading">
      <div class="record-title">
        <h3 id="approval-policies-title">发布审批</h3>
        <span class="muted">按命名空间设置发布前的审批要求，配置生效与单元发布都按此执行</span>
      </div>
      <div v-if="changed.length" class="table-actions approval-changes" role="status">
        <span>已修改 {{ changed.length }} 个命名空间</span>
        <el-button :disabled="saving" @click="discard">放弃</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </div>
    </div>
    <el-alert v-if="productionNames.length" type="warning" :closable="false" show-icon class="production-note"
      :title="`生产命名空间 ${productionNames.join('、')} 的发布始终需要审批（至少 1 人），不能关闭，也不能设置工作时间外免审批；可调整审批人数、平台管理员确认和就绪超时。`" />
    <p v-if="offersHours" class="field-help hours-help">
      选择「仅工作时间审批」后，只有在工作时间内提交的发布需要审批，工作时间外（如周末、下班后）提交的发布直接执行；按提交时的北京时间判断，不识别法定节假日与调休。
    </p>
    <p v-if="readOnly" class="field-help">只读：调整发布审批需要集群管理权限。</p>
    <el-alert v-if="error" type="error" :title="error" :closable="false" show-icon />
    <el-table v-loading="loading && !namespaces.length" :data="namespaces" row-key="id" empty-text="当前环境尚未关联命名空间" aria-label="命名空间发布审批">
      <el-table-column label="命名空间" min-width="180">
        <template #default="{ row }">
          <div class="namespace-name"><strong>{{ row.name }}</strong><el-tag v-if="production(row as NamespaceRecord)" type="warning" size="small" effect="light">生产</el-tag></div>
          <small class="muted">{{ row.cluster_name }}</small>
        </template>
      </el-table-column>
      <el-table-column label="审批要求" min-width="296">
        <template #default="{ row }">
          <div v-if="drafts[row.id]" class="approval-mode">
            <el-select :model-value="drafts[row.id]!.mode" size="small" class="approval-mode-select"
              :disabled="!editable(row as NamespaceRecord) || alwaysApproved(row as NamespaceRecord) || saving"
              :aria-label="row.name + ' 审批要求'" @update:model-value="setMode(row as NamespaceRecord, $event as ApprovalMode)">
              <el-option v-for="mode in modes" :key="mode.value" :label="mode.label" :value="mode.value" />
            </el-select>
            <small v-if="alwaysApproved(row as NamespaceRecord)" class="muted production-lock">{{ production(row as NamespaceRecord) ? '生产始终审批' : '始终审批' }}</small>
            <div v-else-if="drafts[row.id]!.mode === 'hours'" class="approval-hours" role="group" :aria-label="row.name + ' 工作时间'">
              <el-checkbox-group :model-value="drafts[row.id]!.hours.days" size="small" :disabled="!editable(row as NamespaceRecord) || saving"
                :aria-label="row.name + ' 工作日'" @update:model-value="setDays(row as NamespaceRecord, $event)">
                <el-checkbox-button v-for="(day, index) in weekdayNames" :key="day" :value="index + 1" :aria-label="day">{{ day.slice(1) }}</el-checkbox-button>
              </el-checkbox-group>
              <div class="approval-hours-time">
                <el-select v-model="drafts[row.id]!.hours.start" size="small" filterable :disabled="!editable(row as NamespaceRecord) || saving"
                  :aria-label="row.name + ' 工作时间开始'">
                  <el-option v-for="step in approvalHourSteps" :key="step" :label="step" :value="step" />
                </el-select>
                <span class="muted">至</span>
                <el-select v-model="drafts[row.id]!.hours.end" size="small" filterable :disabled="!editable(row as NamespaceRecord) || saving"
                  :aria-label="row.name + ' 工作时间结束'">
                  <el-option v-for="step in approvalHourSteps" :key="step" :label="step" :value="step" />
                </el-select>
              </div>
            </div>
          </div>
        </template>
      </el-table-column>
      <el-table-column label="最少审批人数" width="148">
        <template #default="{ row }">
          <el-input-number v-if="drafts[row.id]" v-model="drafts[row.id]!.min_approvals" :min="1" :max="5" :precision="0" :value-on-clear="1"
            size="small" controls-position="right" :disabled="!editable(row as NamespaceRecord) || saving || !requiredApprovals(row as NamespaceRecord, drafts[row.id]!)"
            :aria-label="row.name + ' 最少审批人数'" />
        </template>
      </el-table-column>
      <el-table-column label="需要平台管理员确认" width="150">
        <template #default="{ row }">
          <el-switch v-if="drafts[row.id]" :model-value="adminConfirmation(drafts[row.id]!)"
            :disabled="!editable(row as NamespaceRecord) || saving || drafts[row.id]!.mode === 'never'"
            :aria-label="row.name + ' 需要平台管理员确认'" @update:model-value="drafts[row.id]!.require_admin_approval = Boolean($event)" />
        </template>
      </el-table-column>
      <el-table-column label="就绪超时（秒）" width="160">
        <template #default="{ row }">
          <el-input-number v-if="drafts[row.id]" v-model="drafts[row.id]!.rollout_timeout" :min="60" :max="3300" :step="60" :precision="0" :value-on-clear="600"
            size="small" controls-position="right" :disabled="!editable(row as NamespaceRecord) || saving" :aria-label="row.name + ' 就绪超时（秒）'" />
        </template>
      </el-table-column>
      <el-table-column label="发布要求" min-width="220">
        <template #default="{ row }">
          <span :data-required="drafts[row.id] && requiredApprovals(row as NamespaceRecord, drafts[row.id]!) ? 'yes' : 'no'" class="approval-summary">{{ summary(row as NamespaceRecord) }}</span>
          <RouterLink v-if="session.scoped('namespace', row.id, 'namespace.view')" class="policy-link"
            :to="{ path: '/environments/' + environmentId + '/namespaces/' + row.id, query: { tab: 'policy' } }">其他发布策略</RouterLink>
        </template>
      </el-table-column>
    </el-table>
  </section>
</template>

<style scoped>
.approval-policies { display: grid; align-content: start; gap: 12px; }
.approval-changes { align-items: center; }
.approval-changes > span { color: var(--hi-text-2); font-size: var(--hi-type-label); }
.namespace-name { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.namespace-name strong { font-weight: 500; overflow-wrap: anywhere; }
.production-lock { display: block; margin-top: 2px; }
.approval-mode { display: grid; gap: 6px; justify-items: start; }
.approval-mode-select { width: 148px; }
.approval-hours { display: grid; gap: 6px; }
.approval-hours-time { display: flex; align-items: center; gap: 6px; }
.approval-hours-time .el-select { width: 96px; }
.hours-help { margin: 0; }
.approval-summary { display: block; color: var(--hi-text-1); }
.approval-summary[data-required='no'] { color: var(--hi-text-3); }
.policy-link { font-size: var(--hi-type-caption); }
.approval-policies :deep(.el-input-number) { width: 112px; }
</style>
