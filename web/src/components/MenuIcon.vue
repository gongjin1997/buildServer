<script setup lang="ts">
import iconSet from '@/domain/icons.json'
defineProps<{ name: keyof typeof iconSet.icons }>()
</script>
<template>
  <!-- All paths come from the bundled Lucide icon set. -->
  <svg class="menu-icon" viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false"
    v-html="iconSet.icons[name].body" />
</template>
<style scoped>
.menu-icon { display: block; flex: none; }
</style>
