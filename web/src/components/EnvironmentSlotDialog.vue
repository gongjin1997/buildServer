<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '@/api/http'
import type { ResourceSlotWrite, ResourceSlotChange } from '@/api/generated'
import { errorMessage } from '@/domain/format'
import { offeredTypes, registrationFields, type ResourceTypeDefinition } from '@/domain/environmentInfrastructure'
import EditorDialog from './EditorDialog.vue'

const props = defineProps<{ environmentId: number; types: Record<string, ResourceTypeDefinition> }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ added: [key: string] }>()

const draft = ref<ResourceSlotWrite>({ type: '', name: '', required: false })
const error = ref(''), busy = ref(false)
const fields = computed(() => registrationFields(props.types[draft.value.type]))
watch(open, visible => {
  if (!visible) return
  draft.value = { type: '', name: '', required: false }
  error.value = ''
})
async function save() {
  if (busy.value || !draft.value.type) return
  const item = { ...draft.value, name: draft.value.name?.trim() || '' }
  busy.value = true
  error.value = ''
  try {
    const result = await api.post<ResourceSlotChange>('/api/environments/' + props.environmentId + '/resource-slots', item)
    open.value = false
    emit('added', result.key)
  } catch (e) {
    error.value = errorMessage(e, '添加资源项失败')
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <EditorDialog v-model="open" title="添加资源项" size="small" :busy="busy" :error="error"
    :confirm-disabled="!draft.type" confirm-text="添加" @save="save">
    <el-form label-position="top" :disabled="busy" @submit.prevent="save">
      <el-form-item label="资源类型" required>
        <el-select v-model="draft.type" aria-label="资源类型" placeholder="选择环境需要的资源" filterable>
          <el-option v-for="[key, type] in offeredTypes(types)" :key="key" :value="key" :label="type.label" />
        </el-select>
        <p v-if="fields" class="field-help">登记这类实例需要填写{{ fields }}。</p>
      </el-form-item>
      <el-form-item label="指定实例名称（可选）">
        <el-input v-model="draft.name" aria-label="指定实例名称" maxlength="253" />
        <p class="field-help">同类型需要多项时，用名称区分。</p>
      </el-form-item>
      <el-form-item label="是否必需">
        <el-radio-group v-model="draft.required"><el-radio-button :value="false">按需</el-radio-button><el-radio-button :value="true">必需</el-radio-button></el-radio-group>
        <p class="field-help">必需项计入发布准备。</p>
      </el-form-item>
    </el-form>
  </EditorDialog>
</template>
