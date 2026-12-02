import { defineComponent, h, type PropType } from 'vue'
import type { TableColumn } from '@/components/dataTable'
import { formatValue } from '@/domain/format'
import StatusTag from '@/components/StatusTag.vue'
import ListEditorField from './ListEditorField.vue'
import { useListContext, type Row } from './context'

let errorSeq = 0

/**
 * Content of one cell: the column's editor while the row is being edited (or in batch mode), otherwise the
 * page's `cell-<field>` slot or the formatted value.
 */
export default defineComponent({
  name: 'ListCell',
  props: {
    row: { type: Object as PropType<Row>, required: true },
    column: { type: Object as PropType<TableColumn>, required: true },
  },
  setup(props) {
    const list = useListContext()
    const errorId = 'list-cell-error-' + ++errorSeq
    return () => {
      const { row, column } = props
      const editor = list.editor()
      const mode = editor?.cellMode(row, column)
      const draft = mode ? editor!.draftOf(row) : undefined
      if (editor && mode && draft) {
        const error = editor.cellError(row, column.field)
        const disabled = mode === 'row' ? editor.busy.value || editor.readonly.value : editor.batch.busy.value
        const slot = list.slots['edit-' + column.field]
        const control = slot
          ? slot({ row, draft, mode, error, disabled, commit: editor.save, cancel: editor.cancel })
          : column.editor && column.editor.type !== 'custom'
            ? h(ListEditorField, { row, column, draft: draft as Record<string, unknown>, mode, disabled, invalid: !!error, describedby: error ? errorId : undefined })
            : undefined
        if (control) return h('div', {
          class: ['list-edit', { 'is-invalid': !!error, 'is-changed': mode === 'batch' && editor.cellDirty(row, column) }],
          'data-edit-mode': mode,
        }, [control, error ? h('p', { id: errorId, class: 'list-edit-error', role: 'alert' }, error) : undefined])
      }
      const value = (row as Record<string, unknown>)[column.field]
      const cell = list.slots['cell-' + column.field]
      if (cell) return cell({ row, value })
      if (column.field === 'status') return h(StatusTag, { status: String(value ?? '') })
      return h('span', formatValue(column.field, value))
    }
  },
})
