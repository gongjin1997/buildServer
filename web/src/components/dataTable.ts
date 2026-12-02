// Public types of the list component family (<DataTable> and the pieces under ./list).
// DataTable is generic, so InstanceType does not apply: pages hold a TableHandle through a template ref.

export type RowKey = string | number
/** `row`: one row is open for editing. `batch`: every editable cell on the page is an editor. */
export type EditMode = 'row' | 'batch'

export interface EditorOption { label: string; value: string | number | boolean; disabled?: boolean }

// Callbacks compare their parameters both ways, so a column written for one row type can be handed to the
// list's own parts, which treat rows and drafts as opaque objects.
type Callback<Args extends unknown[], Result> = { call(...args: Args): Result }['call']

/**
 * Editor of one column. `T` is the row, `D` the draft the editor writes to.
 * The built-in controls cover plain fields; `custom` (or an `edit-<field>` slot) renders anything else.
 */
export interface ColumnEditor<T = object, D = object> {
  type?: 'text' | 'textarea' | 'number' | 'select' | 'switch' | 'password' | 'custom'
  /** Draft property the control writes. Defaults to the column field. */
  prop?: string
  /** Every draft property a custom editor writes, for the changed mark in batch mode. Defaults to `prop`. */
  props?: string[]
  /** Accessible name. Defaults to the column title. */
  label?: string | Callback<[row: T, mode: EditMode], string>
  placeholder?: string | Callback<[row: T, draft: D], string | undefined>
  options?: EditorOption[] | Callback<[row: T, draft: D], EditorOption[]>
  /** Select only: several values. */
  multiple?: boolean
  /** Select only: type to narrow the options. */
  filterable?: boolean
  required?: boolean | Callback<[row: T, draft: D], boolean>
  /** Keeps the control visible but locked. */
  disabled?: Callback<[row: T, draft: D], boolean>
  /** Whether this row has the editor at all; other rows keep the display cell. */
  when?: Callback<[row: T, mode: EditMode], boolean>
  /** Offered as a direct cell editor in batch mode. Default true. */
  batch?: boolean
  /** Returns the message to show under the cell, or nothing when the value is acceptable. */
  validate?: Callback<[value: unknown, row: T, draft: D], string | undefined>
  min?: number
  max?: number
  step?: number
  /** Switch only: the words shown inside the switch. */
  activeText?: string
  inactiveText?: string
}

export interface TableColumn<T = object, D = object> {
  field: string
  title: string
  /** Flexible column: never narrower than this, and it takes a share of spare width in proportion to it. */
  minWidth?: number
  /** Fixed width in px. */
  width?: number
  align?: 'left' | 'center' | 'right'
  /** One line with an ellipsis and a tooltip (default), or wrapped text when false. */
  overflowTooltip?: boolean
  editor?: ColumnEditor<T, D>
}

export interface TableHandle {
  reload(silent?: boolean): Promise<void>
  findRowPage(key: RowKey, signal?: AbortSignal): Promise<number | undefined>
  clearSelection(): void
  /** Moves keyboard focus to a row of the current page. */
  focusRow(key: RowKey): void
}

/** Default identity of a row: its `id`, or its `code` when it has no id. */
export function defaultRowKey(row: object): RowKey {
  const record = row as Record<string, unknown>
  return (record.id as number | string | undefined) ?? String(record.code ?? '')
}
