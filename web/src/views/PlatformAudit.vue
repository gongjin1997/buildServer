<script setup lang="ts">
import SearchForm from '@/components/SearchForm.vue'
import { computed, ref, watch } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import { ElMessage } from 'element-plus'
import type { Row } from '@/api/types'
import DataTable from '@/components/DataTable.vue'
import EditorDialog from '@/components/EditorDialog.vue'
import PageHeader from '@/components/PageHeader.vue'
import { useListLocation } from '@/composables/useListLocation'
import { formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'

const session = useSession(), list = useListLocation()
const table = ref<InstanceType<typeof DataTable>>()
const detail = ref<Row>()
const columns = [
  { field: 'created_at', title: '操作时间', minWidth: 152 }, { field: 'username', title: '操作者', minWidth: 106 },
  { field: 'module_name', title: '业务模块', minWidth: 111 }, { field: 'action_label', title: '操作类型', minWidth: 120 },
  { field: 'object_label', title: '对象', minWidth: 130 }, { field: 'result', title: '结果', minWidth: 83 },
]
const modules: Record<string, string> = {
  accounts: '访问控制', connections: '基础设施', templates: '配置模板', settings: '系统设置',
  applications: '应用与服务', environment: '环境配置', build: '镜像构建', release: '发布中心', other: '其他',
}
const objects: Record<string, string> = {
  account: '账号', account_import: '账号导入', role: '角色', binding: '授权', registry: '仓库连接', cluster: '集群连接',
  preset: '环境预置', workload_template: '工作负载模板', settings: '系统设置', project: '项目', app: '应用',
  service: '服务', environment: '环境', namespace: '命名空间', resource: '资源', certificate: '证书', config: '配置',
  build: '构建', deployment: '发布', config_release: '配置发布批次', other: '其他对象',
}
const results: Record<string, string> = { success: '成功', failed: '失败', denied: '拒绝' }
const scopes: Record<string, string> = { global: '全平台', platform: '全平台', project: '项目', environment: '环境', namespace: '命名空间', service: '服务' }
const labels: Record<string, string> = {
  name: '名称', username: '账号', display_name: '显示名称', email: '邮箱', enabled: '启用状态',
  platform_admin: '平台管理员身份', password: '口令', pull_password: '拉取口令', kubeconfig: '集群凭据',
  server: '连接地址', organization: '默认组织', insecure: '非 TLS 连接', pull_username: '拉取账号', tiers: '适用环境级别',
  auth_type: '认证类型', permissions: '权限', description: '说明',
  'general.site_name': '平台名称', 'general.deploy_enabled': '应用发布开关',
  'build.max_concurrent': '最大并发', 'build.max_upload_mb': '上传上限', 'build.timeout_seconds': '构建超时',
  'security.password_min_length': '密码最少长度', 'security.session_hours': '会话有效期', 'security.initial_password': '默认初始密码',
  'registry.server': '仓库地址', 'registry.organization': '默认组织', 'registry.username': '仓库账号', 'registry.password': '仓库口令',
}
const filters = ['actor', 'module', 'object_type', 'object_id', 'result', 'from', 'to', 'q'] as const
const params = computed(() => Object.fromEntries(filters.map((key) => [key, list.value(key) || undefined])))
const advancedKeys = ['from', 'to', 'object_type', 'object_id'] as const
const activeAdvanced = computed(() => advancedKeys.filter(key => params.value[key]).length)
const draft = ref<Row>({})
const filledAdvanced = computed(() => advancedKeys.filter(key => draft.value[key]).length)
watch(params, (values) => {
  draft.value = { ...values, from: localDay(values.from), to: localDay(values.to, -1) }
}, { immediate: true })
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
function filter(reset = false) {
  if (reset) draft.value = {}
  if (draft.value.from && draft.value.to && draft.value.from > draft.value.to) {
    ElMessage.warning('开始日期不能晚于结束日期')
    return
  }
  const query = Object.fromEntries(filters.map((key) => [key, draft.value[key]?.trim() || undefined]))
  query.from = boundary(query.from)
  query.to = boundary(query.to, 1)
  void list.filter(query)
}
function detailReason(row?: Row): string {
  const d = row?.detail
  if (!d) return ''
  if (typeof d === 'string') return d
  return String(d.error || d.reason || d.message || d.detail || '')
}
function detailPayload(row?: Row): string {
  const d = row?.detail
  if (!d || typeof d !== 'object' || !Object.keys(d).length) return ''
  return JSON.stringify(d, null, 2)
}
function target(row: Row) {
  return row.detail?.object_name || (row.object_id ? row.object_label + ' #' + row.object_id : row.object_label)
}
function related(row: Row): { text: string; to?: RouteLocationRaw }[] {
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
    <DataTable ref="table" endpoint="/api/audit" aria-label="操作审计记录" empty-title="暂无审计记录" :params="params" :columns="columns"
      :action-width="94" :mobile-fields="['action_label', 'module_name', 'username', 'object_label', 'created_at', 'result']"
      :current-page="list.page.value" :page-size="list.size.value" @paginate="list.paginate">
      <template #filters>
        <SearchForm label="审计筛选" expandable :applied-advanced="activeAdvanced" :filled-advanced="filledAdvanced"
          @submit="filter()" @reset="filter(true)" v-slot="{ expanded }">
          <label class="search-keyword"><span>关键词</span><el-input v-model="draft.q" placeholder="事件码、对象名称或账号" clearable /></label>
          <label>操作者<el-input v-model="draft.actor" placeholder="输入账号" clearable /></label>
          <label>业务模块<el-select v-model="draft.module" placeholder="全部模块" clearable>
            <el-option v-for="(name, code) in modules" :key="code" :label="name" :value="code" />
          </el-select></label>
          <label>结果<el-select v-model="draft.result" placeholder="全部结果" clearable>
            <el-option v-for="(name, code) in results" :key="code" :label="name" :value="code" />
          </el-select></label>
          <template v-if="expanded">
            <label>开始日期<el-input v-model="draft.from" type="date" aria-label="开始日期" /></label>
            <label>结束日期<el-input v-model="draft.to" type="date" aria-label="结束日期" /></label>
            <label>对象类型<el-select v-model="draft.object_type" placeholder="全部对象" clearable>
              <el-option v-for="(name, code) in objects" :key="code" :label="name" :value="code" />
            </el-select></label>
            <label>对象标识<el-input v-model="draft.object_id" placeholder="编号或角色编码" clearable /></label>
          </template>
        </SearchForm>
      </template>
      <template #cell-username="{ value }">{{ value || '未知' }}</template>
      <template #cell-object_label="{ row }">{{ target(row) }}</template>
      <template #cell-result="{ value }"><el-tag size="small" :type="value === 'success' ? 'success' : 'danger'">{{ results[value] || '—' }}</el-tag></template>
      <template #actions="{row}"><el-button link type="primary" @click="detail = row">详情</el-button></template>
    </DataTable>
    <EditorDialog :model-value="!!detail" :title="detail?.action_label || '审计详情'" :can-save="false" @update:model-value="detail = undefined">
      <dl v-if="detail" class="audit-details">
        <div><dt>操作时间</dt><dd>{{ formatValue('created_at', detail.created_at) }}</dd></div>
        <div><dt>操作者</dt><dd>{{ detail.username || '未知' }}</dd></div>
        <div><dt>业务模块</dt><dd>{{ detail.module_name }}</dd></div>
        <div><dt>结果</dt><dd>{{ results[detail.result] || '—' }}</dd></div>
        <div><dt>对象</dt><dd>{{ target(detail) }}</dd></div>
        <div><dt>对象标识</dt><dd>{{ detail.object_id || '—' }}</dd></div>
        <div v-if="detail.detail?.scope_type"><dt>范围</dt><dd>{{ scopes[detail.detail.scope_type] || detail.detail.scope_type }} · {{ detail.detail.scope_name || (detail.detail.scope_id ? '#' + detail.detail.scope_id : '全局') }}</dd></div>
        <div><dt>来源地址</dt><dd>{{ detail.ip || '—' }}</dd></div>
        <div class="wide"><dt>原始事件码</dt><dd><code>{{ detail.action }}</code></dd></div>
        <div v-if="detail.detail?.changed_fields?.length" class="wide"><dt>变更字段</dt><dd>{{ detail.detail.changed_fields.map((field: string) => labels[field] || field).join('、') }}</dd></div>
        <div v-if="detailReason(detail)" class="wide"><dt>详细原因</dt><dd>{{ detailReason(detail) }}</dd></div>
        <div v-if="related(detail).length" class="wide">
          <dt>关联对象</dt><dd class="audit-links">
            <template v-for="link in related(detail)" :key="link.text">
              <RouterLink v-if="link.to" :to="link.to">{{ link.text }}</RouterLink><span v-else>{{ link.text }}</span>
            </template>
          </dd>
        </div>
        <div v-if="detailPayload(detail)" class="wide">
          <dt>附加明细</dt>
          <dd><details><summary>查看完整明细 JSON</summary><pre class="code mt-8">{{ detailPayload(detail) }}</pre></details></dd>
        </div>
      </dl>
    </EditorDialog>
  </div>
</template>

<style scoped>
.audit-details { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; margin: 0; }
.audit-details div { min-width: 0; }
.audit-details .wide { grid-column: 1 / -1; }
.audit-details dt { color: var(--hi-text-3); margin-bottom: 4px; font-size: var(--hi-type-label); }
.audit-details dd { margin: 0; overflow-wrap: anywhere; }
.audit-links { display: flex; flex-wrap: wrap; gap: 8px 14px; }
</style>
