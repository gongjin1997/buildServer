<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Check, Delete, EditPen, Plus } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { DeploymentUnit, UnitBinding, UnitBindingOption } from "@/api/services"
import { useSession } from '@/stores/session'
import { useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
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
const { clean, dirty } = useDraft(draft)
defineExpose({ dirty })

const resourceTypeNames: Record<string, string> = {
  gauss_cluster: 'GaussDB 实例', gauss_db: 'GaussDB 数据库', gauss_user: 'GaussDB 账号', gauss_schema: 'GaussDB Schema',
  mysql: 'MySQL', postgres: 'PostgreSQL', redis: 'Redis 缓存', kafka: 'Kafka', rocketmq: 'RocketMQ',
  obs: 'OBS 对象存储', sfs: 'SFS 文件存储', elb: 'ELB 负载均衡', elb_certificate: 'ELB 证书',
  iam_endpoint: 'IAM 认证端点', nacos: 'Nacos 注册中心', elasticsearch: 'Elasticsearch',
  swr: 'SWR 镜像仓库', cluster: 'CCE 集群', custom: '自定义资源',
}
const appResourceTypes = new Set(['gauss_db', 'gauss_user', 'gauss_schema', 'image_secret', 'namespace', 'kafka_app'])
function typeLabel(type?: string) {
  return type ? resourceTypeNames[type] || type : '—'
}
function categoryLabel(type?: string) {
  return type ? appResourceTypes.has(type) ? '应用资源' : '基础设施' : ''
}
const candidates = computed(() => props.resources.filter((r) => r.scope_type !== 'namespace' || r.scope_id === record.value.namespace_id))
const lookup = (id?: number) => candidates.value.find((r) => r.id === id)
const writable = computed(() => record.value.mode !== 'image_only'
  && (record.value.permissions?.['service.config'] ?? session.scoped('namespace', record.value.namespace_id, 'service.config')))
const inherited = computed<UnitBinding[]>(() => (record.value.bindings || []).filter((row: UnitBinding) => row.architecture))
const rows = computed(() => [...draft.value, ...inherited.value])
const checkScope = computed(() => base.value + '/bindings/')
const checking = computed(() => [...pendingChecks.value].some((key) => key.startsWith(checkScope.value)))

function stored(source: DeploymentUnit) {
  return (source.bindings || []).filter((row: UnitBinding) => !row.architecture)
    .map(({ resource_id, alias, version }: UnitBinding) => ({ resource_id, alias, version }))
}
function reset() {
  editingIndex.value = undefined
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
function pin(binding: UnitBinding) {
  binding.version = lookup(binding.resource_id)?.version
}
function add() {
  draft.value.push({ resource_id: undefined, alias: '' })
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
      bindings: draft.value.map((binding) => ({ ...binding, alias: binding.alias?.trim() || undefined })),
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
        <p class="muted">按顺序引用环境资源；同类型的第 2 个起生成 _N 后缀键。继承自应用部署架构的绑定在应用模板中维护。</p>
      </div>
      <el-button v-if="writable && candidates.length" :disabled="busy" :icon="Plus" @click="add">添加资源</el-button>
      <RouterLink v-else-if="!candidates.length && session.can('resource.view')"
        :to="{ path: '/environments/' + environmentId, query: { tab: 'infra', panel: 'resources' } }">前往环境资源台账</RouterLink>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <div class="env-sheet-scroll"><table class="env-sheet binding-sheet">
      <thead><tr><th scope="col">资源名称</th><th scope="col">资源类型</th><th scope="col">用途 / 别名</th><th scope="col">固定版本</th><th scope="col">检测结果</th><th v-if="writable" scope="col" class="action-column">操作</th></tr></thead>
      <tbody>
        <tr v-for="(binding, index) in rows" :key="binding.architecture ? 'app-' + binding.resource_id : 'unit-' + index">
          <th scope="row">
            <el-select v-if="editingIndex === index && !binding.architecture" v-model="binding.resource_id" aria-label="绑定资源" placeholder="选择资源"
              filterable :disabled="busy || !writable" @change="pin(binding)">
              <el-option v-if="binding.resource_id && !lookup(binding.resource_id)" :value="binding.resource_id" :label="name(binding)" disabled />
              <el-option v-for="resource in candidates" :key="resource.id" :value="resource.id" :label="resource.name + ' · ' + typeLabel(resource.type)" />
            </el-select>
            <span v-else>{{ binding.resource_id ? name(binding) : '待选择资源' }}</span>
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
          <td data-label="固定版本"><span class="version">{{ binding.version ? 'v' + binding.version : '—' }}</span>
            <el-button v-if="!binding.architecture && writable && (lookup(binding.resource_id)?.version || 0) > (binding.version || 0)"
              link type="primary" :disabled="busy" @click="pin(binding)">更新版本</el-button>
          </td>
          <td data-label="检测结果"><BindingCheckStatus v-if="binding.resource_id && binding.version" :name="name(binding)" :version="binding.version"
            :status="savedBinding(binding)?.check_status" :message="savedBinding(binding)?.check_message"
            :checked-at="savedBinding(binding)?.checked_at" :unsaved="!savedBinding(binding)" :can-check="canCheck(binding)"
            :checking="pendingChecks.has(checkKey(binding))" :error="checkErrors[checkKey(binding)]" :disabled="busy" @check="check(binding)" />
            <span v-else class="muted">待保存</span></td>
          <td v-if="writable" data-label="操作">
            <div v-if="!binding.architecture" class="row-icons">
              <el-button v-if="editingIndex !== index" link :icon="EditPen" :aria-label="'编辑绑定 ' + name(binding)" title="编辑绑定" :disabled="busy" @click="editingIndex = index" />
              <el-button v-else link type="primary" :icon="Check" title="完成行编辑" aria-label="完成行编辑" :disabled="busy || !binding.resource_id" @click="editingIndex = undefined" />
              <el-button link :icon="Delete" :aria-label="'移除绑定 ' + name(binding)" title="移除绑定" :disabled="busy" @click="remove(index)" />
            </div>
            <span v-else class="muted">由模板维护</span>
          </td>
        </tr>
      </tbody>
    </table></div>
    <p v-if="!rows.length" class="empty-binding">尚无资源绑定</p>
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
