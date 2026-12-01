<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Plus } from '@element-plus/icons-vue'
import { api, fetchAll } from '@/api/http'
import { editableRequest, registrationFields, type EnvironmentSlot, type ResourceRequestState, type ResourceDefinitions, type ResourceTypeDefinition } from '@/domain/environmentInfrastructure'
import type { RequestParameter } from '@/api/generated'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import EnvironmentResourceSelection from './EnvironmentResourceSelection.vue'
import EnvironmentSlotDialog from './EnvironmentSlotDialog.vue'
import ResourceConfigKeys from './ResourceConfigKeys.vue'
import ClusterSnapshotDialog from './ClusterSnapshotDialog.vue'

const props = defineProps<{ singleSlot?: boolean; environmentId: number; namespaces?: { id: number }[] }>()
const emit = defineEmits<{ saved: [] }>()
const route = useRoute(), router = useRouter(), session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId)
const canRegister = computed(() => session.environment(props.environmentId, 'resource.manage') || props.namespaces?.some(ns => session.scoped('namespace', ns.id, 'resource.manage')))
const types = ref<Record<string, ResourceTypeDefinition>>({})
const configKeys = ref<ResourceDefinitions['config_keys']>({})
const canEdit = computed(() => session.environment(props.environmentId, 'environment.config'))
const canNamespace = computed(() => session.can('environment.config', 'namespace.view', 'project.manage'))
const canPrepare = computed(() => session.can('environment.config', 'namespace.view'))
const slots = ref<EnvironmentSlot[]>([]), state = ref<ResourceRequestState>()
const loading = ref(false), loadError = ref(''), error = ref(''), busy = ref(false)
const focused = ref(''), adding = ref(false), snapshot = ref(false)
const form = ref<HTMLElement>()
const draft = ref({ selections: {} as Record<string, number>, organization: '', refresh: {} as Record<string, boolean> })
const { dirty, clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
const namespaceCount = computed(() => slots.value.find(slot => slot.key === 'namespace')?.readiness.namespace_count || 0)
const cluster = computed(() => slots.value.find(s => s.key === 'cluster')?.target)
const required = computed(() => slots.value.filter(s => s.required))
const groups = computed(() => [
  { title: '必需项', items: required.value },
  { title: '按需项', items: slots.value.filter(s => !s.required) },
].filter(g => g.items.length))
const pending = computed(() => required.value.filter(s => s.readiness.status !== 'configured' || s.readiness.check_status === 'failed').length)
const hints: Record<string, string> = {
  cluster: '需要集群 API 地址和认证信息', namespace: '部署使用的 Kubernetes 空间，可关联多个',
  image_secret: '每个部署命名空间使用的拉取 Secret 名称', swr: '仓库地址、拉取凭据和目标组织',
  elb: '对外入口使用的负载均衡实例 ID', elb_certificate: 'HTTPS 入口使用的云证书实例 ID',
}
function status(slot: EnvironmentSlot): { label: string; tone: 'success' | 'warning' | 'info' | 'danger' } {
  const r = slot.readiness
  if (r.check_status === 'failed') return { label: '检测失败', tone: 'danger' }
  if (r.status === 'unsupported') return { label: '暂不支持', tone: 'info' }
  if (r.status === 'configured') {
    if (r.check_status === 'success') return { label: '检测通过', tone: 'success' }
    return slot.type === 'image_secret' ? { label: '已准备', tone: 'success' } : { label: '已关联', tone: 'info' }
  }
  if (!slot.required && !slot.selected_id) return { label: '按需配置', tone: 'info' }
  return { label: slot.type === 'image_secret' ? '待准备' : '待关联', tone: 'warning' }
}
function detail(slot: EnvironmentSlot) {
  const r = slot.readiness
  if (slot.key === 'namespace' && r.namespace_count) return r.reason + (r.default_target ? ' · 默认检测 ' + r.default_target : '')
  if (slot.key === 'image_secret') return namespaceCount.value === 0 ? '先关联部署命名空间' : r.target || r.reason
  return r.target || (slot.selected_id || r.status === 'unsupported' ? r.reason : '')
}
function panel(name: string, extra: Record<string, string> = {}) {
  return { path: '/environments/' + props.environmentId, query: { project_id: route.query.project_id, app_id: route.query.app_id, tab: 'infra', panel: name, ...extra } }
}
function supply(slot: EnvironmentSlot) {
  if (slot.candidates?.length || slot.readiness.status === 'unsupported') return
  if (slot.type === 'cluster' && session.environment(props.environmentId, 'cluster.manage') || slot.key === 'swr' && session.global('settings.manage')) {
    return { label: slot.type === 'cluster' ? '配置集群连接' : '配置仓库连接',
      to: { path: '/connections', query: { tab: slot.type === 'cluster' ? 'clusters' : 'registry', return_environment: String(props.environmentId),
        return_panel: 'slots', focus_slot: slot.key, project_id: route.query.project_id, app_id: route.query.app_id } } }
  }
  if (slot.type !== 'cluster' && slot.type !== 'namespace' && slot.type !== 'image_secret' && canRegister.value) {
    return { label: '登记实例', to: panel('resources', { type: slot.type, for_slot: slot.key }) }
  }
}
function renderTarget(slot: EnvironmentSlot) {
  if (slot.type === 'cluster') return '发布目标集群'
  if (slot.type === 'namespace') return 'Kubernetes 对象的 metadata.namespace'
  if (slot.type === 'image_secret') return 'Pod 的 imagePullSecrets'
  if (slot.type === 'swr') return '容器镜像地址与拉取凭据'
  if (slot.type === 'elb' || slot.type === 'elb_certificate') return 'Ingress 入口注解'
  if (['gauss_cluster','gauss_db','gauss_schema','gauss_user','redis','kafka','kafka_app','etcd','mqs','obs'].includes(slot.type)) return 'application-iac.properties'
  return '由部署单元绑定后按模板引用'
}
function hint(slot: EnvironmentSlot) {
  if (hints[slot.key]) return hints[slot.key]
  const fields = registrationFields(types.value[slot.type])
  return fields ? '登记需填写' + fields : slot.source
}
const rows = computed(() => groups.value.map(group => ({ ...group, items: group.items.map(slot => ({
  slot, state: status(slot), detail: detail(slot), supply: supply(slot),
  hint: hint(slot), output: renderTarget(slot),
})) })))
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
    if (!request.signal.aborted) loadError.value = errorMessage(e, '资源绑定加载失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
defineExpose({ reload })
watch(() => props.environmentId, () => {
  state.value = undefined
  slots.value = []
  focused.value = ''
  void reload()
}, { immediate: true })
async function edit(key: string, selectedId?: number) {
  const data = state.value
  if (!canEdit.value || !data || busy.value || focused.value && !await allowed()) return
  const item = data.items.find(r => r.key === key)
  if (!item || item.type === 'image_secret' || item.status === 'unsupported') return
  const copy = editableRequest(data)
  draft.value = { selections: copy.selections, organization: copy.target_organization || '', refresh: {} }
  baseVersion = copy.base_version
  retained = copy.entries
  focused.value = key
  error.value = ''
  clean()
  if (selectedId && item.options.some(r => r.id === selectedId)) draft.value.selections[key] = selectedId
  if (item.version_available) draft.value.refresh[key] = true
  await nextTick()
  form.value?.querySelector<HTMLElement>('[role=combobox]')?.focus()
}
let baseVersion = 0
let retained: RequestParameter[] = []
watch([state, () => route.query.focus_slot], async ([data, key]) => {
  if (!data || typeof key !== 'string' || !canEdit.value) return
  const { focus_slot, choose_resource, ...rest } = route.query
  await router.replace({ query: props.singleSlot ? { ...rest, slot: key } : rest })
  if (state.value === data) await edit(key, Number(choose_resource))
}, { flush: 'post' })
async function close() {
  if (await allowed()) { focused.value = ''; clean(); error.value = '' }
}
async function save() {
  if (!canEdit.value || busy.value || !dirty.value) return
  busy.value = true
  error.value = ''
  try {
    await api.put(base.value + '/resource-request', { base_version: baseVersion, selections: draft.value.selections,
      target_organization: draft.value.organization, refresh_versions: draft.value.refresh, entries: retained })
    focused.value = ''
    clean()
    emit('saved')
    await reload()
    ElMessage.success('资源关联已保存')
  } catch (e) { error.value = errorMessage(e, '保存资源关联失败') }
  finally { busy.value = false }
}
async function check(key: string) {
  if (busy.value || focused.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<{ status: string; message: string }>(base.value + '/checks', { requirement: key })
    ElMessage[result.status === 'failed' ? 'error' : 'success'](result.message)
    await reload()
  } catch (e) { error.value = errorMessage(e, '资源检测失败') }
  finally { busy.value = false }
}
async function added(key: string) {
  await reload()
  emit('saved')
  await nextTick()
  document.getElementById('slot-' + key)?.focus()
  ElMessage.success('已添加资源项')
}
async function remove(slot: EnvironmentSlot) {
  if (busy.value || focused.value || !await confirmAction('移除资源项“' + slot.label + '”？', '只移除此环境自定义的要求。已登记的实例和部署单元绑定会保留。')) return
  busy.value = true
  error.value = ''
  try {
    await api.del(base.value + '/resource-slots/' + slot.id)
    emit('saved')
    await reload()
    ElMessage.success('已移除自定义资源项')
  } catch (e) { error.value = errorMessage(e, '移除资源项失败') }
  finally { busy.value = false }
}
const visibleTargetSlots = computed(() => rows.value.flatMap(group => group.items))
const selectedTargetSlot = computed(() => {
  const requested = String(route.query.focus_slot || route.query.slot || '')
  return visibleTargetSlots.value.find(item => item.slot.key === requested)?.slot.key || visibleTargetSlots.value[0]?.slot.key
})
const targetSlotGroups = computed(() => props.singleSlot
  ? rows.value.map(group => ({ ...group, items: group.items.filter(item => item.slot.key === selectedTargetSlot.value) })).filter(group => group.items.length)
  : rows.value)
async function chooseTargetSlot(value: string) {
  if (focused.value && !await allowed()) return
  focused.value = ''
  clean()
  await router.replace({ query: { ...route.query, slot: value, focus_slot: undefined, choose_resource: undefined } })
}
</script>
<template>
  <section class="baseline-sheet" aria-labelledby="baseline-title" :aria-busy="loading">
    <header class="baseline-heading">
      <div><h2 id="baseline-title">环境资源绑定</h2>
        <p v-if="state">{{ pending ? pending + ' 项待关联' : '必需资源已关联' }}</p>
      </div>
      <div class="table-actions">
        <RouterLink v-if="session.global('platform.admin')" :to="{ query: { tab: 'tools', panel: 'cce-baseline' } }">导入集群快照</RouterLink>
        <el-button v-if="canEdit" type="primary" :icon="Plus" :disabled="!state || busy || !!focused" @click="adding = true">添加资源项</el-button>
      </div>
    </header>
    <el-alert v-if="loadError" :title="loadError" type="error" :closable="false"><el-button link @click="reload">重试</el-button></el-alert>
    <el-alert v-if="error && !focused" :title="error" type="error" :closable="false" />
    <label v-if="singleSlot && visibleTargetSlots.length" class="target-slot-choice">资源项
      <el-select :model-value="selectedTargetSlot" aria-label="选择环境资源绑定" filterable @update:model-value="chooseTargetSlot">
        <el-option v-for="item in visibleTargetSlots" :key="item.slot.key" :label="item.slot.readiness.label" :value="item.slot.key" />
      </el-select>
    </label>
    <section v-for="group in targetSlotGroups" :key="group.title" class="baseline-group" :aria-label="group.title">
      <h3 v-if="!singleSlot">{{ group.title }} <span class="num">{{ group.items.length }}</span></h3>
      <ul><li v-for="{slot, state: rowState, detail: target, supply: source, hint, output} in group.items" :key="slot.key" :id="'slot-' + slot.key" tabindex="-1">
        <div class="baseline-row">
          <div class="baseline-item"><strong>{{ slot.readiness.label }}</strong>
            <small>{{ hint }}</small><small>用于
              <RouterLink v-if="output === 'application-iac.properties'" :to="{query:{tab:'tools',panel:'inputs',output_file:output}}">{{ output }}</RouterLink>
              <template v-else>{{ output }}</template></small>
            <ResourceConfigKeys :items="configKeys[slot.type] || []" :definition="types[slot.type]" /></div>
          <div class="baseline-target"><el-tag :type="rowState.tone" size="small">{{ rowState.label }}</el-tag>
            <span v-if="target">{{ target }}</span><span v-if="slot.key === 'swr' && slot.target?.id">目标组织 · {{ slot.target_organization || '沿用构建组织' }}</span></div>
          <div class="baseline-actions">
            <RouterLink v-if="slot.key === 'namespace' && canNamespace" :to="panel('namespaces')">{{ slot.readiness.namespace_count ? '管理命名空间' : '关联命名空间' }}</RouterLink>
            <RouterLink v-if="slot.type === 'image_secret' && namespaceCount && canPrepare" :to="panel('preparations')">准备拉取凭据</RouterLink>
            <RouterLink v-else-if="slot.type === 'image_secret' && canNamespace" :to="panel('namespaces')">先关联命名空间</RouterLink>
            <RouterLink v-if="source" :to="source.to">{{ source.label }}</RouterLink>
            <el-button v-if="canEdit && slot.type !== 'image_secret' && (slot.candidates?.length || slot.selected_id) && focused !== slot.key"
              link type="primary" :disabled="busy" @click="edit(slot.key)">{{ slot.key === 'namespace' ? '设置默认检测目标' : slot.version_available ? '更新版本' : slot.target?.id || slot.selected_id ? '更换关联' : '关联实例' }}</el-button>
            <el-button v-if="canEdit && slot.target?.id" link type="primary" :disabled="busy || !!focused" @click="check(slot.key)">检测</el-button>
            <el-button v-if="canEdit && slot.source === '环境自定义'" link type="danger" :disabled="busy || !!focused" :aria-label="'移除资源项 ' + slot.label" @click="remove(slot)">移除</el-button>
          </div>
        </div>
        <form v-if="focused === slot.key && state" :ref="el => { if (el) form = el as HTMLElement }" class="slot-editor" :aria-label="'关联 ' + slot.label" @submit.prevent="save">
          <el-alert v-if="error" :title="error" type="error" :closable="false" />
          <EnvironmentResourceSelection :environment-id="environmentId" :items="state.items" :only-key="focused" v-model:selections="draft.selections"
            v-model:organization="draft.organization" v-model:refresh="draft.refresh" />
          <div class="table-actions"><el-button :disabled="busy" @click="close">取消</el-button><el-button type="primary" native-type="submit" :loading="busy" :disabled="!dirty">保存关联</el-button></div>
        </form>
      </li></ul>
    </section>
    <nav class="baseline-related" aria-label="基础设施维护">
      <RouterLink v-if="session.can('certificate.view')" :to="{query:{tab:'config',panel:'certificates'}}">证书配置</RouterLink>
      <RouterLink v-if="canPrepare" :to="panel('preparations')">查看集群准备记录</RouterLink>
      <el-button v-if="cluster && session.environment(props.environmentId, 'cluster.manage')" link @click="snapshot = true">采集集群现状</el-button>
    </nav>
    <EnvironmentSlotDialog v-if="canEdit" v-model="adding" :environment-id="environmentId" :existing="slots.map(s => s.key)" :types="types" @added="added" />
    <ClusterSnapshotDialog v-if="cluster" v-model="snapshot" :cluster-id="cluster.id" :cluster-name="cluster.name" />
  </section>
</template>
<style scoped>
.target-slot-choice { display: grid; gap: 6px; max-width: 26rem; margin-block: 12px; }
.baseline-sheet { min-width: 0; }
.baseline-heading, .baseline-group h3, .baseline-related, .baseline-actions, .baseline-target { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.baseline-heading { justify-content: space-between; margin-bottom: 20px; }
.baseline-heading h2 { margin: 0; font-size: 19px; }
.baseline-heading p, .baseline-item small, .baseline-target span:not(.el-tag) { color: var(--hi-text-2); }
.baseline-heading p { margin: 5px 0 0; font-size: 13px; }
.baseline-group { border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); margin-bottom: 16px; }
.baseline-group h3 { font-size: 14px; gap: 8px; margin: 0; padding: 8px 14px; background: var(--hi-bg-soft); }
.baseline-group h3 span { color: var(--hi-text-2); font-size: 12px; font-weight: 400; }
.baseline-group ul { list-style: none; margin: 0; padding: 0; }
.baseline-group li { padding: 10px 14px; border-top: 1px solid var(--hi-border-light); scroll-margin-top: 65px; }
.baseline-row { display: grid; grid-template-columns: minmax(0, 1.1fr) minmax(0, 1fr) minmax(0, .8fr); gap: 12px; align-items: center; }
.baseline-item, .baseline-target { min-width: 0; overflow-wrap: anywhere; }
.baseline-item strong, .baseline-item small { display: block; }
.baseline-item small { margin-top: 3px; font-size: 12px; }
.baseline-target { gap: 6px 10px; font-size: 13px; }
.baseline-actions, .baseline-related { gap: 6px 16px; }
.baseline-actions { justify-content: flex-end; }
.baseline-actions .el-button, .baseline-related .el-button { margin: 0; }
.baseline-actions a, .baseline-related a { display: inline-flex; align-items: center; min-height: 32px; font-size: 13px; }
.slot-editor { margin-top: 10px; padding: 12px; border: 1px solid var(--hi-border); border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.slot-editor .table-actions { justify-content: flex-end; }
@container environment (max-width: 650px) {
  .baseline-row { grid-template-columns: minmax(0, 1fr); gap: 5px; }
  .baseline-actions { justify-content: flex-start; }
  .baseline-actions a, .baseline-actions .el-button { min-height: 36px; }
}
</style>
