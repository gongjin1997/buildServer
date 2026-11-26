<script setup lang="ts" generic="Key extends string | number">
import { useTemplateRef, watchPostEffect, type Component } from 'vue'
const props = defineProps<{
  label: string
  items: ReadonlyArray<{ key: Key; title: string; icon?: Component }>
  selected: Key
  disabled?: boolean
}>()
defineEmits<{ select: [key: Key] }>()
const tabs = useTemplateRef<HTMLElement>('tabs')
watchPostEffect(() => {
  const nav = tabs.value
  if (props.selected == null || !nav) return
  const tab = nav.querySelector<HTMLElement>('[aria-current="true"]')
  if (!tab) return
  if (tab.offsetLeft < nav.scrollLeft) nav.scrollLeft = tab.offsetLeft
  else if (tab.offsetLeft + tab.offsetWidth > nav.scrollLeft + nav.clientWidth) {
    nav.scrollLeft = tab.offsetLeft + tab.offsetWidth - nav.clientWidth
  }
})
</script>
<template>
  <nav ref="tabs" class="section-menu" :aria-label="label">
    <button v-for="item in items" :key="item.key" type="button"
      :aria-current="selected === item.key" :disabled="disabled" @click="$emit('select', item.key)">
      <el-icon v-if="item.icon" aria-hidden="true"><component :is="item.icon" /></el-icon>
      {{ item.title }}
    </button>
  </nav>
</template>
