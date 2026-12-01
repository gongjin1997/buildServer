<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api, fetchAll } from '@/api/http'
import { editableRequest, registrationFields, slotState, type EnvironmentSlot, type ResourceRequestState, type ResourceDefinitions, type ResourceTypeDefinition } from '@/domain/environmentInfrastructure'
import type { RequestParameter } from '@/api/generated'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import EmptyState from './EmptyState.vue'
import EnvironmentResourceSelection from './EnvironmentResourceSelection.vue'
import ResourceConfigKeys from './ResourceConfigKeys.vue'

// One resource item of the environment, opened from its ledger row: what it is used for, which instance
// satisfies it, and the way to register or prepare one. `?slot=KEY` opens it; `?focus_slot=KEY` (with an
// optional `choose_resource`) comes back from registering an instance and preselects it.
const props = defineProps<{ environmentId: number; namespaces?: { id: number }[] }>()
const emit = defineEmits<{ saved: [] }>()
const route = useRoute(), router = useRouter(), session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId)
const slotKey = computed(() => {
  const key = route.query.focus_slot || route.query.slot
  return typeof key === 'string' ? key : ''
})
const open = computed(() => !!slotKey.value)
const canRegister = computed(() => session.environment(props.environmentId, 'resource.manage') || props.namespaces?.some(ns => session.scoped('namespace', ns.id, 'resource.manage')))
const canEdit = computed(() => session.environment(props.environmentId, 'environment.config'))
const canNamespace = computed(() => session.can('environment.config', 'namespace.view', 'project.manage'))
const canPrepare = computed(() => session.can('environment.config', 'namespace.view'))
const types = ref<Record<string, ResourceTypeDefinition>>({})
const configKeys = ref<ResourceDefinitions['config_keys']>({})
const slots = ref<EnvironmentSlot[]>([]), state = ref<ResourceRequestState>()
const loading = ref(false), loadError = ref(''), error = ref(''), busy = ref(false)
const editing = ref(false)
const form = ref<HTMLElement>()
const draft = ref({ selections: {} as Record<string, number>, organization: '', refresh: {} as Record<string, boolean> })
const { dirty, clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
const slot = computed(() => slots.value.find(item => item.key === slotKey.value))
const namespaceCount = computed(() => slots.value.find(item => item.key === 'namespace')?.readiness.namespace_count || 0)
const title = computed(() => slot.value?.readiness.label || slot.value?.label || '资源项')
const hints: Record<string, string> = {
  cluster: '集群 API 地址和认证信息', namespace: '部署使用的 Kubernetes 命名空间，可关联多个',
  image_secret: '每个部署命名空间使用的拉取 Secret', swr: '仓库地址、拉取凭据和目标组织',
  elb: '对外入口使用的负载均衡实例 ID', elb_certificate: 'HTTPS 入口使用的云证书实例 ID',
}
const outputs: Record<string, string> = {
  cluster: '发布目标集群', namespace: 'Kubernetes 对象的 metadata.namespace', image_secret: 'Pod 的 imagePullSecrets',
  swr: '容器镜像地址与拉取凭据', elb: 'Ingress 入口注解', elb_certificate: 'Ingress 入口注解',
}
const sharedFile = 'application-iac.properties'
const sharedTypes = ['gauss_cluster', 'gauss_db', 'gauss_schema', 'gauss_user', 'redis', 'kafka', 'kafka_app', 'etcd', 'mqs', 'obs']
const view = computed(() => {
  const item = slot.value
  if (!item) return
  const r = item.readiness
  const fields = registrationFields(types.value[item.type])
  const detail = item.key === 'namespace' && r.namespace_count
    ? r.reason + (r.default_target ? ' · 默认检测 ' + r.default_target : '')
    : item.key === 'image_secret' ? namespaceCount.value === 0 ? '先关联部署命名空间' : r.target || r.reason
      : r.target || (item.selected_id || r.status === 'unsupported' ? r.reason : '')
  return {
    state: slotState(item), detail,
    hint: hints[item.key] || (fields ? '登记时填写' + fields : ''),
    output: outputs[item.type] || (sharedTypes.includes(item.type) ? sharedFile : '由部署单元绑定后按模板引用'),
    selectable: canEdit.value && item.type !== 'image_secret' && r.status !== 'unsupported' && !!(item.candidates?.length || item.selected_id),
    supply: supply(item),
  }
})
function panel(name: string, extra: Record<string, string> = {}) {
  return { path: '/environments/' + props.environmentId, query: { project_id: route.query.project_id, app_id: route.query.app_id, tab: 'infra', panel: name, ...extra } }
}
// Where a missing instance comes from: a platform connection, or a ledger registration that returns here.
function supply(item: EnvironmentSlot) {
  if (item.candidates?.length || item.readiness.status === 'unsupported') return
  if (item.type === 'cluster' && session.environment(props.environmentId, 'cluster.manage') || item.key === 'swr' && session.global('settings.manage')) {
    return { label: item.type === 'cluster' ? '配置集群连接' : '配置仓库连接',
      to: { path: '/connections', query: { tab: item.type === 'cluster' ? 'clusters' : 'registry', return_environment: String(props.environmentId),
        return_panel: 'slots', focus_slot: item.key, project_id: route.query.project_id, app_id: route.query.app_id } } }
  }
  if (item.type !== 'cluster' && item.type !== 'namespace' && item.type !== 'image_secret' && canRegister.value) {
    return { label: '登记实例', to: panel('resources', { type: item.type, for_slot: item.key }) }
  }
}
let controller: AbortController | undefined
onScopeDispose(() => controller?.abort())
async function reload() {
  controller?.abort()
  const request = new AbortController()
  controller = request
  loading.value = true
  loadError.value = ''
  try {
    const [items, data, catalog] = await Promise.all([
      fetchAll<EnvironmentSlot>(base.value + '/resource-slots', {}, request.signal),
      api.get<ResourceRequestState>(base.value + '/resource-request', {}, request.signal),
      api.get<ResourceDefinitions>('/api/resource-types', {}, request.signal),
    ])
    if (!request.signal.aborted) {
      configKeys.value = catalog.config_keys || {}
      types.value = catalog.types
      slots.value = items
      state.value = data
    }
  } catch (e) {
    if (!request.signal.aborted) loadError.value = errorMessage(e, '资源项加载失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
let baseVersion = 0
let retained: RequestParameter[] = []
function startEdit(selectedId?: number) {
  const data = state.value, key = slotKey.value
  const item = data?.items.find(r => r.key === key)
  if (!canEdit.value || !data || !item || item.type === 'image_secret' || item.status === 'unsupported') return
  const copy = editableRequest(data)
  draft.value = { selections: copy.selections, organization: copy.target_organization || '', refresh: {} }
  baseVersion = copy.base_version
  retained = copy.entries
  error.value = ''
  clean()
  if (selectedId && item.options.some(r => r.id === selectedId)) draft.value.selections[key] = selectedId
  if (item.version_available) draft.value.refresh[key] = true
  editing.value = true
  void nextTick(() => form.value?.querySelector<HTMLElement>('[role=combobox]')?.focus())
}
function resetEdit() {
  editing.value = false
  error.value = ''
  clean()
}
// Load when a slot opens (or the environment changes underneath it), then offer the choice straight away.
watch([() => props.environmentId, slotKey], async ([env, key], previous) => {
  resetEdit()
  if (!key) return
  if (!previous || previous[0] !== env) {
    state.value = undefined
    slots.value = []
  }
  await reload()
  if (slotKey.value !== key || !state.value) return
  const chosen = Number(route.query.choose_resource) || undefined
  if (route.query.focus_slot) {
    const { focus_slot: _focus, choose_resource: _choice, ...rest } = route.query
    await router.replace({ query: { ...rest, slot: key } })
  }
  if (view.value?.selectable) startEdit(chosen)
}, { immediate: true })
function leave() {
  const { slot: _slot, focus_slot: _focus, choose_resource: _choice, mode: _mode, ...rest } = route.query
  return router.replace({ query: rest })
}
async function close(done?: () => void) {
  if (busy.value || !await allowed()) return
  await leave()
  done?.()
}
async function save() {
  if (!canEdit.value || busy.value || !dirty.value) return
  busy.value = true
  error.value = ''
  try {
    await api.put(base.value + '/resource-request', { base_version: baseVersion, selections: draft.value.selections,
      target_organization: draft.value.organization, refresh_versions: draft.value.refresh, entries: retained })
    clean()
    emit('saved')
    ElMessage.success('资源关联已保存')
    await leave()
  } catch (e) { error.value = errorMessage(e, '保存资源关联失败') }
  finally { busy.value = false }
}
async function check() {
  const key = slotKey.value
  if (busy.value || dirty.value || !key) return
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<{ status: string; message: string }>(base.value + '/checks', { requirement: key })
    ElMessage[result.status === 'failed' ? 'error' : 'success'](result.message)
    emit('saved')
    await reload()
  } catch (e) { error.value = errorMessage(e, '资源检测失败') }
  finally { busy.value = false }
}
async function remove() {
  const item = slot.value
  if (!item || busy.value || !await confirmAction('移除资源项“' + item.label + '”？', '只移除此环境自定义的要求。已登记的实例和部署单元绑定会保留。')) return
  busy.value = true
  error.value = ''
  try {
    await api.del(base.value + '/resource-slots/' + item.id)
    clean()
    emit('saved')
    ElMessage.success('已移除资源项')
    await leave()
  } catch (e) { error.value = errorMessage(e, '移除资源项失败') }
  finally { busy.value = false }
}
</script>

<template>
  <el-dialog :model-value="open" :title="title" width="min(720px, 94vw)" class="editor-dialog" align-center append-to-body
    destroy-on-close :before-close="close" :close-on-click-modal="false" :close-on-press-escape="!busy" :show-close="!busy">
    <template #header="{ titleId }">
      <div class="editor-heading"><h2 :id="titleId">{{ title }}</h2><p v-if="slot" class="slot-key">资源项 KEY · {{ slot.key }} · {{ slot.required ? '必需' : '按需' }}</p></div>
    </template>
    <div class="slot-panel" v-loading="loading && !slot" :aria-busy="loading">
      <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" show-icon><el-button link type="primary" @click="reload">重试</el-button></el-alert>
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
      <template v-if="slot && view">
        <div class="slot-status">
          <el-tag :type="view.state.tone" effect="light">{{ view.state.label }}</el-tag>
          <span v-if="view.detail">{{ view.detail }}</span>
          <span v-if="slot.key === 'swr' && slot.target?.id">目标组织 · {{ slot.target_organization || '沿用构建组织' }}</span>
          <el-button v-if="canEdit && slot.target?.id" link type="primary" :disabled="busy || dirty" @click="check">检测</el-button>
        </div>
        <dl class="slot-facts">
          <div v-if="view.hint"><dt>需要</dt><dd>{{ view.hint }}</dd></div>
          <div><dt>用于</dt><dd>
            <RouterLink v-if="view.output === sharedFile" :to="{ query: { tab: 'tools', panel: 'inputs', output_file: sharedFile } }">{{ sharedFile }}</RouterLink>
            <template v-else>{{ view.output }}</template></dd></div>
        </dl>
        <ResourceConfigKeys :items="configKeys[slot.type] || []" :definition="types[slot.type]" />
        <form v-if="editing && state" :ref="el => { form = el as HTMLElement }" class="slot-editor" :aria-label="'关联 ' + title" @submit.prevent="save">
          <EnvironmentResourceSelection :environment-id="environmentId" :items="state.items" :only-key="slot.key" v-model:selections="draft.selections"
            v-model:organization="draft.organization" v-model:refresh="draft.refresh" />
        </form>
        <nav v-if="view.supply || slot.key === 'namespace' && canNamespace || slot.type === 'image_secret'" class="slot-links" aria-label="准备此资源项">
          <RouterLink v-if="slot.key === 'namespace' && canNamespace" :to="panel('namespaces')">{{ slot.readiness.namespace_count ? '管理命名空间' : '关联命名空间' }}</RouterLink>
          <RouterLink v-if="slot.type === 'image_secret' && namespaceCount && canPrepare" :to="panel('preparations')">准备拉取凭据</RouterLink>
          <RouterLink v-else-if="slot.type === 'image_secret' && canNamespace" :to="panel('namespaces')">先关联命名空间</RouterLink>
          <RouterLink v-if="view.supply" :to="view.supply.to">{{ view.supply.label }}</RouterLink>
        </nav>
      </template>
      <EmptyState v-else-if="!loading && !loadError" title="该资源项不存在或已移除" />
    </div>
    <template #footer>
      <div class="slot-footer">
        <el-button v-if="canEdit && slot?.source === '环境自定义'" link type="danger" :disabled="busy" @click="remove">移除资源项</el-button>
        <span class="slot-footer-gap" />
        <el-button :disabled="busy" @click="close()">{{ editing ? '取消' : '关闭' }}</el-button>
        <el-button v-if="editing" type="primary" :loading="busy" :disabled="!dirty" @click="save">保存关联</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.slot-key { margin: 4px 0 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.slot-panel { display: grid; gap: 14px; min-height: 96px; }
.slot-status, .slot-links, .slot-footer { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 12px; }
.slot-status { color: var(--hi-text-2); font-size: var(--hi-type-label); overflow-wrap: anywhere; }
.slot-status .el-button { margin-inline-start: auto; }
.slot-facts { display: grid; gap: 6px; margin: 0; font-size: var(--hi-type-label); }
.slot-facts > div { display: grid; grid-template-columns: 56px minmax(0, 1fr); gap: 12px; }
.slot-facts dt { color: var(--hi-text-3); }
.slot-facts dd { margin: 0; color: var(--hi-text-1); overflow-wrap: anywhere; }
.slot-editor { padding: 2px 14px; border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.slot-editor :deep(.requirements li:first-child) { border-top: 0; }
.slot-links { gap: 6px 18px; font-size: var(--hi-type-label); }
.slot-footer { width: 100%; }
.slot-footer-gap { flex: 1; }
.slot-footer .el-button { margin: 0; }
</style>
