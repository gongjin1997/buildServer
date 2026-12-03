<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { BindingResource } from '@/api/models'
import type { DeploymentUnit, UnitBinding } from '@/api/services'
import { useResourceTypes } from '@/composables/useResourceTypes'
import { useDraft } from '@/composables/workflow'
import { xacArchitecture, xacCategoryLabels, xacInfoFields, type XacArchitectureItem } from '@/domain/deployArchitecture'
import { errorMessage } from '@/domain/format'

// One deployment unit's 部署架构, laid out like XAC's 资源绑定 page: 部署单元信息 (项目ID, 运行时容器类型, OP账号,
// 模板租户) and 部署单元关联资源 for XAC's twelve resource types. Saving writes the unit's own attributes and bindings;
// other attributes and bindings of the unit are kept.
const props = defineProps<{ environmentId: number; unit: DeploymentUnit; resources: BindingResource[]; writable: boolean }>()
const emit = defineEmits<{ saved: [] }>()
const { label } = useResourceTypes()
const path = computed(() => '/api/environments/' + props.environmentId + '/units/' + props.unit.id)

// 部署单元信息
const info = ref<Record<string, string>>({})
const { clean, dirty } = useDraft(info)
function resetInfo() {
  const own = props.unit.own_attributes || {}
  info.value = Object.fromEntries(xacInfoFields.map(({ key }) => [key, own[key] ?? '']))
  clean()
}
watch(() => props.unit, resetInfo, { immediate: true })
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
interface Row extends XacArchitectureItem {
  index: number
  names: string[]
  state: { label: string; tone: 'success' | 'warning' | 'info' | 'danger' }
  candidates: BindingResource[]
}
const own = computed<UnitBinding[]>(() => (props.unit.bindings || []).filter(binding => !binding.architecture))
const inheritedBindings = computed<UnitBinding[]>(() => (props.unit.bindings || []).filter(binding => binding.architecture))
const usable = computed(() => props.resources.filter(r => r.scope_type !== 'namespace' || r.scope_id === props.unit.namespace_id))
const rows = computed<Row[]>(() => xacArchitecture.map((item, i) => {
  const base = { ...item, index: i + 1, candidates: item.type ? usable.value.filter(r => r.type === item.type) : [] }
  if (item.fixed) {
    const name = item.fixed === 'cluster' ? props.unit.cluster_name : props.unit.namespace_name
    return { ...base, names: name ? [String(name)] : [], state: { label: '随部署位置', tone: 'info' as const } }
  }
  const mine = own.value.filter(b => b.type === item.type)
  if (mine.length) {
    const failed = mine.some(b => b.check_status === 'failed')
    return { ...base, names: mine.map(b => String(b.name ?? '')), state: failed ? { label: '检测失败', tone: 'danger' as const } : { label: '已关联', tone: 'success' as const } }
  }
  const fromApp = inheritedBindings.value.filter(b => b.type === item.type)
  if (fromApp.length) return { ...base, names: fromApp.map(b => String(b.name ?? '')), state: { label: '沿用应用', tone: 'info' as const } }
  return { ...base, names: [], state: { label: '待关联', tone: 'warning' as const } }
}))
const linked = computed(() => rows.value.filter(row => row.names.length).length)
const editing = ref<string>()
const rowClass = ({ row }: { row: Row }) => (editing.value === row.key ? 'is-editing' : '')
const selection = ref<number[]>([])
const savingRow = ref(false)
function edit(row: Row) {
  editing.value = row.key
  selection.value = own.value.filter(b => b.type === row.type).map(b => Number(b.resource_id))
}
async function saveRow(row: Row) {
  if (savingRow.value) return
  savingRow.value = true
  const keep = own.value.filter(b => b.type !== row.type).map(b => ({ resource_id: b.resource_id, version: b.version, alias: b.alias || undefined }))
  const chosen = selection.value.map(id => {
    const previous = own.value.find(b => b.resource_id === id)
    const resource = usable.value.find(r => r.id === id)
    return { resource_id: id, version: previous?.version ?? resource?.version, alias: previous?.alias || undefined }
  })
  try {
    await api.put(path.value, { base_version: props.unit.base_version ?? props.unit.version, bindings: [...keep, ...chosen] })
    editing.value = undefined
    ElMessage.success(chosen.length ? '已关联 ' + row.key : '已取消关联 ' + row.key)
    emit('saved')
  } catch (reason) {
    ElMessage.error(errorMessage(reason, '保存关联资源失败'))
  } finally {
    savingRow.value = false
  }
}
</script>

<template>
  <div class="deploy-arch">
    <section class="deploy-arch-info" aria-labelledby="deploy-arch-info-title">
      <h3 id="deploy-arch-info-title">部署单元信息</h3>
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
        <span class="deploy-arch-summary"><strong>{{ linked }}</strong> / {{ rows.length }} 项已关联</span>
      </header>
      <el-table :data="rows" row-key="key" class="deploy-arch-table" :row-class-name="rowClass">
        <el-table-column label="序号" prop="index" width="64" align="center" />
        <el-table-column label="类别" width="96"><template #default="{ row }">{{ xacCategoryLabels[(row as Row).category] }}</template></el-table-column>
        <el-table-column label="类型" min-width="170">
          <template #default="{ row }">
            <span class="deploy-arch-type"><span>{{ (row as Row).key }}</span><small v-if="label((row as Row).type || (row as Row).key)">{{ label((row as Row).type || (row as Row).key) }}</small></span>
          </template>
        </el-table-column>
        <el-table-column label="名称" min-width="220">
          <template #default="{ row }">
            <el-select v-if="editing === (row as Row).key" v-model="selection" multiple filterable clearable :aria-label="'选择 ' + (row as Row).key"
              :placeholder="(row as Row).candidates.length ? '选择资源实例' : '环境中还没有此类资源'" :disabled="savingRow">
              <el-option v-for="r in (row as Row).candidates" :key="r.id" :value="r.id" :label="r.name" />
            </el-select>
            <span v-else :class="{ muted: !(row as Row).names.length }">{{ (row as Row).names.join('、') || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="110">
          <template #default="{ row }"><el-tag size="small" :type="(row as Row).state.tone" effect="light">{{ (row as Row).state.label }}</el-tag></template>
        </el-table-column>
        <el-table-column label="操作" width="150" align="center" header-align="center" class-name="operation-column">
          <template #default="{ row }">
            <template v-if="!(row as Row).fixed && writable">
              <template v-if="editing === (row as Row).key">
                <el-button link type="primary" :loading="savingRow" @click="saveRow(row as Row)">保存</el-button>
                <el-button link :disabled="savingRow" @click="editing = undefined">取消</el-button>
              </template>
              <el-button v-else link type="primary" :disabled="!!editing" @click="edit(row as Row)">编辑关联</el-button>
            </template>
            <span v-else class="muted">—</span>
          </template>
        </el-table-column>
      </el-table>
    </section>
  </div>
</template>

<style scoped>
.deploy-arch { display: grid; gap: 18px; }
.deploy-arch h3 { margin: 0; font-size: var(--hi-type-body); font-weight: 600; color: var(--hi-text-1); }
.deploy-arch-info { display: grid; gap: 10px; }
.deploy-arch-fields { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)) auto; gap: 10px 14px; align-items: end; }
.deploy-arch-fields label { display: grid; gap: 6px; min-width: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.deploy-arch-fields .el-button { margin-bottom: 1px; }
.deploy-arch-resources { display: grid; gap: 10px; }
.deploy-arch-resources header { display: flex; align-items: baseline; gap: 12px; }
.deploy-arch-summary { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.deploy-arch-summary strong { color: var(--hi-text-1); font-weight: 600; font-variant-numeric: tabular-nums; }
.deploy-arch-type { display: grid; min-width: 0; }
.deploy-arch-type small { color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.deploy-arch-table :deep(.is-editing > td.el-table__cell) { background: var(--hi-bg-hover); }
.deploy-arch-table .el-select { width: 100%; }
@media (max-width: 1100px) {
  .deploy-arch-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 640px) {
  .deploy-arch-fields { grid-template-columns: minmax(0, 1fr); }
}
</style>
