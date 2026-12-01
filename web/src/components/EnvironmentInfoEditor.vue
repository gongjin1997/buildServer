<script setup lang="ts">
import { ref } from 'vue'
import { EditPen } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { useSession } from '@/stores/session'
import { api } from '@/api/http'
import type { Environment, EnvironmentUpdate } from '@/api/generated'
import { editableEnvironmentFields, environmentExtendedFields, descriptionField } from '@/domain/environment'
import { errorMessage } from '@/domain/format'
import { useDraft } from '@/composables/workflow'
import Fields from './Fields.vue'
import EditorDialog from './EditorDialog.vue'
import ERPBaseImageFields from './ERPBaseImageFields.vue'

const props = defineProps<{ environment: Environment }>(),
  emit = defineEmits<{ saved: [] }>()
const open = ref(false),
  draft = ref<EnvironmentUpdate & { id?: number }>({ name: '', tier: '' }),
  busy = ref(false),
  error = ref('')
const session = useSession()
const { clean, allowed } = useDraft(draft)
function edit() {
  const {
    id, version, name, tier, platform, region, description,
    arch, slice, docker_env,
    erp_base_image, erp_base_registry_id, erp_base_registry_version,
  } = props.environment
  draft.value = {
    id, base_version: version, name, tier, platform, region, description,
    arch: arch || '', slice: slice || '', docker_env: docker_env || '',
    erp_base_image, erp_base_registry_id, erp_base_registry_version,
  }
  error.value = ''
  clean()
  open.value = true
}
async function save() {
  if (busy.value) return
  busy.value = true
  try {
    const { id, ...body } = draft.value
    await api.put('/api/environments/' + id, body)
    clean()
    open.value = false
    emit('saved')
    ElMessage.success('环境信息已保存')
  } catch (e) {
    error.value = errorMessage(e, '环境信息保存失败')
  } finally {
    busy.value = false
  }
}
defineExpose({ openEditor: edit })
</script>
<template>
  <el-button text circle class="edit-env" aria-label="编辑基本信息" title="编辑基本信息" :icon="EditPen" @click="edit" />
  <EditorDialog
    v-model="open"
    :title="'编辑环境 · ' + environment.name"
    size="large"
    :error="error"
    :busy="busy"
    :before-close="allowed"
    @save="save"
  >
    <Fields v-model="draft" :disabled="busy" :fields="[...editableEnvironmentFields(session.environment(undefined, 'environment.config', 'prod')), ...environmentExtendedFields, descriptionField]" />
    <ERPBaseImageFields v-if="open" v-model="draft" :disabled="busy" />
  </EditorDialog>
</template>

<style scoped>
.edit-env { width: 30px; height: 30px; color: var(--hi-text-2); }
@media (max-width: 767px) { .edit-env { min-height: 40px; min-width: 40px; } }
</style>
