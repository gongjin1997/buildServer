<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { Check, Delete, EditPen, Plus } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { DeploymentUnit, UnitBinding, UnitBindingOption } from "@/api/services"
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import type { ResourceDefinitions } from '@/domain/environmentInfrastructure'
import ResourceConfigKeys from './ResourceConfigKeys.vue'
import BindingCheckStatus from './BindingCheckStatus.vue'

// Ordered resource bindings of one deployment unit. Rows inherited from the application's deployment
// architecture are shown read-only; the unit's own rows are edited in place and saved together.
const props = defineProps<{ environmentId: number; unit: DeploymentUnit; resources: UnitBindingOption[] }>()
const emit = defineEmits<{ saved: [record: DeploymentUnit] }>()
const session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId + '/units/' + props.unit.id)
const record = ref<DeploymentUnit>(props.unit)
const draft = ref<UnitBinding[]>([])
const busy = ref(false)
const error = ref('')
const editingIndex = ref<number>()
const pendingChecks = ref(new Set<string>())
const checkErrors = ref<Record<string, string>>({})
const needs = ref<string[]>([])
const needForm = ref(false), needType = ref(''), needName = ref('')
const bindingType = ref('')
const definitions = shallowRef<ResourceDefinitions>()
const definitionError = ref('')
const controller = new AbortController()
async function loadTypes() {
  definitionError.value = ''
  try { definitions.value = await api.get<ResourceDefinitions>('/api/resource-types', {}, controller.signal) }
  catch (reason) { if (!controller.signal.aborted) definitionError.value = errorMessage(reason, '资源定义加载失败') }
}
onMounted(loadTypes)
onScopeDispose(() => controller.abort())
const { clean, dirty } = useDraft(computed(() => ({bindings:draft.value, needs:needs.value})), {canNavigate: () => !busy.value})

defineExpose({ dirty })

const appResourceTypes = new Set(['gauss_db', 'gauss_user', 'gauss_schema', 'image_secret', 'namespace', 'kafka_app'])
function typeLabel(type?: string) {
  return type ? definitions.value?.types?.[type]?.label || type : '—'
}
function categoryLabel(type?: string) {
  return type ? appResourceTypes.has(type) ? '应用资源' : '基础设施' : ''
}
const candidates = computed(() => props.resources.filter((r) => r.scope_type !== 'namespace' || r.scope_id === record.value.namespace_id))
const lookup = (id?: number) => candidates.value.find((r) => r.id === id)
const writable = computed(() => record.value.permissions?.['service.config'] ?? session.scoped('namespace', record.value.namespace_id, 'service.config'))
const inherited = computed<UnitBinding[]>(() => (record.value.bindings || []).filter((row: UnitBinding) => row.architecture))
const rows = computed(() => [...draft.value, ...inherited.value])
const requiredRows = computed(() => {
  const inherited = (record.value.resource_needs || []).filter(r => r.source !== '部署单元')
  const inheritedKeys = new Set(inherited.map(r => r.key))
  return [...inherited, ...needs.value.filter(k => !inheritedKeys.has(k)).map(key => {
    const [type, name] = key.split('/')
    return { key, type, name, source: '部署单元', bound: false }
  })].map(r => ({ ...r, bound: ['cluster','namespace','image_secret'].includes(r.type) ? r.bound : rows.value.some(b =>
    (lookup(b.resource_id)?.type || b.type) === r.type && (!r.name || b.alias === r.name || lookup(b.resource_id)?.name === r.name || b.name === r.name)) }))
})
const eligibleResources = computed(() => candidates.value.filter(r => !bindingType.value || r.type === bindingType.value))
function declareNeed() {
  const k = [needType.value, needName.value.trim()].filter(Boolean).join('/')
  if (!needType.value || needName.value.includes('/') || requiredRows.value.some(row => row.key === k)) { error.value = '请选择资源类型，并确保名称和资源要求有效且唯一。'; return }
  needs.value.push(k)
  needForm.value = false
  error.value = ''
}
function reorder(index: number, direction: number) {
  const row = draft.value[index], type = lookup(row.resource_id)?.type
  if (!type) return
  let other = index + direction
  while (other >= 0 && other < draft.value.length && lookup(draft.value[other].resource_id)?.type !== type) other += direction
  if (other >= 0 && other < draft.value.length) {
    draft.value[index] = draft.value[other]
    draft.value[other] = row
    editingIndex.value = undefined
  }
}
function canMove(index: number, direction: number) {
  const type = lookup(draft.value[index]?.resource_id)?.type
  return type && draft.value.some((b,i) => (direction < 0 ? i < index : i > index) && lookup(b.resource_id)?.type === type)
}
const checkScope = computed(() => base.value + '/bindings/')
const checking = computed(() => [...pendingChecks.value].some((key) => key.startsWith(checkScope.value)))

function stored(source: DeploymentUnit) {
  return (source.bindings || []).filter((row: UnitBinding) => !row.architecture)
    .map(({ resource_id, alias, version, pinned }: UnitBinding) => ({ resource_id, alias, version, pinned: !!pinned }))
}
function reset() {
  editingIndex.value = undefined
  bindingType.value = ''
  needForm.value = false
  needs.value = [...(record.value.unit_resource_requirements || [])]
  draft.value = stored(record.value)
  clean()
}
watch(() => props.unit, (next) => {
  record.value = next
  checkErrors.value = {}
  error.value = ''
  reset()
}, { immediate: true })

function checkKey(binding: UnitBinding) {
  return checkScope.value + binding.resource_id + '/' + binding.version
}
function samePin(left: UnitBinding, right: UnitBinding) {
  return left.resource_id === right.resource_id && left.version === right.version
}
function savedBinding(binding: UnitBinding): UnitBinding | undefined {
  return record.value.bindings?.find((row: UnitBinding) => samePin(row, binding) && !!row.architecture === !!binding.architecture
    && (row.alias ?? '') === (binding.alias ?? ''))
}
function canCheck(binding: UnitBinding) {
  const same = draft.value.filter((row) => row.resource_id === binding.resource_id).length
  return writable.value && !!binding.version && savedBinding(binding)?.has_check_permission === true
    && same === (binding.architecture ? 0 : 1)
}
function name(binding: UnitBinding) {
  return lookup(binding.resource_id)?.name
    || record.value.bindings?.find((row: UnitBinding) => row.resource_id === binding.resource_id)?.name
    || '资源 #' + binding.resource_id
}
/** A newly chosen resource is followed, as XAC binds the resource itself. */
function follow(binding: UnitBinding) {
  binding.version = lookup(binding.resource_id)?.version
  binding.pinned = false
}
/** Freezes the binding at the version it renders today; isolation and rollback keep exact versions this way. */
function pin(binding: UnitBinding) {
  binding.pinned = true
}
function add(type = '', alias = '') {
  bindingType.value = type
  draft.value.push({ resource_id: undefined, alias, pinned: false })
  editingIndex.value = draft.value.length - 1
}
function remove(index: number) {
  draft.value.splice(index, 1)
  editingIndex.value = undefined
}
async function check(binding: UnitBinding) {
  const key = checkKey(binding)
  if (busy.value || pendingChecks.value.has(key) || !canCheck(binding)) return
  const scope = checkScope.value
  const revision = { resource_id: binding.resource_id, version: binding.version }
  pendingChecks.value.add(key)
  delete checkErrors.value[key]
  try {
    const result = await api.post<{status: string; message?: string; checked_at?: string}>(scope + revision.resource_id + '/check', { version: revision.version })
    if (checkScope.value === scope) {
      record.value = { ...record.value, bindings: record.value.bindings.map((row: UnitBinding) => samePin(row, revision) ? {
        ...row, check_status: result.status, check_message: result.message, checked_at: result.checked_at,
      } : row) }
    }
  } catch (reason) {
    if (checkScope.value === scope) checkErrors.value[key] = reason instanceof Error ? reason.message : '资源检测请求失败'
  } finally {
    pendingChecks.value.delete(key)
  }
}
async function save() {
  if (busy.value || checking.value || !writable.value || !dirty.value) return
  if (draft.value.some((binding) => !binding.resource_id)) {
    error.value = '请选择每项绑定的资源，或移除未填写的绑定。'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const saved = await api.put<Partial<DeploymentUnit>>(base.value, {
      base_version: record.value.base_version ?? record.value.version,
      ...(JSON.stringify(needs.value) !== JSON.stringify(record.value.unit_resource_requirements || []) && { unit_resource_requirements: needs.value }),
      bindings: draft.value.map(({ resource_id, alias, version, pinned }) => pinned
        ? { resource_id, version, alias: alias?.trim() || undefined }
        : { resource_id, follow: true, alias: alias?.trim() || undefined }),
    })
    record.value = { ...record.value, ...saved }
    reset()
    emit('saved', record.value)
    ElMessage.success('资源绑定已保存')
  } catch (e) {
    error.value = errorMessage(e, '保存资源绑定失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="unit-bindings stack">
    <div class="panel-heading">
      <div>
        <h3>资源绑定</h3>
        <p class="muted">{{ record.mode === 'image_only' ? '登记此单元依赖的资源。当前发布模式只更新镜像；接管工作负载后使用绑定渲染配置。' : '为当前单元选择资源实例，绑定跟随资源当前版本，资源更新后经「配置生效」下发；需要冻结时可固定版本。同类型数据库可按使用顺序绑定多份。' }}</p>
      </div>
      <div class="table-actions">
      <el-button v-if="writable" :disabled="busy || !definitions?.types" @click="needForm = true; needType = ''; needName = ''">添加资源要求</el-button>
      <el-button v-if="writable && candidates.length" type="primary" :disabled="busy" :icon="Plus" @click="add()">绑定实例</el-button>
      <RouterLink v-else-if="!candidates.length && session.can('resource.view')"
        :to="{ path: '/environments/' + environmentId, query: { tab: 'infra', panel: 'resources' } }">前往环境资源台账</RouterLink>
      </div>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <el-alert v-if="definitionError" :title="definitionError" type="error" :closable="false"><el-button link @click="loadTypes">重试</el-button></el-alert>
    <form v-if="needForm" class="need-form" @submit.prevent="declareNeed">
      <label>所需资源类型<select v-model="needType" aria-label="所需资源类型" required>
        <option value="" disabled>选择类型</option><option v-for="(def, type) in definitions?.types" :key="type" :value="type">{{ def.label }}</option>
      </select></label>
      <label>实例名或别名（可选）<el-input v-model="needName" aria-label="所需实例名或别名" maxlength="128" placeholder="留空表示任一该类型实例" /></label>
      <div class="table-actions"><el-button @click="needForm = false">取消</el-button><el-button type="primary" native-type="submit">加入要求</el-button></div>
    </form>
    <ul v-if="requiredRows.length" class="unit-needs" aria-label="本单元所需资源">
      <li v-for="r in requiredRows" :key="r.key"><strong>{{ typeLabel(r.type) }}<template v-if="r.name"> / {{ r.name }}</template></strong>
        <small>{{ r.source }}</small><el-tag size="small" :type="r.bound ? 'success' : 'warning'">{{ r.bound ? '已满足' : '待绑定' }}</el-tag>
        <el-button v-if="!r.bound && writable && candidates.some(c => c.type === r.type)" link type="primary" @click="add(r.type, r.name)">选择实例</el-button>
        <RouterLink v-else-if="!r.bound && session.can('resource.manage') && definitions?.types?.[r.type]" :to="{path:'/environments/'+environmentId,query:{tab:'infra',panel:'resources',type:r.type}}">登记实例</RouterLink>
        <el-button v-if="writable && r.source === '部署单元'" link :disabled="busy" :aria-label="'移除要求 ' + r.key" @click="needs = needs.filter(k => k !== r.key)">移除要求</el-button>
      </li>
    </ul>
    <div v-if="rows.length" class="env-sheet-scroll"><table class="env-sheet binding-sheet">
      <thead><tr><th scope="col">资源名称</th><th scope="col">资源类型</th><th scope="col">用途 / 别名</th><th scope="col">版本</th><th scope="col">检测结果</th><th v-if="writable" scope="col" class="action-column">操作</th></tr></thead>
      <tbody>
        <tr v-for="(binding, index) in rows" :key="binding.architecture ? 'app-' + binding.resource_id : 'unit-' + index">
          <th scope="row">
            <el-select v-if="editingIndex === index && !binding.architecture" v-model="binding.resource_id" aria-label="绑定资源" placeholder="选择资源"
              filterable :disabled="busy || !writable" @change="follow(binding)">
              <el-option v-if="binding.resource_id && !lookup(binding.resource_id)" :value="binding.resource_id" :label="name(binding)" disabled />
              <el-option v-for="resource in eligibleResources" :disabled="rows.some(other => other !== binding && other.resource_id === resource.id)" :key="resource.id" :value="resource.id" :label="resource.name + ' · ' + typeLabel(resource.type)" />
            </el-select>
            <span v-else>{{ binding.resource_id ? name(binding) : '待选择资源' }}</span>
            <ResourceConfigKeys v-if="definitions" :items="definitions.config_keys?.[lookup(binding.resource_id)?.type || binding.type || ''] || []" />
            <small v-if="binding.architecture" class="binding-origin">继承应用部署架构</small>
          </th>
          <td data-label="资源类型">
            <span>{{ typeLabel(lookup(binding.resource_id)?.type || binding.type) }}</span>
            <el-tag v-if="lookup(binding.resource_id)?.type || binding.type" size="small" effect="plain" class="ml-6">
              {{ categoryLabel(lookup(binding.resource_id)?.type || binding.type) }}
            </el-tag>
          </td>
          <td data-label="用途 / 别名"><el-input v-if="editingIndex === index && !binding.architecture" v-model="binding.alias" placeholder="用途或别名"
            aria-label="资源用途或别名" maxlength="63" :disabled="busy || !writable" /><span v-else>{{ binding.alias || '—' }}</span></td>
          <td data-label="版本">
            <template v-if="binding.version">
              <el-tag v-if="binding.pinned" size="small" effect="plain" type="warning" class="version">固定 v{{ binding.version }}</el-tag>
              <span v-else class="version" title="跟随资源的当前版本">跟随 · v{{ binding.version }}</span>
            </template>
            <span v-else class="version muted">—</span>
            <template v-if="!binding.architecture && writable && binding.resource_id">
              <el-button v-if="binding.pinned" link type="primary" :disabled="busy" @click="follow(binding)">改为跟随</el-button>
              <el-button v-else-if="binding.version" link :disabled="busy" @click="pin(binding)">固定版本</el-button>
            </template>
          </td>
          <td data-label="检测结果"><BindingCheckStatus v-if="binding.resource_id && binding.version" :name="name(binding)" :version="binding.version"
            :status="savedBinding(binding)?.check_status" :message="savedBinding(binding)?.check_message"
            :checked-at="savedBinding(binding)?.checked_at" :unsaved="!savedBinding(binding)" :can-check="canCheck(binding)"
            :checking="pendingChecks.has(checkKey(binding))" :error="checkErrors[checkKey(binding)]" :disabled="busy" @check="check(binding)" />
            <span v-else class="muted">待保存</span></td>
          <td v-if="writable" data-label="操作">
            <div v-if="!binding.architecture" class="row-icons">
              <el-button v-if="editingIndex !== index" link :icon="EditPen" :aria-label="'编辑绑定 ' + name(binding)" title="编辑绑定" :disabled="busy" @click="bindingType = ''; editingIndex = index" />
              <el-button v-else link type="primary" :icon="Check" title="完成行编辑" aria-label="完成行编辑" :disabled="busy || !binding.resource_id" @click="editingIndex = undefined" />
              <el-button v-if="canMove(index, -1)" link :disabled="busy" aria-label="上移同类型实例" @click="reorder(index,-1)">上移</el-button>
              <el-button v-if="canMove(index, 1)" link :disabled="busy" aria-label="下移同类型实例" @click="reorder(index,1)">下移</el-button>
              <el-button link :icon="Delete" :aria-label="'移除绑定 ' + name(binding)" title="移除绑定" :disabled="busy" @click="remove(index)" />
            </div>
            <span v-else class="muted">由模板维护</span>
          </td>
        </tr>
      </tbody>
    </table></div>
    <p v-if="!rows.length" class="empty-binding">此单元尚未绑定实例</p>
    <footer v-if="writable && dirty" class="table-actions binding-save">
      <el-button :disabled="busy" @click="reset">撤销修改</el-button>
      <el-button type="primary" :disabled="checking" :loading="busy" @click="save">保存绑定</el-button>
    </footer>
  </section>
</template>

<style scoped>
.unit-bindings .panel-heading { margin: 0; align-items: flex-start; }
.unit-bindings h3 { margin: 0; }
.unit-bindings .panel-heading p { margin: 4px 0 0; font-size: 12px; }
.need-form,.unit-needs li { display:flex; flex-wrap:wrap; align-items:center; gap:8px 12px; }
.need-form { padding:12px; background:var(--hi-bg-soft); align-items:end; }
.need-form label { display:grid; gap:4px; min-width:0; flex:1 1 160px; }
.need-form select { width:100%; padding:6px; border:1px solid var(--hi-border); border-radius:4px; background:white; color:inherit; }
.unit-needs { list-style:none; padding:0; margin:0; }
.unit-needs li { padding:8px 0; border-bottom:1px solid var(--hi-border-light); }
.unit-needs small { color:var(--hi-text-2); }
.binding-origin { display: block; margin-top: 3px; color: var(--hi-text-3); font-weight: 400; }
.binding-sheet th, .binding-sheet td { padding: 8px 10px; }
.binding-sheet tbody th { min-width: min(140px, 18vw); }
.binding-sheet :is(.el-input, .el-select) { min-width: 112px; }
.binding-sheet .version { margin-right: 6px; }
.empty-binding { margin: 0; padding: 24px 12px; text-align: center; color: var(--hi-text-3); }
.ml-6 { margin-left: 6px; }
.binding-save { border-top: 1px solid var(--hi-border-light); padding-top: 14px; }
@media (max-width: 767px) {
  .binding-sheet td, .binding-sheet th { padding: 0; }
  .binding-sheet td:last-child { grid-column: 1 / -1; }
}
</style>
