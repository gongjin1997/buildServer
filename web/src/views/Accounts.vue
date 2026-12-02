<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowDown, Plus, Upload } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { AccountListItem, AccountPage, AccountSummary } from '@/api/generated'
import type { PageResult } from '@/api/types'
import AccountDrawer from '@/components/AccountDrawer.vue'
import AccountEditorDialog from '@/components/AccountEditorDialog.vue'
import AccountImportDialog from '@/components/AccountImportDialog.vue'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import GrantEditor from '@/components/GrantEditor.vue'
import ListSearch from '@/components/ListSearch.vue'
import PageHeader from '@/components/PageHeader.vue'
import PasswordResetDialog from '@/components/PasswordResetDialog.vue'
import StatusFilter from '@/components/StatusFilter.vue'
import { useListLocation } from '@/composables/useListLocation'
import { recycleObject } from '@/composables/useRecycle'
import { confirmAction } from '@/composables/workflow'
import { errorMessage, formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'

type Status = '' | 'enabled' | 'disabled' | 'password_pending' | 'admin'
const session = useSession(), list = useListLocation()
const table = ref<TableHandle>()
// Accounts chosen for a grant: one row, the selection or the account open in the drawer.
const selected = ref<AccountListItem[]>([])
const granting = ref<number[]>()
const grantable = (row: AccountListItem) => row.enabled
const search = ref(list.value('q'))
watch(() => list.value('q'), value => { search.value = value })
const status = computed<Status>({
  get: () => (['enabled', 'disabled', 'password_pending', 'admin'].includes(list.value('status')) ? list.value('status') as Status : ''),
  set: value => { void list.filter({ status: value || undefined }) },
})
const params = computed(() => ({ q: list.value('q') || undefined, status: status.value || undefined }))
const summary = ref<AccountSummary>()
const statusItems = computed(() => [
  { key: '' as Status, title: '全部', count: summary.value?.total },
  { key: 'enabled' as Status, title: '已启用', count: summary.value?.enabled, tone: 'success' as const },
  { key: 'disabled' as Status, title: '已停用', count: summary.value?.disabled, tone: 'info' as const },
  { key: 'password_pending' as Status, title: '待修改密码', count: summary.value?.password_pending, tone: 'warning' as const },
  { key: 'admin' as Status, title: '平台管理员', count: summary.value?.admins, tone: 'primary' as const },
])
const columns = [
  { field: 'username', title: '账号', minWidth: 210 }, { field: 'email', title: '邮箱', minWidth: 180 },
  { field: 'roles', title: '授权', minWidth: 200, overflowTooltip: false }, { field: 'enabled', title: '状态', minWidth: 110 },
  { field: 'last_login_at', title: '最近登录', minWidth: 150 },
]
const canManage = computed(() => session.global('user.manage'))
const editing = ref<AccountListItem>()
const editorOpen = ref(false)
const resetting = ref<AccountListItem>()
const viewing = ref<AccountListItem>()
const importOpen = ref(false)
const toggling = ref<number>()

function loaded(result: PageResult<AccountListItem>) {
  const page = result as unknown as AccountPage
  summary.value = page.summary
  if (viewing.value) viewing.value = page.items.find(item => item.id === viewing.value!.id) ?? viewing.value
}
// Table slots expose generic rows; these handlers receive account rows from /api/users.

function canEditRow(row: AccountListItem) {
  return canManage.value && (!row.platform_admin || session.global('platform.admin'))
}
const isSelf = (row: AccountListItem) => row.id === session.user?.id
function openEditor(row?: AccountListItem) {
  editing.value = row && row
  editorOpen.value = true
}
function view(row: AccountListItem) {
  viewing.value = row
}
function reset(row: AccountListItem) {
  resetting.value = row
}
async function toggle(row: AccountListItem) {
  if (toggling.value) return
  if (row.enabled && !(await confirmAction(`停用账号 ${row.username}？`, '停用后该账号立即退出所有会话，API 令牌失效；之后可以重新启用。'))) return
  toggling.value = row.id
  try {
    await api.put(`/api/users/${row.id}`, { enabled: !row.enabled })
    ElMessage.success(row.enabled ? '账号已停用' : '账号已启用')
    await table.value?.reload()
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '操作失败'))
  } finally {
    toggling.value = undefined
  }
}
async function remove(row: AccountListItem) {
  if (await recycleObject('user', row.id)) {
    viewing.value = undefined
    useWorkspaceStore().invalidate()
    await table.value?.reload()
  }
}
function changed() {
  void table.value?.reload()
}
function granted() {
  table.value?.clearSelection()
  void table.value?.reload(true)
}
const initial = (row: AccountListItem) => String(row.display_name || row.username).slice(0, 1).toUpperCase()
// The administrator identity has its own tag; other roles follow it.
const otherRoles = (row: AccountListItem) => row.roles.filter(name => !(row.platform_admin && name === '平台管理员'))
</script>

<template>
  <div class="stack collection-page accounts-page">
    <PageHeader title="账号" :refresh="() => table?.reload()" />
    <!-- @vue-generic {AccountListItem} -->
    <DataTable ref="table" v-model:selected="selected" endpoint="/api/users" aria-label="平台账号" empty-title="暂无账号" :params="params" :columns="columns"
      :action-width="196" :current-page="list.page.value" :page-size="list.size.value" :selectable="canManage ? grantable : undefined"
      :mobile-fields="['username', 'roles', 'enabled', 'last_login_at']" @paginate="list.paginate" @loaded="loaded">
      <template #filters>
        <div class="accounts-filters">
          <ListSearch v-model="search" label="搜索账号" placeholder="用户名、显示名称或邮箱"
            @submit="list.filter({ q: $event || undefined })" @reset="list.filter({ q: undefined, status: undefined })" />
          <StatusFilter v-model="status" label="账号状态" :items="statusItems" />
        </div>
      </template>
      <template #operations>
        <template v-if="canManage">
          <el-button :icon="Upload" @click="importOpen = true">批量导入</el-button>
          <el-button type="primary" :icon="Plus" @click="openEditor()">新增账号</el-button>
        </template>
      </template>
      <template #feedback>
        <Transition name="batch-bar">
          <div v-if="selected.length" class="accounts-batch" role="toolbar" aria-label="批量操作">
            <span>已选择 <strong>{{ selected.length }}</strong> 个账号</span>
            <el-button type="primary" @click="granting = selected.map(row => row.id)">为所选账号授权</el-button>
            <el-button link @click="table?.clearSelection()">取消选择</el-button>
          </div>
        </Transition>
      </template>
      <template #cell-username="{ row }">
        <button type="button" class="account-cell" :title="'查看 ' + row.username" @click="view(row)">
          <span class="account-initial" :class="{ 'is-off': !row.enabled }" aria-hidden="true">{{ initial(row) }}</span>
          <span class="account-names">
            <strong>{{ row.display_name || row.username }}</strong>
            <small>{{ row.username }}<template v-if="isSelf(row)"> · 当前账号</template></small>
          </span>
        </button>
      </template>
      <template #cell-email="{ value }"><span :class="{ muted: !value }">{{ value || '未填写' }}</span></template>
      <template #cell-roles="{ row }">
        <div class="account-roles">
          <el-tag v-if="row.platform_admin" size="small">平台管理员</el-tag>
          <el-tag v-for="name in otherRoles(row).slice(0, 2)" :key="name" size="small" type="info">{{ name }}</el-tag>
          <span v-if="otherRoles(row).length > 2" class="muted" :title="otherRoles(row).join('、')">+{{ otherRoles(row).length - 2 }}</span>
          <el-button v-if="!row.grant_count && row.enabled && canManage" link type="primary" class="account-grant-link"
            @click="granting = [row.id]">未授权，去授权</el-button>
          <span v-else-if="!row.grant_count" class="muted">未授权</span>
        </div>
      </template>
      <template #cell-enabled="{ row }">
        <span class="account-status" :data-state="!row.enabled ? 'off' : row.must_change_password ? 'pending' : 'on'">
          {{ !row.enabled ? '已停用' : row.must_change_password ? '待改密' : '已启用' }}
        </span>
      </template>
      <template #cell-last_login_at="{ value }">
        <span :class="{ muted: !value }">{{ value ? formatValue('last_login_at', value) : '从未登录' }}</span>
      </template>
      <template #actions="{ row }">
        <template v-if="canEditRow(row)">
          <el-button link type="primary" @click="openEditor(row)">编辑</el-button>
          <el-button v-if="!isSelf(row)" link type="primary" @click="reset(row)">重置密码</el-button>
          <el-dropdown v-if="!isSelf(row)" trigger="click">
            <el-button link :aria-label="'更多 ' + row.username + ' 操作'">更多<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-if="row.enabled" @click="granting = [row.id]">授予角色</el-dropdown-item>
                <el-dropdown-item :disabled="toggling === row.id" @click="toggle(row)">{{ row.enabled ? '停用账号' : '启用账号' }}</el-dropdown-item>
                <el-dropdown-item @click="view(row)">查看详情</el-dropdown-item>
                <el-dropdown-item v-if="!row.platform_admin" divided class="danger-item" @click="remove(row)">删除账号</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </template>
        <el-button v-else link type="primary" @click="view(row)">查看</el-button>
      </template>
    </DataTable>
    <AccountDrawer :account="viewing" @close="viewing = undefined" @edit="viewing && openEditor(viewing)" @reset="viewing && reset(viewing)"
      @toggle="viewing && toggle(viewing)" @granted="granted" />
    <GrantEditor v-if="granting" :model-value="!!granting" :preset-accounts="granting" @update:model-value="granting = undefined" @saved="granted" />
    <AccountEditorDialog v-if="editorOpen" v-model="editorOpen" :account="editing" @saved="changed" />
    <PasswordResetDialog v-if="resetting" :model-value="!!resetting" :account="resetting" @update:model-value="resetting = undefined" @reset="changed" />
    <AccountImportDialog v-if="importOpen" v-model="importOpen" @imported="changed" />
  </div>
</template>

<style scoped>
.accounts-filters { display: grid; gap: 12px; width: 100%; min-width: 0; }
.accounts-batch {
  display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin-bottom: 12px; padding: 8px 12px;
  border: 1px solid var(--el-color-primary-light-7); border-radius: var(--hi-radius-sm); background: var(--el-color-primary-light-9);
  color: var(--hi-text-2); font-size: var(--hi-type-label);
}
.accounts-batch > span { margin-right: auto; }
.accounts-batch strong { color: var(--el-color-primary); font-variant-numeric: tabular-nums; }
.accounts-batch .el-button + .el-button { margin-left: 0; }
.batch-bar-enter-active, .batch-bar-leave-active { transition: opacity .18s ease, transform .18s ease; }
.batch-bar-enter-from, .batch-bar-leave-to { opacity: 0; transform: translateY(-4px); }
.account-cell {
  display: flex; align-items: center; gap: 10px; max-width: 100%; padding: 0; border: 0; background: none;
  color: inherit; font: inherit; text-align: left; cursor: pointer;
}
.account-cell:hover strong { color: var(--el-color-primary); }
.account-cell:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 2px; border-radius: 4px; }
.account-initial {
  flex: none; display: grid; place-items: center; width: 32px; height: 32px; border-radius: 50%;
  background: var(--el-color-primary-light-9); color: var(--el-color-primary); font-weight: 600; font-size: 13px;
}
.account-initial.is-off { background: var(--hi-unknown-bg); color: var(--hi-text-3); }
.account-names { display: grid; min-width: 0; }
.account-names strong { overflow: hidden; color: var(--hi-text-1); font-weight: 500; text-overflow: ellipsis; white-space: nowrap; }
.account-names small { overflow: hidden; color: var(--hi-text-3); font-size: var(--hi-type-caption); text-overflow: ellipsis; white-space: nowrap; }
.account-roles { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 6px; }
.account-grant-link { font-size: var(--hi-type-caption); }
.account-status { display: inline-flex; align-items: center; gap: 6px; font-size: var(--hi-type-label); }
.account-status::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: var(--el-color-success); }
.account-status[data-state=off] { color: var(--hi-text-3); }
.account-status[data-state=off]::before { background: var(--el-color-info-light-3); }
.account-status[data-state=pending] { color: var(--hi-warning-text); }
.account-status[data-state=pending]::before { background: var(--el-color-warning); }
</style>
