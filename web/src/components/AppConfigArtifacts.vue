<script setup lang="ts">
import type { ConfigArtifactInfo, ConfigArtifactPage } from '@/api/generated'
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import ListPager from './ListPager.vue'
import ArtifactSourceEditor from './ArtifactSourceEditor.vue'
import { errorMessage, formatValue } from '@/domain/format'

const props = defineProps<{ appId: number; writable: boolean }>()
const editor = ref<InstanceType<typeof ArtifactSourceEditor>>()
function registered() { page.value = 1; refresh.value++ }
const rows = ref<ConfigArtifactInfo[]>([]), total = ref(0), page = ref(1), pageSize = ref(12)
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
  } catch (reason) { if (!controller.signal.aborted) error.value = errorMessage(reason, '加载配置制品失败') }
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
    const result = await api.post<ConfigArtifactInfo>(url, data)
    if (url !== endpoint.value) return
    file.value = undefined; if (input.value) input.value.value = ''
    zipOpen.value = false; page.value = 1; refresh.value++; ElMessage.success('已登记配置版本 ' + result.version)
  } catch (reason) { if (url === endpoint.value) error.value = errorMessage(reason, '上传配置制品失败') }
  finally { uploading.value = false }
}
</script>
<template>
  <section class="stack config-artifacts" v-loading="loading">
    <ArtifactSourceEditor v-if="writable" ref="editor" :app-id="appId" @registered="registered" />
    <div class="panel-heading"><div class="edition-heading"><h2>已登记版本</h2><span class="muted">{{ total }} 个版本</span></div>
      <el-button v-if="writable" :aria-expanded="zipOpen" :disabled="uploading" @click="zipOpen = !zipOpen">{{ zipOpen ? '收起 ZIP 导入' : '导入 ZIP' }}</el-button>
    </div>
    <form v-if="writable && zipOpen" class="artifact-upload" @submit.prevent="upload">
      <strong>导入配置包</strong>
      <input id="app-config-zip" ref="input" type="file" hidden aria-label="选择配置包 ZIP" accept=".zip" :disabled="uploading" @change="pick">
      <el-button native-type="button" :disabled="uploading" @click="input?.click()">选择 ZIP 文件</el-button>
      <span v-if="file" class="artifact-filename">{{file.name}}</span>
      <el-button type="primary" native-type="submit" :disabled="!file || file.size > 4194304" :loading="uploading">登记 ZIP 版本</el-button>
      <p class="field-help">版本取自包内 config_global 或 config_secret 目录，登记后可在各环境独立选用。</p>
    </form>
    <el-alert v-if="error" type="error" :title="error" :closable="false" />
    <el-table class="artifact-table" :data="rows" empty-text="尚未登记配置制品">
      <el-table-column prop="version" label="配置版本" min-width="126"/>
      <el-table-column label="配置内容" min-width="160"><template #default="{ row }">普通 {{ row.manifest.global_count }} 项 · 敏感 {{ row.manifest.secret_count }} 项</template></el-table-column>
      <el-table-column label="摘要" min-width="130"><template #default="{ row }"><code :title="row.digest">{{ row.digest.slice(0,16) }}</code></template></el-table-column>
      <el-table-column label="登记时间" min-width="155"><template #default="{ row }">{{ formatValue('created_at',row.created_at) }}</template></el-table-column>
      <el-table-column type="expand" width="45"><template #default="{row}">
        <div class="artifact-files"><p v-for="(hash, kind) in row.manifest.files" :key="kind"><strong>{{ kind }}</strong> <code>{{ hash }}</code></p>
        <p>普通引用 {{row.manifest.ordinary_refs.length}} 项 · 敏感引用 {{row.manifest.sensitive_refs.length}} 项</p></div>
      </template></el-table-column>
      <el-table-column v-if="writable" fixed="right" label="操作" align="center" header-align="center" class-name="operation-column" width="128"><template #default="{ row }"><el-button link type="primary" @click="editor?.openSource(String(row.id))">派生新版本</el-button></template></el-table-column>
    </el-table>
    <div class="artifact-mobile">
      <article v-for="row in rows" :key="row.id"><h3>{{row.version}}</h3><p>普通 {{row.manifest.global_count}} 项 · 敏感 {{row.manifest.secret_count}} 项</p><p class="muted">{{formatValue('created_at',row.created_at)}}</p>
        <details><summary>文件摘要</summary><div v-for="(hash,kind) in row.manifest.files" :key="kind"><strong>{{kind}}</strong><code>{{hash}}</code></div></details>
        <el-button v-if="writable" link type="primary" @click="editor?.openSource(String(row.id))">派生新版本</el-button>
      </article>
      <p v-if="!rows.length && !loading" class="muted">尚未登记配置制品</p>
    </div>
    <ListPager sticky v-model:page="page" v-model:size="pageSize" :page-sizes="[12, 20, 50]" :total="total" />
  </section>
</template>
<style scoped>
.edition-heading{display:flex;align-items:baseline;gap:10px}.edition-heading h2{font-size:16px;margin:0}
.artifact-upload {display:flex;gap:12px;align-items:center;flex-wrap:wrap;padding:16px;background:var(--el-fill-color-light);border-radius:6px}
.artifact-mobile {display:none}.artifact-filename{overflow-wrap:anywhere}
@media(max-width:700px){.artifact-table{display:none}.artifact-mobile{display:grid;gap:12px}.artifact-mobile article{border:1px solid var(--el-border-color);padding:14px;border-radius:6px}.artifact-mobile h3{margin:0;font-size:16px}.artifact-mobile p{margin:6px 0}.artifact-mobile summary{color:var(--el-color-primary);cursor:pointer}.artifact-mobile code{display:block;overflow-wrap:anywhere}.artifact-mobile details>div{margin-top:8px}}
.artifact-upload label {font-weight:600}.artifact-upload input {max-width:100%;min-width:0}.artifact-upload p {flex-basis:100%;margin:0}
.artifact-files {padding:0 16px;overflow-wrap:anywhere}.config-artifacts {min-width:0}
</style>
