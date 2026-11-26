<script setup lang="ts">
import type { WorkloadObjectCondition } from '@/api/generated'
defineProps<{ items?: WorkloadObjectCondition[] }>()
</script>

<template>
  <details v-if="items?.length" class="object-conditions">
    <summary>对象生成条件</summary>
    <dl>
      <div v-for="item in items" :key="item.kind + '/' + (item.name || '')">
        <dt>{{ item.kind === 'HorizontalPodAutoscaler' ? 'HPA' : item.kind }}</dt>
        <dd><strong>{{ item.enabled ? '已生成' : '未生成' }}</strong> · {{ item.source }}<code v-if="item.name">{{ item.name }}</code></dd>
      </div>
    </dl>
  </details>
</template>

<style scoped>
.object-conditions { min-width: 0; }
.object-conditions summary { width: fit-content; cursor: pointer; font-weight: 600; }
.object-conditions dl { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 185px), 1fr)); gap: 8px 18px; margin: 8px 0 0; padding: 12px 14px; background: var(--hi-bg-soft); }
.object-conditions dt { font-weight: 600; }
.object-conditions dd { margin: 2px 0 0; color: var(--hi-text-2); overflow-wrap: anywhere; }
.object-conditions dd strong { font-weight: 500; }
.object-conditions code { display: block; }
</style>
