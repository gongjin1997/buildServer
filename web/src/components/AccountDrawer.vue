<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Close } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { AccountListItem } from '@/api/generated'
import type { AuditEvent, Grant } from '@/api/models'
import type { PageResult } from '@/api/types'
import { scopeLabels, type GrantScope } from '@/domain/access'
import { errorMessage, formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'

const props = defineProps<{ account?: AccountListItem }>()
const emit = defineEmits<{ close: []; edit: []; reset: []; toggle: [] }>()
const session = useSession()
const grants = ref<Grant[]>([])
const grantTotal = ref(0)
const events = ref<AuditEvent[]>([])
const loading = ref(false)
const error = ref('')
const canAudit = computed(() => session.global('audit.view'))
const isSelf = computed(() => props.account?.id === session.user?.id)
const canManage = computed(() => !!props.account && (!props.account.platform_admin || session.global('platform.admin')))
let request: AbortController | undefined

watch(() => props.account?.id, async (id) => {
  request?.abort()
  grants.value = []
  events.value = []
  error.value = ''
  if (!id || !props.account) return
  const current = new AbortController()
  request = current
  loading.value = true
  try {
    const [bindings, audit] = await Promise.all([
      api.get<PageResult<Grant>>('/api/bindings', { user_id: id, limit: 50 }, current.signal),
      canAudit.value ? api.get<PageResult<AuditEvent>>('/api/audit', { username: props.account.username, limit: 6 }, current.signal) : undefined,
    ])
    if (current.signal.aborted) return
    grants.value = bindings.items
    grantTotal.value = bindings.total
    events.value = audit?.items ?? []
  } catch (reason) {
    if (!current.signal.aborted) error.value = errorMessage(reason, '账号详情加载失败')
  } finally {
    if (!current.signal.aborted) loading.value = false
  }
}, { immediate: true })

const initial = computed(() => (props.account?.display_name || props.account?.username || '?').slice(0, 1).toUpperCase())
function scopeText(row: Grant) {
  if (row.scope_type === 'global') return scopeLabels.global
  const name = row.cluster_name ? `${row.cluster_name} / ${row.scope_name}` : row.scope_name || `#${row.scope_id}`
  return `${scopeLabels[row.scope_type as GrantScope]} · ${name}`
}
const statusText: Record<string, string> = { active: '有效', expired: '已过期', disabled: '已停用' }
</script>

<template>
  <el-drawer :model-value="!!account" size="440px" class="account-drawer" :with-header="false" append-to-body @update:model-value="emit('close')">
    <article v-if="account" class="account-detail" :aria-busy="loading" aria-label="账号详情">
      <header class="account-head">
        <span class="account-avatar" aria-hidden="true">{{ initial }}</span>
        <div class="account-title">
          <h2>{{ account.display_name || account.username }}</h2>
          <p>{{ account.username }}</p>
          <div class="account-tags">
            <el-tag :type="account.enabled ? 'success' : 'info'" size="small">{{ account.enabled ? '已启用' : '已停用' }}</el-tag>
            <el-tag v-if="account.platform_admin" size="small">平台管理员</el-tag>
            <el-tag v-if="account.enabled && account.must_change_password" type="warning" size="small">待修改密码</el-tag>
          </div>
        </div>
        <el-button text circle :icon="Close" aria-label="关闭" @click="emit('close')" />
      </header>
      <div v-if="canManage" class="account-actions">
        <el-button @click="emit('edit')">编辑</el-button>
        <el-button v-if="!isSelf" @click="emit('reset')">重置密码</el-button>
        <el-button v-if="!isSelf" :type="account.enabled ? 'danger' : 'primary'" plain @click="emit('toggle')">{{ account.enabled ? '停用' : '启用' }}</el-button>
      </div>
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
      <section class="account-section">
        <h3>基本信息</h3>
        <dl class="account-facts">
          <div><dt>邮箱</dt><dd>{{ account.email || '—' }}</dd></div>
          <div><dt>创建时间</dt><dd>{{ formatValue('created_at', account.created_at) }}</dd></div>
          <div><dt>最近登录</dt><dd>{{ account.last_login_at ? formatValue('last_login_at', account.last_login_at) : '从未登录' }}</dd></div>
          <div><dt>最近改密</dt><dd>{{ account.password_changed_at ? formatValue('password_changed_at', account.password_changed_at) : '—' }}</dd></div>
          <div><dt>在线会话</dt><dd>{{ account.session_count ? `${account.session_count} 个` : '无' }}</dd></div>
        </dl>
      </section>
      <section class="account-section">
        <div class="account-section-head">
          <h3>授权<span class="num">{{ grantTotal }}</span></h3>
          <RouterLink :to="{ path: '/bindings', query: { user_id: String(account.id), user_name: account.display_name || account.username } }">管理授权</RouterLink>
        </div>
        <p v-if="account.platform_admin" class="account-note">平台管理员拥有全部权限，此身份在账号编辑中维护。</p>
        <ul v-if="grants.length" class="account-grants">
          <li v-for="grant in grants" :key="grant.id">
            <div>
              <strong>{{ grant.role_name || grant.role }}</strong>
              <span>{{ scopeText(grant) }}</span>
            </div>
            <div class="account-grant-state">
              <el-tag size="small" :type="grant.status === 'active' ? (grant.expiring ? 'warning' : 'success') : 'info'">
                {{ grant.status === 'active' && grant.expiring ? '即将到期' : statusText[grant.status || ''] }}
              </el-tag>
              <small>{{ grant.expires_at ? formatValue('expires_at', grant.expires_at) + ' 到期' : '长期有效' }}</small>
            </div>
          </li>
        </ul>
        <p v-else-if="!loading" class="account-empty">尚未授予任何角色</p>
      </section>
      <section v-if="canAudit" class="account-section">
        <div class="account-section-head">
          <h3>最近操作</h3>
          <RouterLink :to="{ path: '/audit', query: { actor: account.username } }">查看全部</RouterLink>
        </div>
        <ol v-if="events.length" class="account-events">
          <li v-for="event in events" :key="event.id">
            <time>{{ formatValue('created_at', event.created_at) }}</time>
            <span>{{ event.action_label }}<template v-if="event.detail?.object_name"> · {{ event.detail.object_name }}</template></span>
            <el-tag v-if="event.result !== 'success'" size="small" type="danger">{{ event.result === 'denied' ? '拒绝' : '失败' }}</el-tag>
          </li>
        </ol>
        <p v-else-if="!loading" class="account-empty">暂无操作记录</p>
      </section>
    </article>
  </el-drawer>
</template>

<style scoped>
.account-detail { display: grid; gap: 18px; }
.account-head { display: flex; align-items: flex-start; gap: 14px; }
.account-avatar {
  flex: none; display: grid; place-items: center; width: 48px; height: 48px; border-radius: 50%;
  background: var(--hi-brand-gradient); color: #fff; font-size: 20px; font-weight: 600;
}
.account-title { flex: 1; min-width: 0; }
.account-title h2 { margin: 2px 0 0; font-size: 18px; line-height: 26px; overflow-wrap: anywhere; }
.account-title p { margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.account-tags { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 8px; }
.account-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.account-actions .el-button + .el-button { margin-left: 0; }
.account-section { display: grid; gap: 10px; padding-top: 16px; border-top: 1px solid var(--hi-border-light); }
.account-section h3 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: var(--hi-type-body); font-weight: 600; }
.account-section h3 .num { min-width: 20px; padding: 0 6px; border-radius: 999px; background: var(--hi-bg-soft); color: var(--hi-text-2); font-size: var(--hi-type-caption); font-weight: 500; text-align: center; line-height: 18px; }
.account-section-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; font-size: var(--hi-type-label); }
.account-facts { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 16px; margin: 0; }
.account-facts dt { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.account-facts dd { margin: 2px 0 0; color: var(--hi-text-1); font-size: var(--hi-type-label); overflow-wrap: anywhere; }
.account-grants, .account-events { display: grid; gap: 0; margin: 0; padding: 0; list-style: none; border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius-sm); }
.account-grants li, .account-events li { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 12px; }
.account-grants li + li, .account-events li + li { border-top: 1px solid var(--hi-border-light); }
.account-grants li > div:first-child { display: grid; gap: 2px; min-width: 0; }
.account-grants strong { font-weight: 500; font-size: var(--hi-type-label); }
.account-grants span, .account-grant-state small { color: var(--hi-text-3); font-size: var(--hi-type-caption); overflow-wrap: anywhere; }
.account-grant-state { display: grid; justify-items: end; gap: 2px; flex: none; }
.account-events li { justify-content: flex-start; font-size: var(--hi-type-label); }
.account-events time { flex: none; width: 128px; color: var(--hi-text-3); font-size: var(--hi-type-caption); font-variant-numeric: tabular-nums; }
.account-events span { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.account-note, .account-empty { margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-label); }
</style>
