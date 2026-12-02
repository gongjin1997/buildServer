import { onBeforeUnmount, onMounted, ref, shallowRef, watchPostEffect, type Ref } from 'vue'

/** Narrow screens show the rows as cards. */
export function useNarrowScreen(query = '(max-width: 767px)') {
  const media = window.matchMedia(query)
  const narrow = ref(media.matches)
  const update = () => { narrow.value = media.matches }
  onMounted(() => media.addEventListener('change', update))
  onBeforeUnmount(() => media.removeEventListener('change', update))
  return narrow
}

/**
 * In the environment workspace the list scrolls inside its own frame, so the table header, the pager and the
 * step navigation stay in view while the filters wrap. Elsewhere the page scrolls and the height stays unset.
 */
export function useSheetHeight(panel: Ref<HTMLElement | undefined>, results: Ref<HTMLElement | undefined>, enabled: () => boolean) {
  const height = ref<number>()
  watchPostEffect((cleanup) => {
    const root = panel.value
    const body = results.value
    const main = root?.closest('main')
    const surface = root?.closest('.env-work-surface')
    if (!enabled() || !main || !surface || !body || !root) {
      height.value = undefined
      return
    }
    let frame = 0
    function measure() {
      if (!root!.getClientRects().length) return
      const pager = root!.querySelector('.list-pager')
      const batch = root!.querySelector('.list-batch-bar')
      const compactConfig = main!.clientHeight <= 740 && root!.closest('[data-step="system"]')
      const footer = compactConfig ? null : surface!.querySelector('.step-travel')
      const reserve = (pager?.getBoundingClientRect().height ?? 0) + (batch?.getBoundingClientRect().height ?? 0)
        + (footer?.getBoundingClientRect().height ?? 0) + (compactConfig ? 16 : 38)
      height.value = Math.max(148, Math.floor(main!.getBoundingClientRect().bottom - body!.getBoundingClientRect().top - main!.scrollTop - reserve))
    }
    function schedule() {
      if (frame) return
      frame = requestAnimationFrame(() => {
        frame = 0
        measure()
      })
    }
    measure()
    const observer = new ResizeObserver(schedule)
    for (const element of [main, ...root.children, ...surface.children, ...surface.parentElement!.children]) observer.observe(element)
    window.addEventListener('resize', schedule)
    cleanup(() => {
      cancelAnimationFrame(frame)
      observer.disconnect()
      window.removeEventListener('resize', schedule)
    })
  })
  return height
}

export type ScrollEdge = 'none' | 'start' | 'middle' | 'end'

/** Where a horizontally scrolling frame stands, to shade the pinned columns only while something is under them. */
export function useScrollEdge(frame: Readonly<Ref<HTMLElement | undefined>>) {
  const edge = shallowRef<ScrollEdge>('none')
  function update() {
    const element = frame.value
    if (!element) return
    const hidden = element.scrollWidth - element.clientWidth
    edge.value = hidden <= 1 ? 'none' : element.scrollLeft <= 0 ? 'start' : element.scrollLeft >= hidden - 1 ? 'end' : 'middle'
  }
  watchPostEffect((cleanup) => {
    const element = frame.value
    if (!element) return
    update()
    const observer = new ResizeObserver(update)
    observer.observe(element)
    if (element.firstElementChild) observer.observe(element.firstElementChild)
    element.addEventListener('scroll', update, { passive: true })
    cleanup(() => {
      observer.disconnect()
      element.removeEventListener('scroll', update)
    })
  })
  return { edge, update }
}
