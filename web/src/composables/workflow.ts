import { computed, onBeforeUnmount, onMounted, ref, type Ref } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { ElMessageBox } from 'element-plus'
import { requestId } from '@/domain/request-id'
export async function confirmAction(title: string, message = '此操作需要确认。') {
  try {
    await ElMessageBox.confirm(message, title, {
      confirmButtonText: '确认',
      cancelButtonText: '取消',
      type: 'warning',
      customClass: 'swr-confirm',
      modalClass: 'swr-confirm-overlay',
      closeOnClickModal: false,
      closeOnHashChange: false,
      autofocus: false,
    })
    return true
  } catch { return false }
}
/** The one question asked before unsaved input is dropped. */
export const confirmDiscard = () => confirmAction('放弃未保存的修改？', '当前输入尚未保存，离开后将丢失。')
/**
 * Asks before the user leaves unsaved work: route leave, the query changes the page declares, and tab close.
 * `discard` runs once the user agreed (or nothing was dirty).
 */
export function useLeaveGuard(options: {
  dirty: () => boolean
  discard?: () => void
  canNavigate?: () => boolean
  watchQuery?: (key: string) => boolean
}) {
  const canDiscard = () => !options.dirty() || confirmDiscard()
  const allowed = async () => {
    if (!await canDiscard()) return false
    options.discard?.()
    return true
  }
  const canLeave = () => options.canNavigate?.() !== false && allowed()
  onBeforeRouteLeave(canLeave)
  onBeforeRouteUpdate((to, from) => {
    if (options.watchQuery && Object.keys({ ...to.query, ...from.query }).some(
      (key) => options.watchQuery?.(key) && to.query[key] !== from.query[key],
    )) return canLeave()
    if (from.name === "environments-detail" &&
      (to.path !== from.path || to.query.tab !== from.query.tab || to.query.panel !== from.query.panel ||
        to.query.mode !== from.query.mode || to.query.unit_id !== from.query.unit_id ||
        to.query.app_id !== from.query.app_id || to.query.project_id !== from.query.project_id))
      return canLeave()
    if (['settings', 'account', 'services-detail', 'environment-service', 'jobs-detail', 'releases-detail', 'namespaces-detail', 'environment-namespace'].includes(String(from.name || ''))
      && (to.query.tab !== from.query.tab || to.params.id !== from.params.id))
      return canLeave()
  })
  const unload = (e: BeforeUnloadEvent) => { if (options.dirty()) { e.preventDefault(); e.returnValue = '' } }
  onMounted(() => window.addEventListener('beforeunload', unload))
  onBeforeUnmount(() => window.removeEventListener('beforeunload', unload))
  return { allowed }
}
export function useDraft(value: Ref<unknown>, options?: {
  canNavigate?: () => boolean
  watchQuery?: (key: string) => boolean
}) {
  const initial = ref(JSON.stringify(value.value))
  const dirty = computed(() => JSON.stringify(value.value) !== initial.value)
  function clean() { initial.value = JSON.stringify(value.value) }
  const { allowed } = useLeaveGuard({ dirty: () => dirty.value, discard: clean, canNavigate: options?.canNavigate, watchQuery: options?.watchQuery })
  return { dirty, clean, allowed }
}
export interface PollerOptions {
  immediate?: boolean
  backoff?: boolean
  maxDelay?: number
}
export function createPoller(
  task: (signal: AbortSignal) => Promise<boolean | number>,
  delay = 3000,
  failed: (e: unknown) => void = () => {},
  options: PollerOptions = {},
) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let controller: AbortController | undefined
  let generation = 0
  // Each tick takes a new attempt number; a task that ignores its signal and returns after a newer tick started
  // (hidden → visible quickly) must not schedule a second chain (OLD-FE-02).
  let attempt = 0
  let running = false
  let paused = false
  let failures = 0
  let listening = false
  const hasDocument = typeof document !== 'undefined'

  function detachVisibility() {
    if (listening && hasDocument) {
      document.removeEventListener('visibilitychange', onVisibility)
      listening = false
    }
  }
  function onVisibility() {
    if (!running || !hasDocument) return
    if (document.visibilityState === 'hidden') {
      paused = true
      clearTimeout(timer)
      timer = undefined
      controller?.abort()
    } else if (paused) {
      paused = false
      const g = generation
      void tick(g)
    }
  }
  function stop() {
    running = false
    paused = false
    failures = 0
    generation++
    clearTimeout(timer)
    timer = undefined
    controller?.abort()
    detachVisibility()
  }
  function scheduleNext(g: number, nextDelay: number) {
    if (g !== generation || !running) return
    if (hasDocument && document.visibilityState === 'hidden') {
      paused = true
      return
    }
    timer = setTimeout(() => void tick(g), nextDelay)
  }
  async function tick(g: number) {
    if (g !== generation || !running) return
    if (hasDocument && document.visibilityState === 'hidden') {
      paused = true
      return
    }
    const mine = ++attempt
    controller = new AbortController()
    try {
      const result = await task(controller.signal)
      if (mine !== attempt || g !== generation || !running || paused) return
      failures = 0
      const nextDelay = typeof result === 'number' ? result : result ? delay : 0
      if (nextDelay > 0) scheduleNext(g, nextDelay)
      else stop()
    } catch (e) {
      if (mine !== attempt || g !== generation || !running || paused) return
      if (e instanceof DOMException && e.name === 'AbortError') return
      failed(e)
      if (options.backoff) {
        failures++
        const cap = options.maxDelay ?? Math.max(delay * 4, 60000)
        const wait = Math.min(cap, delay * (2 ** Math.min(failures, 4)))
        scheduleNext(g, wait)
      } else {
        stop()
      }
    }
  }
  function start() {
    stop()
    running = true
    if (hasDocument && !listening) {
      document.addEventListener('visibilitychange', onVisibility)
      listening = true
    }
    const g = generation
    if (options.immediate === false) scheduleNext(g, delay)
    else void tick(g)
  }
  return { start, stop }
}
export function usePolling(
  task: (signal: AbortSignal) => Promise<boolean | number>,
  delay = 3000,
  options?: PollerOptions,
) {
  const error = ref('')
  const poller = createPoller(
    async (signal) => {
      const result = await task(signal)
      if (!signal.aborted) error.value = ''
      return result
    },
    delay,
    e => { error.value = e instanceof Error ? e.message : '加载失败' },
    options,
  )
  onBeforeUnmount(poller.stop)
  return { ...poller, start() { error.value = ''; poller.start() }, error }
}
// 网络结果不确定时保留同一操作的幂等键；明确成功后才释放。
export function operationKeys() {
  const keys = new Map<string, string>()
  return { key(path: string, data: unknown) { const op = path + JSON.stringify(data); if (!keys.has(op)) keys.set(op, requestId()); return keys.get(op)! }, done(path: string, data: unknown) { keys.delete(path + JSON.stringify(data)) } }
}
