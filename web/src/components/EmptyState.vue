<script setup lang="ts">
defineProps<{ title: string }>()
</script>
<template>
  <el-empty class="empty-state" :description="title" :image-size="64"><slot /></el-empty>
</template>
