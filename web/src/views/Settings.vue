<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Cpu, Lock, Operation } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { LiveSettingsView } from '@/api/generated'
import Fields from '@/components/Fields.vue'
import PageHeader from '@/components/PageHeader.vue'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { validateFields, type Field, type FormValues } from '@/domain/forms'
import { useSession } from '@/stores/session'

// 参数设置 is one page: the three groups sit one under another and save together, so nothing hides behind a tab
// and a change in one group is never lost by opening another.
const route = useRoute(), session = useSession()
type SectionKey = 'general' | 'build' | 'security'
const sections: { key: SectionKey; title: string; description: string; icon: typeof Operation }[] = [
  { key: 'general', title: '通用设置', description: '平台名称与应用发布总开关。', icon: Operation },
  { key: 'build', title: '构建配置', description: '构建并发、上传与超时上限，对之后提交的构建生效。', icon: Cpu },
  { key: 'security', title: '安全策略', description: '密码长度、会话有效期与新账号使用的默认初始密码。', icon: Lock },
]
const fields: Record<SectionKey, Field[]> = {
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
const saved = ref<LiveSettingsView>()
const draft = ref<Record<SectionKey, FormValues>>({ general: {}, build: {}, security: {} })
const error = ref('')
const warnings = ref<string[]>([])
const loading = ref(false)
const busy = ref(false)
function fieldsOf(key: SectionKey): Field[] {
  if (key !== 'security') return fields[key]
  const security = saved.value?.security
  const help = security?.initial_password_usable
    ? '已设置。输入新密码可更新。'
    : security?.initial_password_set
      ? '当前默认初始密码不可用，请填写新密码。'
      : '未设置。默认初始密码用于新增普通账号和批量导入。'
  return [...fields.security, { key: 'initial_password', label: '默认初始密码', type: 'password', help }]
}
const { dirty, clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
function restore() {
  const data = saved.value
  if (!data) return
  draft.value = Object.fromEntries(sections.map(({ key }) => {
    const values: FormValues = data[key]
    return [key, Object.fromEntries(fieldsOf(key).map(field => [field.key, field.type === 'password' ? '' : values[field.key]]))]
  })) as Record<SectionKey, FormValues>
  error.value = ''
  clean()
}
/** The fields of one group that differ from what was loaded (a typed password always counts). */
function changes(key: SectionKey): FormValues {
  const previous: FormValues = saved.value?.[key] || {}
  const values = draft.value[key]
  return Object.fromEntries(fieldsOf(key)
    .filter(({ key: name }) => name === 'initial_password' ? values[name] !== '' : values[name] !== previous[name])
    .map(({ key: name }) => [name, values[name]]))
}
const changedSections = computed(() => sections.filter(({ key }) => Object.keys(changes(key)).length))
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
  for (const { key } of sections) {
    const values = draft.value[key]
    error.value = validateFields(fieldsOf(key), values)
    if (!error.value) {
      const invalidNumber = fieldsOf(key).find(field => field.type === 'number' && !Number.isInteger(values[field.key]))
      if (invalidNumber) error.value = `请为${invalidNumber.label}填写整数`
    }
    if (error.value) return
  }
  const body: Record<string, unknown> = { base_version: saved.value.version }
  for (const { key } of changedSections.value) body[key] = changes(key)
  if (Object.keys(body).length === 1) {
    restore()
    return
  }
  busy.value = true
  try {
    if (saved.value.general.deploy_enabled && draft.value.general.deploy_enabled === false) {
      if (!(await confirmAction('确认关闭应用发布功能？', '关闭后会取消所有尚未下发的发布任务，并隐藏发布与审批入口。'))) return
    }
    const result = await api.put<{ warnings?: string[] }>('/api/system/settings', body)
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
// Links such as 查看系统设置 in 操作审计 name a group (?tab=build): bring it into view.
async function reveal() {
  const key = sections.find(({ key }) => key === route.query.tab)?.key
  if (!key || !saved.value) return
  await nextTick()
  document.getElementById('settings-' + key)?.scrollIntoView?.({ block: 'start' })
}
watch([() => route.query.tab, saved], reveal)
onMounted(load)
</script>

<template>
  <div v-loading="loading && !saved" class="stack platform-settings">
    <PageHeader title="参数设置" :refresh="refresh" :refreshing="loading" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button v-if="!saved" link type="primary" @click="load">重试</el-button>
    </el-alert>
    <el-alert v-for="message in warnings" :key="message" :title="message" type="warning" show-icon
      @close="warnings = warnings.filter(item => item !== message)" />
    <form v-if="saved" class="settings-sheet" aria-label="参数设置" @submit.prevent="save">
      <section v-for="section in sections" :id="'settings-' + section.key" :key="section.key" class="hi-card settings-group"
        :class="{ changed: changedSections.includes(section) }" :aria-labelledby="'settings-title-' + section.key">
        <header>
          <span class="settings-icon" aria-hidden="true"><el-icon><component :is="section.icon" /></el-icon></span>
          <div>
            <h2 :id="'settings-title-' + section.key">{{ section.title }}<small v-if="changedSections.includes(section)">已修改</small></h2>
            <p>{{ section.description }}</p>
          </div>
        </header>
        <Fields v-model="draft[section.key]" layout="rows" :fields="fieldsOf(section.key)" :disabled="busy || loading" @submit="save" />
      </section>
      <footer class="settings-actions">
        <span class="settings-state" aria-live="polite">{{ dirty ? '有 ' + changedSections.length + ' 组修改未保存' : '所有设置均已生效' }}</span>
        <el-button v-if="dirty" :disabled="busy || loading" @click="restore">撤销修改</el-button>
        <el-button type="primary" native-type="submit" :disabled="!dirty || loading" :loading="busy">保存设置</el-button>
      </footer>
    </form>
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
.settings-sheet { display: grid; gap: var(--hi-gap); align-content: start; }
.settings-group { display: grid; gap: 16px; scroll-margin-top: 12px; }
.settings-group.changed { border-color: var(--el-color-primary-light-5); }
.settings-group header { display: flex; align-items: flex-start; gap: 12px; }
.settings-icon {
  flex: none; display: inline-grid; place-items: center; width: 32px; height: 32px; border-radius: var(--hi-radius-sm);
  background: var(--el-color-primary-light-9); color: var(--el-color-primary); font-size: 16px;
}
.settings-group h2 { display: flex; align-items: center; gap: 8px; margin: 0; color: var(--hi-text-1); font-size: 16px; line-height: 1.5; }
.settings-group h2 small { color: var(--el-color-primary); font-size: var(--hi-type-caption); font-weight: 500; }
.settings-group header p { margin: 2px 0 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.settings-group :deep(.settings-fields) { max-width: 760px; padding-left: 44px; }
.settings-actions {
  position: sticky; bottom: 0; z-index: 2; display: flex; align-items: center; justify-content: flex-end; gap: 12px;
  padding: 12px var(--hi-panel-x); border: 1px solid var(--hi-border); border-radius: var(--hi-radius);
  background: var(--hi-bg-card); box-shadow: 0 -2px 8px rgba(16, 24, 40, 0.06);
}
.settings-state { margin-right: auto; color: var(--hi-text-3); font-size: var(--hi-type-label); }
.settings-actions .el-button + .el-button { margin-left: 0; }
@media (max-width: 767px) {
  .settings-group :deep(.settings-fields) { padding-left: 0; }
}
</style>
