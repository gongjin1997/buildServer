<script setup lang="ts">
import { computed } from 'vue'
import type { Connection } from '@/api/generated'
import type { ConnectionDraft } from '@/domain/cluster-connections'
import type { Field } from '@/domain/forms'
import { tiers } from '@/domain/environment'
import { registryEndpoint, registryUsesHTTP } from '@/domain/registry-connection'
import ClusterConnectionFields from './ClusterConnectionFields.vue'
import Fields from './Fields.vue'
import FormSection from './FormSection.vue'
const draft = defineModel<ConnectionDraft>({ required: true })
const props = defineProps<{ registry: boolean; previous?: Connection; disabled: boolean; writableTiers?: typeof tiers }>()
const endpoint = computed(() => registryEndpoint(draft.value))
const connectionFields = computed<ConnectionDraft>({
  get: () => ({ ...draft.value, insecure: registryUsesHTTP(draft.value) }),
  set: (next) => {
    // 操作开关时移除地址内的旧协议，避免 http:// 再次覆盖关闭操作。
    if (next.insecure !== registryUsesHTTP(draft.value)) {
      next.server = String(next.server || '').trim().replace(/^https?:\/\//i, '')
    }
    draft.value = next
  },
})
const commonFields = computed<Field[]>(() => [
  { key: 'name', label: '名称', required: true },
  { key: 'tiers', label: '适用环境级别', type: 'select', multiple: true, options: props.writableTiers ?? tiers, required: true },
  { key: 'enabled', label: '启用连接', type: 'boolean' },
])
const addressChanged = computed(() => !!props.previous && (props.previous.password_set || props.previous.pull_password_set)
  && (String(draft.value.server ?? props.previous.server ?? '') !== String(props.previous.server ?? '')
    || String(draft.value.auth_server ?? '') !== String(props.previous.auth_server ?? '')))
const registryEndpointFields = computed<Field[]>(() => [
  { key: 'server', label: '仓库主机', placeholder: 'registry.example.com' },
  { key: 'organization', label: '默认组织' },
  { key: 'timeout', label: '超时（秒）', type: 'number', min: 1, max: 300 },
  { key: 'insecure', label: '使用 HTTP 连接', type: 'boolean' },
  { key: 'insecure_skip_tls_verify', label: '跳过 TLS 证书校验', type: 'boolean' },
  { key: 'auth_server', label: '认证服务地址（可选）', placeholder: 'https://auth.example.com' },
  { key: 'ca_pem', label: '仓库私有 CA（PEM，可选）', type: 'textarea', wide: true, disabled: draft.value.clear_ca_pem,
    placeholder: props.previous?.ca_pem_set ? '留空沿用保存的 CA' : '粘贴 PEM 格式的 CA 证书' },
  ...(props.previous?.ca_pem_set ? [{ key: 'clear_ca_pem', label: '改用系统信任的 CA', type: 'boolean' as const, wide: true }] : []),
  // Saved credentials are never sent to a changed address: either type new ones or clear them.
  ...(addressChanged.value ? [{ key: 'clear_credentials', label: '地址已变更：清空已保存的口令（不填写新口令时必须勾选）', type: 'boolean' as const, wide: true }] : []),
])
function keyFields(prefix: string): Field[] {
  return [
    { key: prefix + 'project', label: '区域项目名', placeholder: 'AK/SK 鉴权时可选' },
    { key: prefix + 'ak', label: 'AK', type: 'password' },
    { key: prefix + 'sk', label: 'SK', type: 'password' },
  ]
}
const registryPushFields = computed<Field[]>(() => [
  { key: 'username', label: '推送账号', placeholder: props.previous?.username_masked ? props.previous.username + ' · 留空沿用' : undefined },
  { key: 'password', label: '推送口令', type: 'password', placeholder: '留空保留原口令' },
  ...keyFields(''),
])
const registryPullFields = computed<Field[]>(() => [
  { key: 'pull_username', label: '拉取账号', placeholder: props.previous?.pull_username_masked ? props.previous.pull_username + ' · 留空沿用' : undefined },
  { key: 'pull_password', label: '拉取口令', type: 'password', placeholder: '留空保留原口令' },
  ...keyFields('pull_'),
])
</script>
<template>
  <div class="connection-form" :class="{ 'in-record': previous }">
    <FormSection v-if="!previous" title="基本信息"><Fields v-model="draft" :fields="commonFields" :disabled="disabled" /></FormSection>
    <template v-if="registry">
      <FormSection :title="previous ? '连接选项' : '连接地址'">
        <Fields v-model="connectionFields" :fields="previous ? [...registryEndpointFields.slice(1), commonFields[2]!] : registryEndpointFields" :disabled="disabled" />
        <p v-if="endpoint" class="field-help">实际仓库连接：<code>{{ endpoint }}</code></p>
      </FormSection>
      <details :open="!previous" class="connection-credentials">
        <summary>推送和拉取凭据</summary>
        <div class="credential-fields">
          <FormSection title="推送凭据" :description="previous?.password_set ? '口令已保存，留空沿用原值。' : undefined">
            <Fields v-model="draft" :fields="registryPushFields" :disabled="disabled" />
          </FormSection>
          <FormSection title="拉取凭据" :description="previous?.pull_password_set ? '口令已保存，留空沿用原值。' : undefined">
            <Fields v-model="draft" :fields="registryPullFields" :disabled="disabled" />
          </FormSection>
        </div>
      </details>
    </template>
    <template v-else>
      <Fields v-if="previous" v-model="draft" :fields="[commonFields[2]!]" :disabled="disabled" />
      <ClusterConnectionFields v-model="draft" :previous="previous" :disabled="disabled" />
    </template>
  </div>
</template>
<style scoped>
.connection-form, .credential-fields { display: grid; gap: 14px; min-width: 0; }
.connection-credentials summary { cursor: pointer; font-weight: 600; padding-block: 5px; color: var(--hi-text-2); }
.credential-fields { margin-top: 10px; }
.in-record :deep(.form-section) { padding: 0; background: transparent; border: 0; box-shadow: none; }
.in-record :deep(.form-section-heading) { margin-bottom: 8px; }
.in-record :deep(.form-grid) { grid-template-columns: repeat(auto-fit, minmax(min(100%, 150px), 1fr)); }
.in-record :deep(.el-form-item) { margin-bottom: 10px; }
@media (min-width: 1000px) { .credential-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px; } }
</style>
