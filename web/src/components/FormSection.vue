<script setup lang="ts">
defineProps<{ title: string; description?: string }>()
</script>
<template>
  <section class="form-section">
    <header class="form-section-heading">
      <div class="panel-heading">
        <h3 class="section-title">{{ title }}</h3>
        <div v-if="$slots.actions" class="action-group"><slot name="actions" /></div>
      </div>
      <p v-if="description" class="section-hint">{{ description }}</p>
    </header>
    <slot />
  </section>
</template>
<style scoped>
.panel-heading { margin: 0; }
</style>
