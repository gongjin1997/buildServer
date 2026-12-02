import { computed, watch, type Ref, type ShallowRef } from 'vue'
import type { RowKey } from '@/components/dataTable'

/** Selection of rows on the current page. Loading other rows (reload, paging, filtering) clears it. */
export function useListSelection<T>(
  rows: Readonly<ShallowRef<T[]>>,
  selected: Ref<T[]>,
  rowKey: (row: T) => RowKey,
  selectable: () => ((row: T) => boolean) | undefined,
) {
  const enabled = computed(() => !!selectable())
  const candidates = computed(() => enabled.value ? rows.value.filter(row => selectable()!(row)) : [])
  const keys = computed(() => new Set(selected.value.map(row => String(rowKey(row)))))
  const isSelected = (row: T) => keys.value.has(String(rowKey(row)))
  const canSelect = (row: T) => !!selectable()?.(row)
  const all = computed(() => candidates.value.length > 0 && candidates.value.every(isSelected))
  const some = computed(() => !all.value && candidates.value.some(isSelected))
  function toggle(row: T, on = !isSelected(row)) {
    if (!canSelect(row)) return
    const rest = selected.value.filter(item => String(rowKey(item)) !== String(rowKey(row)))
    selected.value = on ? [...rest, row] : rest
  }
  function toggleAll(on: boolean) {
    selected.value = on ? [...candidates.value] : []
  }
  function clear() {
    if (selected.value.length) selected.value = []
  }
  watch(rows, clear)
  // A mode that removes the selection column takes the selection with it.
  watch(enabled, (on) => { if (!on) clear() })
  return { enabled, candidates, all, some, isSelected, canSelect, toggle, toggleAll, clear }
}

/** The selection as the list's own parts use it: rows are opaque objects there. */
export interface ListSelection {
  readonly enabled: Readonly<Ref<boolean>>
  readonly candidates: Readonly<Ref<object[]>>
  readonly all: Readonly<Ref<boolean>>
  readonly some: Readonly<Ref<boolean>>
  isSelected(row: object): boolean
  canSelect(row: object): boolean
  toggle(row: object, on?: boolean): void
  toggleAll(on: boolean): void
  clear(): void
}
