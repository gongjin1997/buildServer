<script setup lang="ts">
import { computed, defineAsyncComponent, onScopeDispose, provide, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowDown, ArrowLeft, SetUp } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import { useSession } from '@/stores/session'
import { useWorkspaceStore } from '@/stores/workspace'
import { editorReturnLabel } from '@/composables/useEditorPages'
import EditorDialog from '@/components/EditorDialog.vue'
import { environmentIdentityKey } from '@/composables/environmentIdentity'
import { confirmAction } from '@/composables/workflow'
import { configDeliveryProfileLabel, configDeliveryProfileShortLabel, platformName } from '@/domain/environment'
import { errorMessage, formatValue } from '@/domain/format'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'

const EnvironmentInfoEditor = defineAsyncComponent(() => import('@/components/EnvironmentInfoEditor.vue'))
const EnvironmentCatalog = defineAsyncComponent(() => import('@/components/EnvironmentCatalog.vue'))
const EnvironmentRequest = defineAsyncComponent(() => import('@/components/EnvironmentRequest.vue'))
const EnvironmentNamespaces = defineAsyncComponent(() => import('@/components/EnvironmentNamespaces.vue'))
const EnvironmentReleases = defineAsyncComponent(() => import('@/components/EnvironmentReleases.vue'))
const EnvironmentPreparations = defineAsyncComponent(() => import('@/components/EnvironmentPreparations.vue'))
const EnvironmentApplicationResources = defineAsyncComponent(() => import('@/components/EnvironmentApplicationResources.vue'))
const EnvironmentBindings = defineAsyncComponent(() => import('@/components/EnvironmentBindings.vue'))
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
const env = ref<Row | null>(null),
  error = ref(''),
  loading = ref(false),
  review = ref<Row | null>(null)
provide(environmentIdentityKey, computed(() => env.value ? { name: env.value.name, code: env.value.code } : undefined))
const infoEditor = ref<{ openEditor?: () => void }>()
const directory = ref<{ reload?: () => Promise<unknown> }>()
const sourceList = router.options.history.state?.environmentList
const environmentList = typeof sourceList === 'string' && /^\/environments(?:\?|$)/.test(sourceList) ? sourceList : '/environments'
const bindings = ref<{ reload?: () => Promise<unknown> }>()
const system = ref<{ reload?: () => Promise<unknown> }>()
const requests = ref<{ reload?: () => Promise<unknown> }>()
const applicationResources = ref<{ reload?: () => Promise<unknown> }>()
const profiles = computed(() => session.can('environment.config', 'config.manage', 'namespace.view', 'service.config'))
const canPublish = computed(() => session.user?.deploy_enabled && session.can('deploy.view', 'environment.config'))
const canViewUnits = computed(() => session.can('namespace.view', 'app.view', 'service.create', 'service.config'))
const sections = computed(() =>
  [
    {
      key: 'resources',
      label: '资源申请',
      panels: [
        { key: 'request', label: '申请参数', show: session.can('environment.config', 'resource.view', 'namespace.view') },
        { key: 'catalog', label: '资源管理', show: session.can('resource.view', 'resource.manage') },
        { key: 'slots', label: '预制资源', show: session.can('environment.config', 'resource.view', 'namespace.view') },
        { key: 'namespaces', label: '命名空间分配', show: session.can('namespace.view', 'environment.config', 'project.manage') },
      ],
    },
    {
      key: 'bindings',
      label: '资源绑定',
      panels: [
        { key: 'applications', label: '应用与部署单元', show: canViewUnits.value },
      ],
    },
    {
      key: 'system',
      label: '系统配置',
      panels: [
        { key: 'global', label: '全局配置', show: profiles.value },
        { key: 'control', label: '控制配置（锁定）', show: profiles.value },
        { key: 'unit', label: '部署单元配置', show: profiles.value },
        { key: 'sensitive', label: '敏感配置', show: profiles.value },
        { key: 'certificates', label: '证书配置', show: session.can('certificate.view') },
      ],
    },
    {
      key: 'application-resources',
      label: '应用资源',
      panels: [
        { key: 'preparations', label: '环境准备', show: session.can('namespace.view', 'environment.config') },
        { key: 'manifests', label: '对象预览', show: canViewUnits.value },
        { key: 'templates', label: '应用模板', show: canViewUnits.value || profiles.value },
        { key: 'releases', label: '发布影响', show: canPublish.value },
      ],
    },
  ]
    .map((s) => ({ ...s, panels: s.panels.filter((p) => p.show) }))
    .filter((s) => s.panels.length || s.key === 'system' && session.global('platform.admin')),
)
const section = computed(() => sections.value.find((s) => s.key === route.query.tab) || sections.value[0])
const panel = computed(() => {
  const value = route.query.panel
  if (section.value?.key === 'system') {
    if (session.global('platform.admin') && (value === 'cce-baseline' || !section.value.panels.length)) return 'cce-baseline'
    if (['sets', 'directory', 'sources', 'governance'].includes(String(value)) && profiles.value) return String(value)
  }
  return section.value?.panels.find((p) => p.key === value)?.key || section.value?.panels[0]?.key
})
const sectionIndex = computed(() => sections.value.findIndex((item) => item.key === section.value?.key))
provide(editorReturnLabel, computed(() => section.value?.panels.find((item) => item.key === panel.value)?.label || section.value?.label || '环境配置'))
const systemView = computed(() => ['global', 'control', 'unit', 'sensitive', 'certificates'].find((view) => view === panel.value) as
  'global' | 'control' | 'unit' | 'sensitive' | 'certificates' | undefined)
function destination(tab: string, panel?: string) {
  const query = { ...route.query, tab, panel, mode: undefined }
  return { path: '/environments/' + id.value, query, state: { environmentList } }
}
async function refreshWorkspace() {
  await Promise.all([
    load(), directory.value?.reload?.(), requests.value?.reload?.(), bindings.value?.reload?.(), system.value?.reload?.(),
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
    const result = await api.get(path, {}, controller.signal)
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
const panelNav = ref<HTMLElement>()
watch([panel, panelNav], () => {
  panelNav.value?.querySelector<HTMLElement>('[aria-current=page]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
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
const presetChoices = ref<Row[]>([]),
  presetChoice = ref<number>(),
  presetDiff = ref<Row>(),
  presetOpen = ref(false),
  presetError = ref('')
const upgrade = ref<Row>(),
  governanceBusy = ref(false)
async function choosePreset() {
  if (governanceBusy.value) return
  governanceBusy.value = true
  error.value = ''
  presetError.value = ''
  try {
    const items: Row[] = []
    let total = 1
    while (items.length < total) {
      const page = await api.get('/api/presets', { limit: 100, offset: items.length })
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
      presetDiff.value = await api.post(base.value + '/apply-preset/preview', body)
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
    upgrade.value = await api.get(base.value + '/catalog-upgrade')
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
    upgrade.value = await api.get(base.value + '/catalog-upgrade')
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
    review.value = await api.get(base.value + '/migration-review')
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
    <PageHeader title="部署配置" :object-heading="!!env"
      :refresh="!env || !['catalog','sets'].includes(panel || '') ? refreshWorkspace : undefined" />
    <el-alert v-if="error" type="error" show-icon :title="error" :closable="false"
      ><el-button link @click="load">重试</el-button></el-alert
    >
    <template v-if="env">
      <div class="hi-card environment-header">
        <div class="env-identity">
          <RouterLink :to="environmentList" class="env-back" aria-label="返回环境列表" title="返回环境列表">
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
                env.config_delivery_profile ? configDeliveryProfileLabel(env.config_delivery_profile) : '',
              ].filter(Boolean).join(' · ')"
            >
              {{ platformName(env.platform) }} · {{ formatValue('tier', env.tier) }}
              <template v-if="env.arch"> · {{ String(env.arch).toUpperCase() }}</template>
              <template v-if="env.config_delivery_profile && env.config_delivery_profile !== 'swr-spring-secret'"> · {{ configDeliveryProfileShortLabel(env.config_delivery_profile) }}</template>
            </p>
          </div>
        </div>
        <div v-if="section" role="tablist" aria-label="环境工作流程" class="environment-steps" @keydown="focusSection">
          <button v-for="(s, index) in sections" :key="s.key" type="button" role="tab"
            :aria-label="s.label" :id="'env-tab-' + s.key" aria-controls="environment-panel"
            :aria-selected="s.key === section.key" :tabindex="s.key === section.key ? 0 : -1"
            @click="s.key !== section.key && router.push(destination(s.key))">
            <span class="step-index" aria-hidden="true">{{ index + 1 }}</span>
            <span class="step-name">{{ s.label }}</span>
          </button>
        </div>
      </div>
      <el-alert v-if="env.config_policy === 'review-required'" title="发布前需要核对旧环境的配置覆盖规则。" type="warning" :closable="false" />
      <section v-if="section" class="env-work-surface">
        <div v-if="section.panels.length > 1 || section.key === 'system' && (profiles || session.global('platform.admin'))" class="panel-strip">
          <nav ref="panelNav" class="panel-nav" :aria-label="section.label + '内容'">
            <RouterLink v-for="p in section.panels" :key="p.key" :to="destination(section.key, p.key)"
              :aria-current="p.key === panel ? 'page' : undefined">{{ p.label }}</RouterLink>
          </nav>
          <el-dropdown v-if="section.key === 'system' && (profiles || session.global('platform.admin'))" trigger="click" @command="router.push(destination('system', $event))">
            <el-button text :type="['sets', 'directory', 'sources', 'governance', 'cce-baseline'].includes(panel || '') ? 'primary' : undefined" class="config-tools" aria-label="配置工具" title="配置工具"><el-icon class="config-tools-symbol"><SetUp /></el-icon><span>配置工具</span><el-icon class="config-tools-arrow"><ArrowDown /></el-icon></el-button>
            <template #dropdown><el-dropdown-menu>
              <el-dropdown-item v-if="profiles" command="governance">配置废弃与反查</el-dropdown-item>
              <el-dropdown-item v-if="session.global('environment.config')" command="sources">预置升级与迁移</el-dropdown-item>
              <el-dropdown-item v-if="session.global('platform.admin')" command="cce-baseline">CCE / XAC 铺底</el-dropdown-item>
              <el-dropdown-item v-if="profiles" divided command="directory">完整配置目录（总览）</el-dropdown-item>
              <el-dropdown-item v-if="profiles" command="sets">配置集与文件（兼容）</el-dropdown-item>
            </el-dropdown-menu></template>
          </el-dropdown>
        </div>
        <div role="tabpanel" id="environment-panel" :data-step="section.key" :aria-labelledby="'env-tab-' + section.key" class="stack environment-panel">
        <EnvironmentBindings v-if="section.key === 'bindings'" :key="id" ref="bindings" :environment-id="id" />
        <EnvironmentRequest v-else-if="panel === 'request'" :key="id + '/parameters'" ref="requests" :environment-id="id" @saved="load" />
        <Resources v-else-if="panel === 'catalog'" :environment-id="id" />
        <EnvironmentRequest v-else-if="panel === 'slots'" :key="id + '/resources'" ref="requests" :environment-id="id" mode="resources" @saved="load" />
        <EnvironmentNamespaces
          v-else-if="panel === 'namespaces'"
          :environment="env"
          @updated="namespacesUpdated"
        />
        <EnvironmentSystemConfig v-else-if="systemView" :key="id" ref="system" :environment-id="id" :view="systemView" />
        <EnvironmentConfigGovernance v-else-if="panel === 'governance' && profiles" :key="id" :environment-id="id" />
        <CCEBaselinePanel v-else-if="panel === 'cce-baseline' && session.global('platform.admin')" :key="id" :environment-id="id" @applied="workspace.invalidate(); refreshWorkspace()" />
        <EnvironmentPreparations v-else-if="panel === 'preparations'" :key="id" :environment="env" @updated="load" />
        <EnvironmentApplicationResources v-else-if="panel === 'manifests' || panel === 'templates'" :key="id" ref="applicationResources"
          :environment-id="id" :view="panel" />
        <EnvironmentReleases v-else-if="panel === 'releases'" :key="id" :environment-id="id" />
        <EnvironmentCatalog ref="directory" v-else-if="panel === 'directory'" :environment-id="id" />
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
        <footer v-if="sections.length > 1" class="step-travel" aria-label="部署步骤导航">
          <RouterLink v-if="sections[sectionIndex - 1]" :to="destination(sections[sectionIndex - 1]!.key)" class="el-button">上一步</RouterLink>
          <RouterLink v-if="sections[sectionIndex + 1]" :to="destination(sections[sectionIndex + 1]!.key)" class="el-button el-button--primary">下一步</RouterLink>
        </footer>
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
