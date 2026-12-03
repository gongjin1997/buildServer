<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Check, Close, Search, WarningFilled } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { BindingCreated, BindingGrant, GrantLimits } from '@/api/generated'
import { useDraft } from '@/composables/workflow'
import {
  grantKind, grantKinds, roleLine, roleLines, scopeLabels,
  type GrantCandidates, type GrantKind, type GrantRoleOption, type GrantScope, type GrantTarget,
} from '@/domain/access'
import { errorMessage } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'
import GrantExpiryField from './GrantExpiryField.vue'

// Grant wizard: who, which roles, where each kind of role applies, for how long. Every change previews the precise
// result on the server (the same checks as the grant, rolled back), so the confirm button states how many grants it
// creates: accounts × roles × targets, less what the accounts already hold.
const props = defineProps<{ presetAccounts?: number[]; presetRole?: string; presetScope?: { type: GrantScope; id: number } }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [ids: number[]] }>()

type ReleaseKind = 'release' | 'production'
type TargetType = 'environment' | 'namespace'
/** Where the release (or production) roles apply, with the optional limits. */
interface ReleaseScope { target_type: TargetType; scope_ids: number[]; namespace_ids: number[]; project_ids: number[]; app_ids: number[] }
const releaseScope = (): ReleaseScope => ({ target_type: 'environment', scope_ids: [], namespace_ids: [], project_ids: [], app_ids: [] })
const releaseKindKeys: ReleaseKind[] = ['release', 'production']

const candidates = ref<GrantCandidates>()
const loading = ref(true)
const loadError = ref('')
// Roles of one kind share their targets: projects for project roles; environments or namespaces, with the optional
// limits, for release roles and, separately, for production-only roles.
const draft = ref({
  subject_ids: [] as number[], roles: [] as string[], project_ids: [] as number[],
  release: releaseScope(), production: releaseScope(), expires_at: null as string | null, note: '',
})
const roleSearch = ref('')
// The role list folds into the chosen roles on request and when a role is preset, so the scope step follows.
const pickingRole = ref(true)
const busy = ref(false)
const error = ref('')
const preview = ref<BindingCreated>()
const previewError = ref('')
const previewing = ref(false)
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })

const chosen = computed(() => draft.value.roles
  .map(code => candidates.value?.roles.find(item => item.code === code))
  .filter((item): item is GrantRoleOption => !!item))
const kinds = computed(() => grantKinds.filter(kind => chosen.value.some(role => grantKind(role) === kind.key)))
const kindTitle = Object.fromEntries(grantKinds.map(kind => [kind.key, kind.title])) as Record<GrantKind, string>
const releaseKinds = computed(() => kinds.value.filter((kind): kind is { key: ReleaseKind; title: string } => kind.key === 'release' || kind.key === 'production'))
const rolesOf = (kind: GrantKind) => chosen.value.filter(role => grantKind(role) === kind)
const roleNames = (roles: GrantRoleOption[]) => roles.map(role => role.name).join('、')
const groups = computed(() => {
  const needle = roleSearch.value.trim().toLowerCase()
  const matches = (item: GrantRoleOption) => !needle || [item.name, item.code, item.description, ...item.capabilities].some(text => text?.toLowerCase().includes(needle))
  const order = (item: GrantRoleOption) => (item.builtin ? 0 : 1)
  return roleLines
    .map(line => ({ ...line, roles: (candidates.value?.roles ?? []).filter(item => roleLine(item) === line.key && matches(item))
      .sort((a, b) => order(a) - order(b)) }))
    .filter(group => group.roles.length)
})

// Targets: release roles choose among all environments or namespaces, production-only roles among production ones.
const projectOptions = computed(() => candidates.value?.targets.project ?? [])
const releaseOptions = computed<Record<ReleaseKind, GrantTarget[]>>(() => {
  const of = (kind: ReleaseKind) => candidates.value?.targets[draft.value[kind].target_type] ?? []
  return { release: of('release'), production: of('production').filter(item => item.production) }
})
/** Scope types every chosen role of the kind accepts. */
const targetTypes = (kind: ReleaseKind) => (['environment', 'namespace'] as const).filter(type => rolesOf(kind).every(role => role.scopes.includes(type)))
const targetLabel = (kind: ReleaseKind) => `授权${kind === 'production' ? '生产' : ''}${scopeLabels[draft.value[kind].target_type]}`
const optionLabel = (type: GrantScope, item: GrantTarget) => (type === 'namespace' && item.cluster_name ? `${item.cluster_name} / ${item.name}` : item.name)
const optionNote = (type: GrantScope, item: GrantTarget) => {
  if (type === 'environment') return `${item.namespace_count ?? 0} 个命名空间`
  if (type === 'namespace') return item.environment_name || '未关联环境'
  return ''
}
const productionChosen = computed(() => releaseOptions.value.release.filter(item => item.production && draft.value.release.scope_ids.includes(item.id)))

// Optional limits of an environment or namespace grant: some namespaces of one environment for every role of the
// kind, and some projects or applications for the roles that release, roll back, operate or approve.
const limitNamespaces = (kind: ReleaseKind) => {
  const scope = draft.value[kind]
  return scope.target_type === 'environment' && scope.scope_ids.length === 1
    ? (candidates.value?.targets.namespace ?? []).filter(item => item.environment_id === scope.scope_ids[0]) : []
}
const appRoles = (kind: ReleaseKind) => rolesOf(kind).filter(role => role.app_scoped)
const limitApps = computed(() => candidates.value?.apps ?? [])
const limitable = (kind: ReleaseKind) => limitNamespaces(kind).length > 0 || appRoles(kind).length > 0
const limitLabel = (kind: ReleaseKind, noun: string) => (kind === 'production' ? `生产授权限定${noun}` : `限定${noun}`)
const limitedByApp = (kind: ReleaseKind) => draft.value[kind].project_ids.length > 0 || draft.value[kind].app_ids.length > 0
function limitsOf(kind: ReleaseKind, role: GrantRoleOption): GrantLimits | undefined {
  const scope = draft.value[kind]
  const limits: GrantLimits = {}
  if (scope.namespace_ids.length && limitNamespaces(kind).length) limits.namespace_ids = scope.namespace_ids
  if (role.app_scoped && scope.project_ids.length) limits.project_ids = scope.project_ids
  if (role.app_scoped && scope.app_ids.length) limits.app_ids = scope.app_ids
  return Object.keys(limits).length ? limits : undefined
}
function droppedText(kind: ReleaseKind) {
  const roles = appRoles(kind).filter(role => role.limited_dropped?.length)
  if (roles.length === 1) return roles[0]!.limited_dropped!.join('、')
  return roles.map(role => `${role.name}：${role.limited_dropped!.join('、')}`).join('；')
}
function limitsSummary(kind: ReleaseKind) {
  const scope = draft.value[kind]
  const parts = []
  if (scope.namespace_ids.length && limitNamespaces(kind).length) parts.push(`${scope.namespace_ids.length} 个命名空间`)
  if (limitedByApp(kind) && appRoles(kind).length) parts.push(`${scope.project_ids.length} 个项目、${scope.app_ids.length} 个应用`)
  return parts.join(' · ')
}

function targetCount(role: GrantRoleOption) {
  const kind = grantKind(role)
  if (kind === 'global') return 1
  if (kind === 'project') return draft.value.project_ids.length
  return draft.value[kind].scope_ids.length
}
function targetText(role: GrantRoleOption) {
  const kind = grantKind(role)
  if (kind === 'global') return '全平台'
  if (kind === 'project') return `${draft.value.project_ids.length} 个项目`
  const scope = draft.value[kind]
  return `${scope.scope_ids.length} 个${scopeLabels[scope.target_type]}${limitsOf(kind, role) ? ' · 限定' : ''}`
}
const scopesReady = computed(() => chosen.value.length > 0 && chosen.value.every(role => targetCount(role) > 0))
const ready = computed(() => draft.value.subject_ids.length > 0 && scopesReady.value && draft.value.expires_at !== '')
const pairs = computed(() => draft.value.subject_ids.length * chosen.value.reduce((sum, role) => sum + targetCount(role), 0))
const confirmText = computed(() => preview.value && ready.value ? (preview.value.created ? `授予 ${preview.value.created} 条授权` : '没有需要新增的授权') : '授予角色')
const steps = computed(() => [
  { key: 'accounts', label: '选择账号', done: draft.value.subject_ids.length > 0 },
  { key: 'role', label: '选择角色', done: chosen.value.length > 0 },
  { key: 'scope', label: kinds.value.length === 1 && kinds.value[0]!.key === 'global' ? '全平台生效' : '选择授权范围', done: scopesReady.value },
])
const accountName = (id: number) => {
  const account = candidates.value?.accounts.find(item => item.id === id)
  return account ? account.display_name || account.username : '#' + id
}

let previewTimer: ReturnType<typeof setTimeout> | undefined
let previewRequest: AbortController | undefined
onScopeDispose(() => { clearTimeout(previewTimer); previewRequest?.abort() })
function grantOf(role: GrantRoleOption): BindingGrant {
  const kind = grantKind(role)
  if (kind === 'global') return { role: role.code, scope_type: 'global', scope_id: 0 }
  if (kind === 'project') return { role: role.code, scope_type: 'project', scope_ids: draft.value.project_ids }
  const scope = draft.value[kind]
  const limits = limitsOf(kind, role)
  return { role: role.code, scope_type: scope.target_type, scope_ids: scope.scope_ids, ...(limits && { limits }) }
}
function body(extra: Record<string, unknown> = {}) {
  const value = draft.value
  return { subject_ids: value.subject_ids, grants: chosen.value.map(grantOf), ...(value.expires_at && { expires_at: value.expires_at }), note: value.note.trim(), ...extra }
}
function schedulePreview() {
  clearTimeout(previewTimer)
  previewRequest?.abort()
  preview.value = undefined
  previewError.value = ''
  if (!ready.value) return
  previewTimer = setTimeout(async () => {
    const request = new AbortController()
    previewRequest = request
    previewing.value = true
    try {
      const result = await api.post<BindingCreated>('/api/bindings', body({ preview: true }), undefined, request.signal)
      if (!request.signal.aborted) preview.value = result
    } catch (reason) {
      if (!request.signal.aborted) previewError.value = errorMessage(reason, '预检失败')
    } finally {
      if (!request.signal.aborted) previewing.value = false
    }
  }, 250)
}
watch(() => [draft.value.subject_ids, draft.value.roles, draft.value.project_ids, draft.value.release, draft.value.production,
  draft.value.expires_at === ''], schedulePreview, { deep: true })
for (const kind of releaseKindKeys) {
  // Namespace limits follow the one environment they were chosen in; application limits need a role that uses them.
  watch(() => [draft.value[kind].target_type, draft.value[kind].scope_ids.join(',')], () => {
    const allowed = new Set(limitNamespaces(kind).map(item => item.id))
    const kept = draft.value[kind].namespace_ids.filter(id => allowed.has(id))
    if (kept.length !== draft.value[kind].namespace_ids.length) draft.value[kind].namespace_ids = kept
  })
  watch(() => appRoles(kind).length, (count) => {
    if (!count) {
      draft.value[kind].project_ids = []
      draft.value[kind].app_ids = []
    }
  })
}

// With no role left the list opens again and stays open while roles are added.
watch(() => chosen.value.length, (count) => { if (!count) pickingRole.value = true })

function changeTargetType(kind: ReleaseKind, type: TargetType) {
  if (type === draft.value[kind].target_type) return
  draft.value[kind].target_type = type
  draft.value[kind].scope_ids = []
}
function toggleRole(item: GrantRoleOption) {
  if (busy.value) return
  const roles = draft.value.roles
  draft.value.roles = roles.includes(item.code) ? roles.filter(code => code !== item.code) : [...roles, item.code]
  const kind = grantKind(item)
  if (kind === 'release' || kind === 'production') {
    const types = targetTypes(kind)
    if (types.length && !types.includes(draft.value[kind].target_type)) changeTargetType(kind, types[0]!)
  }
}
function selectAll(kind: 'project' | ReleaseKind) {
  if (kind === 'project') draft.value.project_ids = projectOptions.value.map(item => item.id)
  else draft.value[kind].scope_ids = releaseOptions.value[kind].map(item => item.id)
}

onMounted(async () => {
  try {
    const data = await api.get<GrantCandidates>('/api/bindings/candidates')
    candidates.value = data
    const known = new Set(data.accounts.map(item => item.id))
    draft.value.subject_ids = (props.presetAccounts ?? []).filter(id => known.has(id))
    const preset = data.roles.find(item => item.code === props.presetRole)
    if (preset) {
      toggleRole(preset)
      pickingRole.value = false
      const scope = props.presetScope
      const kind = grantKind(preset)
      if (scope && preset.scopes.includes(scope.type) && scope.type !== 'global') {
        if (kind === 'project' && projectOptions.value.some(item => item.id === scope.id)) draft.value.project_ids = [scope.id]
        if ((kind === 'release' || kind === 'production') && scope.type !== 'project') {
          changeTargetType(kind, scope.type)
          if (releaseOptions.value[kind].some(item => item.id === scope.id)) draft.value[kind].scope_ids = [scope.id]
        }
      }
    }
  } catch (reason) {
    loadError.value = errorMessage(reason, '授权候选加载失败')
  } finally {
    loading.value = false
    clean()
  }
})

async function save() {
  if (busy.value || !ready.value || !preview.value?.created) return
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<BindingCreated>('/api/bindings', body())
    clean()
    open.value = false
    emit('saved', result.ids)
    const skipped = result.skipped.length
    if (skipped) ElMessage.warning(`已新增 ${result.created} 条授权；${skipped} 条已存在，已跳过`)
    else ElMessage.success(`已新增 ${result.created} 条授权`)
  } catch (reason) {
    error.value = errorMessage(reason, '授权失败')
    schedulePreview()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <EditorDialog v-model="open" presentation="modal" size="wide" title="新增授权" :busy="busy" :error="error || loadError" :before-close="allowed"
    :confirm-text="confirmText" :confirm-disabled="!ready || !preview?.created || previewing" @save="save">
    <div v-loading="loading" class="grant-wizard">
      <el-form v-if="candidates" label-position="top" :disabled="busy" class="grant-steps" @submit.prevent>
        <section class="grant-step" aria-labelledby="grant-step-accounts">
          <h3 id="grant-step-accounts"><span class="step-no">1</span>授予谁</h3>
          <el-select v-model="draft.subject_ids" aria-label="账号" placeholder="搜索并选择一个或多个启用的账号" filterable multiple
            collapse-tags collapse-tags-tooltip :max-collapse-tags="6">
            <el-option v-for="account in candidates.accounts" :key="account.id" :value="account.id"
              :label="[account.display_name, account.username].filter(Boolean).join(' / ')" />
          </el-select>
        </section>

        <section class="grant-step" aria-labelledby="grant-step-role">
          <div class="grant-step-head">
            <h3 id="grant-step-role"><span class="step-no">2</span>授予哪些角色<small class="grant-optional">可多选</small></h3>
            <el-input v-if="pickingRole || !chosen.length" v-model="roleSearch" :prefix-icon="Search" clearable placeholder="搜索角色或能力" aria-label="搜索角色" class="role-search" />
          </div>
          <div v-if="chosen.length" class="role-chips">
            <ul aria-label="已选角色">
              <li v-for="item in chosen" :key="item.code" class="role-chip" :class="{ production: item.production_only }" :data-role="item.code">
                <span>{{ item.name }}</span>
                <button type="button" :aria-label="'移除角色 ' + item.name" :disabled="busy" @click="toggleRole(item)"><el-icon aria-hidden="true"><Close /></el-icon></button>
              </li>
            </ul>
            <el-button link type="primary" :disabled="busy" :aria-expanded="pickingRole" @click="pickingRole = !pickingRole">{{ pickingRole ? '收起角色列表' : '添加或更换角色' }}</el-button>
          </div>
          <template v-if="pickingRole || !chosen.length">
            <div v-for="group in groups" :key="group.key" class="role-line">
              <h4>{{ group.title }}<small>{{ group.hint }}</small></h4>
              <div class="role-cards">
                <button v-for="item in group.roles" :key="item.code" type="button" class="role-card" :class="{ selected: draft.roles.includes(item.code) }"
                  :aria-pressed="draft.roles.includes(item.code)" :data-role="item.code" :disabled="busy" @click="toggleRole(item)">
                  <span class="role-card-head">
                    <strong>{{ item.name }}</strong>
                    <span v-if="!item.builtin" class="role-card-badge">自定义</span>
                    <el-icon v-if="draft.roles.includes(item.code)" class="role-card-check" aria-hidden="true"><Check /></el-icon>
                  </span>
                  <span class="role-card-desc">{{ item.description || '暂无说明' }}</span>
                  <span class="role-card-caps">
                    <span v-for="cap in item.capabilities.slice(0, 4)" :key="cap">{{ cap }}</span>
                    <span v-if="item.capabilities.length > 4" class="more">+{{ item.capabilities.length - 4 }}</span>
                  </span>
                </button>
              </div>
            </div>
            <p v-if="!groups.length" class="grant-empty">没有匹配的角色</p>
          </template>
        </section>

        <section v-if="chosen.length" class="grant-step" aria-labelledby="grant-step-scope">
          <h3 id="grant-step-scope"><span class="step-no">3</span>在哪里生效</h3>
          <div v-if="rolesOf('global').length" class="scope-group" data-kind="global">
            <div class="scope-group-head"><h4>{{ kindTitle.global }}<small>{{ roleNames(rolesOf('global')) }}</small></h4></div>
            <p class="grant-global">全平台生效：在所有项目与环境中适用。</p>
          </div>
          <div v-if="rolesOf('project').length" class="scope-group" data-kind="project">
            <div class="scope-group-head"><h4>{{ kindTitle.project }}<small>{{ roleNames(rolesOf('project')) }}</small></h4></div>
            <div class="grant-targets">
              <el-select v-model="draft.project_ids" aria-label="授权项目" multiple filterable :disabled="!projectOptions.length"
                :placeholder="projectOptions.length ? '选择一个或多个项目' : '没有可授权的项目'">
                <el-option v-for="item in projectOptions" :key="item.id" :value="item.id" :label="item.name" />
              </el-select>
              <el-button v-if="projectOptions.length > 1 && projectOptions.length <= 50" link type="primary" @click="selectAll('project')">全选</el-button>
            </div>
          </div>
          <div v-for="kind in releaseKinds" :key="kind.key" class="scope-group" :data-kind="kind.key">
            <div class="scope-group-head">
              <h4>{{ kind.title }}<small>{{ roleNames(rolesOf(kind.key)) }}</small></h4>
              <el-radio-group v-if="targetTypes(kind.key).length > 1" :model-value="draft[kind.key].target_type" size="small"
                :aria-label="(kind.key === 'production' ? '生产角色' : '发布角色') + '的授权范围类型'" @update:model-value="changeTargetType(kind.key, $event as TargetType)">
                <el-radio-button v-for="type in targetTypes(kind.key)" :key="type" :value="type">按{{ scopeLabels[type] }}</el-radio-button>
              </el-radio-group>
            </div>
            <div class="grant-targets">
              <el-select v-model="draft[kind.key].scope_ids" :aria-label="targetLabel(kind.key)" multiple filterable :disabled="!releaseOptions[kind.key].length"
                :placeholder="releaseOptions[kind.key].length ? `选择一个或多个${kind.key === 'production' ? '生产' : ''}${scopeLabels[draft[kind.key].target_type]}` : `没有可授权的${kind.key === 'production' ? '生产' : ''}${scopeLabels[draft[kind.key].target_type]}`">
                <el-option v-for="item in releaseOptions[kind.key]" :key="item.id" :value="item.id" :label="optionLabel(draft[kind.key].target_type, item)">
                  <span class="target-option">
                    <span>{{ optionLabel(draft[kind.key].target_type, item) }}</span>
                    <el-tag v-if="item.production" type="danger" size="small" effect="plain">生产</el-tag>
                    <small v-if="optionNote(draft[kind.key].target_type, item)">{{ optionNote(draft[kind.key].target_type, item) }}</small>
                  </span>
                </el-option>
              </el-select>
              <el-button v-if="releaseOptions[kind.key].length > 1 && releaseOptions[kind.key].length <= 50" link type="primary" @click="selectAll(kind.key)">全选</el-button>
            </div>
            <p class="field-help">
              <template v-if="kind.key === 'production'">仅生产角色只能授予生产{{ scopeLabels[draft[kind.key].target_type] }}。</template>
              <template v-if="draft[kind.key].target_type === 'environment'">按环境授权覆盖环境内全部命名空间，之后关联的命名空间自动生效。</template>
            </p>
            <el-alert v-if="kind.key === 'release' && productionChosen.length" type="warning" :closable="false" show-icon
              :title="`所选包含生产${scopeLabels[draft.release.target_type]}：授权后该账号能看到这些生产${scopeLabels[draft.release.target_type]}；发布、运维、回滚等操作还需对应的生产授权。`" />
            <div v-if="limitable(kind.key)" class="grant-limits-block" :aria-labelledby="'grant-limits-' + kind.key" role="group">
              <h5 :id="'grant-limits-' + kind.key">限定范围<small class="grant-optional">可选</small></h5>
              <div class="grant-limits">
                <label v-if="limitNamespaces(kind.key).length">
                  <span>只在这些命名空间</span>
                  <el-select v-model="draft[kind.key].namespace_ids" :aria-label="limitLabel(kind.key, '命名空间')" multiple filterable collapse-tags collapse-tags-tooltip placeholder="不限，覆盖环境内全部命名空间">
                    <el-option v-for="item in limitNamespaces(kind.key)" :key="item.id" :value="item.id" :label="(item.cluster_name ? item.cluster_name + ' / ' : '') + item.name" />
                  </el-select>
                </label>
                <template v-if="appRoles(kind.key).length">
                  <label>
                    <span>只发布 / 审批这些项目的应用</span>
                    <el-select v-model="draft[kind.key].project_ids" :aria-label="limitLabel(kind.key, '项目')" multiple filterable collapse-tags collapse-tags-tooltip placeholder="不限项目">
                      <el-option v-for="item in projectOptions" :key="item.id" :value="item.id" :label="item.name" />
                    </el-select>
                  </label>
                  <label>
                    <span>或这些应用</span>
                    <el-select v-model="draft[kind.key].app_ids" :aria-label="limitLabel(kind.key, '应用')" multiple filterable collapse-tags collapse-tags-tooltip placeholder="不限应用">
                      <el-option v-for="item in limitApps" :key="item.id" :value="item.id" :label="(item.display_name || item.name) + ' · ' + item.project_name" />
                    </el-select>
                  </label>
                </template>
              </div>
              <p class="field-help">
                <template v-if="limitNamespaces(kind.key).length">不选命名空间即覆盖环境内全部命名空间（含之后关联的）；选择后只在所选命名空间生效。</template>
                <template v-if="appRoles(kind.key).length">项目与应用限定只用于{{ roleNames(appRoles(kind.key)) }}：发布、回滚、运维与审批只对这些应用的部署单元生效，查看权限仍覆盖整个命名空间<template
                  v-if="appRoles(kind.key).length < rolesOf(kind.key).length">；{{ roleNames(rolesOf(kind.key).filter(role => !role.app_scoped)) }}不按应用限定</template>。</template>
              </p>
              <el-alert v-if="limitedByApp(kind.key) && droppedText(kind.key)" type="info" :closable="false" show-icon
                :title="'按应用限定后不授予：' + droppedText(kind.key)" />
            </div>
          </div>
        </section>

        <section class="grant-step" aria-labelledby="grant-step-expiry">
          <h3 id="grant-step-expiry"><span class="step-no">{{ chosen.length ? 4 : 3 }}</span>有效期与说明</h3>
          <GrantExpiryField v-model="draft.expires_at" :disabled="busy" />
          <el-input v-model="draft.note" aria-label="授权说明" maxlength="512" placeholder="说明（可选），例如：上线支持，月底收回" />
        </section>
      </el-form>

      <aside v-if="candidates" class="grant-summary" aria-live="polite" aria-label="授权预览">
        <h3>授权预览</h3>
        <ol v-if="!ready" class="grant-checklist">
          <li v-for="step in steps" :key="step.key" :class="{ done: step.done }">
            <el-icon aria-hidden="true"><Check v-if="step.done" /></el-icon>{{ step.label }}
          </li>
        </ol>
        <template v-else>
          <div class="grant-count" :class="{ pending: previewing }">
            <strong>{{ preview ? preview.created : '…' }}</strong>
            <span>条新授权</span>
          </div>
          <p class="grant-formula">{{ draft.subject_ids.length }} 个账号 × {{ chosen.length }} 个角色<template v-if="pairs > 1">，共 {{ pairs }} 组</template></p>
          <ul class="grant-breakdown" aria-label="各角色的授权范围">
            <li v-for="role in chosen" :key="role.code"><span>{{ role.name }}</span><small>{{ targetText(role) }}</small></li>
          </ul>
          <template v-for="kind in releaseKinds" :key="'limits-' + kind.key">
            <p v-if="limitsSummary(kind.key)" class="grant-formula">{{ kind.key === 'production' ? '生产授权限定' : '限定' }}：{{ limitsSummary(kind.key) }}</p>
          </template>
          <p v-if="previewError" class="grant-preview-error" role="alert"><el-icon><WarningFilled /></el-icon>{{ previewError }}</p>
          <div v-if="preview?.skipped.length" class="grant-skipped">
            <p>{{ preview.skipped.length }} 组已有此授权，将跳过：</p>
            <ul>
              <li v-for="item in preview.skipped.slice(0, 6)" :key="item.subject_id + '-' + item.role + '-' + item.scope_type + '-' + item.scope_id">
                {{ accountName(item.subject_id) }} · {{ item.role_name || item.role }}<template v-if="item.scope_name"> · {{ item.scope_name }}</template>
              </li>
              <li v-if="preview.skipped.length > 6" class="muted">还有 {{ preview.skipped.length - 6 }} 组</li>
            </ul>
          </div>
        </template>
        <div v-if="chosen.length" class="grant-role-summary">
          <div v-for="role in chosen" :key="role.code" class="grant-role-item">
            <h4>{{ role.name }}<el-tag v-if="role.production_only" type="danger" size="small" effect="plain">仅生产</el-tag></h4>
            <p v-if="chosen.length === 1">{{ role.description }}</p>
            <ul class="grant-caps">
              <li v-for="cap in role.capabilities" :key="cap"><el-icon aria-hidden="true"><Check /></el-icon>{{ cap }}</li>
            </ul>
          </div>
        </div>
      </aside>
    </div>
  </EditorDialog>
</template>

<style scoped>
.grant-wizard { display: grid; grid-template-columns: minmax(0, 1fr) 272px; gap: 20px; min-height: 320px; align-items: start; }
.grant-steps { display: grid; gap: 18px; min-width: 0; }
.grant-step { display: grid; gap: 10px; min-width: 0; }
.grant-step + .grant-step { padding-top: 16px; border-top: 1px solid var(--hi-border-light); }
.grant-step h3 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: var(--hi-type-body); font-weight: 600; color: var(--hi-text-1); }
.grant-step-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.step-no {
  display: inline-grid; place-items: center; width: 20px; height: 20px; border-radius: 50%;
  background: var(--el-color-primary); color: #fff; font-size: 12px; font-weight: 600; font-variant-numeric: tabular-nums;
}
.grant-step .el-select { width: 100%; }
.role-search { width: 200px; }
.role-line { display: grid; gap: 8px; }
.role-line h4 { display: flex; align-items: baseline; gap: 8px; margin: 2px 0 0; font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-2); }
.role-line h4 small { color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: 400; }
.role-cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 196px), 1fr)); gap: 8px; }
.role-card {
  display: grid; align-content: start; gap: 6px; min-width: 0; padding: 10px 12px; border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm); background: var(--hi-bg-card); color: var(--hi-text-1); font: inherit; text-align: left; cursor: pointer;
  transition: border-color .15s, box-shadow .15s, background-color .15s;
}
.role-card:hover:not(:disabled) { border-color: var(--el-color-primary-light-5); }
.role-card:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 1px; }
.role-card.selected { border-color: var(--el-color-primary); background: var(--el-color-primary-light-9); box-shadow: 0 0 0 1px var(--el-color-primary) inset; }
.role-card:disabled { cursor: not-allowed; opacity: .7; }
.role-card-head { display: flex; align-items: center; gap: 6px; min-width: 0; }
.role-card-head strong { overflow: hidden; font-size: var(--hi-type-label); font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.role-card-badge { flex: none; padding: 0 5px; border-radius: 4px; background: var(--hi-bg-soft); color: var(--hi-text-3); font-size: 11px; line-height: 17px; }
.role-card-check { margin-left: auto; color: var(--el-color-primary); }
.role-card-desc { display: -webkit-box; overflow: hidden; color: var(--hi-text-2); font-size: var(--hi-type-caption); line-height: 1.5; -webkit-line-clamp: 2; -webkit-box-orient: vertical; }
.role-card-caps { display: flex; flex-wrap: wrap; gap: 4px; }
.role-card-caps span {
  max-width: 100%; overflow: hidden; padding: 0 6px; border-radius: 4px; background: var(--hi-bg-soft); color: var(--hi-text-2);
  font-size: 11px; line-height: 18px; text-overflow: ellipsis; white-space: nowrap;
}
.role-card.selected .role-card-caps span { background: #fff; }
.role-card-caps .more { color: var(--hi-text-3); }
.role-chips {
  display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; padding: 8px 10px; border: 1px solid var(--el-color-primary-light-7);
  border-radius: var(--hi-radius-sm); background: var(--el-color-primary-light-9);
}
.role-chips ul { display: flex; flex-wrap: wrap; gap: 6px; margin: 0; padding: 0; list-style: none; }
.role-chip {
  display: inline-flex; align-items: center; gap: 2px; padding: 0 2px 0 8px; border: 1px solid var(--el-color-primary-light-5); border-radius: 4px;
  background: #fff; color: var(--el-color-primary-dark-2); font-size: var(--hi-type-label); line-height: 24px;
}
.role-chip.production { border-color: var(--el-color-danger-light-5); color: var(--el-color-danger-dark-2); }
.role-chip button {
  display: inline-grid; place-items: center; width: 20px; height: 20px; padding: 0; border: 0; border-radius: 3px; background: none;
  color: inherit; cursor: pointer; font-size: 12px;
}
.role-chip button:hover:not(:disabled) { background: var(--el-color-primary-light-8); }
.role-chip.production button:hover:not(:disabled) { background: var(--el-color-danger-light-8); }
.role-chip button:focus-visible { outline: 2px solid var(--el-color-primary); outline-offset: 0; }
.scope-group { display: grid; gap: 8px; min-width: 0; }
.scope-group + .scope-group { padding-top: 12px; border-top: 1px dashed var(--hi-border-light); }
.scope-group-head { display: flex; align-items: center; justify-content: space-between; gap: 8px 12px; flex-wrap: wrap; }
.scope-group-head h4 { display: flex; align-items: baseline; gap: 8px; min-width: 0; margin: 0; font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-2); }
.scope-group-head h4 small { overflow: hidden; color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: 400; text-overflow: ellipsis; white-space: nowrap; }
.grant-targets { display: flex; align-items: center; gap: 8px; }
.grant-targets .el-select { flex: 1; min-width: 0; }
.target-option { display: flex; align-items: center; gap: 8px; min-width: 0; }
.target-option small { margin: 0 18px 0 auto; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.grant-global, .grant-empty { margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.grant-step .field-help { margin: 0; }
.grant-step .field-help:empty { display: none; }
.grant-limits-block { display: grid; gap: 8px; padding: 10px 12px; border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.grant-limits-block h5 { margin: 0; font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-2); }
.grant-summary {
  position: sticky; top: 0; display: grid; gap: 14px; padding: 16px; border-radius: var(--hi-radius); background: var(--hi-bg-soft);
  border: 1px solid var(--hi-border-light);
}
.grant-summary h3 { margin: 0; font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-2); }
.grant-checklist { display: grid; gap: 8px; margin: 0; padding: 0; list-style: none; }
.grant-checklist li { display: flex; align-items: center; gap: 8px; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.grant-checklist li .el-icon {
  display: inline-grid; place-items: center; width: 16px; height: 16px; border: 1px solid var(--hi-border); border-radius: 50%; font-size: 10px;
}
.grant-checklist li.done { color: var(--hi-text-1); }
.grant-checklist li.done .el-icon { border-color: var(--el-color-success); background: var(--el-color-success); color: #fff; }
.grant-count { display: flex; align-items: baseline; gap: 6px; transition: opacity .15s; }
.grant-count.pending { opacity: .5; }
.grant-count strong { color: var(--el-color-primary); font: 600 32px/1 var(--hi-font-num); font-variant-numeric: tabular-nums; }
.grant-count span { color: var(--hi-text-2); font-size: var(--hi-type-label); }
.grant-formula { margin: -8px 0 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.grant-breakdown { display: grid; gap: 4px; margin: -4px 0 0; padding: 0; list-style: none; }
.grant-breakdown li { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; font-size: var(--hi-type-caption); }
.grant-breakdown li span { overflow: hidden; color: var(--hi-text-1); text-overflow: ellipsis; white-space: nowrap; }
.grant-breakdown li small { flex: none; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.grant-preview-error { display: flex; align-items: center; gap: 6px; margin: 0; color: var(--el-color-danger); font-size: var(--hi-type-caption); }
.grant-skipped p { margin: 0 0 6px; color: var(--hi-warning-text); font-size: var(--hi-type-caption); }
.grant-skipped ul { display: grid; gap: 2px; margin: 0; padding-left: 16px; color: var(--hi-text-2); font-size: var(--hi-type-caption); }
.grant-role-summary { display: grid; gap: 12px; padding-top: 12px; border-top: 1px solid var(--hi-border-light); }
.grant-role-item { display: grid; gap: 6px; }
.grant-role-summary h4 { display: flex; align-items: center; gap: 6px; margin: 0; font-size: var(--hi-type-label); font-weight: 600; }
.grant-role-summary p { margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-caption); line-height: 1.6; }
.grant-caps { display: grid; gap: 4px; margin: 0; padding: 0; list-style: none; }
.grant-caps li { display: flex; align-items: flex-start; gap: 6px; color: var(--hi-text-1); font-size: var(--hi-type-caption); line-height: 1.5; }
.grant-caps .el-icon { flex: none; margin-top: 2px; color: var(--el-color-success); }
@media (max-width: 860px) {
  .grant-wizard { grid-template-columns: minmax(0, 1fr); }
  .grant-summary { position: static; }
  .role-search { width: 100%; }
}

.grant-optional { margin-left: 6px; color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: 400; }
.grant-limits { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 10px 14px; }
.grant-limits label { display: grid; gap: 6px; min-width: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
</style>
