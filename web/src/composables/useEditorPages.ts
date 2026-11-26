import { computed, nextTick, onMounted, onScopeDispose, provide, shallowRef, type InjectionKey, type Ref } from 'vue'
import { useRoute, useRouter, type RouteLocationNormalizedLoaded } from 'vue-router'

interface EditorPage {
  id: symbol
  canLeave: () => Promise<boolean>
  dismiss: () => void
}
interface PageEntry extends EditorPage {
  trigger: HTMLElement | null
  scroll: number
}
const editHash = '#edit'
export const editorReturnLabel: InjectionKey<Readonly<Ref<string>>> = Symbol('editor-return-label')

function hasPageEditors(route: Pick<RouteLocationNormalizedLoaded, 'path' | 'query'>) {
  return /^\/environments(?:\/|$)/.test(route.path)
    || ['/connections', '/templates'].includes(route.path)
}

export function provideEditorPages(content: Readonly<Ref<HTMLElement | null>>) {
  const route = useRoute(), router = useRouter()
  const target = shallowRef<HTMLElement | null>(null)
  const pages = shallowRef<PageEntry[]>([])
  const active = computed(() => pages.value.at(-1)?.id)
  const enabled = computed(() => hasPageEditors(route))
  let origin = ''
  let returning = false
  let restore: PageEntry | undefined

  function markLocation() {
    if (route.hash !== editHash && !returning) {
      void router.push({ path: route.path, query: route.query, hash: editHash })
    }
  }
  function show(page: EditorPage) {
    const trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null
    if (!pages.value.length) origin = route.fullPath
    pages.value = [...pages.value, { ...page, trigger, scroll: content.value?.scrollTop ?? 0 }]
    markLocation()
    void nextTick(() => { if (content.value) content.value.scrollTop = 0 })
  }
  function restorePosition(entry?: PageEntry) {
    void nextTick(() => {
      if (!entry || !content.value) return
      content.value.scrollTop = entry.scroll
      if (entry.trigger?.isConnected) entry.trigger.focus({ preventScroll: true })
    })
  }
  function hide(id: symbol) {
    const entry = pages.value.find((page) => page.id === id)
    if (!entry) return
    pages.value = pages.value.filter((page) => page !== entry)
    if (pages.value.length || route.hash !== editHash) { restorePosition(entry); return }
    restore = entry
    returning = true
    if (router.options.history.state.back === origin) router.back()
    else void router.replace(origin)
  }

  const unguard = router.beforeEach(async (to, from) => {
    // A reloaded or historical edit URL has no live draft. Show its owning list.
    if (to.hash === editHash && hasPageEditors(to) && !pages.value.length) return { path: to.path, query: to.query, replace: true }
    if (from.hash === editHash && to.fullPath !== from.fullPath && !returning) {
      for (const page of [...pages.value].reverse()) if (!await page.canLeave()) return false
    }
  })
  const unlisten = router.afterEach((to, from, failure) => {
    if (failure || from.hash !== editHash || to.fullPath === from.fullPath) return
    if (returning) {
      returning = false
      if (pages.value.length) { origin = to.fullPath; markLocation() }
      else restorePosition(restore)
      restore = undefined
    } else {
      const entries = pages.value
      pages.value = []
      for (const page of entries) page.dismiss()
      if (to.fullPath === origin) restorePosition(entries[0])
    }
  })
  onMounted(() => {
    if (route.hash === editHash && enabled.value && !pages.value.length) void router.replace({ path: route.path, query: route.query })
  })
  onScopeDispose(() => { unguard(); unlisten() })
  const context = { target, active, enabled, show, hide }
  provide(editorPagesKey, context)
  return context
}
export const editorPagesKey: InjectionKey<ReturnType<typeof provideEditorPages>> = Symbol('editor-pages')
