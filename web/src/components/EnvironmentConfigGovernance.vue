<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { PageResult } from '@/api/types'

interface Deprecation { id: number; key_name: string; prompt?: string; ddl_time?: string | null; status: string }
interface ConfigReference { source_type: string; ref_kind: string; unit_name?: string; app_name?: string; name?: string; level?: string; key_name?: string; version?: number }
interface ReferenceResult { key: string; total: number; items: ConfigReference[] }
import { useSession } from '@/stores/session'
import { confirmAction } from '@/composables/workflow'
import { errorMessage, formatValue } from '@/domain/format'

const props = defineProps<{ environmentId: number }>()
const session = useSession()
const base = computed(() => '/api/environments/' + props.environmentId)
const writable = computed(() => session.environment(props.environmentId, 'environment.config'))

const deprecations = ref<Deprecation[]>([])
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const draft = ref<{ key_name: string; prompt: string; ddl_time: string | null; status: string }>({ key_name: '', prompt: '', ddl_time: '', status: 'active' })

const route = useRoute()
const refKey = ref('')
const refLoading = ref(false)
const refError = ref('')
const refResult = ref<ReferenceResult>()

let controller: AbortController | undefined
onScopeDispose(() => controller?.abort())

async function loadDeprecations() {
  controller?.abort()
  controller = new AbortController()
  const signal = controller.signal
  loading.value = true
  error.value = ''
  try {
    const res = await api.get<PageResult<Deprecation>>(base.value + '/config-deprecations', {}, signal)
    if (!signal.aborted) deprecations.value = res.items || []
  } catch (e) {
    if (!signal.aborted) error.value = errorMessage(e, '加载废弃配置清单失败')
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

watch(base, () => {
  refResult.value = undefined
  refError.value = ''
  void loadDeprecations()
}, { immediate: true })

async function addDeprecation() {
  if (!writable.value || busy.value || !draft.value.key_name.trim()) return
  busy.value = true
  error.value = ''
  try {
    await api.post(base.value + '/config-deprecations', {
      key_name: draft.value.key_name.trim(),
      prompt: draft.value.prompt.trim(),
      ddl_time: draft.value.ddl_time || undefined,
      status: draft.value.status,
    })
    draft.value = { key_name: '', prompt: '', ddl_time: '', status: 'active' }
    ElMessage.success('已登记废弃配置项')
    await loadDeprecations()
  } catch (e) {
    error.value = errorMessage(e, '登记废弃配置失败')
  } finally {
    busy.value = false
  }
}

async function removeDeprecation(row: Deprecation) {
  if (!writable.value || busy.value) return
  if (!(await confirmAction(`移除废弃规则 ${row.key_name}？`, '移除后将不再在发布渲染时阻断或告警该配置键。'))) return
  busy.value = true
  error.value = ''
  try {
    await api.del(`${base.value}/config-deprecations/${row.id}`)
    ElMessage.success('已移除废弃规则')
    await loadDeprecations()
  } catch (e) {
    error.value = errorMessage(e, '移除废弃规则失败')
  } finally {
    busy.value = false
  }
}

async function lookupReferences() {
  const key = refKey.value.trim()
  if (!key || refLoading.value) return
  refLoading.value = true
  refError.value = ''
  try {
    refResult.value = await api.get<ReferenceResult>(base.value + '/config-references', { key })
  } catch (e) {
    refError.value = errorMessage(e, '配置反查失败')
    refResult.value = undefined
  } finally {
    refLoading.value = false
  }
}

const refKindLabels: Record<string, string> = {
  definition: '定义', placeholder_ref: '占位符引用', override: '单元覆盖', artifact_ref: '制品引用', template_ref: '模板引用',
}
const sourceTypeLabels: Record<string, string> = {
  environment_catalog: '环境目录',
  unit_override: '部署单元覆盖',
  config_artifact: '配置制品',
  workload_template: '工作负载模板',
}

defineExpose({ reload: loadDeprecations })
watch(() => [props.environmentId, route?.query.reference_key] as const, ([, key]) => {
  if (typeof key === 'string' && key) { refKey.value = key; void lookupReferences() }
}, { immediate: true })
</script>

<template>
  <div class="stack config-governance">
    <section class="hi-card stack" aria-label="配置反查">
      <div class="panel-heading">
        <h3>配置键反查（影响范围追踪）</h3>
        <span class="muted">查找一个配置键在哪些地方被引用</span>
      </div>
      <form class="filter-bar reference-form" @submit.prevent="lookupReferences">
        <el-input v-model="refKey" placeholder="输入配置键名，如 DATASOURCE_URL 或 REDIS_URL" clearable aria-label="反查配置键" />
        <el-button native-type="submit" type="primary" :loading="refLoading" :disabled="!refKey.trim()">反查引用</el-button>
      </form>
      <el-alert v-if="refError" :title="refError" type="error" show-icon :closable="false" />
      <div v-if="refResult" class="stack">
        <p class="muted">
          配置键 <code>{{ refResult.key }}</code>：共检索到 {{ refResult.total || 0 }} 处引用。
        </p>
        <el-table :data="refResult.items || []" size="small" empty-text="未找到引用记录">
          <el-table-column label="来源类型" width="130">
            <template #default="{ row }">{{ sourceTypeLabels[row.source_type] || row.source_type }}</template>
          </el-table-column>
          <el-table-column label="目标对象" min-width="200">
            <template #default="{ row }">{{ row.unit_name || row.app_name || row.name || row.level || '—' }}</template>
          </el-table-column>
          <el-table-column label="配置键 / 版本" min-width="180">
            <template #default="{ row }">
              <code v-if="row.key_name" class="mono">{{ row.key_name }}</code>
              <span v-else-if="row.version">v{{ row.version }}</span>
              <span v-else>—</span>
            </template>
          </el-table-column>
          <el-table-column label="引用方式" width="130">
            <template #default="{ row }">{{ refKindLabels[row.ref_kind] || row.ref_kind }}</template>
          </el-table-column>
        </el-table>
      </div>
    </section>

    <section class="hi-card stack" v-loading="loading" aria-label="废弃配置治理">
      <div class="panel-heading">
        <h3>废弃配置黑名单（发布门禁）</h3>
        <el-button :loading="loading" @click="loadDeprecations">刷新</el-button>
      </div>
      <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
      <el-form v-if="writable" class="deprecation-form" @submit.prevent="addDeprecation">
        <el-input v-model="draft.key_name" placeholder="废弃配置键（必填）" aria-label="废弃配置键" />
        <el-date-picker v-model="draft.ddl_time" type="datetime" value-format="YYYY-MM-DDTHH:mm:ssZ" format="YYYY-MM-DD HH:mm"
          placeholder="截止时间（到期后阻断发布）" aria-label="截止时间" />
        <el-input v-model="draft.prompt" placeholder="迁移指引与提示（可选）" aria-label="废弃提示" />
        <el-select v-model="draft.status" aria-label="废弃状态">
          <el-option value="active" label="生效中" />
          <el-option value="resolved" label="已治理" />
          <el-option value="disabled" label="已停用" />
        </el-select>
        <el-button type="primary" :loading="busy" :disabled="!draft.key_name.trim()" @click="addDeprecation">登记废弃</el-button>
      </el-form>
      <el-table :data="deprecations" empty-text="当前环境未登记废弃配置规则">
        <el-table-column prop="key_name" label="废弃键名" min-width="180">
          <template #default="{ row }"><code class="mono">{{ row.key_name }}</code></template>
        </el-table-column>
        <el-table-column prop="ddl_time" label="截止时间" min-width="180">
          <template #default="{ row }">{{ row.ddl_time ? formatValue('ddl_at', row.ddl_time) : '未设截止，发布预览中提醒' }}</template>
        </el-table-column>
        <el-table-column prop="prompt" label="迁移指引" min-width="200">
          <template #default="{ row }">{{ row.prompt || '—' }}</template>
        </el-table-column>
        <el-table-column label="状态" width="100">
          <template #default="{ row }">
            <el-tag size="small" :type="row.status === 'active' ? 'danger' : row.status === 'resolved' ? 'success' : 'info'" effect="plain">
              {{ row.status === 'active' ? '生效中' : row.status === 'resolved' ? '已治理' : '已停用' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column v-if="writable" fixed="right" label="操作" align="center" header-align="center" class-name="operation-column" width="90">
          <template #default="{ row }">
            <el-button link type="danger" :disabled="busy" @click="removeDeprecation(row as Deprecation)">移除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </section>
  </div>
</template>

<style scoped>
.deprecation-form {
  display: grid;
  grid-template-columns: minmax(150px, 1.1fr) minmax(180px, 1.2fr) minmax(160px, 1.3fr) 110px auto;
  gap: 10px;
  align-items: center;
}
.deprecation-form :deep(.el-date-editor) { width: 100%; }
.reference-form .el-input { flex: 1 1 320px; max-width: 520px; }
@media (max-width: 960px) {
  .deprecation-form { grid-template-columns: 1fr; }
}
</style>
