<script setup lang="ts">
import { computed } from 'vue'
import type { LegacyFields } from '@/api/legacy'
const props = defineProps<{ items: LegacyFields[]; selections: LegacyFields; editable: boolean; canCheck?: boolean; onlyKey?: string }>()
const visibleItems = computed(() => props.onlyKey ? props.items.filter(row => row.key === props.onlyKey) : props.items)
const emit = defineEmits<{ 'update:selections': [LegacyFields]; check: [string] }>()
function select(row: LegacyFields, value?: number) {
  const next = { ...props.selections }
  if (value) next[row.key] = value
  else delete next[row.key]
  if (row.type === 'cluster' && next.namespace) {
    const ns = props.items
      .find((i) => i.key === 'namespace')
      ?.options.find((n: LegacyFields) => n.id === next.namespace)
    if (value && ns?.cluster_id !== value) delete next.namespace
  }
  emit('update:selections', next)
}
function options(row: LegacyFields) {
  return row.options.filter(
    (r: LegacyFields) =>
      row.type !== 'namespace' || !props.selections.cluster || r.cluster_id === props.selections.cluster,
  )
}
</script>
<template>
  <p v-if="!visibleItems.length" class="muted">暂无资源要求</p>
  <ul v-else class="requirements" :class="{ single: !!onlyKey }">
    <li v-for="row in visibleItems" :key="row.key">
      <div class="requirement-label">
        <b :title="row.hint">{{ row.label }}</b
        ><small v-if="row.required" class="requirement-required">必需</small><small v-if="row.pinned_version && row.type !== 'swr' && row.type !== 'cluster'">固定版本 {{row.pinned_version}}{{row.version_available?' · 有新版本':''}}</small>
        <span v-if="row.key === 'namespace'" class="namespace-hint">单选一个作为检测目标，不影响已关联的其他命名空间。</span>
      </div>
      <div class="requirement-target">
        <el-select
          v-if="editable && row.type !== 'image_secret' && row.status !== 'unsupported'"
          :model-value="options(row).some((r: LegacyFields) => r.id === selections[row.key]) ? selections[row.key] : undefined"
          :aria-label="'选择' + row.label"
          :placeholder="options(row).length ? '选择已有资源' : '暂无可选资源'"
          clearable
          filterable
          @update:model-value="select(row, $event)"
        >
          <el-option
            v-for="r in options(row)"
            :key="r.id"
            :value="r.id"
            :label="r.cluster_name ? r.cluster_name + ' / ' + r.name : r.name"
          /> </el-select
        ><span v-else>{{ row.target?.name || '—' }}</span>
      </div>
      <span class="requirement-state">{{
        selections[row.key] && selections[row.key] !== row.selected_id ? '待保存所选资源' : row.reason
      }}</span>
      <div v-if="canCheck" class="requirement-check">
        <small>{{ row.check?.message || '未检测' }}</small
        ><el-button v-if="row.target?.id" link type="primary" @click="emit('check', row.key)">检测</el-button>
      </div>
    </li>
  </ul>
</template>
<style scoped>
.namespace-hint { flex-basis: 100%; color: var(--hi-text-2); font-size: 12px; line-height: 1.5; }
.requirements {
  list-style: none;
  padding: 0;
  margin: 0;
}
.requirements li {
  display: grid;
  grid-template-columns: minmax(120px, 0.9fr) minmax(148px, 1fr) minmax(150px, 1fr);
  align-items: center;
  gap: 10px 18px;
  border-top: 1px solid var(--hi-border-light);
  padding: 12px 0;
}
.requirements li:has(.requirement-check) {
  grid-template-columns: minmax(115px, 0.9fr) minmax(130px, 1fr) minmax(115px, 1fr) minmax(100px, 0.7fr);
}
.requirement-label,
.requirement-check {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-wrap: wrap;
}
.requirement-label b {
  font-size: 14px;
}
.requirement-label small {
  font-size: 10px;
  background: var(--hi-bg-soft);
  padding: 2px 6px;
  border-radius: 4px;
}
.requirement-state,
.requirement-check,
.requirement-target,
.requirement-label small {
  font-size: 12px;
  color: var(--hi-text-2);
}
.requirement-check small {
  font-size: 12px;
}
.requirements li > * {
  min-width: 0;
  overflow-wrap: anywhere;
}
/* One item inside its own dialog: the title and status are already shown above the choice. */
.requirements.single li { grid-template-columns: minmax(0, 1fr); gap: 6px; padding: 12px 0; }
.requirements.single :is(.requirement-label b, .requirement-required, .requirement-state) { display: none; }
.requirements.single .requirement-label:not(:has(small:not(.requirement-required), .namespace-hint)) { display: none; }
@media (max-width: 850px) {
  .requirements li,
  .requirements li:has(.requirement-check) {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 7px;
  }
  .requirement-target {
    text-align: right;
  }
  .requirement-check {
    justify-content: flex-end;
  }
  .requirement-label b {
    font-size: 13px;
  }
}
</style>
