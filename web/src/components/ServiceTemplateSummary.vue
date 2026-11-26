<script setup lang="ts">
import type { RouteLocationRaw } from 'vue-router'
import type { ServiceTemplateSummary } from '@/composables/useServiceTemplate'
defineProps<{
  summary?: ServiceTemplateSummary
  link: RouteLocationRaw; error: string; loading: boolean
}>()
defineEmits<{ retry: [] }>()
</script>

<template>
  <section class="wizard-template" :class="{ 'has-template': summary }" aria-label="部署模板" :aria-busy="loading">
    <div v-if="summary" class="template-info">
      <div class="template-heading"><strong>{{ summary.name }}</strong><span>v{{ summary.version }}</span><small>{{ summary.source }}</small></div>
      <RouterLink :to="link">查看模板</RouterLink>
      <ul v-if="summary.objects.length" aria-label="模板对象"><li v-for="(object, index) in summary.objects" :key="index">{{ object }}</li></ul>
    </div>
    <div v-else-if="error" class="template-error" role="alert">{{ error }} <el-button link type="primary" @click="$emit('retry')">重新加载模板</el-button></div>
    <span v-else class="muted">{{ loading ? '正在读取部署模板…' : '选择环境后显示部署模板' }}</span>
  </section>
</template>

<style scoped>
.wizard-template { border: 1px solid var(--hi-border); border-radius: 8px; padding: 16px 18px; min-width: 0; }
.wizard-template.has-template { border-color: var(--el-color-primary); }
.template-info { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: start; gap: 12px; }
.template-heading, ul { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 9px; }
.template-heading strong { font-size: 15px; overflow-wrap: anywhere; }
.template-heading span, .template-heading small { color: var(--hi-text-2); font-size: 12px; }
ul { grid-column: 1 / -1; list-style: none; padding: 0; margin: 0; }
li { border: 1px solid var(--el-color-primary-light-5); color: var(--el-color-primary-dark-2); font-size: 12px; padding: 1px 7px; border-radius: 3px; overflow-wrap: anywhere; }
.template-error { color: var(--el-color-danger); }
</style>
