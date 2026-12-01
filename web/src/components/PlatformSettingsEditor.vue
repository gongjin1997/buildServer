<script setup lang="ts">
import { computed, nextTick, onMounted, onScopeDispose, ref, useId } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowDown } from '@element-plus/icons-vue'
import { api, ApiError } from '@/api/http'
import type { LiveSettingsView } from '@/api/generated'
import { confirmAction, useDraft } from '@/composables/workflow'
import { errorMessage } from '@/domain/format'
import { formatSettingNumber, settingDisplay, settingValue, settingsFields, settingsSections, type SettingField, type SettingValue, type SettingsSection } from '@/domain/platformSettings'
import EditorDialog from './EditorDialog.vue'
import SectionNav from './SectionNav.vue'

const props = defineProps<{ settings: LiveSettingsView; section: SettingsSection; focusPassword?: boolean }>()
const emit = defineEmits<{ close: []; saved: [warnings: string[]]; reload: [] }>()
const id = useId()
const section = ref(props.section)
const snapshot = props.settings
const baseline = Object.fromEntries(settingsFields.map(field => [field.key, settingValue(snapshot, field)]))
const draft = ref<Record<string, SettingValue>>({ ...baseline })
const busy = ref(false)
const { clean, allowed } = useDraft(draft, { canNavigate: () => !busy.value })
const error = ref('')
const conflict = ref(false)
const activeFields = computed(() => settingsFields.filter(field => field.section === section.value))
const changes = computed(() => settingsFields.filter(field => draft.value[field.key] !== baseline[field.key]))
const tabs = computed(() => settingsSections.map(group => {
  const count = changes.value.filter(field => field.section === group.key).length
  return { key: group.key, title: count ? `${group.title} (${count})` : group.title }
}))
const minLength = computed(() => Math.max(10, Number(draft.value.password_min_length) || 10))

function asNumber(key: string) {
  const value = draft.value[key]
  return typeof value === 'number' ? value : undefined
}
function restoreAll() {
  draft.value = { ...baseline }
  if (!conflict.value) error.value = ''
}
function invalid(field: SettingField) {
  const value = draft.value[field.key]
  if (field.kind === 'number') {
    if (typeof value !== 'number' || !Number.isInteger(value)) return `请填写${field.label}`
    if (value < field.min || value > field.max) return `范围为 ${field.min}–${field.max} ${field.unit}`
  }
  if (field.kind === 'text' && !String(value ?? '').trim()) return `请填写${field.label}`
  if (field.kind === 'password' && value) {
    const password = String(value)
    const length = Array.from(password).length
    if (length < minLength.value || length > 128) return `长度须为 ${minLength.value}–128 位`
    if (!/\p{L}/u.test(password) || !/\p{Nd}/u.test(password)) return '须同时包含字母和数字'
  }
  return ''
}
function help(field: SettingField) {
  if (field.kind === 'password') return `${field.help} 需 ${minLength.value}–128 位，并包含字母和数字。`
  if (field.kind !== 'number') return field.help
  const value = asNumber(field.key)
  const formatted = value === undefined ? '' : formatSettingNumber(value, field.unit)
  const conversion = formatted && formatted !== `${value} ${field.unit}` ? `，当前为 ${formatted}` : ''
  return `${field.help} 范围 ${field.min}–${field.max} ${field.unit}${conversion}。`
}
function descriptionIds(field: SettingField) {
  const prefix = `${id}-${field.key}`
  return invalid(field) ? `${prefix}-help ${prefix}-error` : `${prefix}-help`
}
function generatePassword() {
  const length = Math.min(128, Math.max(16, minLength.value))
  const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
  let password: string
  do {
    const bytes = crypto.getRandomValues(new Uint8Array(length))
    password = Array.from(bytes, byte => alphabet[byte % alphabet.length]).join('')
  } while (!/[0-9]/.test(password) || !/[a-zA-Z]/.test(password))
  draft.value.initial_password = password
  ElMessage.success('已生成初始密码，保存后生效')
}
async function copyPassword() {
  try {
    await navigator.clipboard.writeText(String(draft.value.initial_password))
    ElMessage.success('已复制待保存的初始密码')
  } catch {
    ElMessage.error('无法写入剪贴板，请手动复制')
  }
}
async function focusField(key: string) {
  await nextTick()
  document.getElementById(`${id}-${key}`)?.focus()
}
async function reload() {
  if (await allowed()) emit('reload')
}
async function save() {
  if (busy.value || conflict.value || !changes.value.length) return
  const firstError = settingsFields.find(field => invalid(field))
  if (firstError) {
    section.value = firstError.section
    error.value = '请先修正标出的设置项'
    await focusField(firstError.key)
    return
  }
  busy.value = true
  error.value = ''
  try {
    if (baseline.deploy_enabled && draft.value.deploy_enabled === false &&
      !await confirmAction('确认关闭应用发布功能？', '关闭后会取消所有尚未下发的发布任务，并隐藏发布与审批入口。')) return
    const payload: Partial<Record<SettingsSection, Record<string, SettingValue>>> = {}
    for (const field of changes.value) {
      const values = payload[field.section] ??= {}
      const value = draft.value[field.key]
      values[field.key] = field.kind === 'text' ? String(value).trim() : value
    }
    const result = await api.put<{ changed: number; warnings?: string[] }>('/api/system/settings', { base_version: snapshot.version, ...payload })
    clean()
    ElMessage.success(result.changed === 0 ? '设置没有变化' : '设置已保存并生效')
    emit('saved', result.warnings ?? [])
  } catch (reason) {
    error.value = errorMessage(reason, '设置保存失败')
    conflict.value = reason instanceof ApiError && reason.status === 409
  } finally {
    busy.value = false
  }
}
function keydown(event: KeyboardEvent) {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault()
    if (!document.querySelector('.el-message-box')) void save()
  }
}
onMounted(() => window.addEventListener('keydown', keydown))
onScopeDispose(() => window.removeEventListener('keydown', keydown))
</script>

<template>
  <EditorDialog :model-value="true" title="编辑平台参数" size="large" confirm-text="保存设置" :busy="busy"
    :error="error" :confirm-disabled="!changes.length || conflict" :before-close="allowed"
    @update:model-value="emit('close')" @opened="focusPassword && focusField('initial_password')" @save="save">
    <el-button v-if="conflict" link type="primary" class="mb-12" @click="reload">重新加载最新参数</el-button>
    <SectionNav label="编辑分类" :items="tabs" :selected="section" :disabled="busy" @select="section = $event" />
    <el-form label-position="top" class="parameter-form" aria-label="参数编辑表单" @submit.prevent="save">
      <el-form-item v-for="field in activeFields" :key="field.key" :label="field.label" :for="`${id}-${field.key}`"
        :error="invalid(field)" :class="{ wide: field.kind !== 'number' || section === 'build' }">
        <div class="parameter-control action-group">
          <el-input v-if="field.kind === 'text'" :id="`${id}-${field.key}`" :model-value="String(draft[field.key] ?? '')"
            :aria-describedby="descriptionIds(field)" :aria-invalid="!!invalid(field)" :maxlength="field.maxlength" :disabled="busy"
            show-word-limit @update:model-value="draft[field.key] = $event" />
          <template v-else-if="field.kind === 'switch'">
            <el-switch :id="`${id}-${field.key}`" :model-value="Boolean(draft[field.key])" :disabled="busy" :aria-label="field.label"
              :aria-describedby="descriptionIds(field)" @update:model-value="draft[field.key] = Boolean($event)" />
            <span>{{ draft[field.key] ? '已启用' : '已关闭' }}</span>
          </template>
          <template v-else-if="field.kind === 'number'">
            <el-input-number :id="`${id}-${field.key}`" :model-value="asNumber(field.key)" :min="field.min" :max="field.max"
              :step="1" step-strictly controls-position="right" :aria-label="field.label" :aria-describedby="descriptionIds(field)"
              :aria-invalid="!!invalid(field)" :disabled="busy" @update:model-value="draft[field.key] = $event" />
            <span>{{ field.unit }}</span>
            <el-dropdown v-if="field.presets" trigger="click" :disabled="busy" @command="draft[field.key] = Number($event)">
              <el-button link type="primary" :disabled="busy" :aria-label="field.label + '常用值'">常用值<el-icon><ArrowDown /></el-icon></el-button>
              <template #dropdown>
                <el-dropdown-menu><el-dropdown-item v-for="preset in field.presets" :key="preset" :command="preset">
                  {{ formatSettingNumber(preset, field.unit) }}
                </el-dropdown-item></el-dropdown-menu>
              </template>
            </el-dropdown>
          </template>
          <template v-else>
            <el-input :id="`${id}-${field.key}`" :model-value="String(draft[field.key] ?? '')" type="password" show-password
              autocomplete="new-password" :placeholder="snapshot.security.initial_password_set ? '留空保留现有密码' : '输入默认初始密码'"
              :aria-describedby="descriptionIds(field)" :aria-invalid="!!invalid(field)" :disabled="busy" @update:model-value="draft[field.key] = $event" />
            <el-button :disabled="busy" @click="generatePassword">随机生成</el-button>
            <el-button v-if="draft[field.key]" link type="primary" :disabled="busy" @click="copyPassword">复制</el-button>
          </template>
        </div>
        <p :id="`${id}-${field.key}-help`" class="field-help">{{ help(field) }}</p>
        <div v-if="draft[field.key] !== baseline[field.key]" class="parameter-original">
          <span>原值 · {{ settingDisplay(snapshot, field).text }}</span>
          <el-button link type="primary" :disabled="busy" :aria-label="'还原' + field.label" @click="draft[field.key] = baseline[field.key]">还原此项</el-button>
        </div>
        <template #error="{ error: message }"><div :id="`${id}-${field.key}-error`" class="el-form-item__error" role="alert">{{ message }}</div></template>
      </el-form-item>
      <button type="submit" hidden tabindex="-1">保存设置</button>
    </el-form>
    <template #footer-leading>
      <span v-if="changes.length" role="status" class="muted">待保存 {{ changes.length }} 项</span>
      <el-button v-if="changes.length" link type="primary" :disabled="busy" @click="restoreAll">撤销修改</el-button>
    </template>
  </EditorDialog>
</template>

<style scoped>
.parameter-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px 24px; margin-top: 18px; }
.parameter-form .el-form-item { min-width: 0; margin-bottom: 0; }
.parameter-form .wide { grid-column: 1 / -1; }
.parameter-control { width: 100%; }
.parameter-control .el-input-number { width: min(140px, 100%); }
.parameter-control .el-input { max-width: 440px; }
.parameter-control:has(input[autocomplete="new-password"]) .el-input { flex: 1 1 205px; }
.parameter-original { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 1.6; }
@media (max-width: 620px) {
  .parameter-form { grid-template-columns: minmax(0, 1fr); }
}
</style>
