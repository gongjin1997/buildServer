// @vitest-environment happy-dom
import { defineComponent, h, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { ApiError, request } from '../src/api/http'
import type { ServiceRuntimeView } from '../src/api/kubernetes'
import { useServiceRuntime } from '../src/composables/useServiceRuntime'

vi.mock('../src/api/http', async original => ({ ...await original<typeof import('../src/api/http')>(), request: vi.fn() }))

it('切换单元后忽略迟到响应，临时网络错误保留结果，权限撤销后清除结果', async () => {
  const id = ref(1)
  const enabled = ref(true)
  let complete!: (value: ServiceRuntimeView) => void
  vi.mocked(request).mockImplementationOnce(() => new Promise<ServiceRuntimeView>(resolve => { complete = resolve }))
  const view = mount(defineComponent({ setup() {
    const state = useServiceRuntime(id, enabled)
    return () => h('div', [
      h('span', state.runtime.value?.namespace ?? ''),
      h('p', state.error.value),
      h('button', { onClick: state.refresh }, '刷新'),
    ])
  } }))
  try {
    const first = vi.mocked(request).mock.calls[0][1]?.signal
    vi.mocked(request).mockResolvedValueOnce({ namespace: 'current' })
    id.value = 2
    await nextTick()
    await flushPromises()
    expect(first?.aborted).toBe(true)
    complete({ namespace: 'stale' })
    await flushPromises()
    expect(view.get('span').text()).toBe('current')
    vi.mocked(request).mockRejectedValueOnce(new Error('测试网络中断'))
    await view.get('button').trigger('click')
    await flushPromises()
    expect(view.get('span').text()).toBe('current')
    vi.mocked(request).mockRejectedValueOnce(new ApiError(403, '当前账号无权查看'))
    await view.get('button').trigger('click')
    await flushPromises()
    expect(view.get('span').text()).toBe('')
    expect(view.get('p').text()).toContain('当前账号无权查看')
  } finally { view.unmount(); vi.resetAllMocks() }
})
