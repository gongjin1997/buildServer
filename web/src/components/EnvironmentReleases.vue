<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { confirmAction, usePolling } from '@/composables/workflow'
import { useSession } from '@/stores/session'
import type { TableHandle } from '@/components/dataTable'
import DataTable from './DataTable.vue'
import EditorDialog from './EditorDialog.vue'
import StatusTag from './StatusTag.vue'
interface ConfigRelease {
  id: number; environment_id: number; status: string; items?: { id: number; status: string; name?: string; deployment_id?: number; deployment_status?: string }[]
}
interface ReleaseCandidate { id: number; name: string; project_name?: string; app_name?: string; preview_token: string; can_deploy: boolean }
const props = defineProps<{ environmentId: number }>(),
  session = useSession(),
  router = useRouter()
const endpoint = computed(() => '/api/environments/' + props.environmentId + '/config-releases')
const open = ref(false),
  choice = ref<Record<string, string>>({}),
  busy = ref(false),
  cancelling = ref(false),
  error = ref(''),
  onlyAffected = ref(true),
  search = ref(''),
  debouncedSearch = ref(''),
  key = ref(''),
  selected = ref<ConfigRelease | null>(null),
  history = ref<TableHandle>(),
  preview = ref<TableHandle>()
const batchHeading = ref<HTMLElement>()
let progressController: AbortController | undefined
let searchTimer: ReturnType<typeof setTimeout> | undefined
onBeforeUnmount(() => {
  progressController?.abort()
  clearTimeout(searchTimer)
})
watch(search, (value) => {
  clearTimeout(searchTimer)
  if (!value) {
    debouncedSearch.value = ''
    return
  }
  searchTimer = setTimeout(() => { debouncedSearch.value = value }, 250)
})
watch(
  () => props.environmentId,
  () => {
    progressController?.abort()
    open.value = false
    error.value = ''
    selected.value = null
    choice.value = {}
  },
)
const count = computed(() => Object.keys(choice.value).length)
const progressPoll = usePolling(async (signal) => {
  const id = selected.value?.id
  if (!id || selected.value?.status !== 'running') return false
  const row = await api.get<ConfigRelease>('/api/config-releases/' + id, {}, signal)
  if (signal.aborted || selected.value?.id !== id) return false
  selected.value = row
  if (row.status !== 'running') {
    await history.value?.reload(true)
    return false
  }
  return true
}, 3000, { immediate: false, backoff: true })
watch(() => [selected.value?.id, selected.value?.status], ([id, status]) => {
  if (id && status === 'running') progressPoll.start()
  else progressPoll.stop()
})
async function closePreview() {
  return !count.value || confirmAction('退出配置发布预览？', '当前已勾选的服务选择将被清空。')
}
function show() {
  choice.value = {}
  key.value = requestId()
  error.value = ''
  onlyAffected.value = true
  search.value = ''
  open.value = true
}
watch(
  () => router?.currentRoute?.value?.query?.open_preview,
  (flag) => {
    if (flag !== '1' || !session.environment(props.environmentId, 'environment.config')) return
    show()
    const currentQuery = router?.currentRoute?.value?.query || {}
    const { open_preview: _, ...rest } = currentQuery
    if (typeof router?.replace === 'function') void router.replace({ query: rest })
  },
  { immediate: true },
)
function toggle(r: ReleaseCandidate, checked: boolean) {
  if (checked) {
    if (count.value >= 100) {
      ElMessage.warning('一个批次最多 100 个服务')
      return
    }
    choice.value[r.id] = r.preview_token
  } else delete choice.value[r.id]
  key.value = requestId()
}
async function progress(id: number, focusHeading = false) {
  progressController?.abort()
  const controller = new AbortController()
  progressController = controller
  try {
    const row = await api.get<ConfigRelease>('/api/config-releases/' + id, {}, controller.signal)
    if (controller.signal.aborted) return
    if (row.environment_id !== props.environmentId) {
      error.value = '该批次不属于当前环境'
      return
    }
    error.value = ''
    selected.value = row
    if (focusHeading) {
      await nextTick()
      if (!controller.signal.aborted) batchHeading.value?.focus()
    }
  } catch (e) {
    if (!controller.signal.aborted) error.value = errorMessage(e, '加载批次失败')
  }
}
watch(() => router.currentRoute?.value.query.open_batch, (value) => {
  if (typeof value !== 'string' || !/^[1-9]\d*$/.test(value) || !Number.isSafeInteger(Number(value))) return
  const { open_batch: _, ...query } = router.currentRoute.value.query
  void router.replace({ query })
  void progress(Number(value), true)
}, { immediate: true })
async function publish() {
  if (busy.value) return
  if (!count.value) {
    error.value = '请先勾选有配置变更的服务'
    return
  }
  const environment = props.environmentId
  const tokens = { ...choice.value }
  const body = { service_ids: Object.keys(tokens).map(Number), preview_tokens: tokens }
  const requestKey = key.value
  busy.value = true
  try {
    const confirmed = await confirmAction(
      '为选中的 ' + body.service_ids.length + ' 个服务发布配置？',
      '将固定本次预览的输入版本，按各命名空间的发布策略执行。',
    )
    if (!confirmed || environment !== props.environmentId) return
    error.value = ''
    const result = await api.post<{id: number}>(endpoint.value, body, { 'Idempotency-Key': requestKey })
    if (environment !== props.environmentId) return
    open.value = false
    window.dispatchEvent(new Event('swr-v4:inbox-changed'))
    await history.value?.reload()
    if (environment === props.environmentId) await progress(result.id)
  } catch (e) {
    if (environment !== props.environmentId) return
    error.value = errorMessage(e, '提交配置发布失败')
    if ((e as { status?: number }).status === 409) {
      choice.value = {}
      key.value = requestId()
      await preview.value?.reload()
    }
  } finally {
    busy.value = false
  }
}
async function cancel() {
  if (!selected.value || cancelling.value) return
  const id = selected.value.id
  const environment = props.environmentId
  cancelling.value = true
  let submitted = false
  try {
    const confirmed = await confirmAction('停止批次 #' + id + ' 的后续服务？', '未下发的服务将跳过，已经创建发布单的服务继续按各自的状态执行。')
    if (!confirmed || environment !== props.environmentId || id !== selected.value?.id) return
    error.value = ''
    submitted = true
    await api.post('/api/config-releases/' + id + '/cancel')
    window.dispatchEvent(new Event('swr-v4:inbox-changed'))
  } catch (e) {
    if (environment === props.environmentId) error.value = errorMessage(e, '停止批次失败')
  } finally {
    if (submitted && environment === props.environmentId && id === selected.value?.id) {
      await progress(id)
      await history.value?.reload()
    }
    cancelling.value = false
  }
}
defineExpose({ reload: () => history.value?.reload() })
</script>
<template>
  <div class="stack">
    <el-alert v-if="error && !open" type="error" :title="error" :closable="false" />
    <!-- @vue-generic {ConfigRelease} -->
    <DataTable
      ref="history"
      :endpoint="endpoint"
      title="配置生效批次"
      empty-title="还没有配置生效批次"
      :columns="[
        { field: 'id', title: '批次' },
        { field: 'status', title: '状态' },
        { field: 'created_at', title: '创建时间' },
        { field: 'finished_at', title: '完成时间' },
      ]"
    >
      <template #operations
        ><el-button v-if="session.can('deploy.view')" @click="router.push({path:'/releases',query:{environment_id:environmentId,tab:'history'}})">环境发布记录</el-button><el-button v-if="session.environment(props.environmentId, 'environment.config')" type="primary" @click="show"
          >预览配置影响</el-button
        ></template
      >
      <template #actions="{ row }"
        ><el-button type="primary" link @click="progress(row.id)">查看批次</el-button></template
      >
      <template #empty>
        <p class="release-empty-help">修改全局配置、部署单元配置或证书后，先「预览配置影响」，确认受影响的部署单元再批量生效。</p>
        <el-button v-if="session.environment(props.environmentId, 'environment.config')" type="primary" @click="show">预览配置影响</el-button>
      </template></DataTable
    >
    <section v-if="selected" class="hi-card">
      <div class="panel-heading">
        <div class="flex gap-8"><h3 ref="batchHeading" tabindex="-1">批次 #{{ selected.id }}</h3><StatusTag :status="selected.status" /></div>
        <div class="action-group">
          <el-button @click="progress(selected.id)">刷新进度</el-button
          ><el-button
            v-if="selected.status === 'running' && session.environment(props.environmentId, 'environment.config')"
            type="danger"
            plain
            :loading="cancelling" @click="cancel"
            >停止后续服务</el-button
          >
        </div>
      </div>
      <el-table :data="selected.items"
        ><el-table-column prop="service_name" label="服务" /><el-table-column
          label="批次状态"
        ><template #default="{ row }"><StatusTag :status="row.status" /></template></el-table-column><el-table-column label="发布状态"><template #default="{ row }"><StatusTag v-if="row.deployment_status" :status="row.deployment_status" /><span v-else class="muted">—</span></template></el-table-column><el-table-column
          prop="message"
          label="结果"
        /><el-table-column label="发布"
          ><template #default="{ row }"
            ><el-button v-if="row.deployment_id" link type="primary" @click="router.push('/releases/' + row.deployment_id)"
              >查看发布</el-button
            ></template
          ></el-table-column
        ></el-table
      >
    </section>
    <EditorDialog
      v-model="open"
      title="预览配置影响"
      size="wide"
      :before-close="closePreview"
      :error="error"
      :busy="busy"
      :confirm-disabled="!count"
      :confirm-text="'发布选中的 ' + count + ' 个服务'"
      @save="publish"
    >
      <!-- @vue-generic {ReleaseCandidate} -->
      <DataTable
        v-if="open"
        ref="preview"
        :endpoint="endpoint + '/preview'"
        :params="{ affected: onlyAffected ? 'true' : '', q: debouncedSearch }"
        title="服务影响范围"
        :columns="[
          { field: 'project_name', title: '项目' },
          { field: 'app_name', title: '应用' },
          { field: 'name', title: '服务' },
          { field: 'namespace_name', title: '命名空间' },
          { field: 'reason', title: '影响原因', minWidth: 240 },
        ]"
      >
        <template #toolbar
          ><el-input
            v-model="search"
            clearable
            aria-label="筛选发布目标"
            placeholder="服务、项目、应用或命名空间"
          /><el-checkbox v-model="onlyAffected">仅显示有变更的服务</el-checkbox></template
        >
        <template #actions="{ row }"
          ><el-checkbox
            :aria-label="'选择 ' + row.name"
            :disabled="busy || !row.can_deploy"
            :model-value="!!choice[row.id]"
            @update:model-value="toggle(row, $event === true)"
            >选择</el-checkbox
          ></template
        >
      </DataTable></EditorDialog
    >
  </div>
</template>

<style scoped>
.release-empty-help { max-width: 440px; margin: 0 auto 12px; color: var(--hi-text-3); font-size: var(--hi-type-label); line-height: 1.7; text-align: center; }
</style>
