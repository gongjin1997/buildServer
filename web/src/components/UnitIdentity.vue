<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { api } from '@/api/http'
import type { DeploymentUnit } from "@/api/services"
import { useDraft } from '@/composables/workflow'
import { configDeliveryProfileLabel, configDeliveryProfiles } from '@/domain/environment'
import { errorMessage } from '@/domain/format'

// The XAC identity of one deployment unit: DU naming, the five DU attributes, configuration delivery and the
// CAE ledger switch. Empty fields inherit from the application (DU) or the environment (delivery mode).
type IdentityRecord = Pick<DeploymentUnit, 'id' | 'name'> & Partial<DeploymentUnit>
const props = defineProps<{ environmentId: number; unit: IdentityRecord; writable: boolean }>()
const emit = defineEmits<{ saved: [record: IdentityRecord] }>()
const attributes = [
  { key: 'appId', label: '应用标识', help: 'XAC appId，例如项目的 his_app_id' },
  { key: 'opAccount', label: '运维账号' },
  { key: 'serviceCode', label: '服务编码' },
  { key: 'templateRenterScope', label: '模板租户范围' },
  { key: 'containerType', label: '容器类型', help: 'cce、k8s 或 cae；cae 只登记台账' },
]
const editing = ref(false)
const busy = ref(false)
const error = ref('')
const draft = ref(initial(props.unit))
const { clean, dirty, allowed } = useDraft(draft)
defineExpose({ dirty })
function initial(unit: IdentityRecord) {
  const own = unit.own_attributes || {}
  return {
    origin_du: unit.own_origin_du || '', real_du_name: unit.own_real_du_name || '',
    config_delivery_profile: unit.config_delivery_profile || '',
    lifecycle_mode: unit.lifecycle_mode === 'inventory' ? 'inventory' : 'managed',
    attributes: Object.fromEntries(attributes.map(({ key }) => [key, own[key] ?? ''])),
  }
}
watch(() => props.unit, (unit) => {
  if (dirty.value && editing.value) return
  draft.value = initial(unit)
  clean()
  editing.value = false
}, { immediate: true })
const managedOnly = computed(() => props.unit.mode !== 'image_only')
const inheritedAttribute = (key: string) => props.unit.own_attributes?.[key] ? '' : props.unit.attributes?.[key]
const deliveryLabel = computed(() => props.unit.config_delivery_profile
  ? configDeliveryProfileLabel(props.unit.config_delivery_profile)
  : '沿用环境 · ' + configDeliveryProfileLabel(props.unit.env_config_delivery_profile))
async function cancel() {
  if (!(await allowed())) return
  draft.value = initial(props.unit)
  clean()
  editing.value = false
}
async function save() {
  if (busy.value || !dirty.value) return
  busy.value = true
  error.value = ''
  const before = initial(props.unit)
  const body: {base_version?: number; origin_du?: string; real_du_name?: string; config_delivery_profile?: string; lifecycle_mode?: string; attributes?: Record<string,string>} = { base_version: props.unit.base_version ?? props.unit.version }
  for (const key of ['origin_du', 'real_du_name', 'config_delivery_profile', 'lifecycle_mode'] as const) {
    if (draft.value[key] !== before[key]) body[key] = String(draft.value[key] ?? '').trim()
  }
  if (JSON.stringify(draft.value.attributes) !== JSON.stringify(before.attributes)) {
    body.attributes = Object.fromEntries(Object.entries(draft.value.attributes).filter(([, v]) => String(v).trim()).map(([k, v]) => [k, String(v).trim()]))
  }
  try {
    const saved = await api.put<Partial<DeploymentUnit>>('/api/environments/' + props.environmentId + '/units/' + props.unit.id, body)
    clean()
    editing.value = false
    emit('saved', { ...props.unit, ...saved })
    ElMessage.success('部署单元标识已保存')
  } catch (e) {
    error.value = errorMessage(e, '保存部署单元标识失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="unit-identity">
    <div class="panel-heading">
      <div>
        <h3>单元标识</h3>
        <p class="muted">决定 <code>DU_NAME</code>、<code>pcloud_subapp_name</code>、日志与根密钥路径；留空时沿用应用或环境的设置。</p>
      </div>
      <template v-if="writable && managedOnly">
        <el-button v-if="!editing" @click="editing = true">编辑标识</el-button>
        <div v-else class="table-actions">
          <el-button :disabled="busy" @click="cancel">取消</el-button>
          <el-button type="primary" :disabled="!dirty" :loading="busy" @click="save">保存</el-button>
        </div>
      </template>
    </div>
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
    <dl v-if="!editing" class="identity-grid">
      <div><dt>部署单元名</dt><dd class="mono">{{ unit.name }}</dd></div>
      <div><dt>XAC 标准部署单元</dt><dd class="mono">{{ unit.origin_du || '—' }}<small v-if="!unit.own_origin_du" class="muted">按应用推导</small></dd></div>
      <div><dt>实际部署单元名</dt><dd class="mono">{{ unit.real_du_name || '—' }}<small v-if="!unit.own_real_du_name" class="muted">按映射推导</small></dd></div>
      <div><dt>配置交付模式</dt><dd>{{ deliveryLabel }}</dd></div>
      <div v-for="field in attributes" :key="field.key">
        <dt>{{ field.label }}</dt>
        <dd class="mono">{{ unit.attributes?.[field.key] || '—' }}<small v-if="inheritedAttribute(field.key)" class="muted">沿用应用部署架构</small></dd>
      </div>
    </dl>
    <el-form v-else label-position="top" class="identity-form" :disabled="busy" @submit.prevent>
      <el-form-item label="XAC 标准部署单元">
        <el-input v-model="draft.origin_du" :placeholder="unit.own_origin_du ? '' : unit.origin_du || '沿用应用'" maxlength="128" aria-label="XAC 标准部署单元" />
      </el-form-item>
      <el-form-item label="实际部署单元名">
        <el-input v-model="draft.real_du_name" :placeholder="unit.own_real_du_name ? '' : unit.real_du_name || '按映射推导'" maxlength="128" aria-label="实际部署单元名" />
      </el-form-item>
      <el-form-item label="配置交付模式">
        <el-select v-model="draft.config_delivery_profile" aria-label="配置交付模式">
          <el-option value="" :label="'沿用环境 · ' + configDeliveryProfileLabel(unit.env_config_delivery_profile)" />
          <el-option v-for="p in configDeliveryProfiles" :key="p.value" :value="p.value" :label="p.label" />
        </el-select>
      </el-form-item>
      <el-form-item label="运行平台">
        <el-select v-model="draft.lifecycle_mode" aria-label="运行平台">
          <el-option value="managed" label="Kubernetes / CCE（平台发布）" />
          <el-option value="inventory" label="CAE（仅登记台账）" />
        </el-select>
      </el-form-item>
      <el-form-item v-for="field in attributes" :key="field.key" :label="field.label">
        <el-input v-model="draft.attributes[field.key]" :placeholder="inheritedAttribute(field.key) || field.help || ''" maxlength="128" :aria-label="field.label" />
      </el-form-item>
    </el-form>
  </section>
</template>

<style scoped>
.unit-identity { display: flex; flex-direction: column; gap: 12px; }
.unit-identity .panel-heading { margin: 0; align-items: flex-start; }
.unit-identity h3 { margin: 0; }
.unit-identity .panel-heading p { margin: 4px 0 0; font-size: 12px; }
.identity-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px 20px; margin: 0; }
.identity-grid > div { min-width: 0; }
.identity-grid dt { font-size: 12px; color: var(--hi-text-3); margin-bottom: 4px; }
.identity-grid dd { margin: 0; color: var(--hi-text-1); overflow-wrap: anywhere; }
.identity-grid dd small { margin-inline-start: 8px; font-family: var(--el-font-family); }
.identity-form { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 0 16px; }
.identity-form :deep(.el-form-item) { margin-bottom: 12px; }
@media (max-width: 960px) {
  .identity-grid, .identity-form { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 600px) {
  .identity-grid, .identity-form { grid-template-columns: minmax(0, 1fr); }
}
</style>
