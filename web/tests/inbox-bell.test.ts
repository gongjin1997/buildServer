// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { useSession } from '../src/stores/session'
import InboxBell from '../src/components/InboxBell.vue'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn() }, cancelRequests: vi.fn() }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
afterEach(() => { vi.useRealTimers(); vi.clearAllMocks() })

it('待办铃铛按 30 秒轮询审批数，审批变化事件立即刷新，失去发布权限后停止并清零', async () => {
  vi.useFakeTimers()
  const pinia = createPinia(); setActivePinia(pinia)
  const session = useSession()
  session.apply({ deploy_enabled: true, permissions: ['deploy.view'], global_permissions: ['deploy.view'] } as unknown as Session)
  vi.mocked(api.get).mockResolvedValue({ items: [], total: 3 })
  const wrapper = mount(InboxBell, { global: { plugins: [pinia, ElementPlus] } })
  await flushPromises()
  expect(api.get).toHaveBeenCalledTimes(1)
  expect(wrapper.find('button').attributes('aria-label')).toBe('待办中心，3 项待审批')
  await vi.advanceTimersByTimeAsync(30_000)
  expect(api.get).toHaveBeenCalledTimes(2)
  vi.mocked(api.get).mockResolvedValue({ items: [], total: 1 })
  window.dispatchEvent(new Event('swr-v4:inbox-changed'))
  await flushPromises()
  expect(api.get).toHaveBeenCalledTimes(3)
  expect(wrapper.find('button').attributes('aria-label')).toBe('待办中心，1 项待审批')
  session.apply({ deploy_enabled: false, permissions: [], global_permissions: [] } as unknown as Session)
  await flushPromises()
  await vi.advanceTimersByTimeAsync(60_000)
  expect(api.get).toHaveBeenCalledTimes(3)
  expect(wrapper.find('button').exists()).toBe(false)
  wrapper.unmount()
})
