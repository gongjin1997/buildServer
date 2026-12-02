import { defineComponent, h, type PropType } from 'vue'
import { ElButton } from 'element-plus'
import { useListContext, type Row } from './context'

/**
 * The action cell of a row. While the row is being edited it holds 取消 and 保存 (plus what the page adds through
 * `editing-actions`); a row with unsaved batch changes can be put back; otherwise the page's `actions` slot shows.
 */
export default defineComponent({
  name: 'ListRowActions',
  props: { row: { type: Object as PropType<Row>, required: true } },
  setup(props) {
    const list = useListContext()
    return () => {
      const row = props.row
      const editor = list.editor()
      if (editor?.isEditing(row)) {
        const busy = editor.busy.value
        const readonly = editor.readonly.value
        const batch = editor.batch.active.value
        return [
          list.slots['editing-actions']?.({ row, draft: editor.draft.value, busy }),
          h(ElButton, { size: 'small', disabled: busy, 'data-edit-action': 'cancel', onClick: () => void editor.cancel() }, () => readonly ? '关闭' : '取消'),
          readonly ? undefined : h(ElButton, {
            size: 'small', type: 'primary', loading: busy, disabled: !busy && !editor.saveAllowed.value,
            'data-edit-action': 'save', onClick: () => void editor.save(),
          }, () => batch ? '确定' : '保存'),
        ]
      }
      const actions = list.slots.actions?.({ row })
      if (editor?.batch.active.value && editor.rowDirty(row)) return [
        h(ElButton, { link: true, disabled: editor.batch.busy.value, 'aria-label': '还原此行的修改', onClick: () => editor.batch.revert(row) }, () => '还原'),
        actions,
      ]
      return actions
    }
  },
})
