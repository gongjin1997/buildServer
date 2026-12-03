<script setup lang="ts">
import type { ConfigArtifactInfo, ConfigArtifactPage } from '@/api/generated'
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import ListPager from './ListPager.vue'
import ArtifactSourceEditor from './ArtifactSourceEditor.vue'
import { errorMessage, formatValue } from '@/domain/format'

// An application's configuration artifact: the draft it edits and what it published. Units follow the latest
// publication unless they keep their own configuration; earlier publications are history to copy from.
const props = defineProps<{ appId: number; writable: boolean }>()
const editor = ref<InstanceType<typeof ArtifactSourceEditor>>()
function published() { page.value = 1; refresh.value++ }
const rows = ref<ConfigArtifactInfo[]>([]), total = ref(0), page = ref(1), pageSize = ref(10)
const zipOpen = ref(false)
const file = ref<File>(), uploading = ref(false), loading = ref(false), error = ref(''), refresh = ref(0)
const input = ref<HTMLInputElement>()
const endpoint = computed(() => '/api/apps/' + props.appId + '/config-artifacts')
watch(() => props.appId, () => { file.value = undefined; zipOpen.value = false; rows.value = []; total.value = 0; page.value = 1 })
watch([endpoint, page, pageSize, refresh], async ([url, requestedPage, limit], _, cleanup) => {
  const controller = new AbortController()
  cleanup(() => controller.abort())
  loading.value = true; error.value = ''
  try {
    const result = await api.get<ConfigArtifactPage>(url, { offset: (requestedPage - 1) * limit, limit }, controller.signal)
    if (!controller.signal.aborted) {
      total.value = result.total
      const last = Math.max(1, Math.ceil(result.total / limit))
      if (requestedPage > last) page.value = last
      else rows.value = result.items
    }
  } catch (reason) { if (!controller.signal.aborted) error.value = errorMessage(reason, '加载发布历史失败') }
  finally { if (!controller.signal.aborted) loading.value = false }
}, { immediate: true })
function pick(event: Event) {
  file.value = (event.target as HTMLInputElement).files?.[0]
  error.value = file.value && file.value.size > 4 * 1024 * 1024 ? '配置包超过 4 MiB' : ''
}
async function upload() {
  if (!file.value || uploading.value || file.value.size > 4 * 1024 * 1024) return
  const data = new FormData(); data.set('file', file.value)
  const url = endpoint.value
  uploading.value = true; error.value = ''
  try {
    await api.post<ConfigArtifactInfo>(url, data)
    if (url !== endpoint.value) return
    file.value = undefined; if (input.value) input.value.value = ''
    zipOpen.value = false; page.value = 1; refresh.value++; ElMessage.success('配置包已导入并发布')
  } catch (reason) { if (url === endpoint.value) error.value = errorMessage(reason, '导入配置包失败') }
  finally { uploading.value = false }
}
function counts(row: ConfigArtifactInfo) {
  return '普通 ' + row.manifest.global_count + ' 项 · 敏感 ' + row.manifest.secret_count + ' 项'
}
</script>
<template>
  <section class="stack config-artifacts">
    <ArtifactSourceEditor v-if="writable" ref="editor" :app-id="appId" @registered="published" />
    <section class="hi-card artifact-history" v-loading="loading" aria-labelledby="artifact-history-title">
      <div class="panel-heading">
        <div class="history-heading"><h2 id="artifact-history-title">发布历史</h2><span class="muted">共 {{ total }} 次发布 · 部署单元默认使用最新一次</span></div>
        <el-button v-if="writable" :aria-expanded="zipOpen" :disabled="uploading" @click="zipOpen = !zipOpen">{{ zipOpen ? '收起导入' : '导入配置包' }}</el-button>
      </div>
      <form v-if="writable && zipOpen" class="artifact-upload" @submit.prevent="upload">
        <input id="app-config-zip" ref="input" type="file" hidden aria-label="选择配置包 ZIP" accept=".zip" :disabled="uploading" @change="pick">
        <el-button native-type="button" :disabled="uploading" @click="input?.click()">选择 ZIP 文件</el-button>
        <span v-if="file" class="artifact-filename">{{ file.name }}</span>
        <el-button type="primary" native-type="submit" :disabled="!file || file.size > 4194304" :loading="uploading">导入并发布</el-button>
        <p class="field-help">读取包内 config_global、config_secret 目录中的配置文件，导入后立即作为应用当前的配置制品。</p>
      </form>
      <el-alert v-if="error" type="error" :title="error" :closable="false" />
      <ol v-if="rows.length" class="history-list">
        <li v-for="row in rows" :key="row.id" :class="{ current: row.current }">
          <div class="history-main">
            <strong>{{ formatValue('created_at', row.created_at) }}</strong>
            <el-tag v-if="row.current" type="success" effect="light" size="small">当前使用</el-tag>
            <code class="history-label" :title="row.digest">{{ row.version }}</code>
          </div>
          <span class="history-counts">{{ counts(row) }}</span>
          <el-button v-if="writable" link type="primary" @click="editor?.openSource(String(row.id))">以此为草稿</el-button>
        </li>
      </ol>
      <p v-else-if="!loading" class="muted history-empty">尚未发布。编辑上方草稿并发布后，部署单元即可使用。</p>
      <ListPager v-if="total > pageSize" v-model:page="page" v-model:size="pageSize" :page-sizes="[10, 20, 50]" :total="total" />
    </section>
  </section>
</template>
<style scoped>
.config-artifacts { min-width: 0; }
.artifact-history { display: grid; gap: 12px; }
.history-heading { display: flex; align-items: baseline; gap: 10px; flex-wrap: wrap; }
.history-heading h2 { font-size: 16px; margin: 0; }
.artifact-upload { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; padding: 14px 16px; background: var(--hi-bg-soft); border-radius: var(--hi-radius-sm); }
.artifact-upload p { flex-basis: 100%; margin: 0; }
.artifact-filename { overflow-wrap: anywhere; }
.history-list { display: grid; margin: 0; padding: 0; list-style: none; }
.history-list li { display: grid; grid-template-columns: minmax(0, 1fr) auto auto; align-items: center; gap: 8px 18px; padding: 10px 4px; border-bottom: 1px solid var(--hi-border-light); }
.history-list li:last-child { border-bottom: 0; }
.history-list li.current strong { color: var(--el-color-success-dark-2); }
.history-main { display: flex; align-items: center; gap: 10px; min-width: 0; flex-wrap: wrap; }
.history-label { color: var(--hi-text-3); font-size: 12px; }
.history-counts { color: var(--hi-text-2); font-size: 13px; white-space: nowrap; }
.history-empty { margin: 4px 0; }
@media (max-width: 640px) { .history-list li { grid-template-columns: 1fr; } }
</style>
