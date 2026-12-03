<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Download, Refresh } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { request } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { requestErrorText } from '@/domain/format'

const props = defineProps<{ serviceId: number; compact?: boolean }>()
const data = ref<LegacyFields>()
const loading = ref(false)
const error = ref('')
// A cluster without a connection is a setup step, not a failure.
const unconfigured = ref(false)
const envFilter = ref('')
const expandedCMs = ref<string[]>([])
let controller: AbortController | undefined

onBeforeUnmount(() => controller?.abort())

async function load() {
  if (!props.serviceId) return
  controller?.abort()
  controller = new AbortController()
  const signal = controller.signal
  loading.value = true
  error.value = ''
  unconfigured.value = false
  try {
    const res = await request<LegacyFields>(`/api/services/${props.serviceId}/live-config`, { signal, timeoutMs: 40000 })
    if (!signal.aborted) {
      data.value = res
      expandedCMs.value = (res.config_maps || []).slice(0, 2).map((c: LegacyFields) => String(c.name))
    }
  } catch (e) {
    if (!signal.aborted) {
      error.value = requestErrorText(e, '读取线上配置失败')
      unconfigured.value = (e as { code?: string } | undefined)?.code === 'CLUSTER_UNCONFIGURED'
      data.value = undefined
    }
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

watch(() => props.serviceId, () => {
  data.value = undefined
  envFilter.value = ''
  void load()
}, { immediate: true })

defineExpose({ reload: load })

const primaryContainer = computed<LegacyFields | undefined>(() => {
  const list: LegacyFields[] = data.value?.containers || []
  if (!list.length) return undefined
  const target = data.value?.target_container
  return list.find((c) => c.name === target) || list[0]
})

function filteredEnv(container: LegacyFields) {
  const q = envFilter.value.trim().toLowerCase()
  const rows: LegacyFields[] = container.env || []
  if (!q) return rows
  return rows.filter((row) =>
    String(row.name || '').toLowerCase().includes(q)
    || String(row.value || '').toLowerCase().includes(q),
  )
}

function formatProbe(p?: LegacyFields) {
  if (!p) return '未配置'
  const timing = [
    p.initialDelaySeconds != null && `延迟 ${p.initialDelaySeconds}s`,
    p.periodSeconds != null && `周期 ${p.periodSeconds}s`,
    p.timeoutSeconds != null && `超时 ${p.timeoutSeconds}s`,
    p.failureThreshold != null && `失败阈值 ${p.failureThreshold}`,
  ].filter(Boolean).join(' / ')
  if (p.type === 'httpGet') {
    return `${p.scheme || 'HTTP'} :${p.port} ${p.path || '/'}${timing ? `（${timing}）` : ''}`
  }
  if (p.type === 'tcpSocket') {
    return `TCP :${p.port}${timing ? `（${timing}）` : ''}`
  }
  if (p.type === 'exec') {
    return `Exec 命令${timing ? `（${timing}）` : ''}`
  }
  return '已配置'
}

function formatValueFrom(vf?: LegacyFields) {
  if (!vf) return '—'
  if (vf.fieldRef) return `Downward API (${vf.fieldRef.fieldPath})`
  if (vf.configMapKeyRef) return `ConfigMap: ${vf.configMapKeyRef.name} / ${vf.configMapKeyRef.key}`
  if (vf.secretKeyRef) return `Secret: ${vf.secretKeyRef.name} / ${vf.secretKeyRef.key}`
  if (vf.resourceFieldRef) return `ResourceField (${vf.resourceFieldRef.resource})`
  return JSON.stringify(vf)
}

function exportJson() {
  if (!data.value) return
  const blob = new Blob([JSON.stringify(data.value, null, 2)], { type: 'application/json;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `live-config-${data.value.service_name || props.serviceId}.json`
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
  ElMessage.success('已导出脱敏后的线上配置 JSON')
}
</script>

<template>
  <div v-loading="loading" class="stack live-config">
    <div class="live-toolbar">
      <div class="live-summary-badges" v-if="data">
        <el-tag effect="plain">{{ data.workload?.kind }} / {{ data.workload?.name }}</el-tag>
        <el-tag v-if="primaryContainer?.organization" type="success" effect="light">组织：{{ primaryContainer.organization }}</el-tag>
        <el-tag type="info" effect="plain">ConfigMap {{ data.config_maps?.length || 0 }}</el-tag>
        <el-tag type="info" effect="plain">Secret {{ data.secrets?.length || 0 }}</el-tag>
        <el-tag type="info" effect="plain">Service {{ data.services?.length || 0 }}</el-tag>
        <el-tag type="info" effect="plain">Ingress {{ data.ingresses?.length || 0 }}</el-tag>
      </div>
      <div class="table-actions">
        <el-button :icon="Refresh" :loading="loading" @click="load">刷新线上配置</el-button>
        <el-button v-if="data" :icon="Download" @click="exportJson">导出脱敏配置 JSON</el-button>
      </div>
    </div>

    <el-alert v-if="error" :title="unconfigured ? '集群尚未接入' : error" :type="unconfigured ? 'info' : 'error'" show-icon :closable="false">
      <p v-if="unconfigured" class="live-config-hint">{{ error }}</p>
      <el-button link type="primary" @click="load">重试</el-button>
    </el-alert>

    <template v-if="data">
      <el-alert v-for="(warn, idx) in data.warnings || []" :key="idx" :title="warn" type="warning" show-icon :closable="false" />

      <section class="live-section">
        <h3>工作负载与调度</h3>
        <el-descriptions :column="compact ? 1 : 2" border size="small">
          <el-descriptions-item label="工作负载">{{ data.workload?.kind }} / {{ data.workload?.name }}</el-descriptions-item>
          <el-descriptions-item label="副本状态">{{ data.workload?.readyReplicas ?? 0 }} / {{ data.workload?.replicas ?? '—' }}</el-descriptions-item>
          <el-descriptions-item label="命名空间 / 集群">{{ data.namespace }} · {{ data.cluster_name }}</el-descriptions-item>
          <el-descriptions-item label="镜像拉取 Secret">{{ (data.workload?.imagePullSecrets || []).join('、') || '—' }}</el-descriptions-item>
          <el-descriptions-item v-if="!compact" label="更新策略">{{ data.workload?.strategy?.type || '—' }}</el-descriptions-item>
          <el-descriptions-item v-if="!compact" label="调度策略">
            <span>{{ data.workload?.affinity?.podAntiAffinity ? '已启反亲和' : '无反亲和' }}</span>
            <span> · </span>
            <span>{{ data.workload?.topologySpreadConstraints?.length ? `拓扑分散 ${data.workload.topologySpreadConstraints.length} 条` : '无拓扑分散' }}</span>
          </el-descriptions-item>
        </el-descriptions>
      </section>

      <section v-for="c in data.containers || []" :key="c.name" class="live-section">
        <div class="panel-heading">
          <h3>容器：{{ c.name }} <el-tag v-if="c.name === data.target_container" size="small" type="primary" effect="plain">目标容器</el-tag></h3>
        </div>
        <el-descriptions :column="compact ? 1 : 2" border size="small">
          <el-descriptions-item label="运行镜像" :span="compact ? 1 : 2"><code class="mono">{{ c.image }}</code></el-descriptions-item>
          <el-descriptions-item label="镜像仓库主机">{{ c.registry_host || '—' }}</el-descriptions-item>
          <el-descriptions-item label="镜像组织 / 仓库">{{ [c.organization, c.repository].filter(Boolean).join(' / ') || '—' }}<span v-if="c.tag"> : {{ c.tag }}</span></el-descriptions-item>
          <el-descriptions-item label="CPU 请求 / 上限">{{ c.resources?.requests?.cpu || '—' }} / {{ c.resources?.limits?.cpu || '—' }}</el-descriptions-item>
          <el-descriptions-item label="内存请求 / 上限">{{ c.resources?.requests?.memory || '—' }} / {{ c.resources?.limits?.memory || '—' }}</el-descriptions-item>
          <el-descriptions-item label="容器端口">
            {{ (c.ports || []).map((p: LegacyFields) => `${p.name ? p.name + ':' : ''}${p.containerPort}/${p.protocol || 'TCP'}`).join('、') || '—' }}
          </el-descriptions-item>
          <el-descriptions-item label="envFrom 引用">
            <div v-if="c.envFrom?.length" class="tag-list">
              <el-tag v-for="ref in c.envFrom" :key="ref.kind + '/' + ref.name" size="small" :type="ref.kind === 'Secret' ? 'warning' : 'info'" effect="plain">
                {{ ref.kind }}: {{ ref.name }}
              </el-tag>
            </div>
            <span v-else>—</span>
          </el-descriptions-item>
          <el-descriptions-item v-if="!compact" label="启动探针">{{ formatProbe(c.startupProbe) }}</el-descriptions-item>
          <el-descriptions-item v-if="!compact" label="就绪探针">{{ formatProbe(c.readinessProbe) }}</el-descriptions-item>
          <el-descriptions-item v-if="!compact" label="存活探针" :span="2">{{ formatProbe(c.livenessProbe) }}</el-descriptions-item>
        </el-descriptions>

        <template v-if="!compact && c.volumeMounts?.length">
          <h4>卷挂载（{{ c.volumeMounts.length }}）</h4>
          <el-table :data="c.volumeMounts" size="small">
            <el-table-column prop="name" label="卷名" min-width="140" />
            <el-table-column prop="mountPath" label="容器挂载路径" min-width="220" />
            <el-table-column label="子路径 / 表达式" min-width="160">
              <template #default="{ row }">{{ row.subPath || row.subPathExpr || '—' }}</template>
            </el-table-column>
            <el-table-column label="只读" width="70">
              <template #default="{ row }">{{ row.readOnly ? '是' : '否' }}</template>
            </el-table-column>
          </el-table>
        </template>

        <template v-if="!compact && c.env?.length">
          <div class="panel-heading mt-12">
            <h4>容器环境变量（{{ c.env.length }}）</h4>
            <el-input v-model="envFilter" size="small" clearable placeholder="搜索变量名或值" style="max-width: 240px" aria-label="筛选环境变量" />
          </div>
          <el-table :data="filteredEnv(c)" size="small" max-height="260">
            <el-table-column prop="name" label="变量名" min-width="180" />
            <el-table-column label="值 / 来源" min-width="260">
              <template #default="{ row }">
                <span v-if="row.value_from" class="muted">{{ formatValueFrom(row.value_from) }}</span>
                <code v-else class="mono">{{ row.value ?? '—' }}</code>
              </template>
            </el-table-column>
          </el-table>
        </template>
      </section>

      <section v-if="data.config_maps?.length" class="live-section">
        <h3>关联 ConfigMap（{{ data.config_maps.length }}，敏感键值已自动脱敏）</h3>
        <el-collapse v-model="expandedCMs">
          <el-collapse-item v-for="cm in data.config_maps" :key="cm.name" :name="cm.name">
            <template #title>
              <strong>{{ cm.name }}</strong>
              <span class="muted ml-8">{{ cm.key_count }} 个键</span>
            </template>
            <div v-if="compact" class="tag-list">
              <el-tag v-for="k in cm.keys" :key="k" size="small" effect="plain">{{ k }}</el-tag>
            </div>
            <div v-else class="stack">
              <div v-for="k in cm.keys" :key="k" class="cm-entry">
                <div class="cm-entry-head"><code>{{ k }}</code></div>
                <pre class="code cm-pre">{{ cm.data?.[k] || '（空）' }}</pre>
              </div>
            </div>
          </el-collapse-item>
        </el-collapse>
      </section>

      <section v-if="data.secrets?.length" class="live-section">
        <h3>关联 Secret（{{ data.secrets.length }}，仅显示键名，不读取明文）</h3>
        <el-table :data="data.secrets" size="small">
          <el-table-column prop="name" label="Secret 名称" min-width="180" />
          <el-table-column prop="type" label="类型" min-width="150" />
          <el-table-column label="包含键 / 文件" min-width="260">
            <template #default="{ row }">
              <div class="tag-list">
                <el-tag v-for="k in row.keys || []" :key="k" size="small" type="warning" effect="plain">{{ k }}</el-tag>
                <span v-if="!row.keys?.length" class="muted">无键</span>
              </div>
            </template>
          </el-table-column>
        </el-table>
      </section>

      <section v-if="data.services?.length || data.ingresses?.length || data.hpas?.length" class="live-section">
        <h3>网络入口与弹性伸缩</h3>
        <el-table v-if="data.services?.length" :data="data.services" size="small" class="mb-12">
          <el-table-column prop="name" label="Service" min-width="160" />
          <el-table-column prop="type" label="类型" width="110" />
          <el-table-column prop="clusterIP" label="ClusterIP" width="130" />
          <el-table-column label="端口映射" min-width="200">
            <template #default="{ row }">
              {{ (row.ports || []).map((p: LegacyFields) => `${p.name ? p.name + ':' : ''}${p.port}→${p.targetPort}${p.nodePort ? ` (NodePort ${p.nodePort})` : ''}`).join('；') || '—' }}
            </template>
          </el-table-column>
        </el-table>
        <el-table v-if="data.ingresses?.length" :data="data.ingresses" size="small" class="mb-12">
          <el-table-column prop="name" label="Ingress" min-width="160" />
          <el-table-column prop="ingressClassName" label="Class" width="90" />
          <el-table-column label="ELB / 证书注解" min-width="220">
            <template #default="{ row }">
              <div v-if="row.elb && Object.keys(row.elb).length" class="elb-list">
                <div v-for="(val, key) in row.elb" :key="String(key)"><code class="mono">{{ key }}</code>: {{ val }}</div>
              </div>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column label="转发规则" min-width="220">
            <template #default="{ row }">
              <div v-for="(rule, rIdx) in row.rules || []" :key="rIdx">
                <strong>{{ rule.host || '*' }}</strong>
                <div v-for="(p, pIdx) in rule.http?.paths || []" :key="pIdx" class="muted">
                  {{ p.path || '/' }} → {{ p.backend?.service?.name }}:{{ p.backend?.service?.port?.number || p.backend?.service?.port?.name }}
                </div>
              </div>
            </template>
          </el-table-column>
        </el-table>
        <el-table v-if="data.hpas?.length" :data="data.hpas" size="small">
          <el-table-column prop="name" label="HPA" min-width="160" />
          <el-table-column label="副本范围" width="140">
            <template #default="{ row }">{{ row.minReplicas ?? 1 }} ~ {{ row.maxReplicas }}（当前 {{ row.currentReplicas ?? '—' }}）</template>
          </el-table-column>
        </el-table>
      </section>
    </template>
  </div>
</template>

<style scoped>
.live-config-hint { margin: 4px 0 0; color: var(--hi-text-2); font-size: 13px; }
.live-toolbar { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 10px; }
.live-summary-badges, .tag-list { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
.live-section { display: grid; gap: 10px; }
.live-section h3 { margin: 0; font-size: 15px; }
.live-section h4 { margin: 4px 0 0; font-size: 13px; color: var(--hi-text-2); }
.cm-entry { border: 1px solid var(--hi-border-light); border-radius: 6px; overflow: hidden; }
.cm-entry-head { padding: 6px 10px; background: var(--hi-bg-soft); border-bottom: 1px solid var(--hi-border-light); font-size: 12px; }
.cm-pre { margin: 0; max-height: 280px; overflow: auto; font-size: 12px; padding: 10px; }
.elb-list { font-size: 12px; display: grid; gap: 2px; overflow-wrap: anywhere; }
.ml-8 { margin-left: 8px; }
.mt-12 { margin-top: 12px; }
.mb-12 { margin-bottom: 12px; }
</style>
