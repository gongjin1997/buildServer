<script setup lang="ts">
import type { Environment } from '@/api/generated'
import { computed, defineAsyncComponent, onScopeDispose, provide, ref, watch } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { ArrowDown, ArrowLeft, House, MoreFilled } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'
import { editorReturnLabel } from '@/composables/useEditorPages'
import EditorDialog from '@/components/EditorDialog.vue'
import { environmentIdentityKey } from '@/composables/environmentIdentity'
import { confirmAction } from '@/composables/workflow'
import { configDeliveryLabel, platformName } from '@/domain/environment'
import { errorMessage, formatValue } from '@/domain/format'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'

const EnvironmentInfoEditor = defineAsyncComponent(() => import('@/components/EnvironmentInfoEditor.vue'))
const EnvironmentOverview = defineAsyncComponent(() => import('@/components/EnvironmentOverview.vue'))
const EnvironmentRenderConfig = defineAsyncComponent(() => import('@/components/EnvironmentRenderConfig.vue'))
const EnvironmentCatalog = defineAsyncComponent(() => import('@/components/EnvironmentCatalog.vue'))
const EnvironmentBaseline = defineAsyncComponent(() => import('@/components/EnvironmentBaseline.vue'))
const EnvironmentRequest = defineAsyncComponent(() => import('@/components/EnvironmentRequest.vue'))
const EnvironmentNamespaces = defineAsyncComponent(() => import('@/components/EnvironmentNamespaces.vue'))
const EnvironmentReleases = defineAsyncComponent(() => import('@/components/EnvironmentReleases.vue'))
const EnvironmentPreparations = defineAsyncComponent(() => import('@/components/EnvironmentPreparations.vue'))
const EnvironmentApplicationResources = defineAsyncComponent(() => import('@/components/EnvironmentApplicationResources.vue'))
const EnvironmentUnits = defineAsyncComponent(() => import('@/components/EnvironmentUnits.vue'))
const EnvironmentSystemConfig = defineAsyncComponent(() => import('@/components/EnvironmentSystemConfig.vue'))
const EnvironmentConfigGovernance = defineAsyncComponent(() => import('@/components/EnvironmentConfigGovernance.vue'))
const CCEBaselinePanel = defineAsyncComponent(() => import('@/components/CCEBaselinePanel.vue'))
const Configurations = defineAsyncComponent(() => import('./Configurations.vue'))
const Resources = defineAsyncComponent(() => import('./Resources.vue'))

const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  workspace = useWorkspaceStore()
const id = computed(() => Number(route.params.id))
const base = computed(() => '/api/environments/' + id.value)
const env = ref<Environment & LegacyFields | null>(null),
  error = ref(''),
  loading = ref(false),
  review = ref<LegacyFields | null>(null)
provide(environmentIdentityKey, computed(() => env.value ? { name: env.value.name, code: env.value.code } : undefined))
const infoEditor = ref<{ openEditor?: () => void }>()
const directory = ref<{ reload?: () => Promise<unknown> }>()
const sourceList = router.options.history.state?.environmentList
const environmentList = typeof sourceList === 'string' && /^\/environments(?:\?|$)/.test(sourceList) ? sourceList : '/environments'
const bindings = ref<{ reload?: () => Promise<unknown> }>()
const system = ref<{ reload?: () => Promise<unknown> }>()
const requests = ref<{ reload?: () => Promise<unknown> }>()
const applicationResources = ref<{ reload?: () => Promise<unknown> }>()
const overview = ref<{ reload?: () => Promise<unknown> }>()
const profiles = computed(() => session.can('environment.config', 'config.manage', 'namespace.view', 'service.config'))
const canPublish = computed(() => session.user?.deploy_enabled && session.can('deploy.view', 'environment.config'))
const canViewUnits = computed(() => session.can('namespace.view', 'app.view', 'service.create', 'service.config'))
// The environment page follows the delivery main line: overview → infrastructure → deployment units →
// configuration → release. Tools that are not part of daily work (CCE baseline, legacy config sets, preset
// migration) live in the "更多" menu.
type Panel = { key: string; label: string; show: boolean; parent?: string }
const sections = computed(() =>
  [
    { key: 'overview', step: 0, label: '交付概览', panels: [] as Panel[] },
    {
      key: 'infra', step: 1,
      label: '基础设施',
      panels: [
        { key: 'baseline', label: '资源清单', show: session.can('environment.config', 'resource.view', 'resource.manage', 'namespace.view') },
        { key: 'resources', label: '资源台账', show: session.can('resource.view', 'resource.manage') },
        { key: 'request', label: '初始化参数', show: session.can('environment.config', 'resource.view', 'namespace.view') },
        { key: 'namespaces', label: '集群与命名空间', parent: 'baseline', show: session.can('namespace.view', 'environment.config', 'project.manage') },
        { key: 'preparations', label: '集群准备记录', parent: 'baseline', show: session.can('namespace.view', 'environment.config') },
        { key: 'certificates', label: '证书文件', parent: 'baseline', show: session.can('certificate.view') },
      ],
    },
    {
      key: 'units', step: 2,
      label: '部署单元',
      panels: [
        { key: 'units', label: '单元', show: canViewUnits.value },
        { key: 'templates', label: '应用预置', show: canViewUnits.value || profiles.value },
        { key: 'architecture', label: '架构字段', parent: 'templates', show: profiles.value },
      ],
    },
    {
      key: 'config', step: 3,
      label: '配置',
      panels: [
        { key: 'global', label: '配置项', show: profiles.value },
        { key: 'inputs', label: '渲染模板', show: profiles.value },
        { key: 'common', label: '公共配置', parent: 'global', show: profiles.value },
        { key: 'control', label: '已锁定', parent: 'global', show: profiles.value },
        { key: 'unit', label: '单元覆盖', parent: 'global', show: profiles.value },
        { key: 'sensitive', label: '敏感项', parent: 'global', show: profiles.value },
        { key: 'governance', label: '废弃与引用', parent: 'global', show: profiles.value },
      ],
    },
    { key: 'release', step: 4, label: '发布', panels: [{ key: 'releases', label: '配置生效', show: !!canPublish.value }] },
  ]
    .map((s) => ({ ...s, panels: s.panels.filter((p) => p.show) }))
    .filter((s) => s.key === 'overview' || s.panels.length),
)
const tools = computed(() => [
  { key: 'cce-baseline', label: '导入集群快照', show: session.global('platform.admin') },
  { key: 'sources', label: '预置升级与迁移', show: session.global('environment.config') },
  { key: 'sets', label: '旧配置集（兼容）', show: profiles.value },
].filter((t) => t.show))
const toolPanel = computed(() => route.query.tab === 'tools' ? tools.value.find((t) => t.key === route.query.panel)?.key : undefined)
const section = computed(() => toolPanel.value ? undefined : sections.value.find((s) => s.key === route.query.tab) || sections.value[0])
const panel = computed(() => toolPanel.value || section.value?.panels.find((p) => p.key === route.query.panel)?.key || section.value?.panels[0]?.key)
const visiblePanels = computed(() => {
  const panels: Panel[] = section.value?.panels || []
  return panels.filter(p => !p.parent || !panels.some(other => other.key === p.parent))
})
const currentPanel = computed(() => (section.value?.panels as Panel[] | undefined)?.find(p => p.key === panel.value))
provide(editorReturnLabel, computed(() => toolPanel.value ? tools.value.find((t) => t.key === toolPanel.value)?.label || '环境'
  : section.value?.panels.find((item) => item.key === panel.value)?.label || section.value?.label || '环境'))
const systemView = computed(() => ['global', 'control', 'unit', 'sensitive', 'certificates'].find((view) => view === panel.value) as
  'global' | 'control' | 'unit' | 'sensitive' | 'certificates' | undefined)
function destination(tab: string, panel?: string) {
  const query = { ...route.query, tab, panel, mode: undefined, focus_slot: undefined, choose_resource: undefined, for_slot: undefined }
  return { path: '/environments/' + id.value, query, state: { environmentList } }
}
function overviewLink(tab: string, panel: string, filters: LocationQueryRaw = {}) {
  if (!sections.value.some(section => section.key === tab && section.panels.some(item => item.key === panel))) return
  const target = destination(tab, panel)
  return { ...target, query: { ...target.query, ...filters } }
}
function openTool(key: string) {
  if (key === 'edit') infoEditor.value?.openEditor?.()
  else void router.push(destination('tools', key))
}
async function refreshWorkspace() {
  await Promise.all([
    load(), overview.value?.reload?.(), directory.value?.reload?.(), requests.value?.reload?.(), bindings.value?.reload?.(), system.value?.reload?.(),
    applicationResources.value?.reload?.(),
  ])
}
function focusSection(event: KeyboardEvent) {
  const tabs = Array.from(
    (event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>('[role=tab]'),
  )
  const index = tabs.indexOf(event.target as HTMLButtonElement)
  if (index < 0) return
  const positions: Record<string, number> = {
    Home: 0,
    End: tabs.length - 1,
    ArrowRight: (index + 1) % tabs.length,
    ArrowLeft: (index + tabs.length - 1) % tabs.length,
  }
  const next = positions[event.key]
  if (next === undefined) return
  event.preventDefault()
  tabs[next].focus()
  tabs[next].click()
}
let loadController: AbortController | undefined
onScopeDispose(() => loadController?.abort())
async function load() {
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  const path = base.value
  error.value = ''
  loading.value = true
  try {
    const result = await api.get<Environment & LegacyFields>(path, {}, controller.signal)
    if (!controller.signal.aborted && path === base.value) {
      env.value = result
    }
  } catch (e) {
    if (!controller.signal.aborted && path === base.value) error.value = errorMessage(e, '环境加载失败')
  } finally {
    if (!controller.signal.aborted && path === base.value) loading.value = false
  }
}
watch([env, infoEditor, () => route.query.edit_env], ([loadedEnv, editor, editEnv]) => {
  if (!loadedEnv || !editor?.openEditor || editEnv !== '1' || !session.global('environment.config')) return
  editor.openEditor()
  const { edit_env: _, ...rest } = route.query
  void router.replace({ query: rest })
})
// Narrow screens scroll the panel strip; keep the current panel's tab in view after navigation.
const configRange = computed(() => panel.value === 'common' ? 'common' : panel.value === 'unit' || panel.value === 'sensitive' && route.query.unit_id ? 'unit'
  : route.query.scope_view === 'all' ? 'all' : 'local')
function changeRange(range: string) {
  const next = range === 'common' ? 'common' : range === 'unit' ? 'unit' : 'global'
  const target = destination('config', next)
  void router.push({ ...target, query: { ...target.query, unit_id: range === 'unit' ? route.query.unit_id : undefined, scope_view: range === 'all' ? 'all' : undefined } })
}
const panelNav = ref<HTMLElement>()
watch([panel, panelNav], () => {
  panelNav.value?.querySelector<HTMLElement>('[aria-current]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
}, { flush: 'post' })
watch(
  id,
  () => {
    env.value = null
    review.value = null
    void load()
  },
  { immediate: true },
)
const presetChoices = ref<LegacyFields[]>([]),
  presetChoice = ref<number>(),
  presetDiff = ref<LegacyFields>(),
  presetOpen = ref(false),
  presetError = ref('')
const upgrade = ref<LegacyFields>(),
  governanceBusy = ref(false)
async function choosePreset() {
  if (governanceBusy.value) return
  governanceBusy.value = true
  error.value = ''
  presetError.value = ''
  try {
    const items: LegacyFields[] = []
    let total = 1
    while (items.length < total) {
      const page = await api.get<LegacyFields>('/api/presets', { limit: 100, offset: items.length })
      if (!page.items.length) break
      items.push(...page.items)
      total = page.total
    }
    presetChoices.value = items
    presetChoice.value = env.value?.preset_id || undefined
    presetDiff.value = undefined
    presetOpen.value = true
  } catch (e) {
    error.value = errorMessage(e, '加载预置列表失败')
  } finally {
    governanceBusy.value = false
  }
}
async function applyTemplate() {
  const preset = presetChoices.value.find((p) => p.id === presetChoice.value)
  if (!preset || governanceBusy.value) return
  governanceBusy.value = true
  presetError.value = ''
  try {
    const body = { preset_id: preset.id, preset_version: preset.version }
    if (!presetDiff.value) {
      presetDiff.value = await api.post<LegacyFields>(base.value + '/apply-preset/preview', body)
      return
    }
    await api.post(base.value + '/apply-preset', { ...body, checksum: presetDiff.value.checksum })
    presetOpen.value = false
    workspace.invalidate()
    await load()
    ElMessage.success('环境预置已应用')
  } catch (e) {
    presetError.value = errorMessage(e, '套用环境预置失败')
    presetDiff.value = undefined
  } finally {
    governanceBusy.value = false
  }
}
async function inspectDirectory() {
  if (governanceBusy.value) return
  governanceBusy.value = true
  error.value = ''
  try {
    upgrade.value = await api.get<LegacyFields>(base.value + '/catalog-upgrade')
  } catch (e) {
    error.value = errorMessage(e, '检查目录更新失败')
  } finally {
    governanceBusy.value = false
  }
}
async function applyDirectory() {
  if (!upgrade.value || governanceBusy.value) return
  governanceBusy.value = true
  error.value = ''
  try {
    await api.post(base.value + '/catalog-upgrade', { checksum: upgrade.value.checksum })
    workspace.invalidate()
    upgrade.value = await api.get<LegacyFields>(base.value + '/catalog-upgrade')
    await load()
    ElMessage.success('目录更新已应用')
  } catch (e) {
    error.value = errorMessage(e, '应用目录更新失败')
  } finally {
    governanceBusy.value = false
  }
}
async function retryIsolation() {
  if (governanceBusy.value) return
  governanceBusy.value = true
  error.value = ''
  try {
    await api.post(base.value + '/isolation/retry')
    await load()
    ElMessage.success('迁移校验已刷新')
  } catch (e) {
    error.value = errorMessage(e, '重新校验迁移失败')
  } finally {
    governanceBusy.value = false
  }
}
async function migration() {
  if (governanceBusy.value) return
  governanceBusy.value = true
  error.value = ''
  try {
    review.value = await api.get<LegacyFields>(base.value + '/migration-review')
  } catch (e) {
    error.value = errorMessage(e, '配置迁移检查失败')
  } finally {
    governanceBusy.value = false
  }
}
async function confirmMigration() {
  if (!review.value || governanceBusy.value || !(await confirmAction('确认采用环境管控优先规则？'))) return
  governanceBusy.value = true
  error.value = ''
  try {
    await api.post(base.value + '/migration-review/confirm', { checksum: review.value.checksum })
    review.value = null
    workspace.invalidate()
    await load()
    ElMessage.success('已采用新配置规则')
  } catch (e) {
    error.value = errorMessage(e, '确认迁移规则失败')
  } finally {
    governanceBusy.value = false
  }
}
function namespacesUpdated() {
  workspace.invalidate()
  void load()
}
</script>
<template>
  <div class="stack environment-workspace" :class="{ 'collection-page': !env }" v-loading="loading && !env">
    <PageHeader title="环境详情" :object-heading="!!env"
      :refresh="!env || !['resources', 'sets'].includes(panel || '') ? refreshWorkspace : undefined" />
    <el-alert v-if="error" type="error" show-icon :title="error" :closable="false"
      ><el-button link @click="load">重试</el-button></el-alert
    >
    <template v-if="env">
      <div class="hi-card environment-header">
        <div class="env-identity">
          <RouterLink :to="environmentList" class="env-back" aria-label="返回环境管理" title="返回环境管理">
            <el-icon :size="18"><ArrowLeft /></el-icon>
          </RouterLink>
          <div class="env-caption">
            <div class="env-title">
              <h1 :title="env.name + ' · ' + env.code">{{ env.name }}</h1>
              <EnvironmentInfoEditor v-if="session.global('environment.config')" ref="infoEditor" :environment="env" @saved="workspace.invalidate(); load()" />
            </div>
            <p
              :title="[
                platformName(env.platform),
                formatValue('tier', env.tier),
                env.arch ? String(env.arch).toUpperCase() : '',
                env.slice ? `切片 ${env.slice}` : '',
                configDeliveryLabel,
              ].filter(Boolean).join(' · ')"
            >
              <template v-if="env.code && env.code !== env.name">{{ env.code }} · </template>{{ platformName(env.platform) }} · {{ formatValue('tier', env.tier) }}
              <template v-if="env.arch"> · {{ String(env.arch).toUpperCase() }}</template>

            </p>
          </div>
          <el-dropdown v-if="tools.length" trigger="click" class="env-more" @command="openTool">
            <el-button text :type="toolPanel ? 'primary' : undefined" aria-label="更多环境操作" title="更多环境操作"><el-icon><MoreFilled /></el-icon></el-button>
            <template #dropdown><el-dropdown-menu>
              <el-dropdown-item v-for="t in tools" :key="t.key" :command="t.key">{{ t.label }}</el-dropdown-item>
            </el-dropdown-menu></template>
          </el-dropdown>
        </div>
        <div role="tablist" aria-label="环境交付主线" class="environment-steps" @keydown="focusSection">
          <button v-for="s in sections" :key="s.key" type="button" role="tab"
            :aria-label="s.label" :aria-description="s.step ? '第 ' + s.step + ' 步' : undefined" :id="'env-tab-' + s.key" aria-controls="environment-panel"
            :aria-selected="s.key === section?.key" :tabindex="s.key === (section?.key || 'overview') ? 0 : -1"
            @click="s.key !== section?.key && router.push(destination(s.key))">
            <span class="step-index" aria-hidden="true"><template v-if="s.step">{{ s.step }}</template><el-icon v-else><House /></el-icon></span>
            <span>{{ s.label }}</span>
          </button>
        </div>
      </div>
      <el-alert v-if="env.config_policy === 'review-required'" title="发布前需要核对旧环境的配置覆盖规则。" type="warning" :closable="false" />
      <section class="env-work-surface" :class="{ 'overview-surface': section?.key === 'overview' }">
        <div v-if="toolPanel" class="panel-strip">
          <nav class="panel-nav" aria-label="环境工具">
            <RouterLink v-for="t in tools" :key="t.key" :to="destination('tools', t.key)" :aria-current="t.key === toolPanel ? 'page' : undefined">{{ t.label }}</RouterLink>
          </nav>
          <RouterLink v-if="toolPanel === 'cce-baseline' && overviewLink('infra','baseline')" :to="destination('infra','baseline')" class="tool-close">返回资源清单</RouterLink>
          <RouterLink v-else :to="destination('overview')" class="tool-close">返回交付概览</RouterLink>
        </div>
        <div v-else-if="section && (visiblePanels.length > 1 || currentPanel?.parent)" class="panel-strip">
          <nav ref="panelNav" class="panel-nav" :aria-label="section.label + '内容'">
            <RouterLink v-for="p in visiblePanels" :key="p.key" :to="destination(section.key, p.key)"
              :aria-current="p.key === panel ? 'page' : p.key === currentPanel?.parent ? 'location' : undefined">{{ p.label }}</RouterLink>
          </nav>
        </div>
        <div role="tabpanel" id="environment-panel" :data-step="section?.key || 'tools'" :aria-labelledby="'env-tab-' + (section?.key || 'overview')" class="stack environment-panel">
        <div v-if="section?.key === 'config' && panel !== 'inputs' && panel !== 'governance'" class="config-scope">
          <div class="config-range" role="group" aria-label="配置范围">
            <button type="button" :aria-pressed="configRange === 'local' || configRange === 'all'" @click="changeRange('local')">本环境</button>
            <button type="button" :aria-pressed="configRange === 'common'" @click="changeRange('common')">公共默认值</button>
            <button type="button" :aria-pressed="configRange === 'unit'" @click="changeRange('unit')">部署单元</button>
          </div>
          <el-checkbox v-if="panel === 'global'" :model-value="configRange === 'all'" @update:model-value="changeRange($event ? 'all' : 'local')">包含继承值</el-checkbox>
          <label v-if="configRange !== 'common'">筛选<select :value="panel" aria-label="筛选配置项"
            @change="router.push(destination('config', ($event.target as HTMLSelectElement).value))">
            <option :value="configRange === 'unit' ? 'unit' : 'global'">普通配置</option><option v-if="configRange !== 'unit'" value="control">已锁定</option><option value="sensitive">敏感项</option>
          </select></label>
          <RouterLink :to="destination('config','governance')">废弃与引用</RouterLink>
        </div>
        <RouterLink v-if="panel === 'templates' && profiles" :to="destination('units','architecture')">维护资源绑定的架构字段</RouterLink>
        <EnvironmentOverview v-if="section?.key === 'overview'" :key="id" ref="overview" :environment-id="id" :panel-link="overviewLink" />
        <EnvironmentNamespaces v-else-if="panel === 'namespaces'" :environment="env" @updated="namespacesUpdated" />
        <EnvironmentBaseline v-else-if="panel === 'baseline'" :key="id" ref="requests" :environment-id="id" :namespaces="env.namespaces" @saved="load" />
        <Resources v-else-if="panel === 'resources'" :environment-id="id" />
        <EnvironmentPreparations v-else-if="panel === 'preparations'" :key="id" :environment="env" @updated="load" />
        <EnvironmentRequest v-else-if="panel === 'request'" :key="id + '/parameters'" ref="requests" :environment-id="id" @saved="load" />
        <EnvironmentUnits v-else-if="panel === 'units'" :key="id" ref="bindings" :environment-id="id" />
        <EnvironmentApplicationResources v-else-if="panel === 'templates'" :key="id" ref="applicationResources" :environment-id="id" />
        <EnvironmentSystemConfig v-else-if="systemView" :key="id" ref="system" :environment-id="id" :view="systemView" :local-only="systemView === 'global' && configRange === 'local' && !route.query.artifact_key" />
        <EnvironmentCatalog ref="directory" v-else-if="panel === 'architecture'" :environment-id="id" fixed-category="architecture" />
        <EnvironmentRenderConfig v-else-if="panel === 'common' || panel === 'inputs'" :key="id + '/' + panel" ref="system" :environment-id="id" :view="panel" />
        <EnvironmentConfigGovernance v-else-if="panel === 'governance'" :key="id" :environment-id="id" />
        <EnvironmentReleases v-else-if="panel === 'releases'" :key="id" :environment-id="id" />
        <CCEBaselinePanel v-else-if="panel === 'cce-baseline'" :key="id" :environment-id="id" @applied="workspace.invalidate(); refreshWorkspace()" />
        <Configurations v-else-if="panel === 'sets'" :environment-id="id" />
        <template v-if="panel === 'sources' || systemView === 'global' && env.config_policy === 'review-required'">
          <section v-if="session.global('environment.config')" class="hi-card">
            <div class="panel-heading">
              <div class="record-title">
                <h3>配置迁移</h3>
                <span class="muted">环境目录 v{{ env.catalog_version }} · {{ env.isolation_status === 'ready' ? '独立配置' : env.isolation_message || '等待迁移' }}</span>
              </div>
              <div class="table-actions">
                <el-button :loading="governanceBusy" @click="choosePreset">套用环境预置</el-button>
                <el-button :loading="governanceBusy" @click="inspectDirectory">检查目录更新</el-button>
                <el-button v-if="env.isolation_status === 'review'" :loading="governanceBusy" @click="retryIsolation">重新校验迁移</el-button>
                <el-button :loading="governanceBusy" @click="migration">配置迁移检查</el-button>
              </div>
            </div>
            <div v-if="upgrade">
              <p>
                v{{ upgrade.from }} → v{{ upgrade.to }} · 新增 {{ upgrade.added.length }} 项 · 定义更新
                {{ upgrade.updated.length }} 项
              </p>
              <p v-if="upgrade.added.length || upgrade.updated.length">
                {{ [...upgrade.added, ...upgrade.updated].join('、') }}
              </p>
              <el-button
                v-if="
                  session.global('environment.config') &&
                  (upgrade.from !== upgrade.to || upgrade.added.length || upgrade.updated.length)
                "
                :loading="governanceBusy"
                @click="applyDirectory"
                >应用目录更新</el-button
              >
            </div>
            <!-- @vue-generic {LegacyFields} -->
            <DataTable
              :endpoint="base + '/inherited-copies'"
              title="已复制到本环境的配置"
              :actions="false"
              :columns="[
                { field: 'family', title: '类型' },
                { field: 'source_id', title: '来源编号' },
                { field: 'name', title: '名称' },
                { field: 'version', title: '来源版本' },
              ]"
              ><template #cell-family="{ row }">{{
                row.family === 'parameters' ? '结构参数' : '应用配置'
              }}</template></DataTable
            >
            <template v-if="review">
              <p>
                {{ review.changes?.length }} 个服务来源变化，{{ review.unresolved_locks?.length }}
                个锁定项待处理。
              </p>
              <pre class="code">{{ JSON.stringify(review.changes, null, 2) }}</pre>
              <el-button
                v-if="env.config_policy === 'review-required'"
                :disabled="review.unresolved_locks.length > 0"
                @click="confirmMigration"
                >确认采用新规则</el-button
              >
            </template>
          </section>
        </template>
      </div>
      </section>
    </template>
    <EditorDialog v-model="presetOpen" title="套用环境预置" :size="presetDiff ? 'medium' : 'small'" :confirm-text="presetDiff ? '应用差异' : '预览差异'"
      :confirm-disabled="!presetChoice" :busy="governanceBusy" :error="presetError" @save="applyTemplate">
      <el-select
        v-model="presetChoice"
        aria-label="环境预置"
        filterable
        placeholder="选择预置"
        @change="presetDiff = undefined; presetError = ''"
        ><el-option v-for="p in presetChoices" :key="p.id" :value="p.id" :label="p.name + ' · v' + p.version"
      /></el-select>
      <div v-if="presetDiff">
        <p>目标版本 v{{ presetDiff.to }} · 配置差异 {{ presetDiff.changes.length }} 项</p>
        <ul>
          <li v-for="r in presetDiff.changes" :key="r.set + '/' + r.key">
            {{ r.set }} / {{ r.key }} · {{ formatValue('action', r.action) }}
          </li>
        </ul>
        <p>
          资源要求 {{ presetDiff.previous_resources.length }} → {{ presetDiff.required_resources.length }} 项
        </p>
      </div>
    </EditorDialog>
  </div>
</template>
