<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { useEnvironmentUnits } from '@/composables/useEnvironmentUnits'
import { useListLocation } from '@/composables/useListLocation'
import ListPager from './ListPager.vue'

import type { EnvironmentTemplateInputs as Report } from '@/api/generated'
// 渲染模板: the inputs each output file of the environment (or of one unit) reads, and whether any is still missing.
// 公共默认值 moved to 配置模板 (2026-12-03): they are platform-wide.
const props = defineProps<{ environmentId: number; view: 'inputs' }>()
const route = useRoute(), router = useRouter()
const list = useListLocation(() => 'inputs_')
const catalog = useEnvironmentUnits(() => props.environmentId)
const units = catalog.unitOptions
const unit = computed(() => Number(route.query.unit_id) || undefined)
const report = ref<Report>()
const search = computed({
  get: () => list.value('q'),
  set: term => { void list.filter({ q: term || undefined }) },
})
const files = computed(() => report.value?.files || [])
const file = computed(() => files.value.find(f => f.name === route.query.output_file)?.name || files.value[0]?.name || '')
function chooseFile(name: string) {
  void router.replace({ query: { ...route.query, output_file: name, inputs_page: undefined } })
}
const error = ref(''), loading = ref(false)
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
    const data = await api.get<Report>(base.value + '/template-inputs', { unit_id: unit.value }, read.signal)
    if (!read.signal.aborted) report.value = data
  } catch (e) { if (!read.signal.aborted) error.value = errorMessage(e, '读取渲染配置失败') }
  finally { if (!read.signal.aborted) loading.value = false }
}
defineExpose({ reload })
watch([base, unit], () => { report.value = undefined; void reload() }, { immediate: true })
const includes = (text: string) => text.toLowerCase().includes(search.value.trim().toLowerCase())
const selectedFile = computed(() => files.value.find(f => f.name === file.value))
function local(key: string, sensitive = false) {
  const panel = sensitive ? 'sensitive' : unit.value ? 'unit' : 'global'
  return { path: '/environments/' + props.environmentId, query: { tab: 'config', panel, scope_view: 'all', unit_id: unit.value ? String(unit.value) : undefined,
    ['system_' + panel + '_key']: key, artifact_key: key } }
}

const visibleInputs = computed(() => (selectedFile.value?.inputs || []).filter(i => includes(i.key + ' ' + (i.path || ''))))
const rowCount = computed(() => visibleInputs.value.length)
const startRow = computed(() => (list.page.value - 1) * list.size.value)
const inputPageRows = computed(() => visibleInputs.value.slice(startRow.value, startRow.value + list.size.value))
watch([rowCount, list.page, list.size, loading], ([total, page, size, pending]) => {
  if (pending || error.value) return
  const last = Math.max(1, Math.ceil(total / size))
  if (page > last) void list.paginate(last, size)
}, { immediate: true })
</script>
<template>
  <section class="render-workspace" :aria-busy="loading">
    <el-alert v-if="error" :title="error" type="error" :closable="false"><el-button link @click="reload">刷新</el-button></el-alert>
    <template v-if="view === 'inputs'">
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
.render-keys a { white-space: nowrap; }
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
@container environment (max-width: 650px) {
  .render-files { grid-template-columns: minmax(0,1fr); gap: 12px; }
  .render-file-picker { display: grid; }
  .render-files > nav { display: none; }
}
</style>
