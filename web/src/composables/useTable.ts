import { onScopeDispose, ref, shallowRef } from 'vue'
import type { PageResult, Query } from '@/api/types'

export function useTable<T, P extends PageResult<T> = PageResult<T>>(fetcher: (params: Query, signal: AbortSignal) => Promise<P>, pageSize = 20) {
  const rows = shallowRef<T[]>([]), total = ref(0), page = ref(1), size = ref(pageSize)
  // The latest full response, for endpoints that return more than rows and a total (such as summary counts).
  const latest = shallowRef<P>()
  const loading = ref(false), error = ref('')
  let request: AbortController | undefined
  let disposed = false

  async function load(params: Query = {}, silent = false): Promise<number | undefined> {
    if (disposed) return
    request?.abort()
    const current = new AbortController()
    request = current
    if (!silent || !rows.value.length) loading.value = true
    if (!silent) error.value = ''
    const requestedPage = page.value
    const limit = size.value
    try {
      let at = requestedPage
      while (!current.signal.aborted) {
        const result = await fetcher({ ...params, limit, offset: (at - 1) * limit }, current.signal)
        if (current.signal.aborted) return
        const last = Math.max(1, Math.ceil(result.total / limit))
        if (result.total && at > last) {
          at = last
          continue
        }
        page.value = Math.min(at, last)
        rows.value = result.items
        total.value = result.total
        latest.value = result
        error.value = ''
        return page.value === requestedPage ? undefined : page.value
      }
    } catch (e) {
      if (!current.signal.aborted) {
        if (!silent || !rows.value.length) {
          rows.value = []
          total.value = 0
        }
        error.value = e instanceof Error ? e.message : '加载失败'
      }
    } finally {
      if (request === current && !disposed) loading.value = false
    }
  }
  function clear() {
    request?.abort()
    rows.value = []
    total.value = 0
    error.value = ''
    loading.value = false
  }
  onScopeDispose(() => { disposed = true; request?.abort() })
  return { rows, total, page, size, loading, error, load, clear, latest }
}
