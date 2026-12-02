import { defineComponent, h, type PropType } from 'vue'
import { ElButton } from 'element-plus'
import { useListContext, type Row } from './context'

/** What opens under a row: the save error of the row, the page's editor form, or the page's detail panel. */
export default defineComponent({
  name: 'ListRowPanel',
  props: { row: { type: Object as PropType<Row>, required: true } },
  setup(props) {
    const list = useListContext()
    return () => {
      const row = props.row
      const editor = list.editor()
      const editing = !!editor?.isEditing(row)
      const error = editor?.rowError(row)
      const form = editing ? list.slots['row-editor']?.({ row, draft: editor!.draft.value, busy: editor!.busy.value }) : undefined
      const detail = list.detailKey() === list.keyOf(row) ? list.slots['row-detail']?.({ row }) : undefined
      const busy = !!editor?.busy.value
      const readonly = !!editor?.readonly.value
      // A form can be taller than the screen: its actions follow the last field as well as the row.
      const footer = form ? h('footer', { class: 'record-editor-actions' }, [
        h(ElButton, { disabled: busy, onClick: () => void editor!.cancel() }, () => readonly ? '关闭' : '取消'),
        readonly ? undefined : h(ElButton, {
          type: 'primary', loading: busy, disabled: !busy && !editor!.saveAllowed.value, onClick: () => void editor!.save(),
        }, () => editor!.batch.active.value ? '确定' : '保存'),
        readonly ? undefined : h('span', { class: 'muted' }, 'Ctrl + 回车保存，Esc 取消'),
      ]) : undefined
      return h('div', {
        class: ['table-record-editor', { 'is-error-only': !form && !detail }],
        'data-panel-for': list.keyOf(row),
        onKeydown: editing ? editor!.onKeydown : undefined,
      }, [
        error ? h('p', { class: 'list-row-error', role: 'alert' }, error) : undefined,
        form,
        footer,
        detail,
      ])
    }
  },
})
