<script setup lang="ts">
import { computed, onScopeDispose, shallowRef, watch } from 'vue'
import { api } from '@/api/http'
import type { PageResult } from '@/api/types'
import type { LegacyFields } from '@/api/legacy'
import { useSession } from '@/stores/session'
import DeploymentDialog from './DeploymentDialog.vue'

interface Build {
  id: number
  image: string
  digest?: string
  new_tag?: string
}
const props = defineProps<{ unit: LegacyFields; manifest: LegacyFields }>()
const session = useSession()
const target = computed(() => props.manifest.target || {})
const base = computed(() => '/api/services/' + props.unit.id)
const builds = shallowRef<Build[]>([])
const buildId = shallowRef<number>()
const selectedBuild = computed(() => builds.value.find((build) => build.id === buildId.value))
const buildLoading = shallowRef(false)
const buildError = shallowRef('')
const buildReload = shallowRef(0)
const liveImage = shallowRef('')
const liveLoading = shallowRef(false)
const liveError = shallowRef('')
const targetReplaced = shallowRef(false)
const publishingJob = shallowRef<number>()
let liveRequest: AbortController | undefined
onScopeDispose(() => liveRequest?.abort())
const canReadLive = computed(() => props.manifest.can_observe ?? session.scoped('namespace', Number(props.manifest.namespace_id || props.unit.namespace_id), 'namespace.view'))
const canPublish = computed(() => session.user?.deploy_enabled && !!(props.manifest.permissions || props.unit.permissions)?.['service.deploy'])
const change = computed(() => {
  const next = selectedBuild.value?.image
  if (!next) return undefined
  if (canReadLive.value && liveImage.value) return { changed: liveImage.value !== next, source: '线上工作负载' }
  if (props.manifest.previous_image) return { changed: props.manifest.previous_image !== next, source: '上次成功发布' }
  return undefined
})

watch([base, buildReload], async ([path], previous, onCleanup) => {
  buildLoading.value = true
  buildError.value = ''
  if (path !== previous?.[0]) {
    builds.value = []
    buildId.value = undefined
    publishingJob.value = undefined
  }
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const result = await api.get<PageResult<Build>>(path + '/builds', { limit: 100 }, controller.signal)
    if (!controller.signal.aborted) {
      builds.value = result.items || []
      if (!selectedBuild.value) buildId.value = undefined
    }
  } catch (error) {
    if (!controller.signal.aborted) buildError.value = error instanceof Error ? error.message : '构建版本读取失败'
  } finally {
    if (!controller.signal.aborted) buildLoading.value = false
  }
}, { immediate: true })
watch(() => [base.value, target.value.uid, target.value.container], () => {
  liveRequest?.abort()
  liveLoading.value = false
  liveImage.value = ''
  liveError.value = ''
  targetReplaced.value = false
})
async function readLive() {
  if (!canReadLive.value || liveLoading.value || !target.value.uid) return
  liveRequest?.abort()
  const controller = new AbortController()
  liveRequest = controller
  const { uid, container } = target.value
  liveLoading.value = true
  liveError.value = ''
  liveImage.value = ''
  try {
    const result = await api.get<LegacyFields>(base.value + '/runtime', {}, controller.signal)
    if (controller.signal.aborted) return
    const workload = result.deployment
    targetReplaced.value = workload?.metadata?.uid !== uid
    if (targetReplaced.value) {
      liveError.value = '线上工作负载 UID 与登记目标不一致，请重新纳管。'
      return
    }
    const values = workload.spec?.template?.spec?.containers
    const containers: LegacyFields[] = Array.isArray(values) ? values : []
    const image = containers.find((row) => row.name === container)?.image
    if (typeof image !== 'string' || !image) {
      liveError.value = '线上工作负载缺少登记容器的镜像。'
      return
    }
    liveImage.value = image
  } catch (error) {
    if (!controller.signal.aborted) liveError.value = error instanceof Error ? error.message : '线上镜像读取失败'
  } finally {
    if (!controller.signal.aborted) liveLoading.value = false
  }
}
</script>

<template>
  <div class="stack image-only-preview">
    <div class="target-meta">
      <span>镜像纳管 · {{ target.kind }}/{{ target.name }} · 容器 {{ target.container }}</span>
      <RouterLink :to="'/services/' + unit.id">查看现有服务</RouterLink>
    </div>
    <dl class="image-comparison" aria-label="容器镜像对照">
      <div>
        <dt>上次成功发布的镜像</dt>
        <dd><code v-if="manifest.previous_image">{{ manifest.previous_image }}</code><span v-else class="muted">未发布</span></dd>
      </div>
      <div v-if="canReadLive">
        <dt>线上工作负载镜像</dt>
        <dd><code v-if="liveImage">{{ liveImage }}</code><span v-else class="muted">{{ liveError ? '未取得有效镜像' : '尚未读取' }}</span></dd>
      </div>
      <div>
        <dt>目标构建镜像</dt>
        <dd><code v-if="selectedBuild">{{ selectedBuild.image }}</code><span v-else class="muted">请选择目标构建</span></dd>
      </div>
      <div v-if="selectedBuild?.digest">
        <dt>目标镜像摘要</dt>
        <dd><code>{{ selectedBuild.digest }}</code></dd>
      </div>
    </dl>
    <el-alert v-if="liveError" type="warning" :title="liveError" :closable="false" show-icon />
    <p v-else-if="canReadLive && !target.uid" class="muted status-note">登记目标缺少工作负载 UID。重新纳管后可读取线上镜像。</p>
    <el-alert v-if="buildError" type="error" :title="buildError" :closable="false" show-icon>
      <el-button link type="primary" @click="buildReload++">重试</el-button>
    </el-alert>
    <div class="filter-bar">
      <el-select v-model="buildId" aria-label="目标构建" placeholder="选择目标构建" :loading="buildLoading" filterable clearable
        no-data-text="暂无成功构建">
        <el-option v-for="build in builds" :key="build.id" :value="build.id" :label="'#' + build.id + ' · ' + (build.new_tag || build.image)" />
      </el-select>
      <el-button v-if="canReadLive" :disabled="!target.uid" :loading="liveLoading" @click="readLive">读取线上镜像</el-button>
      <el-button v-if="canPublish" type="primary" :disabled="!selectedBuild?.digest || liveLoading || targetReplaced"
        @click="publishingJob = selectedBuild?.id">发起镜像发布</el-button>
    </div>
    <div v-if="selectedBuild" class="image-change" aria-live="polite">
      <template v-if="change">
        <el-tag size="small" :type="change.changed ? 'warning' : 'info'">{{ change.changed ? '镜像地址有变更' : '镜像地址一致' }}</el-tag>
        <span class="muted">对照 {{ change.source }}</span>
      </template>
      <span v-else class="muted">暂无可对照的镜像记录</span>
      <span v-if="!selectedBuild.digest" class="muted">此构建缺少镜像摘要</span>
    </div>
    <DeploymentDialog v-if="publishingJob" :service-id="unit.id" :job-id="publishingJob" @close="publishingJob = undefined" />
  </div>
</template>

<style scoped>
.target-meta,.image-change { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 12px; overflow-wrap: anywhere; }
.image-comparison { margin: 0; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px var(--hi-gap); }
.image-comparison > div { min-width: 0; padding: 7px 10px; background: var(--hi-bg-soft); border-radius: 4px; }
.image-comparison dt { font-size: 12px; color: var(--hi-text-2); }
.image-comparison dd { margin: 3px 0 0; overflow-wrap: anywhere; }
.status-note { margin: 0; }
.filter-bar > .el-select { flex: 0 1 320px; min-width: 0; }
@media (max-width: 767px) { .image-comparison { grid-template-columns: 1fr; } }
</style>
