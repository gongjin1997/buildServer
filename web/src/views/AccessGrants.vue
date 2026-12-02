<script setup lang="ts">
import type { Grant } from '@/api/models'
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowDown, Plus } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { BindingBatchResult } from '@/api/generated'
import type { PageResult } from '@/api/types'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import GrantEditor from '@/components/GrantEditor.vue'
import GrantExpiryField from '@/components/GrantExpiryField.vue'
import PageHeader from '@/components/PageHeader.vue'
import SearchForm from '@/components/SearchForm.vue'
import StatusFilter from '@/components/StatusFilter.vue'
import { useListLocation } from '@/composables/useListLocation'
import { confirmAction } from '@/composables/workflow'
import { grantScopeText, renewedExpiry, scopeLabels, type GrantScope, type RoleCatalog } from '@/domain/access'
import { errorMessage, formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'

type Status = '' | 'active' | 'expiring' | 'expired' | 'disabled'
const route = useRoute(), router = useRouter(), session = useSession()
const list = useListLocation()
const table = ref<TableHandle>()
const filters = ['q', 'scope_type', 'status', 'user_id', 'role', 'binding_id', 'scope_id', 'production'] as const
const params = computed(() => Object.fromEntries(filters.map((key) => [key, list.value(key) || undefined])))
const search = ref('')
const scopeFilter = ref('')
const roleFilter = ref('')
watch([() => list.value('q'), () => list.value('scope_type'), () => list.value('role')], ([q, scope, role]) => {
  search.value = q
  scopeFilter.value = scope
  roleFilter.value = role
}, { immediate: true })
const status = computed<Status>({
  get: () => (['active', 'expiring', 'expired', 'disabled'].includes(list.value('status')) ? list.value('status') as Status : ''),
  set: value => { void list.filter({ status: value || undefined }) },
})
const productionOnly = computed({
  get: () => list.value('production') === '1',
  set: (value: boolean) => { void list.filter({ production: value ? '1' : undefined }) },
})
const summary = ref<Record<string, number>>({})
const statusItems = computed(() => [
  { key: '' as Status, title: '全部', count: summary.value.total },
  { key: 'active' as Status, title: '有效', count: summary.value.active, tone: 'success' as const },
  { key: 'expiring' as Status, title: '7 天内到期', count: summary.value.expiring, tone: 'warning' as const },
  { key: 'expired' as Status, title: '已过期', count: summary.value.expired, tone: 'danger' as const },
  { key: 'disabled' as Status, title: '已停用', count: summary.value.disabled, tone: 'info' as const },
])
const scopeTypes = (['global', 'project', 'environment', 'namespace'] as GrantScope[]).map(value => ({ value, label: scopeLabels[value] }))
const roleOptions = ref<{ code: string; name: string }[]>([])
function searchGrants(reset = false) {
  if (reset) {
    search.value = ''
    scopeFilter.value = ''
    roleFilter.value = ''
  }
  void list.filter({
    q: search.value.trim() || undefined, scope_type: scopeFilter.value || undefined, role: roleFilter.value || undefined,
    ...(reset && { status: undefined, production: undefined, user_id: undefined, user_name: undefined, role_name: undefined, binding_id: undefined, scope_id: undefined }),
  })
}
const context = computed(() => [
  ...(params.value.user_id ? [{ key: 'user', label: '账号 ' + (list.value('user_name') || '#' + params.value.user_id) }] : []),
  ...(params.value.binding_id ? [{ key: 'binding', label: '授权 #' + params.value.binding_id }] : []),
  ...(params.value.scope_id ? [{ key: 'scope', label: (scopeLabels[params.value.scope_type as GrantScope] ?? '对象') + ' #' + params.value.scope_id }] : []),
])
function removeContext(key: string) {
  if (key === 'user') void list.filter({ user_id: undefined, user_name: undefined })
  if (key === 'binding') void list.filter({ binding_id: undefined })
  if (key === 'scope') void list.filter({ scope_id: undefined })
}
const columns = [
  { field: 'username', title: '账号', minWidth: 150 }, { field: 'role_name', title: '角色', minWidth: 190, overflowTooltip: false },
  { field: 'scope_name', title: '授权范围', minWidth: 200, overflowTooltip: false }, { field: 'status', title: '状态', minWidth: 120 },
  { field: 'expires_at', title: '有效期', minWidth: 150 }, { field: 'created_at', title: '授权人', minWidth: 150 },
  { field: 'note', title: '说明', minWidth: 120 },
]
function loaded(result: PageResult<Grant>) {
  summary.value = (result as PageResult<Grant> & { summary?: Record<string, number> }).summary ?? {}
}
function daysLeft(row: Grant) {
  return Math.max(0, Math.ceil((new Date(row.expires_at ?? '').getTime() - Date.now()) / 86400000))
}
const scopeLine = (row: Grant) => grantScopeText(row)

// Selection and batch actions.
const selected = ref<Grant[]>([])
const selectable = (row: Grant) => !!row.can_update
const renewable = computed(() => selected.value.filter(row => row.expires_at))
const busy = ref(false)
const fresh = ref<number[]>([])
let freshTimer: ReturnType<typeof setTimeout> | undefined
onScopeDispose(() => clearTimeout(freshTimer))
function flash(ids: number[]) {
  clearTimeout(freshTimer)
  fresh.value = ids
  freshTimer = setTimeout(() => { fresh.value = [] }, 3000)
}
function report(result: BindingBatchResult, done: string) {
  const reasons = [...new Set(result.skipped.map(item => item.reason))].join('；')
  if (result.skipped.length) ElMessage.warning(`${done} ${result.updated} 条；${result.skipped.length} 条未处理：${reasons}`)
  else ElMessage.success(`${done} ${result.updated} 条`)
}
async function batch(rows: Grant[], body: { action: 'renew' | 'revoke'; days?: number; expires_at?: null }, done: string) {
  if (busy.value || !rows.length) return
  busy.value = true
  try {
    const result = await api.post<BindingBatchResult>('/api/bindings/batch', { ids: rows.map(row => row.id), ...body })
    report(result, done)
    table.value?.clearSelection()
    await table.value?.reload()
    if (body.action === 'renew') flash(rows.map(row => row.id))
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '操作失败'))
  } finally {
    busy.value = false
  }
}
const renewDays = [30, 90, 180]
function renewText(row: Grant, days: number) {
  const date = renewedExpiry(row.expires_at, days)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `延长 ${days} 天（至 ${date.getFullYear()}/${pad(date.getMonth() + 1)}/${pad(date.getDate())}）`
}
async function renew(rows: Grant[], days: number | null) {
  const targets = days == null ? rows : rows.filter(row => row.expires_at)
  if (days == null && !(await confirmAction(`将 ${rows.length} 条授权改为长期有效？`, '长期有效的授权不会自动到期，需要时请手动撤销。'))) return
  await batch(targets, days == null ? { action: 'renew', expires_at: null } : { action: 'renew', days }, days == null ? '已改为长期有效' : `已续期 ${days} 天`)
}
async function revoke(rows: Grant[]) {
  if (!rows.length) return
  const names = rows.slice(0, 3).map(row => `${row.display_name || row.username} · ${row.role_name || row.role}`).join('、')
  const tip = rows.length > 3 ? `${names} 等 ${rows.length} 条授权将立即失效。` : `${names} 将立即失效。`
  if (!(await confirmAction(rows.length > 1 ? `撤销所选 ${rows.length} 条授权？` : '撤销这条授权？', tip))) return
  await batch(rows, { action: 'revoke' }, '已撤销')
}

// Grant wizard, also opened from account and role pages through ?grant=<ids>&grant_role=<code>.
const granting = ref<{ accounts?: number[]; role?: string; scope?: { type: GrantScope; id: number } }>()
async function created(ids: number[]) {
  if (list.page.value !== 1) await list.paginate(1, list.size.value)
  await table.value?.reload()
  flash(ids)
}

// Editing the expiry date or note of one grant.
const editing = ref<Grant>()
const edit = ref<{ expires_at: string | null; note: string }>({ expires_at: null, note: '' })
const editError = ref('')
function openEdit(row: Grant) {
  editing.value = row
  edit.value = { expires_at: row.expires_at ?? null, note: row.note || '' }
  editError.value = ''
}
async function saveEdit() {
  const row = editing.value
  if (!row || busy.value || edit.value.expires_at === '') return
  busy.value = true
  editError.value = ''
  try {
    await api.put(`/api/bindings/${row.id}`, { expires_at: edit.value.expires_at ?? '', note: edit.value.note.trim() })
    editing.value = undefined
    await table.value?.reload()
    flash([row.id])
    ElMessage.success('授权已更新')
  } catch (reason) {
    editError.value = errorMessage(reason, '更新授权失败')
  } finally {
    busy.value = false
  }
}

let rolesRequest: AbortController | undefined
onScopeDispose(() => rolesRequest?.abort())
onMounted(async () => {
  const preset = String(route.query.grant || '').split(',').map(Number).filter(id => Number.isSafeInteger(id) && id > 0)
  const presetRole = typeof route.query.grant_role === 'string' ? route.query.grant_role : ''
  const [type, id] = String(route.query.grant_scope || '').split(':')
  if (preset.length || presetRole) {
    granting.value = {
      accounts: preset, role: presetRole || undefined,
      scope: type && Number(id) > 0 ? { type: type as GrantScope, id: Number(id) } : undefined,
    }
    void router.replace({ query: { ...route.query, grant: undefined, grant_role: undefined, grant_scope: undefined } })
  }
  const request = new AbortController()
  rolesRequest = request
  try {
    const roles = await api.get<RoleCatalog>('/api/roles', {}, request.signal)
    roleOptions.value = roles.items.map(role => ({ code: role.code, name: role.name }))
  } catch {
    // The role filter is optional; the list works without it.
  }
})
</script>

<template>
  <div class="stack collection-page grants-page">
    <PageHeader title="授权" :refresh="() => table?.reload()" />
    <!-- @vue-generic {Grant} -->
    <DataTable ref="table" v-model:selected="selected" endpoint="/api/bindings" aria-label="角色授权" empty-title="暂无授权"
      :params="params" :columns="columns" :action-width="196" :current-page="list.page.value" :page-size="list.size.value"
      :selectable="selectable" :highlight-keys="fresh"
      :mobile-fields="['username', 'role_name', 'scope_name', 'status', 'expires_at']" @paginate="list.paginate" @loaded="loaded">
      <template #filters>
        <div class="grant-filters">
          <SearchForm label="授权筛选" @submit="searchGrants()" @reset="searchGrants(true)">
            <label class="search-keyword"><span>关键词</span><el-input v-model="search" placeholder="账号、角色、范围或说明" clearable /></label>
            <label>作用域<el-select v-model="scopeFilter" placeholder="全部作用域" clearable>
              <el-option v-for="item in scopeTypes" :key="item.value" :label="item.label" :value="item.value" />
            </el-select></label>
            <label>角色<el-select v-model="roleFilter" placeholder="全部角色" clearable filterable>
              <el-option v-for="item in roleOptions" :key="item.code" :label="item.name" :value="item.code" />
            </el-select></label>
          </SearchForm>
          <div class="grant-filter-row">
            <StatusFilter v-model="status" label="授权状态" :items="statusItems" />
            <div class="grant-filter-side">
              <div v-if="context.length" class="grant-context">
                <el-tag v-for="item in context" :key="item.key" closable @close="removeContext(item.key)">{{ item.label }}</el-tag>
              </div>
              <el-switch v-model="productionOnly" :active-text="`只看生产授权${summary.production != null ? '（' + summary.production + '）' : ''}`" />
            </div>
          </div>
        </div>
      </template>
      <template #operations>
        <el-button type="primary" :icon="Plus" @click="granting = {}">新增授权</el-button>
      </template>
      <template #feedback>
        <Transition name="batch-bar">
          <div v-if="selected.length" class="grant-batch" role="toolbar" aria-label="批量操作">
            <span class="grant-batch-count">已选择 <strong>{{ selected.length }}</strong> 条授权</span>
            <el-dropdown trigger="click" :disabled="busy" @command="(command: number | 'forever') => renew(selected, command === 'forever' ? null : command)">
              <el-button :loading="busy">续期<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item v-for="days in renewDays" :key="days" :command="days" :disabled="!renewable.length">
                    各自延长 {{ days }} 天<template v-if="renewable.length < selected.length">（{{ renewable.length }} 条有到期时间）</template>
                  </el-dropdown-item>
                  <el-dropdown-item divided command="forever">改为长期有效</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <el-button type="danger" plain :disabled="busy" @click="revoke(selected)">撤销</el-button>
            <el-button link :disabled="busy" @click="table?.clearSelection()">取消选择</el-button>
          </div>
        </Transition>
      </template>
      <template #cell-username="{ row }">
        <span class="grant-account"><strong>{{ row.display_name || row.username }}</strong><small>{{ row.username }}</small></span>
      </template>
      <template #cell-role_name="{ row }">
        <span class="grant-role">
          <el-tooltip v-if="row.capabilities?.length" placement="top" :show-after="200">
            <template #content><ul class="grant-caps-tip"><li v-for="cap in row.capabilities" :key="cap">{{ cap }}</li></ul></template>
            <span class="grant-role-name" tabindex="0">{{ row.role_name || row.role }}</span>
          </el-tooltip>
          <span v-else class="grant-role-name">{{ row.role_name || row.role }}</span>
          <el-tag v-if="row.production" type="danger" size="small" effect="plain">生产</el-tag>
        </span>
      </template>
      <template #cell-scope_name="{ row }">
        <span class="grant-scope">
          <span class="grant-scope-type" :data-type="row.scope_type">{{ scopeLabels[row.scope_type as GrantScope] ?? row.scope_type }}</span>
          <span class="grant-scope-name" :title="scopeLine(row)">{{ row.scope_type === 'global' ? '所有项目与环境' : row.scope_name || '#' + row.scope_id }}</span>
          <small v-if="row.scope_type === 'environment'">{{ row.namespace_count ?? 0 }} 个命名空间</small>
          <small v-else-if="row.scope_type === 'namespace' && row.cluster_name">{{ row.cluster_name }}</small>
        </span>
      </template>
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
        <template v-if="row.can_update">
          <el-dropdown v-if="row.expires_at" trigger="click" :disabled="busy" @command="(days: number | 'edit') => days === 'edit' ? openEdit(row) : renew([row], days)">
            <el-button link type="primary">续期<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-for="days in renewDays" :key="days" :command="days">{{ renewText(row, days) }}</el-dropdown-item>
                <el-dropdown-item divided command="edit">修改有效期与说明…</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
          <el-button v-else link type="primary" @click="openEdit(row)">修改</el-button>
        </template>
        <el-button v-if="row.can_revoke" link type="danger" :disabled="busy" @click="revoke([row])">撤销</el-button>
        <span v-else-if="row.role === 'platform_admin'" class="muted">由账号维护</span>
        <RouterLink v-if="session.global('audit.view')" :to="{ path: '/audit', query: { object_type: 'binding', object_id: String(row.id) } }">审计</RouterLink>
      </template>
    </DataTable>
    <GrantEditor v-if="granting" :model-value="!!granting" :preset-accounts="granting.accounts" :preset-role="granting.role" :preset-scope="granting.scope"
      @update:model-value="granting = undefined" @saved="created" />
    <EditorDialog :model-value="!!editing" title="修改授权" :busy="busy" :error="editError"
      :confirm-disabled="edit.expires_at === ''" confirm-text="保存" size="small" @update:model-value="editing = undefined" @save="saveEdit">
      <div v-if="editing" class="renew-form">
        <p class="renew-target"><strong>{{ editing.display_name || editing.username }}</strong> · {{ editing.role_name || editing.role }} · {{ scopeLine(editing) }}</p>
        <el-form label-position="top" :disabled="busy">
          <el-form-item label="有效期"><GrantExpiryField v-model="edit.expires_at" :current="editing.expires_at ?? null" :disabled="busy" /></el-form-item>
          <el-form-item label="说明"><el-input v-model="edit.note" aria-label="授权说明" maxlength="512" /></el-form-item>
        </el-form>
      </div>
    </EditorDialog>
  </div>
</template>

<style scoped>
.el-form .el-select { width: 100%; }
.grant-filters { display: grid; gap: 12px; width: 100%; min-width: 0; }
.grant-filter-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px 16px; }
.grant-filter-side { display: flex; flex-wrap: wrap; align-items: center; gap: 10px 16px; }
.grant-context { display: flex; flex-wrap: wrap; gap: 8px; }
.grant-batch {
  display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin-bottom: 12px; padding: 8px 12px;
  border: 1px solid var(--el-color-primary-light-7); border-radius: var(--hi-radius-sm); background: var(--el-color-primary-light-9);
}
.grant-batch .el-button + .el-button { margin-left: 0; }
.grant-batch-count { margin-right: auto; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.grant-batch-count strong { color: var(--el-color-primary); font-variant-numeric: tabular-nums; }
.batch-bar-enter-active, .batch-bar-leave-active { transition: opacity .18s ease, transform .18s ease; }
.batch-bar-enter-from, .batch-bar-leave-to { opacity: 0; transform: translateY(-4px); }
.grant-account { display: grid; min-width: 0; }
.grant-account strong { font-weight: 500; }
.grant-account small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.grant-role { display: inline-flex; align-items: center; gap: 6px; min-width: 0; max-width: 100%; }
.grant-role-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.grant-role-name[tabindex] { border-bottom: 1px dashed var(--hi-border); cursor: help; }
.grant-caps-tip { margin: 0; padding-left: 14px; line-height: 1.7; }
.grant-scope { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 6px; min-width: 0; }
.grant-scope-type {
  flex: none; padding: 0 6px; border-radius: 4px; background: var(--hi-bg-soft); color: var(--hi-text-2); font-size: 11px; line-height: 18px;
}
.grant-scope-type[data-type=environment] { background: var(--el-color-primary-light-9); color: var(--el-color-primary-dark-2); }
.grant-scope-type[data-type=global] { background: var(--el-color-warning-light-9); color: var(--hi-warning-text); }
.grant-scope-name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.grant-scope small { flex-basis: 100%; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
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
