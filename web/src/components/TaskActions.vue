<script setup lang="ts">
withDefaults(defineProps<{ busy?: boolean; confirmText?: string; cancelText?: string; disabled?: boolean }>(), { cancelText: '取消' })
defineEmits<{ cancel: []; submit: [] }>()
</script>
<template>
  <footer class="task-actions">
    <div v-if="$slots.default" class="action-group"><slot /></div>
    <div class="action-group task-submit">
      <el-button :disabled="busy" @click="$emit('cancel')">{{ cancelText }}</el-button
      ><el-button v-if="confirmText" type="primary" :loading="busy" :disabled="disabled" @click="$emit('submit')">{{
        confirmText
      }}</el-button>
    </div>
  </footer>
</template>
<style scoped>
.task-actions {
  position: sticky;
  bottom: 0;
  z-index: 3;
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 12px;
  flex-wrap: wrap;
  padding: 14px var(--hi-panel-x);
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius);
  box-shadow: var(--hi-shadow);
}
.task-submit { margin-left: auto; }
.settings-form > .task-actions {
  padding-inline: 0;
  padding-bottom: 0;
  border: 0;
  border-top: 1px solid var(--hi-border-light);
  border-radius: 0;
  box-shadow: none;
}
</style>
