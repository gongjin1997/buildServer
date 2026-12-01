<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter } from 'vue-router'
import { Close, Collection, Folder, Grid, Monitor, Search } from '@element-plus/icons-vue'
import type { InputInstance } from 'element-plus'
import { api } from '@/api/http'
import type { WorkspaceSearchItem, WorkspaceSearchResult } from '@/api/generated'

const props = defineProps<{ includeEnvironments?: boolean }>()
const searchLabel = computed(() => props.includeEnvironments ? '搜索项目、应用、环境或服务' : '搜索项目、应用或服务')
const route = useRoute()
const router = useRouter()
const labels = { project: '项目', app: '应用', environment: '环境', service: '服务' }
const icons = { project: Folder, app: Grid, environment: Collection, service: Monitor }
const listId = useId()
const host = ref<HTMLElement>()
const input = ref<InputInstance>()
const trigger = ref<HTMLButtonElement>()
const query = ref('')
const engaged = ref(false)
const searchTerm = computed(() => engaged.value ? query.value.trim() : '')
const results = ref<WorkspaceSearchItem[]>([])
const active = ref(-1)
const pending = ref(false)
const error = ref('')

watch(searchTerm, (term, _, cleanup) => {
  results.value = []
  active.value = -1
  error.value = ''
  pending.value = !!term
  if (!term) return
  const controller = new AbortController()
  const timer = window.setTimeout(async () => {
    try {
      const data = await api.get<WorkspaceSearchResult>('/api/workspace/search', { q: term }, controller.signal)
      if (!controller.signal.aborted) {
        results.value = data.items
        active.value = data.items.length ? 0 : -1
      }
    } catch (cause) {
      if (!controller.signal.aborted) error.value = cause instanceof Error ? cause.message : String(cause)
    } finally {
      if (!controller.signal.aborted) pending.value = false
    }
  }, 220)
  cleanup(() => {
    clearTimeout(timer)
    controller.abort()
  })
}, { flush: 'sync' })

function reset() {
  engaged.value = false
  query.value = ''
}
async function focusSearch() {
  engaged.value = true
  await nextTick()
  input.value?.focus()
  input.value?.select()
}
watch(() => route.fullPath, reset)
function context(row: WorkspaceSearchItem) {
  return [row.code, row.project_name, row.environment_name, row.namespace_name].filter(Boolean).join(' · ') || '#' + row.id
}
async function choose(row?: WorkspaceSearchItem) {
  if (!row) return
  const target = row.kind === 'project' || row.kind === 'app'
    ? { path: '/products', query: {
        project_id: row.kind === 'project' ? row.id : row.project_id,
        app_id: row.kind === 'app' ? row.id : undefined,
      } }
    : (row.kind === 'environment' ? '/environments/' : '/services/') + row.id
  engaged.value = false
  const failure = await router.push(target)
  if (!failure || isNavigationFailure(failure, NavigationFailureType.duplicated)) {
    reset()
    await nextTick()
    document.getElementById('main')?.focus({ preventScroll: true })
  }
}
function keys(event: Event) {
  if (!(event instanceof KeyboardEvent)) return
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'Escape' && (searchTerm.value || engaged.value && trigger.value?.offsetWidth)) {
    event.preventDefault()
    event.stopPropagation()
    engaged.value = false
    if (trigger.value?.offsetWidth) trigger.value.focus()
  } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    engaged.value = true
    const count = results.value.length
    if (!count) return
    active.value = (active.value + (event.key === 'ArrowDown' ? 1 : -1) + count) % count
    void nextTick(() => document.getElementById(listId + '-' + active.value)?.scrollIntoView({ block: 'nearest' }))
  } else if (event.key === 'Enter' && searchTerm.value) {
    event.preventDefault()
    void choose(results.value[active.value])
  }
}
function shortcut(event: KeyboardEvent) {
  if (event.key !== '/' || event.isComposing || event.repeat || event.altKey || event.ctrlKey || event.metaKey) return
  if (event.target instanceof Element &&
      event.target.closest('input,textarea,select,[contenteditable]:not([contenteditable=false]),[role=combobox],[role=textbox]')) return
  if ([...document.querySelectorAll('[aria-modal=true]')].some(el => el.getClientRects().length)) return
  event.preventDefault()
  void focusSearch()
}
function outside(event: PointerEvent) {
  if (!event.composedPath().includes(host.value!)) engaged.value = false
}
function blur(event: FocusEvent) {
  if (!(event.relatedTarget instanceof Node) || !host.value?.contains(event.relatedTarget)) engaged.value = false
}
onMounted(() => {
  window.addEventListener('keydown', shortcut)
  document.addEventListener('pointerdown', outside)
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', shortcut)
  document.removeEventListener('pointerdown', outside)
})
</script>

<template>
  <div ref="host" class="workspace-search" :class="{ 'is-open': engaged }" role="search" aria-label="全局搜索" @focusout="blur">
    <button ref="trigger" type="button" class="search-trigger" :aria-expanded="engaged" :aria-controls="listId + '-panel'"
      :aria-label="engaged ? '收起全局搜索' : '打开全局搜索'" @click="engaged ? reset() : focusSearch()">
      <el-icon><component :is="engaged ? Close : Search" /></el-icon>
    </button>
    <div :id="listId + '-panel'" class="workspace-search-panel">
      <el-input ref="input" v-model="query" container-role="combobox" :prefix-icon="Search" clearable
        :placeholder="searchLabel" :aria-label="searchLabel"
        aria-autocomplete="list" aria-haspopup="listbox" :aria-expanded="!!searchTerm" :aria-controls="listId"
        :aria-activedescendant="active >= 0 ? listId + '-' + active : undefined" autocomplete="off"
        @focus="engaged = true" @click="engaged = true" @input="engaged = true" @keydown="keys">
        <template #suffix><kbd v-if="!query" aria-hidden="true">/</kbd></template>
      </el-input>
      <div v-show="searchTerm" class="search-suggestions">
        <p v-if="pending" role="status">搜索中…</p>
        <p v-else-if="error" role="alert">{{ error }}</p>
        <p v-else-if="!results.length" role="status">没有匹配的业务对象</p>
        <ul :id="listId" role="listbox" aria-label="搜索结果" :aria-busy="pending">
          <li v-for="(row, index) in results" :id="listId + '-' + index" :key="row.kind + ':' + row.id"
            role="option" :aria-selected="active === index" @pointermove="active = index"
            @mousedown.prevent @click="choose(row)">
            <el-icon><component :is="icons[row.kind]" /></el-icon>
            <span class="result-name"><b>{{ row.name }}<template v-if="row.display_name">（{{ row.display_name }}）</template></b><small>{{ context(row) }}</small></span>
            <span class="result-kind">{{ labels[row.kind] }}</span>
          </li>
        </ul>
      </div>
    </div>
  </div>
</template>

<style scoped>
.workspace-search {
  position: relative;
  min-width: 0;
}
.search-trigger { display: none; }
.workspace-search :deep(.el-input__wrapper) {
  background: var(--hi-bg-soft);
  box-shadow: inset 0 0 0 1px var(--hi-border-light);
}
.workspace-search :deep(.el-input__wrapper:hover) { box-shadow: inset 0 0 0 1px var(--hi-border); }
.workspace-search :deep(.el-input__wrapper.is-focus) {
  background: var(--hi-bg-card);
  box-shadow: inset 0 0 0 1px var(--el-color-primary);
}
kbd {
  padding: 0 5px;
  border: 1px solid var(--hi-border);
  border-radius: 4px;
  font: 12px/18px var(--hi-font-mono);
  color: var(--hi-text-3);
}
.search-suggestions {
  position: absolute;
  z-index: 20;
  inset: calc(100% + 6px) 0 auto auto;
  width: max(100%, min(380px, 85vw));
  padding: 5px;
  background: var(--hi-bg-card);
  border: 1px solid var(--hi-border);
  border-radius: var(--hi-radius);
  box-shadow: var(--el-box-shadow-light);
}
.search-suggestions p { padding: 10px; margin: 0; font-size: var(--hi-type-label); color: var(--hi-text-2); }
.search-suggestions ul {
  max-height: min(46dvh, 400px);
  overflow: auto;
  overscroll-behavior: contain;
  list-style: none;
  margin: 0;
  padding: 0;
}
.search-suggestions li {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 10px;
  min-height: 44px;
  border-radius: var(--hi-radius-sm);
  cursor: pointer;
  color: var(--hi-text-2);
}
.search-suggestions li[aria-selected=true] { background: var(--hi-sider-active-bg); color: var(--el-color-primary); }
.result-name { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.result-name b, .result-name small { display: block; }
.result-name b { font-weight: 500; }
.result-name small, .result-kind { font-size: var(--hi-type-caption); color: var(--hi-text-3); }
@media (max-width: 767px) {
  .workspace-search { position: static; }
  .search-trigger {
    display: grid; place-items: center; width: 44px; height: 44px;
    padding: 0; border: 0; background: transparent; color: var(--hi-text-2); font-size: 18px;
  }
  .workspace-search-panel { display: none; }
  .is-open .workspace-search-panel {
    display: block; position: absolute; inset: 100% 8px auto; padding: 8px;
    border: 1px solid var(--hi-border); border-radius: var(--hi-radius); background: var(--hi-bg-card);
    box-shadow: var(--el-box-shadow-light);
  }
  .search-suggestions { position: static; width: 100%; margin-top: 4px; padding: 0; border: 0; box-shadow: none; }
  kbd { display: none; }
}
</style>
