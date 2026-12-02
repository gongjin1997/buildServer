<script setup lang="ts">
import { secretRow, valueLabel, type SystemConfigRow, type SystemConfigView } from '@/domain/systemConfig'

// How a configuration value reads in the list: the value, a mask for secrets, or the preset on offer.
defineProps<{ row: SystemConfigRow; view: SystemConfigView; canRevealSecret: boolean; revealed?: string; revealing: boolean }>()
const emit = defineEmits<{ reveal: [] }>()
</script>

<template>
  <template v-if="secretRow(row) && revealed !== undefined">
    <code class="mono">{{ revealed || '（空字符串）' }}</code>
  </template>
  <template v-else-if="!row.has_value && view !== 'sensitive' && !secretRow(row)">
    <span class="empty-dash">—</span>
    <small v-if="row.preset_value" class="preset-hint" :title="row.preset_value">预置值 {{ row.preset_value }}</small>
  </template>
  <template v-else>
    <span v-if="view === 'sensitive' && row.has_value" class="secret-mask" aria-hidden="true">••••••••</span>{{ valueLabel(view, row) }}
  </template>
  <el-button
    v-if="secretRow(row) && row.has_value && canRevealSecret"
    link
    type="primary"
    class="reveal-secret-btn"
    :loading="revealing"
    @click="emit('reveal')"
  >{{ revealed !== undefined ? '隐藏' : '查看明文' }}</el-button>
</template>

<style scoped>
.secret-mask { margin-inline-end: 6px; letter-spacing: .05em; }
.preset-hint { display: block; overflow: hidden; color: var(--hi-text-3); font-size: var(--hi-type-caption); line-height: 18px; text-overflow: ellipsis; white-space: nowrap; }
.reveal-secret-btn { margin-inline-start: 8px; }
</style>
