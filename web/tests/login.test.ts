// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import Login from '../src/views/Login.vue'
import { api } from '../src/api/http'
const { replace, query } = vi.hoisted(() => ({replace: vi.fn(), query: {next: '//external.invalid'}}))
vi.mock('vue-router', () => ({useRoute: () => ({query}), useRouter: () => ({replace})}))
vi.mock('../src/api/http', () => ({api: {get: vi.fn(), post: vi.fn()}, cancelRequests: vi.fn()}))
const wrappers: ReturnType<typeof mount>[] = []
beforeEach(() => vi.clearAllMocks())
afterEach(() => { wrappers.forEach(w => w.unmount()); wrappers.length = 0 })
// Element Plus debounces the form item error state by 100ms before rendering the message.
const settle = () => new Promise(resolve => setTimeout(resolve, 150))
function setup() { const w = mount(Login, {global: {plugins: [createPinia(), ElementPlus]}}); wrappers.push(w); return w }
it('空表单阻止登录并显示校验错误', async () => {
  const w = setup()
  await w.get('form').trigger('submit'); await settle()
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
it('空表单同时在两个字段下给出提示，不弹顶部告警', async () => {
  const w = setup()
  await w.get('form').trigger('submit'); await settle()
  expect(w.findAll('.el-form-item__error').map(e => e.text())).toEqual(['请输入用户名', '请输入密码'])
  expect(w.find('.el-alert').exists()).toBe(false)
  await w.findAll('input')[0]!.setValue('operator'); await settle()
  expect(w.findAll('.el-form-item__error').map(e => e.text())).toEqual(['请输入密码'])
})
it('只填空格的用户名按未填写处理', async () => {
  const w = setup(), inputs = w.findAll('input')
  await inputs[0]!.setValue('   '); await inputs[1]!.setValue('pass')
  await w.get('form').trigger('submit'); await settle()
  expect(api.post).not.toHaveBeenCalled()
  expect(w.get('.el-form-item__error').text()).toBe('请输入用户名')
})
it('服务端拒绝时在表单上方显示原因', async () => {
  vi.mocked(api.post).mockRejectedValue(new Error('用户名或密码错误'))
  const w = setup(), inputs = w.findAll('input')
  await inputs[0]!.setValue('operator'); await inputs[1]!.setValue('wrong')
  await w.get('form').trigger('submit'); await flushPromises()
  expect(w.get('.el-alert').text()).toContain('用户名或密码错误')
  expect(replace).not.toHaveBeenCalled()
})
it('密码框检测到大写锁定时提示，失焦后隐藏', async () => {
  const w = setup(), password = w.findAll('input')[1]!
  const event = new KeyboardEvent('keyup', {key: 'A'})
  Object.defineProperty(event, 'getModifierState', {value: (key: string) => key === 'CapsLock'})
  password.element.dispatchEvent(event); await flushPromises()
  expect(w.get('.login-caps').text()).toBe('大写锁定已开启')
  await password.trigger('blur')
  expect(w.find('.login-caps').exists()).toBe(false)
})
it('只展示平台名称和登录表单，不显示版本与说明文字', async () => {
  vi.mocked(api.get).mockResolvedValue({site_name: '交付平台', version: '4.0.0-test'})
  const w = setup(); await flushPromises()
  expect(api.get).toHaveBeenCalledWith('/api/auth/config')
  expect(w.get('h1').text()).toBe('交付平台')
  expect(w.text()).not.toContain('4.0.0-test')
  expect(w.text()).not.toContain('版本')
  expect(w.findAll('input').map(input => input.attributes('aria-label'))).toEqual(['用户名', '密码'])
})
