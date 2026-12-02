<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Check, Search, WarningFilled } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { BindingCreated } from '@/api/generated'
import { useDraft } from '@/composables/workflow'
import { roleLine, roleLines, scopeLabels, type GrantCandidates, type GrantRoleOption, type GrantScope, type GrantTarget } from '@/domain/access'
import { errorMessage } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'
import GrantExpiryField from './GrantExpiryField.vue'

// Grant wizard: who, which role, where it applies, for how long. Every change previews the exact result on the
// server (the same checks as the grant, rolled back), so the confirm button states how many grants it creates.
const props = defineProps<{ presetAccounts?: number[]; presetRole?: string; presetScope?: { type: GrantScope; id: number } }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [ids: number[]] }>()

const candidates = ref<GrantCandidates>()
const loading = ref(true)
const loadError = ref('')
const draft = ref({ subject_ids: [] as number[], role: '', target_type: 'global' as GrantScope, scope_ids: [] as number[], expires_at: null as string | null, note: '' })
const roleSearch = ref('')
// The role list folds into the chosen role once one is picked, so the scope step follows directly.
const pickingRole = ref(true)
const busy = ref(false)
const error = ref('')
const preview = ref<BindingCreated>()
const previewError = ref('')
const previewing = ref(false)
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })

const role = computed(() => candidates.value?.roles.find(item => item.code === draft.value.role))
const roleLineTitle = computed(() => role.value ? roleLines.find(line => line.key === roleLine(role.value!))?.title ?? '' : '')
const groups = computed(() => {
  const needle = roleSearch.value.trim().toLowerCase()
  const matches = (item: GrantRoleOption) => !needle || [item.name, item.code, item.description, ...item.capabilities].some(text => text?.toLowerCase().includes(needle))
  const order = (item: GrantRoleOption) => (item.builtin ? 0 : 1)
  return roleLines
    .map(line => ({ ...line, roles: (candidates.value?.roles ?? []).filter(item => roleLine(item) === line.key && matches(item))
      .sort((a, b) => order(a) - order(b)) }))
    .filter(group => group.roles.length)
})
const targetTypes = computed(() => (role.value?.scopes ?? []).filter((scope): scope is GrantScope => scope !== 'global'))
const targetOptions = computed<GrantTarget[]>(() => {
  const type = draft.value.target_type
  if (!candidates.value || type === 'global') return []
  const all = candidates.value.targets[type] ?? []
  return role.value?.production_only ? all.filter(item => item.production) : all
})
const chosenTargets = computed(() => targetOptions.value.filter(item => draft.value.scope_ids.includes(item.id)))
const global = computed(() => role.value?.scopes.includes('global') ?? false)
const productionTargets = computed(() => chosenTargets.value.filter(item => item.production))
const ready = computed(() => draft.value.subject_ids.length > 0 && !!role.value && (global.value || draft.value.scope_ids.length > 0) && draft.value.expires_at !== '')
const pairs = computed(() => draft.value.subject_ids.length * (global.value ? 1 : draft.value.scope_ids.length))
const confirmText = computed(() => preview.value && ready.value ? (preview.value.created ? `授予 ${preview.value.created} 条授权` : '没有需要新增的授权') : '授予角色')
const steps = computed(() => [
  { key: 'accounts', label: '选择账号', done: draft.value.subject_ids.length > 0 },
  { key: 'role', label: '选择角色', done: !!role.value },
  { key: 'scope', label: global.value ? '全平台生效' : '选择授权范围', done: !!role.value && (global.value || draft.value.scope_ids.length > 0) },
])
const accountName = (id: number) => {
  const account = candidates.value?.accounts.find(item => item.id === id)
  return account ? account.display_name || account.username : '#' + id
}
const targetLabel = (item: GrantTarget) => {
  if (draft.value.target_type === 'namespace') return `${item.cluster_name ? item.cluster_name + ' / ' : ''}${item.name}`
  return item.name
}
const targetNote = (item: GrantTarget) => {
  if (draft.value.target_type === 'environment') return `${item.namespace_count ?? 0} 个命名空间`
  if (draft.value.target_type === 'namespace') return item.environment_name || '未关联环境'
  return ''
}

let previewTimer: ReturnType<typeof setTimeout> | undefined
let previewRequest: AbortController | undefined
onScopeDispose(() => { clearTimeout(previewTimer); previewRequest?.abort() })
function body(extra: Record<string, unknown> = {}) {
  const value = draft.value
  return {
    subject_ids: value.subject_ids, role: value.role, scope_type: global.value ? 'global' : value.target_type,
    ...(global.value ? { scope_id: 0 } : { scope_ids: value.scope_ids }),
    ...(value.expires_at && { expires_at: value.expires_at }), note: value.note.trim(), ...extra,
  }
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
watch(() => [draft.value.subject_ids, draft.value.role, draft.value.target_type, draft.value.scope_ids, draft.value.expires_at === ''], schedulePreview, { deep: true })

function chooseRole(item: GrantRoleOption) {
  if (busy.value) return
  draft.value.role = item.code
  pickingRole.value = false
  const types = item.scopes.filter((scope): scope is GrantScope => scope !== 'global')
  if (!item.scopes.includes('global') && !types.includes(draft.value.target_type)) {
    draft.value.target_type = types[0]!
    draft.value.scope_ids = []
  }
  // A production-only role keeps only production targets.
  if (item.production_only) {
    const allowed = new Set(targetOptions.value.map(target => target.id))
    draft.value.scope_ids = draft.value.scope_ids.filter(id => allowed.has(id))
  }
}
function changeTargetType(type: GrantScope) {
  if (type === draft.value.target_type) return
  draft.value.target_type = type
  draft.value.scope_ids = []
}
function selectAllTargets() {
  draft.value.scope_ids = targetOptions.value.map(item => item.id)
}

onMounted(async () => {
  try {
    const data = await api.get<GrantCandidates>('/api/bindings/candidates')
    candidates.value = data
    const known = new Set(data.accounts.map(item => item.id))
    draft.value.subject_ids = (props.presetAccounts ?? []).filter(id => known.has(id))
    const preset = data.roles.find(item => item.code === props.presetRole)
    if (preset) {
      chooseRole(preset)
      const scope = props.presetScope
      if (scope && preset.scopes.includes(scope.type) && scope.type !== 'global') {
        draft.value.target_type = scope.type
        if (targetOptions.value.some(item => item.id === scope.id)) draft.value.scope_ids = [scope.id]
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
            <h3 id="grant-step-role"><span class="step-no">2</span>授予什么角色</h3>
            <el-input v-if="pickingRole || !role" v-model="roleSearch" :prefix-icon="Search" clearable placeholder="搜索角色或能力" aria-label="搜索角色" class="role-search" />
          </div>
          <div v-if="role && !pickingRole" class="role-chosen">
            <div class="role-chosen-main">
              <span class="role-chosen-title"><strong>{{ role.name }}</strong><span class="role-chosen-line">{{ roleLineTitle }}</span>
                <el-tag v-if="role.production_only" type="danger" size="small" effect="plain">仅生产</el-tag></span>
              <span class="role-chosen-desc">{{ role.description }}</span>
            </div>
            <el-button link type="primary" :disabled="busy" @click="pickingRole = true">更换角色</el-button>
          </div>
          <template v-else>
          <div v-for="group in groups" :key="group.key" class="role-line">
            <h4>{{ group.title }}<small>{{ group.hint }}</small></h4>
            <div class="role-cards">
              <button v-for="item in group.roles" :key="item.code" type="button" class="role-card" :class="{ selected: draft.role === item.code }"
                :aria-pressed="draft.role === item.code" :data-role="item.code" :disabled="busy" @click="chooseRole(item)">
                <span class="role-card-head">
                  <strong>{{ item.name }}</strong>
                  <span v-if="!item.builtin" class="role-card-badge">自定义</span>
                  <el-icon v-if="draft.role === item.code" class="role-card-check" aria-hidden="true"><Check /></el-icon>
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

        <section v-if="role" class="grant-step" aria-labelledby="grant-step-scope">
          <div class="grant-step-head">
            <h3 id="grant-step-scope"><span class="step-no">3</span>在哪里生效</h3>
            <el-radio-group v-if="targetTypes.length > 1" :model-value="draft.target_type" size="small" aria-label="授权范围类型"
              @update:model-value="changeTargetType($event as GrantScope)">
              <el-radio-button v-for="type in targetTypes" :key="type" :value="type">按{{ scopeLabels[type] }}</el-radio-button>
            </el-radio-group>
          </div>
          <p v-if="global" class="grant-global">全平台生效：在所有项目与环境中适用。</p>
          <template v-else>
            <div class="grant-targets">
              <el-select v-model="draft.scope_ids" :aria-label="'授权' + scopeLabels[draft.target_type]" multiple filterable
                :placeholder="targetOptions.length ? `选择一个或多个${scopeLabels[draft.target_type]}` : `没有可授予此角色的${scopeLabels[draft.target_type]}`"
                :disabled="!targetOptions.length">
                <el-option v-for="item in targetOptions" :key="item.id" :value="item.id" :label="targetLabel(item)">
                  <span class="target-option">
                    <span>{{ targetLabel(item) }}</span>
                    <el-tag v-if="item.production" type="danger" size="small" effect="plain">生产</el-tag>
                    <small v-if="targetNote(item)">{{ targetNote(item) }}</small>
                  </span>
                </el-option>
              </el-select>
              <el-button v-if="targetOptions.length > 1 && targetOptions.length <= 50" link type="primary" @click="selectAllTargets">全选</el-button>
            </div>
            <p class="field-help">
              <template v-if="role.production_only">此角色只能授予生产{{ scopeLabels[draft.target_type] }}。</template>
              <template v-if="draft.target_type === 'environment'">按环境授权覆盖环境内全部命名空间，之后关联的命名空间自动生效。</template>
            </p>
          </template>
          <el-alert v-if="!role.production_only && productionTargets.length && role.scope_type === 'namespace'" type="warning" :closable="false" show-icon
            :title="`所选包含生产${scopeLabels[draft.target_type]}：发布、运维、回滚等操作还需对应的生产授权。`" />
        </section>

        <section class="grant-step" aria-labelledby="grant-step-expiry">
          <h3 id="grant-step-expiry"><span class="step-no">{{ role ? 4 : 3 }}</span>有效期与说明</h3>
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
          <p class="grant-formula">{{ draft.subject_ids.length }} 个账号 × {{ global ? '全平台' : `${draft.scope_ids.length} 个${scopeLabels[draft.target_type]}` }}<template v-if="pairs > 1">，共 {{ pairs }} 组</template></p>
          <p v-if="previewError" class="grant-preview-error" role="alert"><el-icon><WarningFilled /></el-icon>{{ previewError }}</p>
          <div v-if="preview?.skipped.length" class="grant-skipped">
            <p>{{ preview.skipped.length }} 组已有此授权，将跳过：</p>
            <ul>
              <li v-for="item in preview.skipped.slice(0, 6)" :key="item.subject_id + '-' + item.scope_id">{{ accountName(item.subject_id) }}<template v-if="item.scope_name"> · {{ item.scope_name }}</template></li>
              <li v-if="preview.skipped.length > 6" class="muted">还有 {{ preview.skipped.length - 6 }} 组</li>
            </ul>
          </div>
        </template>
        <div v-if="role" class="grant-role-summary">
          <h4>{{ role.name }}<el-tag v-if="role.production_only" type="danger" size="small" effect="plain">仅生产</el-tag></h4>
          <p>{{ role.description }}</p>
          <ul class="grant-caps">
            <li v-for="cap in role.capabilities" :key="cap"><el-icon aria-hidden="true"><Check /></el-icon>{{ cap }}</li>
          </ul>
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
.grant-targets { display: flex; align-items: center; gap: 8px; }
.grant-targets .el-select { flex: 1; min-width: 0; }
.target-option { display: flex; align-items: center; gap: 8px; min-width: 0; }
.target-option small { margin: 0 18px 0 auto; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.role-chosen {
  display: flex; align-items: center; gap: 12px; padding: 10px 12px; border: 1px solid var(--el-color-primary);
  border-radius: var(--hi-radius-sm); background: var(--el-color-primary-light-9);
}
.role-chosen-main { display: grid; flex: 1; gap: 4px; min-width: 0; }
.role-chosen-title { display: flex; align-items: center; gap: 8px; }
.role-chosen-title strong { font-size: var(--hi-type-body); font-weight: 600; color: var(--hi-text-1); }
.role-chosen-line { padding: 0 6px; border-radius: 4px; background: #fff; color: var(--el-color-primary-dark-2); font-size: 11px; line-height: 18px; }
.role-chosen-desc { color: var(--hi-text-2); font-size: var(--hi-type-caption); line-height: 1.5; }
.grant-global, .grant-empty { margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.grant-step .field-help { margin: 0; }
.grant-step .field-help:empty { display: none; }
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
.grant-preview-error { display: flex; align-items: center; gap: 6px; margin: 0; color: var(--el-color-danger); font-size: var(--hi-type-caption); }
.grant-skipped p { margin: 0 0 6px; color: var(--hi-warning-text); font-size: var(--hi-type-caption); }
.grant-skipped ul { display: grid; gap: 2px; margin: 0; padding-left: 16px; color: var(--hi-text-2); font-size: var(--hi-type-caption); }
.grant-role-summary { display: grid; gap: 6px; padding-top: 12px; border-top: 1px solid var(--hi-border-light); }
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
</style>
