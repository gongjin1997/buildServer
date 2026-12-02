import { watch } from 'vue'
import { api } from '@/api/http'
import type { PageResult, Query } from '@/api/types'
import type { RowKey } from '@/components/dataTable'
import { useTable } from '@/composables/useTable'

export interface ListSource {
  endpoint: () => string
  params: () => Query | undefined
  inactive: () => boolean | undefined
  /** Page and size owned by the page (usually the URL); unset when the list pages by itself. */
  currentPage: () => number | undefined
  pageSize: () => number | undefined
}

/** Server-paged rows of one endpoint. Reloads when the endpoint, its parameters or the page change. */
export function useListData<T>(
  source: ListSource,
  rowKey: (row: T) => RowKey,
  hooks: { corrected: (page: number, size: number) => void; changed: () => void },
) {
  const table = useTable<T>((query, signal) => api.get<PageResult<T>>(source.endpoint(), query, signal))
  const { rows, page, size, loading } = table

  async function reload(silent = false) {
    if (source.inactive()) return table.clear()
    const corrected = await table.load(source.params(), silent)
    if (corrected !== undefined && source.currentPage() !== undefined) hooks.corrected(corrected, size.value)
  }
  /** The page that holds a record under the current filters, reading pages until it turns up. */
  async function findRowPage(key: RowKey, signal?: AbortSignal) {
    const matches = (row: T) => String(rowKey(row)) === String(key)
    if (!loading.value && rows.value.some(matches)) return page.value
    const limit = size.value
    const params = { ...source.params() }
    const endpoint = source.endpoint()
    for (let offset = 0; !signal?.aborted; offset += limit) {
      const result = await api.get<PageResult<T>>(endpoint, { ...params, limit, offset }, signal)
      if (result.items.some(matches)) return Math.floor(offset / limit) + 1
      if (result.items.length < limit || offset + limit >= result.total) return
    }
  }
  watch(
    [source.endpoint, () => JSON.stringify(source.params() || {}), source.currentPage, source.pageSize, source.inactive],
    () => {
      page.value = source.currentPage() ?? 1
      const requested = source.pageSize()
      if (requested) size.value = requested
      hooks.changed()
      void reload()
    },
    { immediate: true },
  )
  return { ...table, reload, findRowPage }
}
