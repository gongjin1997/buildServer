<script setup lang="ts">
defineProps<{
  busy?: boolean
  closing?: boolean
  canSave: boolean
  confirmDisabled?: boolean
  confirmText: string
  confirmType?: 'primary' | 'danger' | 'warning' | 'success'
  cancelText?: string
}>()
defineEmits<{ close: []; save: [] }>()
</script>
<template>
  <div class="editor-footer">
    <div v-if="$slots.default" class="editor-footer-leading"><slot /></div>
    <div class="editor-footer-actions">
      <el-button :disabled="busy || closing" @click="$emit('close')">{{ cancelText || (canSave ? '取消' : '关闭') }}</el-button>
      <el-button v-if="canSave" :type="confirmType || 'primary'" :loading="busy" :disabled="confirmDisabled" @click="!busy && !confirmDisabled && $emit('save')">{{ confirmText }}</el-button>
    </div>
  </div>
</template>
