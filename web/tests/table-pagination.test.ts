import { effectScope } from 'vue'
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
