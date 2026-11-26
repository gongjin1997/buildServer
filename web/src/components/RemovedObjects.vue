<script setup lang="ts">
defineProps<{ objects?: string[]; pending?: boolean }>()
</script>

<template>
  <el-alert v-if="objects?.length" type="warning" :title="pending ? '本次发布将删除以下 Kubernetes 对象' : '发布计划中的删除对象'"
    :closable="false" show-icon>
    <ul class="removed-objects"><li v-for="object in objects" :key="object"><code>{{ object }}</code></li></ul>
  </el-alert>
</template>

<style scoped>
.removed-objects { margin: 4px 0 0; padding-inline-start: 20px; overflow-wrap: anywhere; }
</style>
