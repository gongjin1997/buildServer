<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api, fetchAll } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { useDraft } from '@/composables/workflow'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'

// 发布审批: what a release into each namespace of the environment needs before it runs. The policy is stored on the
// namespace (its 部署档案 → 发布策略 edits the same record); only these four keys are edited here and every other key
// of the policy is sent back unchanged.
interface ReleasePolicy {
  require_approval?: boolean
  min_approvals?: number
  require_admin_approval?: boolean
  rollout_timeout?: number
  [key: string]: unknown
}
interface NamespaceRecord { id: number; name: string; tier: string; cluster_id: number; cluster_name?: string; environment_id: number; policy?: ReleasePolicy }
interface ApprovalDraft { require_approval: boolean; min_approvals: number; require_admin_approval: boolean; rollout_timeout: number }

const props = defineProps<{ environmentId: number }>()
const session = useSession()
const namespaces = ref<NamespaceRecord[]>([])
const drafts = ref<Record<number, ApprovalDraft>>({})
const loading = ref(false), saving = ref(false), error = ref('')
const { clean, allowed } = useDraft(drafts, { canNavigate: () => !saving.value })

// The defaults of an unset policy key, as the release flow reads them (delivery.Policy).
function effective(policy: ReleasePolicy = {}): ApprovalDraft {
  return {
    require_approval: policy.require_approval ?? true,
    min_approvals: Number(policy.min_approvals) || 1,
    require_admin_approval: policy.require_admin_approval ?? false,
    rollout_timeout: Number(policy.rollout_timeout) || 600,
  }
}
const production = (ns: NamespaceRecord) => ns.tier === 'prod'
const editable = (ns: NamespaceRecord) => session.scoped('namespace', ns.id, 'cluster.manage')
const changed = computed(() => namespaces.value.filter(ns => drafts.value[ns.id] && JSON.stringify(drafts.value[ns.id]) !== JSON.stringify(effective(ns.policy))))
const readOnly = computed(() => namespaces.value.length > 0 && !namespaces.value.some(editable))
const productionNames = computed(() => namespaces.value.filter(production).map(ns => ns.name))
// Approvals a release needs, as delivery.RequiredApprovals counts them: production (and the old staging level) always
// needs at least one.
function requiredApprovals(ns: NamespaceRecord, draft: ApprovalDraft) {
  return production(ns) || ns.tier === 'staging' || draft.require_approval || draft.require_admin_approval ? Math.max(1, draft.min_approvals) : 0
}
function summary(ns: NamespaceRecord) {
  const draft = drafts.value[ns.id]
  if (!draft) return ''
  const count = requiredApprovals(ns, draft)
  if (!count) return '无需审批，提交后直接发布'
  return `发布前需 ${count} 人审批` + (draft.require_admin_approval ? '，只计平台管理员' : '')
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
    drafts.value = Object.fromEntries(rows.map(ns => [ns.id, effective(ns.policy)]))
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
  drafts.value = Object.fromEntries(namespaces.value.map(ns => [ns.id, effective(ns.policy)]))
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
      const draft = { ...drafts.value[ns.id]! }
      try {
        await api.put(`/api/namespaces/${ns.id}?environment_id=${props.environmentId}`, {
          name: ns.name, tier: ns.tier, cluster_id: ns.cluster_id, environment_id: ns.environment_id, policy: { ...ns.policy, ...draft },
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
      :title="`生产命名空间 ${productionNames.join('、')} 的发布始终需要审批（至少 1 人），不能关闭；可调整审批人数、平台管理员确认和就绪超时。`" />
    <p v-if="readOnly" class="field-help">只读：调整发布审批需要集群管理权限。</p>
    <el-alert v-if="error" type="error" :title="error" :closable="false" show-icon />
    <el-table v-loading="loading && !namespaces.length" :data="namespaces" row-key="id" empty-text="当前环境尚未关联命名空间" aria-label="命名空间发布审批">
      <el-table-column label="命名空间" min-width="190">
        <template #default="{ row }">
          <div class="namespace-name"><strong>{{ row.name }}</strong><el-tag v-if="production(row as NamespaceRecord)" type="warning" size="small" effect="light">生产</el-tag></div>
          <small class="muted">{{ row.cluster_name }}</small>
        </template>
      </el-table-column>
      <el-table-column label="需要审批" width="132">
        <template #default="{ row }">
          <template v-if="drafts[row.id]">
            <el-switch :model-value="production(row as NamespaceRecord) || drafts[row.id]!.require_approval" :disabled="!editable(row as NamespaceRecord) || production(row as NamespaceRecord) || saving"
              :aria-label="row.name + ' 需要审批'" @update:model-value="drafts[row.id]!.require_approval = Boolean($event)" />
            <small v-if="production(row as NamespaceRecord)" class="muted production-lock">生产始终审批</small>
          </template>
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
          <el-switch v-if="drafts[row.id]" v-model="drafts[row.id]!.require_admin_approval" :disabled="!editable(row as NamespaceRecord) || saving"
            :aria-label="row.name + ' 需要平台管理员确认'" />
        </template>
      </el-table-column>
      <el-table-column label="就绪超时（秒）" width="160">
        <template #default="{ row }">
          <el-input-number v-if="drafts[row.id]" v-model="drafts[row.id]!.rollout_timeout" :min="60" :max="3300" :step="60" :precision="0" :value-on-clear="600"
            size="small" controls-position="right" :disabled="!editable(row as NamespaceRecord) || saving" :aria-label="row.name + ' 就绪超时（秒）'" />
        </template>
      </el-table-column>
      <el-table-column label="发布要求" min-width="200">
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
.approval-summary { display: block; color: var(--hi-text-1); }
.approval-summary[data-required='no'] { color: var(--hi-text-3); }
.policy-link { font-size: var(--hi-type-caption); }
.approval-policies :deep(.el-input-number) { width: 112px; }
</style>
