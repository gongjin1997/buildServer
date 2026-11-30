// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import ElementPlus, { ElMessage } from 'element-plus'
import { createPinia } from 'pinia'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { confirmAction } from '../src/composables/workflow'
import { useSession } from '../src/stores/session'
import Settings from '../src/views/Settings.vue'
import Accounts from '../src/views/Accounts.vue'

vi.mock('../src/api/http', () => ({
  api: { get: vi.fn(), post: vi.fn(), put: vi.fn(), del: vi.fn(), postForm: vi.fn() },
  ApiError: class ApiError extends Error { status = 0 },
  cancelRequests: vi.fn(),
  optionsFor: vi.fn(),
}))
vi.mock('../src/composables/workflow', async (original) => ({
  ...(await original<typeof import('../src/composables/workflow')>()),
  confirmAction: vi.fn().mockResolvedValue(true),
}))

const settings = {
  version: 3,
  metadata: { build: { updated_at: '2026-11-27T04:00:00Z', updated_by: 'ops' } },
  general: { site_name: '构建平台', deploy_enabled: true },
  registry: {},
  build: { max_concurrent: 2, max_upload_mb: 1024, timeout_seconds: 3600 },
  security: { password_min_length: 10, session_hours: 8, remember_hours: 168, initial_password_hours: 72, max_login_failures: 5, lock_minutes: 15, initial_password_set: true, initial_password_usable: true },
}

async function mountPage(path: string, component: object, permissions = ['settings.manage', 'user.manage', 'platform.admin', 'audit.view']) {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: path.split('?')[0]!, name: path.slice(1).split('?')[0], component, meta: { title: '页面' } },
    { path: '/bindings', component: { template: '<div />' } },
    { path: '/audit', component: { template: '<div />' } },
    { path: '/settings', component: { template: '<div />' } },
  ] })
  const pinia = createPinia()
  useSession(pinia).apply({ id: 1, username: 'admin', permissions, global_permissions: permissions } as unknown as Session)
  await router.push(path)
  const view = mount(RouterView, { attachTo: document.body, global: { plugins: [ElementPlus, router, pinia], stubs: { PageHeader: true } } })
  await flushPromises()
  return { view, router }
}
const button = (root: { findAll: (s: string) => { text: () => string; trigger: (e: string) => Promise<void> }[] }, text: string) =>
  root.findAll('button').find(item => item.text().trim() === text)
// Dialogs render outside the page; look for their buttons inside the open dialog only.
const bodyButton = (text: string) => [...document.body.querySelectorAll('.el-dialog button')].find(item => item.textContent?.trim() === text) as HTMLButtonElement | undefined

afterEach(() => {
  ElMessage.closeAll()
  vi.clearAllMocks()
  document.body.replaceChildren()
})

it('参数设置把三个分区排在同一页，只提交修改过的字段并显示最近修改人', async () => {
  vi.mocked(api.get).mockResolvedValue(structuredClone(settings))
  vi.mocked(api.put).mockResolvedValue({ changed: 2, version: 4 })
  const { view } = await mountPage('/settings', Settings)
  try {
    expect(view.findAll('.settings-section h2').map(h => h.text())).toEqual(['通用设置', '构建配置', '安全策略'])
    expect(view.text()).toContain('最近修改：ops')
    expect(view.find('.settings-savebar').exists()).toBe(false)
    await view.get('input[maxlength="60"]').setValue('交付平台')
    const concurrency = view.get('input[aria-label="最大并发"]')
    await concurrency.setValue('4')
    await concurrency.trigger('change')
    await flushPromises()
    expect(view.get('.settings-savebar').text()).toContain('有 2 项修改尚未保存')
    await view.get('form.settings-sections').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/system/settings', {
      base_version: 3, general: { site_name: '交付平台' }, build: { max_concurrent: 4 },
    })
    expect(confirmAction).not.toHaveBeenCalled()
  } finally { view.unmount() }
})

it('参数设置先在页面校验范围和默认初始密码，关闭发布前要求确认，并展示服务端提醒', async () => {
  vi.mocked(api.get).mockResolvedValue(structuredClone(settings))
  vi.mocked(api.put).mockResolvedValue({ changed: 1, version: 4, warnings: ['现有默认初始密码短于新的最少长度'] })
  const { view } = await mountPage('/settings', Settings)
  try {
    const timeout = view.get('input[aria-label="构建超时"]')
    await timeout.setValue('10')
    await timeout.trigger('change')
    await flushPromises()
    await view.get('input[type="password"]').setValue('short')
    await flushPromises()
    expect(view.text()).toContain('长度须为 10–128 位')
    await view.get('form.settings-sections').trigger('submit')
    await flushPromises()
    expect(api.put).not.toHaveBeenCalled()
    expect(view.text()).toContain('请先修正标出的设置项')

    await button(view, '撤销修改')!.trigger('click')
    await view.get('.el-switch').trigger('click')
    await flushPromises()
    await view.get('form.settings-sections').trigger('submit')
    await flushPromises()
    expect(confirmAction).toHaveBeenCalledWith('确认关闭应用发布功能？', expect.any(String))
    expect(api.put).toHaveBeenCalledWith('/api/system/settings', { base_version: 3, general: { deploy_enabled: false } })
    expect(view.text()).toContain('现有默认初始密码短于新的最少长度')
  } finally { view.unmount() }
})

it('参数设置支持常用推荐值快捷切换、单项还原、随机生成初始密码及不可用密码告警', async () => {
  const unusable = structuredClone(settings)
  unusable.security.initial_password_usable = false
  vi.mocked(api.get).mockResolvedValue(unusable)
  const { view } = await mountPage('/settings', Settings)
  try {
    expect(view.text()).toContain('现有默认初始密码已不符合当前安全策略')
    await button(view, '2 GiB')!.trigger('click')
    await flushPromises()
    expect(view.text()).toContain('原值：1024 MiB')
    expect(view.get('.settings-savebar').text()).toContain('有 1 项修改尚未保存')

    await button(view, '随机生成')!.trigger('click')
    await flushPromises()
    const pwdInput = view.get<HTMLInputElement>('input[type="password"]')
    expect(pwdInput.element.value.length).toBeGreaterThanOrEqual(12)
    expect(view.get('.settings-savebar').text()).toContain('有 2 项修改尚未保存')

    await view.findAll('button').find(item => item.text().includes('还原此项'))!.trigger('click')
    await flushPromises()
    expect(view.get('.settings-savebar').text()).toContain('有 1 项修改尚未保存')
  } finally { view.unmount() }
})

const accounts = {
  items: [
    { id: 1, username: 'admin', display_name: '管理员', email: '', enabled: true, must_change_password: false, platform_admin: true,
      created_at: '2026-11-01T00:00:00Z', updated_at: '2026-11-01T00:00:00Z', last_login_at: '2026-11-27T01:00:00Z', password_changed_at: null,
      session_count: 1, grant_count: 1, roles: ['平台管理员'] },
    { id: 2, username: 'qa-dev', display_name: '开发甲', email: 'dev@example.com', enabled: true, must_change_password: true, platform_admin: false,
      created_at: '2026-11-02T00:00:00Z', updated_at: '2026-11-02T00:00:00Z', last_login_at: null, password_changed_at: null,
      session_count: 0, grant_count: 3, roles: ['项目管理员', '开发者', '部署员'] },
  ],
  total: 2,
  summary: { total: 2, enabled: 2, disabled: 0, password_pending: 1, admins: 1 },
}
function serveAccounts() {
  vi.mocked(api.get).mockImplementation(async (path) => {
    if (path === '/api/users') return structuredClone(accounts) as never
    if (path === '/api/users/initial-password') return { initial_password_set: true, initial_password_usable: true, password_min_length: 10 } as never
    if (path === '/api/bindings') return { items: [], total: 0 } as never
    if (path === '/api/audit') return { items: [], total: 0 } as never
    throw new Error('unexpected ' + path)
  })
}

it('账号列表用状态计数筛选，并合并显示姓名、授权与登录状态', async () => {
  serveAccounts()
  const { view, router } = await mountPage('/users', Accounts)
  try {
    const chips = view.findAll('.status-filter button')
    expect(chips.map(chip => chip.text())).toEqual(['全部2', '已启用2', '已停用0', '待修改密码1', '平台管理员1'])
    const rows = view.findAll('.el-table__body-wrapper tbody tr')
    expect(rows[1]!.text()).toContain('开发甲')
    expect(rows[1]!.text()).toContain('+1')
    expect(rows[1]!.text()).toContain('待改密')
    expect(rows[1]!.text()).toContain('从未登录')
    await chips[2]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.status).toBe('disabled')
    expect(api.get).toHaveBeenLastCalledWith('/api/users', expect.objectContaining({ status: 'disabled' }), expect.anything())
  } finally { view.unmount() }
})

it('重置密码默认随机生成，只显示一次新密码', async () => {
  serveAccounts()
  vi.mocked(api.post).mockResolvedValue({ mode: 'generate', password: 'GeneratedPass2345' })
  const { view } = await mountPage('/users', Accounts)
  try {
    await button(view, '重置密码')!.trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('重置后该账号的所有登录会话与 API 令牌立即失效')
    bodyButton('重置密码')!.click()
    await flushPromises()
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/api/users/2/reset-password', { mode: 'generate' })
    expect(document.body.querySelector('[aria-label="新密码"]')?.textContent).toBe('GeneratedPass2345')
    expect(document.body.textContent).toContain('密码只显示这一次')
  } finally { view.unmount() }
})

it('编辑账号只提交改动的字段，停用前需要确认', async () => {
  serveAccounts()
  vi.mocked(api.put).mockResolvedValue({})
  const { view } = await mountPage('/users', Accounts)
  try {
    await view.findAll('button').filter(item => item.text().trim() === '编辑')[1]!.trigger('click')
    await flushPromises()
    const email = document.body.querySelector<HTMLInputElement>('input[placeholder="name@example.com"]')!
    email.value = 'new@example.com'
    email.dispatchEvent(new Event('input'))
    await flushPromises()
    bodyButton('保存')!.click()
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/users/2', { email: 'new@example.com' })

    vi.mocked(api.put).mockClear()
    const more = view.findAll('button').find(item => item.attributes('aria-label') === '更多 qa-dev 操作')!
    await more.trigger('click')
    await flushPromises()
    ;([...document.body.querySelectorAll('.el-dropdown-menu__item')].find(item => item.textContent?.includes('停用账号')) as HTMLElement).click()
    await flushPromises()
    expect(confirmAction).toHaveBeenCalledWith('停用账号 qa-dev？', expect.stringContaining('立即退出所有会话'))
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/users/2', { enabled: false })
  } finally { view.unmount() }
})
