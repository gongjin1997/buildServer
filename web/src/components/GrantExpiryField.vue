<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { formatValue } from '@/domain/format'

// Expiry for a grant: long-term, a preset period from now, or a chosen date (end of that day).
const props = defineProps<{ disabled?: boolean; current?: string | null }>()
const expires = defineModel<string | null>({ required: true })
type Choice = 'forever' | '30' | '90' | '180' | 'date'
// Start from the current value: long-term, its future date, or 90 days when it has already lapsed.
const initial = expires.value
const future = !!initial && new Date(initial).getTime() > Date.now()
const choice = ref<Choice>(!initial ? 'forever' : future ? 'date' : '90')
const date = ref<Date | undefined>(future ? new Date(initial!) : undefined)
const sameDay = (a: Date, b: Date) => a.toDateString() === b.toDateString()
const presets: { value: Choice; label: string }[] = [
  { value: 'forever', label: '长期' }, { value: '30', label: '30 天' }, { value: '90', label: '90 天' }, { value: '180', label: '180 天' }, { value: 'date', label: '指定日期' },
]
watch([choice, date], () => {
  if (choice.value === 'forever') expires.value = null
  else if (choice.value === 'date') {
    if (!date.value) expires.value = ''
    else if (future && sameDay(date.value, new Date(initial!))) expires.value = initial
    else {
      const end = new Date(date.value)
      end.setHours(23, 59, 59, 0)
      expires.value = end.toISOString()
    }
  } else expires.value = new Date(Date.now() + Number(choice.value) * 86400000).toISOString()
}, { immediate: true })
const disabledDate = (day: Date) => day.getTime() < new Date().setHours(0, 0, 0, 0)
const summary = computed(() => {
  if (expires.value === null) return '授权长期有效，直到被撤销'
  if (!expires.value) return '请选择到期日期'
  return `将于 ${formatValue('expires_at', expires.value)} 到期`
})
</script>

<template>
  <div class="grant-expiry has-field-help">
    <el-radio-group v-model="choice" :disabled="disabled" aria-label="有效期">
      <el-radio-button v-for="preset in presets" :key="preset.value" :value="preset.value">{{ preset.label }}</el-radio-button>
    </el-radio-group>
    <el-date-picker v-if="choice === 'date'" v-model="date" type="date" :disabled="disabled" :disabled-date="disabledDate"
      placeholder="选择到期日期" aria-label="到期日期" />
    <p class="field-help">{{ summary }}<template v-if="props.current !== undefined">（当前：{{ props.current ? formatValue('expires_at', props.current) : '长期有效' }}）</template></p>
  </div>
</template>

<style scoped>
.grant-expiry { display: grid; gap: 8px; width: 100%; }
.grant-expiry .el-date-editor { width: 220px; }
.grant-expiry .field-help { margin: 0; }
</style>
