<script setup lang="ts">
import type { SystemConfigDraft } from '@/domain/systemConfig'
import EditorDialog from './EditorDialog.vue'
import EnvironmentConfigValueField from './EnvironmentConfigValueField.vue'

// Dialog for a new (or copied) configuration item. The draft is edited in place; saving is up to the page.
defineProps<{
  open: boolean
  copying: boolean
  batch: boolean
  busy: boolean
  error: string
  kinds: { value: string; label: string }[]
  secret: boolean
  file: boolean
  unitScoped: boolean
  beforeClose: () => Promise<boolean>
}>()
const draft = defineModel<SystemConfigDraft>('draft', { required: true })
const emit = defineEmits<{ close: []; save: [] }>()
</script>

<template>
  <EditorDialog
    :model-value="open"
    :title="copying ? '复制配置项' : '新增配置项'"
    :size="file ? 'large' : 'medium'"
    :confirm-text="batch ? '加入待保存' : '保存'"
    :busy="busy"
    :error="error"
    :before-close="beforeClose"
    @update:model-value="emit('close')"
    @save="emit('save')"
  >
    <el-form label-position="top" :disabled="busy" class="form-grid">
      <el-form-item label="配置键" required>
        <el-input v-model="draft.key" aria-label="配置键" />
      </el-form-item>
      <el-form-item label="用途" required>
        <el-select v-model="draft.kind" aria-label="用途">
          <el-option v-for="kind in kinds" :key="kind.value" :value="kind.value" :label="kind.label" />
        </el-select>
      </el-form-item>
      <el-form-item v-if="file" label="文件名" required>
        <el-input v-model="draft.filename" aria-label="文件名" />
      </el-form-item>
      <el-form-item v-if="file" label="挂载路径" required>
        <el-input v-model="draft.mount_path" aria-label="挂载路径" placeholder="/etc/app/config" />
      </el-form-item>
      <EnvironmentConfigValueField
        :model-value="draft.value" class="wide" :secret="secret" :file="file"
        @update:model-value="draft.value = String($event ?? '')"
      />
      <el-form-item label="描述" class="wide">
        <el-input v-model="draft.description" aria-label="描述" />
      </el-form-item>
      <el-form-item label="分组（可选）">
        <el-input v-model="draft.groupsText" aria-label="分组" placeholder="多个分组用顿号或逗号分隔" />
      </el-form-item>
      <el-form-item label="业务流程类型（可选）">
        <el-input v-model="draft.flowsText" aria-label="业务流程类型" placeholder="多个流程用顿号或逗号分隔" />
      </el-form-item>
      <el-form-item label="启用">
        <el-switch v-model="draft.enabled" aria-label="启用" />
      </el-form-item>
      <el-form-item v-if="!unitScoped" label="锁定环境值">
        <el-switch v-model="draft.locked" aria-label="锁定环境值" />
        <p class="field-help">锁定值在此环境的所有部署单元生效。</p>
      </el-form-item>
    </el-form>
  </EditorDialog>
</template>
