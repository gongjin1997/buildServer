<script setup lang="ts">
import { computed } from "vue";
import type { Row } from "@/api/types";
import { contextOptions, useWorkspaceContext } from "@/composables/useWorkspace";
import { scopeOptions } from "@/domain/scopes";
const props = withDefaults(
  defineProps<{
    modelValue: Row;
    scopes?: string[];
    disabled?: boolean;
    environmentId?: number;
    allowAll?: boolean;
  }>(),
  {
    scopes: () => [
      "platform",
      "project",
      "environment",
      "namespace",
      "service",
    ],
  },
);
const emit = defineEmits<{ "update:modelValue": [Row] }>(),
  context = useWorkspaceContext();
const options = computed(() =>
  scopeOptions.filter((s) => props.scopes.includes(s.value)),
);
const choices = computed(() => {
  const kind = props.modelValue.scope_type;
  const data = context.data.value;
  const local = props.environmentId ? contextOptions(data, {environment_id: props.environmentId}) : data;
  const rows =
    kind === "project"
      ? local.projects
      : kind === "environment"
        ? data.environments.filter(r => !props.environmentId || r.id === props.environmentId)
        : kind === "namespace"
          ? local.namespaces
          : kind === "service"
            ? local.services
            : [];
  return rows.map((r) => ({
    id: r.id,
    label:
      kind === "service"
        ? `${r.project_name} / ${r.app_name} / ${r.name} · ${r.environment_name || r.namespace_name}`
        : kind === "namespace"
          ? `${r.cluster_name} / ${r.name}`
          : r.name,
  }));
});
function kind(value: string) {
  emit("update:modelValue", {
    ...props.modelValue,
    scope_type: value,
    scope_id: value === "environment" ? props.environmentId || 0 : 0,
  });
}
</script>
<template>
  <div class="scope-picker">
    <el-form label-position="top" :disabled="disabled"
      ><el-form-item label="作用域"
        ><el-select
          :model-value="modelValue.scope_type || ''"
          aria-label="作用域类型"
          @update:model-value="kind"
          ><el-option v-if="allowAll" value="" label="全部范围" /><el-option
            v-for="scope in options"
            :key="scope.value"
            :value="scope.value"
            :label="scope.label" /></el-select></el-form-item
      ><el-form-item
        v-if="modelValue.scope_type && modelValue.scope_type !== 'platform'"
        label="范围对象"
        required
        ><el-select
          :model-value="Number(modelValue.scope_id) || undefined"
          placeholder="按名称选择范围对象"
          aria-label="范围对象"
          :loading="context.loading.value"
          filterable
          :disabled="!!environmentId && modelValue.scope_type === 'environment'"
          :clearable="allowAll && !environmentId"
          @update:model-value="
            emit('update:modelValue', {
              ...modelValue,
              scope_id: Number($event) || 0,
            })
          "
          ><el-option
            v-for="row in choices"
            :key="row.id"
            :value="row.id"
            :label="row.label" /></el-select></el-form-item></el-form
    ><el-alert
      v-if="context.error.value"
      :title="context.error.value"
      type="error"
      :closable="false"
      ><el-button link @click="context.load(true)">重试</el-button></el-alert
    >
  </div>
</template>
<style scoped>
.scope-picker {
  min-width: 0;
  width: 100%;
}
.scope-picker :deep(.el-form) {
  display: grid;
  grid-template-columns: 160px minmax(220px, 1fr);
  gap: 16px;
}
.scope-picker :deep(.el-form-item) {
  margin-bottom: 16px;
}
.scope-picker :deep(.el-select) {
  width: 100%;
}
@media (max-width: 767px) {
  .scope-picker :deep(.el-form) {
    grid-template-columns: 1fr;
    gap: 0;
  }
}
</style>
