// @vitest-environment happy-dom
import { expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'

const clear = vi.fn()
const alert = vi.fn().mockResolvedValue(undefined)
vi.mock('element-plus', () => ({ ElMessageBox: { alert } }))
vi.mock('../src/stores/session', () => ({
  useSession: () => ({ clear, loaded: true, user: { username: 'u' }, siteName: 'SWR', can: () => true, global: () => true }),
}))

it('会话过期被未保存草稿拦下时只提示一次，不先清空会话；到达登录页后才清空', async () => {
  setActivePinia(createPinia())
  const { router } = await import('../src/router/index')
  router.addRoute({ path: '/draft-page', component: { template: '<div />' } })
  await router.push('/draft-page')
  let blocked = true
  router.beforeEach((to) => !(blocked && to.path === '/login'))
  window.dispatchEvent(new Event('swr-v4:expired'))
  window.dispatchEvent(new Event('swr-v4:expired'))
  await flushPromises()
  expect(alert).toHaveBeenCalledTimes(1)
  expect(clear).not.toHaveBeenCalled()
  expect(router.currentRoute.value.path).toBe('/draft-page')
  window.dispatchEvent(new Event('swr-v4:expired'))
  await flushPromises()
  expect(alert).toHaveBeenCalledTimes(1)
  blocked = false
  await router.push('/login')
  expect(clear).toHaveBeenCalledTimes(1)
})
