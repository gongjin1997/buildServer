<script lang="ts">
import type { InjectionKey, ShallowRef } from 'vue'

export const pageHeaderTargetKey: InjectionKey<Readonly<ShallowRef<HTMLElement | null>>> =
  Symbol('page-refresh')
export const pageTitleKey: InjectionKey<(title: string, objectHeading: boolean) => () => void> =
  Symbol('page-title')
</script>

<script setup lang="ts">
import { Refresh } from '@element-plus/icons-vue'
import { inject, ref, shallowRef, watchEffect } from 'vue'

const props = defineProps<{
  title: string
  compact?: boolean
  objectHeading?: boolean
  refresh?: () => unknown | Promise<unknown>
  refreshing?: boolean
}>()
const target = inject(pageHeaderTargetKey, shallowRef(null))
const publishTitle = inject(pageTitleKey, undefined)
const running = ref(false)
watchEffect((dispose) => {
  if (publishTitle && !props.compact) dispose(publishTitle(props.title, !!props.objectHeading))
})
async function runRefresh() {
  if (running.value || props.refreshing || !props.refresh) return
  running.value = true
  try {
    await props.refresh()
  } catch {
    // The business panel displays request errors.
  } finally {
    running.value = false
  }
}
</script>

<template>
  <Teleport v-if="target && refresh" :to="target">
    <el-tooltip content="刷新当前页面" placement="bottom">
      <el-button
        text
        circle
        aria-label="刷新当前页面"
        :loading="refreshing || running"
        :icon="Refresh"
        @click="runRefresh"
      />
    </el-tooltip>
  </Teleport>
</template>
