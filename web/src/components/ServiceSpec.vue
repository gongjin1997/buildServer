<script setup lang="ts">
import { computed } from 'vue'
import type { JsonObject } from '@/api/models'
import type { WorkloadSpec } from '@/api/services'
import { clone } from '@/domain/forms'
const props = defineProps<{ modelValue: WorkloadSpec; disabled?: boolean; existing?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [WorkloadSpec] }>()
const spec = computed(() => props.modelValue),
  daemon = computed(() => read('workload.kind', 'Deployment') === 'DaemonSet')
function object(value: unknown): value is JsonObject {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
function read(path: string, fallback?: string): string
function read(path: string, fallback: number): number
function read(path: string, fallback: boolean): boolean
function read(path: string, fallback: number | string): number | string
function read(path: string, fallback: string | number | boolean = '') {
  let current: unknown = spec.value
  for (const key of path.split('.')) current = object(current) ? current[key] : undefined
  if (typeof fallback === 'number') {
    if (typeof current !== 'number' && (typeof current !== 'string' || !current.trim())) return fallback
    const n = Number(current)
    return Number.isFinite(n) ? n : fallback
  }
  if (typeof fallback === 'boolean') return typeof current === 'boolean' ? current : fallback
  return typeof current === 'string' || typeof current === 'number' ? String(current) : fallback
}
function write(path: string, value: unknown) {
  const next = clone(spec.value)
  const pieces = path.split('.')
  let parent: JsonObject = next
  for (const key of pieces.slice(0, -1)) {
    const child = parent[key]
    if (object(child)) parent = child
    else {
      const created: JsonObject = {}
      parent[key] = created
      parent = created
    }
  }
  parent[pieces.at(-1)!] = value
  if (path === 'workload.kind' && value === 'DaemonSet') {
    next.replicas = null
    next.hpa = { ...(object(next.hpa) ? next.hpa : {}), enabled: false }
  }
  emit('update:modelValue', next)
}
const resources = [
  ['cpu_request', 'CPU 请求'],
  ['cpu_limit', 'CPU 上限'],
  ['memory_request', '内存请求'],
  ['memory_limit', '内存上限'],
] as const
const probes = [
  ['startupProbe', '启动探针'],
  ['readinessProbe', '就绪探针'],
  ['livenessProbe', '存活探针'],
] as const
const metrics = [
  ['cpu', 'CPU 利用率（%）', 70, '例如 70'],
  ['memory', '内存利用率（%）', 75, '例如 75'],
  ['jvmMemory', 'JVM 内存', '650m', '例如 650m / 512Mi'],
  ['qps', '每秒请求数（req/s）', '300', '例如 300'],
] as const
const graceError = computed(() => {
  const pre = Number(read('workload.pre_stop_seconds', 0) || 0)
  const grace = Number(read('workload.termination_grace_period_seconds', 30) || 0)
  return grace < pre ? '终止宽限期不应小于退出等待时间' : ''
})
const hpaRangeError = computed(() => {
  if (!read('hpa.enabled', false)) return ''
  const min = Number(read('hpa.min_replicas', 1) || 1)
  const max = Number(read('hpa.max_replicas', 4) || 4)
  return max < min ? '最大副本数不能小于最小副本数' : ''
})
function metricOn(key: string, on: boolean, initial: string | number) {
  const s = clone(spec.value)
  s.hpa ??= {}
  s.hpa.metrics ??= {}
  s.hpa.metrics[key] = {
    target: key === 'cpu' ? (s.hpa.cpu_utilization ?? initial) : initial,
    ...s.hpa.metrics[key],
    enabled: on,
  }
  emit('update:modelValue', s)
}
function port(value: number) {
  const s = clone(spec.value)
  s.service ??= {}
  const ports = [...(s.service.ports || [])]
  ports[0] = { name: 'http', ...ports[0], port: value, target_port: ports[0]?.target_port ?? value }
  s.service.ports = ports
  emit('update:modelValue', s)
}
</script>
<template>
  <div v-if="spec.mode === 'image_only'" class="hi-card spec-target">
    <b>{{ spec.target?.kind }} / {{ spec.target?.name }}</b>
    <p>目标容器　{{ spec.target?.container }}</p>
  </div>
  <el-form v-else label-position="top" :disabled="disabled" class="stack">
    <h3>工作负载与容量</h3>
    <section class="spec-grid">
      <el-form-item label="工作负载类型"
        ><el-select
          :disabled="existing"
          :model-value="read('workload.kind', 'Deployment')"
          @update:model-value="(v) => write('workload.kind', v)"
          ><el-option v-for="t in ['Deployment', 'DaemonSet']" :key="t" :value="t" /></el-select
      ></el-form-item>
      <el-form-item label="对象基础名"
        ><el-input :model-value="read('base')" @update:model-value="(v) => write('base', v)" /></el-form-item
      ><el-form-item label="容器名称"
        ><el-input
          :model-value="read('container.name')"
          @update:model-value="(v) => write('container.name', v)"
      /></el-form-item>
      <el-form-item v-if="!daemon" label="副本数"
        ><el-input-number
          :min="0"
          :max="1000"
          :model-value="spec.replicas ?? undefined"
          placeholder="继承环境"
          @update:model-value="(v) => write('replicas', v ?? null)"
      /></el-form-item>
      <el-form-item label="退出等待（秒）"
        ><el-input-number
          :min="0"
          :model-value="read('workload.pre_stop_seconds', 0)"
          @update:model-value="(v) => write('workload.pre_stop_seconds', v)" />
        <p class="field-help">Pod 摘流后等待在途请求完成的时间。</p></el-form-item
      ><el-form-item label="终止宽限期（秒）" :error="graceError"
        ><el-input-number
          :min="0"
          :model-value="read('workload.termination_grace_period_seconds', 30)"
          @update:model-value="(v) => write('workload.termination_grace_period_seconds', v)" />
        <p class="field-help">发送 SIGTERM 后最长等待时间，应大于退出等待。</p></el-form-item>
    </section>
    <div><h3>计算资源</h3><p class="section-help">CPU 可填写 500m 表示半核，内存可填写 256Mi。留空时继承环境规格。</p></div>
    <section class="spec-grid">
      <el-form-item v-for="[k, label] in resources" :key="k" :label="label"
        ><el-input
          :model-value="read('resources.' + k)"
          placeholder="继承环境规格"
          @update:model-value="(v) => write('resources.' + k, v)"
      /></el-form-item>
    </section>
    <h3>网络</h3>
    <section class="spec-grid">
      <el-form-item label="启用 Service"
        ><el-switch
          :model-value="read('service.enabled', true)"
          @update:model-value="(v) => write('service.enabled', v)"
      /></el-form-item>
      <el-form-item v-if="read('service.enabled', true)" label="Service 类型"
        ><el-select
          :model-value="read('service.type', 'ClusterIP')"
          @update:model-value="(v) => write('service.type', v)"
          ><el-option v-for="t in ['ClusterIP', 'NodePort', 'LoadBalancer']" :key="t" :value="t" /></el-select
      ></el-form-item>
      <el-form-item v-if="read('service.enabled', true)" label="服务端口"
        ><el-input-number
          :min="1"
          :max="65535"
          :model-value="read('service.ports.0.port', 8080)"
          @update:model-value="(v) => port(v ?? 8080)" /></el-form-item
      ><el-form-item label="启用 Ingress"
        ><el-switch
          :model-value="read('ingress.enabled', false)"
          @update:model-value="(v) => write('ingress.enabled', v)"
      /></el-form-item>
      <el-form-item v-if="read('ingress.enabled', false)" label="入口域名"
        ><el-input :model-value="read('ingress.host')" placeholder="留空按环境域名模板生成" @update:model-value="(v) => write('ingress.host', v)"
      /></el-form-item>
      <el-form-item v-if="read('ingress.enabled', false)" label="入口路径"
        ><el-input :model-value="read('ingress.path', '/')" placeholder="/" @update:model-value="(v) => write('ingress.path', v)"
      /></el-form-item>
      <el-form-item v-if="read('ingress.enabled', false)" label="转发端口"
        ><el-input-number :min="1" :max="65535" :model-value="read('ingress.port', 0) || undefined" placeholder="默认服务端口" @update:model-value="(v) => write('ingress.port', v || null)"
      /></el-form-item>
      <el-form-item v-if="read('ingress.enabled', false)" label="URL 匹配规则"
        ><el-select :model-value="read('ingress.url_match_mode', 'STARTS_WITH')" @update:model-value="(v) => write('ingress.url_match_mode', v)">
          <el-option value="STARTS_WITH" label="前缀匹配（STARTS_WITH）" />
          <el-option value="EQUAL_TO" label="精确匹配（EQUAL_TO）" />
          <el-option value="REGEX" label="正则匹配（REGEX）" />
        </el-select
      ></el-form-item>
    </section>
    <h3>健康检查</h3>
    <el-collapse
      ><el-collapse-item v-for="[k, label] in probes" :key="k" :title="label" :name="k"
        ><div class="spec-grid">
          <el-form-item label="检查方式"
            ><el-select
              :model-value="read('probes.' + k + '.type', read('probe.type', 'http'))"
              @update:model-value="(v) => write('probes.' + k + '.type', v)"
              ><el-option
                v-for="t in ['http', 'tcp', 'none']"
                :key="t"
                :value="t"
                :label="t === 'none' ? '关闭' : t.toUpperCase()" /></el-select
          ></el-form-item>
          <el-form-item v-if="read('probes.' + k + '.type', read('probe.type', 'http')) === 'http'" label="检查路径"
            ><el-input
              :model-value="read('probes.' + k + '.path', read('probe.path', '/actuator/health'))"
              @update:model-value="(v) => write('probes.' + k + '.path', v)" /></el-form-item
          ><template v-if="read('probes.' + k + '.type', read('probe.type', 'http')) !== 'none'"><el-form-item label="端口"
            ><el-input-number
              :min="1"
              :max="65535"
              :model-value="read('probes.' + k + '.port', read('probe.port', 8080))"
              @update:model-value="(v) => write('probes.' + k + '.port', v)"
          /></el-form-item>
          <el-form-item
            v-for="[f, l, n] in [
              ['periodSeconds', '周期（秒）', k === 'startupProbe' ? 6 : 15],
              ['timeoutSeconds', '超时（秒）', 5],
              ['failureThreshold', '失败阈值', k === 'startupProbe' ? 30 : 3],
            ]"
            :key="f"
            :label="String(l)"
            ><el-input-number
              :min="1"
              :model-value="read('probes.' + k + '.' + f, Number(n))"
              @update:model-value="(v) => write('probes.' + k + '.' + f, v)"
          /></el-form-item></template></div></el-collapse-item
    ></el-collapse>
    <template v-if="!daemon"
      ><h3>自动伸缩</h3>
      <el-form-item label="启用 HPA"
        ><el-switch
          :model-value="read('hpa.enabled', false)"
          @update:model-value="(v) => write('hpa.enabled', v)"
      /></el-form-item>
      <div v-if="read('hpa.enabled', false)" class="spec-grid">
        <el-form-item
          v-for="[f, l, n] in [
            ['min_replicas', '最小副本', 1],
            ['max_replicas', '最大副本', 4],
          ]"
          :key="f"
          :label="String(l)"
          :error="f === 'max_replicas' ? hpaRangeError : ''"
          ><el-input-number
            :min="1"
            :model-value="read('hpa.' + f, Number(n))"
            @update:model-value="(v) => write('hpa.' + f, v)"
        /></el-form-item>
        <el-form-item v-for="[k, l, n, ph] in metrics" :key="k" :label="l"
          ><el-switch
            :model-value="read('hpa.metrics.' + k + '.enabled', k === 'cpu')"
            @update:model-value="(v) => metricOn(k, !!v, n)" /><el-input
            v-if="read('hpa.metrics.' + k + '.enabled', k === 'cpu')"
            :aria-label="l + '目标值'"
            :placeholder="ph"
            :model-value="
              read('hpa.metrics.' + k + '.target', k === 'cpu' ? read('hpa.cpu_utilization', n) : n)
            "
            @update:model-value="(v) => write('hpa.metrics.' + k + '.target', v)"
        /></el-form-item></div></template
  ></el-form>
</template>
<style scoped>
.spec-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(175px, 100%), 1fr));
  gap: 8px 16px;
}
.section-help { margin:4px 0 0;color:var(--hi-text-2);font-size:13px;line-height:1.6 }
.spec-target {
  padding: 14px;
}
h3 {
  font-size: 15px;
  margin: 0;
}
</style>
