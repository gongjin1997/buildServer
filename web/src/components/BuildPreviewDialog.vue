<script setup lang="ts">
import type { BuildPlan } from '@/api/generated'
import EditorDialog from './EditorDialog.vue'

const open = defineModel<boolean>({ required: true })
defineProps<{ plan?: BuildPlan; erp: boolean; files: { name: string; destination: string }[] }>()
const emit = defineEmits<{ submit: [] }>()
</script>

<template>
  <EditorDialog v-model="open" title="构建计划预览" size="large" cancel-text="返回配置"
    :can-save="erp ? !!plan?.preview_token : files.length > 0" confirm-text="确认上传并构建" @save="open = false; emit('submit')">
    <div v-if="plan" class="stack build-preview">
      <el-alert v-if="plan.mode !== plan.requested_mode" title="后端已根据版本与层数策略调整构建方式。" type="info" :closable="false" show-icon />
      <el-descriptions :column="1" border>
        <el-descriptions-item v-if="plan.environment_name" label="构建环境">{{ plan.environment_name }}</el-descriptions-item>
        <el-descriptions-item label="构建方式">{{ plan.mode === 'full' ? '全量构建' : '累加构建' }}</el-descriptions-item>
        <el-descriptions-item label="上一版本">{{ plan.latest || '首次构建' }}</el-descriptions-item>
        <el-descriptions-item :label="plan.build_profile === 'erp' ? '实际基线' : '基础镜像'"><code class="mono">{{ plan.base_image }}</code></el-descriptions-item>
        <el-descriptions-item v-if="plan.root_base_digest" label="环境基础镜像"><code>{{ plan.root_base_image }}</code><br /><code>{{ plan.root_base_digest }}</code></el-descriptions-item>
        <el-descriptions-item v-if="plan.registry_name" label="推送仓库">{{ plan.registry_name }}</el-descriptions-item>
        <el-descriptions-item v-if="plan.root_connection && plan.root_connection.id !== plan.registry_id" label="基础镜像仓库">{{ plan.root_connection.name }}</el-descriptions-item>
        <el-descriptions-item label="目标镜像"><code class="mono">{{ plan.image }}</code></el-descriptions-item>
        <el-descriptions-item label="目标架构">{{ plan.platform || '沿用基础镜像' }}</el-descriptions-item>
      </el-descriptions>
      <el-alert v-for="note in plan.notes || []" :key="note" :title="note" type="warning" :closable="false" show-icon />
      <section>
        <h3 class="section-title">{{ files.some(file => file.destination) ? '制品目标路径' : '上传制品' }}</h3>
        <ul v-if="files.length" class="preview-files">
          <li v-for="file in files" :key="file.name"><b>{{ file.name }}</b><code v-if="file.destination">{{ file.destination }}</code></li>
        </ul>
        <p v-else class="section-hint">尚未选择文件。</p>
      </section>
      <section v-if="plan.dockerfile">
        <h3 class="section-title">Dockerfile</h3>
        <pre class="mono" tabindex="0" aria-label="Dockerfile">{{ plan.dockerfile }}</pre>
      </section>
    </div>
  </EditorDialog>
</template>

<style scoped lang="scss">
.build-preview :deep(.el-descriptions__content) { overflow-wrap: anywhere; }
.build-preview section > h3 { margin: 0 0 10px; }
.build-preview > p { margin: 0; }
.build-preview pre {
  margin: 0;
  padding: 12px;
  max-height: min(38dvh, 260px);
  overflow: auto;
  background: var(--hi-bg-soft);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm);
}
.preview-files {
  margin: 0;
  padding: 0;
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius-sm);
  list-style: none;

  li { display: flex; justify-content: space-between; flex-wrap: wrap; gap: 8px; padding: 10px 12px; }
  li + li { border-top: 1px solid var(--hi-border-light); }
  b, code { font-size: 12px; overflow-wrap: anywhere; }
}
@media (max-width: 767px) {
  .build-preview :deep(.el-descriptions__label) { width: 88px; }
}
</style>
