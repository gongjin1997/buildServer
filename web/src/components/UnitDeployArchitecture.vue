<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { CircleCheck, CopyDocument, EditPen, Setting } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { BindingResource, CatalogUnit } from '@/api/models'
import type { DeploymentUnit, UnitBinding } from '@/api/services'
import { useDraft } from '@/composables/workflow'
import {
  bindingHint, deployArchitecture, deployArchCategoryLabels, deployArchInfoFields, deployArchParentType, newNameProblem, type DeployArchitectureItem,
} from '@/domain/deployArchitecture'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import ResourceMaintainDialog from './ResourceMaintainDialog.vue'

// One deployment unit's 部署架构, laid out like the reference platform's 资源绑定: 部署单元信息 and 部署单元关联资源 in two
// folding sections. A row binds by name: 编辑 picks instances of the 资源台账 or takes a new name, which the server
// registers as 待创建; 维护 fills in the bound resource's details on the spot; 检测 checks what the row binds. A binding
// names the resource itself, so a resource update reaches the unit through 配置生效.
const props = defineProps<{ environmentId: number; unit: DeploymentUnit; resources: BindingResource[]; writable: boolean; siblings?: CatalogUnit[] }>()
const emit = defineEmits<{ saved: [] }>()
const session = useSession()
const path = computed(() => '/api/environments/' + props.environmentId + '/units/' + props.unit.id)
const sections = ref(['info', 'resources'])

// 部署单元信息
const info = ref<Record<string, string>>({})
const { clean, dirty } = useDraft(info)
function resetInfo() {
  const own = props.unit.own_attributes || {}
  info.value = Object.fromEntries(deployArchInfoFields.map(({ key }) => [key, own[key] ?? '']))
  clean()
}
// A reload after saving a resource row keeps 部署单元信息 the user is still editing.
watch(() => props.unit, () => { if (!dirty.value) resetInfo() }, { immediate: true })
const inherited = (key: string) => props.unit.own_attributes?.[key] ? '' : String(props.unit.attributes?.[key] ?? '')
const savingInfo = ref(false)
async function saveInfo() {
  if (savingInfo.value) return
  if (!dirty.value) {
    ElMessage.info('数据未变化')
    return
  }
  savingInfo.value = true
  const attributes: Record<string, string> = { ...(props.unit.own_attributes || {}) }
  for (const { key } of deployArchInfoFields) {
    const value = String(info.value[key] ?? '').trim()
    if (value) attributes[key] = value
    else delete attributes[key]
  }
  attributes.containerType = 'cce'
  try {
    await api.put(path.value, { base_version: props.unit.base_version ?? props.unit.version, attributes })
    clean()
    ElMessage.success('部署单元信息已保存')
    emit('saved')
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '保存部署单元信息失败'))
  } finally {
    savingInfo.value = false
  }
}

// 部署单元关联资源
type Tone = 'success' | 'warning' | 'info' | 'danger' | 'primary'
interface Entry { id?: number; name: string }
interface Row extends DeployArchitectureItem {
  index: number
  entries: Entry[]
  state: { label: string; tone: Tone }
  log: string
  candidates: BindingResource[]
  own: UnitBinding[]
}
const byId = computed(() => new Map(props.resources.map(r => [r.id, r])))
const own = computed<UnitBinding[]>(() => (props.unit.bindings || []).filter(binding => !binding.architecture))
const fromApp = computed<UnitBinding[]>(() => (props.unit.bindings || []).filter(binding => binding.architecture))
const usable = computed(() => props.resources.filter(r => r.scope_type !== 'namespace' || r.scope_id === props.unit.namespace_id))
// Parents a bound child brings along (a schema's database), by type.
const derived = computed(() => {
  const out = new Map<string, BindingResource[]>()
  for (const binding of own.value) {
    let parent = byId.value.get(Number(binding.resource_id))?.parent_id
    while (parent) {
      const resource = byId.value.get(parent)
      if (!resource) break
      out.set(resource.type, [...(out.get(resource.type) || []).filter(r => r.id !== resource.id), resource])
      parent = resource.parent_id
    }
  }
  return out
})
/** Whether a resource sits under the parents the unit binds explicitly: the reference platform's application resources follow their parent. */
function underBoundParents(id: number, bindings: UnitBinding[]) {
  let parent = byId.value.get(id)?.parent_id
  while (parent) {
    const resource = byId.value.get(parent)
    if (!resource) return true
    const bound = bindings.filter(b => b.type === resource.type)
    if (bound.length && !bound.some(b => Number(b.resource_id) === resource.id)) return false
    parent = resource.parent_id
  }
  return true
}
const descends = (child: string, type: string): boolean => !!deployArchParentType[child] && (deployArchParentType[child] === type || descends(deployArchParentType[child], type))
/** The reference platform shows the bound resource's own status: the latest check of it from this environment, else the ledger's. */
function checkStatus(b: UnitBinding) {
  if (b.check_status && b.check_status !== 'untested') return b.check_status
  return byId.value.get(Number(b.resource_id))?.check_status || 'untested'
}
function bindingState(bindings: UnitBinding[]): { state: Row['state']; log: string } {
  const pending = bindings.map(b => byId.value.get(Number(b.resource_id))).filter(r => r?.missing?.length)
  if (pending.length) return { state: { label: '待创建', tone: 'warning' }, log: pending.map(r => r!.name + ' 待补充：' + r!.missing!.join('、')).join('；') }
  const failed = bindings.filter(b => checkStatus(b) === 'failed')
  if (failed.length) return { state: { label: '检测失败', tone: 'danger' }, log: failed.map(b => b.check_message || '').filter(Boolean).join('；') || '资源检测未通过，请重新检测查看原因' }
  if (bindings.every(b => checkStatus(b) === 'success')) return { state: { label: '检测通过', tone: 'success' }, log: '' }
  return { state: { label: '未检测', tone: 'info' }, log: '' }
}
const rows = computed<Row[]>(() => deployArchitecture.map((item, i) => {
  const candidates = item.type ? usable.value.filter(r => r.type === item.type && underBoundParents(r.id, own.value)) : []
  const base = { ...item, index: i + 1, candidates, own: [] as UnitBinding[], log: '' }
  if (item.fixed) {
    const name = item.fixed === 'cluster' ? props.unit.cluster_name : item.fixed === 'namespace' ? props.unit.namespace_name : props.unit.image_pull_secret
    return { ...base, entries: name ? [{ name: String(name) }] : [], state: { label: item.fixed === 'secret' ? '随命名空间' : '随部署位置', tone: 'info' as const } }
  }
  const mine = own.value.filter(b => b.type === item.type)
  if (mine.length) {
    const { state, log } = bindingState(mine)
    return { ...base, own: mine, log, state, entries: mine.map(b => ({ id: Number(b.resource_id), name: String(b.name ?? '') })) }
  }
  const app = fromApp.value.filter(b => b.type === item.type)
  if (app.length) return { ...base, entries: app.map(b => ({ name: String(b.name ?? '') })), state: { label: '沿用应用', tone: 'info' as const } }
  const brought = derived.value.get(item.type || '') || []
  if (brought.length) return { ...base, entries: brought.map(r => ({ id: r.id, name: r.name })), state: { label: '随下级带出', tone: 'info' as const } }
  return { ...base, entries: [], state: { label: '待关联', tone: 'warning' as const } }
}))
const linked = computed(() => rows.value.filter(row => row.entries.length).length)
const busy = ref(false)
const canMaintain = computed(() => session.can('resource.manage'))

// 修改资源绑定: one row's names — instances of the 资源台账, or new names the server registers.
const editing = ref<Row>()
const selection = ref<(number | string)[]>([])
const editError = ref('')
const editOpen = computed({ get: () => !!editing.value, set: (value: boolean) => { if (!value) editing.value = undefined } })
function edit(row: Row) {
  editing.value = row
  editError.value = ''
  selection.value = row.own.map(b => Number(b.resource_id))
}
/** The unit's bindings with one type replaced. Application resources under a replaced parent are dropped, as the reference platform
 * rebinds a parent's children with it; parents come first so a dropped schema is gone before its users are checked. */
function replaced(type: string, picked: (number | string)[]) {
  let next: UnitBinding[] = [
    ...own.value.filter(b => b.type !== type),
    ...picked.map(value => typeof value === 'number'
      ? { resource_id: value, type, name: byId.value.get(value)?.name, alias: own.value.find(b => b.resource_id === value)?.alias }
      : { type, name: value }),
  ]
  let removed = 0
  for (const child of ['gauss_schema', 'gauss_user'].filter(child => descends(child, type))) {
    const kept = next.filter(b => b.type !== child || !b.resource_id || underBoundParents(Number(b.resource_id), next))
    removed += next.length - kept.length
    next = kept
  }
  return { next, removed }
}
const payload = (bindings: UnitBinding[]) => bindings.map(b => b.resource_id ? { resource_id: b.resource_id, alias: b.alias || undefined } : { type: b.type, name: b.name })
async function saveEdit() {
  const row = editing.value
  if (busy.value || !row?.type) return
  const names = selection.value.map(value => typeof value === 'string' ? value.trim() : value).filter(value => value !== '')
  // A name typed for an instance that exists binds that instance.
  const picked = names.map(value => typeof value === 'string' ? row.candidates.find(r => r.name === value)?.id ?? value : value)
  const bad = picked.filter((value): value is string => typeof value === 'string').map(value => [value, newNameProblem(row.type!, value)]).find(([, problem]) => problem)
  if (bad) {
    editError.value = `名称 ${bad[0]} 无效：${bad[1]}`
    return
  }
  const before = row.own.map(b => Number(b.resource_id))
  if (picked.length === before.length && picked.every((value, i) => value === before[i])) {
    ElMessage.info('数据未变化')
    editing.value = undefined
    return
  }
  busy.value = true
  editError.value = ''
  const { next, removed } = replaced(row.type, picked)
  const created = picked.filter(value => typeof value === 'string')
  try {
    await api.put(path.value, { base_version: props.unit.base_version ?? props.unit.version, bindings: payload(next) })
    editing.value = undefined
    const done = picked.length ? '已关联 ' + row.key : '已取消关联 ' + row.key
    const notes = [created.length ? `已在资源台账登记 ${created.join('、')}，可点「维护」补充详情` : '', removed ? `移除 ${removed} 项不属于新上级的应用资源` : ''].filter(Boolean)
    ElMessage.success(notes.length ? done + '；' + notes.join('；') : done)
    emit('saved')
  } catch (reason) {
    editError.value = errorMessage(reason, '保存关联资源失败')
  } finally {
    busy.value = false
  }
}

// 维护: the details of what a row binds.
const maintaining = ref<number[]>()
const maintainOpen = computed({ get: () => !!maintaining.value, set: (value: boolean) => { if (!value) maintaining.value = undefined } })
function maintain(row: Row) {
  const ids = row.own.map(b => Number(b.resource_id))
  if (ids.length) maintaining.value = ids
}

async function check(row: Row) {
  const bindings = row.own.filter(b => b.has_check_permission)
  if (busy.value || !bindings.length) return
  busy.value = true
  try {
    const results = await Promise.all(bindings.map(b => api.post<{ status: string; message?: string }>(path.value + '/bindings/' + b.resource_id + '/check', {})))
    const failed = results.filter(r => r.status === 'failed')
    if (failed.length) ElMessage.warning(row.key + ' 检测失败：' + (failed[0]!.message || '请查看异常日志'))
    else ElMessage.success(row.key + ' 检测通过')
    emit('saved')
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '资源检测失败'))
    emit('saved')
  } finally {
    busy.value = false
  }
}

// Copy to the other units of the same application, as the reference platform seeds a new DU from a sibling of its product.
const copying = ref(false)
const copy = ref({ targets: [] as number[], info: true, resources: true })
async function submitCopy() {
  if (busy.value || !copy.value.targets.length || !(copy.value.info || copy.value.resources)) return
  busy.value = true
  try {
    const result = await api.post<{ updated: number; skipped: { name?: string; reason: string }[] }>(path.value + '/architecture/copy', copy.value)
    copying.value = false
    if (result.skipped.length) ElMessage.warning(`已复制到 ${result.updated} 个部署单元；${result.skipped.length} 个未处理：${result.skipped.map(s => (s.name ? s.name + ' ' : '') + s.reason).join('；')}`)
    else ElMessage.success(`已复制到 ${result.updated} 个部署单元`)
    emit('saved')
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '复制部署架构失败'))
  } finally {
    busy.value = false
  }
}
function openCopy() {
  copy.value = { targets: (props.siblings || []).map(unit => unit.id), info: true, resources: true }
  copying.value = true
}
</script>

<template>
  <div class="deploy-arch">
    <el-collapse v-model="sections" class="deploy-arch-sections">
      <el-collapse-item name="info">
        <template #title><span class="deploy-arch-section-title"><h3 id="deploy-arch-info-title">部署单元信息</h3></span></template>
        <form class="deploy-arch-fields" aria-labelledby="deploy-arch-info-title" @submit.prevent="saveInfo">
          <label>
            <span>{{ deployArchInfoFields[0].label }}</span>
            <el-input v-model="info.appId" :disabled="!writable || savingInfo" maxlength="128" :placeholder="inherited('appId') || '例如 00000000000000000000000000000505'" />
          </label>
          <label>
            <span>运行时容器类型</span>
            <el-input model-value="cce" disabled aria-label="运行时容器类型" />
          </label>
          <label>
            <span>{{ deployArchInfoFields[1].label }}</span>
            <el-input v-model="info.opAccount" :disabled="!writable || savingInfo" maxlength="128" :placeholder="inherited('opAccount') || '例如 op_hah'" />
          </label>
          <div class="deploy-arch-info-actions">
            <el-button v-if="writable" type="primary" native-type="submit" :loading="savingInfo">保存</el-button>
            <el-button v-if="writable && siblings?.length" link type="primary" :icon="CopyDocument" :disabled="busy || dirty"
              :title="dirty ? '请先保存部署单元信息' : '把本单元的部署架构复制到同一应用的其他部署单元'" @click="openCopy">复制到同应用单元</el-button>
          </div>
        </form>
      </el-collapse-item>
      <el-collapse-item name="resources">
        <template #title>
          <span class="deploy-arch-section-title">
            <h3 id="deploy-arch-resources-title">部署单元关联资源</h3>
            <span class="deploy-arch-summary"><strong>{{ linked }}</strong> / {{ rows.length }} 项已关联 · 资源更新后经「配置生效」下发</span>
          </span>
        </template>
        <el-table :data="rows" row-key="key" class="deploy-arch-table" aria-labelledby="deploy-arch-resources-title">
          <el-table-column label="序号" prop="index" width="58" align="center" />
          <el-table-column label="操作" width="116" align="center" header-align="center" class-name="deploy-arch-ops">
            <template #default="{ row }">
              <span v-if="!(row as Row).fixed && writable" class="deploy-arch-icons">
                <el-tooltip content="编辑关联" placement="top" :show-after="300">
                  <el-button link type="primary" :icon="EditPen" :aria-label="'编辑关联 ' + (row as Row).key" :disabled="busy" @click="edit(row as Row)" />
                </el-tooltip>
                <el-tooltip v-if="canMaintain" :content="(row as Row).own.length ? '维护资源详情' : '先关联资源再维护'" placement="top" :show-after="300">
                  <el-button link type="primary" :icon="Setting" :aria-label="'维护 ' + (row as Row).key" :disabled="busy || !(row as Row).own.length"
                    @click="maintain(row as Row)" />
                </el-tooltip>
                <el-tooltip content="检测" placement="top" :show-after="300">
                  <el-button link type="primary" :icon="CircleCheck" :aria-label="'检测 ' + (row as Row).key"
                    :disabled="busy || !(row as Row).own.some(b => b.has_check_permission)" @click="check(row as Row)" />
                </el-tooltip>
              </span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column label="类别" width="88"><template #default="{ row }">{{ deployArchCategoryLabels[(row as Row).category] }}</template></el-table-column>
          <el-table-column label="类型" min-width="128">
            <template #default="{ row }">
              <span class="deploy-arch-type"><span>{{ (row as Row).key }}</span><small>{{ (row as Row).label }}</small></span>
            </template>
          </el-table-column>
          <el-table-column label="名称" min-width="140">
            <template #default="{ row }">
              <span v-if="(row as Row).entries.length" class="deploy-arch-names">
                <span v-for="entry in (row as Row).entries" :key="entry.name">{{ entry.name }}</span>
              </span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="104">
            <template #default="{ row }"><el-tag size="small" :type="(row as Row).state.tone" effect="light">{{ (row as Row).state.label }}</el-tag></template>
          </el-table-column>
          <el-table-column label="异常日志" min-width="120">
            <template #default="{ row }"><span :class="(row as Row).log ? 'deploy-arch-log' : 'muted'">{{ (row as Row).log || '—' }}</span></template>
          </el-table-column>
        </el-table>
        <p class="deploy-arch-total">总条数：{{ rows.length }}</p>
      </el-collapse-item>
    </el-collapse>

    <el-dialog v-model="editOpen" :title="'修改资源绑定' + (editing ? ' · ' + editing.key : '')" width="min(560px, 94vw)" append-to-body>
      <div v-if="editing" class="deploy-arch-edit">
        <p class="deploy-arch-edit-type"><span>{{ editing.key }}</span><small>{{ deployArchCategoryLabels[editing.category] }} · {{ editing.label }}</small></p>
        <el-select v-model="selection" multiple filterable allow-create default-first-option :reserve-keyword="false" clearable
          :aria-label="'名称 ' + editing.key" placeholder="选择资源实例，或输入新名称后回车" :disabled="busy">
          <el-option v-for="r in editing.candidates" :key="r.id" :value="r.id" :label="r.name">
            <span>{{ r.name }}</span><small v-if="r.missing?.length" class="deploy-arch-pending">待创建</small>
          </el-option>
        </el-select>
        <p class="deploy-arch-hint">{{ bindingHint(editing.type || '') }}</p>
        <el-alert v-if="editError" :title="editError" type="error" :closable="false" show-icon />
      </div>
      <template #footer>
        <el-button :disabled="busy" @click="editing = undefined">取消</el-button>
        <el-button type="primary" :loading="busy" @click="saveEdit">确定</el-button>
      </template>
    </el-dialog>
    <ResourceMaintainDialog v-if="maintaining" v-model="maintainOpen" :resource-ids="maintaining" @saved="emit('saved')" />
    <el-dialog v-model="copying" title="复制部署架构到同应用单元" width="min(560px, 94vw)" append-to-body>
      <p class="deploy-arch-copy-note">把 {{ unit.name }} 的部署架构复制到同一应用的其他部署单元。关联资源只替换部署架构中的资源类型，目标单元的其他绑定保留。</p>
      <el-checkbox-group v-model="copy.targets" class="deploy-arch-copy-targets" aria-label="目标部署单元">
        <el-checkbox v-for="target in siblings" :key="target.id" :value="target.id">{{ target.name }}<small> · {{ target.namespace_name }}</small></el-checkbox>
      </el-checkbox-group>
      <div class="deploy-arch-copy-parts">
        <el-checkbox v-model="copy.info">部署单元信息</el-checkbox>
        <el-checkbox v-model="copy.resources">关联资源</el-checkbox>
      </div>
      <template #footer>
        <el-button :disabled="busy" @click="copying = false">取消</el-button>
        <el-button type="primary" :loading="busy" :disabled="!copy.targets.length || !(copy.info || copy.resources)" @click="submitCopy">复制到 {{ copy.targets.length }} 个单元</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.deploy-arch { display: grid; gap: 12px; min-width: 0; }
.deploy-arch h3 { margin: 0; font-size: var(--hi-type-body); font-weight: 600; color: var(--hi-text-1); }
.deploy-arch-sections { border-top: 0; border-bottom: 0; }
.deploy-arch-sections :deep(.el-collapse-item__header) { gap: 12px; height: 44px; border-bottom-color: var(--hi-border-light); }
.deploy-arch-sections :deep(.el-collapse-item__wrap) { border-bottom: 0; }
.deploy-arch-sections :deep(.el-collapse-item__content) { padding-bottom: 12px; }
.deploy-arch-fields { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)) auto; gap: 10px 14px; align-items: end; }
.deploy-arch-fields label { display: grid; gap: 6px; min-width: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.deploy-arch-info-actions { display: flex; align-items: center; gap: 4px 12px; flex-wrap: wrap; padding-bottom: 1px; }
.deploy-arch-info-actions .el-button + .el-button { margin-left: 0; }
.deploy-arch-section-title { display: flex; align-items: baseline; gap: 4px 12px; flex-wrap: wrap; min-width: 0; }
.deploy-arch-summary { color: var(--hi-text-3); font-size: var(--hi-type-caption); font-weight: normal; }
.deploy-arch-summary strong { color: var(--hi-text-1); font-weight: 600; font-variant-numeric: tabular-nums; }
.deploy-arch-icons { display: inline-flex; align-items: center; gap: 2px; }
.deploy-arch-icons .el-button + .el-button { margin-left: 0; }
.deploy-arch-icons :deep(.el-button) { padding: 4px; font-size: 16px; }
.deploy-arch-type { display: grid; min-width: 0; }
.deploy-arch-type small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.deploy-arch-names { display: grid; gap: 2px; }
.deploy-arch-log { color: var(--el-color-danger); font-size: var(--hi-type-caption); overflow-wrap: anywhere; }
.deploy-arch-total { margin: 8px 0 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); text-align: right; }
.deploy-arch-edit { display: grid; gap: 10px; }
.deploy-arch-edit .el-select { width: 100%; }
.deploy-arch-edit-type { display: grid; margin: 0; }
.deploy-arch-edit-type span { font-weight: 600; }
.deploy-arch-edit-type small, .deploy-arch-hint { color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 1.6; }
.deploy-arch-hint { margin: 0; }
.deploy-arch-pending { margin-left: 8px; color: var(--el-color-warning); }
.deploy-arch-copy-note { margin: 0 0 12px; color: var(--hi-text-2); font-size: var(--hi-type-label); line-height: 1.6; }
.deploy-arch-copy-targets { display: grid; gap: 4px; max-height: 280px; overflow: auto; padding: 8px 12px; border: 1px solid var(--hi-border-light); border-radius: var(--hi-radius-sm); }
.deploy-arch-copy-targets small { color: var(--hi-text-3); }
.deploy-arch-copy-parts { display: flex; gap: 16px; margin-top: 12px; }
@media (max-width: 1100px) {
  .deploy-arch-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 640px) {
  .deploy-arch-fields { grid-template-columns: minmax(0, 1fr); }
}
</style>
