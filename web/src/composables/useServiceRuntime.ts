import { onScopeDispose, ref, shallowRef, watch, type Ref } from 'vue'
import { ApiError, request } from '@/api/http'
import type { ServiceRuntimeView } from '@/api/kubernetes'
import { requestErrorText } from '@/domain/format'
import { usePolling } from './workflow'

export function useServiceRuntime(id: Readonly<Ref<number>>, enabled: Readonly<Ref<boolean>>) {
  const runtime = shallowRef<ServiceRuntimeView>()
  const loading = ref(false)
  const error = ref('')
  const code = ref('')
  const updated = ref('')
  const autoRefresh = ref(false)
  let controller: AbortController | undefined

  function cancel() {
    controller?.abort()
    loading.value = false
  }

  async function refresh() {
    cancel()
    if (!enabled.value) return
    const current = new AbortController()
    controller = current
    loading.value = true
    error.value = code.value = ''
    try {
      const result = await request<ServiceRuntimeView>(`/api/services/${id.value}/runtime`, { signal: current.signal, timeoutMs: 40000 })
      if (current.signal.aborted) return
      runtime.value = result
      updated.value = new Date().toLocaleTimeString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' })
    } catch (e) {
      if (current.signal.aborted) return
      error.value = requestErrorText(e, '集群状态读取失败')
      code.value = e instanceof ApiError ? e.code : ''
      if (['RUNTIME_NOT_FOUND', 'RUNTIME_TARGET_CHANGED', 'RUNTIME_ACCESS_DENIED', 'NOT_FOUND', 'FORBIDDEN'].includes(code.value)
          || (e instanceof ApiError && [401, 403, 404].includes(e.status))) {
        runtime.value = undefined
        updated.value = ''
      }
    } finally {
      if (controller === current) loading.value = false
    }
  }

  const poll = usePolling(async () => {
    if (!enabled.value || !autoRefresh.value) return false
    await refresh()
    return autoRefresh.value
  }, 10000, { immediate: false, backoff: true })

  watch(id, () => {
    cancel()
    poll.stop()
    autoRefresh.value = false
    runtime.value = undefined
    error.value = code.value = updated.value = ''
  }, { flush: 'sync' })
  watch([id, enabled], ([, active]) => { if (active) void refresh(); else cancel() }, { immediate: true })
  watch([enabled, autoRefresh], ([active, automatic]) => {
    if (active && automatic) poll.start()
    else poll.stop()
  })
  onScopeDispose(cancel)
  return { runtime, loading, error, code, updated, autoRefresh, refresh }
}
