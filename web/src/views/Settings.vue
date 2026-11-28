<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, useId } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import { CircleCheckFilled, Cpu, Lock, Operation, WarningFilled } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { LiveSettingsView } from '@/api/generated'
import PageHeader from '@/components/PageHeader.vue'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage, formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'

type SectionKey = 'general' | 'build' | 'security'
type Values = Record<SectionKey, Record<string, string | number | boolean>>
interface FieldSpec {
  key: string
  kind: 'text' | 'switch' | 'number' | 'password'
  min?: number
  max?: number
  maxlength?: number
  prefix?: string
  unit?: string
  hint?: (value: number) => string
}
interface RowSpec { label: string; help: string; fields: FieldSpec[] }

const route = useRoute(), session = useSession()
const uid = useId()
function mib(value: number) {
  if (!value) return ''
  return value >= 1024 ? `约 ${Number((value / 1024).toFixed(value % 1024 ? 1 : 0))} GiB` : ''
}
function duration(seconds: number) {
  if (!seconds) return ''
  if (seconds % 3600 === 0) return `即 ${seconds / 3600} 小时`
  if (seconds >= 3600) return `约 ${(seconds / 3600).toFixed(1)} 小时`
  return seconds % 60 === 0 ? `即 ${seconds / 60} 分钟` : ''
}
function hours(value: number) {
  return value >= 24 && value % 24 === 0 ? `即 ${value / 24} 天` : ''
}
const sections: { key: SectionKey; title: string; description: string; icon: typeof Cpu; tone: string; rows: RowSpec[] }[] = [
  {
    key: 'general', title: '通用设置', icon: Operation, tone: 'blue',
    description: '平台对外显示的名称，以及应用发布模块的总开关。',
    rows: [
      { label: '平台名称', help: '显示在登录页、侧栏和浏览器标签中。', fields: [{ key: 'site_name', kind: 'text', maxlength: 60 }] },
      { label: '应用发布', help: '关闭后隐藏发布与审批入口，并取消尚未下发的发布任务。', fields: [{ key: 'deploy_enabled', kind: 'switch' }] },
    ],
  },
  {
    key: 'build', title: '构建配置', icon: Cpu, tone: 'indigo',
    description: '镜像构建任务的并发、上传与超时限制，保存后立即生效。',
    rows: [
      { label: '最大并发', help: '同时执行的构建任务数；同一目标仓库的任务始终串行。', fields: [{ key: 'max_concurrent', kind: 'number', min: 1, max: 20, unit: '个任务' }] },
      { label: '上传上限', help: '单个构建制品允许的最大体积。', fields: [{ key: 'max_upload_mb', kind: 'number', min: 1, max: 102400, unit: 'MiB', hint: mib }] },
      { label: '构建超时', help: '超过时限仍未完成的构建会被终止并标记为失败。', fields: [{ key: 'timeout_seconds', kind: 'number', min: 30, max: 86400, unit: '秒', hint: duration }] },
    ],
  },
  {
    key: 'security', title: '安全策略', icon: Lock, tone: 'teal',
    description: '密码强度、登录会话与失败锁定策略。',
    rows: [
      { label: '密码最少长度', help: '新设置的密码还须同时包含字母和数字。', fields: [{ key: 'password_min_length', kind: 'number', min: 8, max: 128, unit: '位' }] },
      { label: '会话有效期', help: '登录后保持有效的时长，对之后的登录生效。', fields: [{ key: 'session_hours', kind: 'number', min: 1, max: 720, unit: '小时', hint: hours }] },
      {
        label: '登录失败锁定', help: '同一账号在同一来源连续输错密码达到次数后暂停登录。',
        fields: [
          { key: 'max_login_failures', kind: 'number', min: 3, max: 20, prefix: '连续失败', unit: '次后锁定' },
          { key: 'lock_minutes', kind: 'number', min: 1, max: 1440, unit: '分钟' },
        ],
      },
      { label: '默认初始密码', help: '用于新增普通账号和批量导入，首次登录须修改。留空不变。', fields: [{ key: 'initial_password', kind: 'password' }] },
    ],
  },
]
const labels: Record<string, string> = {
  site_name: '平台名称', max_concurrent: '最大并发', max_upload_mb: '上传上限', timeout_seconds: '构建超时',
  password_min_length: '密码最少长度', session_hours: '会话有效期', max_login_failures: '失败次数', lock_minutes: '锁定时长',
  initial_password: '默认初始密码',
}

const saved = ref<LiveSettingsView>()
const draft = ref<Values>({ general: {}, build: {}, security: {} })
const error = ref('')
const warnings = ref<string[]>([])
const loading = ref(false)
const busy = ref(false)
const highlighted = ref<SectionKey>()
const { dirty, clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })

function text(section: SectionKey, key: string) {
  return String(draft.value[section][key] ?? '')
}
function number(section: SectionKey, key: string) {
  const value = draft.value[section][key]
  return typeof value === 'number' ? value : undefined
}
function set(section: SectionKey, key: string, value: string | number | boolean) {
  draft.value = { ...draft.value, [section]: { ...draft.value[section], [key]: value } }
}
function savedValue(section: SectionKey, key: string) {
  return (saved.value?.[section] as Record<string, unknown> | undefined)?.[key]
}
function changed(section: SectionKey, key: string) {
  const value = draft.value[section][key]
  return key === 'initial_password' ? value !== '' : value !== savedValue(section, key)
}
const changes = computed(() => sections.flatMap(({ key: section, rows }) =>
  rows.flatMap(row => row.fields.filter(field => changed(section, field.key)).map(field => ({ section, key: field.key })))))
const errors = computed(() => {
  const out: Record<string, string> = {}
  for (const { key: section, rows } of sections) {
    for (const field of rows.flatMap(row => row.fields)) {
      const value = draft.value[section][field.key]
      if (field.kind === 'number') {
        if (typeof value !== 'number' || !Number.isInteger(value)) out[field.key] = `请填写${labels[field.key]}`
        else if (value < field.min! || value > field.max!) out[field.key] = `${labels[field.key]}的范围为 ${field.min}–${field.max}`
      } else if (field.kind === 'text' && !String(value ?? '').trim()) {
        out[field.key] = `请填写${labels[field.key]}`
      } else if (field.kind === 'password' && value) {
        const minimum = Number(draft.value.security.password_min_length) || 8
        const text = String(value)
        if (text.length < minimum || text.length > 128) out[field.key] = `长度须为 ${minimum}–128 位`
        else if (!/\p{L}/u.test(text) || !/\p{N}/u.test(text)) out[field.key] = '须同时包含字母和数字'
      }
    }
  }
  return out
})
const passwordStatus = computed(() => {
  const security = saved.value?.security
  if (security?.initial_password_usable) return { tone: 'success', text: '已设置' }
  if (security?.initial_password_set) return { tone: 'warning', text: '不可用' }
  return { tone: 'info', text: '未设置' }
})
function sectionMeta(section: SectionKey) {
  const meta = saved.value?.metadata?.[section] as { updated_at?: string; updated_by?: string } | undefined
  return meta?.updated_at ? `最近修改：${meta.updated_by || '系统'} · ${formatValue('updated_at', meta.updated_at)}` : ''
}
function restore() {
  const data = saved.value
  if (!data) return
  draft.value = {
    general: { ...data.general } as Values['general'],
    build: { ...data.build } as Values['build'],
    security: { ...data.security, initial_password: '' },
  }
  error.value = ''
  clean()
}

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
    if (!controller.signal.aborted) error.value = errorMessage(reason, '设置加载失败')
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}
async function refresh() {
  if (!busy.value && await allowed()) await load()
}
async function save() {
  if (busy.value || !dirty.value || !saved.value) return
  if (Object.keys(errors.value).length) {
    error.value = '请先修正标出的设置项'
    return
  }
  const payload: Record<string, unknown> = { base_version: saved.value.version }
  for (const { section, key } of changes.value) {
    const values = (payload[section] ??= {}) as Record<string, unknown>
    const value = draft.value[section][key]
    values[key] = typeof value === 'string' && key !== 'initial_password' ? value.trim() : value
  }
  if (saved.value.general.deploy_enabled && draft.value.general.deploy_enabled === false &&
    !(await confirmAction('确认关闭应用发布功能？', '关闭后会取消所有尚未下发的发布任务，并隐藏发布与审批入口。'))) return
  busy.value = true
  error.value = ''
  try {
    const result = await api.put<{ changed?: number; warnings?: string[] }>('/api/system/settings', payload)
    warnings.value = result.warnings || []
    clean()
    await Promise.allSettled([load(), session.load()])
    ElMessage.success(result.changed === 0 ? '设置没有变化' : '设置已保存并生效')
  } catch (reason) {
    error.value = errorMessage(reason, '设置保存失败')
  } finally {
    busy.value = false
  }
}
onMounted(async () => {
  await load()
  const target = sections.find(({ key }) => key === route.query.tab)?.key
  if (!target) return
  await nextTick()
  document.getElementById(`${uid}-${target}`)?.scrollIntoView({ block: 'start', behavior: 'smooth' })
  highlighted.value = target
  setTimeout(() => { if (highlighted.value === target) highlighted.value = undefined }, 1800)
})
</script>

<template>
  <div v-loading="loading && !saved" class="stack settings-page">
    <PageHeader title="参数设置" :refresh="refresh" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button v-if="!saved" link type="primary" @click="load">重试</el-button>
    </el-alert>
    <el-alert v-for="warning in warnings" :key="warning" :title="warning" type="warning" show-icon @close="warnings = warnings.filter(item => item !== warning)" />
    <form v-if="saved" class="settings-sections" aria-label="平台参数" @submit.prevent="save">
      <section v-for="section in sections" :id="`${uid}-${section.key}`" :key="section.key" class="settings-section"
        :class="{ 'is-highlighted': highlighted === section.key }" :aria-labelledby="`${uid}-${section.key}-title`">
        <header class="settings-intro">
          <span class="settings-icon" :data-tone="section.tone" aria-hidden="true"><el-icon><component :is="section.icon" /></el-icon></span>
          <div>
            <h2 :id="`${uid}-${section.key}-title`">{{ section.title }}</h2>
            <p>{{ section.description }}</p>
            <p v-if="sectionMeta(section.key)" class="settings-meta">{{ sectionMeta(section.key) }}</p>
          </div>
        </header>
        <div class="settings-card">
          <div v-for="row in section.rows" :key="row.label" class="setting-row"
            :class="{ 'is-changed': row.fields.some(field => changed(section.key, field.key)) }">
            <div class="setting-label">
              <label :for="`${uid}-${row.fields[0]!.key}`">{{ row.label }}</label>
              <span v-if="row.fields[0]!.kind === 'password'" class="setting-state" :data-tone="passwordStatus.tone">
                <el-icon v-if="passwordStatus.tone === 'success'"><CircleCheckFilled /></el-icon>
                <el-icon v-else><WarningFilled /></el-icon>{{ passwordStatus.text }}
              </span>
              <p>{{ row.help }}</p>
            </div>
            <div class="setting-control">
              <div class="setting-inputs">
                <template v-for="field in row.fields" :key="field.key">
                  <span v-if="field.prefix" class="setting-affix">{{ field.prefix }}</span>
                  <el-input v-if="field.kind === 'text'" :id="`${uid}-${field.key}`" :model-value="text(section.key, field.key)"
                    class="setting-text" :maxlength="field.maxlength" show-word-limit :disabled="busy"
                    @update:model-value="set(section.key, field.key, $event)" />
                  <el-switch v-else-if="field.kind === 'switch'" :id="`${uid}-${field.key}`" :model-value="!!draft[section.key][field.key]"
                    inline-prompt active-text="开" inactive-text="关" :disabled="busy" @update:model-value="set(section.key, field.key, !!$event)" />
                  <el-input-number v-else-if="field.kind === 'number'" :id="`${uid}-${field.key}`" :model-value="number(section.key, field.key)"
                    class="setting-number" :min="field.min" :max="field.max" :step="1" step-strictly controls-position="right"
                    :aria-label="labels[field.key]" :disabled="busy" @update:model-value="set(section.key, field.key, $event ?? '')" />
                  <el-input v-else :id="`${uid}-${field.key}`" :model-value="text(section.key, field.key)" class="setting-text"
                    type="password" show-password autocomplete="new-password" :disabled="busy"
                    :placeholder="saved.security.initial_password_set ? '输入新密码以替换' : '设置默认初始密码'"
                    @update:model-value="set(section.key, field.key, $event)" />
                  <span v-if="field.unit" class="setting-affix">{{ field.unit }}</span>
                </template>
                <span v-if="row.fields[0]!.key === 'deploy_enabled'" class="setting-affix">
                  {{ draft.general.deploy_enabled ? '已启用' : '已关闭' }}
                </span>
              </div>
              <template v-for="field in row.fields" :key="field.key">
                <p v-if="errors[field.key]" class="setting-error" role="alert">{{ errors[field.key] }}</p>
                <p v-else-if="field.hint && field.hint(Number(draft[section.key][field.key]))" class="setting-hint">
                  {{ field.hint(Number(draft[section.key][field.key])) }}
                </p>
              </template>
            </div>
          </div>
        </div>
      </section>
      <div v-if="dirty" class="settings-savebar" role="region" aria-label="未保存的修改">
        <span class="settings-savebar-text"><el-icon><WarningFilled /></el-icon>有 {{ changes.length }} 项修改尚未保存</span>
        <el-button :disabled="busy" @click="restore">撤销修改</el-button>
        <el-button type="primary" native-type="submit" :loading="busy">保存设置</el-button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.settings-page { container: settings / inline-size; }
.settings-sections { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.settings-section {
  display: grid; grid-template-columns: minmax(220px, 300px) minmax(0, 1fr); gap: 16px 40px;
  padding: 24px 0; border-top: 1px solid var(--hi-border);
  scroll-margin-top: 16px;
}
.settings-section:first-child { padding-top: 4px; border-top: 0; }
.settings-intro { display: flex; align-items: flex-start; gap: 14px; }
.settings-intro h2 { margin: 2px 0 6px; font-size: var(--hi-type-title); font-weight: 600; line-height: 24px; }
.settings-intro p { margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); line-height: 1.7; }
.settings-intro .settings-meta { margin-top: 10px; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
.settings-icon {
  flex: none; display: grid; place-items: center; width: 36px; height: 36px; border-radius: 10px;
  color: var(--tone); background: var(--tone-bg); font-size: 18px;
}
.settings-icon[data-tone=blue] { --tone: var(--el-color-primary); --tone-bg: var(--el-color-primary-light-9); }
.settings-icon[data-tone=indigo] { --tone: #5b4fe0; --tone-bg: #efedfd; }
.settings-icon[data-tone=teal] { --tone: #0b8585; --tone-bg: #e3f4f3; }
.settings-card {
  min-width: 0; padding: 4px 24px; background: var(--hi-bg-card); border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius); box-shadow: var(--hi-shadow); transition: box-shadow .3s, border-color .3s;
}
.settings-section.is-highlighted .settings-card { border-color: var(--el-color-primary-light-5); box-shadow: var(--hi-focus-ring); }
.setting-row {
  position: relative; display: grid; grid-template-columns: minmax(180px, 1fr) minmax(0, 1.3fr); gap: 8px 24px;
  align-items: start; padding: 18px 0;
}
.setting-row + .setting-row { border-top: 1px solid var(--hi-border-light); }
.setting-row.is-changed::before {
  content: ''; position: absolute; left: -24px; top: 18px; bottom: 18px; width: 3px; border-radius: 0 2px 2px 0;
  background: var(--el-color-primary);
}
.setting-label label { color: var(--hi-text-1); font-size: var(--hi-type-body); font-weight: 500; line-height: 22px; }
.setting-label p { margin: 4px 0 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 1.6; }
.setting-state {
  display: inline-flex; align-items: center; gap: 3px; margin-left: 8px; padding: 0 8px; border-radius: 999px;
  font-size: var(--hi-type-caption); line-height: 20px; vertical-align: 1px;
}
.setting-state[data-tone=success] { color: var(--el-color-success-dark-2); background: var(--hi-ok-bg); }
.setting-state[data-tone=warning] { color: var(--hi-warning-text); background: var(--el-color-warning-light-9); }
.setting-state[data-tone=info] { color: var(--hi-text-2); background: var(--hi-unknown-bg); }
.setting-control { min-width: 0; }
.setting-inputs { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 10px; min-height: 32px; }
.setting-affix { color: var(--hi-text-2); font-size: var(--hi-type-label); white-space: nowrap; }
.setting-text { width: min(100%, 360px); }
.setting-number { width: 112px; }
.setting-hint, .setting-error { margin: 6px 0 0; font-size: var(--hi-type-caption); line-height: 1.5; }
.setting-hint { color: var(--hi-text-3); }
.setting-error { color: var(--el-color-danger); }
.settings-savebar {
  position: sticky; bottom: 0; z-index: 2; display: flex; align-items: center; justify-content: flex-end; flex-wrap: wrap; gap: 10px 12px;
  margin-top: 8px; padding: 12px 20px; background: var(--hi-bg-card); border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius); box-shadow: 0 -6px 24px -12px rgba(16, 24, 40, .22);
  animation: savebar-in .2s ease-out;
}
.settings-savebar .el-button + .el-button { margin-left: 0; }
.settings-savebar-text { display: inline-flex; align-items: center; gap: 6px; margin-right: auto; color: var(--hi-warning-text); font-size: var(--hi-type-label); }
@keyframes savebar-in { from { opacity: 0; transform: translateY(8px); } }
@container settings (max-width: 980px) {
  .settings-section { grid-template-columns: minmax(0, 1fr); gap: 14px; padding-block: 20px; }
  .setting-row { grid-template-columns: minmax(0, 1fr); gap: 10px; }
}
@media (max-width: 767px) {
  .settings-card { padding-inline: 16px; }
  .setting-row.is-changed::before { left: -16px; }
  .setting-text { width: 100%; }
  .settings-savebar { padding: 10px 14px; }
  .settings-savebar-text { flex-basis: 100%; }
}
@media (prefers-reduced-motion: reduce) {
  .settings-savebar { animation: none; }
}
</style>
