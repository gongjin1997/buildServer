<script setup lang="ts">
import type { InfrastructureKey, ResourceTypeDefinition } from '@/domain/environmentInfrastructure'
defineProps<{ items: InfrastructureKey[]; definition?: ResourceTypeDefinition }>()
</script>

<template>
  <details v-if="items.length || definition" class="resource-keys">
    <summary>查看配置键</summary>
    <dl v-if="definition">
      <div v-for="(field, key) in definition.attributes" :key="key">
        <dt><code>{{ key }}</code></dt><dd>{{ field.label }}<small v-if="field.required"> · 必填</small></dd>
      </div>
    </dl>
    <ul v-if="items.length"><li v-for="item in items" :key="item.key_name">
      <code>{{ item.key_name }}</code>
      <span>{{ item.description }} · {{ item.source_fields }}</span>
      <small>{{ item.sensitive ? '单元 Secret' : item.output_file === 'application-iac.properties' ? '环境关联写入共享配置，单元绑定供制品引用' : item.output_file }}</small>
    </li></ul>
  </details>
</template>

<style scoped>
.resource-keys { min-width:0; font-weight:400; text-align:left; font-size:var(--hi-type-label); }
.resource-keys summary { display:list-item; cursor:pointer; color:var(--el-color-primary); padding:3px 0; }
.resource-keys dl,.resource-keys ul { margin:6px 0; padding:0; list-style:none; }
.resource-keys dl div { display:flex; flex-wrap:wrap; gap:2px 8px; }
.resource-keys dd { margin:0; }
.resource-keys li { padding:5px 0; display:grid; border-top:1px solid var(--hi-border-light); }
.resource-keys code,.resource-keys span { overflow-wrap:anywhere; }
.resource-keys small,.resource-keys dd { color:var(--hi-text-2); }
</style>
