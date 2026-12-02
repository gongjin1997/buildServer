<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowDown, CopyDocument, Plus, Search } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import GrantEditor from '@/components/GrantEditor.vue'
import PageHeader from '@/components/PageHeader.vue'
import PermissionMatrix from '@/components/PermissionMatrix.vue'
import RoleEditorDialog from '@/components/RoleEditorDialog.vue'
import { recycleObject } from '@/composables/useRecycle'
import { confirmAction } from '@/composables/workflow'
import { grantableRole, roleLine, roleLines, roleScopeLabels, type RoleCatalog, type RoleRecord } from '@/domain/access'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'

const route = useRoute(), router = useRouter(), session = useSession()
const catalog = ref<RoleCatalog>()
const loading = ref(false)
const error = ref('')
const search = ref('')
const grantedOnly = ref(false)
const busy = ref(false)
const editor = ref<{ mode: 'create' | 'edit' | 'copy'; role?: RoleRecord }>()
const canManage = computed(() => session.global('role.manage'))
const roles = computed(() => catalog.value?.items ?? [])
const filtered = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return needle ? roles.value.filter(role => [role.name, role.code, role.description].some(text => text?.toLowerCase().includes(needle))) : roles.value
})
// Roles are grouped by what they are for; stopped and retired roles are listed last.
const active = (role: RoleRecord) => role.enabled && !role.retired
const grouped = computed(() => [
  ...roleLines.map(line => ({ key: line.key, title: line.title, hint: line.hint, roles: filtered.value.filter(role => active(role) && roleLine(role) === line.key) })),
  { key: 'stopped', title: '已停用', hint: '不能再授予', roles: filtered.value.filter(role => !active(role)) },
].filter(group => group.roles.length))
const granting = ref<string>()
const current = computed(() => roles.value.find(role => role.code === route.query.role) ?? filtered.value[0])
const grantLink = computed(() => current.value && { path: '/bindings', query: { role: current.value.code, role_name: current.value.name } })

let request: AbortController | undefined
onScopeDispose(() => request?.abort())
async function load() {
  request?.abort()
  const controller = new AbortController()
  request = controller
  loading.value = true
  error.value = ''
  try {
    const result = await api.get<RoleCatalog>('/api/roles', {}, controller.signal)
    if (!controller.signal.aborted) catalog.value = result
  } catch (reason) {
    if (!controller.signal.aborted) error.value = errorMessage(reason, '角色加载失败')
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
function select(code: string) {
  if (code !== route.query.role) void router.replace({ query: { ...route.query, role: code } })
}
async function saved(code: string) {
  await load()
  select(code)
}
async function toggle(role: RoleRecord) {
  if (busy.value) return
  if (role.enabled && !(await confirmAction(`停用角色「${role.name}」？`,
    role.grant_count ? `已有 ${role.grant_count} 项授权将暂停生效，重新启用后恢复。` : '停用后不能再授予此角色，重新启用后恢复。'))) return
  busy.value = true
  try {
    await api.put(`/api/roles/${encodeURIComponent(role.code)}`, {
      id: role.id, name: role.name, scope_type: role.scope_type, description: role.description, permissions: role.permissions, enabled: !role.enabled,
    })
    ElMessage.success(role.enabled ? '角色已停用' : '角色已启用')
    await load()
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '操作失败'))
  } finally {
    busy.value = false
  }
}
async function remove(role: RoleRecord) {
  if (role.id && await recycleObject('role', role.id)) {
    await load()
    void router.replace({ query: { ...route.query, role: undefined } })
  }
}
onMounted(async () => {
  await load()
  // Older links opened the editor with ?edit=<code>.
  const code = typeof route.query.edit === 'string' ? route.query.edit : ''
  const role = roles.value.find(item => item.code === code)
  if (role) {
    select(role.code)
    if (canManage.value && !role.builtin) editor.value = { mode: 'edit', role }
  }
})
watch(search, () => {
  if (current.value && !filtered.value.includes(current.value) && filtered.value[0]) select(filtered.value[0].code)
})
</script>

<template>
  <div v-loading="loading && !catalog" class="stack roles-page">
    <PageHeader title="角色" :refresh="load" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button link type="primary" @click="load">重试</el-button>
    </el-alert>
    <div v-if="catalog" class="roles-layout">
      <aside class="roles-list" aria-label="角色列表">
        <div class="roles-list-tools">
          <el-input v-model="search" :prefix-icon="Search" placeholder="搜索角色" clearable aria-label="按名称、编码或说明搜索角色" />
          <el-button v-if="canManage" type="primary" :icon="Plus" aria-label="新增角色" @click="editor = { mode: 'create' }">新增</el-button>
        </div>
        <nav class="roles-groups">
          <section v-for="group in grouped" :key="group.key" class="roles-group">
            <h3>{{ group.title }}<small>{{ group.hint }}</small><span>{{ group.roles.length }}</span></h3>
            <ul>
              <li v-for="role in group.roles" :key="role.code">
                <button type="button" class="role-item" :aria-current="current?.code === role.code ? 'true' : undefined" @click="select(role.code)">
                  <span class="role-item-main">
                    <strong>{{ role.name }}</strong>
                    <small>{{ role.code }}</small>
                  </span>
                  <span class="role-item-side">
                    <span v-if="role.retired" class="role-badge is-off">旧角色</span>
                    <span v-else-if="!role.enabled" class="role-badge is-off">停用</span>
                    <span v-else-if="!role.builtin" class="role-badge">自定义</span>
                    <span v-if="role.account_count != null" class="role-count" :title="`${role.account_count} 个账号`">{{ role.account_count }}</span>
                  </span>
                </button>
              </li>
            </ul>
          </section>
          <p v-if="!grouped.length" class="roles-empty">没有匹配的角色</p>
        </nav>
      </aside>
      <section v-if="current" class="role-detail" :aria-label="current.name">
        <header class="role-detail-head">
          <div class="role-detail-title">
            <h2>{{ current.name }}</h2>
            <div class="role-detail-tags">
              <el-tag size="small">{{ roleScopeLabels[current.scope_type] }}授予</el-tag>
              <el-tag v-if="current.production_only" size="small" type="danger" effect="plain">仅生产</el-tag>
              <el-tag size="small" type="info">{{ current.builtin ? '内置角色' : '自定义角色' }}</el-tag>
              <el-tag v-if="current.retired" size="small" type="warning">已停用的旧角色</el-tag>
              <el-tag v-else-if="!current.enabled" size="small" type="warning">已停用</el-tag>
            </div>
          </div>
          <div v-if="canManage" class="role-detail-actions">
            <el-button v-if="grantableRole(current)" type="primary" :icon="Plus" @click="granting = current.code">授予此角色</el-button>
            <el-button :icon="CopyDocument" @click="editor = { mode: 'copy', role: current }">复制为新角色</el-button>
            <template v-if="!current.builtin">
              <el-button @click="editor = { mode: 'edit', role: current }">编辑</el-button>
              <el-dropdown trigger="click">
                <el-button :aria-label="'更多 ' + current.name + ' 操作'">更多<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item :disabled="busy" @click="toggle(current)">{{ current.enabled ? '停用角色' : '启用角色' }}</el-dropdown-item>
                    <el-dropdown-item divided class="danger-item" @click="remove(current)">删除角色</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </template>
          </div>
        </header>
        <dl class="role-facts">
          <div><dt>角色编码</dt><dd><code>{{ current.code }}</code></dd></div>
          <div>
            <dt>获授权</dt>
            <dd>
              <RouterLink v-if="grantLink" :to="grantLink">
                <template v-if="current.account_count != null">{{ current.account_count }} 个账号 · {{ current.grant_count }} 项授权</template>
                <template v-else>查看获授权账号</template>
              </RouterLink>
            </dd>
          </div>
          <div><dt>权限</dt><dd>{{ current.permission_count }} 项（含隐含权限）</dd></div>
        </dl>
        <p class="role-description">{{ current.description || '暂无说明' }}</p>
        <el-alert v-if="current.ignored_permissions?.length" type="warning" :closable="false" show-icon
          :title="`此角色包含 ${current.ignored_permissions.length} 项只由平台管理员执行的操作，授予后不会生效：${current.ignored_permissions.join('、')}`" />
        <div class="role-permissions-bar">
          <h3>权限明细</h3>
          <el-switch v-model="grantedOnly" active-text="只看已授予" />
        </div>
        <PermissionMatrix :model-value="current.permissions" :effective-permissions="current.effective_permissions" :scope="current.scope_type" :catalog="catalog.permission_catalog"
          :groups="catalog.permission_groups" :granted-only="grantedOnly" />
      </section>
    </div>
    <RoleEditorDialog v-if="editor && catalog" :model-value="!!editor" :mode="editor.mode" :role="editor.role" :catalog="catalog"
      @update:model-value="editor = undefined" @saved="saved" />
    <GrantEditor v-if="granting" :model-value="!!granting" :preset-role="granting" @update:model-value="granting = undefined" @saved="load" />
  </div>
</template>

<style scoped>
.roles-page { container: roles / inline-size; }
.roles-layout { display: grid; grid-template-columns: 300px minmax(0, 1fr); gap: var(--hi-gap); align-items: start; flex: 1 0 auto; }
.roles-list, .role-detail {
  min-width: 0; background: var(--hi-bg-card); border: 1px solid var(--hi-border); border-radius: var(--hi-radius); box-shadow: var(--hi-shadow);
}
.roles-list { position: sticky; top: 0; display: flex; flex-direction: column; max-height: calc(100dvh - 190px); }
.roles-list-tools { display: flex; gap: 8px; padding: 14px; border-bottom: 1px solid var(--hi-border-light); }
.roles-list-tools .el-button { margin: 0; }
.roles-groups { overflow: auto; padding: 6px 8px 10px; }
.roles-group h3 {
  display: flex; align-items: baseline; gap: 6px; margin: 10px 8px 4px;
  color: var(--hi-text-2); font-size: var(--hi-type-caption); font-weight: 600; letter-spacing: .5px;
}
.roles-group h3 small { color: var(--hi-text-3); font-weight: 400; letter-spacing: 0; }
.roles-group h3 > span { margin-left: auto; color: var(--hi-text-3); font-weight: 500; }
.roles-group ul { margin: 0; padding: 0; list-style: none; }
.role-item {
  display: flex; align-items: center; gap: 8px; width: 100%; padding: 8px 10px; border: 0; border-radius: var(--hi-radius-sm);
  background: none; color: var(--hi-text-1); font: inherit; text-align: left; cursor: pointer;
}
.role-item:hover { background: var(--hi-bg-soft); }
.role-item[aria-current] { background: var(--hi-sider-active-bg, #eef4ff); }
.role-item[aria-current] strong { color: var(--el-color-primary); }
.role-item:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: -2px; }
.role-item-main { display: grid; flex: 1; min-width: 0; }
.role-item-main strong { overflow: hidden; font-weight: 500; font-size: var(--hi-type-label); text-overflow: ellipsis; white-space: nowrap; }
.role-item-main small { overflow: hidden; color: var(--hi-text-3); font: 11px/16px var(--hi-font-mono); text-overflow: ellipsis; white-space: nowrap; }
.role-item-side { display: flex; align-items: center; gap: 6px; flex: none; }
.role-badge { padding: 0 6px; border-radius: 4px; background: var(--el-color-primary-light-9); color: var(--el-color-primary-dark-2); font-size: 11px; line-height: 18px; }
.role-badge.is-off { background: var(--hi-unknown-bg); color: var(--hi-text-3); }
.role-count {
  min-width: 22px; padding: 0 6px; border-radius: 999px; background: var(--hi-bg-soft); color: var(--hi-text-2);
  font: 500 11px/18px var(--hi-font-num); font-variant-numeric: tabular-nums; text-align: center;
}
.roles-empty { margin: 16px 8px; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.role-detail { display: grid; gap: 16px; padding: var(--hi-panel-y) var(--hi-panel-x); }
.role-detail-head { display: flex; align-items: flex-start; justify-content: space-between; flex-wrap: wrap; gap: 12px 16px; }
.role-detail-title h2 { margin: 0 0 8px; font-size: 20px; line-height: 28px; }
.role-detail-tags, .role-detail-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.role-detail-actions .el-button + .el-button { margin-left: 0; }
.role-facts {
  display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; margin: 0; padding: 14px 16px;
  border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft);
}
.role-facts dt { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.role-facts dd { margin: 4px 0 0; font-size: var(--hi-type-label); overflow-wrap: anywhere; }
.role-description { margin: 0; color: var(--hi-text-2); line-height: 1.7; }
.role-permissions-bar { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding-top: 4px; border-top: 1px solid var(--hi-border-light); }
.role-permissions-bar h3 { margin: 12px 0 0; font-size: var(--hi-type-body); font-weight: 600; }
.role-permissions-bar .el-switch { margin-top: 12px; }
@container roles (max-width: 860px) {
  .roles-layout { grid-template-columns: minmax(0, 1fr); }
  .roles-list { position: static; max-height: 360px; }
  .role-facts { grid-template-columns: minmax(0, 1fr); }
}
</style>
