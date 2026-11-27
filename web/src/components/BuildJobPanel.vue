<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { Document, Refresh } from '@element-plus/icons-vue'
import { useRouter } from 'vue-router'
import { api } from '@/api/http'
import type { Row } from '@/api/types'
import { usePolling, confirmAction } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { useSession } from '@/stores/session'
import StatusTag from './StatusTag.vue'
import ExecutionOutput from './ExecutionOutput.vue'

const props = defineProps<{ id?: number }>()
const emit = defineEmits<{ finished: [job: Row] }>()
const router = useRouter()
const session = useSession()
const job = shallowRef<Row>()
const log = shallowRef('')
const trimmed = shallowRef(false)
const cancelling = shallowRef(false)
const reconciling = shallowRef(false)
const actionError = shallowRef('')
const active = computed(() => ['queued', 'uploading', 'running'].includes(job.value?.status))
const canCancel = computed(() => {
  const current = job.value
  return !!current && active.value && !current.cancel_requested && (
    session.scoped('project', current.project_id, 'job.cancel') ||
    (current.created_by === session.user?.id && session.scoped('project', current.project_id, 'job.cancel.own'))
  )
})
const canDeploy = computed(() => {
  const current = job.value
  return !!current && current.status === 'success' && !!current.digest && !!session.user?.deploy_enabled && session.can('deploy.view')
})
const canReconcile = computed(() => {
  const current = job.value
  return !!current && current.status === 'unknown' && (
    current.project_id != null ? session.scoped('project', current.project_id, 'build.run') : session.can('build.run')
  )
})
const logPlaceholder = computed(() => {
  if (!job.value) return logError.value ? '构建日志读取失败，可以刷新重试。' : '正在读取构建日志…'
  if (active.value) return '等待构建任务输出日志…'
  return '此任务暂无日志。'
})
const target = computed(() => [job.value?.project_name, job.value?.app_name, job.value?.environment_name, job.value?.new_tag].filter(Boolean).join(' · '))

let offset = 0
let notified = false
let selectionVersion = 0
const logChunkBytes = 256 * 1024
const visibleLogLimit = 512 * 1024
const { start: refresh, stop, error: logError } = usePolling(async signal => {
  const id = props.id
  if (!id) return false
  const current = await api.get(`/api/jobs/${id}`, {}, signal)
  if (signal.aborted || props.id !== id) return false
  job.value = current
  const chunk = await api.get<{ text: string; offset: number; has_more?: boolean }>(`/api/jobs/${id}/log`, { offset }, signal)
  if (signal.aborted || props.id !== id) return false
  const previous = offset
  offset = chunk.offset ?? previous
  const combined = (offset < previous ? '' : log.value) + (chunk.text || '')
  trimmed.value = (offset >= previous && trimmed.value) || combined.length > visibleLogLimit
  log.value = combined.slice(-visibleLogLimit)
  const more = active.value || chunk.has_more === true || (chunk.has_more === undefined && offset - previous >= logChunkBytes)
  if (!more && !notified) {
    notified = true
    emit('finished', current)
  }
  return more
}, 2000)

watch(() => props.id, id => {
  stop()
  selectionVersion++
  job.value = undefined
  log.value = ''
  logError.value = ''
  offset = 0
  notified = false
  cancelling.value = false
  actionError.value = ''
  trimmed.value = false
  if (id) refresh()
}, { immediate: true })
onBeforeUnmount(() => { selectionVersion++ })

async function cancel() {
  const id = props.id
  const selected = selectionVersion
  if (!id || !canCancel.value || cancelling.value) return
  cancelling.value = true
  actionError.value = ''
  try {
    const confirmed = await confirmAction('取消当前构建？', '正在执行的构建将停止。已经推送的镜像会保留。')
    if (!confirmed || selected !== selectionVersion || !canCancel.value) return
    await api.post(`/api/jobs/${id}/cancel`)
    if (selected === selectionVersion) refresh()
  } catch (e) {
    if (selected === selectionVersion) actionError.value = errorMessage(e, '取消失败')
  } finally {
    if (selected === selectionVersion) cancelling.value = false
  }
}
async function reconcile() {
  const id = props.id
  const selected = selectionVersion
  if (!id || !canReconcile.value || reconciling.value) return
  reconciling.value = true
  actionError.value = ''
  try {
    await api.post(`/api/jobs/${id}/reconcile`)
    if (selected === selectionVersion) refresh()
  } catch (e) {
    if (selected === selectionVersion) actionError.value = errorMessage(e, '核对失败')
  } finally {
    if (selected === selectionVersion) reconciling.value = false
  }
}
</script>

<template>
  <section class="hi-card build-log-panel" aria-labelledby="build-log-title">
    <header class="panel-heading workspace-heading">
      <h2 id="build-log-title" class="section-title"><el-icon><Document /></el-icon>构建日志</h2>
      <el-tooltip content="刷新构建日志" placement="top">
        <el-button text :icon="Refresh" :disabled="!id" aria-label="刷新构建日志" @click="refresh()" />
      </el-tooltip>
    </header>
    <el-empty v-if="!id" class="build-log-empty" :image-size="76">
      <template #description>
        <h3>暂无构建任务</h3>
        <p class="section-hint">提交构建后，可在这里查看进度、日志和 Dockerfile。</p>
      </template>
    </el-empty>
    <div v-else class="build-job-content">
      <article class="job-summary" :aria-label="`任务 #${id}`">
        <header class="job-heading">
          <h3>任务 #{{ id }}</h3>
          <StatusTag v-if="job" :status="job.status" />
          <span v-else-if="!logError" class="section-hint">正在加载…</span>
        </header>
        <p v-if="target" class="section-hint">{{ target }}</p>
        <p v-if="job?.image" class="mono job-image">{{ job.image }}</p>
      </article>
      <el-alert v-if="job?.status === 'running' && job.cancel_requested" title="正在取消构建" type="info" :closable="false" />
      <el-alert v-if="job?.error" :title="job.error" type="error" :closable="false" show-icon />
      <el-alert v-if="logError || actionError" :title="logError || actionError" type="warning" :closable="false" show-icon />
      <ExecutionOutput
        :key="id"
        :log="log"
        :log-placeholder="logPlaceholder"
        :dockerfile="job?.dockerfile"
        :trimmed="trimmed"
        log-label="构建日志内容"
        show-dockerfile
        fill
      />
      <footer class="job-footer action-group">
        <div class="action-group">
          <el-button link type="primary" @click="router.push(`/jobs/${id}`)">查看任务详情</el-button>
          <el-button v-if="canDeploy" link type="primary" @click="router.push({ path: '/releases', query: { project_id: job?.project_id, app_id: job?.app_id, job_id: id } })">发布此镜像</el-button>
        </div>
        <div class="action-group">
          <el-button v-if="canReconcile" type="primary" plain :loading="reconciling" @click="reconcile">核对仓库结果</el-button>
          <el-button v-if="canCancel" type="danger" plain :loading="cancelling" @click="cancel">取消构建</el-button>
        </div>
      </footer>
    </div>
  </section>
</template>

<style scoped lang="scss">
.build-log-panel {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  padding: 0;
  overflow: hidden;
}
.build-log-empty {
  flex: 1;
  padding: 24px 16px;
  background: var(--hi-bg-soft);

  h3 { margin: 0; color: var(--hi-text-1); font-size: 14px; font-weight: 600; }
  p { margin: 6px 0 0; }
}
.build-job-content {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  gap: 12px;
  padding: 16px 20px 12px;
}
.job-summary {
  flex: none;
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm);
  padding: 12px;
  overflow-wrap: anywhere;

  p { margin: 6px 0 0; }
}
.job-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;

  h3 { margin: 0; font-size: 14px; }
}
.job-image { color: var(--hi-text-2); font-size: 12px; }
.job-footer { flex: none; justify-content: space-between; }

@media (max-width: 1100px) {
  .build-log-empty { min-height: 220px; }
}
@media (max-width: 767px) {
  .build-job-content { padding-inline: 16px; }
}
</style>
