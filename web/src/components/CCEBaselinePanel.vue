<script setup lang="ts">
import { computed, onScopeDispose, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Upload } from '@element-plus/icons-vue'
import { api, ApiError } from '@/api/http'
import { errorMessage, formatValue } from '@/domain/format'
import ListPager from './ListPager.vue'

interface Plan {
  cluster_name: string
  tier: string
  collected_at: string
  source_digest: string
  namespaces: string[]
  applications: { key: string; project_key: string; name: string; display_name: string; organization: string; repository: string }[]
  resources: { key: string; name: string; type: string; attributes: Record<string, unknown> }[]
  units: {
    key: string; name: string; namespace: string; app_key: string; kind: string; uid: string
    image: string; container: string; secret_refs: string[]; certificate_refs: string[]; observed: Record<string, unknown>
  }[]
  fields: {
    key: string; category: string; kind: string; scope: string; app_key: string; unit: string; namespace: string
    source: string; value: string | null; secret: boolean; pending: boolean; reason: string
  }[]
  warnings: string[]
  counts: Record<string, number>
}
interface HealthIssue {
  severity: string
  code: string
  target: string
  message: string
  suggestion: string
}
interface MiddlewareCandidate {
  key: string
  type: string
  name: string
  endpoint: string
  source: string
}
interface Baseline {
  id: number
  source_digest: string
  created_at: string
  plan: Plan
  result: {
    counts: Record<string, number>
    ids?: object
    health_issues?: HealthIssue[]
    discovered_middleware?: MiddlewareCandidate[]
    elb_conflicts?: string[]
  }
}
interface BaselineInput {
  snapshot: Record<string, unknown>
  display_names: string
  repository_aliases?: Record<string, string>
  project_names?: Record<string, string>
}
interface Preview {
  plan: Plan
  actions: { type: string; key: string; name: string; action: string; reason: string }[]
  counts: Record<string, number>
  preview_token: string
  already_applied: boolean
  health_issues?: HealthIssue[]
  discovered_middleware?: MiddlewareCandidate[]
  elb_conflicts?: string[]
}

const props = defineProps<{ environmentId: number }>()
const emit = defineEmits<{ applied: [] }>()
const base = computed(() => '/api/environments/' + props.environmentId + '/cce-baseline')
const baseline = shallowRef<Baseline | null>(null)
const loaded = shallowRef(false), loading = shallowRef(false), loadError = shallowRef('')
const snapshot = shallowRef<Record<string, unknown>>()
const filename = shallowRef(''), reading = shallowRef(false), fileError = shallowRef('')
const snapshotInput = useTemplateRef<HTMLInputElement>('snapshotInput')
const displayNames = shallowRef(''), aliasesText = shallowRef(''), projectNamesText = shallowRef(''), error = shallowRef('')
const existingSection = useTemplateRef<HTMLElement>('existingSection')
// Keep the exact input approved by this preview; never reconstruct it at apply time.
const preview = shallowRef<{ result: Preview; input: BaselineInput }>()
const busy = shallowRef<'preview' | 'apply'>()
let loadController: AbortController | undefined
let operationController: AbortController | undefined
let fileGeneration = 0

const query = shallowRef(''), fieldState = shallowRef(''), fieldScope = shallowRef('')
const appPage = shallowRef(1), appSize = shallowRef(20)
const unitPage = shallowRef(1), unitSize = shallowRef(20)
const fieldPage = shallowRef(1), fieldSize = shallowRef(20)
const plan = computed(() => baseline.value?.plan)
const appNames = computed(() => new Map((plan.value?.applications || []).map(app => [app.key, app.display_name || app.name])))
const keyword = computed(() => query.value.trim().toLocaleLowerCase())
function matches(values: string[]) { return !keyword.value || values.join(' ').toLocaleLowerCase().includes(keyword.value) }
const applications = computed(() => (plan.value?.applications || []).filter(app =>
  matches([app.key, app.name, app.display_name, app.project_key, app.organization, app.repository])))
const units = computed(() => (plan.value?.units || []).filter(unit =>
  matches([unit.name, unit.namespace, unit.kind, unit.container, unit.image, appNames.value.get(unit.app_key) || unit.app_key])))
const fields = computed(() => (plan.value?.fields || []).filter(field =>
  (!fieldState.value || (fieldState.value === 'pending' ? field.pending : !field.pending))
  && (!fieldScope.value || field.scope === fieldScope.value)
  && matches([field.key, field.category, field.kind, field.scope, field.namespace, field.unit, field.source, field.app_key])))
const scopes = computed(() => [...new Set((plan.value?.fields || []).map(field => field.scope))])
const visibleApps = computed(() => applications.value.slice((appPage.value - 1) * appSize.value, appPage.value * appSize.value))
const visibleUnits = computed(() => units.value.slice((unitPage.value - 1) * unitSize.value, unitPage.value * unitSize.value))
const visibleFields = computed(() => fields.value.slice((fieldPage.value - 1) * fieldSize.value, fieldPage.value * fieldSize.value))
const visibleActions = computed(() => (preview.value?.result.actions || []).slice(0, 30))
const actionCounts = computed(() => ['create', 'update', 'keep', 'pending'].map(action => ({
  action, count: preview.value?.result.counts[action]
    ?? preview.value?.result.actions.filter(item => item.action === action).length ?? 0,
})))
const canPreview = computed(() => !!snapshot.value && !reading.value && !busy.value)
const canApply = computed(() => !!preview.value?.result.preview_token && !preview.value.result.already_applied && !busy.value)
const labels: Record<string, string> = {
  create: '新增', keep: '保留', pending: '待处理', update: '更新',
  applications: '应用', projects: '项目', namespaces: '命名空间', resources: '资源', units: '工作负载',
  fields: '字段', pending_fields: '待配置字段', secret_fields: '敏感字段',
  environment: '环境', application: '应用', namespace: '命名空间', unit: '工作负载', global: '全局',
  project: '项目', resource: '资源', field: '字段', artifact_draft: '应用配置制品草稿',
}
const severityNames: Record<string, string> = { critical: '严重', warning: '警告', info: '提示' }
const severityText = (value: string) => severityNames[value] || value
const middlewareNames: Record<string, string> = {
  gauss_db: 'GaussDB 数据库', redis: 'Redis 缓存', etcd: 'etcd 集群', mqs: 'MQS (RocketMQ)', kafka: 'Kafka',
  obs: 'OBS 对象存储', iam_endpoint: 'IAM 鉴权端点', config_center: '配置中心',
}
const middlewareText = (value: string) => middlewareNames[value] || value
function label(key: string): string {
  const parts = /^(.*)_(create|update|keep|pending)$/.exec(key)
  return labels[key] || (parts ? `${labels[parts[1]] || parts[1]} · ${labels[parts[2]]}` : key)
}

function resetPages() { appPage.value = 1; unitPage.value = 1; fieldPage.value = 1 }
watch([query, baseline], resetPages)
watch([fieldScope, fieldState], () => { fieldPage.value = 1 })

function invalidatePreview() {
  operationController?.abort()
  operationController = undefined
  preview.value = undefined
  busy.value = undefined
  error.value = ''
}
watch([displayNames, aliasesText, projectNamesText], invalidatePreview, { flush: 'sync' })

async function loadBaseline() {
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  loading.value = true
  loadError.value = ''
  try {
    const result = await api.get<{ baseline: Baseline | null }>(base.value, {}, controller.signal)
    if (controller.signal.aborted || loadController !== controller) return
    baseline.value = result.baseline
    loaded.value = true
  } catch (reason) {
    if (!controller.signal.aborted && loadController === controller) loadError.value = errorMessage(reason, '基线加载失败')
  } finally {
    if (loadController === controller) loading.value = false
  }
}

watch(base, () => {
  fileGeneration++
  invalidatePreview()
  snapshot.value = undefined
  filename.value = ''
  reading.value = false
  fileError.value = ''
  displayNames.value = ''
  aliasesText.value = ''
  projectNamesText.value = ''
  baseline.value = null
  loaded.value = false
  query.value = ''; fieldState.value = ''; fieldScope.value = ''
  resetPages()
  void loadBaseline()
}, { immediate: true, flush: 'sync' })
onScopeDispose(() => {
  fileGeneration++
  loadController?.abort()
  operationController?.abort()
})

async function chooseFile(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  const generation = ++fileGeneration
  invalidatePreview()
  snapshot.value = undefined
  filename.value = ''
  fileError.value = ''
  reading.value = false
  if (!files.length) return
  const file = files[0]
  if (files.length !== 1 || !/\.json$/i.test(file.name) || !file.size || file.size > 4 * 1024 * 1024) {
    fileError.value = '请选择 1 个非空 JSON 文件，大小不超过 4 MiB。'
    return
  }
  reading.value = true
  try {
    const text = await file.text()
    if (generation !== fileGeneration) return
    let parsed: unknown
    try { parsed = JSON.parse(text.replace(/^\uFEFF/, '')) }
    catch {
      // SyntaxError messages may quote snapshot contents, including secrets.
      fileError.value = 'JSON 格式错误，请检查文件后重新上传。'
      return
    }
    if (!isObject(parsed)) {
      fileError.value = '快照必须是 JSON 对象，不能是数组、空值或普通文本。'
      return
    }
    if (parsed.format === 'swr-cce-baseline-input-v1') {
      try {
        if (!isObject(parsed.snapshot)) throw new Error('现场包中的 snapshot 必须是 JSON 对象。')
        if (parsed.display_names !== undefined && typeof parsed.display_names !== 'string') throw new Error('现场包中的 display_names 必须是文本。')
        const aliases = stringMap(parsed.repository_aliases ?? {}, '仓库别名')
        const projects = stringMap(parsed.project_names ?? {}, '项目名称')
        // Only these content fields are sent; filenames, paths and envelope metadata are excluded.
        displayNames.value = parsed.display_names as string || ''
        aliasesText.value = Object.keys(aliases).length ? JSON.stringify(aliases, null, 2) : ''
        projectNamesText.value = Object.keys(projects).length ? JSON.stringify(projects, null, 2) : ''
        snapshot.value = parsed.snapshot
      } catch (reason) { fileError.value = errorMessage(reason, '现场包格式错误'); return }
    } else snapshot.value = parsed
    filename.value = file.name
  } catch {
    if (generation === fileGeneration) fileError.value = '文件读取失败，请重新选择 JSON 文件。'
  } finally {
    if (generation === fileGeneration) reading.value = false
  }
}

function isObject(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value)
}
function stringMap(value: unknown, name: string): Record<string, string> {
  if (!isObject(value) || Object.entries(value).some(([key, item]) => !key.trim() || typeof item !== 'string')) {
    throw new Error(`${name}必须是 JSON 对象，名称和值都应为字符串。`)
  }
  return value as Record<string, string>
}
function parseMap(text: string, name: string) {
  let value: unknown
  try { value = JSON.parse(text) } catch { throw new Error(`${name} JSON 格式错误，请检查后重新预览。`) }
  return stringMap(value, name)
}
function repositoryAliases() {
  if (aliasesText.value.trim().startsWith('{')) return parseMap(aliasesText.value, '仓库别名')
  const entries: [string, string][] = []
  const seen = new Set<string>()
  for (const [index, raw] of aliasesText.value.split(/\r?\n/).entries()) {
    if (!raw.trim()) continue
    const split = raw.indexOf('=')
    const key = raw.slice(0, split).trim(), value = raw.slice(split + 1).trim()
    if (split < 1 || !key || !value || seen.has(key)) throw new Error(`仓库别名第 ${index + 1} 行格式错误或仓库重复，请使用 repo=app。`)
    entries.push([key, value]); seen.add(key)
  }
  return entries.length ? Object.fromEntries(entries) : undefined
}

async function previewBaseline() {
  if (!canPreview.value || !snapshot.value) return
  invalidatePreview()
  let input: BaselineInput
  try {
    const aliases = repositoryAliases()
    const projects = projectNamesText.value.trim() ? parseMap(projectNamesText.value, '项目名称') : undefined
    input = {
      snapshot: snapshot.value, display_names: displayNames.value,
      ...(aliases && { repository_aliases: aliases }), ...(projects && { project_names: projects }),
    }
  } catch (reason) { error.value = errorMessage(reason); return }
  const controller = new AbortController()
  operationController = controller
  busy.value = 'preview'
  try {
    const result = await api.post<Preview>(base.value + '/preview', input, undefined, controller.signal)
    if (controller.signal.aborted || operationController !== controller) return
    preview.value = { result, input }
    if (result.already_applied) void loadBaseline()
  } catch (reason) {
    if (!controller.signal.aborted && operationController === controller) error.value = errorMessage(reason, '导入预览失败')
  } finally {
    if (operationController === controller) busy.value = undefined
  }
}

async function applyBaseline() {
  const approved = preview.value
  if (!canApply.value || !approved) return
  const controller = new AbortController()
  operationController = controller
  busy.value = 'apply'
  error.value = ''
  try {
    const result = await api.post<{ id: number; counts: Record<string, number>; already_applied: boolean }>(
      base.value + '/apply', { ...approved.input, preview_token: approved.result.preview_token }, undefined, controller.signal,
    )
    if (controller.signal.aborted || operationController !== controller) return
    preview.value = undefined
    ElMessage.success(result.already_applied ? '该快照已导入，正在刷新基线。' : '离线基线已保存，快照工作负载已登记为待核验部署单元。')
    await loadBaseline()
    if (!controller.signal.aborted && operationController === controller) emit('applied')
  } catch (reason) {
    if (controller.signal.aborted || operationController !== controller) return
    if (reason instanceof ApiError && reason.status === 409
      && ['CCE_BASELINE_PLAN_CHANGED', 'CCE_BASELINE_PREVIEW_REQUIRED', 'CCE_BASELINE_PLAN_REQUIRED'].includes(reason.code)) {
      preview.value = undefined
      error.value = '导入计划已变化或预览已失效，请重新预览后确认。'
    } else error.value = errorMessage(reason, '导入失败')
  } finally {
    if (operationController === controller) busy.value = undefined
  }
}

async function showExisting() {
  const path = base.value
  await loadBaseline()
  if (path === base.value) existingSection.value?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}
// A field shared by many workloads lists every source path; show two and fold the rest.
const openSources = ref(new Set<string>())
const sourceLines = (source?: string) => (source || '').split('\n').map(line => line.trim()).filter(Boolean)
function toggleSources(key: string) {
  const next = new Set(openSources.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  openSources.value = next
}
</script>

<template>
  <div class="stack cce-baseline-panel">
    <section class="hi-card" aria-label="导入集群快照">
      <div class="panel-heading"><h2>导入集群快照</h2><span class="muted">当前环境 #{{ environmentId }}</span></div>
      <el-alert type="info" :closable="false" show-icon title="从集群快照建立离线基线，不连接集群。" />
      <form class="baseline-form" @submit.prevent="previewBaseline">
        <div class="baseline-input">
          <label for="cce-snapshot">当前环境的快照 JSON</label>
          <input id="cce-snapshot" ref="snapshotInput" type="file" hidden accept=".json,application/json" :disabled="busy === 'apply'" aria-describedby="cce-file-help" @change="chooseFile" />
          <div class="baseline-file">
            <el-button :icon="Upload" :disabled="busy === 'apply'" :loading="reading" @click="snapshotInput?.click()">{{ filename ? '重新选择' : '选择快照文件' }}</el-button>
            <span v-if="reading" role="status" class="muted">正在读取快照…</span>
            <span v-else-if="filename" class="baseline-filename" :title="filename">已选择：{{ filename }}</span>
            <span v-else class="muted">未选择文件</span>
          </div>
          <span id="cce-file-help" class="muted">支持 swr-cce-snapshot-v1 与 swr-cce-baseline-input-v1，单个文件，最大 4 MiB。</span>
          <p v-if="fileError" role="alert" class="text-danger">{{ fileError }}</p>
        </div>
        <div class="baseline-input">
          <label for="cce-display-names">应用名称对照（可选）</label>
          <el-input id="cce-display-names" v-model="displayNames" type="textarea" :rows="4" :disabled="busy === 'apply'" placeholder="粘贴 app-name.txt 的原始内容" />
        </div>
        <details>
          <summary>仓库别名与项目名称（可选）</summary>
          <div class="baseline-input">
            <label for="cce-repository-aliases">仓库别名（JSON 对象或每行 repo=app）</label>
            <el-input id="cce-repository-aliases" v-model="aliasesText" type="textarea" :rows="3" :disabled="busy === 'apply'" placeholder="repo=app" />
          </div>
          <div class="baseline-input">
            <label for="cce-project-names">项目名称（JSON 对象）</label>
            <el-input id="cce-project-names" v-model="projectNamesText" type="textarea" :rows="3" :disabled="busy === 'apply'" placeholder='{"project-key":"项目名称"}' />
          </div>
        </details>
        <p v-if="error" role="alert" class="text-danger">{{ error }}</p>
        <div><el-button native-type="submit" type="primary" :loading="busy === 'preview'" :disabled="!canPreview">预览导入</el-button></div>
      </form>
    </section>

    <section v-if="preview" class="hi-card" aria-label="导入预览">
      <div class="panel-heading"><h3>导入预览</h3><span>{{ preview.result.plan.cluster_name }} · {{ preview.result.plan.tier }}</span></div>
      <p>来源采集时间：{{ preview.result.plan.collected_at ? formatValue('collected_at', preview.result.plan.collected_at) : '未提供' }}</p>
      <p class="digest">快照摘要：{{ preview.result.plan.source_digest }}</p>
      <dl class="baseline-counts" aria-label="预览汇总">
        <div v-for="item in actionCounts" :key="item.action"><dt>{{ label(item.action) }}</dt><dd>{{ item.count }}</dd></div>
        <div><dt>快照工作负载</dt><dd>{{ preview.result.plan.units?.length || 0 }}</dd></div>
      </dl>
      <details v-if="Object.keys(preview.result.counts).length"><summary>服务端计数明细</summary>
        <dl class="baseline-counts"><div v-for="(count, key) in preview.result.counts" :key="key"><dt>{{ label(key) }}</dt><dd>{{ count }}</dd></div></dl>
      </details>
      <div v-if="preview.result.elb_conflicts?.length" class="baseline-warnings" role="status" aria-label="ELB 冲突告警">
        <h3>ELB 实例差异提醒</h3><ul><li v-for="(conflict, index) in preview.result.elb_conflicts" :key="index">{{ conflict }}</li></ul>
      </div>
      <div v-if="preview.result.health_issues?.length" class="baseline-warnings" aria-label="线上配置健康检查">
        <h3>线上配置健康诊断（{{ preview.result.health_issues.length }} 项）</h3>
        <table class="baseline-table">
          <thead><tr><th scope="col">级别 / 规则</th><th scope="col">对象</th><th scope="col">问题与建议</th></tr></thead>
          <tbody><tr v-for="(issue, index) in preview.result.health_issues.slice(0, 30)" :key="index">
            <td data-label="级别 / 规则">{{ severityText(issue.severity) }} · <code>{{ issue.code }}</code></td>
            <td data-label="对象">{{ issue.target }}</td>
            <td data-label="问题与建议">{{ issue.message }}<span v-if="issue.suggestion" class="baseline-secondary">{{ issue.suggestion }}</span></td>
          </tr></tbody>
        </table>
      </div>
      <div v-if="preview.result.discovered_middleware?.length" class="baseline-warnings" aria-label="识别到的中间件端点候选">
        <h3>识别到的中间件端点候选（{{ preview.result.discovered_middleware.length }} 项，脱敏仅展示地址）</h3>
        <table class="baseline-table">
          <thead><tr><th scope="col">类型</th><th scope="col">端点地址</th><th scope="col">来源</th></tr></thead>
          <tbody><tr v-for="mw in preview.result.discovered_middleware" :key="mw.key">
            <td data-label="类型">{{ middlewareText(mw.type) }}</td>
            <td data-label="端点地址"><code>{{ mw.endpoint }}</code></td>
            <td data-label="来源">{{ mw.source }}</td>
          </tr></tbody>
        </table>
      </div>
      <div v-if="preview.result.plan.warnings?.length" class="baseline-warnings" role="status" aria-label="预览警告">
        <h3>警告</h3><ul><li v-for="(warning, index) in preview.result.plan.warnings" :key="index">{{ warning }}</li></ul>
      </div>
      <p class="muted">共 {{ preview.result.actions?.length || 0 }} 个动作，仅展示前 30 个；确认将应用完整计划。</p>
      <table class="baseline-table" aria-label="预览动作">
        <thead><tr><th scope="col">类型 / 名称</th><th scope="col">动作</th><th scope="col">原因</th></tr></thead>
        <tbody><tr v-for="(action, index) in visibleActions" :key="index">
          <td data-label="类型 / 名称">{{ label(action.type) }} · {{ action.name || action.key }}</td>
          <td data-label="动作">{{ label(action.action) }}</td><td data-label="原因">{{ action.reason || '—' }}</td>
        </tr></tbody>
      </table>
      <div v-if="preview.result.already_applied"><p role="status">该输入已导入，无需重复确认。</p><el-button @click="showExisting">查看既有基线</el-button></div>
      <p v-else class="muted">只保存当前环境的离线基线。</p>
      <el-button v-if="!preview.result.already_applied" type="primary" :loading="busy === 'apply'" :disabled="!canApply" @click="applyBaseline">确认导入</el-button>
    </section>

    <section ref="existingSection" class="hi-card" aria-label="已导入基线">
      <div class="panel-heading"><h3>已导入基线</h3><el-button :loading="loading" :disabled="busy === 'apply'" @click="loadBaseline">刷新基线</el-button></div>
      <p v-if="loadError" role="alert" class="text-danger">{{ loadError }}</p>
      <p v-if="loading" role="status">正在加载基线…</p>
      <p v-else-if="loaded && !baseline">当前环境尚未导入 CCE / XAC 基线。</p>
      <template v-if="baseline && plan">
        <dl class="baseline-metadata">
          <div><dt>基线记录</dt><dd>#{{ baseline.id }}</dd></div>
          <div><dt>来源集群</dt><dd>{{ plan.cluster_name }} · {{ plan.tier }}</dd></div>
          <div><dt>来源采集时间</dt><dd><time :datetime="plan.collected_at">{{ plan.collected_at ? formatValue('collected_at', plan.collected_at) : '未提供' }}</time></dd></div>
          <div><dt>导入时间</dt><dd><time :datetime="baseline.created_at">{{ formatValue('created_at', baseline.created_at) }}</time></dd></div>
          <div><dt>输入身份摘要</dt><dd class="digest">{{ baseline.source_digest }}</dd></div>
          <div><dt>快照摘要</dt><dd class="digest">{{ plan.source_digest }}</dd></div>
        </dl>
        <div v-if="baseline.result?.health_issues?.length" class="baseline-warnings" aria-label="基线健康诊断">
          <h3>线上配置健康诊断（{{ baseline.result.health_issues.length }} 项）</h3>
          <ul>
            <li v-for="(issue, index) in baseline.result.health_issues.slice(0, 20)" :key="index">
              <strong>[{{ severityText(issue.severity) }}] {{ issue.code }}</strong>（{{ issue.target }}）：{{ issue.message }}
            </li>
          </ul>
        </div>
        <div v-if="baseline.result?.discovered_middleware?.length" class="baseline-warnings" aria-label="识别中间件候选">
          <h3>识别到的中间件端点候选（{{ baseline.result.discovered_middleware.length }} 项）</h3>
          <ul>
            <li v-for="mw in baseline.result.discovered_middleware" :key="mw.key">
              <strong>{{ middlewareText(mw.type) }}</strong> · <code>{{ mw.endpoint }}</code>
            </li>
          </ul>
        </div>
        <div v-if="plan.warnings?.length" class="baseline-warnings" aria-label="基线警告"><h3>警告</h3><ul><li v-for="(warning, index) in plan.warnings" :key="index">{{ warning }}</li></ul></div>
        <div class="baseline-input"><label for="cce-baseline-query">筛选基线清单</label><el-input id="cce-baseline-query" v-model="query" clearable placeholder="搜索应用、工作负载、命名空间、字段或来源" /></div>
      </template>
    </section>

    <template v-if="baseline && plan">
      <section class="hi-card" aria-label="应用清单">
        <h3>应用清单</h3>
        <table class="baseline-table" aria-label="应用清单">
          <thead><tr><th scope="col">应用</th><th scope="col">项目</th><th scope="col">组织</th><th scope="col">仓库</th></tr></thead>
          <tbody><tr v-for="app in visibleApps" :key="app.key">
            <td data-label="应用">{{ app.display_name || app.name }}<span class="baseline-secondary">{{ app.name }}</span></td>
            <td data-label="项目">{{ app.project_key }}</td><td data-label="组织">{{ app.organization || '—' }}</td><td data-label="仓库">{{ app.repository || '—' }}</td>
          </tr></tbody>
        </table>
        <p v-if="!applications.length" class="muted">没有匹配的应用。</p>
        <ListPager v-model:page="appPage" v-model:size="appSize" :total="applications.length" />
      </section>
      <section class="hi-card" aria-label="快照工作负载">
        <h3>快照工作负载</h3>
        <p class="muted">导入后登记为待核验的部署单元，在线核验后才能发布。</p>
        <table class="baseline-table" aria-label="快照工作负载">
          <thead><tr><th scope="col">工作负载</th><th scope="col">命名空间 / 应用</th><th scope="col">容器 / 镜像</th><th scope="col">基线状态</th></tr></thead>
          <tbody><tr v-for="unit in visibleUnits" :key="unit.key">
            <td data-label="工作负载">{{ unit.name }}<span class="baseline-secondary">{{ unit.kind }}</span></td>
            <td data-label="命名空间 / 应用">{{ unit.namespace }}<span class="baseline-secondary">{{ appNames.get(unit.app_key) || unit.app_key }}</span></td>
            <td data-label="容器 / 镜像">{{ unit.container || '—' }}<span class="baseline-secondary">{{ unit.image || '—' }}</span></td>
            <td data-label="基线状态">离线快照 · 待核验</td>
          </tr></tbody>
        </table>
        <p v-if="!units.length" class="muted">没有匹配的工作负载。</p>
        <ListPager v-model:page="unitPage" v-model:size="unitSize" :total="units.length" />
      </section>
      <section class="hi-card" aria-label="字段清单">
        <h3>字段作用域与配置状态</h3><p class="muted">只显示字段元数据，不含取值。</p>
        <div class="baseline-filters">
          <label>字段状态<select v-model="fieldState" aria-label="字段状态"><option value="">全部</option><option value="pending">待配置</option><option value="recorded">已记录</option></select></label>
          <label>字段作用域<select v-model="fieldScope" aria-label="字段作用域"><option value="">全部</option><option v-for="scope in scopes" :key="scope" :value="scope">{{ label(scope) }}</option></select></label>
        </div>
        <table class="baseline-table" aria-label="字段清单">
          <thead><tr><th scope="col">字段</th><th scope="col">作用域 / 对象</th><th scope="col">来源</th><th scope="col">配置状态</th></tr></thead>
          <tbody><tr v-for="(field, index) in visibleFields" :key="index">
            <td data-label="字段">{{ field.key }}<span class="baseline-secondary">{{ field.category }} · {{ field.kind }}</span></td>
            <td data-label="作用域 / 对象">{{ label(field.scope) }}<span class="baseline-secondary">{{ [field.namespace, appNames.get(field.app_key) || field.app_key, field.unit].filter(Boolean).join(' / ') || '—' }}</span></td>
            <td data-label="来源" class="baseline-sources">
              <template v-if="sourceLines(field.source).length">
                <span v-for="line in (openSources.has(field.key + index) ? sourceLines(field.source) : sourceLines(field.source).slice(0, 2))" :key="line" class="baseline-source">{{ line }}</span>
                <button v-if="sourceLines(field.source).length > 2" type="button" class="baseline-more" @click="toggleSources(field.key + index)">
                  {{ openSources.has(field.key + index) ? '收起' : `还有 ${sourceLines(field.source).length - 2} 处` }}
                </button>
              </template>
              <template v-else>—</template>
            </td>
            <td data-label="配置状态">{{ field.pending ? '待配置' : '已记录' }}<span v-if="field.secret" class="baseline-secondary">敏感字段 · 值不显示</span><span v-if="field.reason" class="baseline-secondary">{{ field.reason }}</span></td>
          </tr></tbody>
        </table>
        <p v-if="!fields.length" class="muted">没有匹配的字段。</p>
        <ListPager v-model:page="fieldPage" v-model:size="fieldSize" :total="fields.length" />
      </section>
    </template>
  </div>
</template>

<style scoped>
.baseline-sources { min-width: 240px; }
.baseline-source { display: block; color: var(--hi-text-2); font-size: var(--hi-type-caption); line-height: 1.6; overflow-wrap: anywhere; }
.baseline-more { margin-top: 2px; padding: 0; border: 0; background: none; color: var(--el-color-primary); font: inherit; font-size: var(--hi-type-caption); cursor: pointer; }
.cce-baseline-panel { min-width: 0; }
.baseline-form, .baseline-input { display: flex; flex-direction: column; gap: 8px; }
.baseline-form { margin-top: 16px; gap: 16px; }
.baseline-input { margin: 12px 0; min-width: 0; }
.baseline-file { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; min-width: 0; }
.baseline-filename { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: min(100%, 420px); }
.baseline-input label, .baseline-filters label { color: var(--hi-text-2); }
.baseline-counts { display: flex; flex-wrap: wrap; gap: 12px 32px; margin: 16px 0; }
.baseline-counts dd { margin: 4px 0 0; font-size: 20px; font-variant-numeric: tabular-nums; }
.baseline-counts dt, .baseline-metadata dt { color: var(--hi-text-3); }
.baseline-metadata { display: grid; gap: 12px; }
.baseline-metadata > div { display: grid; grid-template-columns: 100px minmax(0, 1fr); gap: 12px; }
.baseline-metadata dd { margin: 0; }
.digest, .baseline-warnings, .baseline-input, .baseline-table td { overflow-wrap: anywhere; }
.baseline-warnings { margin: 16px 0; padding: 12px; max-height: 240px; overflow: auto; background: var(--hi-bg-soft); border: 1px solid var(--hi-border-light); }
.baseline-warnings h3 { margin-bottom: 8px; }
.baseline-warnings ul { margin: 0; padding-left: 20px; }
.baseline-table { width: 100%; border-collapse: collapse; table-layout: fixed; margin: 12px 0; }
.baseline-table th, .baseline-table td { text-align: left; vertical-align: top; padding: 10px 12px; border-bottom: 1px solid var(--hi-border-light); }
.baseline-table th { background: var(--hi-bg-soft); color: var(--hi-text-2); font-weight: 600; }
.baseline-secondary { display: block; margin-top: 4px; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.baseline-filters { display: flex; flex-wrap: wrap; gap: 12px; }
.baseline-filters label { display: flex; align-items: center; gap: 8px; }
.baseline-filters select { min-height: 32px; max-width: 100%; padding: 4px 8px; color: var(--hi-text-1); background: var(--hi-bg-card); border: 1px solid var(--hi-border); border-radius: var(--hi-radius); }
@media (max-width: 767px) {
  .baseline-table, .baseline-table tbody, .baseline-table tr, .baseline-table td { display: block; width: 100%; }
  .baseline-table thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
  .baseline-table tr { padding: 8px 0; border-bottom: 1px solid var(--hi-border); }
  .baseline-table td { padding: 6px 0; border: 0; }
  .baseline-table td::before { content: attr(data-label); display: block; color: var(--hi-text-3); font-size: var(--hi-type-caption); margin-bottom: 4px; }
  .baseline-metadata > div { grid-template-columns: 1fr; gap: 4px; }
}
</style>
