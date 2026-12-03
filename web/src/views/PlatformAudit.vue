<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Close, Download } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { ConfigWorkbook } from '@/api/generated'
import type { TableHandle } from '@/components/dataTable'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'
import SearchForm from '@/components/SearchForm.vue'
import StatusFilter from '@/components/StatusFilter.vue'
import { useListLocation } from '@/composables/useListLocation'
import { downloadFile } from '@/domain/download'
import { errorMessage, formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'

type Range = '' | 'today' | '7d' | '30d' | 'custom'
import type { AuditEvent, AuditDetail } from '@/api/models'
const session = useSession(), list = useListLocation()
const table = ref<TableHandle>()
const detail = ref<AuditEvent>()
const exporting = ref(false)
const columns = [
  { field: 'created_at', title: '时间', minWidth: 150 }, { field: 'username', title: '操作者', minWidth: 130 },
  { field: 'action_label', title: '操作', minWidth: 170 }, { field: 'object_label', title: '对象', minWidth: 170 },
  { field: 'result', title: '结果', minWidth: 80 },
]
const modules: Record<string, string> = {
  accounts: '用户管理', connections: '基础设施', templates: '配置模板', settings: '系统管理',
  applications: '应用与部署单元', environment: '环境', build: '镜像构建', release: '发布中心', other: '其他',
}
const objects: Record<string, string> = {
  login: '登录与会话', account: '账号', account_import: '账号导入', role: '角色', binding: '授权', registry: '仓库连接', cluster: '集群连接',
  artifact_template: '制品模板', preset: '环境预置', workload_template: '工作负载模板', settings: '系统设置', audit: '操作审计',
  project: '项目', app: '应用', service: '服务', environment: '环境', namespace: '命名空间', resource: '资源', certificate: '证书',
  config: '配置', build: '构建', deployment: '发布', config_release: '配置发布批次', other: '其他对象',
}
const results: Record<string, string> = { success: '成功', failed: '失败', denied: '拒绝' }
const scopes: Record<string, string> = { global: '全平台', platform: '全平台', project: '项目', environment: '环境', namespace: '命名空间', service: '服务' }
const labels: Record<string, string> = {
  name: '名称', username: '账号', display_name: '显示名称', email: '邮箱', enabled: '启用状态', note: '说明', expires_at: '有效期',
  platform_admin: '平台管理员身份', password: '口令', pull_password: '拉取口令', kubeconfig: '集群凭据',
  server: '连接地址', organization: '默认组织', insecure: '非 TLS 连接', pull_username: '拉取账号', tiers: '适用环境级别',
  auth_type: '认证类型', permissions: '权限', description: '说明', role: '角色', scope: '授权范围', limits: '限定范围',
  'general.site_name': '平台名称', 'general.deploy_enabled': '应用发布开关',
  'build.max_concurrent': '最大并发', 'build.max_upload_mb': '上传上限（MiB）', 'build.timeout_seconds': '构建超时（秒）',
  'security.password_min_length': '密码最少长度', 'security.session_hours': '会话有效期（小时）', 'security.remember_hours': '记住登录有效期（小时）', 'security.initial_password_hours': '初始密码有效期（小时）', 'security.initial_password': '默认初始密码',
  'security.max_login_failures': '登录失败锁定次数', 'security.lock_minutes': '锁定时长（分钟）',
  'registry.server': '仓库地址', 'registry.organization': '默认组织', 'registry.username': '仓库账号', 'registry.password': '仓库口令',
}
const ranges: { key: Range; title: string }[] = [
  { key: '', title: '全部时间' }, { key: 'today', title: '今天' }, { key: '7d', title: '近 7 天' }, { key: '30d', title: '近 30 天' }, { key: 'custom', title: '自定义' },
]
const filters = ['actor', 'module', 'object_type', 'object_id', 'result', 'from', 'to', 'q'] as const
// Dates are China Standard Time days; preset ranges are recomputed whenever the filters change.
function localDay(value?: string, shift = 0) {
  if (!value) return undefined
  const instant = new Date(value)
  if (Number.isNaN(instant.getTime())) return undefined
  return new Date(instant.getTime() + 8 * 3600000 + shift * 86400000).toISOString().slice(0, 10)
}
function boundary(value?: string, shift = 0) {
  if (!value) return undefined
  const instant = new Date(value + 'T00:00:00+08:00')
  if (Number.isNaN(instant.getTime())) return undefined
  return new Date(instant.getTime() + shift * 86400000).toISOString()
}
const range = computed<Range>(() => {
  const value = list.value('range')
  if (value === 'today' || value === '7d' || value === '30d') return value
  return list.value('from') || list.value('to') ? 'custom' : ''
})
const hideLogin = computed(() => list.value('hide_login') === '1')
const params = computed(() => {
  const out: Record<string, string | undefined> = Object.fromEntries(filters.map((key) => [key, list.value(key) || undefined]))
  const today = localDay(new Date().toISOString())
  const days = { today: 0, '7d': 6, '30d': 29 } as Record<string, number>
  if (range.value in days) {
    out.from = boundary(today, -days[range.value]!)
    out.to = undefined
  }
  if (hideLogin.value && out.object_type !== 'login') out.exclude_object_type = 'login'
  return out
})
const advancedKeys = ['object_type', 'object_id'] as const
const activeAdvanced = computed(() => advancedKeys.filter(key => list.value(key)).length)
const draft = ref<Partial<Record<(typeof filters)[number], string>>>({})
const filledAdvanced = computed(() => advancedKeys.filter(key => draft.value[key]).length)
watch(() => filters.map(key => list.value(key)), () => {
  const values = Object.fromEntries(filters.map((key) => [key, list.value(key) || undefined]))
  draft.value = { ...values, from: localDay(values.from), to: localDay(values.to, -1) }
}, { immediate: true })
const customRange = ref(range.value === 'custom')
watch(range, value => { customRange.value = value === 'custom' })
const rangeModel = computed<Range>({
  get: () => (customRange.value ? 'custom' : range.value),
  set: value => {
    if (value === 'custom') {
      customRange.value = true
      return
    }
    customRange.value = false
    void list.filter({ range: value || undefined, from: undefined, to: undefined })
  },
})
function filter(reset = false) {
  if (reset) {
    draft.value = {}
    customRange.value = false
  }
  if (draft.value.from && draft.value.to && draft.value.from > draft.value.to) {
    ElMessage.warning('开始日期不能晚于结束日期')
    return
  }
  const query: Record<string, string | undefined> = Object.fromEntries(filters.map((key) => [key, draft.value[key]?.trim() || undefined]))
  query.from = customRange.value ? boundary(query.from) : undefined
  query.to = customRange.value ? boundary(query.to, 1) : undefined
  if (customRange.value) query.range = undefined
  if (reset) Object.assign(query, { range: undefined, hide_login: undefined })
  void list.filter(query)
}
function toggleLogin(value: boolean) {
  void list.filter({ hide_login: value ? '1' : undefined })
}
async function exportAudit() {
  if (exporting.value) return
  exporting.value = true
  try {
    const book = await api.get<ConfigWorkbook>('/api/audit/export', params.value)
    downloadFile(book, 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet')
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '导出失败'))
  } finally {
    exporting.value = false
  }
}
function detailReason(row?: AuditEvent): string {
  const d = row?.detail
  if (!d) return ''
  if (typeof d === 'string') return d
  return String(d.error || d.reason || d.message || d.detail || '')
}
function detailPayload(row?: AuditEvent): string {
  const d = row?.detail
  if (!d || typeof d !== 'object' || !Object.keys(d).length) return ''
  return JSON.stringify(d, null, 2)
}
function target(row: AuditEvent) {
  return row.detail?.object_name || (row.object_id ? row.object_label + ' #' + row.object_id : row.object_label)
}
function scopeText(d: AuditDetail) {
  const label = scopes[d.scope_type ?? ''] || d.scope_type
  if (d.scope_type === 'global' || d.scope_type === 'platform') return label
  return `${label} · ${d.scope_name || (d.scope_id ? '#' + d.scope_id : '—')}`
}
function changeValue(field: string, value: unknown) {
  if (value === null || value === undefined || value === '') return field === 'expires_at' ? '长期有效' : field === 'limits' ? '不限定' : '（空）'
  if (typeof value === 'boolean') return value ? '是' : '否'
  if (field === 'expires_at') return formatValue('expires_at', value)
  return String(value)
}
function related(row: AuditEvent): { text: string; to?: RouteLocationRaw }[] {
  const links: { text: string; to?: RouteLocationRaw }[] = []
  const build = row.build_id || row.detail?.build_id
  const release = row.deployment_id || row.detail?.deployment_id
  const batch = row.config_release_id || row.detail?.config_release_id
  if (build) links.push({ text: '构建 #' + build, to: session.can('job.view') ? '/jobs/' + build : undefined })
  if (release) links.push({ text: '发布 #' + release, to: session.can('deploy.view') && session.user?.deploy_enabled ? '/releases/' + release : undefined })
  if (batch) links.push({ text: '配置发布批次 #' + batch })
  if (row.object_type === 'binding' && session.can('user.manage', 'role.manage', 'project.member.manage', 'namespace.member.manage')) {
    links.push({ text: '查看授权', to: { path: '/bindings', query: {
      binding_id: row.action === 'binding.revoke' ? undefined : row.object_id,
      user_id: row.detail?.user_id, role: row.detail?.role,
      scope_type: row.detail?.scope_type, scope_id: row.detail?.scope_id,
    } } })
    // An edit that took over an earlier grant of the account links the two grants.
    if (row.detail?.replaced_by) links.push({ text: '由授权 #' + row.detail.replaced_by + ' 接续', to: { path: '/bindings', query: { binding_id: String(row.detail.replaced_by) } } })
    if (row.detail?.replaces) links.push({ text: '原授权 #' + row.detail.replaces + ' 的审计', to: { path: '/audit', query: { object_type: 'binding', object_id: String(row.detail.replaces) } } })
  }
  if (row.object_type === 'account' && row.detail?.object_name && session.global('user.manage')) {
    links.push({ text: '查看账号', to: { path: '/users', query: { q: row.detail.object_name } } })
  }
  if (row.object_type === 'role' && session.can('user.manage', 'role.manage')) {
    links.push({ text: '查看角色', to: { path: '/roles', query: { role: row.object_id } } })
  }
  if (row.object_type === 'registry' && session.global('settings.manage') || row.object_type === 'cluster' && session.global('cluster.manage')) {
    links.push({ text: '查看连接', to: { path: '/connections', query: { tab: row.object_type === 'registry' ? 'registry' : 'clusters', q: row.detail?.object_name } } })
  }
  if (row.object_type === 'settings' && session.global('settings.manage')) {
    links.push({ text: '查看系统设置', to: { path: '/settings', query: { tab: row.detail?.setting_section } } })
  }
  return links
}
</script>

<template>
  <div class="stack collection-page">
    <PageHeader title="操作审计" :refresh="() => table?.reload()" />
    <!-- @vue-generic {AuditEvent} -->
    <DataTable ref="table" endpoint="/api/audit" aria-label="操作审计记录" empty-title="暂无审计记录" :params="params" :columns="columns"
      :action-width="80" :mobile-fields="['action_label', 'username', 'object_label', 'created_at', 'result']"
      :current-page="list.page.value" :page-size="list.size.value" @paginate="list.paginate">
      <template #filters>
        <div class="audit-filters">
          <SearchForm label="审计筛选" expandable :applied-advanced="activeAdvanced" :filled-advanced="filledAdvanced"
            @submit="filter()" @reset="filter(true)" v-slot="{ expanded }">
            <label class="search-keyword"><span>关键词</span><el-input v-model="draft.q" placeholder="事件码、对象或账号" clearable /></label>
            <label data-secondary :data-active="!!draft.actor">操作者<el-input v-model="draft.actor" placeholder="输入账号" clearable /></label>
            <label data-secondary :data-active="!!draft.module">业务模块<el-select v-model="draft.module" placeholder="全部模块" clearable>
              <el-option v-for="(name, code) in modules" :key="code" :label="name" :value="code" />
            </el-select></label>
            <label data-secondary :data-active="!!draft.result">结果<el-select v-model="draft.result" placeholder="全部结果" clearable>
              <el-option v-for="(name, code) in results" :key="code" :label="name" :value="code" />
            </el-select></label>
            <template v-if="customRange">
              <label>开始日期<el-input v-model="draft.from" type="date" aria-label="开始日期" /></label>
              <label>结束日期<el-input v-model="draft.to" type="date" aria-label="结束日期" /></label>
            </template>
            <template v-if="expanded">
              <label>对象类型<el-select v-model="draft.object_type" placeholder="全部对象" clearable>
                <el-option v-for="(name, code) in objects" :key="code" :label="name" :value="code" />
              </el-select></label>
              <label>对象标识<el-input v-model="draft.object_id" placeholder="编号或角色编码" clearable /></label>
            </template>
          </SearchForm>
          <div class="audit-filter-row">
            <StatusFilter v-model="rangeModel" label="时间范围" :items="ranges" />
            <el-checkbox :model-value="hideLogin" @update:model-value="toggleLogin(!!$event)">隐藏登录与退出记录</el-checkbox>
          </div>
        </div>
      </template>
      <template #operations>
        <el-button :icon="Download" :loading="exporting" @click="exportAudit">导出</el-button>
      </template>
      <template #cell-created_at="{ value }"><span class="num">{{ formatValue('created_at', value) }}</span></template>
      <template #cell-username="{ row }">
        <span class="audit-two-line"><span :class="{ muted: !row.username }">{{ row.username || '未知' }}</span><small>{{ row.ip || '—' }}</small></span>
      </template>
      <template #cell-action_label="{ row }">
        <span class="audit-two-line"><span>{{ row.action_label }}</span><small>{{ row.module_name }}</small></span>
      </template>
      <template #cell-object_label="{ row }">{{ target(row) }}</template>
      <template #cell-result="{ value }"><span class="audit-result" :data-result="value">{{ results[String(value)] || '—' }}</span></template>
      <template #actions="{ row }"><el-button link type="primary" @click="detail = row">详情</el-button></template>
    </DataTable>
    <el-drawer :model-value="!!detail" size="480px" :with-header="false" append-to-body @update:model-value="detail = undefined">
      <article v-if="detail" class="audit-detail" aria-label="审计详情">
        <header class="audit-detail-head">
          <div>
            <h2>{{ detail.action_label || '审计详情' }}</h2>
            <p>{{ formatValue('created_at', detail.created_at) }} · {{ detail.username || '未知操作者' }}</p>
          </div>
          <span class="audit-result" :data-result="detail.result">{{ results[detail.result ?? ''] || '—' }}</span>
          <el-button text circle :icon="Close" aria-label="关闭" @click="detail = undefined" />
        </header>
        <dl class="audit-facts">
          <div><dt>业务模块</dt><dd>{{ detail.module_name }}</dd></div>
          <div><dt>对象类型</dt><dd>{{ detail.object_label }}</dd></div>
          <div class="wide"><dt>对象</dt><dd>{{ target(detail) }}</dd></div>
          <div><dt>对象标识</dt><dd>{{ detail.object_id || '—' }}</dd></div>
          <div><dt>来源地址</dt><dd>{{ detail.ip || '—' }}</dd></div>
          <div v-if="detail.detail?.scope_type" class="wide"><dt>范围</dt><dd>{{ scopeText(detail.detail) }}</dd></div>
          <div class="wide"><dt>事件码</dt><dd><code>{{ detail.action }}</code></dd></div>
        </dl>
        <section v-if="detail.detail?.changes?.length" class="audit-section">
          <h3>变更明细</h3>
          <table class="audit-changes">
            <thead><tr><th>字段</th><th>修改前</th><th>修改后</th></tr></thead>
            <tbody>
              <tr v-for="change in detail.detail.changes" :key="change.field">
                <th scope="row">{{ labels[change.field] || change.field }}</th>
                <td>{{ changeValue(change.field, change.from) }}</td>
                <td>{{ changeValue(change.field, change.to) }}</td>
              </tr>
            </tbody>
          </table>
        </section>
        <section v-if="detail.detail?.changed_fields?.length" class="audit-section">
          <h3>变更字段</h3>
          <div class="audit-chips"><span v-for="field in detail.detail.changed_fields" :key="field">{{ labels[field] || field }}</span></div>
        </section>
        <section v-if="detail.detail?.permissions_added?.length || detail.detail?.permissions_removed?.length" class="audit-section">
          <h3>权限变化</h3>
          <div class="audit-chips">
            <span v-for="code in detail.detail.permissions_added || []" :key="'+' + code" class="is-added">+ {{ code }}</span>
            <span v-for="code in detail.detail.permissions_removed || []" :key="'-' + code" class="is-removed">− {{ code }}</span>
          </div>
        </section>
        <section v-if="detailReason(detail)" class="audit-section">
          <h3>详细原因</h3>
          <p class="audit-reason">{{ detailReason(detail) }}</p>
        </section>
        <section v-if="related(detail).length" class="audit-section">
          <h3>关联对象</h3>
          <div class="audit-links">
            <template v-for="link in related(detail)" :key="link.text">
              <RouterLink v-if="link.to" :to="link.to">{{ link.text }}</RouterLink><span v-else>{{ link.text }}</span>
            </template>
          </div>
        </section>
        <details v-if="detailPayload(detail)" class="audit-raw">
          <summary>查看完整明细 JSON</summary>
          <pre class="code mt-8">{{ detailPayload(detail) }}</pre>
        </details>
      </article>
    </el-drawer>
  </div>
</template>

<style scoped>
.audit-filters { display: grid; gap: 12px; width: 100%; min-width: 0; }
.audit-filter-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px 16px; }
.audit-two-line { display: grid; min-width: 0; }
.audit-two-line small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.audit-result { display: inline-flex; align-items: center; gap: 6px; font-size: var(--hi-type-label); white-space: nowrap; }
.audit-result::before { content: ''; width: 6px; height: 6px; border-radius: 50%; background: var(--el-color-success); }
.audit-result[data-result=failed] { color: var(--el-color-danger-dark-2); }
.audit-result[data-result=failed]::before { background: var(--el-color-danger); }
.audit-result[data-result=denied] { color: var(--hi-warning-text); }
.audit-result[data-result=denied]::before { background: var(--el-color-warning); }
.audit-detail { display: grid; gap: 18px; }
.audit-detail-head { display: flex; align-items: flex-start; gap: 12px; }
.audit-detail-head > div { flex: 1; min-width: 0; }
.audit-detail-head h2 { margin: 2px 0 4px; font-size: 18px; line-height: 26px; }
.audit-detail-head p { margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.audit-detail-head .audit-result { margin-top: 6px; }
.audit-facts { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 16px; margin: 0; padding: 14px 16px; border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.audit-facts .wide { grid-column: 1 / -1; }
.audit-facts dt { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.audit-facts dd { margin: 2px 0 0; font-size: var(--hi-type-label); overflow-wrap: anywhere; }
.audit-section { display: grid; gap: 8px; }
.audit-section h3 { margin: 0; font-size: var(--hi-type-body); font-weight: 600; }
.audit-changes { width: 100%; border-collapse: collapse; font-size: var(--hi-type-label); }
.audit-changes th, .audit-changes td { padding: 8px 10px; border-bottom: 1px solid var(--hi-border-light); text-align: left; vertical-align: top; overflow-wrap: anywhere; }
.audit-changes thead th { background: var(--hi-bg-soft); color: var(--hi-text-2); font-weight: 600; }
.audit-changes tbody th { width: 34%; color: var(--hi-text-2); font-weight: 500; }
.audit-changes td:last-child { color: var(--hi-text-1); font-weight: 500; }
.audit-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.audit-chips span { padding: 2px 8px; border-radius: 4px; background: var(--hi-bg-soft); color: var(--hi-text-2); font-size: var(--hi-type-caption); }
.audit-chips .is-added { background: var(--hi-ok-bg); color: var(--el-color-success-dark-2); font-family: var(--hi-font-mono); }
.audit-chips .is-removed { background: var(--el-color-danger-light-9); color: var(--el-color-danger-dark-2); font-family: var(--hi-font-mono); }
.audit-reason { margin: 0; color: var(--hi-text-1); overflow-wrap: anywhere; }
.audit-links { display: flex; flex-wrap: wrap; gap: 8px 14px; }
.audit-raw summary { color: var(--el-color-primary); cursor: pointer; font-size: var(--hi-type-label); }
</style>
