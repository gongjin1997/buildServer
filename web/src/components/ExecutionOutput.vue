<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { DocumentCopy } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'

const props = withDefaults(defineProps<{
  log: string
  dockerfile?: string
  showDockerfile?: boolean
  logPlaceholder?: string
  logLabel?: string
  trimmed?: boolean
  fill?: boolean
}>(), {
  logPlaceholder: '暂无日志。',
  logLabel: '执行日志内容',
})

const tab = shallowRef<'log' | 'dockerfile'>('log')
const following = shallowRef(true)
const logPane = ref<HTMLElement>()
const showingLog = computed(() => !props.showDockerfile || tab.value === 'log')
const output = computed(() => (showingLog.value ? props.log : props.dockerfile || ''))
const contentLabel = computed(() => (showingLog.value ? '日志' : 'Dockerfile'))
const copyLabel = computed(() => (showingLog.value ? '复制日志' : '复制 Dockerfile'))

onMounted(scrollToLatest)
watch([() => props.log, showingLog], () => void scrollToLatest())

async function scrollToLatest() {
  await nextTick()
  if (showingLog.value && following.value && logPane.value)
    logPane.value.scrollTop = logPane.value.scrollHeight
}
function logScrolled() {
  const element = logPane.value
  if (!showingLog.value || !element) return
  following.value = element.scrollHeight - element.scrollTop - element.clientHeight < 32
}
function follow(value: boolean) {
  following.value = value
  if (value) void scrollToLatest()
}
async function copyText(value: string) {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value)
      return true
    } catch {
      // The same interface can be served over HTTP or with clipboard permission denied.
    }
  }
  const previous = document.activeElement instanceof HTMLElement ? document.activeElement : undefined
  const field = document.createElement('textarea')
  field.value = value
  field.readOnly = true
  field.tabIndex = -1
  field.style.position = 'fixed'
  field.style.opacity = '0'
  document.body.append(field)
  try {
    field.select()
    return !!document.execCommand?.('copy')
  } catch {
    return false
  } finally {
    field.remove()
    previous?.focus({ preventScroll: true })
  }
}
async function copyOutput() {
  const value = output.value
  if (!value) return
  const label = contentLabel.value
  if (await copyText(value)) ElMessage.success(`${label}已复制`)
  else ElMessage.error('复制失败，可手动选中内容复制。')
}
</script>

<template>
  <div class="execution-output" :class="{ 'is-fill': fill }">
    <div class="output-toolbar">
      <el-radio-group v-if="showDockerfile" v-model="tab" size="small" aria-label="日志内容">
        <el-radio-button value="log">实时日志</el-radio-button>
        <el-radio-button value="dockerfile">Dockerfile</el-radio-button>
      </el-radio-group>
      <div class="action-group output-actions">
        <el-checkbox v-if="showingLog" :model-value="following" @update:model-value="follow($event === true)">跟随日志</el-checkbox>
        <el-button size="small" :icon="DocumentCopy" :disabled="!output" @click="copyOutput">{{ copyLabel }}</el-button>
      </div>
    </div>
    <p v-if="showingLog && trimmed" class="section-hint output-trimmed">当前显示最近的日志输出。</p>
    <pre v-show="showingLog" ref="logPane" class="console-output output-pane" :aria-label="logLabel" tabindex="0" @scroll="logScrolled">{{ log || logPlaceholder }}</pre>
    <pre v-if="showDockerfile" v-show="!showingLog" class="console-output output-pane" aria-label="Dockerfile 内容" tabindex="0">{{ dockerfile || '开始构建后，这里会显示实际执行的 Dockerfile。' }}</pre>
  </div>
</template>

<style scoped lang="scss">
.execution-output {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  min-height: 0;
}
.output-toolbar {
  display: flex;
  align-items: center;
  flex: none;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px 8px;
}
.output-actions {
  margin-left: auto;

  :deep(.el-checkbox) { margin: 0; }
  :deep(.el-checkbox__label) { font-size: 12px; }
}
.output-trimmed { flex: none; margin: 0; }
.output-pane {
  min-height: 200px;
  max-height: min(520px, 65vh);
  margin: 0;
  padding: 12px;
  overflow: auto;
}
.is-fill {
  flex: 1;

  .output-pane {
    flex: 1;
    min-height: 0;
    max-height: none;
  }
}
@media (max-width: 1100px) {
  .is-fill .output-pane { min-height: 220px; max-height: 440px; }
}
</style>
