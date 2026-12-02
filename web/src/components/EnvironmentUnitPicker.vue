<script setup lang="ts">
defineProps<{
  id: string
  value?: number
  units: { value: number; label: string }[]
  loading?: boolean
  placeholder: string
}>()
const emit = defineEmits<{ change: [value?: number] }>()
</script>

<template>
  <div class="unit-picker">
    <label :for="id">部署单元名称</label>
    <el-select :id="id" :model-value="value" :placeholder="placeholder" :loading="loading"
      clearable filterable @update:model-value="emit('change', typeof $event === 'number' ? $event : undefined)">
      <el-option v-for="unit in units" :key="unit.value" :value="unit.value" :label="unit.label" />
    </el-select>
  </div>
</template>
