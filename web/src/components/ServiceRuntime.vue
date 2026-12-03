<script setup lang="ts">
import { computed } from 'vue'
import { Refresh, Monitor } from '@element-plus/icons-vue'
import type { ServiceRuntimeView } from '@/api/kubernetes'
import { eventTime, podStatus, workloadStatus } from '@/domain/runtime'
import { formatValue } from '@/domain/format'

const props = defineProps<{ runtime?: ServiceRuntimeView; loading: boolean; error: string; errorCode: string; updated: string; autoRefresh?: boolean }>()
defineEmits<{ refresh: []; 'update:autoRefresh': [value: boolean] }>()
const work = computed(() => props.runtime?.deployment)
const health = computed(() => workloadStatus(work.value || {}))
const pods = computed(() => (props.runtime?.pods || []).map(podStatus))
const accessPoints = computed(() => props.runtime?.access_points || [])
const hasAccessSection = computed(() => accessPoints.value.length > 0 || !!props.runtime?.services_error || !!props.runtime?.ingresses_error)
const events = computed(() => [...(props.runtime?.events || [])].sort((a,b) => Date.parse(eventTime(b)) - Date.parse(eventTime(a))))
const title = computed(() => ({RUNTIME_NOT_FOUND:'未找到线上工作负载', RUNTIME_ACCESS_DENIED:'集群读取权限不足', RUNTIME_TARGET_CHANGED:'登记目标已变更', CLUSTER_UNCONFIGURED:'集群尚未接入'}[props.errorCode] || '运行状态读取失败'))
</script>
<template>
  <div class="runtime-panel" :aria-busy="loading">
    <header class="runtime-head">
      <div><h3><el-icon><Monitor /></el-icon>集群运行状态</h3><p>{{ updated ? '上次成功读取 ' + updated + '（北京时间）' : '从目标集群读取工作负载、Pod 和事件。' }}</p></div>
      <div class="runtime-actions">
        <el-switch v-if="work" :model-value="!!autoRefresh" active-text="自动刷新（10s）" @update:model-value="$emit('update:autoRefresh', !!$event)" />
        <el-button :icon="Refresh" :loading="loading" @click="$emit('refresh')">刷新运行状态</el-button>
      </div>
    </header>
    <el-alert v-if="error" :title="title" :type="['RUNTIME_NOT_FOUND', 'CLUSTER_UNCONFIGURED'].includes(errorCode) ? 'info' : 'warning'" :closable="false" show-icon>
      <p>{{ error }}</p><p v-if="work">下方保留上次成功读取的数据。</p>
    </el-alert>
    <el-skeleton v-if="loading && !work" :rows="3" animated aria-label="正在读取集群状态" />
    <template v-if="work">
      <section class="work-state">
        <div class="work-identity"><div><strong>{{ work.metadata?.name }}</strong><small>{{ work.kind }} · {{ runtime?.namespace }}</small></div>
          <el-tag :type="health.state.tone" effect="light">{{ health.state.label }}</el-tag><code v-if="health.state.reason">{{ health.state.reason }}</code>
        </div>
        <el-alert v-if="health.state.detail" :title="health.state.detail" type="error" :closable="false" show-icon class="mb-12" />
        <dl class="work-metrics"><div v-for="[label,value] in health.metrics" :key="label"><dt>{{ label }}</dt><dd>{{ value ?? '—' }}</dd></div></dl>
      </section>
      <section v-if="hasAccessSection"><h4>访问入口与路由 <span v-if="accessPoints.length">{{ accessPoints.length }}</span></h4>
        <el-alert v-if="runtime?.services_error" :title="runtime.services_error" type="warning" :closable="false" show-icon class="mb-12" />
        <el-alert v-if="runtime?.ingresses_error" :title="runtime.ingresses_error" type="warning" :closable="false" show-icon class="mb-12" />
        <ul v-if="accessPoints.length" class="access-list"><li v-for="(ap, idx) in accessPoints" :key="String(ap.kind) + ':' + String(ap.name) + ':' + String(ap.target) + ':' + idx">
          <el-tag size="small" :type="ap.kind === 'Ingress' ? 'primary' : 'info'" effect="light">{{ ap.kind }}<template v-if="ap.type"> · {{ ap.type }}</template></el-tag>
          <strong>{{ ap.name }}</strong>
          <code class="mono">{{ ap.target }}</code>
        </li></ul>
      </section>
      <section><h4>Pod 实例 <span v-if="!runtime?.pods_error">{{ pods.length }}</span></h4>
        <el-alert v-if="runtime?.pods_error" :title="runtime.pods_error" type="warning" :closable="false" show-icon />
        <p v-else-if="!pods.length" class="empty-runtime">当前工作负载没有 Pod。</p>
        <ul v-else class="pod-list"><li v-for="p in pods" :key="p.name" :class="'pod-tone-' + p.state.tone">
          <div class="pod-identity">
            <strong>{{ p.name }}</strong>
            <el-tag size="small" :type="p.state.tone">{{ p.state.label }}</el-tag>
            <code v-if="p.state.reason">{{ p.state.reason }}</code>
            <small v-if="p.age" class="pod-age">{{ p.age }}</small>
          </div>
          <p v-if="p.lastTerminated" class="pod-last-term">上次容器退出：{{ p.lastTerminated }}</p>
          <p v-if="p.images.length" class="pod-image mono">{{ p.images.join(' / ') }}</p>
          <dl><div><dt>就绪容器</dt><dd>{{ p.ready }} / {{ p.total }}</dd></div><div><dt>重启次数</dt><dd>{{ p.restarts }}</dd></div><div><dt>节点</dt><dd>{{ p.node || '待调度' }}</dd></div><div><dt>Pod IP</dt><dd>{{ p.ip || '待分配' }}</dd></div></dl>
        </li></ul>
      </section>
      <section><h4>工作负载事件 <span v-if="!runtime?.events_error">{{ events.length }}</span></h4>
        <el-alert v-if="runtime?.events_error" :title="runtime.events_error" type="warning" :closable="false" show-icon />
        <p v-else-if="!events.length" class="empty-runtime">集群当前没有返回此工作负载的事件。</p>
        <ul v-else class="events"><li v-for="event in events" :key="event.metadata?.uid || event.metadata?.name">
          <div><el-tag size="small" :type="event.type==='Warning'?'warning':'info'">{{ event.type==='Warning'?'警告':event.type==='Normal'?'普通':event.type || '未知' }}</el-tag>
            <b>{{ event.reason || '集群事件' }}</b><time>{{ formatValue('event_at',eventTime(event)) }}</time><small v-if="(event.series?.count || event.count || 0)>1">{{ event.series?.count || event.count }} 次</small></div><p>{{ event.message || event.note }}</p>
        </li></ul>
      </section>
    </template>
  </div>
</template>
<style scoped>
.runtime-panel {display:grid;gap:20px;min-width:0}.runtime-head,.work-identity,.pod-identity,.events li>div {display:flex;gap:10px;align-items:center;flex-wrap:wrap}
.runtime-head {justify-content:space-between}.runtime-head h3,.runtime-panel h4 {margin:0;font-size:16px;color:var(--hi-text-1)}.runtime-head h3 {display:flex;align-items:center;gap:8px}.runtime-head .el-icon {color:var(--el-color-primary)}
.runtime-head p,.runtime-panel .el-alert p {margin:5px 0 0;color:var(--hi-text-2);line-height:1.5;font-size:13px}
.work-state {padding:16px 20px;background:var(--hi-bg-soft);border:1px solid var(--hi-border);border-radius:8px}.work-identity {margin-bottom:14px}
.work-identity strong,.pod-identity strong,.events b,.runtime-panel code,.events p {overflow-wrap:anywhere;min-width:0}.work-identity small {display:block;color:var(--hi-text-3);margin-top:3px}
.work-metrics,.pod-list dl {display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px;margin:0}.work-metrics dt,.pod-list dt {color:var(--hi-text-2);font-size:12px}
.work-metrics dd,.pod-list dd {margin:4px 0 0;overflow-wrap:anywhere}.work-metrics dd {font:600 24px/1.25 var(--hi-font-num);color:var(--hi-text-1)}
.runtime-panel h4 {margin-bottom:10px;font-size:14px}.runtime-panel h4 span,.events time,.events small,.runtime-panel code {font-size:12px;font-weight:400;color:var(--hi-text-3)}
.pod-list,.events,.access-list {list-style:none;margin:0;padding:0}.pod-list,.access-list {display:grid;gap:8px}.pod-list li,.access-list li,.empty-runtime {padding:12px 16px;border:1px solid var(--hi-border);border-radius:6px}
.access-list li {display:flex;align-items:center;gap:10px;flex-wrap:wrap;font-size:13px}.access-list li strong {color:var(--hi-text-1)}.access-list li code {color:var(--hi-text-2)}
.pod-list dl {grid-template-columns:1fr 1fr 2fr 1.4fr;margin-top:10px;font-size:13px}.pod-identity strong {font:500 13px var(--hi-font-mono)}
.runtime-actions {display:flex;align-items:center;gap:12px;flex-wrap:wrap}
.mb-12 {margin-bottom:12px}
.pod-age {color:var(--hi-text-3);font-size:12px;margin-left:auto}
.pod-image {margin:6px 0 0;font-size:12px;color:var(--hi-text-2);overflow-wrap:anywhere}
.pod-last-term {margin:6px 0 0;font-size:12px;color:var(--el-color-danger)}
.pod-tone-danger {border-left:3px solid var(--el-color-danger)}
.pod-tone-warning {border-left:3px solid var(--el-color-warning)}
.pod-tone-success {border-left:3px solid var(--el-color-success)}
.empty-runtime {margin:0;color:var(--hi-text-2);font-size:13px}.events li {border-top:1px solid var(--hi-border-light);padding:10px 0}.events p {margin:5px 0;color:var(--hi-text-2);line-height:1.5;font-size:13px}
@media(max-width:720px){.work-metrics,.pod-list dl {grid-template-columns:repeat(2,minmax(0,1fr))}.work-state{padding:14px}.pod-identity strong{width:100%}}
</style>
