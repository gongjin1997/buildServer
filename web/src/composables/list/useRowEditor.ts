import { computed, nextTick, onScopeDispose, reactive, ref, shallowReactive, shallowRef, watch, type Ref, type ShallowRef } from 'vue'
import { ElMessage } from 'element-plus'
import { errorMessage } from '@/domain/format'
import { confirmDiscard, useLeaveGuard } from '@/composables/workflow'
import { defaultRowKey, type ColumnEditor, type EditMode, type RowKey, type TableColumn } from '@/components/dataTable'

// Editing of list rows, shared by every list: one row at a time (its cells turn into editors, or a panel opens
// under it), or batch mode where the editable cells of the whole page are editors and changes are saved together.
// The page creates the editor, says how a row becomes a draft and how a draft is saved, and hands it to <DataTable>.

export interface RowEditContext<T, D> { row: T; draft: D; original: D }
export interface BatchItem<T, D> { key: string; row: T; draft: D; original: D }

export interface RowEditorOptions<T extends object, D extends object> {
  /** Whether a row can be opened. Rows that cannot keep their normal actions. */
  editable?: (row: T) => boolean
  /** Whether an opened row can be saved; one that cannot is shown read-only with 关闭. */
  writable?: (row: T) => boolean
  /** The draft a row starts from. It must survive JSON.stringify: that is how changes are detected. */
  draft: (row: T) => D
  /** Loads what the row's editor needs before it opens; may resolve with the draft to open with. */
  prepare?: (row: T, signal: AbortSignal) => Promise<D | void>
  /** Runs once the row is open. */
  opened?: (context: RowEditContext<T, D>) => void
  /** Runs after the editor closed, whatever the reason. */
  closed?: (row: T) => void
  /** Page checks after the column editors: a message for the row, or messages by column field. */
  validate?: (context: RowEditContext<T, D>) => string | Record<string, string> | undefined | void
  /** Further conditions for saving, such as options that are still loading. */
  canSave?: (context: RowEditContext<T, D>) => boolean
  /** Saves one row. Throw to keep the editor open and show the message under the row. */
  save: (context: RowEditContext<T, D>) => Promise<unknown>
  /** Runs after a save, once the list has reloaded. */
  saved?: (context: RowEditContext<T, D>) => void
  /** Batch mode: saves the changed rows. Resolve with messages by row key for the rows that failed. */
  saveBatch?: (items: BatchItem<T, D>[]) => Promise<Record<string, string> | void>
  /** Runs after a batch save, once the list has reloaded. */
  batchSaved?: (result: { saved: number; failed: number }) => void
  /** Query keys of this list (filters, paging): changing them leaves the edited rows, so the user is asked first. */
  guardQuery?: (key: string) => boolean
}

/** What <DataTable> gives the editor: its rows, columns and DOM. */
export interface EditorTable<T> {
  rows: Readonly<ShallowRef<T[]>>
  rowKey: (row: T) => RowKey
  columns: () => TableColumn[]
  hasSlot: (name: string) => boolean
  reload: (silent?: boolean) => Promise<void>
  element: () => HTMLElement | null | undefined
  flash: (key: string) => void
}

interface BatchEntry<T, D> { key: string; row: T; draft: D; original: D; pristine: string; error: string; fieldErrors: Record<string, string> }
type Trigger = { row: true } | { row: false; label: string }

const clone = <V>(value: V): V => JSON.parse(JSON.stringify(value)) as V
const blank = (value: unknown) => value == null || value === '' || (Array.isArray(value) && !value.length)
const custom: ColumnEditor = { type: 'custom' }
const textTypes = new Set(['text', 'password', 'number', 'search', 'url', 'email', 'tel'])
const controlLabel = (element: Element) => element.getAttribute('aria-label') || element.textContent?.trim() || ''
const rowSelector = (key: string) => `[data-row-key=${JSON.stringify(key)}]`
const panelSelector = (key: string) => `[data-panel-for=${JSON.stringify(key)}]`
const editorControls = ':is(input:not([type="hidden"]), textarea, select, button):not([disabled])'
// Where typing starts: a text field rather than a select or a switch that happens to come first.
const textEntry = ':is(input:not([readonly]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]), textarea):not([disabled])'

export function useRowEditor<T extends object, D extends object = Record<string, unknown>>(options: RowEditorOptions<T, D>) {
  const table = shallowRef<EditorTable<T>>()
  const keyOf = (item: T) => String((table.value?.rowKey ?? defaultRowKey)(item))
  const canEdit = (item: T) => options.editable?.(item) ?? true
  const canWrite = (item: T) => options.writable?.(item) ?? true

  // ---- one row ----
  const row = shallowRef<T>()
  const draft = ref<D>() as Ref<D | undefined>
  const pristine = shallowRef('')
  const busy = shallowRef(false)
  const opening = shallowRef<string>()
  const error = shallowRef('')
  const fieldErrors = ref<Record<string, string>>({})
  const key = computed(() => row.value ? keyOf(row.value) : undefined)
  const dirty = computed(() => !!draft.value && JSON.stringify(draft.value) !== pristine.value)
  const readonly = computed(() => !!row.value && !canWrite(row.value))
  const isEditing = (item: T) => key.value !== undefined && keyOf(item) === key.value
  const isOpening = (item: T) => opening.value !== undefined && keyOf(item) === opening.value
  const context = (): RowEditContext<T, D> => ({ row: row.value!, draft: draft.value!, original: JSON.parse(pristine.value) as D })
  let trigger: Trigger = { row: false, label: '' }
  let preparation: AbortController | undefined
  let asking = false

  // ---- batch ----
  const batchActive = shallowRef(false)
  const batchBusy = shallowRef(false)
  const batchError = shallowRef('')
  const entries = shallowReactive(new Map<string, BatchEntry<T, D>>())
  const entryDirty = (entry: BatchEntry<T, D>) => JSON.stringify(entry.draft) !== entry.pristine
  const batchItems = computed(() => [...entries.values()].filter(entryDirty))
  const batchCount = computed(() => batchItems.value.length)
  function createEntry(item: T): BatchEntry<T, D> {
    const value = reactive(clone(options.draft(item)) as object) as D
    const pristineText = JSON.stringify(value)
    return shallowReactive({ key: keyOf(item), row: item, draft: value, original: JSON.parse(pristineText) as D, pristine: pristineText, error: '', fieldErrors: {} })
  }
  /** Keeps one entry per editable row of the page; a changed draft survives a reload of the same row. */
  function syncBatch() {
    if (!batchActive.value) {
      entries.clear()
      return
    }
    const seen = new Set<string>()
    for (const item of table.value?.rows.value ?? []) {
      if (!canEdit(item)) continue
      const k = keyOf(item)
      seen.add(k)
      const existing = entries.get(k)
      if (existing && entryDirty(existing)) existing.row = item
      else entries.set(k, createEntry(item))
    }
    for (const k of [...entries.keys()]) if (!seen.has(k)) entries.delete(k)
  }
  watch([batchActive, () => table.value?.rows.value], syncBatch)

  // ---- what a cell shows ----
  const editorOf = (column: TableColumn): ColumnEditor | undefined =>
    column.editor ?? (table.value?.hasSlot('edit-' + column.field) ? custom : undefined)
  function cellMode(item: T, column: TableColumn): EditMode | undefined {
    const editor = editorOf(column)
    if (!editor) return undefined
    if (isEditing(item)) return !editor.when || editor.when(item, 'row') ? 'row' : undefined
    if (batchActive.value && editor.batch !== false && entries.has(keyOf(item)) && (!editor.when || editor.when(item, 'batch'))) return 'batch'
    return undefined
  }
  const draftOf = (item: T): D | undefined => isEditing(item) ? draft.value : entries.get(keyOf(item))?.draft
  const cellError = (item: T, field: string) => isEditing(item) ? fieldErrors.value[field] : entries.get(keyOf(item))?.fieldErrors[field]
  const rowError = (item: T) => isEditing(item) ? error.value : entries.get(keyOf(item))?.error || ''
  const rowDirty = (item: T) => {
    const entry = entries.get(keyOf(item))
    return !!entry && entryDirty(entry)
  }
  function cellDirty(item: T, column: TableColumn) {
    const entry = entries.get(keyOf(item))
    if (!entry) return false
    const current = entry.draft as Record<string, unknown>, original = entry.original as Record<string, unknown>
    return (column.editor?.props ?? [column.editor?.prop ?? column.field])
      .some(prop => JSON.stringify(current[prop]) !== JSON.stringify(original[prop]))
  }

  // ---- focus ----
  const rowElement = (k: string) => table.value?.element()?.querySelector<HTMLElement>(rowSelector(k)) ?? undefined
  const panelElement = (k: string) => table.value?.element()?.querySelector<HTMLElement>(panelSelector(k)) ?? undefined
  function focusFirst(k: string, invalid = false) {
    const scope = invalid ? '.list-edit.is-invalid ' : '.list-edit '
    const element = rowElement(k), panel = invalid ? undefined : panelElement(k)
    const target = element?.querySelector<HTMLElement>(scope + textEntry) ?? element?.querySelector<HTMLElement>(scope + editorControls)
      ?? panel?.querySelector<HTMLElement>(textEntry) ?? panel?.querySelector<HTMLElement>(editorControls)
    target?.focus()
    return !!target
  }
  /** After the editor closed, focus goes back to what opened it: the row, or the row's action with the same name. */
  function restoreFocus(k: string, from: Trigger) {
    const element = rowElement(k)
    if (!element) return
    if (from.row) return element.focus({ preventScroll: true })
    const actions = [...element.querySelectorAll<HTMLElement>('.row-actions :is(button, a)')].filter(item => !item.hasAttribute('disabled'))
    const target = actions.find(item => controlLabel(item) === from.label) ?? actions[0] ?? (element.hasAttribute('tabindex') ? element : undefined)
    target?.focus({ preventScroll: true })
  }

  // ---- validation ----
  function columnErrors(item: T, value: D, mode: EditMode) {
    const found: Record<string, string> = {}
    for (const column of table.value?.columns() ?? []) {
      const editor = column.editor
      if (!editor || (editor.when && !editor.when(item, mode)) || (mode === 'batch' && editor.batch === false)) continue
      const current = (value as Record<string, unknown>)[editor.prop ?? column.field]
      const required = typeof editor.required === 'function' ? editor.required(item, value) : editor.required
      const message = required && blank(current)
        ? (editor.type === 'select' ? '请选择' : '请填写') + column.title
        : editor.validate?.(current, item, value)
      if (message) found[column.field] = message
    }
    return found
  }
  function validate(): boolean {
    const found = columnErrors(row.value!, draft.value!, 'row')
    let message = ''
    if (!Object.keys(found).length) {
      const problem = options.validate?.(context())
      if (typeof problem === 'string') message = problem
      else if (problem) Object.assign(found, problem)
    }
    fieldErrors.value = found
    error.value = message
    if (!message && !Object.keys(found).length) return true
    const k = key.value!
    void nextTick(() => focusFirst(k, true))
    return false
  }

  // ---- one row: open, save, cancel ----
  function close(restore = true) {
    preparation?.abort()
    preparation = undefined
    opening.value = undefined
    const closed = row.value, k = key.value, from = trigger
    row.value = undefined
    draft.value = undefined
    pristine.value = ''
    error.value = ''
    fieldErrors.value = {}
    busy.value = false
    if (!closed || k === undefined) return
    options.closed?.(closed)
    if (restore) void nextTick(() => restoreFocus(k, from))
  }
  /** Asks before a changed row is dropped. False while a save runs or when the user keeps editing. */
  async function leaveRow() {
    if (!row.value) return true
    if (busy.value || asking) return false
    if (dirty.value) {
      asking = true
      try {
        if (!await confirmDiscard()) return false
      } finally {
        asking = false
      }
    }
    close(false)
    return true
  }
  async function open(item: T) {
    if (!canEdit(item) || busy.value || batchBusy.value) return false
    if (isEditing(item)) return true
    const active = document.activeElement
    const k = keyOf(item)
    const element = rowElement(k)
    const from: Trigger = active && element?.contains(active) && active !== element
      ? { row: false, label: controlLabel(active) }
      : { row: active === element, label: '' } as Trigger
    if (!await leaveRow()) return false
    preparation?.abort()
    const request = preparation = new AbortController()
    let value = batchActive.value && entries.has(k) ? clone(entries.get(k)!.draft) : clone(options.draft(item))
    if (options.prepare) {
      opening.value = k
      try {
        const prepared = await options.prepare(item, request.signal)
        if (request.signal.aborted) return false
        if (prepared) value = clone(prepared)
      } catch (reason) {
        if (!request.signal.aborted) ElMessage.error(errorMessage(reason, '加载失败'))
        return false
      } finally {
        if (preparation === request) opening.value = undefined
      }
    }
    trigger = from
    row.value = item
    draft.value = value
    pristine.value = JSON.stringify(draft.value)
    error.value = ''
    fieldErrors.value = {}
    options.opened?.(context())
    await nextTick()
    if (key.value === k) focusFirst(k)
    return true
  }
  /** Replaces the open draft, for forms that emit a new object instead of changing the draft in place. */
  function update(value: D) {
    if (row.value) draft.value = value
  }
  const saveAllowed = computed(() => !!row.value && !readonly.value && !busy.value && (options.canSave?.(context()) ?? true))
  async function save() {
    const item = row.value
    if (!item || !saveAllowed.value) return false
    if (!dirty.value) {
      close()
      return true
    }
    if (!validate()) return false
    const k = key.value!
    if (batchActive.value) {
      const entry = entries.get(k)
      if (entry) {
        Object.assign(entry.draft, clone(draft.value!))
        entry.error = ''
        entry.fieldErrors = {}
      }
      close()
      return true
    }
    const saving = context()
    busy.value = true
    try {
      await options.save(saving)
    } catch (reason) {
      if (row.value === item) {
        error.value = errorMessage(reason, '保存失败')
        busy.value = false
      }
      return false
    }
    if (row.value !== item) return true
    const from = trigger
    close(false)
    await table.value?.reload(true)
    table.value?.flash(k)
    options.saved?.(saving)
    void nextTick(() => restoreFocus(k, from))
    return true
  }
  async function cancel() {
    const k = key.value, from = trigger
    if (!await leaveRow()) return false
    if (k !== undefined) void nextTick(() => restoreFocus(k, from))
    return true
  }

  // ---- batch: start, change, save ----
  function startBatch() {
    if (!options.saveBatch || row.value) return
    batchError.value = ''
    batchActive.value = true
  }
  function discardBatch() {
    batchError.value = ''
    entries.clear()
    syncBatch()
  }
  async function stopBatch() {
    if (batchBusy.value || !await leaveRow()) return false
    if (batchCount.value && !await confirmDiscard()) return false
    batchError.value = ''
    batchActive.value = false
    return true
  }
  function revert(item: T) {
    const k = keyOf(item)
    if (entries.has(k)) entries.set(k, createEntry(entries.get(k)!.row))
  }
  /** Applies one change to the drafts of several rows, for actions on the selection. */
  function patch(items: T[], change: (draft: D, item: T) => void) {
    for (const item of items) {
      const entry = entries.get(keyOf(item))
      if (entry) change(entry.draft, entry.row)
    }
  }
  async function saveBatch() {
    if (!options.saveBatch || batchBusy.value || row.value || !batchCount.value) return false
    const items = batchItems.value
    let invalid: string | undefined
    for (const entry of items) {
      entry.fieldErrors = columnErrors(entry.row, entry.draft, 'batch')
      if (Object.keys(entry.fieldErrors).length) invalid ??= entry.key
    }
    if (invalid !== undefined) {
      batchError.value = '有修改未通过校验，请先更正'
      const k = invalid
      void nextTick(() => focusFirst(k, true))
      return false
    }
    batchBusy.value = true
    batchError.value = ''
    try {
      const failures = await options.saveBatch(items.map(entry => ({ key: entry.key, row: entry.row, draft: entry.draft, original: entry.original }))) || {}
      const failed = items.filter(entry => failures[entry.key])
      for (const entry of items) {
        if (failures[entry.key]) entry.error = failures[entry.key]!
        else entries.delete(entry.key)
      }
      if (!failed.length) batchActive.value = false
      else batchError.value = `${failed.length} 项未保存`
      await table.value?.reload(true)
      for (const entry of items) if (!failures[entry.key]) table.value?.flash(entry.key)
      options.batchSaved?.({ saved: items.length - failed.length, failed: failed.length })
      return !failed.length
    } catch (reason) {
      batchError.value = errorMessage(reason, '批量保存失败')
      return false
    } finally {
      batchBusy.value = false
    }
  }

  // ---- leaving ----
  function discard() {
    close(false)
    if (batchCount.value) discardBatch()
  }
  const guard = useLeaveGuard({
    dirty: () => dirty.value || batchCount.value > 0,
    discard,
    canNavigate: () => !busy.value && !batchBusy.value,
    watchQuery: options.guardQuery,
  })
  /** For paging, filtering and reloading: asks when a row or the batch holds changes, then drops them. */
  async function leave() {
    if (busy.value || batchBusy.value || asking) return false
    asking = true
    try { return await guard.allowed() }
    finally { asking = false }
  }
  /** Back to the initial state without asking: the page moved to another context. */
  function reset() {
    close(false)
    batchActive.value = false
    batchError.value = ''
    entries.clear()
  }

  // ---- keys inside the open row ----
  function onKeydown(event: KeyboardEvent) {
    if (!row.value || event.isComposing || event.defaultPrevented) return
    const target = event.target instanceof HTMLElement ? event.target : undefined
    if (!target) return
    if (event.key === 'Escape') {
      // An open dropdown takes the first Esc.
      if (target.closest('.el-select')?.querySelector('[aria-expanded="true"]')) return
      event.preventDefault()
      event.stopPropagation()
      void cancel()
      return
    }
    if (event.key !== 'Enter' || target.closest('.el-select')) return
    // Enter saves from a one-line cell. A multi-line value and the form under the row need Ctrl/⌘ + Enter,
    // so Enter can add a line or move through the form.
    const oneLine = target instanceof HTMLInputElement && textTypes.has(target.type) && !!target.closest('.list-edit')
    if (oneLine || ((event.ctrlKey || event.metaKey) && !(target instanceof HTMLButtonElement))) {
      event.preventDefault()
      // Leaving the field commits a value the control only reports on change (number inputs).
      target.blur()
      void save().then((saved) => {
        const k = key.value
        if (!saved && k !== undefined) void nextTick(() => focusFirst(k, true) || target.isConnected && target.focus())
      })
    }
  }

  function bind(target: EditorTable<T>) {
    table.value = target
    return () => {
      if (table.value !== target) return
      reset()
      table.value = undefined
    }
  }
  onScopeDispose(() => preparation?.abort())

  return {
    // one row
    row, draft, key, dirty, busy, opening, error, readonly, saveAllowed,
    isEditing, isOpening, open, save, cancel, update, close: () => close(), leave, reset,
    // batch
    batch: {
      active: batchActive, busy: batchBusy, error: batchError, items: batchItems, count: batchCount,
      start: startBatch, stop: stopBatch, save: saveBatch, discard: discardBatch, revert, patch,
    },
    // used by <DataTable>
    bind, onKeydown, cellMode, draftOf, cellError, rowError, rowDirty, cellDirty, canEdit,
  }
}

export type RowEditor<T extends object, D extends object> = ReturnType<typeof useRowEditor<T, D>>

/** The editor as the list's own parts use it: rows and drafts are opaque objects there. */
export interface ListEditor {
  readonly key: Readonly<Ref<string | undefined>>
  readonly draft: Readonly<Ref<object | undefined>>
  readonly busy: Readonly<Ref<boolean>>
  readonly readonly: Readonly<Ref<boolean>>
  readonly saveAllowed: Readonly<Ref<boolean>>
  readonly batch: {
    readonly active: Readonly<Ref<boolean>>
    readonly busy: Readonly<Ref<boolean>>
    readonly error: Readonly<Ref<string>>
    readonly count: Readonly<Ref<number>>
    save(): Promise<boolean>
    discard(): void
    revert(row: object): void
  }
  isEditing(row: object): boolean
  canEdit(row: object): boolean
  open(row: object): Promise<boolean>
  save(): Promise<boolean>
  cancel(): Promise<boolean>
  onKeydown(event: KeyboardEvent): void
  cellMode(row: object, column: TableColumn): EditMode | undefined
  draftOf(row: object): object | undefined
  cellError(row: object, field: string): string | undefined
  rowError(row: object): string
  rowDirty(row: object): boolean
  cellDirty(row: object, column: TableColumn): boolean
}
