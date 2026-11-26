import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'

/** Each independent list has its own URL keys, including its page and page size. */
export function useListLocation(prefix: MaybeRefOrGetter<string> = '') {
  const route = useRoute()
  const router = useRouter()
  const key = (name: string) => toValue(prefix) + name
  const value = (name: string) => {
    const v = route.query[key(name)]
    return typeof v === 'string' ? v : ''
  }
  const page = computed(() => {
    const n = Number(value('page'))
    return Number.isSafeInteger(n) && n > 0 ? n : 1
  })
  const size = computed(() => ([20, 50, 100].includes(Number(value('size'))) ? Number(value('size')) : 20))
  function patch(changes: Record<string, string | undefined>) {
    const query: LocationQueryRaw = { ...route.query }
    for (const [name, val] of Object.entries(changes)) {
      if (val) query[key(name)] = val
      else delete query[key(name)]
    }
    return router.replace({ query })
  }
  const filter = (changes: Record<string, string | undefined>) => patch({ ...changes, page: undefined })
  const paginate = (p: number, s: number) =>
    patch({ page: p > 1 ? String(p) : undefined, size: s !== 20 ? String(s) : undefined })
  return { value, page, size, filter, paginate }
}
