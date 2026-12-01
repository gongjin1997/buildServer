<script setup lang="ts">
import type { ReleasePlan, ManifestResource } from '@/api/generated'
import { computed, shallowRef, watch } from 'vue'

const props = defineProps<{ plan: ReleasePlan }>()
const selection = shallowRef('')
const objects = computed(() => props.plan.resources || [])
const selected = computed(() => objects.value.find((row) => objectKey(row) === selection.value) || objects.value[0])
const selectionKey = computed({ get: () => selected.value ? objectKey(selected.value) : '', set: (key: string) => { selection.value = key } })
const dependencies = computed(() => props.plan.dependencies || [])
const diagnostics = computed(() => props.plan.diagnostics || [])
const steps = computed(() => props.plan.steps || [])
const configWarnings = computed<string[]>(() => props.plan.config_warnings || [])
const changes: Record<string, string> = { added: '新增', changed: '有变更', unchanged: '未变更', removed: '移除' }
const dependencyStates: Record<string, string> = { available: '可用', missing: '缺少对象', missing_key: '缺少键', invalid_secret_type: '拉取凭据类型无效', unavailable: '无法核验', invalid_reference: '引用无效' }
const stepsText: Record<string, string> = { writing: '待核对', applied: '已下发', deleted: '已删除', rejected: '已拒绝', unchanged: '已核对，无变更' }
const stepActions: Record<string, string> = { delete: '清理', observe: '现场核对', apply: '下发' }
const effectText = computed(() => {
  if (props.plan.release_effect_message) return props.plan.release_effect_message
  if (props.plan.release_effect === 'no_change') return '集群对象已与发布目标一致，无需重新下发。'
  if (props.plan.release_effect === 'unknown') return '当前无法确认现场是否一致，执行时将再次核对。'
  if (props.plan.release_effect === 'update' && props.plan.image_changed === false) return '镜像摘要一致，部署配置仍有变更。'
  return ''
})
const codes: Record<string, string> = { FIELD_REJECTED: '字段未被集群接收', API_WARNING: '集群返回警告', METRICS_UNAVAILABLE: '指标 API 不可用', INPUT_UNAVAILABLE: '固定配置引用不可用', DRY_RUN_FAILED: '集群预检失败' }

function objectKey(row: Pick<ManifestResource, "namespace" | "kind" | "name">) {
  return [row.namespace, row.kind, row.name].join('/')
}

watch(() => props.plan.baseline_id, () => { selection.value = '' })
</script>

<template>
  <section class="stack release-plan" aria-label="固定发布计划">
    <el-alert v-if="effectText" :type="plan.release_effect === 'unknown' ? 'warning' : 'info'" :title="effectText" :closable="false" show-icon />
    <el-alert v-if="configWarnings.length" type="warning" title="本次发布使用了即将废弃的配置" :closable="false" show-icon>
      <ul class="plan-warnings"><li v-for="warning in configWarnings" :key="warning">{{ warning }}</li></ul>
    </el-alert>
    <details v-if="objects.length">
      <summary>发布清单 · {{ objects.length }} 个对象</summary>
      <div class="stack plan-body">
        <p v-if="plan.baseline_id" class="muted">生效基线 #{{ plan.baseline_id }}</p>
        <label class="plan-select">Kubernetes 对象
          <select v-model="selectionKey" aria-label="Kubernetes 对象">
            <option disabled value="">选择对象</option>
            <option v-for="row in objects" :key="objectKey(row)" :value="objectKey(row)">
              {{ row.kind }} / {{ row.name }} · {{ changes[row.change] || row.change }}
            </option>
          </select>
        </label>
        <template v-if="selected">
          <h4>{{ selected.kind }} / {{ selected.name }}</h4>
          <pre v-if="selected.yaml" class="code" tabindex="0" aria-label="发布对象 YAML">{{ selected.yaml }}</pre>
          <p v-else-if="selected.change === 'removed'">此对象将在本次发布清理。</p>
          <details v-if="selected.previous_yaml && ['changed', 'removed'].includes(selected.change)">
            <summary>生效基线 YAML</summary><pre class="code" tabindex="0" aria-label="生效基线 YAML">{{ selected.previous_yaml }}</pre>
          </details>
          <details v-if="selected.sources?.length">
            <summary>字段来源</summary>
            <dl class="plan-sources"><div v-for="(row, index) in selected.sources" :key="String(row.path) + '/' + row.key + '/' + index">
              <dt>{{ row.path }} · {{ row.key }}</dt>
              <dd>{{ row.source }}<template v-if="row.version"> · v{{ row.version }}</template></dd>
            </div></dl>
          </details>
        </template>
      </div>
    </details>
    <details v-if="dependencies.length" :open="dependencies.some((row) => row.status && row.status !== 'available')">
      <summary>命名空间依赖 · {{ dependencies.length }} 项</summary>
      <ul class="plan-body">
        <li v-for="(row, index) in dependencies" :key="[objectKey(row), row.path, row.key, index].join('/')">
          {{ row.kind }}/{{ row.name }}<template v-if="row.key"> · {{ row.key }}</template>
          · {{ row.purpose }} · {{ dependencyStates[row.status ?? ''] || '待预检' }}<template v-if="row.optional">（可选）</template>
        </li>
      </ul>
    </details>
    <details v-if="diagnostics.length" open>
      <summary>集群预检诊断 · {{ diagnostics.length }} 条</summary>
      <ul class="plan-body">
        <li v-for="(row, index) in diagnostics" :key="index">
          {{ row.object }}<template v-if="row.field"> · {{ row.field }}</template> · {{ row.message || codes[row.code] || row.code }}
        </li>
      </ul>
    </details>
    <details v-if="steps.length">
      <summary>对象下发回执 · {{ steps.length }} 条</summary>
      <ul class="plan-body">
        <li v-for="row in steps" :key="row.object_key + '/' + row.action">
          {{ row.object_key }} · {{ stepActions[row.action] || row.action }} · {{ stepsText[row.state] || row.state }}
        </li>
      </ul>
    </details>
  </section>
</template>

<style scoped>
.plan-warnings { margin: 4px 0 0; padding-left: 1.2em; }
.release-plan details { min-width: 0; border: 1px solid var(--el-border-color-light); border-radius: 6px; padding: 10px 12px; }
.release-plan summary { cursor: pointer; font-weight: 600; }
.plan-body { margin-top: 12px; overflow-wrap: anywhere; }
.plan-select { display: grid; gap: 4px; }
.plan-select select { width: 100%; min-width: 0; padding: 6px 8px; border: 1px solid var(--el-border-color); background: var(--el-bg-color); color: var(--el-text-color-primary); border-radius: 4px; }
.release-plan h4, .release-plan dd { margin: 0; }
.release-plan pre { max-height: min(42dvh, 360px); white-space: pre; overflow: auto; }
.plan-sources { overflow-wrap: anywhere; }
.plan-sources > div + div { margin-top: 8px; }
</style>
