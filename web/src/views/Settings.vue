<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Cpu, Lock, Operation } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { LiveSettingsView } from '@/api/generated'
import Fields from '@/components/Fields.vue'
import PageHeader from '@/components/PageHeader.vue'
import SectionNav from '@/components/SectionNav.vue'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { validateFields, type Field, type FormValues } from '@/domain/forms'
import { useSession } from '@/stores/session'

const route = useRoute(), router = useRouter(), session = useSession()
const sections = [
  { key: 'general', title: '通用设置', icon: Operation },
  { key: 'build', title: '构建配置', icon: Cpu },
  { key: 'security', title: '安全策略', icon: Lock },
] as const
const fields: Record<typeof sections[number]['key'], Field[]> = {
  general: [
    { key: 'site_name', label: '平台名称', required: true },
    { key: 'deploy_enabled', label: '启用应用发布', type: 'boolean', help: '关闭后会取消尚未下发的发布任务。' },
  ],
  build: [
    { key: 'max_concurrent', label: '最大并发', type: 'number', min: 1, max: 20 },
    { key: 'max_upload_mb', label: '上传上限（MiB）', type: 'number', min: 1, max: 102400 },
    { key: 'timeout_seconds', label: '构建超时（秒）', type: 'number', min: 30, max: 86400 },
  ],
  security: [
    { key: 'password_min_length', label: '密码最少长度', type: 'number', min: 10, max: 128 },
    { key: 'session_hours', label: '会话有效期（小时）', type: 'number', min: 1, max: 720, help: '下次登录时生效。' },
  ],
}
const selected = computed(() => sections.find(({ key }) => key === route.query.tab) || sections[0])
const saved = ref<LiveSettingsView>()
const draft = ref<FormValues>({})
const error = ref('')
const warnings = ref<string[]>([])
const loading = ref(false)
const busy = ref(false)
const selectedFields = computed<Field[]>(() => {
  const key = selected.value.key
  if (key !== 'security') return fields[key]
  const security = saved.value?.security
  const help = security?.initial_password_usable
    ? '已设置。输入新密码可更新。'
    : security?.initial_password_set
      ? '当前默认初始密码不可用，请填写新密码。'
      : '未设置。默认初始密码用于新增普通账号和批量导入。'
  return [...fields.security, { key: 'initial_password', label: '默认初始密码', type: 'password', help }]
})
const { dirty, clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
function restore() {
  const data = saved.value
  if (!data) return
  const values: FormValues = data[selected.value.key]
  draft.value = Object.fromEntries(selectedFields.value.map(field => [field.key, field.type === 'password' ? '' : values[field.key]]))
  error.value = ''
  clean()
}
async function select(key: typeof selected.value.key) {
  if (key === selected.value.key || busy.value || loading.value) return
  await router.push({ query: { ...route.query, tab: key === 'general' ? undefined : key } })
}
watch(() => selected.value.key, restore)
let loadController: AbortController | undefined
onScopeDispose(() => loadController?.abort())
async function load() {
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  loading.value = true
  error.value = ''
  try {
    const result = await api.get<LiveSettingsView>('/api/system/settings', {}, controller.signal)
    if (controller.signal.aborted) return
    saved.value = result
    restore()
  } catch (reason) {
    if (!controller.signal.aborted) {
      saved.value = undefined
      error.value = errorMessage(reason, '设置加载失败')
    }
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
async function refresh() {
  if (busy.value || loading.value || !await allowed()) return
  restore()
  await load()
}
async function save() {
  if (busy.value || loading.value || !dirty.value || !saved.value) return
  const key = selected.value.key
  const values = draft.value
  error.value = validateFields(selectedFields.value, values)
  if (!error.value) {
    const invalidNumber = selectedFields.value.find(field => field.type === 'number' && !Number.isInteger(values[field.key]))
    if (invalidNumber) error.value = `请为${invalidNumber.label}填写整数`
  }
  if (error.value) return
  busy.value = true
  try {
    if (key === 'general' && saved.value.general.deploy_enabled && !values.deploy_enabled) {
      if (!(await confirmAction('确认关闭应用发布功能？', '关闭后会取消所有尚未下发的发布任务，并隐藏发布与审批入口。'))) return
    }
    const previous: FormValues = saved.value[key]
    const changed = Object.fromEntries(selectedFields.value
      .filter(({ key: name }) => name === 'initial_password' ? values[name] !== '' : values[name] !== previous[name])
      .map(({ key: name }) => [name, values[name]]))
    const result = await api.put<{ warnings?: string[] }>('/api/system/settings', { base_version: saved.value.version, [key]: changed })
    warnings.value = result.warnings ?? []
    restore()
    await Promise.allSettled([load(), session.load()])
    ElMessage.success('设置已生效')
  } catch (reason) {
    error.value = errorMessage(reason, '设置保存失败')
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>

<template>
  <div v-loading="loading && !saved" class="stack platform-settings">
    <PageHeader title="参数设置" :refresh="refresh" :refreshing="loading" />
    <SectionNav label="设置分类" :items="sections" :selected="selected.key" :disabled="busy || loading" @select="select" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button v-if="!saved" link type="primary" @click="load">重试</el-button>
    </el-alert>
    <el-alert v-for="message in warnings" :key="message" :title="message" type="warning" show-icon
      @close="warnings = warnings.filter(item => item !== message)" />
    <section v-if="saved" class="hi-card" :aria-label="selected.title">
      <Fields v-model="draft" layout="rows" :fields="selectedFields" :disabled="busy || loading" @submit="save" />
      <footer class="form-footer">
        <el-button v-if="dirty" :disabled="busy || loading" @click="restore">撤销修改</el-button>
        <el-button type="primary" :disabled="!dirty || loading" :loading="busy" @click="save">保存设置</el-button>
      </footer>
    </section>
  </div>
</template>

<style scoped>
.platform-settings {
  --el-border-color: #dcdfe6;
  --el-border-color-hover: var(--el-text-color-disabled);
  --el-border: var(--el-border-width) var(--el-border-style) var(--el-border-color);
  --el-fill-color-light: #f5f7fa;
}
.platform-settings :deep(.el-input-number.is-controls-right .el-input__inner) { text-align: center; }
</style>
