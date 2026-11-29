<script setup lang="ts">
import { onScopeDispose, shallowRef } from 'vue'
import { request } from '@/api/http'
import type { Row } from '@/api/types'
import EditorDialog from './EditorDialog.vue'

type Capability = { resource: string; verb: string; message?: string }
type Check = { stage: string; status: string; message: string; capabilities?: Capability[] }
const props = defineProps<{ cluster: Row }>()
const emit = defineEmits<{ close: []; tested: [] }>()
const namespace = shallowRef('')
const testedNamespace = shallowRef('')
const checks = shallowRef<Check[]>([])
const busy = shallowRef(false)
const error = shallowRef('')
const statuses = { passed: ['通过', 'success'], failed: ['失败', 'danger'], skipped: ['未验证', 'info'], unsupported: ['能力缺口', 'warning'] } as const
const stages: Record<string, string> = { cloud: '云侧鉴权', kubernetes: 'Kubernetes 数据面', namespace: '命名空间发布权限', dry_run: '清单服务端 Dry-run' }
const verbs: Record<string, string> = { get: '读取', create: '创建', patch: '更新', list: '列出', delete: '删除' }
let pending: AbortController | undefined
onScopeDispose(() => pending?.abort())

async function test() {
  if (busy.value) return
  const target = namespace.value.trim()
  checks.value = []
  error.value = ''
  if (target && !/^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(target)) {
    error.value = '请输入有效的 Kubernetes 命名空间名称'
    return
  }
  busy.value = true
  const controller = new AbortController()
  pending = controller
  try {
    const result = await request<{ checks: Check[] }>('/api/clusters/' + props.cluster.id + '/test', {
      method: 'POST', data: { namespace: target }, signal: controller.signal,
    })
    if (controller.signal.aborted) return
    checks.value = result.checks || []
    testedNamespace.value = target
    emit('tested')
  } catch (reason) {
    if (!controller.signal.aborted) error.value = reason instanceof Error ? reason.message : '连接测试失败'
  } finally {
    if (!controller.signal.aborted) busy.value = false
  }
}
function status(key: string) { return statuses[key as keyof typeof statuses] || statuses.skipped }
</script>

<template>
  <EditorDialog :model-value="true" :title="'测试 CCE 连接 · ' + cluster.name" size="small" confirm-text="开始测试" :busy="busy" :error="error"
    @save="test" @update:model-value="(value) => { if (!value) emit('close') }">
    <div class="stack">
      <el-form label-position="top" @submit.prevent="test">
        <el-form-item label="发布命名空间（可选）">
          <el-input v-model="namespace" aria-label="发布命名空间" placeholder="填写此集群中的命名空间名称" :disabled="busy" />
        </el-form-item>
      </el-form>
      <div v-if="checks.length" class="connection-checks" role="status">
        <p v-if="testedNamespace" class="muted">已预检命名空间 {{ testedNamespace }}</p>
        <div v-for="check in checks" :key="check.stage" class="connection-check">
          <div class="connection-check-title">
            <strong>{{ stages[check.stage] || check.stage }}</strong>
            <el-tag :type="status(check.status)[1]" size="small">{{ status(check.status)[0] }}</el-tag>
          </div>
          <p class="muted">{{ check.message }}</p>
          <ul v-if="check.capabilities?.length">
            <li v-for="capability in check.capabilities" :key="capability.resource + capability.verb">
              {{ verbs[capability.verb] || capability.verb }} {{ capability.resource }}{{ capability.message ? ' · ' + capability.message : '' }}
            </li>
          </ul>
        </div>
      </div>
    </div>
  </EditorDialog>
</template>

<style scoped>
.connection-checks { display: grid; gap: 12px; }
.connection-checks p { margin: 0; }
.connection-check { display: grid; gap: 6px; border-block-start: 1px solid var(--el-border-color-lighter); padding-block-start: 10px; }
.connection-check-title { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.connection-check ul { margin: 0; padding-inline-start: 20px; }
</style>
