import { nextTick, onScopeDispose, watch, type Ref } from 'vue'
import { useRoute } from 'vue-router'

// The workspace scrolls in main. Restore after asynchronous results give it enough height.
export function useContentScroll(content: Readonly<Ref<HTMLElement | null>>) {
  const route = useRoute()
  const positions = new Map<string, number>()
  watch(
    () => route.fullPath,
    (path, previous, cleanup) => {
      const main = content.value
      if (!main) return
      positions.delete(previous)
      positions.set(previous, main.scrollTop)
      if (positions.size > 80) positions.delete(positions.keys().next().value!)
      const top = positions.get(path) ?? 0
      let active = true
      let observer: ResizeObserver | undefined
      let timeout: ReturnType<typeof setTimeout> | undefined
      const stop = () => {
        active = false
        clearTimeout(timeout)
        observer?.disconnect()
        for (const event of ['pointerdown', 'wheel', 'keydown']) main.removeEventListener(event, stop)
      }
      const restore = () => {
        if (!active) return
        main.scrollTop = top
        if (Math.abs(main.scrollTop - top) < 1) stop()
      }
      cleanup(stop)
      void nextTick(() => {
        if (!active) return
        restore()
        if (!active || !main.firstElementChild) return
        for (const event of ['pointerdown', 'wheel', 'keydown'])
          main.addEventListener(event, stop, { passive: true })
        observer = new ResizeObserver(restore)
        observer.observe(main.firstElementChild)
        timeout = setTimeout(stop, 1500)
      })
    },
  )
  onScopeDispose(() => positions.clear())
}
