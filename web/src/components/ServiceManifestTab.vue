<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { RenderManifestResult } from '@/api/generated'
import { errorMessage } from '@/domain/format'

const props = defineProps<{ serviceId: number; writable: boolean; refreshKey: number }>()
const manifest = shallowRef<RenderManifestResult>()
const dryImage = ref('')
const manifestLoading = ref(false)
const busy = ref(false)
const error = ref('')
let current: AbortController | undefined
watch(() => [props.serviceId, props.refreshKey], async (_, previous, cleanup) => {
  const controller = new AbortController()
  current = controller
  cleanup(() => controller.abort())
  if (previous?.[0] !== props.serviceId) dryImage.value = ''
  manifest.value = undefined
  busy.value = false
  manifestLoading.value = true
  error.value = ''
  try {
    const result = await api.get<RenderManifestResult>(`/api/services/${props.serviceId}/manifest`, {}, controller.signal)
    if (!controller.signal.aborted) manifest.value = result
  } catch (e) {
    if (!controller.signal.aborted) error.value = errorMessage(e, '读取清单失败')
  } finally {
    if (!controller.signal.aborted) manifestLoading.value = false
  }
}, { immediate: true })
async function dryRun() {
  if (busy.value || manifestLoading.value || !current) return;
  busy.value = true;
  error.value = "";
  const signal = current.signal;
  try {
    const result = await api.post<RenderManifestResult>(`/api/services/${props.serviceId}/render`, { image: dryImage.value.trim(), dry_run: true }, undefined, signal);
    if (signal.aborted) return;
    manifest.value = result;
    if (result?.validated === false) ElMessage.warning(result.message || "服务端 Dry-run 未通过，请查看诊断信息");
    else ElMessage.success("服务端 Dry-run 通过");
  } catch (e) {
    if (!signal.aborted) error.value = errorMessage(e, "校验失败");
  } finally {
    if (!signal.aborted) busy.value = false;
  }
}
async function copyManifest() {
  try {
    await navigator.clipboard.writeText(JSON.stringify(manifest.value?.objects || [], null, 2));
    ElMessage.success("清单内容已复制");
  } catch {
    ElMessage.error("无法写入剪贴板，请手动选中复制");
  }
}
</script>

<template>
  <div v-loading="manifestLoading" class="stack">
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-alert title="预览清单不代表已发布。敏感内容仅在下发时注入，真实发布固定镜像摘要。" type="info" :closable="false" />
    <div class="filter-bar">
      <template v-if="writable">
        <el-input v-model="dryImage" placeholder="用于校验的完整镜像地址" aria-label="校验镜像" />
        <el-button :disabled="!dryImage.trim()" :loading="busy" @click="dryRun">服务端 Dry-run</el-button>
      </template>
      <el-button :disabled="!manifest?.objects?.length" @click="copyManifest">复制清单</el-button>
    </div>
    <el-alert v-if="manifest?.validated === true" title="服务端 Dry-run 校验通过" type="success" show-icon :closable="false" />
    <el-alert v-else-if="manifest?.validated === false" :title="manifest.message || '服务端 Dry-run 校验未通过'" type="error" show-icon :closable="false">
      <ul v-if="manifest.diagnostics?.length" class="diag-list">
        <li v-for="(d, idx) in manifest.diagnostics" :key="idx"><strong v-if="d.object">{{ d.object }}：</strong>{{ d.message || JSON.stringify(d) }}</li>
      </ul>
    </el-alert>
    <pre class="code">{{ JSON.stringify(manifest?.objects || [], null, 2) }}</pre>
  </div>
</template>

<style scoped>
.diag-list { margin: 6px 0 0; padding-left: 18px; }
</style>
