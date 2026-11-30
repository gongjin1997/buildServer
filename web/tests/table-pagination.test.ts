// @vitest-environment happy-dom
import { effectScope } from 'vue'
import { mount } from '@vue/test-utils'
import { ElPagination } from 'element-plus'
import ListPager from '@/components/ListPager.vue'
import { expect, it, vi } from 'vitest'
import { useTable } from '@/composables/useTable'

it('末页记录全部回收后补读实际最后一页，并给路由返回修正页码', async () => {
  const get = vi.fn()
    .mockResolvedValueOnce({ items: [], total: 39 })
    .mockResolvedValueOnce({ items: [{ id: 21 }], total: 39 })
  const scope = effectScope()
  const table = scope.run(() => useTable(get))!
  try {
    table.page.value = 3
    expect(await table.load({ q: '订单' })).toBe(2)
    expect(get.mock.calls.map(([params]) => params)).toEqual([
      { q: '订单', limit: 20, offset: 40 }, { q: '订单', limit: 20, offset: 20 },
    ])
    expect(table.rows.value).toEqual([{ id: 21 }])
    get.mockResolvedValueOnce({ items: [], total: 0 })
    expect(await table.load()).toBe(1)
    expect(table.total.value).toBe(0)
  } finally { scope.stop() }
})

it('静默刷新保留现有行且不闪烁加载态，失败时保留已有记录', async () => {
  let resolveSecond!: (value: { items: { id: number }[]; total: number }) => void
  const get = vi.fn()
    .mockResolvedValueOnce({ items: [{ id: 1 }], total: 1 })
    .mockImplementationOnce(() => new Promise((r) => { resolveSecond = r }))
    .mockRejectedValueOnce(new Error('网络波动'))
  const scope = effectScope()
  const table = scope.run(() => useTable(get))!
  try {
    await table.load()
    expect(table.rows.value).toEqual([{ id: 1 }])
    const pending = table.load({}, true)
    expect(table.loading.value).toBe(false)
    resolveSecond({ items: [{ id: 2 }], total: 1 })
    await pending
    expect(table.rows.value).toEqual([{ id: 2 }])
    await table.load({}, true)
    expect(table.rows.value).toEqual([{ id: 2 }])
    expect(table.error.value).toBe('网络波动')
  } finally { scope.stop() }
})

it('按实际每页条数翻页，路由拒绝时保留原页，并允许恢复较小的每页条数', async () => {
  const pager = mount(ListPager, {
    props: { page: 1, size: 10, pageSizes: [10, 20, 50], total: 15 },
    global: { components: { ElPagination } },
  })
  try {
    await pager.get('button.btn-next').trigger('click')
    expect(pager.emitted('change')).toEqual([[2, 10]])
    expect(pager.get('button.btn-prev').attributes('disabled')).toBeDefined()
    await pager.setProps({ page: 2 })
    expect(pager.text()).toContain('11–15')
    const select = pager.get<HTMLSelectElement>('select')
    await select.setValue('50')
    expect(pager.emitted('change')?.at(-1)).toEqual([1, 50])
    expect(select.element.value).toBe('10')
    await pager.setProps({ page: 1, size: 50 })
    expect(pager.find('button.btn-next').exists()).toBe(false)
    await select.setValue('10')
    expect(pager.emitted('change')?.at(-1)).toEqual([1, 10])
  } finally { pager.unmount() }
})

it('跳页输入修正到实际边界，单页和空结果省略多余控件', async () => {
  const pager = mount(ListPager, {
    props: { page: 2, size: 20, total: 53 }, global: { components: { ElPagination } },
  })
  try {
    const jump = pager.get<HTMLInputElement>('input[aria-label="跳转页码"]')
    await jump.setValue('999')
    expect(pager.emitted('change')).toEqual([[3, 20]])
    await jump.setValue('0')
    expect(pager.emitted('change')?.at(-1)).toEqual([1, 20])
    await pager.setProps({ total: 12, page: 1 })
    expect(pager.text()).toContain('共 12 条')
    expect(pager.find('select').exists()).toBe(false)
    await pager.setProps({ total: 0 })
    expect(pager.find('nav').exists()).toBe(false)
  } finally { pager.unmount() }
})
