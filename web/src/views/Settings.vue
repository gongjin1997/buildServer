<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, useId } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  Check,
  CircleCheckFilled,
  CopyDocument,
  Cpu,
  Key,
  Lock,
  Operation,
  RefreshLeft,
  WarningFilled,
} from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { LiveSettingsView } from '@/api/generated'
import PageHeader from '@/components/PageHeader.vue'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage, formatValue } from '@/domain/format'
import { useSession } from '@/stores/session'

type SectionKey = 'general' | 'build' | 'security'
type Values = Record<SectionKey, Record<string, string | number | boolean>>
interface PresetOption {
  label: string
  value: number
}
interface FieldSpec {
  key: string
  kind: 'text' | 'switch' | 'number' | 'password'
  min?: number
  max?: number
  maxlength?: number
  prefix?: string
  unit?: string
  presets?: PresetOption[]
  hint?: (value: number) => string
}
interface RowSpec {
  label: string
  help: string
  fields: FieldSpec[]
}

const route = useRoute(), session = useSession()
const uid = useId()

function mib(value: number) {
  if (!value) return ''
  return value >= 1024 ? `约 ${Number((value / 1024).toFixed(value % 1024 ? 1 : 0))} GiB` : ''
}
function mibShort(value: number) {
  if (!value) return ''
  return value >= 1024 ? `${Number((value / 1024).toFixed(value % 1024 ? 1 : 0))} GiB` : `${value} MiB`
}
function duration(seconds: number) {
  if (!seconds) return ''
  if (seconds % 3600 === 0) return `即 ${seconds / 3600} 小时`
  if (seconds >= 3600) return `约 ${(seconds / 3600).toFixed(1)} 小时`
  return seconds % 60 === 0 ? `即 ${seconds / 60} 分钟` : ''
}
function durationShort(seconds: number) {
  if (!seconds) return ''
  if (seconds % 3600 === 0) return `${seconds / 3600} 小时`
  if (seconds >= 3600) return `${(seconds / 3600).toFixed(1)} 小时`
  return seconds % 60 === 0 ? `${seconds / 60} 分钟` : `${seconds} 秒`
}
function hours(value: number) {
  if (!value) return ''
  return value >= 24 && value % 24 === 0 ? `即 ${value / 24} 天` : ''
}

const sections: { key: SectionKey; title: string; description: string; icon: typeof Cpu; tone: string; rows: RowSpec[] }[] = [
  {
    key: 'general',
    title: '通用设置',
    icon: Operation,
    tone: 'blue',
    description: '平台对外展示的品牌名称，以及应用发布与审批模块总开关。',
    rows: [
      {
        label: '平台名称',
        help: '显示在登录页、侧边栏品牌区和浏览器标签页中。',
        fields: [{ key: 'site_name', kind: 'text', maxlength: 60 }],
      },
      {
        label: '应用发布',
        help: '关闭后隐藏发布与审批入口，并自动取消尚未开始下发的发布任务。',
        fields: [{ key: 'deploy_enabled', kind: 'switch' }],
      },
    ],
  },
  {
    key: 'build',
    title: '构建配置',
    icon: Cpu,
    tone: 'indigo',
    description: '控制镜像构建任务的并发度、单包上传体积上限与执行超时，保存后立即生效。',
    rows: [
      {
        label: '最大并发',
        help: '全局同时执行的构建任务上限；同一目标镜像仓库的任务始终串行。',
        fields: [{
          key: 'max_concurrent',
          kind: 'number',
          min: 1,
          max: 20,
          unit: '个任务',
          presets: [
            { label: '1 路', value: 1 },
            { label: '2 路', value: 2 },
            { label: '4 路', value: 4 },
            { label: '8 路', value: 8 },
          ],
        }],
      },
      {
        label: '上传上限',
        help: '单个构建制品（JAR / ZIP）允许上传的最大体积，范围 1–102400 MiB。',
        fields: [{
          key: 'max_upload_mb',
          kind: 'number',
          min: 1,
          max: 102400,
          unit: 'MiB',
          hint: mib,
          presets: [
            { label: '512 MiB', value: 512 },
            { label: '1 GiB', value: 1024 },
            { label: '2 GiB', value: 2048 },
            { label: '5 GiB', value: 5120 },
            { label: '10 GiB', value: 10240 },
          ],
        }],
      },
      {
        label: '构建超时',
        help: '超过时限仍未完成的构建任务会被终止并标记为失败，范围 30–86400 秒。',
        fields: [{
          key: 'timeout_seconds',
          kind: 'number',
          min: 30,
          max: 86400,
          unit: '秒',
          hint: duration,
          presets: [
            { label: '10 分钟', value: 600 },
            { label: '30 分钟', value: 1800 },
            { label: '1 小时', value: 3600 },
            { label: '2 小时', value: 7200 },
          ],
        }],
      },
    ],
  },
  {
    key: 'security',
    title: '安全策略',
    icon: Lock,
    tone: 'teal',
    description: '密码复杂度底线、登录会话有效期、暴力破解防护与新账号默认初始密码。',
    rows: [
      {
        label: '密码最少长度',
        help: '新设置的密码须满足最少长度，并同时包含字母和数字；平台基线不低于 10 位。',
        fields: [{
          key: 'password_min_length',
          kind: 'number',
          min: 10,
          max: 128,
          unit: '位',
          presets: [
            { label: '10 位', value: 10 },
            { label: '12 位', value: 12 },
            { label: '16 位', value: 16 },
          ],
        }],
      },
      {
        label: '会话有效期',
        help: '登录态保持有效的最长时间，仅对之后的新登录生效。',
        fields: [{
          key: 'session_hours',
          kind: 'number',
          min: 1,
          max: 720,
          unit: '小时',
          hint: hours,
          presets: [
            { label: '4 小时', value: 4 },
            { label: '8 小时', value: 8 },
            { label: '1 天', value: 24 },
            { label: '7 天', value: 168 },
          ],
        }],
      },
      {
        label: '记住登录有效期',
        help: '登录时勾选“记住登录”后的有效期；短于会话有效期时按会话有效期计算。',
        fields: [{
          key: 'remember_hours',
          kind: 'number',
          min: 1,
          max: 720,
          unit: '小时',
          hint: hours,
          presets: [
            { label: '1 天', value: 24 },
            { label: '7 天', value: 168 },
            { label: '30 天', value: 720 },
          ],
        }],
      },
      {
        label: '登录失败锁定',
        help: '同一账号在同一来源连续输错密码达到阈值后，临时锁定登录。',
        fields: [
          { key: 'max_login_failures', kind: 'number', min: 3, max: 20, prefix: '连续失败', unit: '次后锁定' },
          { key: 'lock_minutes', kind: 'number', min: 1, max: 1440, unit: '分钟' },
        ],
      },
      {
        label: '默认初始密码',
        help: '用于新增普通账号和批量导入，首次登录须强制修改；留空表示保持现有密码不变。',
        fields: [{ key: 'initial_password', kind: 'password' }],
      },
      {
        label: '初始密码有效期',
        help: '新建、导入或重置后的账号须在此时间内首次登录并改密，超时须由管理员重新重置。',
        fields: [{
          key: 'initial_password_hours',
          kind: 'number',
          min: 1,
          max: 720,
          unit: '小时',
          hint: hours,
          presets: [
            { label: '1 天', value: 24 },
            { label: '3 天', value: 72 },
            { label: '7 天', value: 168 },
          ],
        }],
      },
    ],
  },
]

const labels: Record<string, string> = {
  site_name: '平台名称',
  deploy_enabled: '应用发布',
  max_concurrent: '最大并发',
  max_upload_mb: '上传上限',
  timeout_seconds: '构建超时',
  password_min_length: '密码最少长度',
  session_hours: '会话有效期',
  remember_hours: '记住登录有效期',
  initial_password_hours: '初始密码有效期',
  max_login_failures: '失败次数',
  lock_minutes: '锁定时长',
  initial_password: '默认初始密码',
}

const saved = ref<LiveSettingsView>()
const draft = ref<Values>({ general: {}, build: {}, security: {} })
const error = ref('')
const warnings = ref<string[]>([])
const loading = ref(false)
const busy = ref(false)
const highlighted = ref<SectionKey>()
const activeNav = ref<SectionKey>('general')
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
function restoreRow(section: SectionKey, row: RowSpec) {
  const nextSection = { ...draft.value[section] }
  for (const field of row.fields) {
    if (field.key === 'initial_password') nextSection[field.key] = ''
    else nextSection[field.key] = savedValue(section, field.key) as string | number | boolean
  }
  draft.value = { ...draft.value, [section]: nextSection }
}
function formatSavedSummary(section: SectionKey, row: RowSpec) {
  const parts: string[] = []
  for (const field of row.fields) {
    if (field.key === 'initial_password') return '保持原密码'
    const v = savedValue(section, field.key)
    if (field.kind === 'switch') parts.push(v ? '已启用' : '已关闭')
    else if (v !== undefined && v !== null) parts.push(`${field.prefix ? field.prefix + ' ' : ''}${v}${field.unit ? ' ' + field.unit : ''}`)
  }
  return parts.join('，')
}

const changes = computed(() => sections.flatMap(({ key: section, rows }) =>
  rows.flatMap(row => row.fields.filter(field => changed(section, field.key)).map(field => ({
    section,
    key: field.key,
    label: labels[field.key] || field.key,
  })))))

function sectionChangeCount(section: SectionKey) {
  return changes.value.filter(item => item.section === section).length
}

function sectionSummary(key: SectionKey) {
  const data = saved.value
  if (!data) return ''
  if (key === 'general') {
    return data.general.deploy_enabled ? '应用发布已启用' : '应用发布已关闭'
  }
  if (key === 'build') {
    const upload = mibShort(Number(data.build.max_upload_mb))
    const timeout = durationShort(Number(data.build.timeout_seconds))
    return `${data.build.max_concurrent} 路 · ${upload}${timeout ? ' · ' + timeout : ''}`
  }
  return `≥ ${data.security.password_min_length} 位 · ${data.security.session_hours} 小时`
}

const minPasswordLength = computed(() => Math.max(8, Number(draft.value.security.password_min_length) || 8))
const passwordDraft = computed(() => text('security', 'initial_password'))
const passwordChecks = computed(() => {
  const val = passwordDraft.value
  return {
    length: val.length >= minPasswordLength.value && val.length <= 128,
    complexity: /\p{L}/u.test(val) && /\p{N}/u.test(val),
  }
})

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
        const valueText = String(value)
        if (valueText.length < minimum || valueText.length > 128) out[field.key] = `长度须为 ${minimum}–128 位`
        else if (!/\p{L}/u.test(valueText) || !/\p{N}/u.test(valueText)) out[field.key] = '须同时包含字母和数字'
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

const initialPasswordUnusable = computed(() =>
  !!saved.value?.security?.initial_password_set && !saved.value?.security?.initial_password_usable,
)

const disablingDeploy = computed(() =>
  saved.value?.general?.deploy_enabled === true && draft.value.general.deploy_enabled === false,
)

function sectionMeta(section: SectionKey) {
  const meta = saved.value?.metadata?.[section] as { updated_at?: string; updated_by?: string } | undefined
  return meta?.updated_at ? `最近修改：${meta.updated_by || '系统'} · ${formatValue('updated_at', meta.updated_at)}` : ''
}

function generateInitialPassword() {
  const length = Math.min(24, Math.max(12, minPasswordLength.value))
  const upper = 'ABCDEFGHJKLMNPQRSTUVWXYZ'
  const lower = 'abcdefghijkmnopqrstuvwxyz'
  const digits = '23456789'
  const all = upper + lower + digits
  const bytes = new Uint32Array(length + 4)
  crypto.getRandomValues(bytes)
  const chars: string[] = [
    upper[bytes[0]! % upper.length]!,
    lower[bytes[1]! % lower.length]!,
    digits[bytes[2]! % digits.length]!,
  ]
  for (let i = chars.length; i < length; i++) {
    chars.push(all[bytes[i + 1]! % all.length]!)
  }
  for (let i = chars.length - 1; i > 0; i--) {
    const j = bytes[i]! % (i + 1)
    ;[chars[i], chars[j]] = [chars[j]!, chars[i]!]
  }
  set('security', 'initial_password', chars.join(''))
  ElMessage.success('已生成符合当前长度与复杂度策略的初始密码，保存后生效')
}

async function copyInitialPassword() {
  if (!passwordDraft.value) return
  try {
    await navigator.clipboard.writeText(passwordDraft.value)
    ElMessage.success('已复制待保存的初始密码')
  } catch {
    ElMessage.error('无法写入剪贴板，请手动复制')
  }
}

function jumpToSection(key: SectionKey, focusField?: string) {
  activeNav.value = key
  highlighted.value = key
  document.getElementById(`${uid}-${key}`)?.scrollIntoView({ block: 'start', behavior: 'smooth' })
  if (focusField) {
    void nextTick(() => {
      document.getElementById(`${uid}-${focusField}`)?.focus()
    })
  }
  setTimeout(() => {
    if (highlighted.value === key) highlighted.value = undefined
  }, 1800)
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
function onKeydown(event: KeyboardEvent) {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault()
    if (dirty.value && !busy.value) void save()
  }
}
onScopeDispose(() => {
  loadController?.abort()
  window.removeEventListener('keydown', onKeydown)
})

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
  window.addEventListener('keydown', onKeydown)
  await load()
  const target = sections.find(({ key }) => key === route.query.tab)?.key
  if (!target) return
  await nextTick()
  jumpToSection(target)
})
</script>

<template>
  <div v-loading="loading && !saved" class="stack settings-page">
    <PageHeader title="参数设置" :refresh="refresh" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon>
      <el-button v-if="!saved" link type="primary" @click="load">重试</el-button>
    </el-alert>
    <el-alert
      v-for="warning in warnings"
      :key="warning"
      :title="warning"
      type="warning"
      show-icon
      @close="warnings = warnings.filter(item => item !== warning)"
    />

    <div v-if="saved" class="settings-shell">
      <aside class="settings-rail" aria-label="参数设置导航">
        <div class="rail-head">
          <div class="rail-title-row">
            <strong>平台参数</strong>
            <span class="version-badge num">v{{ saved.version }}</span>
          </div>
          <p class="rail-sub">所有修改支持统一核对后保存</p>
        </div>

        <nav class="rail-nav" aria-label="设置分区导航">
          <button
            v-for="section in sections"
            :key="section.key"
            type="button"
            class="rail-item"
            :aria-current="activeNav === section.key ? 'true' : undefined"
            @click="jumpToSection(section.key)"
          >
            <span class="rail-icon" :data-tone="section.tone" aria-hidden="true">
              <el-icon><component :is="section.icon" /></el-icon>
            </span>
            <span class="rail-item-main">
              <strong>{{ section.title }}</strong>
              <small class="num">{{ sectionSummary(section.key) }}</small>
            </span>
            <span v-if="sectionChangeCount(section.key)" class="rail-count">{{ sectionChangeCount(section.key) }}</span>
          </button>
        </nav>

        <div class="rail-foot">
          <div class="rail-status">
            <span>默认初始密码</span>
            <span class="setting-state" :data-tone="passwordStatus.tone">
              <el-icon v-if="passwordStatus.tone === 'success'"><CircleCheckFilled /></el-icon>
              <el-icon v-else><WarningFilled /></el-icon>{{ passwordStatus.text }}
            </span>
          </div>
          <div class="rail-shortcut">
            <span>快捷键保存</span>
            <kbd>Ctrl / Cmd + S</kbd>
          </div>
        </div>
      </aside>

      <form class="settings-sections" aria-label="平台参数" @submit.prevent="save">
        <el-alert
          v-if="initialPasswordUnusable"
          type="warning"
          show-icon
          :closable="false"
          title="现有默认初始密码已不符合当前安全策略（长度或复杂度不足），新增与批量导入普通账号将被阻止。"
        >
          <el-button link type="primary" @click="jumpToSection('security', 'initial_password')">前往更新默认初始密码</el-button>
        </el-alert>

        <div class="settings-surface">
          <section
            v-for="section in sections"
            :id="`${uid}-${section.key}`"
            :key="section.key"
            class="settings-section"
            :class="{ 'is-highlighted': highlighted === section.key }"
            :aria-labelledby="`${uid}-${section.key}-title`"
          >
            <header class="settings-section-head">
              <div class="settings-intro">
                <span class="settings-icon" :data-tone="section.tone" aria-hidden="true">
                  <el-icon><component :is="section.icon" /></el-icon>
                </span>
                <div class="settings-intro-text">
                  <div class="settings-title-line">
                    <h2 :id="`${uid}-${section.key}-title`">{{ section.title }}</h2>
                    <el-tag v-if="sectionChangeCount(section.key)" size="small" type="primary" effect="light">
                      待保存 {{ sectionChangeCount(section.key) }} 项
                    </el-tag>
                  </div>
                  <p>{{ section.description }}</p>
                </div>
              </div>
              <span v-if="sectionMeta(section.key)" class="settings-meta">{{ sectionMeta(section.key) }}</span>
            </header>

            <div class="settings-card">
              <div
                v-for="row in section.rows"
                :key="row.label"
                class="setting-row"
                :class="{ 'is-changed': row.fields.some(field => changed(section.key, field.key)) }"
              >
                <div class="setting-label">
                  <div class="setting-label-head">
                    <label :for="`${uid}-${row.fields[0]!.key}`">{{ row.label }}</label>
                    <span v-if="row.fields[0]!.kind === 'password'" class="setting-state" :data-tone="passwordStatus.tone">
                      <el-icon v-if="passwordStatus.tone === 'success'"><CircleCheckFilled /></el-icon>
                      <el-icon v-else><WarningFilled /></el-icon>{{ passwordStatus.text }}
                    </span>
                  </div>
                  <p>{{ row.help }}</p>
                </div>

                <div class="setting-control">
                  <div class="setting-inputs" :class="{ 'is-compound': row.fields.length > 1 }">
                    <template v-for="field in row.fields" :key="field.key">
                      <span v-if="field.prefix" class="setting-affix">{{ field.prefix }}</span>
                      <el-input
                        v-if="field.kind === 'text'"
                        :id="`${uid}-${field.key}`"
                        :model-value="text(section.key, field.key)"
                        class="setting-text"
                        :maxlength="field.maxlength"
                        show-word-limit
                        :disabled="busy"
                        @update:model-value="set(section.key, field.key, $event)"
                      />
                      <el-switch
                        v-else-if="field.kind === 'switch'"
                        :id="`${uid}-${field.key}`"
                        :model-value="!!draft[section.key][field.key]"
                        inline-prompt
                        active-text="开"
                        inactive-text="关"
                        :disabled="busy"
                        @update:model-value="set(section.key, field.key, !!$event)"
                      />
                      <el-input-number
                        v-else-if="field.kind === 'number'"
                        :id="`${uid}-${field.key}`"
                        :model-value="number(section.key, field.key)"
                        class="setting-number"
                        :min="field.min"
                        :max="field.max"
                        :step="1"
                        step-strictly
                        controls-position="right"
                        :aria-label="labels[field.key]"
                        :disabled="busy"
                        @update:model-value="set(section.key, field.key, $event ?? '')"
                      />
                      <template v-else>
                        <el-input
                          :id="`${uid}-${field.key}`"
                          :model-value="text(section.key, field.key)"
                          class="setting-password"
                          type="password"
                          show-password
                          autocomplete="new-password"
                          :disabled="busy"
                          :placeholder="saved.security.initial_password_set ? '输入新密码以替换' : '设置默认初始密码'"
                          @update:model-value="set(section.key, field.key, $event)"
                        />
                        <el-button :icon="Key" :disabled="busy" @click="generateInitialPassword">随机生成</el-button>
                        <el-button v-if="passwordDraft" :icon="CopyDocument" :disabled="busy" @click="copyInitialPassword">复制</el-button>
                      </template>
                      <span v-if="field.unit" class="setting-affix">{{ field.unit }}</span>
                      <span
                        v-if="field.hint && !errors[field.key] && field.hint(Number(draft[section.key][field.key]))"
                        class="setting-inline-hint"
                      >
                        · {{ field.hint(Number(draft[section.key][field.key])) }}
                      </span>
                    </template>
                    <span v-if="row.fields[0]!.key === 'deploy_enabled'" class="setting-switch-label" :data-on="!!draft.general.deploy_enabled">
                      {{ draft.general.deploy_enabled ? '已启用' : '已关闭' }}
                    </span>
                  </div>

                  <div
                    v-if="row.fields.length === 1 && row.fields[0]!.presets?.length"
                    class="setting-presets"
                    role="group"
                    :aria-label="row.label + '常用推荐值'"
                  >
                    <button
                      v-for="preset in row.fields[0]!.presets"
                      :key="preset.value"
                      type="button"
                      class="preset-chip"
                      :class="{ 'is-selected': number(section.key, row.fields[0]!.key) === preset.value }"
                      :disabled="busy"
                      @click="set(section.key, row.fields[0]!.key, preset.value)"
                    >
                      {{ preset.label }}
                    </button>
                  </div>

                  <div v-if="row.fields[0]!.kind === 'password' && passwordDraft" class="password-checklist">
                    <span :class="{ 'is-ok': passwordChecks.length }">
                      <el-icon><Check /></el-icon>长度 {{ minPasswordLength }}–128 位
                    </span>
                    <span :class="{ 'is-ok': passwordChecks.complexity }">
                      <el-icon><Check /></el-icon>同时包含字母与数字
                    </span>
                  </div>

                  <p v-if="row.fields[0]!.key === 'deploy_enabled' && disablingDeploy" class="setting-warn">
                    保存时将弹出二次确认，关闭后所有待下发发布单将被取消。
                  </p>

                  <template v-for="field in row.fields" :key="field.key">
                    <p v-if="errors[field.key]" class="setting-error" role="alert">{{ errors[field.key] }}</p>
                  </template>

                  <div v-if="row.fields.some(field => changed(section.key, field.key))" class="setting-diff">
                    <span>原值：{{ formatSavedSummary(section.key, row) }}</span>
                    <el-button link type="primary" size="small" :icon="RefreshLeft" :disabled="busy" @click="restoreRow(section.key, row)">
                      还原此项
                    </el-button>
                  </div>
                </div>
              </div>
            </div>
          </section>
        </div>

        <div v-if="dirty" class="settings-savebar" role="region" aria-label="未保存的修改">
          <div class="settings-savebar-info">
            <span class="settings-savebar-text">
              <el-icon><WarningFilled /></el-icon>有 {{ changes.length }} 项修改尚未保存
            </span>
            <div class="settings-savebar-chips">
              <el-tag v-for="item in changes" :key="item.section + '.' + item.key" size="small" effect="plain">
                {{ item.label }}
              </el-tag>
            </div>
          </div>
          <div class="settings-savebar-actions">
            <el-button :disabled="busy" @click="restore">撤销修改</el-button>
            <el-button type="primary" native-type="submit" :loading="busy">保存设置</el-button>
          </div>
        </div>
      </form>
    </div>
  </div>
</template>

<style scoped>
.settings-page {
  container: settings / inline-size;
  width: 100%;
}

.settings-shell {
  display: grid;
  grid-template-columns: 260px minmax(0, 1fr);
  gap: var(--hi-gap);
  align-items: start;
  flex: 1 0 auto;
  width: 100%;
  min-width: 0;
}

.settings-rail,
.settings-surface {
  min-width: 0;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius);
  box-shadow: var(--hi-shadow);
}

.settings-rail {
  position: sticky;
  top: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.rail-head {
  padding: 16px 16px 12px;
  border-bottom: 1px solid var(--hi-border-light);
}

.rail-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.rail-title-row strong {
  font-size: var(--hi-type-body);
  font-weight: 600;
  color: var(--hi-text-1);
}

.version-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 8px;
  border-radius: 999px;
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary-dark-2);
  font-size: 11px;
  font-weight: 600;
  line-height: 18px;
}

.rail-sub {
  margin: 4px 0 0;
  color: var(--hi-text-3);
  font-size: var(--hi-type-caption);
  line-height: 1.5;
}

.rail-nav {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px;
}

.rail-item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 9px 10px;
  border: 0;
  border-radius: var(--hi-radius-sm);
  background: transparent;
  color: var(--hi-text-1);
  font: inherit;
  text-align: left;
  transition: background-color .15s, color .15s;
}

.rail-item:hover {
  background: var(--hi-bg-soft);
}

.rail-item[aria-current] {
  background: var(--hi-sider-active-bg, #eef4ff);
}

.rail-item[aria-current] .rail-item-main strong {
  color: var(--el-color-primary);
}

.rail-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  color: var(--tone);
  background: var(--tone-bg);
  font-size: 15px;
}

.rail-icon[data-tone=blue],
.settings-icon[data-tone=blue] { --tone: var(--el-color-primary); --tone-bg: var(--el-color-primary-light-9); }
.rail-icon[data-tone=indigo],
.settings-icon[data-tone=indigo] { --tone: #5b4fe0; --tone-bg: #efedfd; }
.rail-icon[data-tone=teal],
.settings-icon[data-tone=teal] { --tone: #0b8585; --tone-bg: #e3f4f3; }

.rail-item-main {
  display: grid;
  flex: 1;
  min-width: 0;
  gap: 1px;
}

.rail-item-main strong {
  font-size: var(--hi-type-label);
  font-weight: 600;
  line-height: 18px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rail-item-main small {
  color: var(--hi-text-3);
  font-size: 11px;
  line-height: 16px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rail-count {
  flex: none;
  display: inline-grid;
  place-items: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--el-color-primary);
  color: #fff;
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
}

.rail-foot {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 16px;
  border-top: 1px solid var(--hi-border-light);
  background: var(--hi-bg-soft);
  font-size: var(--hi-type-caption);
  color: var(--hi-text-3);
}

.rail-status,
.rail-shortcut {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.rail-shortcut kbd {
  padding: 1px 6px;
  border: 1px solid var(--hi-border);
  border-radius: 4px;
  background: var(--hi-bg-card);
  color: var(--hi-text-2);
  font-size: 11px;
  line-height: 18px;
}

.settings-sections {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
}

.settings-surface {
  overflow: hidden;
}

.settings-section {
  scroll-margin-top: 16px;
  transition: background-color .25s;
}

.settings-section + .settings-section {
  border-top: 1px solid var(--hi-border);
}

.settings-section.is-highlighted {
  background: rgba(29, 99, 240, 0.025);
}

.settings-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  padding: 16px 24px 12px;
  border-bottom: 1px solid var(--hi-border-light);
  background: linear-gradient(180deg, var(--hi-bg-soft) 0%, var(--hi-bg-card) 100%);
}

.settings-intro {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  flex: 1 1 280px;
}

.settings-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  color: var(--tone);
  background: var(--tone-bg);
  font-size: 16px;
}

.settings-intro-text {
  min-width: 0;
}

.settings-title-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.settings-intro h2 {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
  line-height: 22px;
}

.settings-intro p {
  margin: 2px 0 0;
  color: var(--hi-text-3);
  font-size: var(--hi-type-caption);
  line-height: 1.5;
}

.settings-meta {
  color: var(--hi-text-3);
  font-size: var(--hi-type-caption);
  white-space: nowrap;
}

.settings-card {
  min-width: 0;
  padding: 0 24px;
}

.setting-row {
  position: relative;
  display: grid;
  grid-template-columns: minmax(200px, 1fr) minmax(350px, 460px);
  gap: 8px 32px;
  align-items: start;
  padding: 15px 0;
  transition: background-color .15s;
}

.setting-row + .setting-row {
  border-top: 1px solid var(--hi-border-light);
}

.setting-row.is-changed::before {
  content: '';
  position: absolute;
  left: -24px;
  top: 12px;
  bottom: 12px;
  width: 3px;
  border-radius: 0 3px 3px 0;
  background: var(--el-color-primary);
}

.setting-label {
  min-width: 0;
  padding-top: 3px;
}

.setting-label-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
}

.setting-label label {
  color: var(--hi-text-1);
  font-size: var(--hi-type-body);
  font-weight: 500;
  line-height: 22px;
}

.setting-label p {
  margin: 3px 0 0;
  color: var(--hi-text-3);
  font-size: var(--hi-type-caption);
  line-height: 1.55;
}

.setting-state {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 0 8px;
  border-radius: 999px;
  font-size: var(--hi-type-caption);
  font-weight: 500;
  line-height: 20px;
}

.setting-state[data-tone=success] { color: var(--el-color-success-dark-2); background: var(--hi-ok-bg); }
.setting-state[data-tone=warning] { color: var(--hi-warning-text); background: var(--el-color-warning-light-9); }
.setting-state[data-tone=info] { color: var(--hi-text-2); background: var(--hi-unknown-bg); }

.setting-control {
  min-width: 0;
}

.setting-inputs {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 10px;
  min-height: 32px;
}

.setting-inputs .el-button + .el-button {
  margin-left: 0;
}

.setting-affix {
  color: var(--hi-text-2);
  font-size: var(--hi-type-label);
  white-space: nowrap;
}

.setting-inline-hint {
  color: var(--hi-text-3);
  font-size: var(--hi-type-caption);
  white-space: nowrap;
}

.setting-switch-label {
  font-size: var(--hi-type-label);
  font-weight: 500;
  color: var(--hi-text-2);
}

.setting-switch-label[data-on=true] {
  color: var(--el-color-success-dark-2);
}

.setting-text {
  width: 100%;
}

.setting-password {
  flex: 1 1 210px;
  min-width: 0;
}

.setting-number {
  width: 118px;
}

.setting-inputs.is-compound {
  gap: 8px;
}

.setting-inputs.is-compound .setting-number {
  width: 96px;
}

.setting-presets {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}

.preset-chip {
  padding: 2px 10px;
  border: 1px solid var(--hi-border);
  border-radius: 999px;
  background: var(--hi-bg-soft);
  color: var(--hi-text-2);
  font-size: var(--hi-type-caption);
  line-height: 18px;
  transition: border-color .15s, background-color .15s, color .15s;
}

.preset-chip:hover:not(:disabled) {
  border-color: var(--el-color-primary-light-5);
  color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
}

.preset-chip.is-selected {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary-dark-2);
  font-weight: 600;
}

.preset-chip:disabled {
  opacity: .55;
  cursor: not-allowed;
}

.password-checklist {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 14px;
  margin-top: 8px;
  font-size: var(--hi-type-caption);
  color: var(--hi-text-3);
}

.password-checklist span {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.password-checklist span.is-ok {
  color: var(--el-color-success-dark-2);
}

.setting-error,
.setting-warn {
  margin: 6px 0 0;
  font-size: var(--hi-type-caption);
  line-height: 1.5;
}

.setting-error { color: var(--el-color-danger); }
.setting-warn { color: var(--hi-warning-text); }

.setting-diff {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 10px;
  margin-top: 8px;
  padding: 2px 10px;
  border-radius: 6px;
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary-dark-2);
  font-size: var(--hi-type-caption);
}

.settings-savebar {
  position: sticky;
  bottom: 0;
  z-index: 3;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 16px;
  padding: 12px 20px;
  background: rgba(255, 255, 255, .96);
  backdrop-filter: blur(8px);
  border: 1px solid var(--el-color-primary-light-7);
  border-radius: var(--hi-radius);
  box-shadow: 0 -6px 24px -10px rgba(16, 24, 40, .2);
  animation: savebar-in .18s ease-out;
}

.settings-savebar-info {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  min-width: 0;
}

.settings-savebar-chips {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.settings-savebar-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
}

.settings-savebar-actions .el-button + .el-button {
  margin-left: 0;
}

.settings-savebar-text {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--hi-warning-text);
  font-size: var(--hi-type-label);
  font-weight: 500;
}

@keyframes savebar-in {
  from { opacity: 0; transform: translateY(8px); }
}

@container settings (max-width: 1080px) {
  .settings-shell {
    grid-template-columns: 224px minmax(0, 1fr);
  }
  .setting-row {
    grid-template-columns: minmax(180px, 1fr) minmax(320px, 390px);
    gap: 8px 24px;
  }
}

@container settings (max-width: 900px) {
  .settings-shell {
    grid-template-columns: minmax(0, 1fr);
  }
  .settings-rail {
    position: static;
  }
  .rail-head,
  .rail-foot,
  .rail-item-main small {
    display: none;
  }
  .rail-nav {
    flex-direction: row;
    overflow-x: auto;
    gap: 4px;
    padding: 6px;
  }
  .rail-item {
    width: auto;
    flex: none;
    padding: 7px 12px;
    gap: 8px;
  }
  .rail-icon {
    width: 24px;
    height: 24px;
    font-size: 14px;
  }
}

@container settings (max-width: 680px) {
  .setting-row {
    grid-template-columns: minmax(0, 1fr);
    gap: 10px;
  }
  .setting-label {
    padding-top: 0;
  }
  .setting-password {
    flex-basis: 100%;
  }
}

@media (max-width: 767px) {
  .settings-section-head { padding: 14px 16px 10px; }
  .settings-card { padding-inline: 16px; }
  .setting-row.is-changed::before { left: -16px; }
  .settings-savebar { padding: 10px 14px; }
  .settings-savebar-actions { width: 100%; justify-content: flex-end; }
}

@media (prefers-reduced-motion: reduce) {
  .settings-savebar { animation: none; }
}
</style>
