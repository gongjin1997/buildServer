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
