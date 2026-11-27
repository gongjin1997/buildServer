<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, request } from '@/api/http'
import type { Row } from '@/api/types'
import { useListLocation } from '@/composables/useListLocation'
import { useDraft } from '@/composables/workflow'
import { recycleObject } from "@/composables/useRecycle"
import { formatValue } from '@/domain/format'
import { cceCloudFields } from '@/domain/cluster-connections'
import { tiers } from '@/domain/environment'
import { registryEndpoint, registryUsesHTTP } from '@/domain/registry-connection'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'
import DataTable from './DataTable.vue'
import InfrastructureConnectionForm from './InfrastructureConnectionForm.vue'
import ClusterConnectionTest from './ClusterConnectionTest.vue'
import EditorDialog from './EditorDialog.vue'
import ListSearch from './ListSearch.vue'

const props = defineProps<{ kind: 'registry' | 'clusters' }>()
const session = useSession(), route = useRoute(), router = useRouter()
const registry = computed(() => props.kind === 'registry')
const noun = computed(() => registry.value ? '镜像仓库' : '集群连接')
const endpoint = computed(() => registry.value ? '/api/registries' : '/api/clusters')
const location = useListLocation()
const table = ref<InstanceType<typeof DataTable>>()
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
function credentialExpiryNote(expiresAt?: string): { text: string; type: 'danger' | 'warning' } | undefined {
  if (!expiresAt) return undefined
  const ms = Date.parse(expiresAt)
  if (!Number.isFinite(ms)) return undefined
  const diff = ms - Date.now()
  if (diff <= 0) return { text: '凭据已过期', type: 'danger' }
  if (diff <= 7 * 86400 * 1000) return { text: '凭据即将到期', type: 'warning' }
  return undefined
}
function normalizeEndpoint(value?: string) {
  return String(value || '').trim().replace(/\/+$/, '')
}
const tierOptions = tiers
const statusFilter = computed(() => location.value('status'))
const tierFilter = computed(() => location.value('tier'))
const columns = computed(() => [
  { field: 'name', title: '名称', minWidth: 150 },
  { field: 'server', title: '地址', minWidth: 168 },
  { field: 'tiers', title: '适用环境级别', minWidth: 115 },
  ...(!registry.value ? [{ field: 'auth_type', title: '接入方式', minWidth: 120 }] : []),
  { field: 'status', title: '验证状态', minWidth: 105 },
  { field: 'version', title: '版本', minWidth: 85 },
  { field: 'last_test_at', title: '最近检测', minWidth: 150 },
])
const editing = ref<Row>()
const staleNotice = ref<{ name: string; version: number; environments: Row[] }>()
const draft = ref<Row>({})
const editorOpen = ref(false)
const error = ref('')
const saving = ref(false)
const testing = ref<number>()
const cceTestTarget = ref<Row>()
const usageOpen = ref(false)
const usageLoading = ref(false)
const usageError = ref('')
const usage = ref<Row>()
const usageItems = ref<Row[]>([])
const usageTotal = ref(0)
let usageRequest: AbortController | undefined
onScopeDispose(() => usageRequest?.abort())
const { clean, allowed } = useDraft(draft, {
  canNavigate: () => !saving.value,
  watchQuery: key => ['tab', 'q', 'status', 'tier', 'page', 'size'].includes(key),
})
const changing = ref(false)
const reload = () => table.value?.reload()
defineExpose({ reload })

async function edit(row?: Row) {
  if (saving.value || testingDraft.value || changing.value || (editorOpen.value && editing.value?.id === row?.id)) return
  changing.value = true
  try {
    if (editorOpen.value && !await allowed()) return
    initialize(row)
  } finally { changing.value = false }
}
function initialize(row?: Row) {
  editing.value = row
  draft.value = row ? { name: row.name, tiers: [...(row.tiers || [])], enabled: row.enabled !== false,
    ...(registry.value && { server: row.server || '', timeout: row.timeout || 30, organization: row.organization || '', auth_server: row.auth_server || '',
      ...(row.username_masked ? {} : { username: row.username || '' }),
      ...(row.pull_username_masked ? {} : { pull_username: row.pull_username || '' }),
      insecure: !!row.insecure, insecure_skip_tls_verify: !!row.insecure_skip_tls_verify }) }
    : { name: '', ...(registry.value ? { timeout: 30 } : {}), tiers: ['dev', 'test', 'prod'], enabled: true }
  if (!registry.value) {
    Object.assign(draft.value, {
      provider: row?.provider || 'generic',
      access_mode: row?.access_mode || 'kubeconfig',
      insecure_skip_tls_verify: row?.insecure_skip_tls_verify,
      cert_duration_days: row?.cert_duration_days || 30,
      ...(row?.provider === 'cce' ? {
        cce_endpoint: row.cce_endpoint,
        cce_project_id: row.cce_project_id,
        cce_cluster_id: row.cce_cluster_id,
      } : {}),
    })
  }
  error.value = ''
  clean()
  editorOpen.value = true
  if (row) void nextTick(() => document.getElementById('connection-name-' + row.id)?.focus())
}
function dismissed(value: boolean) {
  editorOpen.value = value
  if (!value) {
    const previous = editing.value
    editing.value = undefined
    draft.value = {}
    if (previous) void nextTick(() => document.getElementById('connection-edit-' + previous.id)?.focus({ preventScroll: true }))
    clean()
  }
}
async function cancelInlineEdit() {
  if (saving.value || testingDraft.value) return
  if (await allowed()) dismissed(false)
}
function registryPayload(): Row | undefined {
  const row = editing.value
  const data = { ...draft.value }
  data.insecure = registryUsesHTTP(data)
  for (const prefix of ['', 'pull_']) {
    if (!data[prefix + 'password'] && !!data[prefix + 'ak'] !== !!data[prefix + 'sk']) {
      error.value = '请同时填写 SWR AK 和 SK'
      return
    }
  }
  if (data.clear_ca_pem) data.ca_pem = ''
  else if (!data.ca_pem?.trim()) delete data.ca_pem
  delete data.clear_ca_pem
  if (row?.username_masked && !data.username?.trim()) delete data.username
  if (row?.pull_username_masked && !data.pull_username?.trim()) delete data.pull_username
  return data
}
const testingDraft = ref(false)
async function testDraft() {
  if (testingDraft.value || saving.value) return
  error.value = ''
  const data = registryPayload()
  if (!data) return
  const row = editing.value
  testingDraft.value = true
  try {
    const result = await request(row ? endpoint.value + '/' + row.id + '/test-draft' : endpoint.value + '/test-draft', {
      method: 'POST', data: { ...data, ...(row ? { base_version: row.version } : {}) },
      timeoutMs: (Number(data.timeout) || 30) * 1000 + 5000,
    })
    ElMessage.success(result.message)
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '仓库连接测试失败'
  } finally { testingDraft.value = false }
}
async function save() {
  if (saving.value || testingDraft.value) return
  error.value = !draft.value.name?.trim() ? '请填写名称' : !draft.value.tiers?.length ? '请选择适用环境级别' : ''
  if (error.value) return
  const row = editing.value
  const data = registry.value ? registryPayload() : clusterPayload()
  if (!data) return

  for (const key of ['password', 'pull_password', 'kubeconfig']) if (!data[key]) delete data[key]
  saving.value = true
  try {
    let saved: Row | undefined
    if (row) saved = await api.put(endpoint.value + '/' + row.id, { ...data, base_version: row.version })
    else saved = await api.post(endpoint.value, data)
    dismissed(false)
    useWorkspaceStore().invalidate()
    await reload()
    const staleEnvs = Array.isArray(saved?.stale_environments) ? saved.stale_environments : []
    if (staleEnvs.length > 0) {
      staleNotice.value = { name: String(data.name || row?.name || ''), version: Number(saved?.version || 0), environments: staleEnvs }
      ElMessage.warning(`连接已保存为 v${saved?.version}，${staleEnvs.length} 个环境仍固定使用旧版本，请按需在环境配置中更新`)
    } else {
      staleNotice.value = undefined
      ElMessage.success('连接已保存')
    }
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : '连接保存失败'
  } finally {
    saving.value = false
  }
}
function clusterPayload(): Row | undefined {
  const { name, tiers, enabled, provider, access_mode, kubeconfig, insecure_skip_tls_verify, cce_cluster_id, cert_duration_days } = draft.value
  const data = { name, tiers, enabled, provider, access_mode }
  if (provider === 'generic') return { ...data, kubeconfig, insecure_skip_tls_verify }
  if (provider !== 'cce' || !['gateway', 'direct'].includes(access_mode)) {
    error.value = '请选择集群提供方和接入方式'
    return
  }
  const cloud = cceCloudFields(draft.value)
  if (!cloud.cce_endpoint || !cloud.cce_project_id || !cce_cluster_id) {
    error.value = '请填写 CCE Endpoint 和项目 ID，并选择该项目中的集群'
    return
  }
  const reuseKeys = editing.value?.cce_credentials_set && normalizeEndpoint(cloud.cce_endpoint) === normalizeEndpoint(editing.value?.cce_endpoint)
  if (Boolean(cloud.cce_ak) !== Boolean(cloud.cce_sk) || (!reuseKeys && !cloud.cce_ak)) {
    error.value = '请填写一对 AK 和 SK'
    return
  }
  if (access_mode === 'direct' && (!Number.isInteger(cert_duration_days) || (cert_duration_days !== -1 && (cert_duration_days < 1 || cert_duration_days > 1827)))) {
    error.value = '证书有效期须为 1–1827 天，或 -1（最长 5 年）'
    return
  }
  return { ...data, ...cloud, cce_cluster_id, ...(access_mode === 'direct' ? { cert_duration_days } : {}) }
}
async function test(row: Row) {
  if (row.provider === 'cce') {
    cceTestTarget.value = row
    return
  }
  if (testing.value != null) return
  testing.value = row.id
  try {
    const result = await request(endpoint.value + '/' + row.id + '/test', { method: 'POST', timeoutMs: registry.value ? (Number(row.timeout) || 30) * 1000 + 5000 : 35000 })
    if (result?.status === 'error' || result?.ok === false) ElMessage.error(result.message || result.last_test_message || '连接测试失败')
    else ElMessage.success(result?.message || '连接测试通过')
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : '连接测试失败')
  } finally {
    testing.value = undefined
    await reload()
  }
}
async function remove(row: Row) {
  if (await recycleObject(registry.value ? 'registry' : 'cluster', row.id)) {
    useWorkspaceStore().invalidate()
    await reload()
  }
}
async function inspect(row: Row) {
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
    const data = await api.get(endpoint.value + '/' + row.id + '/usage', {}, request.signal)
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
  if (editorOpen.value) dismissed(false)
})
watch([() => route.query.create, () => route.query.edit], async ([create, editId]) => {
  const id = typeof editId === 'string' && /^[1-9]\d*$/.test(editId) ? editId : undefined
  if (!create && !id) return
  await router.replace({ query: { ...route.query, create: undefined, edit: undefined } })
  try {
    if (!id) { await edit(); return }
    const row = await api.get(endpoint.value + '/' + id)
    const targetPage = await table.value?.findRowPage(row.id)
    if (targetPage == null) { ElMessage.info('当前筛选范围内没有这条连接'); return }
    if (targetPage !== location.page.value) await location.paginate(targetPage, location.size.value)
    await edit(row)
  } catch (reason) {
    ElMessage.error(reason instanceof Error ? reason.message : '连接加载失败')
  }
}, { immediate: true, flush: 'post' })
function audit(row: Row) {
  return { path: '/audit', query: { object_type: registry.value ? 'registry' : 'cluster', object_id: String(row.id) } }
}
function usageLink(row: Row) {
  if (!row.id) return
  if (row.type === 'project' && session.scoped('project', row.id, 'project.view')) return '/projects/' + row.id
  if (row.type === 'environment' && session.can('environment.config', 'namespace.view')) return { path: '/environments/' + row.id, query: { tab: 'resources', panel: 'slots' } }
  if (row.type === 'namespace' && session.scoped('namespace', row.id, 'namespace.view')) return '/namespaces/' + row.id
  if (row.type === 'build' && session.can('job.view')) return '/jobs/' + row.id
  if (row.type === 'deployment' && session.user?.deploy_enabled && session.can('deploy.view')) return '/releases/' + row.id
}
</script>

<template>
  <el-alert v-if="staleNotice" type="warning" show-icon class="stale-env-notice"
    :title="`「${staleNotice.name}」已更新至 v${staleNotice.version}，以下 ${staleNotice.environments.length} 个环境仍固定使用旧版本：`"
    @close="staleNotice = undefined">
    <div class="stale-env-links">
      <RouterLink v-for="env in staleNotice.environments" :key="env.id"
        :to="{ path: '/environments/' + env.id, query: { tab: 'resources', panel: 'slots', focus_slot: registry ? 'swr' : 'cluster' } }">
        {{ env.name }}（当前 v{{ env.pinned_version }}）
      </RouterLink>
    </div>
  </el-alert>
  <DataTable ref="table" :aria-label="noun" :endpoint="endpoint" :params="{ q: location.value('q'), status: statusFilter, tier: tierFilter }"
    :columns="columns" :editing-row-key="editorOpen ? editing?.id : undefined" :mobile-fields="['name', 'server', 'tiers', ...(registry ? [] : ['auth_type']), 'status', 'last_test_at']" :action-width="235"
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
    <template #operations><el-button type="primary" :disabled="saving || changing" @click="edit()">新增{{ noun }}</el-button></template>
    <template #cell-name="{ row }">
      <el-input v-if="editing?.id === row.id" :id="'connection-name-' + row.id" v-model="draft.name" aria-label="连接名称" :disabled="saving" @keydown.enter.prevent="save" />
      <strong v-else>{{ row.name }}</strong>
      <small v-if="editing?.id !== row.id && row.enabled === false" class="muted connection-marker">已停用</small>
      <small v-else-if="editing?.id !== row.id && row.preset_key" class="muted connection-marker">预置</small>
    </template>
    <template #cell-server="{ row }">
      <el-input v-if="registry && editing?.id === row.id" v-model="draft.server" aria-label="仓库主机" :disabled="saving" @keydown.enter.prevent="save" />
      <span v-else>{{ registry ? (row.endpoint || registryEndpoint(row) || '—') : row.server || '—' }}</span>
    </template>
    <template #cell-tiers="{ row }">
      <el-select v-if="editing?.id === row.id" v-model="draft.tiers" multiple collapse-tags aria-label="适用环境级别" :disabled="saving">
        <el-option v-for="tier in tiers" :key="tier.value" :label="tier.label" :value="tier.value" />
      </el-select>
      <span v-else>{{ row.tiers?.map((tier: string) => tiers.find((item) => item.value === tier)?.label || tier).join('、') || '—' }}</span>
    </template>
    <template #cell-status="{ row }">
      <el-tag size="small" :type="row.status === 'connected' ? 'success' : row.status === 'error' ? 'danger' : 'info'">
        {{ statusLabels[row.status] || '待验证' }}
      </el-tag>
      <small v-if="row.last_test_message" class="muted connection-marker">{{ row.last_test_message }}</small>
    </template>
    <template #cell-version="{ row }">{{ row.version == null ? '—' : 'v' + row.version }}</template>
    <template #cell-auth_type="{ row, value }">
      <template v-if="row.provider === 'cce'">{{ row.access_mode === 'direct' ? 'CCE 证书直连' : 'CCE API 网关' }}</template>
      <template v-else>{{ authLabels[value] || '—' }}</template>
      <el-tag v-if="credentialExpiryNote(row.credential_expires_at)" :type="credentialExpiryNote(row.credential_expires_at)!.type" size="small" class="expiry-badge">
        {{ credentialExpiryNote(row.credential_expires_at)!.text }}
      </el-tag>
    </template>
    <template #actions="{ row }">
      <template v-if="editing?.id === row.id">
        <el-button type="primary" size="small" :loading="saving" @click="save">保存</el-button>
        <el-button size="small" :disabled="saving || testingDraft" @click="cancelInlineEdit">取消</el-button>
      </template>
      <template v-else>
      <el-button :id="'connection-edit-' + row.id" link type="primary" :disabled="saving || changing" @click="edit(row)">编辑</el-button>
      <el-button link type="primary" :disabled="row.status === 'draft' || testing != null" :loading="testing === row.id" @click="test(row)">测试</el-button>
      <el-button link type="primary" @click="inspect(row)">使用情况</el-button>
      <el-dropdown v-if="session.global('audit.view') || row.preset_key !== 'legacy'" trigger="click">
        <el-button link aria-label="更多连接操作">更多</el-button>
        <template #dropdown><el-dropdown-menu>
          <el-dropdown-item v-if="session.global('audit.view')"><RouterLink :to="audit(row)">操作审计</RouterLink></el-dropdown-item>
          <el-dropdown-item v-if="row.preset_key !== 'legacy'" class="danger-item" @click="remove(row)">删除连接</el-dropdown-item>
        </el-dropdown-menu></template>
      </el-dropdown>
      </template>
    </template>
    <template #row-editor="{ row }">
      <section class="connection-inline" :aria-label="'编辑' + noun + ' ' + row.name" :aria-busy="saving">
        <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
        <InfrastructureConnectionForm v-model="draft" :registry="registry" :previous="editing" :disabled="saving || testingDraft" />
        <el-button v-if="registry" :loading="testingDraft" :disabled="saving" @click="testDraft">测试当前配置</el-button>
      </section>
    </template>
  </DataTable>
  <EditorDialog presentation="page" :model-value="editorOpen && !editing" :title="'新增' + noun" :busy="saving || testingDraft" :error="error"
    :before-close="allowed" @update:model-value="dismissed" @save="save">
    <InfrastructureConnectionForm v-if="editorOpen && !editing" v-model="draft" :registry="registry" :disabled="saving || testingDraft" />
    <el-button v-if="registry" :loading="testingDraft" :disabled="saving" @click="testDraft">测试当前配置</el-button>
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
        <el-table-column label="版本" min-width="80">
          <template #default="{ row }">{{ formatValue('version', row.version) }}</template>
        </el-table-column>
      </el-table>
      <RouterLink v-if="usage && session.global('audit.view')" :to="audit(usage)">查看此连接的操作审计</RouterLink>
    </div>
  </EditorDialog>
  <ClusterConnectionTest v-if="cceTestTarget" :cluster="cceTestTarget" @close="cceTestTarget = undefined" @tested="reload" />
</template>

<style scoped>
.connection-inline { display: grid; min-width: 0; gap: 10px; }
.connection-marker { display: block; margin-top: 3px; }
.stale-env-notice { margin-bottom: 12px; }
.stale-env-links { display: flex; flex-wrap: wrap; gap: 8px 14px; margin-top: 4px; font-size: 13px; }
.expiry-badge { display: inline-block; margin-inline-start: 6px; }
</style>
