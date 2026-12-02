// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent, nextTick, ref, type Component } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { api } from '../src/api/http'
import DataTable from '../src/components/DataTable.vue'
import type { TableColumn } from '../src/components/dataTable'
import { useRowEditor, type BatchItem } from '../src/composables/list/useRowEditor'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), put: vi.fn() } }))

interface Row { id: number; name: string; enabled: boolean }
interface Draft { name: string; enabled: boolean }
const rows = (count = 3): Row[] => Array.from({ length: count }, (_, i) => ({ id: i + 1, name: '记录' + (i + 1), enabled: true }))
function serve(items: Row[]) {
  vi.mocked(api.get).mockImplementation((async (_path: string, params: { limit?: number; offset?: number } = {}) => {
    const offset = Number(params.offset || 0), limit = Number(params.limit || 20)
    return { items: items.slice(offset, offset + limit), total: items.length }
  }) as typeof api.get)
}

// A page of the kind the application has: columns with editors, an edit action and a selection action.
const Page = defineComponent({
  // The runtime template uses the list untyped; the typed surface is exercised by the pages themselves.
  components: { DataTable: DataTable as unknown as Component },
  props: { saveBatch: { type: Function, default: undefined } },
  setup(props) {
    const editor = useRowEditor<Row, Draft>({
      draft: row => ({ name: row.name, enabled: row.enabled }),
      save: ({ row, draft }) => api.put('/api/rows/' + row.id, { ...draft }),
      saveBatch: props.saveBatch as ((items: BatchItem<Row, Draft>[]) => Promise<Record<string, string> | void>) | undefined,
    })
    const columns: TableColumn<Row, Draft>[] = [
      { field: 'name', title: '名称', editor: {
        type: 'text', required: true, validate: value => String(value).length > 8 ? '名称不超过 8 个字' : undefined,
      } },
      { field: 'enabled', title: '启用', editor: { type: 'switch', label: (row, mode) => mode === 'batch' ? row.name + ' 启用' : '启用' } },
    ]
    const selected = ref<Row[]>([])
    return { editor, columns, selected }
  },
  template: `
    <DataTable endpoint="/api/rows" aria-label="记录" :columns="columns" :editor="editor" v-model:selected="selected"
      :selectable="row => row.id !== 3" selection-noun="条记录">
      <template #operations><button class="batch" @click="editor.batch.start()">批量修改</button></template>
      <template #actions="{ row }"><button class="edit" @click="editor.open(row)">编辑</button></template>
      <template #selection="{ rows }"><button class="remove">删除 {{ rows.length }} 条</button></template>
    </DataTable>`,
})

async function render(props: Record<string, unknown> = {}) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/rows', component: Page, props: () => props }] })
  await router.push('/rows')
  const wrapper = mount(RouterView, { global: { plugins: [router, ElementPlus] }, attachTo: document.body })
  await flushPromises()
  return wrapper
}
const rowAt = (wrapper: Awaited<ReturnType<typeof render>>, n: number) => wrapper.findAll('tbody tr.list-row')[n]!

afterEach(() => {
  vi.restoreAllMocks()
  vi.clearAllMocks()
  document.body.replaceChildren()
})

it('行内编辑：打开后聚焦首个输入，回车保存，保存后收起并闪烁该行、焦点回到触发的操作', async () => {
  serve(rows())
  vi.mocked(api.put).mockResolvedValue({})
  const wrapper = await render()
  try {
    await rowAt(wrapper, 1).get('button.edit').trigger('click')
    await flushPromises()
    const row = rowAt(wrapper, 1)
    expect(row.classes()).toContain('is-editing')
    const input = row.get<HTMLInputElement>('input[aria-label="名称"]')
    expect(document.activeElement).toBe(input.element)
    expect(row.findAll('.row-actions button').map(button => button.text())).toEqual(['取消', '保存'])
    // Only the edited row turns into editors.
    expect(rowAt(wrapper, 0).find('.list-edit').exists()).toBe(false)
    await input.setValue('新名称')
    await input.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/rows/2', { name: '新名称', enabled: true })
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(rowAt(wrapper, 1).classes()).toContain('is-fresh')
    expect(wrapper.find('tbody .list-edit').exists()).toBe(false)
    await nextTick()
    expect(document.activeElement).toBe(rowAt(wrapper, 1).get('button.edit').element)
  } finally { wrapper.unmount() }
})

it('行内编辑：校验信息显示在单元格下并聚焦出错的输入，保存失败保留草稿并在行下提示', async () => {
  serve(rows())
  vi.mocked(api.put).mockRejectedValueOnce(new Error('版本已变化，请刷新'))
  const wrapper = await render()
  try {
    await rowAt(wrapper, 0).get('button.edit').trigger('click')
    await flushPromises()
    const input = rowAt(wrapper, 0).get<HTMLInputElement>('input[aria-label="名称"]')
    await input.setValue('')
    await rowAt(wrapper, 0).get('[data-edit-action="save"]').trigger('click')
    await flushPromises()
    let message = rowAt(wrapper, 0).get('.list-edit-error')
    expect(message.text()).toBe('请填写名称')
    expect(message.attributes('role')).toBe('alert')
    expect(input.attributes('aria-invalid')).toBe('true')
    expect(input.attributes('aria-describedby')).toBe(message.attributes('id'))
    expect(document.activeElement).toBe(input.element)
    await input.setValue('一个过长的记录名称')
    await input.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(rowAt(wrapper, 0).get('.list-edit-error').text()).toBe('名称不超过 8 个字')
    expect(api.put).not.toHaveBeenCalled()

    await input.setValue('合格名称')
    await input.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(rowAt(wrapper, 0).find('.list-edit-error').exists()).toBe(false)
    message = wrapper.get('.list-panel-row .list-row-error')
    expect(message.text()).toContain('版本已变化，请刷新')
    expect(rowAt(wrapper, 0).get<HTMLInputElement>('input[aria-label="名称"]').element.value).toBe('合格名称')
  } finally { wrapper.unmount() }
})

it('Esc 取消：未修改直接收起，修改过先确认，拒绝则继续编辑', async () => {
  serve(rows())
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValueOnce('cancel').mockResolvedValueOnce('confirm' as never)
  const wrapper = await render()
  try {
    await rowAt(wrapper, 0).get('button.edit').trigger('click')
    await flushPromises()
    await rowAt(wrapper, 0).get('input[aria-label="名称"]').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(confirm).not.toHaveBeenCalled()
    expect(wrapper.find('tbody .list-edit').exists()).toBe(false)

    await rowAt(wrapper, 0).get('button.edit').trigger('click')
    await flushPromises()
    await rowAt(wrapper, 0).get('input[aria-label="名称"]').setValue('改过')
    await rowAt(wrapper, 0).get('input[aria-label="名称"]').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(rowAt(wrapper, 0).get<HTMLInputElement>('input[aria-label="名称"]').element.value).toBe('改过')
    // Opening another row asks the same question; agreeing moves the editor.
    await rowAt(wrapper, 1).get('button.edit').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(rowAt(wrapper, 0).find('.list-edit').exists()).toBe(false)
    expect(rowAt(wrapper, 1).find('input[aria-label="名称"]').exists()).toBe(true)
  } finally { wrapper.unmount() }
})

it('键盘：上下键在行间移动焦点，F2 或回车打开编辑，空格勾选可选的行', async () => {
  serve(rows())
  const wrapper = await render()
  try {
    const first = rowAt(wrapper, 0)
    expect(first.attributes('tabindex')).toBe('0')
    expect(rowAt(wrapper, 1).attributes('tabindex')).toBe('-1')
    ;(first.element as HTMLElement).focus()
    await first.trigger('keydown', { key: 'ArrowDown' })
    await nextTick()
    expect(document.activeElement).toBe(rowAt(wrapper, 1).element)
    expect(rowAt(wrapper, 1).attributes('tabindex')).toBe('0')
    await rowAt(wrapper, 1).trigger('keydown', { key: ' ' })
    await flushPromises()
    expect(wrapper.get('[role="toolbar"][aria-label="批量操作"]').text()).toContain('已选择 1 条记录')
    await rowAt(wrapper, 1).trigger('keydown', { key: 'ArrowDown' })
    await rowAt(wrapper, 2).trigger('keydown', { key: ' ' })
    await flushPromises()
    // The third row cannot be selected.
    expect(wrapper.get('[role="toolbar"][aria-label="批量操作"]').text()).toContain('已选择 1 条记录')
    await rowAt(wrapper, 2).trigger('keydown', { key: 'ArrowUp' })
    await nextTick()
    await rowAt(wrapper, 1).trigger('keydown', { key: 'F2' })
    await flushPromises()
    expect(document.activeElement).toBe(rowAt(wrapper, 1).get('input[aria-label="名称"]').element)
    await rowAt(wrapper, 1).get('input[aria-label="名称"]').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    // Opened from the row, the editor gives focus back to the row.
    await nextTick()
    expect(document.activeElement).toBe(rowAt(wrapper, 1).element)
    await rowAt(wrapper, 1).trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(rowAt(wrapper, 1).classes()).toContain('is-editing')
  } finally { wrapper.unmount() }
})

it('选择栏：显示数量与页面操作，取消选择或重新加载后清空', async () => {
  serve(rows())
  const wrapper = await render()
  try {
    for (const box of wrapper.findAll('tbody .is-select .el-checkbox input')) await box.setValue(true)
    await flushPromises()
    const bar = wrapper.get('[role="toolbar"][aria-label="批量操作"]')
    expect(bar.text()).toContain('已选择 2 条记录')
    expect(bar.get('button.remove').text()).toBe('删除 2 条')
    await bar.findAll('button').find(button => button.text() === '取消选择')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="toolbar"][aria-label="批量操作"]').exists()).toBe(false)
    await wrapper.get('thead .el-checkbox input').setValue(true)
    await flushPromises()
    expect(wrapper.get('[role="toolbar"][aria-label="批量操作"]').text()).toContain('已选择 2 条记录')
  } finally { wrapper.unmount() }
})

it('批量修改：单元格直接编辑并标记改动，底部条统计行数；失败的行保留提示，翻页前确认', async () => {
  serve(rows(25))
  const saveBatch = vi.fn(async (items: BatchItem<Row, Draft>[]) => {
    await api.put('/api/rows/batch', items.map(item => ({ id: item.row.id, ...item.draft })))
    return { [items[1]!.key]: '该记录已被删除' }
  })
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValueOnce('cancel').mockResolvedValue('confirm' as never)
  const wrapper = await render({ saveBatch })
  try {
    await wrapper.get('button.batch').trigger('click')
    await flushPromises()
    const bar = wrapper.get('[role="region"][aria-label="批量修改"]')
    expect(bar.text()).toContain('尚无修改')
    expect(wrapper.findAll('tbody input[aria-label="名称"]')).toHaveLength(20)
    await rowAt(wrapper, 0).get('input[aria-label="名称"]').setValue('甲')
    await rowAt(wrapper, 2).get('[aria-label="记录3 启用"]').trigger('click')
    await flushPromises()
    expect(bar.text()).toContain('已修改 2 项')
    expect(rowAt(wrapper, 0).findAll('.list-edit.is-changed')).toHaveLength(1)
    expect(rowAt(wrapper, 2).findAll('.list-edit.is-changed')).toHaveLength(1)
    expect(rowAt(wrapper, 1).find('.list-edit.is-changed').exists()).toBe(false)

    // Paging away would drop the changes: the user is asked, and declining stays on the page.
    await wrapper.get('.list-pager button.btn-next').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(bar.text()).toContain('已修改 2 项')

    await bar.findAll('button').find(button => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/api/rows/batch', [{ id: 1, name: '甲', enabled: true }, { id: 3, name: '记录3', enabled: false }])
    expect(bar.text()).toContain('已修改 1 项')
    expect(bar.text()).toContain('1 项未保存')
    expect(wrapper.get('.list-panel-row .list-row-error').text()).toBe('该记录已被删除')
    expect(rowAt(wrapper, 0).classes()).toContain('is-fresh')
    expect(rowAt(wrapper, 2).findAll('.list-edit.is-changed')).toHaveLength(1)
  } finally { wrapper.unmount() }
})

it('首次加载显示占位行，加载完成后换成记录', async () => {
  let resolve!: (value: { items: Row[]; total: number }) => void
  vi.mocked(api.get).mockImplementationOnce(() => new Promise(done => { resolve = done }) as never)
  const wrapper = await render()
  try {
    expect(wrapper.findAll('tbody tr.is-skeleton')).toHaveLength(6)
    expect(wrapper.find('.el-loading-mask').exists()).toBe(false)
    resolve({ items: rows(2), total: 2 })
    await flushPromises()
    expect(wrapper.find('tbody tr.is-skeleton').exists()).toBe(false)
    expect(wrapper.findAll('tbody tr.list-row')).toHaveLength(2)
  } finally { wrapper.unmount() }
})

it('窄屏卡片：编辑器出现在卡片内，保存和取消在卡片的操作区', async () => {
  serve(rows(2))
  vi.mocked(api.put).mockResolvedValue({})
  vi.spyOn(window, 'matchMedia').mockImplementation(query => ({
    matches: query.includes('max-width: 767px'), media: query, onchange: null,
    addEventListener: () => {}, removeEventListener: () => {}, addListener: () => {}, removeListener: () => {}, dispatchEvent: () => false,
  }) as MediaQueryList)
  const wrapper = await render()
  try {
    expect(wrapper.find('table').exists()).toBe(false)
    const card = () => wrapper.findAll('article.mobile-record')[0]!
    await card().get('button.edit').trigger('click')
    await flushPromises()
    expect(card().classes()).toContain('editing-record')
    const input = card().get<HTMLInputElement>('input[aria-label="名称"]')
    await input.setValue('卡片改名')
    await card().findAll('.row-actions button').find(button => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/rows/1', { name: '卡片改名', enabled: true })
    expect(card().find('.list-edit').exists()).toBe(false)
  } finally { wrapper.unmount() }
})
