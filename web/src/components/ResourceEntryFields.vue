<script setup lang="ts">
import { computed } from 'vue'
import type { LegacyFields } from '@/api/legacy'
import type { Field } from '@/domain/forms'
import { useSession } from '@/stores/session'
import Fields from './Fields.vue'
import ScopePicker from './ScopePicker.vue'
import FormSection from './FormSection.vue'
const draft = defineModel<LegacyFields>({ required: true })
const props = defineProps<{
  editing: LegacyFields | null; slotRegistration?: { name: string }; environmentId?: number; platformOnly: boolean; busy: boolean; canCreate: boolean
  platformRegistryDraft: boolean; types: Record<string, LegacyFields>; parents: { label: string; value: number }[]
  creationDependencies: LegacyFields[]; attrFields: Field[]; writable: (row: LegacyFields) => boolean
}>()
const session = useSession()
const cloudName = computed(() => ['elb', 'frontend_elb', 'backend_elb', 'elb_certificate'].includes(draft.value.type))
const basicFields = computed<Field[]>(() => [
  {
    key: 'name', disabled: !!props.slotRegistration?.name, label: cloudName.value ? 'ELB 资源名称' : '资源名称', required: true,
    help: cloudName.value
      ? '填写台账显示名称，例如 业务入口 ELB（主）。服务域名在 Ingress 中单独填写。'
      : '使用小写字母、数字、点或连字符，例如 orders-db',
  },
  { key: 'type', label: '资源类型', type: 'select', disabled: !!props.editing || !!props.slotRegistration,
    // Retired types (retired: true) are not offered for new resources; a resource of one keeps its type.
    options: Object.entries(props.types).filter(([value, d]) => !d?.retired || value === draft.value.type).map(([value, d]) => ({ label: d.label, value })) },
  { key: 'parent_id', label: '上级资源', type: 'select', options: props.parents, disabled: !!props.editing },
  { key: 'description', label: '说明' },
])
</script>
<template>
  <div class="stack">
    <el-alert v-if="platformRegistryDraft" type="info" :closable="false" title="平台仓库由基础设施维护">
      <RouterLink v-if="session.global('settings.manage')" to="/connections?tab=registry">打开镜像仓库</RouterLink>
    </el-alert>
    <FormSection title="基本信息">
      <p v-if="editing || platformOnly" class="muted">所属范围 · {{ draft.scope_name || '平台共享' }}</p>
      <ScopePicker v-else v-model="draft" :environment-id="environmentId"
        :scopes="environmentId ? ['environment', 'namespace'] : ['platform', 'environment', 'namespace']" :disabled="busy || !canCreate" />
      <Fields v-model="draft" :disabled="busy || !writable(draft)" :fields="basicFields" />
      <el-form-item v-if="types[draft.type]?.dependencies?.length" label="创建依赖">
        <el-select v-model="draft.dependency_ids" aria-label="创建依赖" multiple filterable clearable :disabled="busy || !writable(draft)">
          <el-option v-for="r in creationDependencies" :key="r.id" :label="r.name + ' · ' + r.type" :value="r.id" />
        </el-select>
      </el-form-item>
    </FormSection>
    <FormSection title="连接与资源属性">
      <Fields v-model="draft.attributes" :disabled="busy || !writable(draft)" :fields="attrFields" />
    </FormSection>
  </div>
</template>
