// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import Login from '../src/views/Login.vue'
import { api } from '../src/api/http'
const { replace, query } = vi.hoisted(() => ({replace: vi.fn(), query: {next: '//external.invalid'}}))
vi.mock('vue-router', () => ({useRoute: () => ({query}), useRouter: () => ({replace})}))
vi.mock('../src/api/http', () => ({api: {post: vi.fn()}, cancelRequests: vi.fn()}))
const wrappers: ReturnType<typeof mount>[] = []
beforeEach(() => vi.clearAllMocks())
afterEach(() => { wrappers.forEach(w => w.unmount()); wrappers.length = 0 })
function setup() { const w = mount(Login, {global: {plugins: [createPinia(), ElementPlus]}}); wrappers.push(w); return w }
it('空表单阻止登录并显示校验错误', async () => {
  const w = setup()
  await w.get('form').trigger('submit'); await flushPromises()
  expect(api.post).not.toHaveBeenCalled()
  expect(w.text()).toContain('请输入用户名')
})
it('合法输入登录后拒绝外部重定向', async () => {
  vi.mocked(api.post).mockResolvedValue({must_change_password: false})
  const w = setup(), inputs = w.findAll('input')
  await inputs[0]!.setValue(' operator '); await inputs[1]!.setValue('  pass  ')
  await w.get('form').trigger('submit'); await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/api/auth/login', {username: 'operator', password: '  pass  '})
  expect(replace).toHaveBeenCalledWith('/')
})
it('初始密码强制进入修改页并携带安全返回地址', async () => {
  vi.mocked(api.post).mockResolvedValue({must_change_password: true})
  const w = setup(), inputs = w.findAll('input')
  await inputs[0]!.setValue('operator'); await inputs[1]!.setValue('pass')
  await w.get('form').trigger('submit'); await flushPromises()
  expect(replace).toHaveBeenCalledWith({path: '/account/password', query: {next: '/'}})
})
