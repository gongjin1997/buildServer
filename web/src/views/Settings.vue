<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { EditPen } from '@element-plus/icons-vue'
import { api } from '@/api/http'
import type { LiveSettingsView } from '@/api/generated'
import PageHeader from '@/components/PageHeader.vue'
import PlatformSettingsEditor from '@/components/PlatformSettingsEditor.vue'
import SectionNav from '@/components/SectionNav.vue'
import { errorMessage, formatValue } from '@/domain/format'
import { settingDisplay, settingsFields, settingsSections, type SettingsFilter, type SettingsSection } from '@/domain/platformSettings'
import { useSession } from '@/stores/session'

const route = useRoute()
const router = useRouter()
const session = useSession()
const saved = ref<LiveSettingsView>()
const loading = ref(false)
const error = ref('')
const warnings = ref<string[]>([])
const editor = ref<{ section: SettingsSection; focusPassword?: boolean }>()
const filters = [{ key: 'all' as const, title: '全部参数' }, ...settingsSections]
const selected = computed(() => filters.find(item => item.key === route.query.tab)?.key ?? 'all')
const groups = computed(() => {
  const data = saved.value
  if (!data) return []
  return settingsSections.filter(group => selected.value === 'all' || selected.value === group.key).map(group => {
    const meta = data.metadata?.[group.key] as { updated_at?: string; updated_by?: string } | undefined
    return {
      ...group,
      updated: meta?.updated_at ? formatValue('updated_at', meta.updated_at) : '',
      author: meta?.updated_by || '系统',
      fields: settingsFields.filter(field => field.section === group.key).map(field => ({ ...field, display: settingDisplay(data, field) })),
    }
  })
})

function select(key: SettingsFilter) {
  if (key !== selected.value) void router.push({ query: { ...route.query, tab: key === 'all' ? undefined : key }, hash: route.hash })
}
watch(selected, () => { editor.value = undefined })

let controller: AbortController | undefined
async function load() {
  controller?.abort()
  const request = new AbortController()
  controller = request
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<LiveSettingsView>('/api/system/settings', {}, request.signal)
    if (!request.signal.aborted) saved.value = data
  } catch (reason) {
    if (!request.signal.aborted) error.value = errorMessage(reason, '设置加载失败')
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}
async function afterSave(messages: string[]) {
  editor.value = undefined
  warnings.value = messages
  await Promise.allSettled([load(), session.load()])
}
function reloadFromEditor() {
  editor.value = undefined
  void load()
}
onMounted(load)
onScopeDispose(() => controller?.abort())
</script>

<template>
  <div class="stack platform-settings">
    <PageHeader title="参数设置" :refresh="load" :refreshing="loading" />
    <SectionNav class="is-pill" label="参数分类" :items="filters" :selected="selected" @select="select" />
    <section v-loading="loading" class="hi-card settings-panel" aria-labelledby="parameters-title" :aria-busy="loading">
      <header class="panel-heading">
        <div class="settings-heading">
          <h2 id="parameters-title" class="section-title">平台参数</h2>
          <span v-if="saved" class="muted">版本 {{ saved.version }}</span>
        </div>
        <el-button type="primary" :icon="EditPen" :disabled="!saved || loading || !!error"
          @click="editor = { section: selected === 'all' ? 'general' : selected }">编辑参数</el-button>
      </header>
      <el-alert v-if="error" type="error" :title="error" :closable="false" show-icon>
        <el-button link type="primary" @click="load">重试</el-button>
      </el-alert>
      <el-alert v-for="message in warnings" :key="message" type="warning" :title="message" show-icon
        @close="warnings = warnings.filter(item => item !== message)" />
      <el-alert v-if="saved?.security.initial_password_set && !saved.security.initial_password_usable"
        type="warning" title="默认初始密码已不符合当前策略，新建或导入普通账号前需要更新。" :closable="false" show-icon>
        <el-button link type="primary" :disabled="loading || !!error" @click="editor = { section: 'security', focusPassword: true }">更新默认初始密码</el-button>
      </el-alert>
      <table v-if="saved" class="settings-table" aria-label="平台参数及当前值">
        <colgroup><col class="category-column" /><col class="name-column" /><col class="value-column" /><col /></colgroup>
        <thead><tr><th scope="col">分类</th><th scope="col">参数名称</th><th scope="col">当前值</th><th scope="col">说明</th></tr></thead>
        <tbody v-for="group in groups" :key="group.key">
          <tr v-for="(field, index) in group.fields" :key="field.key">
            <th v-if="index === 0" scope="rowgroup" :rowspan="group.fields.length" class="settings-category">
              <strong>{{ group.title }}</strong>
              <small v-if="group.updated">最近修改 · {{ group.author }} <time>{{ group.updated }}</time></small>
            </th>
            <th scope="row">{{ field.label }}</th>
            <td class="settings-value">
              <el-tag v-if="field.display.tone" :type="field.display.tone" size="small">{{ field.display.text }}</el-tag>
              <span v-else :class="{ num: field.kind === 'number' }">{{ field.display.text }}</span>
            </td>
            <td class="settings-help">{{ field.help }}</td>
          </tr>
        </tbody>
      </table>
    </section>
    <PlatformSettingsEditor v-if="editor && saved" :settings="saved" :section="editor.section" :focus-password="editor.focusPassword"
      @close="editor = undefined" @reload="reloadFromEditor" @saved="afterSave" />
  </div>
</template>

<style scoped>
.settings-heading { display: flex; align-items: baseline; gap: 12px; }
.settings-panel { container-type: inline-size; }
.settings-panel > .el-alert { margin-bottom: 12px; }
.settings-table { width: 100%; border-collapse: collapse; table-layout: fixed; text-align: left; font-size: var(--hi-type-label); }
.category-column { width: 18%; }
.name-column { width: 19%; }
.value-column { width: 19%; }
.settings-table th, .settings-table td { padding: 10px 12px; border-bottom: 1px solid var(--hi-border-light); overflow-wrap: anywhere; line-height: 1.55; }
.settings-table thead th { padding-block: 8px; background: var(--hi-bg-soft); color: var(--hi-text-2); font-weight: 600; }
.settings-table tbody th { font-weight: 500; }
.settings-category { text-align: left; vertical-align: top; }
.settings-category strong { font-weight: 600; }
.settings-category small { display: block; margin-top: 5px; font-size: var(--hi-type-caption); font-weight: 400; color: var(--hi-text-3); }
.settings-category time { display: block; }
.settings-help { color: var(--hi-text-2); }
@media (max-width: 380px) {
  .platform-settings > .is-pill :deep(button) { padding-inline: 8px; }
}
@container (max-width: 680px) {
  .settings-table, .settings-table tbody { display: block; }
  .settings-table colgroup { display: none; }
  .settings-table thead { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
  .settings-table tr { display: grid; grid-template-columns: minmax(7em, 1fr) minmax(0, 1fr); gap: 4px 12px; padding: 10px 0; border-bottom: 1px solid var(--hi-border-light); }
  .settings-table :is(th, td) { padding: 0; border: 0; }
  .settings-table .settings-category { grid-column: 1 / -1; padding: 8px 10px; margin: -1px 0 6px; background: var(--hi-bg-soft); }
  .settings-category small { display: inline; margin-left: 10px; }
  .settings-category time { display: inline; }
  .settings-value { text-align: right; }
  .settings-help { grid-column: 1 / -1; font-size: var(--hi-type-caption); }
}
</style>
