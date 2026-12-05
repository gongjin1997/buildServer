<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import { errorMessage } from '@/domain/format'
import { useResourceTypes } from '@/composables/useResourceTypes'

// 维护 on a 资源绑定 row, as on the reference platform: fill in the details of the resource a row binds — the connection
// of a resource the 部署架构 named before it was known (待创建), or a database user's password — without leaving the
// page. Required details must all be filled to save; a secret left empty keeps its stored value.
interface Field { key: string; label: string; required?: boolean; secret?: boolean; type?: string; hint?: string; choices?: string[]; default?: unknown }
interface ResourceRecord {
  id: number
  name: string
  type: string
  description?: string
  version: number
  attributes: Record<string, unknown>
  missing?: string[]
}
const props = defineProps<{ resourceIds: number[] }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [] }>()
const { definitions } = useResourceTypes()
const chosen = ref<number>()
const record = ref<ResourceRecord>()
const names = ref<Record<number, string>>({})
const form = ref<Record<string, string>>({})
const loading = ref(false), saving = ref(false), error = ref('')
const fields = computed<Field[]>(() => {
  const attrs = (definitions.value?.types?.[record.value?.type || '']?.attributes || {}) as Record<string, Omit<Field, 'key'>>
  return Object.entries(attrs).map(([key, field]) => ({ key, ...field }))
    .sort((a, b) => Number(!!b.required) - Number(!!a.required) || a.key.localeCompare(b.key))
})
const typeLabel = computed(() => definitions.value?.types?.[record.value?.type || '']?.label || record.value?.type || '')
const stored = (key: string) => {
  const value = record.value?.attributes?.[key]
  return typeof value === 'object' && value !== null && (value as { has_value?: boolean }).has_value
}
async function load(id?: number) {
  record.value = undefined
  error.value = ''
  if (!id) return
  loading.value = true
  try {
    const row = await api.get<ResourceRecord>('/api/resources/' + id)
    if (chosen.value !== id) return
    record.value = row
    names.value[id] = row.name
    form.value = Object.fromEntries(Object.entries(row.attributes || {})
      .filter(([, value]) => typeof value !== 'object' || value === null)
      .map(([key, value]) => [key, value == null ? '' : String(value)]))
  } catch (e) {
    error.value = errorMessage(e, '读取资源失败')
  } finally {
    loading.value = false
  }
}
watch(open, (value) => {
  if (!value) return
  chosen.value = props.resourceIds[0]
  void load(chosen.value)
}, { immediate: true })
watch(chosen, (id, before) => { if (open.value && before !== undefined && id !== before) void load(id) })
const missing = computed(() => fields.value.filter(f => f.required && !f.secret && !String(form.value[f.key] ?? '').trim() || f.required && f.secret && !stored(f.key) && !String(form.value[f.key] ?? '').trim()))
async function save() {
  const row = record.value
  if (!row || saving.value) return
  if (missing.value.length) {
    error.value = '请填写 ' + missing.value.map(f => f.label).join('、')
    return
  }
  saving.value = true
  error.value = ''
  const attributes: Record<string, unknown> = {}
  for (const field of fields.value) {
    const value = String(form.value[field.key] ?? '').trim()
    if (!value) continue
    attributes[field.key] = field.type === 'integer' ? Number(value) : field.type === 'boolean' ? value === 'true' : value
  }
  try {
    await api.put('/api/resources/' + row.id, { name: row.name, description: row.description || '', base_version: row.version, attributes })
    ElMessage.success(row.name + ' 已保存')
    open.value = false
    emit('saved')
  } catch (e) {
    error.value = errorMessage(e, '保存资源失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-dialog v-model="open" :title="'维护资源' + (record ? ' · ' + record.name : '')" width="min(600px, 94vw)" append-to-body>
    <div v-loading="loading" class="maintain">
      <el-select v-if="resourceIds.length > 1" v-model="chosen" aria-label="选择要维护的资源" class="maintain-choice">
        <el-option v-for="id in resourceIds" :key="id" :value="id" :label="names[id] || '资源 #' + id" />
      </el-select>
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
      <template v-if="record">
        <p class="maintain-meta">{{ typeLabel }} · {{ record.type }}<template v-if="record.missing?.length"> · 待补充：{{ record.missing.join('、') }}</template></p>
        <el-form label-position="top" class="maintain-form" @submit.prevent="save">
          <el-form-item v-for="field in fields" :key="field.key" :label="field.label" :required="field.required">
            <el-select v-if="field.choices?.length" v-model="form[field.key]" clearable :aria-label="field.label">
              <el-option v-for="choice in field.choices" :key="choice" :value="choice" :label="choice" />
            </el-select>
            <el-input v-else v-model="form[field.key]" :type="field.secret ? 'password' : 'text'" :show-password="field.secret" autocomplete="new-password"
              :aria-label="field.label" :placeholder="field.secret && stored(field.key) ? '已配置，留空不变' : field.default != null ? '默认 ' + field.default : ''" />
            <small v-if="field.hint" class="muted">{{ field.hint }}</small>
          </el-form-item>
        </el-form>
      </template>
    </div>
    <template #footer>
      <el-button :disabled="saving" @click="open = false">取消</el-button>
      <el-button type="primary" :loading="saving" :disabled="!record" @click="save">保存</el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.maintain { display: grid; gap: 12px; min-height: 80px; }
.maintain-choice { width: 100%; }
.maintain-meta { margin: 0; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.maintain-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0 14px; }
.maintain-form small { display: block; line-height: 1.5; }
@media (max-width: 640px) { .maintain-form { grid-template-columns: minmax(0, 1fr); } }
</style>
