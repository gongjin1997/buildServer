// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import ElementPlus from 'element-plus'
import WorkspaceSearch from '../src/components/WorkspaceSearch.vue'
import type { WorkspaceSearchResult } from '../src/api/generated'

const { get, push } = vi.hoisted(() => ({ get: vi.fn(), push: vi.fn() }))
vi.mock('../src/api/http', () => ({ api: { get } }))
vi.mock('vue-router', () => ({ useRoute: () => ({ fullPath: '/workbench' }), useRouter: () => ({ push }) }))

const mountSearch = () => mount(WorkspaceSearch, { attachTo: document.body, global: { plugins: [ElementPlus] } })
afterEach(() => {
  vi.useRealTimers()
  vi.clearAllMocks()
})

it('在常驻输入框查询，较早的回包不能覆盖新结果，键盘可以选择同名服务', async () => {
  vi.useFakeTimers()
  const pending: Array<(r: WorkspaceSearchResult) => void> = []
  get.mockImplementation(() => new Promise(resolve => pending.push(resolve)))
  push.mockResolvedValue(undefined)
  const w = mountSearch()
  try {
    const input = w.get('input')
    expect(input.attributes('role')).toBe('combobox')
    expect(w.find('[role=dialog]').exists()).toBe(false)
    expect(input.attributes('aria-expanded')).toBe('false')
    await input.setValue('旧')
    await vi.advanceTimersByTimeAsync(240)
    const firstSignal = get.mock.calls[0]![2] as AbortSignal
    await input.setValue('新')
    expect(firstSignal.aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(240)
    pending[1]!({ items: [
      { kind: 'service', id: 8, name: '同名服务', namespace_name: '测试一' },
      { kind: 'service', id: 9, name: '同名服务', namespace_name: '测试二' },
    ] })
    pending[0]!({ items: [{ kind: 'service', id: 7, name: '较早结果' }] })
    await Promise.resolve()
    await nextTick()
    expect(w.text()).not.toContain('较早结果')
    expect(w.findAll('[role=option]')).toHaveLength(2)
    await input.trigger('keydown', { key: 'ArrowDown' })
    await input.trigger('keydown', { key: 'Enter' })
    expect(push).toHaveBeenCalledWith('/services/9')
    await nextTick()
    expect(input.attributes('aria-expanded')).toBe('false')
    expect(input.element.value).toBe('')
  } finally { w.unmount() }
})

it('斜杠聚焦输入框，Esc 和点击页面关闭建议，中文输入法不会触发跳转', async () => {
  vi.useFakeTimers()
  get.mockResolvedValue({ items: [{ kind: 'environment', id: 3, name: '联调' }] })
  const w = mountSearch()
  const other = document.createElement('textarea')
  document.body.append(other)
  try {
    const input = w.get('input')
    other.focus()
    other.dispatchEvent(new KeyboardEvent('keydown', { key: '/', bubbles: true }))
    expect(document.activeElement).toBe(other)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '/' }))
    await nextTick()
    expect(document.activeElement).toBe(input.element)
    await input.setValue('联调')
    await vi.advanceTimersByTimeAsync(240)
    await input.trigger('keydown', { key: 'Enter', keyCode: 229 })
    expect(push).not.toHaveBeenCalled()
    await input.trigger('keydown', { key: 'Escape' })
    expect(input.attributes('aria-expanded')).toBe('false')
    expect(input.element.value).toBe('联调')
    await input.trigger('keydown', { key: 'ArrowDown' })
    await vi.advanceTimersByTimeAsync(240)
    expect(input.attributes('aria-expanded')).toBe('true')
    other.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(input.attributes('aria-expanded')).toBe('false')
  } finally {
    other.remove()
    w.unmount()
  }
})
