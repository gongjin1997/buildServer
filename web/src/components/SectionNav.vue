<script setup lang="ts" generic="Key extends string | number">
import { useTemplateRef, watchPostEffect, type Component } from 'vue'
const props = defineProps<{
  label: string
  items: ReadonlyArray<{ key: Key; title: string; icon?: Component }>
  selected: Key
  disabled?: boolean
}>()
const emit = defineEmits<{ select: [key: Key] }>()
const tabs = useTemplateRef<HTMLElement>('tabs')
watchPostEffect(() => {
  const nav = tabs.value
  if (props.selected == null || !nav) return
  const tab = nav.querySelector<HTMLElement>('[aria-current="page"]')
  if (!tab) return
  if (tab.offsetLeft < nav.scrollLeft) nav.scrollLeft = tab.offsetLeft
  else if (tab.offsetLeft + tab.offsetWidth > nav.scrollLeft + nav.clientWidth) {
    nav.scrollLeft = tab.offsetLeft + tab.offsetWidth - nav.clientWidth
  }
})
function move(index: number, delta: number) {
  if (props.disabled || !props.items.length) return
  const next = (index + delta + props.items.length) % props.items.length
  const item = props.items[next]
  if (!item) return
  emit('select', item.key)
  tabs.value?.querySelectorAll<HTMLButtonElement>('button')[next]?.focus()
}
function jump(index: number) {
  if (props.disabled || !props.items[index]) return
  emit('select', props.items[index]!.key)
  tabs.value?.querySelectorAll<HTMLButtonElement>('button')[index]?.focus()
}
</script>
<template>
  <nav ref="tabs" class="section-menu" :aria-label="label">
    <button v-for="(item, index) in items" :key="item.key" type="button"
      :aria-current="selected === item.key ? 'page' : undefined" :disabled="disabled"
      @click="$emit('select', item.key)"
      @keydown.left.prevent="move(index, -1)"
      @keydown.right.prevent="move(index, 1)"
      @keydown.home.prevent="jump(0)"
      @keydown.end.prevent="jump(items.length - 1)">
      <el-icon v-if="item.icon" aria-hidden="true"><component :is="item.icon" /></el-icon>
      {{ item.title }}
    </button>
  </nav>
</template>
