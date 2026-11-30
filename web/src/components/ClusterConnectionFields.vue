<script setup lang="ts">
import { computed, onScopeDispose, shallowRef } from 'vue'
import { request } from '@/api/http'
import type { CCECluster, Connection } from '@/api/generated'
import { cceCloudFields, inferCCERegion, type ConnectionDraft } from '@/domain/cluster-connections'
import type { Field } from '@/domain/forms'
import Fields from './Fields.vue'
import FormSection from './FormSection.vue'

const props = defineProps<{ modelValue: ConnectionDraft; previous?: Connection; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [ConnectionDraft] }>()
const clusters = shallowRef<CCECluster[]>([])
const discovering = shallowRef(false)
const found = shallowRef(false)
const discoveryError = shallowRef('')
let discoveryRequest: AbortController | undefined
onScopeDispose(() => discoveryRequest?.abort())

const isCCE = computed(() => props.modelValue.provider === 'cce')
const tlsField = computed<Field>(() => ({
  key: 'insecure_skip_tls_verify', label: '跳过 TLS 证书校验', type: 'boolean', wide: true,
}))
const typeFields = computed<Field[]>(() => [
  { key: 'provider', label: '集群提供方', type: 'select', required: true, options: [
    { value: 'generic', label: '通用 Kubernetes' }, { value: 'cce', label: '华为云 Stack CCE' },
  ] },
  ...(isCCE.value ? [{ key: 'access_mode', label: '接入方式', type: 'select' as const, required: true, options: [
    { value: 'gateway', label: 'CCE API 网关' }, { value: 'direct', label: '集群证书直连' },
  ] }] : []),
])
const cloudFields = computed<Field[]>(() => [
  { key: 'cce_endpoint', label: 'CCE Endpoint', placeholder: 'https://cce.<region>.example.com', required: true },
  { key: 'cce_region', label: '区域 Region', placeholder: '如 ndc302-region-1（按 Endpoint 自动识别）' },
  { key: 'cce_project_id', label: 'CCE 项目 ID', placeholder: '当前 Region 下的 Project ID', required: true },
  { key: 'cce_auth_algorithm', label: '签名算法', type: 'select', options: [
    { value: 'auto', label: '自动兼容（SDK / V11）' },
    { value: 'sdk', label: 'SDK-HMAC-SHA256' },
    { value: 'v11', label: 'V11-HMAC-SHA256（HCS 派生）' },
  ] },
  { key: 'cce_ak', label: '访问密钥 AK', type: 'password', required: !props.previous?.cce_credentials_set,
    placeholder: props.previous?.cce_credentials_set ? '留空保留原 AK' : '请输入 AK' },
  { key: 'cce_sk', label: '私有访问密钥 SK', type: 'password', required: !props.previous?.cce_credentials_set,
    placeholder: props.previous?.cce_credentials_set ? '留空保留原 SK' : '请输入 SK' },
  { key: 'cce_domain_id', label: '账号 ID（可选）', placeholder: 'Domain ID，多租户场景填写' },
  { key: 'cce_endpoint_ca', label: 'Endpoint 私有 CA（可选）', type: 'textarea', wide: true,
    disabled: props.modelValue.clear_endpoint_ca, placeholder: props.previous?.cce_endpoint_ca_set ? '留空保留保存的 CA' : '粘贴 PEM 格式证书' },
  ...(props.previous?.cce_endpoint_ca_set ? [{ key: 'clear_endpoint_ca', label: '改用系统信任的 CA', type: 'boolean' as const, wide: true }] : []),
  tlsField.value,
])
const options = computed(() => {
  const items = [...clusters.value]
  const id = props.previous?.cce_cluster_id
  if (id && props.modelValue.cce_cluster_id === id && !items.some(item => item.id === id)) {
    items.unshift({ id, name: props.previous?.cce_cluster_name || id })
  }
  return items.map(item => ({
    value: item.id,
    label: [item.name, item.version, item.phase, item.id].filter(Boolean).join(' · '),
  }))
})
const targetFields = computed<Field[]>(() => [
  { key: 'cce_cluster_id', label: '项目中的 CCE 集群', type: 'select', options: options.value, required: true, wide: true,
    disabled: !options.value.length, placeholder: options.value.length ? '请选择 CCE 集群' : '请先发现 CCE 集群' },
  ...(props.modelValue.access_mode === 'direct' ? [
    { key: 'cert_duration_days', label: '证书有效期（天）', type: 'number' as const, min: -1, max: 1827, required: true,
      placeholder: '1–1827，或 -1（最长 5 年）' },
  ] : []),
])
const kubeconfig = computed<Field[]>(() => [
  { key: 'kubeconfig', label: 'Kubeconfig', type: 'textarea', wide: true,
    placeholder: props.previous?.provider !== 'cce' && props.previous?.server ? '留空保留原 kubeconfig' : undefined },
  tlsField.value,
])

function update(values: ConnectionDraft) {
  const old = props.modelValue
  if (values.provider !== old.provider) {
    values.access_mode = values.provider === 'cce' ? 'gateway' : 'kubeconfig'
    values.insecure_skip_tls_verify = undefined
    if (values.provider === 'cce' && !values.cce_auth_algorithm) values.cce_auth_algorithm = 'auto'
  }
  if (values.cce_endpoint !== old.cce_endpoint) {
    const inferred = inferCCERegion(values.cce_endpoint)
    const oldInferred = inferCCERegion(old.cce_endpoint)
    if (inferred && (!old.cce_region || old.cce_region === oldInferred)) {
      values.cce_region = inferred
    }
  }
  const scopeChanged = values.cce_endpoint !== old.cce_endpoint || values.cce_project_id !== old.cce_project_id || values.cce_region !== old.cce_region
  if (scopeChanged) delete values.cce_cluster_id
  if (scopeChanged || ['cce_ak', 'cce_sk', 'cce_domain_id', 'cce_auth_algorithm', 'cce_endpoint_ca', 'clear_endpoint_ca', 'insecure_skip_tls_verify', 'provider'].some(key => values[key as keyof ConnectionDraft] !== old[key as keyof ConnectionDraft])) {
    discoveryRequest?.abort()
    clusters.value = []
    found.value = false
    discovering.value = false
    discoveryError.value = ''
  }
  emit('update:modelValue', values)
}

async function discover() {
  const data = cceCloudFields(props.modelValue)
  const norm = (v?: string | null) => String(v || '').trim().replace(/\/+$/, '')
  const reuseKeys = props.previous?.cce_credentials_set && norm(data.cce_endpoint) === norm(props.previous?.cce_endpoint)
  if (!data.cce_endpoint || !data.cce_project_id) {
    discoveryError.value = '请填写 CCE Endpoint 和项目 ID'
    return
  }
  if (Boolean(data.cce_ak) !== Boolean(data.cce_sk) || (!reuseKeys && !data.cce_ak)) {
    discoveryError.value = '请填写一对 AK 和 SK'
    return
  }
  discoveryRequest?.abort()
  const controller = new AbortController()
  discoveryRequest = controller
  discovering.value = true
  discoveryError.value = ''
  try {
    const result = await request<{ items: CCECluster[] }>('/api/clusters/cce/discover', {
      method: 'POST', signal: controller.signal,
      data: { ...data, ...(props.previous ? { connection_id: props.previous.id, base_version: props.previous.version } : {}) },
    })
    if (controller.signal.aborted) return
    clusters.value = result.items
    found.value = true
    if (props.modelValue.cce_cluster_id && !result.items.some(item => item.id === props.modelValue.cce_cluster_id)) {
      emit('update:modelValue', { ...props.modelValue, cce_cluster_id: undefined })
    }
  } catch (reason) {
    if (!controller.signal.aborted) discoveryError.value = reason instanceof Error ? reason.message : '发现 CCE 集群失败'
  } finally {
    if (!controller.signal.aborted) discovering.value = false
  }
}
</script>

<template>
  <FormSection title="集群接入">
    <Fields :model-value="modelValue" :fields="typeFields" :disabled="disabled" @update:model-value="update" />
    <Fields v-if="!isCCE" :model-value="modelValue" :fields="kubeconfig" :disabled="disabled" @update:model-value="update" />
  </FormSection>
  <template v-if="isCCE">
    <FormSection title="云侧鉴权">
      <Fields :model-value="modelValue" :fields="cloudFields" :disabled="disabled" @update:model-value="update" />
    </FormSection>
    <FormSection title="目标集群">
      <template #actions>
        <el-button :loading="discovering" :disabled="disabled" @click="discover">发现集群</el-button>
      </template>
      <el-alert v-if="discoveryError" :title="discoveryError" type="error" :closable="false" show-icon />
      <p v-else-if="found && !clusters.length" class="muted" role="status">此项目暂无可选集群。</p>
      <Fields :model-value="modelValue" :fields="targetFields" :disabled="disabled || discovering" @update:model-value="update" />
    </FormSection>
  </template>
</template>
