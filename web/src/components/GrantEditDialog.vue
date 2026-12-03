<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Right, WarningFilled } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { BindingChange, BindingUpdated, GrantLimits } from '@/api/generated'
import type { Grant } from '@/api/models'
import { useDraft } from '@/composables/workflow'
import { grantChangeLabels, roleLine, roleLines, scopeLabels, type GrantCandidates, type GrantScope, type GrantTarget } from '@/domain/access'
import { errorMessage, formatValue } from '@/domain/format'
import EditorDialog from './EditorDialog.vue'
import GrantExpiryField from './GrantExpiryField.vue'

// Edits one grant: its role, where it applies with the optional limits, its expiry and note; the account stays. Each
// change is previewed on the server with the same checks as saving (rolled back), which lists what changes and says
// when an earlier revoked or expired grant of the account with the same role and scope is taken over.
const props = defineProps<{ grant: Grant }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [result: BindingUpdated] }>()

const candidates = ref<GrantCandidates>()
const loading = ref(true)
const loadError = ref('')
const current = props.grant.limits ?? {}
const form = ref({
  role: props.grant.role, scope_type: props.grant.scope_type as GrantScope,
  scope_id: props.grant.scope_type === 'global' ? undefined : props.grant.scope_id as number | undefined,
  namespace_ids: [...current.namespace_ids ?? []], project_ids: [...current.project_ids ?? []], app_ids: [...current.app_ids ?? []],
  expires_at: (props.grant.expires_at ?? null) as string | null, note: props.grant.note ?? '',
})
const busy = ref(false)
const error = ref('')
const preview = ref<BindingUpdated>()
const previewError = ref('')
const previewing = ref(false)
const { clean, allowed } = useDraft(form, { canNavigate: () => !busy.value })

const role = computed(() => candidates.value?.roles.find(item => item.code === form.value.role))
// A grant whose role can no longer be granted (retired, disabled or deleted) keeps its scope: only the expiry and
// note change, unless another role is chosen.
const locked = computed(() => !!candidates.value && form.value.role === props.grant.role && !role.value)
const roleGroups = computed(() => roleLines
  .map(line => ({ ...line, roles: (candidates.value?.roles ?? []).filter(item => roleLine(item) === line.key) }))
  .filter(group => group.roles.length))
const scopeTypes = computed<GrantScope[]>(() => role.value?.scopes ?? [form.value.scope_type])
const global = computed(() => form.value.scope_type === 'global')
const targetOptions = computed<GrantTarget[]>(() => {
  const type = form.value.scope_type
  if (!candidates.value || type === 'global') return []
  const all = candidates.value.targets[type] ?? []
  return role.value?.production_only ? all.filter(item => item.production) : all
})
const targetLabel = (item: GrantTarget) => (form.value.scope_type === 'namespace' && item.cluster_name ? `${item.cluster_name} / ${item.name}` : item.name)
const targetNote = (item: GrantTarget) => {
  if (form.value.scope_type === 'environment') return `${item.namespace_count ?? 0} 个命名空间`
  if (form.value.scope_type === 'namespace') return item.environment_name || '未关联环境'
  return ''
}
const productionTarget = computed(() => targetOptions.value.some(item => item.id === form.value.scope_id && item.production))
// Limits: some namespaces of one environment, and for roles that release or approve some projects or applications.
const limitScope = computed(() => form.value.scope_type === 'environment' || form.value.scope_type === 'namespace')
const limitNamespaces = computed(() => form.value.scope_type === 'environment' && form.value.scope_id
  ? (candidates.value?.targets.namespace ?? []).filter(item => item.environment_id === form.value.scope_id) : [])
const limitApps = computed(() => limitScope.value && role.value?.app_scoped ? candidates.value?.apps ?? [] : [])
const limitProjects = computed(() => candidates.value?.targets.project ?? [])
const limitable = computed(() => !locked.value && limitScope.value && (limitNamespaces.value.length > 0 || limitApps.value.length > 0))
const limitedByApp = computed(() => form.value.project_ids.length > 0 || form.value.app_ids.length > 0)
const targetReady = computed(() => locked.value || !!role.value && (global.value || targetOptions.value.some(item => item.id === form.value.scope_id)))
const ready = computed(() => targetReady.value && form.value.expires_at !== '')
const unchanged = computed(() => !!preview.value && !preview.value.changes.length)

function changeScopeType(type: GrantScope) {
  if (type === form.value.scope_type) return
  form.value.scope_type = type
  form.value.scope_id = undefined
}
// The scope follows the role: a scope type it accepts, production targets for production-only roles, and
// application limits only for roles that release or approve.
watch(() => form.value.role, () => {
  const next = role.value
  if (!next) return
  if (!next.scopes.includes(form.value.scope_type)) changeScopeType(next.scopes[0]!)
  if (!global.value && !targetOptions.value.some(item => item.id === form.value.scope_id)) form.value.scope_id = undefined
  if (!next.app_scoped) {
    form.value.project_ids = []
    form.value.app_ids = []
  }
})
watch(() => [form.value.scope_type, form.value.scope_id], () => {
  const allowed = new Set(limitNamespaces.value.map(item => item.id))
  const kept = form.value.namespace_ids.filter(id => allowed.has(id))
  if (kept.length !== form.value.namespace_ids.length) form.value.namespace_ids = kept
})

function body(extra: Record<string, unknown> = {}) {
  const value = form.value
  const common = { expires_at: value.expires_at, note: value.note.trim(), ...extra }
  if (locked.value) return common
  const limits: GrantLimits = {}
  if (limitNamespaces.value.length && value.namespace_ids.length) limits.namespace_ids = value.namespace_ids
  if (limitApps.value.length && value.project_ids.length) limits.project_ids = value.project_ids
  if (limitApps.value.length && value.app_ids.length) limits.app_ids = value.app_ids
  return { role: value.role, scope_type: value.scope_type, scope_id: global.value ? 0 : value.scope_id,
    limits: Object.keys(limits).length ? limits : null, ...common }
}
let previewTimer: ReturnType<typeof setTimeout> | undefined
let previewRequest: AbortController | undefined
onScopeDispose(() => { clearTimeout(previewTimer); previewRequest?.abort() })
function schedulePreview() {
  clearTimeout(previewTimer)
  previewRequest?.abort()
  preview.value = undefined
  previewError.value = ''
  if (!ready.value || !candidates.value) return
  previewTimer = setTimeout(async () => {
    const request = new AbortController()
    previewRequest = request
    previewing.value = true
    try {
      const result = await api.put<BindingUpdated>(`/api/bindings/${props.grant.id}`, body({ preview: true }), request.signal)
      if (!request.signal.aborted) preview.value = result
    } catch (reason) {
      if (!request.signal.aborted) previewError.value = errorMessage(reason, '预检失败')
    } finally {
      if (!request.signal.aborted) previewing.value = false
    }
  }, 250)
}
watch(form, schedulePreview, { deep: true })

function changeValue(change: BindingChange, value: string | null) {
  if (value === null || value === '') return change.field === 'expires_at' ? '长期有效' : change.field === 'limits' ? '不限定' : '（空）'
  return change.field === 'expires_at' ? formatValue('expires_at', value) : value
}

onMounted(async () => {
  try {
    candidates.value = await api.get<GrantCandidates>('/api/bindings/candidates')
  } catch (reason) {
    loadError.value = errorMessage(reason, '授权候选加载失败')
  } finally {
    loading.value = false
    clean()
    schedulePreview()
  }
})

async function save() {
  if (busy.value || !ready.value || !preview.value?.changes.length) return
  busy.value = true
  error.value = ''
  try {
    const result = await api.put<BindingUpdated>(`/api/bindings/${props.grant.id}`, body())
    clean()
    open.value = false
    emit('saved', result)
    ElMessage.success(result.replaced_id ? '已恢复该账号此前相同的授权，原授权已撤销' : '授权已更新')
  } catch (reason) {
    error.value = errorMessage(reason, '更新授权失败')
    schedulePreview()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <EditorDialog v-model="open" presentation="modal" title="修改授权" :busy="busy" :error="error || loadError" :before-close="allowed"
    confirm-text="保存修改" :confirm-disabled="!ready || previewing || !preview?.changes.length" @save="save">
    <div v-loading="loading" class="grant-edit">
      <p class="grant-edit-account"><span>账号</span><strong>{{ grant.display_name || grant.username }}</strong><small v-if="grant.display_name">{{ grant.username }}</small></p>
      <el-form v-if="candidates" label-position="top" :disabled="busy" class="grant-edit-form" @submit.prevent>
        <el-form-item label="角色">
          <el-select v-model="form.role" aria-label="角色" filterable placeholder="选择角色">
            <el-option v-if="!candidates.roles.some(item => item.code === grant.role)" :value="grant.role" :label="(grant.role_name || grant.role) + '（不可再授予）'" disabled />
            <el-option-group v-for="group in roleGroups" :key="group.key" :label="group.title + ' · ' + group.hint">
              <el-option v-for="item in group.roles" :key="item.code" :value="item.code" :label="item.name">
                <span class="role-option"><span>{{ item.name }}</span><el-tag v-if="item.production_only" type="danger" size="small" effect="plain">仅生产</el-tag></span>
              </el-option>
            </el-option-group>
          </el-select>
          <p v-if="locked" class="field-help">此角色已不能再授予，只能修改有效期与说明；如需调整范围，请改选其他角色。</p>
          <p v-else-if="role?.description" class="field-help">{{ role.description }}</p>
        </el-form-item>

        <el-form-item v-if="!locked" label="授权范围">
          <div class="grant-edit-scope">
            <el-radio-group v-if="scopeTypes.length > 1" :model-value="form.scope_type" size="small" aria-label="授权范围类型"
              @update:model-value="changeScopeType($event as GrantScope)">
              <el-radio-button v-for="type in scopeTypes" :key="type" :value="type">按{{ scopeLabels[type] }}</el-radio-button>
            </el-radio-group>
            <p v-if="global" class="grant-edit-global">全平台生效：在所有项目与环境中适用。</p>
            <el-select v-else v-model="form.scope_id" :aria-label="'授权' + scopeLabels[form.scope_type]" filterable :disabled="!targetOptions.length"
              :placeholder="targetOptions.length ? `选择${role?.production_only ? '生产' : ''}${scopeLabels[form.scope_type]}` : `没有可授予此角色的${scopeLabels[form.scope_type]}`">
              <el-option v-for="item in targetOptions" :key="item.id" :value="item.id" :label="targetLabel(item)">
                <span class="target-option">
                  <span>{{ targetLabel(item) }}</span>
                  <el-tag v-if="item.production" type="danger" size="small" effect="plain">生产</el-tag>
                  <small v-if="targetNote(item)">{{ targetNote(item) }}</small>
                </span>
              </el-option>
            </el-select>
            <p class="field-help">
              <template v-if="role?.production_only">此角色只能授予生产{{ scopeLabels[form.scope_type] }}。</template>
              <template v-if="form.scope_type === 'environment'">按环境授权覆盖环境内全部命名空间，之后关联的命名空间自动生效。</template>
            </p>
            <el-alert v-if="role && !role.production_only && role.scope_type === 'namespace' && productionTarget" type="warning" :closable="false" show-icon
              :title="`所选为生产${scopeLabels[form.scope_type]}：授权后该账号能看到这个生产${scopeLabels[form.scope_type]}；发布、运维、回滚等操作还需对应的生产授权。`" />
          </div>
        </el-form-item>

        <el-form-item v-if="limitable" label="限定范围（可选）">
          <div class="grant-edit-limits">
            <label v-if="limitNamespaces.length">
              <span>只在这些命名空间</span>
              <el-select v-model="form.namespace_ids" aria-label="限定命名空间" multiple filterable collapse-tags collapse-tags-tooltip placeholder="不限，覆盖环境内全部命名空间">
                <el-option v-for="item in limitNamespaces" :key="item.id" :value="item.id" :label="(item.cluster_name ? item.cluster_name + ' / ' : '') + item.name" />
              </el-select>
            </label>
            <template v-if="limitApps.length">
              <label>
                <span>只发布 / 审批这些项目的应用</span>
                <el-select v-model="form.project_ids" aria-label="限定项目" multiple filterable collapse-tags collapse-tags-tooltip placeholder="不限项目">
                  <el-option v-for="item in limitProjects" :key="item.id" :value="item.id" :label="item.name" />
                </el-select>
              </label>
              <label>
                <span>或这些应用</span>
                <el-select v-model="form.app_ids" aria-label="限定应用" multiple filterable collapse-tags collapse-tags-tooltip placeholder="不限应用">
                  <el-option v-for="item in limitApps" :key="item.id" :value="item.id" :label="(item.display_name || item.name) + ' · ' + item.project_name" />
                </el-select>
              </label>
            </template>
          </div>
          <el-alert v-if="limitedByApp && role?.limited_dropped?.length" type="info" :closable="false" show-icon class="grant-edit-dropped"
            :title="'按应用限定后不授予：' + role.limited_dropped.join('、')" />
        </el-form-item>

        <el-form-item label="有效期"><GrantExpiryField v-model="form.expires_at" :current="grant.expires_at ?? null" :disabled="busy" /></el-form-item>
        <el-form-item label="说明"><el-input v-model="form.note" aria-label="授权说明" maxlength="512" placeholder="说明（可选）" /></el-form-item>
      </el-form>

      <section v-if="candidates" class="grant-edit-changes" aria-live="polite" aria-labelledby="grant-edit-changes-title">
        <h4 id="grant-edit-changes-title">修改内容</h4>
        <p v-if="previewError" class="grant-edit-error" role="alert"><el-icon aria-hidden="true"><WarningFilled /></el-icon>{{ previewError }}</p>
        <p v-else-if="!ready" class="muted">{{ targetReady ? '请选择到期日期' : '请选择授权对象' }}</p>
        <p v-else-if="!preview" class="muted">正在核对…</p>
        <p v-else-if="unchanged" class="muted">尚未修改</p>
        <template v-else>
          <ul>
            <li v-for="change in preview.changes" :key="change.field" :data-field="change.field">
              <span class="change-field">{{ grantChangeLabels[change.field] || change.field }}</span>
              <span class="change-from">{{ changeValue(change, change.from) }}</span>
              <el-icon aria-hidden="true"><Right /></el-icon><span class="visually-hidden">改为</span>
              <span class="change-to">{{ changeValue(change, change.to) }}</span>
            </li>
          </ul>
          <el-alert v-if="preview.replaced_id" type="info" :closable="false" show-icon
            :title="`该账号曾有相同的授权（#${preview.id}，已撤销或已过期）：保存后恢复那条授权并采用这里的有效期与说明，当前授权 #${grant.id} 随之撤销。`" />
        </template>
      </section>
    </div>
  </EditorDialog>
</template>

<style scoped>
.grant-edit { display: grid; gap: 14px; min-height: 240px; }
.grant-edit-account {
  display: flex; align-items: baseline; gap: 8px; margin: 0; padding: 10px 12px; border-radius: var(--hi-radius-sm);
  background: var(--hi-bg-soft); color: var(--hi-text-2); font-size: var(--hi-type-label);
}
.grant-edit-account strong { color: var(--hi-text-1); font-weight: 500; }
.grant-edit-account small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.grant-edit-form .el-select { width: 100%; }
.grant-edit-form .el-form-item { margin-bottom: 14px; }
.grant-edit-form .field-help { margin: 4px 0 0; }
.grant-edit-form .field-help:empty { display: none; }
.grant-edit-scope { display: grid; gap: 8px; width: 100%; min-width: 0; }
.grant-edit-scope .el-radio-group { justify-self: start; }
.grant-edit-global { margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.grant-edit-limits { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px 14px; width: 100%; }
.grant-edit-limits label { display: grid; gap: 6px; min-width: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); line-height: 1.5; }
.grant-edit-dropped { margin-top: 8px; }
.role-option, .target-option { display: flex; align-items: center; gap: 8px; min-width: 0; }
.target-option small { margin: 0 18px 0 auto; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.grant-edit-changes { display: grid; gap: 8px; padding: 12px 14px; border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius-sm); background: var(--hi-bg-soft); }
.grant-edit-changes h4 { margin: 0; font-size: var(--hi-type-label); font-weight: 600; color: var(--hi-text-2); }
.grant-edit-changes p { margin: 0; font-size: var(--hi-type-label); }
.grant-edit-changes ul { display: grid; gap: 6px; margin: 0; padding: 0; list-style: none; }
.grant-edit-changes li { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; font-size: var(--hi-type-label); line-height: 1.5; }
.change-field { flex: none; min-width: 60px; color: var(--hi-text-2); }
.change-from { color: var(--hi-text-3); text-decoration: line-through; overflow-wrap: anywhere; }
.change-to { color: var(--hi-text-1); font-weight: 500; overflow-wrap: anywhere; }
.grant-edit-changes .el-icon { color: var(--hi-text-3); }
.grant-edit-error { display: flex; align-items: center; gap: 6px; color: var(--el-color-danger); }
.visually-hidden { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
</style>
