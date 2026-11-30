<script setup lang="ts">
import { computed } from 'vue'
import { Box, Cpu, Connection, FirstAidKit } from '@element-plus/icons-vue'
import type { WorkloadSpec } from "@/api/services"

const props = defineProps<{ record: { mode?: string; name?: string; spec?: WorkloadSpec }; expanded?: boolean }>()
const spec = computed<WorkloadSpec>(() => props.record.spec || {})
const inherited = '继承环境规格'
function probe(key: string, verbose = false) {
  const p = { ...spec.value.probe, ...spec.value.probes?.[key] }
  if (!p.type) return '按模板生成'
  if (p.type === 'none') return '关闭'
  const base = p.type === 'http' ? `${p.scheme || 'HTTP'} ${p.path || '/'} · ${p.port || '默认端口'}` : `TCP · ${p.port || '默认端口'}`
  if (!verbose) return base
  const timing = [
    p.periodSeconds != null && `周期 ${p.periodSeconds}s`,
    p.timeoutSeconds != null && `超时 ${p.timeoutSeconds}s`,
    p.failureThreshold != null && `阈值 ${p.failureThreshold} 次`,
  ].filter(Boolean).join(' / ')
  return timing ? `${base}（${timing}）` : base
}
const groups = computed(() => {
  const s = spec.value
  if (props.record.mode === 'image_only') return [{
    title: '纳管目标', icon: Box, help: '发布时仅替换登记容器的镜像。副本、资源和网络由集群现有工作负载管理。',
    rows: [['对象类型', s.target?.kind], ['工作负载', s.target?.name], ['目标容器', s.target?.container], ['登记 UID', s.target?.uid || '历史记录未保存']],
  }]
  const daemon = s.workload?.kind === 'DaemonSet'
  const network = s.service || {}
  const serviceEnabled = network.enabled !== false
  const ports = (network.ports || []).map(p => `${p.port} → ${p.target_port ?? p.port}`).join('、')
  const hpaMetrics = s.hpa?.enabled
    ? Object.entries(s.hpa.metrics || {})
        .filter(([, m]) => m?.enabled)
        .map(([k, m]) => `${({ cpu: 'CPU', memory: '内存', jvmMemory: 'JVM内存', qps: 'QPS' } as Record<string, string>)[k] || k} ${m.target}`)
        .join('、')
    : ''
  return [
    { title: '工作负载', icon: Box, help: '决定运行哪些容器，以及由副本数还是节点数控制规模。',
      rows: [
        ['类型', s.workload?.kind || 'Deployment'],
        ['对象基础名', s.base || props.record.name],
        ['容器名称', s.container?.name || s.base || props.record.name],
        ['目标规模', daemon ? '按匹配节点调度' : (s.replicas == null ? inherited : s.replicas + ' 个副本')],
        ...(props.expanded ? [
          ['退出等待', `${s.workload?.pre_stop_seconds ?? 0} 秒`],
          ['终止宽限期', `${s.workload?.termination_grace_period_seconds ?? 30} 秒`],
        ] : []),
      ] },
    { title: '计算资源', icon: Cpu, help: '请求值用于调度，上限约束单个容器可用的 CPU 和内存。',
      rows: [['CPU 请求', s.resources?.cpu_request || inherited], ['CPU 上限', s.resources?.cpu_limit || inherited], ['内存请求', s.resources?.memory_request || inherited], ['内存上限', s.resources?.memory_limit || inherited]] },
    { title: '网络访问', icon: Connection, help: 'Service 将请求转发到容器端口，Ingress 提供域名入口。',
      rows: [
        ['Service', serviceEnabled ? network.type || 'ClusterIP' : '关闭'],
        ['服务端口 → 容器端口', serviceEnabled ? ports || '8080 → 8080（默认）' : '未启用'],
        ['Ingress', s.ingress?.enabled ? s.ingress.host || '按环境生成域名' : '关闭'],
      ] },
    { title: '健康检查与伸缩', icon: FirstAidKit, help: '启动探针检查启动进度，就绪探针控制接流量，存活探针决定何时重启容器。',
      rows: [
        ['启动探针', probe('startupProbe', props.expanded)],
        ['就绪探针', probe('readinessProbe', props.expanded)],
        ['存活探针', probe('livenessProbe', props.expanded)],
        ['自动伸缩', daemon ? '按节点调度' : s.hpa?.enabled ? `${s.hpa.min_replicas ?? 1} 至 ${s.hpa.max_replicas ?? 4} 个副本${props.expanded && hpaMetrics ? `（${hpaMetrics}）` : ''}` : '关闭'],
      ] },
  ]
})
</script>

<template>
  <div class="spec-summary">
    <section v-for="group in groups" :key="group.title" class="spec-block">
      <h3><el-icon><component :is="group.icon" /></el-icon>{{ group.title }}</h3>
      <p>{{ group.help }}</p>
      <dl><div v-for="[label,value] in group.rows" :key="label"><dt>{{ label }}</dt><dd>{{ value ?? '未登记' }}</dd></div></dl>
    </section>
  </div>
</template>

<style scoped>
.spec-summary { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:16px }
.spec-block { border:1px solid var(--hi-border); border-radius:var(--hi-radius-sm); padding:16px 20px; min-width:0 }
.spec-block h3 { display:flex; gap:9px; align-items:center; margin:0; font-size:15px; color:var(--hi-text-1) }
.spec-block h3 .el-icon { color:var(--el-color-primary); font-size:17px }
.spec-block p { color:var(--hi-text-2); line-height:1.65; margin:7px 0 12px; font-size:13px }
.spec-block dl { margin:0 }
.spec-block dl div { display:grid; grid-template-columns:minmax(92px,40%) 1fr; gap:12px; padding:7px 0; border-top:1px solid var(--hi-border-light); font-size:13px }
.spec-block dt { color:var(--hi-text-3) }
.spec-block dd { margin:0; color:var(--hi-text-1); overflow-wrap:anywhere }
@media(max-width:850px){.spec-summary{grid-template-columns:1fr}.spec-block{padding:15px}}
</style>
