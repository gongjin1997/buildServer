// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus, { ElMessage, ElMessageBox } from 'element-plus'
import { createPinia } from 'pinia'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { confirmAction } from '../src/composables/workflow'
import { useSession } from '../src/stores/session'
import App from '../src/App.vue'
import Settings from '../src/views/Settings.vue'
import Accounts from '../src/views/Accounts.vue'
import Account from '../src/views/Account.vue'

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
  const view = mount(App, { attachTo: document.body, global: { plugins: [ElementPlus, router, pinia], stubs: { PageHeader: true } } })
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

type PageView = Awaited<ReturnType<typeof mountPage>>['view']
function fieldInput(view: PageView, label: string) {
  const row = view.findAll('.el-form-item').find(item => item.get('label').text() === label)
  if (!row) throw new Error('找不到设置项 ' + label)
  return row.get<HTMLInputElement>('input')
}
const fieldLabels = (view: PageView) => view.findAll('.settings-fields label').map(label => label.text())

it('按 20261127.5 展示三个直接编辑的页签，分类直达与浏览器返回同步', async () => {
  vi.mocked(api.get).mockResolvedValue(structuredClone(settings))
  const { view, router } = await mountPage('/settings?tab=build', Settings)
  try {
    expect(view.get('nav[aria-label="设置分类"]').findAll('button').map(b => b.text())).toEqual(['通用设置', '构建配置', '安全策略'])
    expect(fieldLabels(view)).toEqual(['最大并发', '上传上限（MiB）', '构建超时（秒）'])
    expect(fieldInput(view, '上传上限（MiB）').element.value).toBe('1024')
    expect(view.find('table').exists()).toBe(false)
    expect(view.get('footer button').attributes('disabled')).toBeDefined()
    await button(view, '安全策略')!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.tab).toBe('security')
    expect(fieldLabels(view)).toEqual(['密码最少长度', '会话有效期（小时）', '默认初始密码'])
    expect(fieldInput(view, '默认初始密码').element.value).toBe('')
    router.back()
    await flushPromises()
    expect(view.get('button[aria-current=page]').text()).toBe('构建配置')
    await button(view, '通用设置')!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.tab).toBeUndefined()
    expect(fieldLabels(view)).toEqual(['平台名称', '启用应用发布'])
  } finally { view.unmount() }
})

it('撤销还原当前表单，保存只提交本页已修改的值和读取时的版本', async () => {
  const data = structuredClone(settings)
  vi.mocked(api.get).mockImplementation(async path => path === '/api/auth/me'
    ? { site_name: data.general.site_name, permissions: ['settings.manage'], global_permissions: ['settings.manage'] } as never
    : structuredClone(data) as never)
  vi.mocked(api.put).mockImplementationOnce(async () => {
    data.general.site_name = '交付平台'
    data.version++
    return { changed: 1, version: data.version } as never
  })
  const { view } = await mountPage('/settings', Settings)
  try {
    const input = fieldInput(view, '平台名称')
    await input.setValue('待撤销')
    await button(view, '撤销修改')!.trigger('click')
    expect(input.element.value).toBe('构建平台')
    expect(view.get('footer button').attributes('disabled')).toBeDefined()
    await input.setValue('交付平台')
    await button(view, '保存设置')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/system/settings', { base_version: 3, general: { site_name: '交付平台' } })
    expect(view.get('footer button').attributes('disabled')).toBeDefined()
    expect(input.element.value).toBe('交付平台')
    expect(document.title).toBe('页面 · 交付平台')
  } finally { view.unmount() }
})

it('有未保存的修改时切换分类需要确认，取消保留输入，确认后还原', async () => {
  vi.mocked(api.get).mockResolvedValue(structuredClone(settings))
  const prompt = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValueOnce('cancel')
  const { view, router } = await mountPage('/settings', Settings)
  try {
    await fieldInput(view, '平台名称').setValue('待核对')
    await button(view, '构建配置')!.trigger('click')
    await flushPromises()
    expect(prompt).toHaveBeenCalledOnce()
    expect(fieldInput(view, '平台名称').element.value).toBe('待核对')
    await button(view, '构建配置')!.trigger('click')
    await flushPromises()
    const confirmDiscard = [...document.body.querySelectorAll<HTMLButtonElement>('.el-message-box__btns button')].find(item => item.textContent?.trim() === '确认')
    expect(confirmDiscard).toBeDefined()
    confirmDiscard!.click()
    await flushPromises()
    expect(router.currentRoute.value.query.tab).toBe('build')
    await button(view, '通用设置')!.trigger('click')
    await flushPromises()
    expect(fieldInput(view, '平台名称').element.value).toBe(settings.general.site_name)
    expect(api.put).not.toHaveBeenCalled()
  } finally { prompt.mockRestore(); view.unmount() }
})

it('保留现行密码基线及服务端提醒，保存可见安全参数时保留已有密码和其他安全设置', async () => {
  const data = structuredClone(settings)
  vi.mocked(api.get).mockImplementation(async () => structuredClone(data) as never)
  const warning = '现有默认初始密码短于新的最少长度，新增或导入账号前请重新设置'
  vi.mocked(api.put).mockImplementationOnce(async () => {
    data.security.password_min_length = 16
    data.security.initial_password_usable = false
    data.version++
    return { changed: 1, version: data.version, warnings: [warning] } as never
  })
  const { view } = await mountPage('/settings?tab=security', Settings)
  try {
    const length = fieldInput(view, '密码最少长度')
    expect(length.attributes('aria-valuemin')).toBe('10')
    await length.setValue('16')
    await length.trigger('change')
    await button(view, '保存设置')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/system/settings', { base_version: 3, security: { password_min_length: 16 } })
    expect(view.text()).toContain(warning)
    expect(view.text()).toContain('当前默认初始密码不可用，请填写新密码。')
    expect(fieldInput(view, '默认初始密码').element.value).toBe('')
  } finally { view.unmount() }
})

it('关闭发布前二次确认，版本冲突保留草稿并展示服务端原因', async () => {
  vi.mocked(api.get).mockResolvedValue(structuredClone(settings))
  vi.mocked(api.put).mockRejectedValueOnce(new Error('设置已更新，请刷新后再保存'))
  const { view } = await mountPage('/settings', Settings)
  try {
    await view.get('.el-switch').trigger('click')
    vi.mocked(confirmAction).mockResolvedValueOnce(false)
    await button(view, '保存设置')!.trigger('click')
    await flushPromises()
    expect(confirmAction).toHaveBeenCalledWith('确认关闭应用发布功能？', expect.any(String))
    expect(api.put).not.toHaveBeenCalled()
    await button(view, '保存设置')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/system/settings', { base_version: 3, general: { deploy_enabled: false } })
    expect(view.text()).toContain('设置已更新，请刷新后再保存')
    expect(view.get('input[role=switch]').attributes('aria-checked')).toBe('false')
    expect(button(view, '撤销修改')).toBeDefined()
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
    if (path === '/api/users/2/access') return structuredClone(access) as never
    if (path === '/api/bindings/candidates') return structuredClone(grantCandidates) as never
    throw new Error('unexpected ' + path)
  })
}
const access = {
  enabled: true, platform_admin: false,
  grants: [
    { id: 4, role: 'developer', role_name: '开发者', scope_type: 'project', scope_id: 3, scope_name: '结算项目', namespace_count: 0, production: false,
      production_only: false, expires_at: null, expiring: false, effective: true, capabilities: ['上传文件并构建镜像', '查看发布记录'], production_blocked: [] },
    { id: 5, role: 'deployer', role_name: '部署员', scope_type: 'environment', scope_id: 12, scope_name: 'PROD', namespace_count: 2, production: true,
      production_only: false, expires_at: null, expiring: false, effective: true, capabilities: ['发布部署单元', '运维部署单元（重启、中止滚动）'],
      production_blocked: ['运维部署单元（重启、中止滚动）'] },
  ],
}
const grantCandidates = {
  accounts: [{ id: 2, username: 'qa-dev', display_name: '开发甲' }, { id: 1, username: 'admin', display_name: '管理员' }],
  roles: [{ code: 'developer', name: '开发者', description: '构建非生产镜像', scope_type: 'project', scopes: ['project'], builtin: true,
    production_only: false, permissions: ['build.run'], capabilities: ['上传文件并构建镜像'] }],
  targets: { project: [{ id: 3, name: '结算项目' }], environment: [], namespace: [] },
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

it('账号详情展示按范围分组的权限概览，生产环境中缺少的生产授权单独提示，可就地新增授权', async () => {
  serveAccounts()
  const { view } = await mountPage('/users', Accounts)
  try {
    await view.findAll('.account-cell').find(cell => cell.text().includes('qa-dev'))!.trigger('click')
    await flushPromises()
    const drawer = document.body.querySelector('.account-drawer')!
    expect(drawer.textContent).toContain('项目 · 构建')
    expect(drawer.textContent).toContain('环境 · PROD（2 个命名空间）')
    expect(drawer.querySelector('.access-blocked')?.textContent).toContain('运维部署单元（重启、中止滚动）还需对应的生产授权')
    ;[...drawer.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.trim() === '新增授权')!.click()
    await flushPromises()
    expect(document.body.querySelector('.el-dialog')?.textContent).toContain('开发甲 / qa-dev')
  } finally { view.unmount() }
})

it('账号列表可勾选多个账号后一次授权', async () => {
  serveAccounts()
  const { view } = await mountPage('/users', Accounts)
  try {
    for (const box of view.findAll('.el-table__body-wrapper tbody tr .el-checkbox input')) await box.setValue(true)
    await flushPromises()
    expect(view.get('.accounts-batch').text()).toContain('已选择 2 个账号')
    await view.get('.accounts-batch').findAll('button').find(b => b.text().trim() === '为所选账号授权')!.trigger('click')
    await flushPromises()
    const dialog = document.body.querySelector('.el-dialog')!
    expect(dialog.textContent).toContain('开发甲 / qa-dev')
    expect(dialog.textContent).toContain('管理员 / admin')
  } finally { view.unmount() }
})

it('个人账号的我的权限列出本人授权与生产提示', async () => {
  vi.mocked(api.get).mockImplementation(async (path) => {
    if (path === '/api/account/access') return structuredClone(access) as never
    return { items: [], total: 0 } as never
  })
  const { view } = await mountPage('/account?tab=access', Account, [])
  try {
    expect(view.text()).toContain('我的权限')
    expect(view.text()).toContain('开发者')
    expect(view.text()).toContain('上传文件并构建镜像')
    expect(view.text()).toContain('如需调整权限，请联系平台管理员')
    expect(api.get).toHaveBeenCalledWith('/api/account/access')
  } finally { view.unmount() }
})
