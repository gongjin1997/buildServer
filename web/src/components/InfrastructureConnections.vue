<script setup lang="ts">
import type { Connection } from '@/api/generated'
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, request } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { useListLocation } from '@/composables/useListLocation'
import { useDraft } from '@/composables/workflow'
import { recycleObject } from "@/composables/useRecycle"
import { cceCloudFields, type ConnectionDraft } from '@/domain/cluster-connections'
import { tiers } from '@/domain/environment'
import { registryEndpoint, registryUsesHTTP } from '@/domain/registry-connection'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'
import type { TableColumn, TableHandle } from '@/components/dataTable'
import { useRowEditor } from '@/composables/list/useRowEditor'
import DataTable from './DataTable.vue'
import InfrastructureConnectionForm from './InfrastructureConnectionForm.vue'
import ClusterConnectionTest from './ClusterConnectionTest.vue'
import ClusterSnapshotDialog from './ClusterSnapshotDialog.vue'
import EditorDialog from './EditorDialog.vue'
import ListSearch from './ListSearch.vue'

const props = defineProps<{ kind: 'registry' | 'clusters' }>()
const session = useSession(), route = useRoute(), router = useRouter()
const registry = computed(() => props.kind === 'registry')
const noun = computed(() => registry.value ? '镜像仓库' : '集群连接')
const endpoint = computed(() => registry.value ? '/api/registries' : '/api/clusters')
const location = useListLocation()
const table = ref<TableHandle>()
const search = ref(location.value('q'))
const tierDraft = ref(''), statusDraft = ref('')
watch(() => [registry.value, location.value('q'), location.value('tier'), location.value('status')], () => {
  search.value = location.value('q')
  tierDraft.value = location.value('tier')
  statusDraft.value = location.value('status')
}, { immediate: true })
function queryConnections(reset = false) {
  if (reset) { search.value = ''; tierDraft.value = ''; statusDraft.value = '' }
  void location.filter({ q: search.value.trim() || undefined, tier: tierDraft.value || undefined, status: statusDraft.value || undefined })
}
const statusLabels: Record<string, string> = { draft: '待配置', unverified: '待验证', connected: '连接正常', error: '连接失败' }
const authLabels: Record<string, string> = { sa_token: '服务账号令牌', client_cert: '客户端证书', cce_cert: 'CCE 证书直连', cce_ak_sk: 'CCE API 网关' }
const usageLabels: Record<string, string> = { namespace: '命名空间', environment: '环境', deployment: '发布', build: '构建', project: '项目', resource: '资源', service: '服务' }
function credentialExpiryNote(expiresAt?: string | null): { text: string; type: 'danger' | 'warning' } | undefined {
  if (!expiresAt) return undefined
  const ms = Date.parse(expiresAt)
  if (!Number.isFinite(ms)) return undefined
  const diff = ms - Date.now()
  if (diff <= 0) return { text: '凭据已过期', type: 'danger' }
  if (diff <= 7 * 86400 * 1000) return { text: '凭据即将到期', type: 'warning' }
  return undefined
}
function normalizeEndpoint(value?: string | null) {
  return String(value || '').trim().replace(/\/+$/, '')
}
const writableTiers = computed(() => tiers.filter(tier => tier.value !== 'prod' || session.global('production.config')))
const tierOptions = tiers
const statusFilter = computed(() => location.value('status'))
const tierFilter = computed(() => location.value('tier'))
const columns = computed<TableColumn<Connection, ConnectionDraft>[]>(() => [
  { field: 'name', title: '名称', minWidth: 150, editor: { type: 'text', label: '连接名称', validate: value => String(value ?? '').trim() ? undefined : '请填写名称' } },
  { field: 'server', title: '地址', minWidth: 168, editor: { type: 'text', label: '仓库主机', when: () => registry.value } },
  { field: 'tiers', title: '适用环境级别', minWidth: 115, editor: { type: 'select', multiple: true, options: tiers, required: true } },
  ...(!registry.value ? [{ field: 'auth_type', title: '接入方式', minWidth: 120 }] : []),
  { field: 'status', title: '验证状态', minWidth: 105 },
  { field: 'last_test_at', title: '最近检测', minWidth: 150 },
])
// A new connection is filled in a dialog; an existing one is edited in its row.
const draft = ref<ConnectionDraft>({})
const createOpen = ref(false)
const error = ref('')
const saving = ref(false)
const testing = ref<number>()
const cceTestTarget = ref<Connection>()
const snapshotTarget = ref<LegacyFields>()
const snapshotOpen = ref(false)
function openSnapshot(row: Connection) {
  snapshotTarget.value = row
  snapshotOpen.value = true
}
const usageOpen = ref(false)
const usageLoading = ref(false)
const usageError = ref('')
const usage = ref<Connection>()
const usageItems = ref<LegacyFields[]>([])
const usageTotal = ref(0)
let usageRequest: AbortController | undefined
onScopeDispose(() => usageRequest?.abort())
const listKeys = ['tab', 'q', 'status', 'tier', 'page', 'size']
const { clean, allowed } = useDraft(draft, { canNavigate: () => !saving.value, watchQuery: key => listKeys.includes(key) })
const reload = () => table.value?.reload()
defineExpose({ reload })

function draftFor(row?: Connection): ConnectionDraft {
  const data: ConnectionDraft = row ? { name: row.name, tiers: [...(row.tiers || [])], enabled: row.enabled !== false,
    ...(registry.value && { server: row.server || '', timeout: row.timeout || 30, organization: row.organization || '', auth_server: row.auth_server || '',
      ...(row.username_masked ? {} : { username: row.username || '' }),
      ...(row.pull_username_masked ? {} : { pull_username: row.pull_username || '' }),
      insecure: !!row.insecure, insecure_skip_tls_verify: !!row.insecure_skip_tls_verify }) }
    : { name: '', ...(registry.value ? { timeout: 30 } : {}), tiers: writableTiers.value.map(tier => tier.value), enabled: true }
  if (!registry.value) {
    Object.assign(data, {
      provider: row?.provider || 'generic',
      access_mode: row?.access_mode || 'kubeconfig',
      insecure_skip_tls_verify: row?.insecure_skip_tls_verify ?? undefined,
      cert_duration_days: row?.cert_duration_days || 30,
      ...(row?.provider === 'cce' ? {
        cce_endpoint: row.cce_endpoint ?? undefined,
        cce_region: row.cce_region || '',
        cce_project_id: row.cce_project_id ?? undefined,
        cce_domain_id: row.cce_domain_id || '',
        cce_auth_algorithm: row.cce_auth_algorithm || 'auto',
        cce_cluster_id: row.cce_cluster_id ?? undefined,
      } : {}),
    } satisfies ConnectionDraft)
  }
  return data
}
/** What is sent for a connection: the draft without the form-only switches, plus the derived HTTP flag. */
type ConnectionPayload = Partial<ConnectionDraft>
/** The request body of a draft, or what is wrong with it. */
function payloadOf(data: ConnectionDraft, row?: Connection): { body?: ConnectionPayload; problem?: string } {
  if (!String(data.name || '').trim()) return { problem: '请填写名称' }
  if (!data.tiers?.length) return { problem: '请选择适用环境级别' }
  const result = registry.value ? registryPayload(data, row) : clusterPayload(data, row)
  // An empty secret field keeps the saved one.
  if (result.body) for (const key of ['password', 'pull_password', 'kubeconfig'] as const) if (!result.body[key]) delete result.body[key]
  return result
}
const editor = useRowEditor<Connection, ConnectionDraft>({
  editable: row => row.can_manage !== false && !testingDraft.value,
  draft: draftFor,
  guardQuery: key => listKeys.includes(key),
  validate: ({ row, draft: data }) => payloadOf(data, row).problem,
  save: ({ row, draft: data }) => api.put(endpoint.value + '/' + row.id, { ...payloadOf(data, row).body, base_version: row.version }),
  saved: () => {
    useWorkspaceStore().invalidate()
    ElMessage.success('连接已保存')
  },
})
async function openCreate() {
  if (saving.value || testingDraft.value || createOpen.value || !await editor.leave()) return
  draft.value = draftFor()
  error.value = ''
  clean()
  createOpen.value = true
}
function closeCreate() {
  createOpen.value = false
  draft.value = {}
  error.value = ''
  clean()
}
function registryPayload(source: ConnectionDraft, row?: Connection): { body?: ConnectionPayload; problem?: string } {
  const data: ConnectionPayload = { ...source }
  data.insecure = registryUsesHTTP(data)
  if (!data.password && !!data.ak !== !!data.sk || !data.pull_password && !!data.pull_ak !== !!data.pull_sk)
    return { problem: '请同时填写 SWR AK 和 SK' }
  if (data.clear_ca_pem) data.ca_pem = ''
  else if (!data.ca_pem?.trim()) delete data.ca_pem
  delete data.clear_ca_pem
  if (row?.username_masked && !data.username?.trim()) delete data.username
  if (row?.pull_username_masked && !data.pull_username?.trim()) delete data.pull_username
  return { body: data }
}
const testingDraft = ref(false)
/** Tests the registry settings being edited: of the open row, or of the new connection in the dialog. */
async function testDraft(row?: Connection) {
  if (testingDraft.value || saving.value || editor.busy.value) return
  const data = row ? editor.draft.value : draft.value
  if (!data) return
  const report = (message: string) => { if (row) editor.error.value = message; else error.value = message }
  report('')
  const { body, problem } = registryPayload(data, row)
  if (!body) return report(problem || '')
  testingDraft.value = true
  try {
    const result = await request<LegacyFields>(row ? endpoint.value + '/' + row.id + '/test-draft' : endpoint.value + '/test-draft', {
      method: 'POST', data: { ...body, ...(row ? { base_version: row.version } : {}) },
      timeoutMs: (Number(body.timeout) || 30) * 1000 + 5000,
    })
    ElMessage.success(result.message)
  } catch (reason) {
    report(reason instanceof Error ? reason.message : '仓库连接测试失败')
  } finally { testingDraft.value = false }
}
async function saveNew() {
  if (saving.value || testingDraft.value) return
  const { body, problem } = payloadOf(draft.value)
  error.value = problem || ''
  if (!body) return
  saving.value = true
  try {
    await api.post(endpoint.value, body)
    closeCreate()
    useWorkspaceStore().invalidate()
    await reload()
    ElMessage.success('连接已保存')
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '连接保存失败'
  } finally {
    saving.value = false
  }
}
function clusterPayload(source: ConnectionDraft, row?: Connection): { body?: ConnectionPayload; problem?: string } {
  const { name, tiers, enabled, provider, access_mode, kubeconfig, insecure_skip_tls_verify, cce_cluster_id, cert_duration_days } = source
  const data = { name, tiers, enabled, provider, access_mode }
  if (provider === 'generic') return { body: { ...data, kubeconfig, insecure_skip_tls_verify } }
  if (provider !== 'cce' || !['gateway', 'direct'].includes(access_mode || '')) return { problem: '请选择集群提供方和接入方式' }
  const cloud = cceCloudFields(source)
  if (!cloud.cce_endpoint || !cloud.cce_project_id || !cce_cluster_id) return { problem: '请填写 CCE Endpoint 和项目 ID，并选择该项目中的集群' }
  const reuseKeys = row?.cce_credentials_set && normalizeEndpoint(cloud.cce_endpoint) === normalizeEndpoint(row?.cce_endpoint)
  if (Boolean(cloud.cce_ak) !== Boolean(cloud.cce_sk) || (!reuseKeys && !cloud.cce_ak)) return { problem: '请填写一对 AK 和 SK' }
  if (access_mode === 'direct' && (typeof cert_duration_days !== 'number' || !Number.isInteger(cert_duration_days)
    || (cert_duration_days !== -1 && (cert_duration_days < 1 || cert_duration_days > 1827))))
    return { problem: '证书有效期须为 1–1827 天，或 -1（最长 5 年）' }
  return { body: { ...data, ...cloud, cce_cluster_id, ...(access_mode === 'direct' ? { cert_duration_days } : {}) } }
}
async function test(row: Connection) {
  if (row.provider === 'cce') {
    cceTestTarget.value = row
    return
  }
  if (testing.value != null) return
  testing.value = row.id
  try {
    const result = await request<LegacyFields>(endpoint.value + '/' + row.id + '/test', { method: 'POST', timeoutMs: registry.value ? (Number(row.timeout) || 30) * 1000 + 5000 : 35000 })
    if (result?.status === 'error' || result?.ok === false) ElMessage.error(result.message || result.last_test_message || '连接测试失败')
    else ElMessage.success(result?.message || '连接测试通过')
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : '连接测试失败')
  } finally {
    testing.value = undefined
    await reload()
  }
}
async function remove(row: Connection) {
  if (await recycleObject(registry.value ? 'registry' : 'cluster', row.id)) {
    useWorkspaceStore().invalidate()
    await reload()
  }
}
async function inspect(row: Connection) {
  usageRequest?.abort()
  const request = new AbortController()
  usageRequest = request
  usage.value = row
  usageItems.value = []
  usageTotal.value = 0
  usageError.value = ''
  usageLoading.value = true
  usageOpen.value = true
  try {
    const data = await api.get<LegacyFields>(endpoint.value + '/' + row.id + '/usage', {}, request.signal)
    if (!request.signal.aborted) {
      usageItems.value = data.items || []
      usageTotal.value = data.total ?? usageItems.value.length
    }
  } catch (reason) {
    if (!request.signal.aborted) usageError.value = reason instanceof Error ? reason.message : '使用情况加载失败'
  } finally {
    if (!request.signal.aborted) usageLoading.value = false
  }
}
watch([() => route.query.tab, () => location.value('q'), statusFilter, tierFilter, location.page, location.size], () => {
  if (createOpen.value) closeCreate()
})
watch([() => route.query.create, () => route.query.edit], async ([create, editId]) => {
  const id = typeof editId === 'string' && /^[1-9]\d*$/.test(editId) ? editId : undefined
  if (!create && !id) return
  await router.replace({ query: { ...route.query, create: undefined, edit: undefined } })
  try {
    if (!id) { await openCreate(); return }
    const row = await api.get<Connection>(endpoint.value + '/' + id)
    const targetPage = await table.value?.findRowPage(row.id)
    if (targetPage == null) { ElMessage.info('当前筛选范围内没有这条连接'); return }
    if (targetPage !== location.page.value) await location.paginate(targetPage, location.size.value)
    await editor.open(row)
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : '连接加载失败')
  }
}, { immediate: true, flush: 'post' })
function audit(row: Connection) {
  return { path: '/audit', query: { object_type: registry.value ? 'registry' : 'cluster', object_id: String(row.id) } }
}
function usageLink(row: { id?: number; type?: string }) {
  if (!row.id) return
  if (row.type === 'project' && session.scoped('project', row.id, 'project.view')) return '/projects/' + row.id
  if (row.type === 'environment' && session.can('environment.config', 'namespace.view')) return { path: '/environments/' + row.id, query: { tab: 'infra', panel: 'resources' } }
  if (row.type === 'namespace' && session.scoped('namespace', row.id, 'namespace.view')) return '/namespaces/' + row.id
  if (row.type === 'build' && session.can('job.view')) return '/jobs/' + row.id
  if (row.type === 'deployment' && session.user?.deploy_enabled && session.can('deploy.view')) return '/releases/' + row.id
}
</script>

<template>
  <!-- @vue-generic {Connection, ConnectionDraft} -->
  <DataTable ref="table" :aria-label="noun" :endpoint="endpoint" :params="{ q: location.value('q'), status: statusFilter, tier: tierFilter }"
    :columns="columns" :editor="editor" :mobile-fields="['name', 'server', 'tiers', ...(registry ? [] : ['auth_type']), 'status', 'last_test_at']" :action-width="235"
    :current-page="location.page.value" :page-size="location.size.value" @paginate="location.paginate">
    <template #toolbar>
      <ListSearch v-model="search" :label="'搜索' + noun" placeholder="按名称或地址搜索" @submit="queryConnections()" @reset="queryConnections(true)">
        <label><span>环境级别</span><el-select v-model="tierDraft" placeholder="全部环境级别" aria-label="环境级别" clearable>
          <el-option v-for="tier in tierOptions" :key="tier.value" :value="tier.value" :label="tier.label" />
        </el-select></label>
        <label><span>连接状态</span><el-select v-model="statusDraft" placeholder="全部连接状态" aria-label="连接状态" clearable>
          <el-option v-for="(label, value) in statusLabels" :key="value" :value="value" :label="label" />
        </el-select></label>
      </ListSearch>
    </template>
    <template #operations><el-button type="primary" :disabled="saving || editor.busy.value" @click="openCreate()">新增{{ noun }}</el-button></template>
    <template #cell-name="{ row }">
      <strong>{{ row.name }}</strong>
      <small v-if="row.enabled === false" class="muted connection-marker">已停用</small>
      <small v-else-if="row.preset_key" class="muted connection-marker">预置</small>
    </template>
    <template #cell-server="{ row }">
      <span>{{ registry ? (row.endpoint || registryEndpoint(row) || '—') : row.server || '—' }}</span>
    </template>
    <template #cell-tiers="{ row }">
      <span>{{ row.tiers?.map((tier: string) => tiers.find((item) => item.value === tier)?.label || tier).join('、') || '—' }}</span>
    </template>
    <template #cell-status="{ row }">
      <el-tag size="small" :type="row.status === 'connected' ? 'success' : row.status === 'error' ? 'danger' : 'info'">
        {{ statusLabels[row.status] || '待验证' }}
      </el-tag>
      <small v-if="row.last_test_message" class="muted connection-marker">{{ row.last_test_message }}</small>
    </template>
    <template #cell-auth_type="{ row, value }">
      <template v-if="row.provider === 'cce'">{{ row.access_mode === 'direct' ? 'CCE 证书直连' : 'CCE API 网关' }}</template>
      <template v-else>{{ authLabels[String(value)] || '—' }}</template>
      <el-tag v-if="credentialExpiryNote(row.credential_expires_at)" :type="credentialExpiryNote(row.credential_expires_at)!.type" size="small" class="expiry-badge">
        {{ credentialExpiryNote(row.credential_expires_at)!.text }}
      </el-tag>
    </template>
    <template #actions="{ row }">
      <el-button v-if="row.can_manage !== false" link type="primary" :disabled="saving || editor.busy.value" :loading="editor.isOpening(row)" @click="editor.open(row)">编辑</el-button>
      <el-button link type="primary" :disabled="row.can_manage === false || row.status === 'draft' || testing != null" :loading="testing === row.id" @click="test(row)">测试</el-button>
      <el-button v-if="!registry" link type="primary" :disabled="row.status === 'draft'" @click="openSnapshot(row)">现状采集</el-button>
      <el-button link type="primary" @click="inspect(row)">使用情况</el-button>
      <el-dropdown v-if="session.global('audit.view') || (row.can_manage !== false && row.preset_key !== 'legacy')" trigger="click">
        <el-button link aria-label="更多连接操作">更多</el-button>
        <template #dropdown><el-dropdown-menu>
          <el-dropdown-item v-if="session.global('audit.view')"><RouterLink :to="audit(row)">操作审计</RouterLink></el-dropdown-item>
          <el-dropdown-item v-if="(row.can_manage !== false && row.preset_key !== 'legacy')" class="danger-item" @click="remove(row)">删除连接</el-dropdown-item>
        </el-dropdown-menu></template>
      </el-dropdown>
    </template>
    <template #row-editor="{ row, draft: rowDraft, busy }">
      <section class="connection-inline" :aria-label="'编辑' + noun + ' ' + row.name" :aria-busy="busy">
        <InfrastructureConnectionForm :model-value="rowDraft" :registry="registry" :writable-tiers="writableTiers" :previous="row"
          :disabled="busy || testingDraft" @update:model-value="editor.update" />
        <el-button v-if="registry" :loading="testingDraft" :disabled="busy" @click="testDraft(row)">测试当前配置</el-button>
      </section>
    </template>
  </DataTable>
  <EditorDialog presentation="page" :model-value="createOpen" :title="'新增' + noun" :busy="saving || testingDraft" :error="error"
    :before-close="allowed" @update:model-value="closeCreate" @save="saveNew">
    <InfrastructureConnectionForm v-if="createOpen" v-model="draft" :registry="registry" :writable-tiers="writableTiers" :disabled="saving || testingDraft" />
    <el-button v-if="registry" :loading="testingDraft" :disabled="saving" @click="testDraft()">测试当前配置</el-button>
  </EditorDialog>
  <EditorDialog v-model="usageOpen" :title="(usage?.name || noun) + ' · 使用情况'" :error="usageError" :can-save="false">
    <div v-loading="usageLoading" class="stack" :aria-busy="usageLoading">
      <span v-if="!usageLoading">{{ usageTotal ? '共 ' + usageTotal + ' 处引用' : '暂无引用' }}</span>
      <el-table v-if="usageItems.length" :data="usageItems">
        <el-table-column label="类型" min-width="100">
          <template #default="{ row }">{{ usageLabels[row.type] || '关联对象' }}</template>
        </el-table-column>
        <el-table-column label="对象" min-width="170">
          <template #default="{ row }">
            <RouterLink v-if="usageLink(row)" :to="usageLink(row)!">{{ row.name || '#' + row.id }}</RouterLink>
            <span v-else>{{ row.name || row.label || row.target_name || row.target || '#' + (row.id || row.target_id) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="范围" min-width="140">
          <template #default="{ row }">{{ row.scope_name || row.environment_name || row.project_name || row.namespace_name || '—' }}</template>
        </el-table-column>
      </el-table>
      <RouterLink v-if="usage && session.global('audit.view')" :to="audit(usage)">查看此连接的操作审计</RouterLink>
    </div>
  </EditorDialog>
  <ClusterConnectionTest v-if="cceTestTarget" :cluster="cceTestTarget" @close="cceTestTarget = undefined" @tested="reload" />
  <ClusterSnapshotDialog
    v-if="!registry && snapshotTarget"
    v-model="snapshotOpen"
    :cluster-id="Number(snapshotTarget.id)"
    :cluster-name="String(snapshotTarget.name || '')"
  />
</template>

<style scoped>
.connection-inline { display: grid; min-width: 0; gap: 10px; }
.connection-inline > .el-button { justify-self: start; }
.connection-marker { display: block; margin-top: 3px; }
.expiry-badge { display: inline-block; margin-inline-start: 6px; }
</style>
