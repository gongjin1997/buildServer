import { inject, type InjectionKey, type Ref, type ShallowRef, type Slots } from 'vue'
import type { TableColumn } from '@/components/dataTable'
import type { ListSelection } from '@/composables/list/useListSelection'
import type { ListEditor } from '@/composables/list/useRowEditor'

// What <DataTable> shares with the pieces that render its rows (grid on wide screens, cards on narrow ones).
// Rows are opaque here: the typed surface is <DataTable>, these parts only hand rows back to its slots.
export type Row = object
export interface ListContext {
  /** Slots given to <DataTable>: cell-*, edit-*, actions, editing-actions, row-editor, row-detail. */
  readonly slots: Slots
  readonly columns: Readonly<Ref<TableColumn[]>>
  readonly rows: Readonly<ShallowRef<Row[]>>
  readonly selection: ListSelection
  readonly hasActions: Readonly<Ref<boolean>>
  readonly actionWidth: Readonly<Ref<number>>
  /** The 操作 column right after 序号 (pinned left with it) instead of at the end, as resource management pages place it. */
  readonly actionsFirst: Readonly<Ref<boolean>>
  readonly showIndex: Readonly<Ref<boolean>>
  readonly environment: boolean
  label(): string | undefined
  keyOf(row: Row): string
  editor(): ListEditor | undefined
  /** Position of a row in the whole list, counting from 1. */
  indexOf(position: number): number
  fresh(row: Row): boolean
  detailKey(): string | undefined
  hasPanel(row: Row): boolean
  loading(): boolean
}
export const listContextKey: InjectionKey<ListContext> = Symbol('list-context')
export function useListContext() {
  const context = inject(listContextKey)
  if (!context) throw new Error('list parts must be rendered inside <DataTable>')
  return context
}
