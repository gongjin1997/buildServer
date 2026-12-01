<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { LegacyFields } from '@/api/legacy'
import { useSession } from '@/stores/session'
import { errorMessage } from '@/domain/format'
import { requestId } from '@/domain/request-id'
import { confirmAction, useDraft } from '@/composables/workflow'
import type { TableHandle } from '@/components/dataTable'
import DataTable from './DataTable.vue'
import EditorDialog from './EditorDialog.vue'
const props = defineProps<{ environment: LegacyFields }>(),
  emit = defineEmits<{ updated: [] }>()
const route = useRoute()
const session = useSession(),
  table = ref<TableHandle>(),
  open = ref(false),
  busy = ref(false),
  error = ref(''),
  request = ref<LegacyFields>({ items: [] }),
  draft = ref<LegacyFields>({}),
  key = ref(''),
  active = ref(0)
const { clean, allowed } = useDraft(draft)
const path = computed(() => '/api/environments/' + props.environment.id + '/preparations')
const canPrepare = computed(
  () =>
    session.environment(props.environment.id, 'cluster.manage') && session.environment(props.environment.id, 'environment.config') && session.user?.deploy_enabled,
)
const registries = computed<LegacyFields[]>(() =>
  (request.value.items.find((x: LegacyFields) => x.key === 'swr')?.options || []).filter(
    (r: LegacyFields) => (!request.value.selections?.swr || r.id===request.value.selections.swr) && (r.scope_type !== 'namespace' || r.scope_id === draft.value.namespace_id),
  ),
)
let timer: ReturnType<typeof setTimeout> | undefined
function stop() {
  clearTimeout(timer)
  active.value = 0
}
onBeforeUnmount(stop)
watch(
  () => props.environment.id,
  () => {
    stop()
    open.value = false
    error.value = ''
  },
)
async function poll() {
  const target = path.value,
    task = active.value
  if (!task) return
  try {
    const r = await api.get<LegacyFields>(target + '/' + task)
    if (active.value !== task || path.value !== target) return
    await table.value?.reload(true)
    if (['queued', 'running'].includes(r.status)) {
      timer = setTimeout(poll, 1500)
    } else {
      stop()
      emit('updated')
    }
  } catch (e) {
    error.value = errorMessage(e, '轮询准备进度失败')
    stop()
  }
}
async function edit() {
  try {
    const environmentId = props.environment.id
    const state = await api.get<LegacyFields>('/api/environments/' + environmentId + '/resource-request')
    if (environmentId !== props.environment.id) return
    request.value = state
    const namespaces: { id: number }[] = props.environment.namespaces || []
    const preferred = namespaces.find(ns => ns.id === state.selections?.namespace)
    draft.value = {
      namespace_id: preferred?.id ?? (namespaces.length === 1 ? namespaces[0]?.id : undefined),
      secret_mode: 'reference',
      secret_name: '',
      registry_id: request.value.selections.swr,
    }
    clean()
    key.value = requestId()
    error.value = ''
    open.value = true
  } catch (e) {
    error.value = errorMessage(e, '加载环境准备参数失败')
  }
}
async function submit() {
  if (busy.value) return
  const d = draft.value
  if (
    !d.namespace_id ||
    (d.secret_mode !== 'namespace' && !d.secret_name) ||
    (d.secret_mode === 'manage' && !d.registry_id)
  ) {
    error.value = '请补齐目标与拉取信息'
    return
  }
  const ns = (props.environment.namespaces || []).find((n: LegacyFields) => n.id === d.namespace_id)
  if (
    !(await confirmAction(
      '确认准备目标命名空间 ' + (ns?.name || '#' + d.namespace_id) + '？',
      d.secret_mode === 'namespace'
        ? '将核对并按需创建该 Namespace。'
        : '目标 Secret 为 ' + d.secret_name + '，成功后写入命名空间部署档案。',
    ))
  )
    return
  busy.value = true
  error.value = ''
  try {
    const version = registries.value.find((r) => r.id === d.registry_id)?.version
    const task = await api.post<LegacyFields>(
      path.value,
      { ...d, registry_version: version },
      { 'Idempotency-Key': key.value },
    )
    clean()
    open.value = false
    stop()
    active.value = task.id
    await table.value?.reload()
    void poll()
    ElMessage.success('准备任务已提交')
  } catch (e) {
    error.value = errorMessage(e, '提交准备任务失败')
  } finally {
    busy.value = false
  }
}
async function retry(row: LegacyFields) {
  if (!(await confirmAction('按原目标和版本重试？'))) return
  try {
    await api.post(path.value + '/' + row.id + '/retry')
    stop()
    active.value = row.id
    void poll()
  } catch (e) {
    error.value = errorMessage(e, '重试准备任务失败')
  }
}
</script>
<template>
  <div class="stack">
    <p class="field-help">每次选择一个命名空间，核对或创建 Namespace、引用或写入镜像拉取 Secret。执行结果会显示在下方。
      <RouterLink v-if="!environment.namespaces?.length" :to="{ query: { ...route.query, tab: 'infra', panel: 'namespaces' } }">先关联命名空间</RouterLink>
    </p>
    <el-alert v-if="error && !open" :title="error" type="error" :closable="false" />
    <!-- @vue-generic {LegacyFields} -->
    <DataTable
      ref="table"
      :endpoint="path"
      title="集群准备记录"
      :columns="[
        { field: 'namespace_name', title: '命名空间' },
        { field: 'secret_name', title: '拉取 Secret' },
        { field: 'namespace_result', title: 'Namespace 回执' },
        { field: 'secret_result', title: 'Secret 回执' },
        { field: 'status', title: '状态' },
        { field: 'message', title: '原因' },
      ]"
    >
      <template #operations
        ><el-button @click="table?.reload()">刷新记录</el-button
        ><el-button v-if="canPrepare" type="primary" :disabled="!environment.namespaces?.length" @click="edit">准备命名空间或拉取凭据</el-button></template
      >
      <template #actions="{ row }"
        ><el-button v-if="canPrepare && row.status === 'failed'" link type="primary" @click="retry(row)"
          >按原目标重试</el-button
        ></template
      >
    </DataTable>
    <EditorDialog
      v-model="open"
      title="准备命名空间或拉取凭据"
      size="small"
      :before-close="allowed"
      :error="error"
      :busy="busy"
      confirm-text="确认准备"
      @save="submit"
      ><el-form label-position="top">
        <el-form-item label="目标命名空间"
          ><el-select v-model="draft.namespace_id" aria-label="目标命名空间" placeholder="选择本次准备的命名空间"
            ><el-option
              v-for="n in environment.namespaces"
              :key="n.id"
              :label="n.name"
              :value="n.id" /></el-select>
          <p v-if="environment.namespaces?.length > 1" class="field-help">每次准备一个命名空间，拉取凭据分别保存。</p>
        </el-form-item>
        <el-form-item label="准备方式"
          ><el-radio-group v-model="draft.secret_mode"
            ><el-radio-button value="namespace">仅准备命名空间</el-radio-button
            ><el-radio-button value="reference">引用已有 Secret</el-radio-button
            ><el-radio-button value="manage">创建或更新 Secret</el-radio-button></el-radio-group
          ></el-form-item
        >
        <el-form-item v-if="draft.secret_mode !== 'namespace'" label="拉取 Secret 名称"
          ><el-input v-model="draft.secret_name" aria-label="拉取 Secret 名称"
        /></el-form-item>
        <el-form-item v-if="draft.secret_mode === 'manage'" label="拉取仓库"
          ><el-select v-model="draft.registry_id" aria-label="拉取仓库"
            ><el-option
              v-for="r in registries"
              :key="r.id"
              :value="r.id"
              :label="r.name + ' · v' + r.version" /></el-select
        ></el-form-item> </el-form
    ></EditorDialog>
  </div>
</template>
