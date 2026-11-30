<script setup lang="ts">
import { computed, shallowRef, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { BuildMigrationPreview } from '@/api/generated'
import type { AppRecord } from '@/api/models'
import EditorDialog from './EditorDialog.vue'

const props = defineProps<{ app: Pick<AppRecord, 'id' | 'name'> }>()
const emit = defineEmits<{ migrated: [] }>()
const open = shallowRef(false)
const busy = shallowRef(false)
const error = shallowRef('')
const plan = shallowRef<BuildMigrationPreview>()
const endpoint = computed(() => '/api/apps/' + props.app.id + '/build-migration')
const oldTarget = computed(() => {
  const before = plan.value?.before
  if (!before) return ''
  return before.target_name ? `${before.target_dir || '/app'}/${before.target_name}` : before.target_dir || '/app'
})

watch(() => props.app.id, () => {
  open.value = false
  plan.value = undefined
  busy.value = false
})
async function preview() {
  const path = endpoint.value
  open.value = true
  busy.value = true
  error.value = ''
  plan.value = undefined
  try {
    const result = await api.post<BuildMigrationPreview>(path + '/preview')
    if (path === endpoint.value) plan.value = result
  } catch (e) {
    if (path === endpoint.value) error.value = e instanceof Error ? e.message : '迁移预览失败'
  } finally {
    if (path === endpoint.value) busy.value = false
  }
}
async function migrate() {
  if (!plan.value?.checksum || busy.value) return
  const path = endpoint.value
  busy.value = true
  error.value = ''
  try {
    await api.post(path, { checksum: plan.value.checksum })
    if (path === endpoint.value) {
      open.value = false
      ElMessage.success('应用已迁移到 ERP 构建')
      emit('migrated')
    }
  } catch (e) {
    if (path === endpoint.value) {
      error.value = e instanceof Error ? e.message : '迁移失败'
      plan.value = undefined
    }
  } finally {
    if (path === endpoint.value) busy.value = false
  }
}
</script>
<template>
  <el-button @click="preview">预览迁移到 ERP</el-button>
  <EditorDialog v-model="open" :title="'迁移 ERP 构建 · ' + app.name" :busy="busy" :error="error"
    confirm-text="确认迁移" :confirm-disabled="!plan" @save="migrate">
    <div v-if="plan" class="stack">
      <el-descriptions title="当前配置" :column="1" border>
        <el-descriptions-item label="应用基础镜像">{{ plan.before.base_image || '—' }}</el-descriptions-item>
        <el-descriptions-item label="制品路径">{{ oldTarget }}</el-descriptions-item>
        <el-descriptions-item label="展开 ZIP">{{ plan.before.extract_zip ? '已开启' : '已关闭' }}</el-descriptions-item>
      </el-descriptions>
      <el-descriptions title="ERP 配置" :column="1" border>
        <el-descriptions-item label="基础镜像来源">{{ plan.after.base_image_source }}</el-descriptions-item>
        <el-descriptions-item label="目标架构">{{ plan.after.platform }}</el-descriptions-item>
        <el-descriptions-item label="制品">直接上传一个 JAR，写入 <code>{{ plan.after.target_path }}</code></el-descriptions-item>
      </el-descriptions>
      <p class="field-help">后续构建将使用 ERP Dockerfile。历史任务和原 Dockerfile 可在构建记录中查阅。</p>
    </div>
    <el-button v-else-if="error && !busy" @click="preview">重新预览</el-button>
  </EditorDialog>
</template>
