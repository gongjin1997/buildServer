<script setup lang="ts">
import { computed, inject, onBeforeUnmount, onMounted, onScopeDispose, reactive, ref, watch } from 'vue'
import { ArrowDown, Close } from '@element-plus/icons-vue'
import { environmentIdentityKey } from '@/composables/environmentIdentity'

// Search conditions of a list. Inside the environment workspace (or with `inline`) the conditions sit on one row with
// their labels kept for assistive technology only; when the page passes the condition drafts in `values`, every change
// applies itself after a short pause, so there is no 查询 button, and 清空筛选 appears only while a condition is set.
// `inline` stays undefined unless given: Vue would otherwise read an absent boolean prop as false.
const props = withDefaults(defineProps<{
  label: string
  expandable?: boolean
  appliedAdvanced?: number
  filledAdvanced?: number
  inline?: boolean
  values?: unknown
  active?: number
}>(), { inline: undefined })
const emit = defineEmits<{ submit: []; reset: [] }>()
const expanded = ref(false)
const hiddenConditions = computed(() => props.filledAdvanced ?? props.appliedAdvanced ?? 0)
watch(() => props.appliedAdvanced, count => { if (count) expanded.value = true }, { immediate: true })
const environment = !!inject(environmentIdentityKey, undefined)
const isInline = computed(() => props.inline ?? environment)
const instant = computed(() => props.values !== undefined)
let timer: ReturnType<typeof setTimeout> | undefined
onScopeDispose(() => clearTimeout(timer))
watch(() => JSON.stringify(props.values ?? null), (next, previous) => {
  if (!instant.value || next === previous) return
  clearTimeout(timer)
  timer = setTimeout(() => emit('submit'), 300)
})
function submit() {
  clearTimeout(timer)
  emit('submit')
}
function reset() {
  clearTimeout(timer)
  emit('reset')
}
// How many conditions the page put in, and whether a keyword box leads them: the layout depends on it. It is read
// from the rendered fields and kept on data attributes (Edge/Chrome before 105 lack the :has selector).
const fieldsElement = ref<HTMLElement>()
const shape = reactive({ count: 0, keywordFirst: false })
function readFields() {
  const element = fieldsElement.value
  if (!element) return
  shape.count = element.children.length
  shape.keywordFirst = !!element.firstElementChild?.classList.contains('search-keyword')
}
let fieldsWatch: MutationObserver | undefined
onMounted(() => {
  readFields()
  if (!fieldsElement.value) return
  fieldsWatch = new MutationObserver(readFields)
  fieldsWatch.observe(fieldsElement.value, { childList: true, attributes: true, attributeFilter: ['class'], subtree: false })
})
onBeforeUnmount(() => fieldsWatch?.disconnect())
</script>

<template>
  <form class="search-form" :class="{ 'is-inline': isInline }" role="search" :aria-label="label" @submit.prevent="submit">
    <div class="search-layout" :class="{ 'has-more': expandable }" :data-compact="expandable && !expanded" :data-fields="shape.count"
      :data-keyword-first="shape.keywordFirst || undefined">
      <div ref="fieldsElement" class="search-fields"><slot :expanded="expanded" /></div>
      <div class="search-actions">
        <button v-if="expandable" type="button" class="search-more" :aria-expanded="expanded" @click="expanded = !expanded">
          {{ expanded ? '收起条件' : '更多条件' }}<span v-if="!expanded && hiddenConditions">（{{ hiddenConditions }}）</span>
          <el-icon><ArrowDown /></el-icon>
        </button>
        <template v-if="instant">
          <button v-if="active" type="button" class="search-clear" @click="reset"><el-icon><Close /></el-icon>清空筛选</button>
        </template>
        <template v-else>
          <el-button native-type="button" @click="reset">重置</el-button>
          <el-button type="primary" native-type="submit">查询</el-button>
        </template>
      </div>
    </div>
  </form>
</template>

<style scoped>
.search-form { container: search / inline-size; width: 100%; min-width: 0; }
.search-layout { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: end; gap: 10px 14px; }
.search-fields {
  display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 154px), 1fr));
  align-items: end; gap: 10px 12px; min-width: 0;
}
.search-layout:where([data-fields="2"]) { max-width: 660px; }
.search-layout:where([data-fields="3"]) { max-width: 960px; }
.search-fields > :deep(*) { display: grid; min-width: 0; gap: 5px; color: var(--hi-text-2); font-size: var(--hi-type-label); }
.search-fields :deep(:is(.el-input, .el-select)) { width: 100%; min-width: 0; }
.search-actions { display: flex; align-items: center; justify-content: flex-end; gap: 8px; }
.search-actions .el-button { min-width: 62px; margin: 0; }
.search-more {
  display: inline-flex; align-items: center; gap: 4px; min-height: 32px;
  border: 0; padding: 0 4px; color: var(--el-color-primary); background: transparent; font: inherit; white-space: nowrap;
}
.search-more[aria-expanded=true] .el-icon { transform: rotate(180deg); }
.search-layout:where([data-fields="1"]) {
  grid-template-columns: minmax(150px, 300px) max-content; justify-content: start;
}
.search-layout[data-fields="1"][data-keyword-first] :deep(.keyword-label) {
  position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%);
}
@container search (max-width: 780px) {
  .search-fields { grid-template-columns: repeat(auto-fit, minmax(min(100%, 125px), 1fr)); gap: 10px; }
  .search-actions { gap: 6px; }
  .search-actions .el-button { min-width: 54px; padding-inline: 10px; }
}
@container search (max-width: 470px) {
  .search-layout[data-compact="true"] .search-fields > :deep([data-secondary]:not([data-active="true"])) { display: none; }
  .search-layout { grid-template-columns: minmax(0, 1fr); }
  .search-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .search-fields :deep(.search-keyword) { grid-column: 1/-1; }
  .search-more { margin-right: auto; }
  .search-layout:where([data-fields="1"]) { grid-template-columns: minmax(0, 1fr) auto; gap: 8px; }
  .search-layout[data-fields="1"] > .search-fields { grid-template-columns: minmax(0, 1fr); }
}
@container search (max-width: 455px) {
  .search-layout.has-more { grid-template-columns: minmax(0, 1fr); }
}
@container search (max-width: 280px) {
  .search-layout:where([data-fields="1"]), .search-fields { grid-template-columns: minmax(0, 1fr); }
  .search-actions { flex-wrap: wrap; }
}
/* The table reserves its right edge for business actions. Typical PC filters stay on the same baseline. */
@media (min-width: 768px) {
  @container search (min-width: 390px) {
    .search-layout { grid-template-columns: minmax(0, 1fr) max-content; gap: 10px; }
    .search-layout[data-fields="2"] > .search-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .search-layout[data-fields="3"] > .search-fields { grid-template-columns: repeat(3, minmax(0, 1fr)); }
    /* A leading keyword box holds free text, so it gets more room than the selects beside it. */
    .search-layout[data-fields="2"][data-keyword-first] > .search-fields { grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr); }
    .search-layout[data-fields="3"][data-keyword-first] > .search-fields { grid-template-columns: minmax(0, 1.6fr) repeat(2, minmax(0, 1fr)); }
  }
}
@media (max-width: 767px) {
  .search-actions :is(.el-button, .search-more), .search-fields :deep(:is(.el-input__wrapper, .el-select__wrapper)) { min-height: 44px; }
}
.search-clear {
  display: inline-flex; align-items: center; gap: 4px; min-height: 32px; padding: 0 6px; border: 0; border-radius: var(--hi-radius-sm);
  background: transparent; color: var(--hi-text-2); font: inherit; font-size: var(--hi-type-label); white-space: nowrap; cursor: pointer;
}
.search-clear:hover { background: var(--hi-bg-soft); color: var(--el-color-primary); }
/* One row of conditions: labels stay for assistive technology, placeholders name each condition on screen. */
.search-form.is-inline .search-layout { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; max-width: none; }
.search-form.is-inline .search-fields { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; min-width: 0; }
.search-form.is-inline .search-fields > :deep(*) { position: relative; display: block; width: 168px; }
.search-form.is-inline .search-fields > :deep(.search-keyword) { width: 248px; }
.search-form.is-inline .search-fields > :deep(.unit-picker) { width: 280px; }
.search-form.is-inline .search-fields > :deep(*) > label,
.search-form.is-inline .search-fields > :deep(label) > span:first-child,
.search-form.is-inline .search-fields > :deep(*) > .keyword-label {
  position: absolute; width: 1px; height: 1px; margin: -1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap;
}
.search-form.is-inline .search-actions { gap: 4px; }
@media (max-width: 767px) {
  .search-form.is-inline .search-fields > :deep(*) { width: calc(50% - 4px); }
  .search-form.is-inline .search-fields > :deep(.search-keyword) { width: 100%; }
}
@media (min-width: 768px) {
  @container search (min-width: 250px) and (max-width: 540px) {
    .search-layout[data-fields="2"] {
      grid-template-columns: minmax(0, 1fr) max-content; gap: 8px;
    }
    .search-layout[data-fields="2"] > .search-fields :deep(.search-keyword) { grid-column: auto; }
    .search-layout[data-fields="2"] > .search-fields {
      grid-template-columns: minmax(0, 1.25fr) minmax(0, 1fr); gap: 7px;
    }
    .search-actions { flex-wrap: nowrap; }
    .search-actions .el-button { padding-inline: 9px; min-width: 44px; }
  }
}
</style>
