<script setup lang="ts">
import SearchForm from '@/components/SearchForm.vue'
import { formatValue } from '@/domain/format'
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import PageHeader from '@/components/PageHeader.vue'
import { useListLocation } from '@/composables/useListLocation'
import { confirmAction, useDraft } from '@/composables/workflow'
import { useSession } from '@/stores/session'

type Scope = 'global' | 'project' | 'namespace'
interface GrantObject {
  scope_type: Scope
  scope_id: number
  scope_name: string
  roles: { code: string; name: string; description?: string }[]
}
interface CandidateAccount { id: number; username: string; display_name?: string }
const route = useRoute(), session = useSession()
const list = useListLocation()
const table = ref<InstanceType<typeof DataTable>>()
const scopeTypes = [
  { value: 'global', label: '全平台' }, { value: 'project', label: '项目' }, { value: 'namespace', label: '命名空间' },
]
const scopeText: Record<Scope, string> = { global: '全平台', project: '项目', namespace: '命名空间' }
const filters = ['q', 'scope_type', 'status', 'user_id', 'role', 'binding_id', 'scope_id'] as const
const params = computed(() => Object.fromEntries(filters.map((key) => [key, list.value(key) || undefined])))
const search = ref('')
const scopeFilter = ref('')
const statusFilter = ref('')
watch([() => list.value('q'), () => list.value('scope_type'), () => list.value('status')], ([q, scope, status]) => {
  search.value = q
  scopeFilter.value = scope
  statusFilter.value = status
}, { immediate: true })
function searchGrants(reset = false) {
  if (reset) {
    search.value = ''
    scopeFilter.value = ''
    statusFilter.value = ''
  }
  void list.filter({
    q: search.value.trim() || undefined, scope_type: scopeFilter.value || undefined, status: statusFilter.value || undefined,
    ...(reset && { user_id: undefined, user_name: undefined, role: undefined, role_name: undefined, binding_id: undefined, scope_id: undefined }),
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
  { field: 'username', title: '账号', minWidth: 135 }, { field: 'role_name', title: '角色', minWidth: 145 },
  { field: 'scope_name', title: '授权范围', minWidth: 140 }, { field: 'status', title: '状态', minWidth: 90 },
  { field: 'expires_at', title: '有效期', minWidth: 140 }, { field: 'note', title: '说明', minWidth: 115 },
]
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
    if (!request.signal.aborted) candidatesError.value = reason instanceof Error ? reason.message : '授权候选加载失败'
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
async function reload() {
  await Promise.all([table.value?.reload(), loadCandidates()])
}
onMounted(loadCandidates)

const draft = ref<{ subject_id?: number; scope_type?: Scope; scope_id?: number; role?: string; expires_at?: Date; note: string }>({ note: '' })
const open = ref(false)
const busy = ref(false)
const error = ref('')
const revoking = ref<number>()
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
const scopeChoices = computed(() => scopeTypes.filter(({ value }) => objects.value.some((item) => item.scope_type === value)))
const objectChoices = computed(() => objects.value.filter((item) => item.scope_type === draft.value.scope_type))
const roles = computed(() => objectChoices.value.find((item) => item.scope_id === draft.value.scope_id)?.roles || [])
const canSave = computed(() => !!draft.value.subject_id && roles.value.some((role) => role.code === draft.value.role))
function openForm() {
  const account = accounts.value.find(({ id }) => String(id) === route.query.user_id)
  draft.value = { subject_id: account?.id, note: '' }
  if (account && params.value.scope_type && scopeChoices.value.some(({ value }) => value === params.value.scope_type)) {
    draft.value.scope_type = params.value.scope_type as Scope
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
  if (data.expires_at && data.expires_at <= new Date()) {
    error.value = '到期时间必须晚于现在'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await api.post('/api/bindings', { ...data, expires_at: data.expires_at?.toISOString(), note: data.note.trim() })
    clean()
    open.value = false
    await table.value?.reload()
    ElMessage.success('授权已保存')
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '授权失败'
  } finally {
    busy.value = false
  }
}
async function revoke(row: Row) {
  if (revoking.value != null || !row.can_revoke) return
  revoking.value = row.id
  try {
    if (!await confirmAction('撤销这条授权？', row.username + ' 将失去在此范围获授的「' + (row.role_name || row.role) + '」。')) return
    await api.del('/api/bindings/' + row.id)
    await table.value?.reload()
    ElMessage.success('已撤销授权')
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : '撤销授权失败')
  } finally {
    revoking.value = undefined
  }
}
</script>

<template>
  <div class="stack collection-page">
    <PageHeader title="授权" :refresh="reload" />
    <el-alert v-if="candidatesError" :title="candidatesError" type="error" show-icon :closable="false">
      <el-button link type="primary" @click="loadCandidates">重试</el-button>
    </el-alert>
    <DataTable ref="table" endpoint="/api/bindings" aria-label="角色授权" empty-title="暂无授权"
      :params="params" :columns="columns" :action-width="148" :current-page="list.page.value" :page-size="list.size.value"
      :mobile-fields="['username', 'role_name', 'scope_name', 'status', 'expires_at']" @paginate="list.paginate">
      <template #filters>
        <SearchForm label="授权筛选" @submit="searchGrants()" @reset="searchGrants(true)">
          <label class="search-keyword"><span>关键词</span><el-input v-model="search" placeholder="账号、角色或范围" clearable /></label>
          <label>作用域<el-select v-model="scopeFilter" placeholder="全部作用域" clearable>
            <el-option v-for="item in scopeTypes" :key="item.value" :label="item.label" :value="item.value" />
          </el-select></label>
          <label>状态<el-select v-model="statusFilter" placeholder="全部状态" clearable>
            <el-option label="有效" value="active" /><el-option label="已过期" value="expired" /><el-option label="已停用" value="disabled" />
          </el-select></label>
        </SearchForm>
        <div v-if="context.length" class="grant-context">
          <el-tag v-for="item in context" :key="item.key" closable @close="removeContext(item.key)">{{ item.label }}</el-tag>
        </div>
      </template>
      <template #operations>
        <el-button v-if="objects.length && accounts.length" type="primary" :loading="loading" @click="openForm">新增授权</el-button>
      </template>
      <template #cell-username="{ row }"><strong>{{ row.username }}</strong><small v-if="row.display_name" class="grant-name">{{ row.display_name }}</small></template>
      <template #cell-role_name="{ row }">{{ row.role_name || row.role }}</template>
      <template #cell-scope_name="{ row }">{{ row.scope_type === 'global' ? scopeText.global : scopeText[row.scope_type as Scope] + ' · ' + (row.scope_name || '#' + row.scope_id) }}</template>
      <template #cell-status="{ row }">
        <el-tag size="small" :type="row.status === 'active' ? 'success' : 'info'">{{ row.status === 'active' ? '有效' : row.status === 'expired' ? '已过期' : '已停用' }}</el-tag>
      </template>
      <template #cell-expires_at="{ row, value }">{{ row.expires_at ? formatValue('expires_at', value) : '长期有效' }}</template>
      <template #actions="{ row }">
        <RouterLink v-if="session.global('audit.view')" :to="{ path: '/audit', query: { object_type: 'binding', object_id: String(row.id) } }">审计</RouterLink>
        <el-button v-if="row.can_revoke" link type="danger" :disabled="revoking != null" :loading="revoking === row.id" @click="revoke(row)">撤销</el-button>
        <span v-else-if="row.role === 'platform_admin'" class="muted">由账号维护</span>
      </template>
    </DataTable>
    <EditorDialog v-model="open" title="新增授权" :busy="busy" :error="error" :before-close="allowed" :confirm-disabled="!canSave"
      confirm-text="授予角色" @save="save">
      <el-form label-position="top" :disabled="busy" class="form-grid">
        <el-form-item label="账号" required>
          <el-select v-model="draft.subject_id" aria-label="账号" placeholder="选择启用的账号" filterable
            @change="draft.scope_type = undefined; changeScope()">
            <el-option v-for="account in accounts" :key="account.id" :value="account.id"
              :label="[account.display_name, account.username].filter(Boolean).join(' / ')" />
          </el-select>
        </el-form-item>
        <el-form-item label="作用域" required>
          <el-select v-model="draft.scope_type" aria-label="作用域" :disabled="!draft.subject_id" placeholder="选择作用域" @change="changeScope">
            <el-option v-for="scope in scopeChoices" :key="scope.value" :label="scope.label" :value="scope.value" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="draft.scope_type !== 'global'" label="授权对象" required>
          <el-select v-model="draft.scope_id" aria-label="授权对象" :disabled="!draft.scope_type" placeholder="选择具体项目或命名空间"
            filterable @change="draft.role = undefined">
            <el-option v-for="item in objectChoices" :key="item.scope_id" :value="item.scope_id" :label="item.scope_name" />
          </el-select>
        </el-form-item>
        <el-form-item label="角色" required>
          <el-select v-model="draft.role" aria-label="角色" :disabled="!roles.length" placeholder="选择此范围内可授予的角色" filterable>
            <el-option v-for="role in roles" :key="role.code" :value="role.code" :label="role.name" />
          </el-select>
        </el-form-item>
        <el-form-item label="到期时间">
          <el-date-picker v-model="draft.expires_at" type="datetime" placeholder="留空为长期授权" aria-label="到期时间" />
        </el-form-item>
        <el-form-item label="说明" class="wide"><el-input v-model="draft.note" aria-label="授权说明" maxlength="512" /></el-form-item>
      </el-form>
    </EditorDialog>
  </div>
</template>

<style scoped>
.el-form .el-select { width: 100%; }
.grant-context { display: flex; width: 100%; flex-wrap: wrap; gap: 8px; }
.grant-name { display: block; margin-top: 3px; color: var(--hi-text-3); }
</style>
