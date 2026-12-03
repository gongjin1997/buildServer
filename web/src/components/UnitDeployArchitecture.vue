<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { CopyDocument } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { BindingResource, CatalogUnit } from '@/api/models'
import type { DeploymentUnit, UnitBinding } from '@/api/services'
import { useDraft } from '@/composables/workflow'
import { xacArchitecture, xacCategoryLabels, xacInfoFields, xacParentType, type XacArchitectureItem } from '@/domain/deployArchitecture'
import { errorMessage } from '@/domain/format'

// One deployment unit's 部署架构, laid out like XAC's 资源绑定 page: 部署单元信息 (项目ID, 运行时容器类型, OP账号,
// 模板租户) and 部署单元关联资源. As in XAC, a binding refers to the resource itself (it follows resource updates),
// the 状态 is the bound resource's own status with its 异常日志, application resources follow their parent, and a
// unit's 部署架构 can be copied to the other units of its application.
const props = defineProps<{ environmentId: number; unit: DeploymentUnit; resources: BindingResource[]; writable: boolean; siblings?: CatalogUnit[] }>()
const emit = defineEmits<{ saved: [] }>()
const path = computed(() => '/api/environments/' + props.environmentId + '/units/' + props.unit.id)

// 部署单元信息
const info = ref<Record<string, string>>({})
const { clean, dirty } = useDraft(info)
function resetInfo() {
  const own = props.unit.own_attributes || {}
  info.value = Object.fromEntries(xacInfoFields.map(({ key }) => [key, own[key] ?? '']))
  clean()
}
// A reload after saving a resource row keeps 部署单元信息 the user is still editing.
watch(() => props.unit, () => { if (!dirty.value) resetInfo() }, { immediate: true })
const inherited = (key: string) => props.unit.own_attributes?.[key] ? '' : String(props.unit.attributes?.[key] ?? '')
const savingInfo = ref(false)
async function saveInfo() {
  if (savingInfo.value || !dirty.value) return
  savingInfo.value = true
  const attributes: Record<string, string> = { ...(props.unit.own_attributes || {}) }
  for (const { key } of xacInfoFields) {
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
type Tone = 'success' | 'warning' | 'info' | 'danger'
interface Entry { id?: number; name: string; pinned?: boolean; version?: number }
interface Row extends XacArchitectureItem {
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
// Parents a bound child brings along (gauss_user → gauss_schema → gauss_db, kafka_app → kafka), by type.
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
/** Whether a resource sits under the parents the unit binds explicitly: XAC's application resources follow their parent. */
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
const descends = (child: string, type: string): boolean => !!xacParentType[child] && (xacParentType[child] === type || descends(xacParentType[child], type))
/** XAC shows the bound resource's own status: this unit's latest check of it, else (for a binding that follows the
 * resource) the ledger's check of the resource's current version. */
function checkStatus(b: UnitBinding) {
  if (b.check_status && b.check_status !== 'untested') return b.check_status
  return (!b.pinned && byId.value.get(Number(b.resource_id))?.check_status) || 'untested'
}
function bindingState(bindings: UnitBinding[]): { state: Row['state']; log: string } {
  const failed = bindings.filter(b => checkStatus(b) === 'failed')
  if (failed.length) return { state: { label: '检测失败', tone: 'danger' }, log: failed.map(b => b.check_message || '').filter(Boolean).join('；') || '资源检测未通过，请重新检测查看原因' }
  if (bindings.every(b => checkStatus(b) === 'success')) return { state: { label: '检测通过', tone: 'success' }, log: '' }
  return { state: { label: '未检测', tone: 'info' }, log: '' }
}
const rows = computed<Row[]>(() => xacArchitecture.map((item, i) => {
  const candidates = item.type ? usable.value.filter(r => r.type === item.type && underBoundParents(r.id, own.value)) : []
  const base = { ...item, index: i + 1, candidates, own: [] as UnitBinding[], log: '' }
  if (item.fixed) {
    const name = item.fixed === 'cluster' ? props.unit.cluster_name : item.fixed === 'namespace' ? props.unit.namespace_name : props.unit.image_pull_secret
    return { ...base, entries: name ? [{ name: String(name) }] : [], state: { label: item.fixed === 'secret' ? '随命名空间' : '随部署位置', tone: 'info' as const } }
  }
  const mine = own.value.filter(b => b.type === item.type)
  if (mine.length) {
    const { state, log } = bindingState(mine)
    return { ...base, own: mine, log, state, entries: mine.map(b => ({ id: Number(b.resource_id), name: String(b.name ?? ''), pinned: b.pinned, version: b.version })) }
  }
  const app = fromApp.value.filter(b => b.type === item.type)
  if (app.length) return { ...base, entries: app.map(b => ({ name: String(b.name ?? '') })), state: { label: '沿用应用', tone: 'info' as const } }
  const brought = derived.value.get(item.type || '') || []
  if (brought.length) return { ...base, entries: brought.map(r => ({ id: r.id, name: r.name })), state: { label: '随下级带出', tone: 'info' as const } }
  return { ...base, entries: [], state: { label: '待关联', tone: 'warning' as const } }
}))
const linked = computed(() => rows.value.filter(row => row.entries.length).length)
const editing = ref<string>()
const selection = ref<number[]>([])
const busy = ref(false)
const rowClass = ({ row }: { row: Row }) => (editing.value === row.key ? 'is-editing' : '')
function edit(row: Row) {
  editing.value = row.key
  selection.value = row.own.map(b => Number(b.resource_id))
}
/** The unit's bindings with one type replaced. Application resources under a replaced parent are dropped, as XAC
 * rebinds a parent's children with it; parents come first so a dropped schema is gone before its users are checked. */
function replaced(type: string, ids: number[]) {
  const pinnedVersion = new Map(own.value.filter(b => b.pinned).map(b => [Number(b.resource_id), b.version]))
  let next: UnitBinding[] = [
    ...own.value.filter(b => b.type !== type),
    ...ids.map(id => ({ resource_id: id, type, name: byId.value.get(id)?.name, alias: own.value.find(b => b.resource_id === id)?.alias, pinned: pinnedVersion.has(id), version: pinnedVersion.get(id) })),
  ]
  let removed = 0
  for (const child of ['kafka_app', 'gauss_schema', 'gauss_user'].filter(child => descends(child, type))) {
    const kept = next.filter(b => b.type !== child || underBoundParents(Number(b.resource_id), next))
    removed += next.length - kept.length
    next = kept
  }
  return { next, removed }
}
const payload = (bindings: UnitBinding[]) => bindings.map(b => b.pinned
  ? { resource_id: b.resource_id, version: b.version, alias: b.alias || undefined }
  : { resource_id: b.resource_id, follow: true, alias: b.alias || undefined })
async function saveRow(row: Row) {
  if (busy.value || !row.type) return
  busy.value = true
  const { next, removed } = replaced(row.type, selection.value)
  try {
    await api.put(path.value, { base_version: props.unit.base_version ?? props.unit.version, bindings: payload(next) })
    editing.value = undefined
    const done = selection.value.length ? '已关联 ' + row.key : '已取消关联 ' + row.key
    ElMessage.success(removed ? `${done}，并移除 ${removed} 项不属于新上级的应用资源` : done)
    emit('saved')
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '保存关联资源失败'))
  } finally {
    busy.value = false
  }
}
async function check(row: Row) {
  const bindings = row.own.filter(b => b.has_check_permission)
  if (busy.value || !bindings.length) return
  busy.value = true
  try {
    const results = await Promise.all(bindings.map(b => api.post<{ status: string; message?: string }>(path.value + '/bindings/' + b.resource_id + '/check', { version: b.version })))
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

// Copy to the other units of the same application, as XAC seeds a new DU from a sibling of its product.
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
    <section class="deploy-arch-info" aria-labelledby="deploy-arch-info-title">
      <header>
        <h3 id="deploy-arch-info-title">部署单元信息</h3>
        <el-button v-if="writable && siblings?.length" link type="primary" :icon="CopyDocument" :disabled="busy || dirty"
          :title="dirty ? '请先保存部署单元信息' : '把本单元的部署架构复制到同一应用的其他部署单元'" @click="openCopy">复制到同应用单元</el-button>
      </header>
      <form class="deploy-arch-fields" @submit.prevent="saveInfo">
        <label>
          <span>{{ xacInfoFields[0].label }}</span>
          <el-input v-model="info.appId" :disabled="!writable || savingInfo" maxlength="128" :placeholder="inherited('appId') || '例如 00000000000000000000000000000505'" />
        </label>
        <label>
          <span>运行时容器类型</span>
          <el-input model-value="cce" disabled aria-label="运行时容器类型" />
        </label>
        <label>
          <span>{{ xacInfoFields[1].label }}</span>
          <el-input v-model="info.opAccount" :disabled="!writable || savingInfo" maxlength="128" :placeholder="inherited('opAccount') || '例如 op_hah'" />
        </label>
        <label>
          <span>{{ xacInfoFields[2].label }}</span>
          <el-input v-model="info.templateRenterScope" :disabled="!writable || savingInfo" maxlength="128" :placeholder="inherited('templateRenterScope') || '例如 0,1151225816227583744'" />
        </label>
        <el-button v-if="writable" type="primary" native-type="submit" :loading="savingInfo" :disabled="!dirty">保存</el-button>
      </form>
    </section>
    <section class="deploy-arch-resources" aria-labelledby="deploy-arch-resources-title">
      <header>
        <h3 id="deploy-arch-resources-title">部署单元关联资源</h3>
        <span class="deploy-arch-summary"><strong>{{ linked }}</strong> / {{ rows.length }} 项已关联 · 绑定跟随资源，资源更新后经「配置生效」下发</span>
      </header>
      <el-table :data="rows" row-key="key" class="deploy-arch-table" :row-class-name="rowClass">
        <el-table-column label="序号" prop="index" width="58" align="center" />
        <el-table-column label="类别" width="84"><template #default="{ row }">{{ xacCategoryLabels[(row as Row).category] }}</template></el-table-column>
        <el-table-column label="类型" min-width="140">
          <template #default="{ row }">
            <span class="deploy-arch-type"><span>{{ (row as Row).key }}</span><small>{{ (row as Row).label }}</small></span>
          </template>
        </el-table-column>
        <el-table-column label="名称" min-width="180">
          <template #default="{ row }">
            <el-select v-if="editing === (row as Row).key" v-model="selection" multiple filterable clearable :aria-label="'选择 ' + (row as Row).key"
              :placeholder="(row as Row).candidates.length ? '选择资源实例' : '没有可关联的实例'" :disabled="busy">
              <el-option v-for="r in (row as Row).candidates" :key="r.id" :value="r.id" :label="r.name" />
            </el-select>
            <span v-else-if="(row as Row).entries.length" class="deploy-arch-names">
              <span v-for="entry in (row as Row).entries" :key="entry.name">{{ entry.name }}<el-tag v-if="entry.pinned" size="small" effect="plain" type="info">固定 v{{ entry.version }}</el-tag></span>
            </span>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="104">
          <template #default="{ row }"><el-tag size="small" :type="(row as Row).state.tone" effect="light">{{ (row as Row).state.label }}</el-tag></template>
        </el-table-column>
        <el-table-column label="异常日志" min-width="140">
          <template #default="{ row }"><span :class="(row as Row).log ? 'deploy-arch-log' : 'muted'">{{ (row as Row).log || '—' }}</span></template>
        </el-table-column>
        <el-table-column label="操作" width="136" fixed="right" align="center" header-align="center" class-name="operation-column">
          <template #default="{ row }">
            <template v-if="!(row as Row).fixed && writable">
              <template v-if="editing === (row as Row).key">
                <el-button link type="primary" :loading="busy" @click="saveRow(row as Row)">保存</el-button>
                <el-button link :disabled="busy" @click="editing = undefined">取消</el-button>
              </template>
              <template v-else>
                <el-button link type="primary" :disabled="!!editing || busy" @click="edit(row as Row)">编辑关联</el-button>
                <el-button v-if="(row as Row).own.some(b => b.has_check_permission)" link type="primary" :disabled="!!editing || busy" @click="check(row as Row)">检测</el-button>
              </template>
            </template>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
      </el-table>
    </section>
    <el-dialog v-model="copying" title="复制部署架构到同应用单元" width="min(560px, 94vw)" append-to-body>
      <p class="deploy-arch-copy-note">把 {{ unit.name }} 的部署架构复制到同一应用的其他部署单元。关联资源只替换 XAC 的资源类型，目标单元的其他绑定保留。</p>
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
.deploy-arch { display: grid; gap: 18px; }
.deploy-arch h3 { margin: 0; font-size: var(--hi-type-body); font-weight: 600; color: var(--hi-text-1); }
.deploy-arch-info { display: grid; gap: 10px; }
.deploy-arch-info header, .deploy-arch-resources header { display: flex; align-items: baseline; gap: 12px; }
.deploy-arch-info header .el-button { margin-left: auto; }
.deploy-arch-fields { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)) auto; gap: 10px 14px; align-items: end; }
.deploy-arch-fields label { display: grid; gap: 6px; min-width: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.deploy-arch-fields .el-button { margin-bottom: 1px; }
.deploy-arch-resources { display: grid; gap: 10px; }
.deploy-arch-summary { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.deploy-arch-summary strong { color: var(--hi-text-1); font-weight: 600; font-variant-numeric: tabular-nums; }
.deploy-arch-type { display: grid; min-width: 0; }
.deploy-arch-type small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.deploy-arch-names { display: grid; gap: 2px; }
.deploy-arch-names .el-tag { margin-left: 6px; }
.deploy-arch-log { color: var(--el-color-danger); font-size: var(--hi-type-caption); overflow-wrap: anywhere; }
.deploy-arch-table :deep(.is-editing > td.el-table__cell) { background: var(--hi-bg-hover); }
.deploy-arch-table .el-select { width: 100%; }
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
