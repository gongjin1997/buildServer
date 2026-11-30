<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { RecycleCandidate, RecyclePreview, RecycleTarget, RecycleResult } from '@/api/generated'
import { ApiError, api } from '@/api/http'
import { recycleTargetKey, recycleTypeNames, useRecycleDialog } from '@/composables/useRecycle'
import { errorMessage } from '@/domain/format'
import { useWorkspaceStore } from '@/stores/workspace'
import EditorDialog from './EditorDialog.vue'

const { current, close } = useRecycleDialog()
const workspace = useWorkspaceStore()
const preview = ref<RecyclePreview>()
const selected = ref<RecycleTarget[]>([])
const error = ref('')
const loading = ref(false)
const saving = ref(false)
const confirmationStale = ref(false)
let generation = 0
const targetKeys = computed(() => new Set([
  ...(current.value ? [recycleTargetKey(current.value.target)] : []),
  ...selected.value.map(recycleTargetKey),
]))
const names = computed(() => new Map([
  ...(preview.value ? [[recycleTargetKey(preview.value.target), preview.value.target.name] as const] : []),
  ...(preview.value?.candidates.map(({ object }) => [recycleTargetKey(object), object.name] as const) ?? []),
]))
const includesService = computed(() => current.value?.target.type === 'service' || selected.value.some(item => item.type === 'service'))

watch(current, () => {
  generation++
  preview.value = undefined
  selected.value = []
  error.value = ''
  confirmationStale.value = false
  loading.value = false
  saving.value = false
  if (current.value) void refresh()
})
onScopeDispose(() => close())

async function refresh(clearSelection = false) {
  const request = current.value
  if (!request) return
  const version = ++generation
  if (clearSelection) selected.value = []
  loading.value = true
  error.value = ''
  confirmationStale.value = false
  try {
    const data = await api.post<RecyclePreview>('/api/recycle/preview', { target: request.target, selected: selected.value })
    if (version === generation) preview.value = data
  } catch (reason) {
    if (version === generation) {
      confirmationStale.value = true
      error.value = reason instanceof Error ? reason.message : '无法预览删除影响'
    }
  } finally {
    if (version === generation) loading.value = false
  }
}

function choose(candidate: RecycleCandidate, checked: boolean) {
  const root = current.value?.target
  if (!root || loading.value || saving.value) return
  const key = recycleTargetKey(candidate.object)
  const next = new Map(selected.value.map(target => [recycleTargetKey(target), target]))
  if (checked) next.set(key, { type: candidate.object.type, id: candidate.object.id })
  else {
    next.delete(key)
    // Remove descendants that no longer have a selected path to the root.
    let previousSize = -1
    while (previousSize !== next.size) {
      previousSize = next.size
      for (const entry of preview.value?.candidates ?? []) {
        if (!entry.parents.some(parent => recycleTargetKey(parent) === recycleTargetKey(root) || next.has(recycleTargetKey(parent)))) {
          next.delete(recycleTargetKey(entry.object))
        }
      }
    }
  }
  selected.value = [...next.values()]
  void refresh()
}

async function apply() {
  const request = current.value
  if (!request || !preview.value?.can_apply || loading.value || saving.value || confirmationStale.value) return
  saving.value = true
  error.value = ''
  try {
    await api.post<RecycleResult>('/api/recycle/apply', {
      target: request.target,
      selected: selected.value,
      preview_token: preview.value.token,
    }, { 'Idempotency-Key': request.key })
    workspace.invalidate()
    ElMessage.success('已移入回收站')
    close(true)
  } catch (reason) {
    confirmationStale.value = !(reason instanceof ApiError) || reason.status !== 0
    error.value = errorMessage(reason, '删除未完成')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <EditorDialog :model-value="!!current" title="预览删除影响" confirm-text="移入回收站" confirm-type="danger" :busy="saving"
    :error="error" :confirm-disabled="!preview?.can_apply || loading || confirmationStale"
    @update:model-value="close()" @save="apply">
    <div v-loading="loading" class="recycle-preview" :aria-busy="loading">
      <template v-if="preview">
        <p><strong>{{ preview.target.name }}</strong> · {{ recycleTypeNames[preview.target.type] }}</p>
        <el-alert v-if="includesService" type="info" title="线上工作负载继续运行，平台保留目标登记和发布记录。" :closable="false" />
        <fieldset v-if="preview.candidates.length">
          <legend>选择同时回收的对象</legend>
          <el-checkbox v-for="candidate in preview.candidates" :key="recycleTargetKey(candidate.object)"
            :model-value="targetKeys.has(recycleTargetKey(candidate.object))"
            :disabled="loading || saving || !!error || !candidate.parents.some(parent => targetKeys.has(recycleTargetKey(parent)))"
            @change="choose(candidate, $event === true)">
            {{ candidate.object.name }} · {{ recycleTypeNames[candidate.object.type] }}
            <span v-if="candidate.required" class="muted">需同时处理</span>
          </el-checkbox>
        </fieldset>
        <div v-if="preview.blockers.length" class="recycle-blockers" role="status">
          <ul>
            <li v-for="blocker in preview.blockers" :key="recycleTargetKey(blocker.target) + blocker.message">
              <strong>{{ names.get(recycleTargetKey(blocker.target)) }}</strong> {{ blocker.message }}
            </li>
          </ul>
        </div>
      </template>
    </div>
    <template v-if="confirmationStale" #footer-leading><el-button :disabled="saving || loading" @click="refresh(true)">重新预览</el-button></template>
  </EditorDialog>
</template>

<style scoped>
.recycle-preview { min-height: 52px; display: grid; gap: 12px; }
.recycle-preview p { margin: 0; }
.recycle-preview fieldset { min-width: 0; display: grid; gap: 4px; margin: 0; border: 1px solid var(--hi-border); border-radius: 6px; }
.recycle-preview legend { font-weight: 500; }
.recycle-preview :deep(.el-checkbox) { height: auto; white-space: normal; }
.recycle-preview :deep(.el-checkbox__label) { overflow-wrap: anywhere; }
.recycle-blockers { color: var(--el-color-warning-dark-2); }
.recycle-blockers ul { margin: 0; padding-left: 1.25rem; }
</style>
