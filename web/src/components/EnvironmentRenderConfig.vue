<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { useEnvironmentUnits } from '@/composables/useEnvironmentUnits'
import { useListLocation } from '@/composables/useListLocation'
import EmptyState from './EmptyState.vue'
import ListPager from './ListPager.vue'
import { useDraft } from '@/composables/workflow'
import { useSession } from '@/stores/session'

import type { CommonRenderKey as CommonKey, CommonRenderKeyPage, EnvironmentTemplateInputs as Report } from '@/api/generated'
const props = defineProps<{ environmentId: number; view: 'common' | 'inputs' }>()
const route = useRoute(), router = useRouter(), session = useSession()
const list = useListLocation(() => props.view === 'common' ? 'common_' : 'inputs_')
const catalog = useEnvironmentUnits(() => props.view === 'inputs' ? props.environmentId : undefined)
const units = catalog.unitOptions
const unit = computed(() => Number(route.query.unit_id) || undefined)
const keys = ref<CommonKey[]>([]), report = ref<Report>()
const search = computed({
  get: () => list.value('q'),
  set: term => { void list.filter({ q: term || undefined }) },
})
const files = computed(() => report.value?.files || [])
const file = computed(() => {
  if (props.view === 'common') return list.value('file')
  return files.value.find(f => f.name === route.query.output_file)?.name || files.value[0]?.name || ''
})
function chooseFile(name: string) {
  if (props.view === 'common') void list.filter({ file: name || undefined })
  else void router.replace({ query: { ...route.query, output_file: name, inputs_page: undefined } })
}
const error = ref(''), busy = ref(false), editing = ref<CommonKey>(), value = ref(''), loading = ref(false)
const { clean, allowed } = useDraft(value, {
  canNavigate: () => !busy.value,
  watchQuery: key => props.view === 'common' && key.startsWith('common_'),
})
const base = computed(() => '/api/environments/' + props.environmentId)
let request: AbortController | undefined
onScopeDispose(() => request?.abort())
async function reload() {
  request?.abort()
  const read = new AbortController()
  request = read
  error.value = ''
  loading.value = true
  try {
    if (props.view === 'common') {
      const data = await api.get<CommonRenderKeyPage>(base.value + '/render-keys', {}, read.signal)
      if (!read.signal.aborted) keys.value = data.items
    } else {
      const data = await api.get<Report>(base.value + '/template-inputs', { unit_id: unit.value }, read.signal)
      if (!read.signal.aborted) report.value = data
    }
  } catch (e) { if (!read.signal.aborted) error.value = errorMessage(e, '读取渲染配置失败') }
  finally { if (!read.signal.aborted) loading.value = false }
}
defineExpose({ reload })
watch([base, () => props.view, unit], () => { editing.value = undefined; value.value = ''; clean(); report.value = undefined; keys.value = []; void reload() }, { immediate: true })
const includes = (text: string) => text.toLowerCase().includes(search.value.trim().toLowerCase())
const visibleKeys = computed(() => keys.value.filter(k => (!file.value || k.output_file === file.value) && includes(k.key_name + ' ' + k.label)))
const selectedFile = computed(() => files.value.find(f => f.name === file.value))
const outputFiles = computed(() => [...new Set(keys.value.map(k => k.output_file))])
async function edit(row: CommonKey) {
  if (busy.value || editing.value && !await allowed()) return
  editing.value = row; value.value = row.default_value ?? ''; error.value = ''; clean()
}
async function cancel() { if (await allowed()) { editing.value = undefined; error.value = '' } }
async function save() {
  const row = editing.value
  if (!row || busy.value) return
  busy.value = true; error.value = ''
  try {
    await api.put('/api/common-render-keys/' + encodeURIComponent(row.key_name), { base_version: row.version, value: value.value })
    clean(); editing.value = undefined; await reload(); ElMessage.success('公共默认值已更新')
  } catch (e) { error.value = errorMessage(e, '保存公共默认失败') }
  finally { busy.value = false }
}
function local(key: string, sensitive = false) {
  const panel = sensitive ? 'sensitive' : props.view === 'inputs' && unit.value ? 'unit' : 'global'
  return { path: '/environments/' + props.environmentId, query: { tab: 'config', panel, scope_view: 'all', unit_id: props.view === 'inputs' && unit.value ? String(unit.value) : undefined,
    ['system_' + panel + '_key']: key, artifact_key: key } }
}

const visibleInputs = computed(() => (selectedFile.value?.inputs || []).filter(i => includes(i.key + ' ' + (i.path || ''))))
const rowCount = computed(() => props.view === 'common' ? visibleKeys.value.length : visibleInputs.value.length)
const startRow = computed(() => (list.page.value - 1) * list.size.value)
const keyPageRows = computed(() => visibleKeys.value.slice(startRow.value, startRow.value + list.size.value))
const inputPageRows = computed(() => visibleInputs.value.slice(startRow.value, startRow.value + list.size.value))
watch([rowCount, list.page, list.size, loading], ([total, page, size, pending]) => {
  if (pending || error.value) return
  const last = Math.max(1, Math.ceil(total / size))
  if (page > last) void list.paginate(last, size)
}, { immediate: true })
watch([search, file, list.page, list.size], () => {
  editing.value = undefined
  value.value = ''
  clean()
})
</script>
<template>
  <section class="render-workspace" :aria-busy="loading">
    <el-alert v-if="error" :title="error" type="error" :closable="false"><el-button link @click="reload">刷新</el-button></el-alert>
    <template v-if="view === 'common'">
      <h2>公共默认值</h2><p class="muted">所有环境共用，环境与部署单元的设置优先。</p>
      <div class="render-filters"><el-input v-model="search" clearable aria-label="搜索公共配置键" placeholder="搜索配置键或名称" />
        <el-select :model-value="file" @update:model-value="chooseFile($event || '')" clearable aria-label="筛选输出文件" placeholder="全部输出文件"><el-option v-for="f in outputFiles" :key="f" :label="f" :value="f" /></el-select></div>
      <div v-if="rowCount" class="env-sheet-scroll common-key-scroll"><table class="env-sheet common-key-table"><thead><tr><th>公共配置键</th><th>默认值</th><th>渲染到</th><th class="action-column">操作</th></tr></thead>
        <tbody><tr v-for="row in keyPageRows" :key="row.key_name"><th scope="row"><span class="config-key">{{ row.key_name }}</span><small v-if="row.label && row.label !== row.key_name">{{ row.label }}</small></th>
          <td data-label="默认值"><template v-if="editing?.key_name === row.key_name">
            <el-switch v-if="row.value_type === 'boolean'" v-model="value" active-value="true" inactive-value="false" :aria-label="row.label" />
            <el-input v-else v-model="value" :type="row.key_name.endsWith('.xml')?'textarea':'text'" aria-label="公共默认值" /></template>
            <template v-else><span v-if="row.sensitive" class="muted">敏感值，在各环境的敏感配置中填写</span><span v-else-if="row.default_value === null" class="empty-dash">—</span><span v-else>{{ row.default_value || '空字符串' }}</span>
              <small v-if="row.default_value === null && row.preset_value">预置值 {{ row.preset_value }}</small></template></td>
          <td data-label="渲染到">{{ row.output_file }}</td><td class="common-key-actions" data-label="操作"><div class="render-actions">
            <template v-if="editing?.key_name === row.key_name"><el-button link :disabled="busy" @click="cancel">取消</el-button><el-button link type="primary" :loading="busy" @click="save">保存</el-button></template>
            <template v-else><el-button v-if="session.global('config.manage') && !row.sensitive" link type="primary" @click="edit(row)">编辑默认</el-button>
              <RouterLink v-if="row.field_id && session.environment(props.environmentId, 'environment.config')" :to="local(row.key_name, row.sensitive)">{{ row.sensitive ? '填写敏感值' : '环境覆盖' }}</RouterLink></template>
          </div></td></tr></tbody></table></div>
      <EmptyState v-else-if="!loading && !error" :title="search || file ? '没有匹配的公共配置项' : '暂无公共配置项'">
        <el-button v-if="search || file" link type="primary" @click="list.filter({ q: undefined, file: undefined })">清除筛选</el-button>
      </EmptyState>
      <ListPager sticky :page="list.page.value" :size="list.size.value" :total="rowCount" @change="list.paginate" />
    </template>
    <template v-else>
      <div class="render-filters"><label>部署单元
        <select class="native-select" aria-label="查看部署单元的模板输入" :value="unit || ''" @change="$router.push({query:{ ...$route.query, unit_id: ($event.target as HTMLSelectElement).value || undefined, inputs_page: undefined }})">
          <option value="">环境共享配置</option><option v-for="u in units" :key="u.value" :value="u.value">{{ u.label }}</option>
        </select></label><el-input v-model="search" placeholder="搜索当前文件的键" aria-label="搜索模板输入" clearable /></div>
      <p v-if="unit && report?.mode && report.mode !== 'managed'" class="muted">此单元当前沿用集群已有配置，整套接管后可预览渲染输入。</p>
      <p v-else-if="unit" class="muted">{{ report?.artifact_version ? '配置制品 ' + report.artifact_version : '此单元尚未选择配置制品' }}<template v-if="report?.workload_template"> · {{ report.workload_template }}</template></p>
      <p v-if="report?.ready === false && report.missing?.length" role="status" class="muted">预览待补充 · {{ report.missing.join('、') }}</p>
      <div v-if="report && files.length" class="render-files">
        <label class="render-file-picker">输出文件
          <select class="native-select" aria-label="选择输出文件" :value="file" @change="chooseFile(($event.target as HTMLSelectElement).value)">
            <option v-for="f in files" :key="f.name" :value="f.name">{{ f.name }}</option>
          </select>
        </label>
        <nav aria-label="输出文件"><button v-for="f in files" :key="f.name" type="button" :aria-current="file === f.name ? 'page' : undefined" @click="chooseFile(f.name)">
          <span class="file-name">{{ f.name }}</span>
          <span v-if="f.inputs.some(i => i.missing)" class="file-missing" :title="'待填写 ' + f.inputs.filter(i => i.missing).length + ' 项'">缺 {{ f.inputs.filter(i => i.missing).length }}</span>
          <span class="file-count" :title="f.inputs.length + ' 项输入'">{{ f.inputs.length }}</span>
        </button></nav>
        <section v-if="selectedFile"><h3>{{ selectedFile.name }}</h3><p class="muted">{{ selectedFile.object }}</p>
          <p v-if="!selectedFile.inputs.length" class="muted">{{ file === 'application-iac.properties' ? '关联环境基础设施后，这里显示可导出的普通连接键。' : '当前范围没有此文件的额外输入。' }}</p>
          <p v-else-if="!visibleInputs.length" class="muted" role="status">没有匹配的输入项。<el-button link type="primary" @click="search = ''">清除搜索</el-button></p>
          <ul class="render-keys"><li v-for="k in inputPageRows" :key="k.key+' '+k.path">
            <div><span class="config-key">{{ k.key }}</span><small>{{ k.source }}<template v-if="k.path"> · {{ k.path }}</template></small></div>
            <el-tag v-if="k.missing" type="warning" size="small">待填写</el-tag><el-tag v-if="k.sensitive" type="info" size="small">敏感</el-tag>
            <RouterLink v-if="k.editable" :to="local(k.key, k.sensitive)">查看配置</RouterLink>
          </li></ul>
          <ListPager sticky :page="list.page.value" :size="list.size.value" :total="rowCount" @change="list.paginate" />
        </section>
      </div>
    </template>
  </section>
</template>
<style scoped>
.render-workspace { min-width:0; }
.render-workspace h2,.render-workspace h3 { margin:0; font-size:17px; overflow-wrap:anywhere; }
.render-workspace p { margin:5px 0 12px; }.render-workspace code,.render-workspace td { overflow-wrap:anywhere; }
.render-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; }
.render-actions > *, .render-keys a { white-space: nowrap; }
.render-actions :deep(.el-button + .el-button) { margin-inline-start: 0; }
.render-filters {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 200px), 1fr));
  align-items: end;
  gap: 8px 12px;
  max-width: 660px;
  margin: 14px 0;
}
.render-filters > *, .render-files > * { min-width: 0; max-width: 100%; }
.render-filters label, .render-file-picker { display: grid; gap: 4px; }
.render-workspace select { width: 100%; }
.render-workspace small { display:block;color:var(--hi-text-2);font-size:12px;font-weight:normal; }
.render-files { display: grid; grid-template-columns: minmax(150px, 26%) minmax(0, 1fr); align-items: start; gap: 16px; }
.render-file-picker { display: none; }
.render-files > nav { display:flex;flex-direction:column;gap:2px; }
.render-files > nav button { display:flex;align-items:center;gap:6px;background:transparent;border:0;text-align:start;padding:8px 10px;color:var(--hi-text-2);cursor:pointer;overflow-wrap:anywhere; }
.render-files > nav .file-name { flex:1;min-width:0; }
.render-files > nav .file-count { flex:none;min-width:22px;padding:0 6px;border-radius:999px;background:var(--hi-bg-soft);color:var(--hi-text-3);font-size:11px;line-height:18px;text-align:center;font-variant-numeric:tabular-nums; }
.render-files > nav button[aria-current] .file-count { background:#fff; }
.render-files > nav .file-missing { flex:none;padding:0 6px;border-radius:4px;background:var(--el-color-warning-light-9);color:var(--hi-warning-text);font-size:11px;line-height:18px; }
.render-files > nav button[aria-current] { background:var(--hi-bg-soft);color:var(--el-color-primary);font-weight:600; }
.render-keys { list-style:none;padding:0;margin:0; }
.render-keys li { display:flex; flex-wrap:wrap; align-items:center;gap:6px 10px;padding:8px 2px;border-bottom:1px solid var(--hi-border-light); }
.render-keys li > div { flex:1 1 140px; min-width:0; overflow-wrap:anywhere; }
.common-key-table { table-layout: fixed; }
.common-key-table thead th:first-child { width: 30%; }
.common-key-table thead th:nth-child(2) { width: 28%; }
.common-key-table thead th:last-child { width: 160px; }
.common-key-actions :deep(.el-button.is-link) { padding-inline: 0; font-size: var(--hi-type-label); }
@container environment (max-width: 650px) {
  .render-files { grid-template-columns: minmax(0,1fr); gap: 12px; }
  .render-file-picker { display: grid; }
  .render-files > nav { display: none; }
}
@media (max-width: 767px) {
  .common-key-table tbody tr { grid-template-columns: minmax(0,1fr); gap: 6px; }
  .common-key-table tbody td[data-label]::before { display: inline; margin-inline-end: 8px; }
  .common-key-table tbody td.common-key-actions::before { display: none; }
  .common-key-actions .render-actions { justify-content: flex-end; }
}
</style>
