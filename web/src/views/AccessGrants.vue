<script setup lang="ts">
import type { Grant } from '@/api/models'
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Plus } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { BindingCreated } from '@/api/generated'
import type { PageResult } from '@/api/types'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import GrantExpiryField from '@/components/GrantExpiryField.vue'
import PageHeader from '@/components/PageHeader.vue'
import SearchForm from '@/components/SearchForm.vue'
import StatusFilter from '@/components/StatusFilter.vue'
import { useListLocation } from '@/composables/useListLocation'
import { confirmAction, useDraft } from '@/composables/workflow'
import { scopeLabels, type GrantScope } from '@/domain/access'
import { errorMessage, formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'

interface GrantObject {
  scope_type: GrantScope
  scope_id: number
  scope_name: string
  roles: { code: string; name: string; description?: string }[]
}
interface CandidateAccount { id: number; username: string; display_name?: string }
type Status = '' | 'active' | 'expiring' | 'expired' | 'disabled'
const route = useRoute(), router = useRouter(), session = useSession()
const list = useListLocation()
const table = ref<TableHandle>()
const filters = ['q', 'scope_type', 'status', 'user_id', 'role', 'binding_id', 'scope_id'] as const
const params = computed(() => Object.fromEntries(filters.map((key) => [key, list.value(key) || undefined])))
const search = ref('')
const scopeFilter = ref('')
watch([() => list.value('q'), () => list.value('scope_type')], ([q, scope]) => {
  search.value = q
  scopeFilter.value = scope
}, { immediate: true })
const status = computed<Status>({
  get: () => (['active', 'expiring', 'expired', 'disabled'].includes(list.value('status')) ? list.value('status') as Status : ''),
  set: value => { void list.filter({ status: value || undefined }) },
})
const summary = ref<Record<string, number>>({})
const statusItems = computed(() => [
  { key: '' as Status, title: '全部', count: summary.value.total },
  { key: 'active' as Status, title: '有效', count: summary.value.active, tone: 'success' as const },
  { key: 'expiring' as Status, title: '7 天内到期', count: summary.value.expiring, tone: 'warning' as const },
  { key: 'expired' as Status, title: '已过期', count: summary.value.expired, tone: 'danger' as const },
  { key: 'disabled' as Status, title: '已停用', count: summary.value.disabled, tone: 'info' as const },
])
function searchGrants(reset = false) {
  if (reset) {
    search.value = ''
    scopeFilter.value = ''
  }
  void list.filter({
    q: search.value.trim() || undefined, scope_type: scopeFilter.value || undefined,
    ...(reset && { status: undefined, user_id: undefined, user_name: undefined, role: undefined, role_name: undefined, binding_id: undefined, scope_id: undefined }),
  })
}
const context = computed(() => [
  ...(params.value.user_id ? [{ key: 'user', label: '账号 ' + (list.value('user_name') || '#' + params.value.user_id) }] : []),
  ...(params.value.role ? [{ key: 'role', label: '角色 ' + (list.value('role_name') || params.value.role) }] : []),
  ...(params.value.binding_id ? [{ key: 'binding', label: '授权 #' + params.value.binding_id }] : []),
])
function removeContext(key: string) {
  if (key === 'user') void list.filter({ user_id: undefined, user_name: undefined })
  if (key === 'role') void list.filter({ role: undefined, role_name: undefined })
  if (key === 'binding') void list.filter({ binding_id: undefined })
}
const columns = [
  { field: 'username', title: '账号', minWidth: 150 }, { field: 'role_name', title: '角色', minWidth: 150 },
  { field: 'scope_name', title: '授权范围', minWidth: 170 }, { field: 'status', title: '状态', minWidth: 120 },
  { field: 'expires_at', title: '有效期', minWidth: 150 }, { field: 'created_at', title: '授权人', minWidth: 150 },
  { field: 'note', title: '说明', minWidth: 120 },
]
function loaded(result: PageResult<Grant>) {
  summary.value = (result as PageResult<Grant> & { summary?: Record<string, number> }).summary ?? {}
}
function scopeText(row: Grant) {
  if (row.scope_type === 'global') return scopeLabels.global
  const prefix = row.production_scope ? '生产 · ' : ''
  const name = row.cluster_name ? `${prefix}${row.cluster_name} / ${row.scope_name}` : row.scope_name || '#' + row.scope_id
  return `${scopeLabels[row.scope_type as GrantScope]} · ${name}`
}
function daysLeft(row: Grant) {
  return Math.max(0, Math.ceil((new Date(row.expires_at ?? '').getTime() - Date.now()) / 86400000))
}

const accounts = ref<CandidateAccount[]>([])
const objects = ref<GrantObject[]>([])
const candidatesError = ref('')
const loading = ref(false)
let candidatesRequest: AbortController | undefined
onScopeDispose(() => candidatesRequest?.abort())
async function loadCandidates() {
  candidatesRequest?.abort()
  const request = new AbortController()
  candidatesRequest = request
  loading.value = true
  candidatesError.value = ''
  try {
    const data = await api.get<{ accounts: CandidateAccount[]; objects: GrantObject[] }>('/api/bindings/candidates', {}, request.signal)
    if (!request.signal.aborted) {
      accounts.value = data.accounts
      objects.value = data.objects
    }
  } catch (reason) {
    if (!request.signal.aborted) candidatesError.value = errorMessage(reason, '授权候选加载失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
async function reload() {
  await Promise.all([table.value?.reload(), loadCandidates()])
}

const draft = ref<{ subject_ids: number[]; scope_type?: GrantScope; scope_id?: number; role?: string; expires_at: string | null; note: string }>({ subject_ids: [], expires_at: null, note: '' })
const open = ref(false)
const busy = ref(false)
const error = ref('')
const revoking = ref<number>()
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
const scopeTypes = (['global', 'project', 'namespace'] as GrantScope[]).map(value => ({ value, label: scopeLabels[value] }))
const scopeChoices = computed(() => scopeTypes.filter(({ value }) => objects.value.some((item) => item.scope_type === value)))
const objectChoices = computed(() => objects.value.filter((item) => item.scope_type === draft.value.scope_type))
const roles = computed(() => objectChoices.value.find((item) => item.scope_id === draft.value.scope_id)?.roles || [])
const chosenRole = computed(() => roles.value.find(role => role.code === draft.value.role))
const canSave = computed(() => draft.value.subject_ids.length > 0 && !!chosenRole.value && draft.value.expires_at !== '')
function openForm(preset: number[] = []) {
  const known = new Set(accounts.value.map(({ id }) => id))
  const fromUser = accounts.value.find(({ id }) => String(id) === route.query.user_id)?.id
  draft.value = { subject_ids: preset.length ? preset.filter(id => known.has(id)) : fromUser ? [fromUser] : [], expires_at: null, note: '' }
  if (draft.value.subject_ids.length && params.value.scope_type && scopeChoices.value.some(({ value }) => value === params.value.scope_type)) {
    draft.value.scope_type = params.value.scope_type as GrantScope
    changeScope()
    if (draft.value.scope_type !== 'global' && objectChoices.value.some(({ scope_id }) => String(scope_id) === params.value.scope_id)) {
      draft.value.scope_id = Number(params.value.scope_id)
    }
  }
  error.value = ''
  clean()
  open.value = true
}
function changeScope() {
  draft.value.scope_id = draft.value.scope_type === 'global' ? 0 : undefined
  draft.value.role = undefined
}
async function save() {
  if (busy.value || !canSave.value) return
  const data = draft.value
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<BindingCreated>('/api/bindings', {
      subject_ids: data.subject_ids, scope_type: data.scope_type, scope_id: data.scope_id, role: data.role,
      ...(data.expires_at && { expires_at: data.expires_at }), note: data.note.trim(),
    })
    clean()
    open.value = false
    await table.value?.reload()
    const skipped = result.skipped.map(item => item.username).join('、')
    if (skipped) ElMessage.warning(`已为 ${result.created} 个账号授权；${skipped} 已有此授权，已跳过`)
    else ElMessage.success(result.created > 1 ? `已为 ${result.created} 个账号授权` : '授权已保存')
  } catch (reason) {
    error.value = errorMessage(reason, '授权失败')
  } finally {
    busy.value = false
  }
}

const renewing = ref<Grant>()
const renewal = ref<{ expires_at: string | null; note: string }>({ expires_at: null, note: '' })
const renewError = ref('')
function openRenew(row: Grant) {
  renewing.value = row
  renewal.value = { expires_at: row.expires_at ?? null, note: row.note || '' }
  renewError.value = ''
}
async function saveRenewal() {
  const row = renewing.value
  if (!row || busy.value || renewal.value.expires_at === '') return
  busy.value = true
  renewError.value = ''
  try {
    await api.put(`/api/bindings/${row.id}`, { expires_at: renewal.value.expires_at ?? '', note: renewal.value.note.trim() })
    renewing.value = undefined
    await table.value?.reload()
    ElMessage.success('授权已更新')
  } catch (reason) {
    renewError.value = errorMessage(reason, '更新授权失败')
  } finally {
    busy.value = false
  }
}
async function revoke(row: Grant) {
  if (revoking.value != null || !row.can_revoke) return
  revoking.value = row.id
  try {
    if (!await confirmAction('撤销这条授权？', row.username + ' 将失去在此范围获授的「' + (row.role_name || row.role) + '」。')) return
    await api.del('/api/bindings/' + row.id)
    await table.value?.reload()
    ElMessage.success('已撤销授权')
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '撤销授权失败'))
  } finally {
    revoking.value = undefined
  }
}
onMounted(async () => {
  await loadCandidates()
  // Account pages link here with ?grant=<id,...> to start a grant for those accounts.
  const preset = String(route.query.grant || '').split(',').map(Number).filter(id => Number.isSafeInteger(id) && id > 0)
  if (!preset.length) return
  void router.replace({ query: { ...route.query, grant: undefined } })
  if (objects.value.length && accounts.value.length) openForm(preset)
})
</script>

<template>
  <div class="stack collection-page">
    <PageHeader title="授权" :refresh="reload" />
    <el-alert v-if="candidatesError" :title="candidatesError" type="error" show-icon :closable="false">
      <el-button link type="primary" @click="loadCandidates">重试</el-button>
    </el-alert>
    <!-- @vue-generic {Grant} -->
    <DataTable ref="table" endpoint="/api/bindings" aria-label="角色授权" empty-title="暂无授权"
      :params="params" :columns="columns" :action-width="168" :current-page="list.page.value" :page-size="list.size.value"
      :mobile-fields="['username', 'role_name', 'scope_name', 'status', 'expires_at']" @paginate="list.paginate" @loaded="loaded">
      <template #filters>
        <div class="grant-filters">
          <SearchForm label="授权筛选" @submit="searchGrants()" @reset="searchGrants(true)">
            <label class="search-keyword"><span>关键词</span><el-input v-model="search" placeholder="账号、角色、范围或说明" clearable /></label>
            <label>作用域<el-select v-model="scopeFilter" placeholder="全部作用域" clearable>
              <el-option v-for="item in scopeTypes" :key="item.value" :label="item.label" :value="item.value" />
            </el-select></label>
          </SearchForm>
          <div class="grant-filter-row">
            <StatusFilter v-model="status" label="授权状态" :items="statusItems" />
            <div v-if="context.length" class="grant-context">
              <el-tag v-for="item in context" :key="item.key" closable @close="removeContext(item.key)">{{ item.label }}</el-tag>
            </div>
          </div>
        </div>
      </template>
      <template #operations>
        <el-button v-if="objects.length && accounts.length" type="primary" :icon="Plus" :loading="loading" @click="openForm()">新增授权</el-button>
      </template>
      <template #cell-username="{ row }">
        <span class="grant-account"><strong>{{ row.display_name || row.username }}</strong><small>{{ row.username }}</small></span>
      </template>
      <template #cell-role_name="{ row }">{{ row.role_name || row.role }}</template>
      <template #cell-scope_name="{ row }">{{ scopeText(row) }}</template>
      <template #cell-status="{ row }">
        <span class="grant-status" :data-state="row.status === 'active' && row.expiring ? 'expiring' : row.status">
          {{ row.status === 'active' ? (row.expiring ? `${daysLeft(row)} 天后到期` : '有效') : row.status === 'expired' ? '已过期' : '已停用' }}
        </span>
      </template>
      <template #cell-expires_at="{ row, value }">
        <span :class="{ muted: !row.expires_at }">{{ row.expires_at ? formatValue('expires_at', value) : '长期有效' }}</span>
      </template>
      <template #cell-created_at="{ row, value }">
        <span class="grant-account"><span>{{ row.created_by_name || '系统' }}</span><small>{{ formatValue('created_at', value) }}</small></span>
      </template>
      <template #cell-note="{ value }"><span :class="{ muted: !value }">{{ value || '—' }}</span></template>
      <template #actions="{ row }">
        <el-button v-if="row.can_update" link type="primary" @click="openRenew(row)">{{ row.status === 'expired' ? '续期' : '修改' }}</el-button>
        <el-button v-if="row.can_revoke" link type="danger" :disabled="revoking != null" :loading="revoking === row.id" @click="revoke(row)">撤销</el-button>
        <span v-else-if="row.role === 'platform_admin'" class="muted">由账号维护</span>
        <RouterLink v-if="session.global('audit.view')" :to="{ path: '/audit', query: { object_type: 'binding', object_id: String(row.id) } }">审计</RouterLink>
      </template>
    </DataTable>
    <EditorDialog v-model="open" title="新增授权" :busy="busy" :error="error" :before-close="allowed" :confirm-disabled="!canSave"
      :confirm-text="draft.subject_ids.length > 1 ? `为 ${draft.subject_ids.length} 个账号授权` : '授予角色'" @save="save">
      <el-form label-position="top" :disabled="busy" class="form-grid">
        <el-form-item label="账号" required class="wide">
          <el-select v-model="draft.subject_ids" aria-label="账号" placeholder="选择一个或多个启用的账号" filterable multiple
            collapse-tags collapse-tags-tooltip :max-collapse-tags="4">
            <el-option v-for="account in accounts" :key="account.id" :value="account.id"
              :label="[account.display_name, account.username].filter(Boolean).join(' / ')" />
          </el-select>
          <p class="field-help">一次最多 100 个账号；已有相同授权的账号会自动跳过。</p>
        </el-form-item>
        <el-form-item label="作用域" required>
          <el-select v-model="draft.scope_type" aria-label="作用域" placeholder="选择作用域" @change="changeScope">
            <el-option v-for="scope in scopeChoices" :key="scope.value" :label="scope.label" :value="scope.value" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="draft.scope_type !== 'global'" label="授权对象" required>
          <el-select v-model="draft.scope_id" aria-label="授权对象" :disabled="!draft.scope_type" placeholder="选择具体项目或命名空间"
            filterable @change="draft.role = undefined">
            <el-option v-for="item in objectChoices" :key="item.scope_id" :value="item.scope_id" :label="item.scope_name" />
          </el-select>
        </el-form-item>
        <el-form-item label="角色" required class="wide">
          <el-select v-model="draft.role" aria-label="角色" :disabled="!roles.length" placeholder="选择此范围内可授予的角色" filterable>
            <el-option v-for="role in roles" :key="role.code" :value="role.code" :label="role.name" />
          </el-select>
          <p v-if="chosenRole?.description" class="field-help">{{ chosenRole.description }}</p>
        </el-form-item>
        <el-form-item label="有效期" class="wide"><GrantExpiryField v-model="draft.expires_at" :disabled="busy" /></el-form-item>
        <el-form-item label="说明" class="wide"><el-input v-model="draft.note" aria-label="授权说明" maxlength="512" placeholder="例如：项目上线支持，月底收回" /></el-form-item>
      </el-form>
    </EditorDialog>
    <EditorDialog :model-value="!!renewing" :title="renewing?.status === 'expired' ? '续期授权' : '修改授权'" :busy="busy" :error="renewError"
      :confirm-disabled="renewal.expires_at === ''" confirm-text="保存" size="small" @update:model-value="renewing = undefined" @save="saveRenewal">
      <div v-if="renewing" class="renew-form">
        <p class="renew-target"><strong>{{ renewing.display_name || renewing.username }}</strong> · {{ renewing.role_name || renewing.role }} · {{ scopeText(renewing) }}</p>
        <el-form label-position="top" :disabled="busy">
          <el-form-item label="有效期"><GrantExpiryField v-model="renewal.expires_at" :current="renewing.expires_at ?? null" :disabled="busy" /></el-form-item>
          <el-form-item label="说明"><el-input v-model="renewal.note" aria-label="授权说明" maxlength="512" /></el-form-item>
        </el-form>
      </div>
    </EditorDialog>
  </div>
</template>

<style scoped>
.el-form .el-select { width: 100%; }
.grant-filters { display: grid; gap: 12px; width: 100%; min-width: 0; }
.grant-filter-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px 16px; }
.grant-context { display: flex; flex-wrap: wrap; gap: 8px; }
.grant-account { display: grid; min-width: 0; }
.grant-account strong { font-weight: 500; }
.grant-account small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.grant-status { display: inline-flex; align-items: center; gap: 6px; }
.grant-status::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: var(--el-color-success); }
.grant-status[data-state=expiring] { color: var(--hi-warning-text); }
.grant-status[data-state=expiring]::before { background: var(--el-color-warning); }
.grant-status[data-state=expired] { color: var(--el-color-danger-dark-2); }
.grant-status[data-state=expired]::before { background: var(--el-color-danger); }
.grant-status[data-state=disabled] { color: var(--hi-text-3); }
.grant-status[data-state=disabled]::before { background: var(--el-color-info-light-3); }
.renew-form { display: grid; gap: 12px; }
.renew-target { margin: 0; padding: 10px 12px; border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); color: var(--hi-text-2); font-size: var(--hi-type-label); }
.renew-target strong { color: var(--hi-text-1); font-weight: 500; }
</style>
