<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { useListLocation } from '@/composables/useListLocation'
import { useDraft } from '@/composables/workflow'
import { useSession } from '@/stores/session'
import EmptyState from './EmptyState.vue'
import ListPager from './ListPager.vue'
import type { CommonRenderKey as CommonKey, CommonRenderKeyPage } from '@/api/generated'

// 公共默认值 (配置模板 › 公共默认值): the platform-wide default of each render key, shared by every environment. A key has
// one default here; an environment, project or unit that needs another value sets it in its own configuration, which
// wins (部署单元值 › 项目值 › 环境值 › 公共默认值). The 环境自设 column names the environments that do.
const session = useSession()
const list = useListLocation(() => 'common_')
const keys = ref<CommonKey[]>([])
const error = ref(''), busy = ref(false), loading = ref(false), editing = ref<CommonKey>(), value = ref('')
const { clean, allowed } = useDraft(value, { canNavigate: () => !busy.value, watchQuery: key => key.startsWith('common_') })
const search = computed({
  get: () => list.value('q'),
  set: (term) => { void list.filter({ q: term || undefined }) },
})
const file = computed(() => list.value('file'))
const writable = computed(() => session.global('config.manage'))

let request: AbortController | undefined
onScopeDispose(() => request?.abort())
async function reload() {
  request?.abort()
  const read = new AbortController()
  request = read
  error.value = ''
  loading.value = true
  try {
    const data = await api.get<CommonRenderKeyPage>('/api/common-render-keys', {}, read.signal)
    if (!read.signal.aborted) keys.value = data.items
  } catch (e) {
    if (!read.signal.aborted) error.value = errorMessage(e, '读取公共默认值失败')
  } finally {
    if (!read.signal.aborted) loading.value = false
  }
}
defineExpose({ reload })
void reload()

const includes = (text: string) => text.toLowerCase().includes(search.value.trim().toLowerCase())
const outputFiles = computed(() => [...new Set(keys.value.map((k) => k.output_file))])
const visibleKeys = computed(() => keys.value.filter((k) => (!file.value || k.output_file === file.value) && includes(k.key_name + ' ' + k.label)))
const startRow = computed(() => (list.page.value - 1) * list.size.value)
const pageRows = computed(() => visibleKeys.value.slice(startRow.value, startRow.value + list.size.value))
watch([() => visibleKeys.value.length, list.page, list.size, loading], ([total, page, size, pending]) => {
  if (pending || error.value) return
  const last = Math.max(1, Math.ceil(total / size))
  if (page > last) void list.paginate(last, size)
}, { immediate: true })
watch([search, file, list.page, list.size], () => { editing.value = undefined; value.value = ''; clean() })

const overrideLabel = (row: CommonKey) => (row.overrides || [])
  .map((item) => item.environment_name + '：' + (item.value === null ? '未填写' : item.value === '' ? '空字符串' : item.value)).join('；')
function chooseFile(name: string) { void list.filter({ file: name || undefined }) }
async function edit(row: CommonKey) {
  if (busy.value || editing.value && !await allowed()) return
  editing.value = row
  value.value = row.default_value ?? ''
  error.value = ''
  clean()
}
async function cancel() { if (await allowed()) { editing.value = undefined; error.value = '' } }
async function save() {
  const row = editing.value
  if (!row || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.put('/api/common-render-keys/' + encodeURIComponent(row.key_name), { base_version: row.version, value: value.value })
    clean()
    editing.value = undefined
    await reload()
    ElMessage.success('公共默认值已更新')
  } catch (e) {
    error.value = errorMessage(e, '保存公共默认值失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="hi-card common-defaults" :aria-busy="loading" aria-labelledby="common-defaults-title">
    <div class="record-title">
      <h3 id="common-defaults-title">公共默认值</h3>
      <span class="muted">所有环境共用。取值顺序：部署单元值 › 项目值 › 环境值 › 公共默认值，环境里设置了值的以环境为准。</span>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon><el-button link @click="reload">刷新</el-button></el-alert>
    <div class="common-filters">
      <el-input v-model="search" clearable aria-label="搜索公共配置键" placeholder="搜索配置键或名称" />
      <el-select :model-value="file" clearable aria-label="筛选输出文件" placeholder="全部输出文件" @update:model-value="chooseFile($event || '')">
        <el-option v-for="f in outputFiles" :key="f" :label="f" :value="f" />
      </el-select>
    </div>
    <div v-if="visibleKeys.length" class="env-sheet-scroll">
      <table class="env-sheet common-key-table">
        <thead><tr><th>公共配置键</th><th>默认值</th><th>环境自设</th><th>渲染到</th><th class="action-column">操作</th></tr></thead>
        <tbody>
          <tr v-for="row in pageRows" :key="row.key_name">
            <th scope="row"><span class="config-key">{{ row.key_name }}</span><small v-if="row.label && row.label !== row.key_name">{{ row.label }}</small></th>
            <td data-label="默认值">
              <template v-if="editing?.key_name === row.key_name">
                <el-switch v-if="row.value_type === 'boolean'" v-model="value" active-value="true" inactive-value="false" :aria-label="row.label || row.key_name" />
                <el-input v-else v-model="value" :type="row.key_name.endsWith('.xml') ? 'textarea' : 'text'" aria-label="公共默认值" />
              </template>
              <template v-else>
                <span v-if="row.sensitive" class="muted">敏感值，在各环境的敏感配置中填写</span>
                <span v-else-if="row.default_value === null" class="empty-dash">—</span>
                <span v-else>{{ row.default_value || '空字符串' }}</span>
                <small v-if="row.default_value === null && row.preset_value">预置值 {{ row.preset_value }}</small>
              </template>
            </td>
            <td data-label="环境自设">
              <span v-if="row.overrides?.length" class="overrides" :title="overrideLabel(row)">{{ overrideLabel(row) }}</span>
              <span v-else class="muted">—</span>
            </td>
            <td data-label="渲染到">{{ row.output_file }}</td>
            <td class="common-key-actions" data-label="操作">
              <div class="render-actions">
                <template v-if="editing?.key_name === row.key_name">
                  <el-button link :disabled="busy" @click="cancel">取消</el-button>
                  <el-button link type="primary" :loading="busy" @click="save">保存</el-button>
                </template>
                <el-button v-else-if="writable && !row.sensitive" link type="primary" @click="edit(row)">编辑默认</el-button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <EmptyState v-else-if="!loading && !error" :title="search || file ? '没有匹配的公共配置项' : '暂无公共配置项'">
      <el-button v-if="search || file" link type="primary" @click="list.filter({ q: undefined, file: undefined })">清除筛选</el-button>
    </EmptyState>
    <ListPager sticky :page="list.page.value" :size="list.size.value" :total="visibleKeys.length" @change="list.paginate" />
  </section>
</template>

<style scoped>
.common-defaults { display: grid; align-content: start; gap: 12px; min-width: 0; }
.common-filters {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 200px), 1fr));
  gap: 8px 12px;
  max-width: 660px;
}
.common-defaults small { display: block; color: var(--hi-text-2); font-size: 12px; font-weight: normal; }
.common-defaults td { overflow-wrap: anywhere; }
.overrides { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; }
.render-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; }
.render-actions > * { white-space: nowrap; }
.render-actions :deep(.el-button + .el-button) { margin-inline-start: 0; }
.common-key-table { table-layout: fixed; }
.common-key-table thead th:first-child { width: 26%; }
.common-key-table thead th:nth-child(2) { width: 24%; }
.common-key-table thead th:last-child { width: 120px; }
.common-key-actions :deep(.el-button.is-link) { padding-inline: 0; font-size: var(--hi-type-label); }
@media (max-width: 767px) {
  .common-key-table tbody tr { grid-template-columns: minmax(0, 1fr); gap: 6px; }
  .common-key-table tbody td[data-label]::before { display: inline; margin-inline-end: 8px; }
  .common-key-table tbody td.common-key-actions::before { display: none; }
}
</style>
