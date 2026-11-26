<script setup lang="ts">
import { MoreFilled } from '@element-plus/icons-vue'
defineProps<{ label: string }>()
</script>
<template>
  <el-dropdown trigger="click" placement="bottom-end">
    <el-button text class="row-menu-button" :aria-label="label" :icon="MoreFilled" />
    <template #dropdown><el-dropdown-menu><slot /></el-dropdown-menu></template>
  </el-dropdown>
</template>
<style scoped>
.row-menu-button { width: 32px; min-height: 32px; padding: 0; }
@media (max-width: 767px) { .row-menu-button { width: 44px; min-height: 44px; } }
</style>
