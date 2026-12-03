// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import ElementPlus, { ElMessage } from 'element-plus'
import { createPinia } from 'pinia'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { downloadFile } from '../src/domain/download'
import { useSession } from '../src/stores/session'
import Roles from '../src/views/Roles.vue'
import AccessGrants from '../src/views/AccessGrants.vue'
import PlatformAudit from '../src/views/PlatformAudit.vue'
import RecycleBin from '../src/views/RecycleBin.vue'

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
vi.mock('../src/domain/download', () => ({ downloadFile: vi.fn() }))

const everyone = ['role.manage', 'user.manage', 'platform.admin', 'audit.view', 'settings.manage', 'project.manage', 'app.view', 'job.view']
async function mountPage(path: string, component: object, permissions = everyone) {
  const route = path.split('?')[0]!
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: route, component, meta: { title: '页面' } },
    ...['/bindings', '/audit', '/roles', '/settings', '/connections'].filter(p => p !== route).map(p => ({ path: p, component: { template: '<div />' } })),
  ] })
  const pinia = createPinia()
  useSession(pinia).apply({ id: 1, username: 'admin', permissions, global_permissions: permissions, deploy_enabled: true } as unknown as Session)
  await router.push(path)
  const view = mount(RouterView, { attachTo: document.body, global: { plugins: [ElementPlus, router, pinia], stubs: { PageHeader: true } } })
  await flushPromises()
  return { view, router }
}
const dialogButton = (text: string) => [...document.body.querySelectorAll('.el-dialog button')].find(item => item.textContent?.trim() === text) as HTMLButtonElement | undefined
function typeInto(selector: string, value: string) {
  const input = document.body.querySelector<HTMLInputElement>(selector)!
  input.value = value
  input.dispatchEvent(new Event('input'))
}

afterEach(() => {
  ElMessage.closeAll()
  vi.clearAllMocks()
  document.body.replaceChildren()
})

const catalog = {
  permission_groups: [{ code: 'project', label: '项目与应用' }, { code: 'build', label: '镜像构建' }],
  permission_catalog: {
    'project.view': { code: 'project.view', label: '查看项目', group: 'project', scopes: ['global', 'project'], implies: [], grantable: true },
    'app.view': { code: 'app.view', label: '查看应用和版本', group: 'project', scopes: ['global', 'project'], implies: ['project.view'], grantable: true },
    'app.manage': { code: 'app.manage', label: '新建、修改、删除应用', group: 'project', scopes: ['global', 'project'], implies: ['app.view'], grantable: true },
    'job.view': { code: 'job.view', label: '查看构建记录和日志', group: 'build', scopes: ['global', 'project'], implies: ['project.view'], grantable: true },
  },
  items: [
    { code: 'project_viewer', name: '项目只读', scope_type: 'project', permissions: ['app.view', 'job.view', 'project.view'], effective_permissions: ['app.view', 'job.view', 'project.view'],
      permission_count: 3, description: '只读查看项目', builtin: true, enabled: true, grant_count: 4, account_count: 3 },
    { id: 7, code: 'finance-viewer', name: '财务观察员', scope_type: 'project', permissions: ['app.view'], effective_permissions: ['app.view', 'project.view'],
      permission_count: 2, description: '', builtin: false, enabled: true, grant_count: 0, account_count: 0 },
  ],
  total: 2,
}

it('角色页按构建、发布、生产分组列出角色，右侧展示分组权限；内置角色可授予和复制', async () => {
  vi.mocked(api.get).mockResolvedValue(structuredClone(catalog))
  const { view, router } = await mountPage('/roles', Roles)
  try {
    expect(view.find('.roles-group h3').text()).toBe('构建按项目授权2')
    expect(view.get('.role-detail h2').text()).toBe('项目只读')
    expect(view.get('.role-facts').text()).toContain('3 个账号 · 4 项授权')
    expect(view.findAll('.permission-group li.granted')).toHaveLength(3)
    expect(view.findAll('.role-detail-actions button').map(b => b.text().trim())).toEqual(['授予此角色', '复制为新角色'])
    await view.findAll('.role-item')[1]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.role).toBe('finance-viewer')
    expect(view.findAll('.role-detail-actions button').map(b => b.text().trim())).toContain('编辑')
    expect(view.get('.permission-implied').text()).toBe('隐含')
  } finally { view.unmount() }
})

it('新增角色时隐含权限自动勾选且只提交显式选择', async () => {
  vi.mocked(api.get).mockResolvedValue(structuredClone(catalog))
  vi.mocked(api.post).mockResolvedValue({ id: 9, code: 'release-dev' })
  const { view } = await mountPage('/roles', Roles)
  try {
    await view.get('button[aria-label="新增角色"]').trigger('click')
    await flushPromises()
    typeInto('.el-dialog input[placeholder="例如：财务项目观察员"]', '发布开发')
    typeInto('.el-dialog input[placeholder="例如：finance-viewer"]', 'release-dev')
    await flushPromises()
    const manage = [...document.body.querySelectorAll('.el-dialog .permission-group li')].find(li => li.textContent?.includes('新建、修改、删除应用'))!
    ;(manage.querySelector('input') as HTMLInputElement).click()
    await flushPromises()
    const viewRow = [...document.body.querySelectorAll('.el-dialog .permission-group li')].find(li => li.textContent?.includes('查看应用和版本'))!
    expect(viewRow.querySelector<HTMLInputElement>('input')!.checked).toBe(true)
    expect(viewRow.querySelector<HTMLInputElement>('input')!.disabled).toBe(true)
    dialogButton('创建角色')!.click()
    await flushPromises()
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/api/roles', {
      code: 'release-dev', name: '发布开发', scope_type: 'project', description: '', enabled: true, permissions: ['app.manage'],
    })
  } finally { view.unmount() }
})

const candidates = {
  accounts: [{ id: 5, username: 'qa-a', display_name: '甲' }, { id: 6, username: 'qa-b' }, { id: 8, username: 'qa-c' }],
  roles: [
    { code: 'auditor', name: '全局只读', description: '只读查看全平台', scope_type: 'global', scopes: ['global'], builtin: true,
      production_only: false, permissions: ['app.view'], capabilities: ['查看应用和版本'] },
    { code: 'project_viewer', name: '项目只读', description: '只读查看项目', scope_type: 'project', scopes: ['project'], builtin: true,
      production_only: false, permissions: ['app.view', 'project.view'], capabilities: ['查看项目', '查看应用和版本'] },
    { code: 'deployer', name: '部署员', description: '发布非生产部署单元', scope_type: 'namespace', scopes: ['environment', 'namespace'], builtin: true,
      production_only: false, permissions: ['deploy.view', 'service.deploy'], capabilities: ['发布部署单元', '查看发布记录'], app_scoped: true, limited_dropped: ['运维部署单元'] },
    { code: 'namespace_viewer', name: '环境只读', description: '查看命名空间与发布记录', scope_type: 'namespace', scopes: ['environment', 'namespace'], builtin: true,
      production_only: false, permissions: ['deploy.view', 'namespace.view'], capabilities: ['查看命名空间', '查看发布记录'] },
    { code: 'production_deployer', name: '生产部署员', description: '在获授权的生产环境提交发布', scope_type: 'namespace', scopes: ['environment', 'namespace'],
      builtin: true, production_only: true, permissions: ['production.deploy', 'service.deploy'], capabilities: ['发布部署单元', '提交生产发布'], app_scoped: true },
  ],
  targets: {
    project: [{ id: 3, name: '结算项目' }],
    environment: [{ id: 11, name: 'SIT15', tier: 'test', production: false, namespace_count: 2 }, { id: 12, name: 'PROD', tier: 'prod', production: true, namespace_count: 1 }],
    namespace: [{ id: 21, name: 'apps', cluster_name: 'cce-a', environment_name: 'SIT15', environment_id: 11, production: false },
      { id: 22, name: 'jobs', cluster_name: 'cce-a', environment_name: 'SIT15', environment_id: 11, production: false }],
  },
  apps: [{ id: 41, name: 'orders', display_name: '订单', project_id: 3, project_name: '结算项目' }, { id: 42, name: 'billing', display_name: '', project_id: 3, project_name: '结算项目' }],
}
const grants = {
  items: [
    { id: 9, subject_id: 5, username: 'qa-a', display_name: '甲', role: 'project_viewer', role_name: '项目只读', scope_type: 'project', scope_id: 3,
      scope_name: '结算项目', status: 'active', expiring: true, expires_at: new Date(Date.now() + 2 * 86400000).toISOString(), capabilities: ['查看项目'],
      created_at: '2026-11-20T00:00:00Z', created_by_name: 'admin', note: '临时', can_revoke: true, can_update: true, limits: {} },
    { id: 10, subject_id: 6, username: 'qa-b', role: 'deployer', role_name: '部署员', scope_type: 'environment', scope_id: 11, scope_name: 'SIT15', namespace_count: 2,
      status: 'active', expiring: false, expires_at: null, capabilities: ['发布部署单元'], created_at: '2026-11-21T00:00:00Z', created_by_name: 'admin',
      note: '', can_revoke: true, can_update: true, limits: { namespace_ids: [22] }, limits_text: '命名空间 jobs' },
  ],
  total: 2,
  summary: { total: 2, active: 2, expiring: 1, expired: 0, disabled: 0, production: 0 },
}
function serveGrants() {
  vi.mocked(api.get).mockImplementation(async (path) => {
    if (path === '/api/bindings/candidates') return structuredClone(candidates) as never
    if (path === '/api/bindings') return structuredClone(grants) as never
    if (path === '/api/roles') return structuredClone(catalog) as never
    throw new Error('unexpected ' + path)
  })
}
// The wizard and the edit form preview after a short pause; wait it out with real timers.
const settle = async () => {
  await new Promise(resolve => setTimeout(resolve, 320))
  await flushPromises()
}
/** Opens a select and returns its own options: its dropdown is the popper its trigger describes. */
async function openOptions(select: Element) {
  const trigger = select.querySelector<HTMLElement>('.el-select__wrapper')!
  trigger.click()
  await flushPromises()
  const popper = document.getElementById(trigger.getAttribute('aria-describedby') ?? '')
  return [...popper?.querySelectorAll<HTMLElement>('.el-select-dropdown__item') ?? []]
}
async function pickOption(select: Element, text: string) {
  const items = await openOptions(select)
  const option = items.find(item => item.textContent?.trim() === text) ?? items.find(item => item.textContent?.includes(text))!
  option.click()
  await flushPromises()
}
const optionsOf = async (select: Element) => (await openOptions(select)).map(item => item.textContent?.trim() ?? '')
const selectOf = (root: Element, label: string) => root.querySelector(`[aria-label="${label}"]`)!.closest('.el-select')!
const card = (root: Element, code: string) => root.querySelector<HTMLButtonElement>(`.role-card[data-role="${code}"]`)
const buttonIn = (root: Element, text: string) => [...root.querySelectorAll<HTMLButtonElement>('button')].find(b => b.textContent?.trim() === text)

it('授权向导：从账号页带入账号，多选角色卡片后预检，确认按钮给出将新增的条数', async () => {
  serveGrants()
  vi.mocked(api.post).mockImplementation(async (_path, body) => {
    const skipped = [{ subject_id: 5, username: 'qa-a', role: 'project_viewer', role_name: '项目只读', scope_type: 'project', scope_id: 3, scope_name: '结算项目' }]
    return ((body as { preview?: boolean }).preview ? { id: 0, ids: [], created: 1, skipped, preview: true } : { id: 11, ids: [11], created: 1, skipped }) as never
  })
  const { view, router } = await mountPage('/bindings?grant=5,6,99', AccessGrants)
  try {
    expect(router.currentRoute.value.query.grant).toBeUndefined()
    expect(view.text()).toContain('2 天后到期')
    expect(view.findAll('.status-filter button').map(b => b.text())).toEqual(['全部2', '有效2', '7 天内到期1', '已过期0', '已停用0'])
    const dialog = document.body.querySelector('.el-dialog')!
    expect(dialog.textContent).toContain('甲 / qa-a')
    expect(dialog.querySelector('.grant-checklist li.done')?.textContent).toContain('选择账号')
    // Roles are grouped by line; the production-only role sits in its own group.
    expect([...dialog.querySelectorAll('.role-line h4')].map(item => item.textContent)).toEqual(['全局全平台生效', '构建按项目授权', '发布按环境授权', '生产单独授权，只在生产环境生效'])
    // Cards toggle: several roles can be chosen, each shown as a removable chip.
    card(dialog, 'project_viewer')!.click()
    await flushPromises()
    card(dialog, 'auditor')!.click()
    await flushPromises()
    expect(card(dialog, 'project_viewer')!.getAttribute('aria-pressed')).toBe('true')
    expect([...dialog.querySelectorAll('.role-chip span')].map(item => item.textContent)).toEqual(['项目只读', '全局只读'])
    dialog.querySelector<HTMLButtonElement>('[aria-label="移除角色 全局只读"]')!.click()
    await flushPromises()
    expect([...dialog.querySelectorAll('.role-chip span')].map(item => item.textContent)).toEqual(['项目只读'])
    expect(card(dialog, 'auditor')!.getAttribute('aria-pressed')).toBe('false')
    // The list folds into the chips and opens again on request.
    buttonIn(dialog, '收起角色列表')!.click()
    await flushPromises()
    expect(card(dialog, 'project_viewer')).toBeNull()
    expect(buttonIn(dialog, '添加或更换角色')).toBeTruthy()
    await pickOption(selectOf(dialog, '授权项目'), '结算项目')
    await settle()
    expect(api.post).toHaveBeenLastCalledWith('/api/bindings', { subject_ids: [5, 6], grants: [{ role: 'project_viewer', scope_type: 'project', scope_ids: [3] }], note: '', preview: true },
      undefined, expect.anything())
    expect(dialog.querySelector('.grant-count')?.textContent).toContain('1条新授权')
    expect(dialog.querySelector('.grant-skipped')?.textContent).toContain('甲 · 项目只读 · 结算项目')
    dialogButton('授予 1 条授权')!.click()
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/bindings', { subject_ids: [5, 6], grants: [{ role: 'project_viewer', scope_type: 'project', scope_ids: [3] }], note: '' })
    expect(document.body.textContent).toContain('已新增 1 条授权；1 条已存在，已跳过')
  } finally { view.unmount() }
})

it('授权向导：一次授予多个角色，各类角色分别选择范围，预检按账号 × 角色 × 对象计数', async () => {
  serveGrants()
  vi.mocked(api.post).mockImplementation(async (_path, body) => ((body as { preview?: boolean }).preview
    ? { id: 0, ids: [], created: 8, skipped: [], preview: true } : { id: 21, ids: [21, 22, 23, 24, 25, 26, 27, 28], created: 8, skipped: [] }) as never)
  const { view } = await mountPage('/bindings?grant=5,6', AccessGrants)
  try {
    const dialog = document.body.querySelector('.el-dialog')!
    for (const code of ['auditor', 'project_viewer', 'deployer', 'production_deployer']) {
      card(dialog, code)!.click()
      await flushPromises()
    }
    // One scope group per kind of role, in a fixed order.
    expect([...dialog.querySelectorAll('.scope-group')].map(group => group.getAttribute('data-kind'))).toEqual(['global', 'project', 'release', 'production'])
    expect(dialog.querySelector('[data-kind="global"]')?.textContent).toContain('全平台生效')
    expect(dialog.querySelector('.grant-checklist')?.textContent).toContain('选择授权范围')
    await pickOption(selectOf(dialog, '授权项目'), '结算项目')
    await pickOption(selectOf(dialog, '授权环境'), 'SIT15')
    // Production-only roles choose among production environments only.
    expect(await optionsOf(selectOf(dialog, '授权生产环境'))).toEqual(['PROD生产1 个命名空间'])
    await pickOption(selectOf(dialog, '授权生产环境'), 'PROD')
    await settle()
    expect(api.post).toHaveBeenLastCalledWith('/api/bindings', { subject_ids: [5, 6], note: '', preview: true, grants: [
      { role: 'auditor', scope_type: 'global', scope_id: 0 },
      { role: 'project_viewer', scope_type: 'project', scope_ids: [3] },
      { role: 'deployer', scope_type: 'environment', scope_ids: [11] },
      { role: 'production_deployer', scope_type: 'environment', scope_ids: [12] },
    ] }, undefined, expect.anything())
    const summary = dialog.querySelector('.grant-summary')!
    expect(summary.querySelector('.grant-formula')?.textContent).toBe('2 个账号 × 4 个角色，共 8 组')
    expect([...summary.querySelectorAll('.grant-breakdown li')].map(item => item.textContent)).toEqual(['全局只读全平台', '项目只读1 个项目', '部署员1 个环境', '生产部署员1 个环境'])
    expect(dialogButton('授予 8 条授权')).toBeTruthy()
    // Removing the last role of a kind removes its scope group.
    dialog.querySelector<HTMLButtonElement>('[aria-label="移除角色 生产部署员"]')!.click()
    await flushPromises()
    expect(dialog.querySelector('[data-kind="production"]')).toBeNull()
    await settle()
    expect(vi.mocked(api.post).mock.lastCall![1]).toMatchObject({ grants: [{ role: 'auditor' }, { role: 'project_viewer' }, { role: 'deployer' }] })
  } finally { view.unmount() }
})

it('授权向导：生产限定角色单独成组只列生产环境，非生产角色选到生产环境时提示还需生产授权', async () => {
  serveGrants()
  vi.mocked(api.post).mockResolvedValue({ id: 0, ids: [], created: 1, skipped: [], preview: true })
  const { view } = await mountPage('/bindings?grant=5&grant_role=production_deployer', AccessGrants)
  try {
    const dialog = document.body.querySelector('.el-dialog')!
    // A preset role starts folded into its chip.
    expect([...dialog.querySelectorAll('.role-chip span')].map(item => item.textContent)).toEqual(['生产部署员'])
    expect(card(dialog, 'deployer')).toBeNull()
    expect(dialog.querySelector('[data-kind="production"]')?.textContent).toContain('仅生产角色只能授予生产环境')
    buttonIn(dialog, '添加或更换角色')!.click()
    await flushPromises()
    card(dialog, 'deployer')!.click()
    await flushPromises()
    expect([...dialog.querySelectorAll('.scope-group')].map(group => group.getAttribute('data-kind'))).toEqual(['release', 'production'])
    await pickOption(selectOf(dialog, '授权环境'), 'PROD')
    expect(dialog.textContent).toContain('所选包含生产环境')
    expect(dialog.textContent).toContain('按环境授权覆盖环境内全部命名空间')
  } finally { view.unmount() }
})

it('授权向导：发布角色按环境授权时可限定命名空间与应用，应用限定只给可按应用限定的角色', async () => {
  serveGrants()
  vi.mocked(api.post).mockResolvedValue({ id: 0, ids: [], created: 2, skipped: [], preview: true })
  const { view } = await mountPage('/bindings?grant=5&grant_role=deployer&grant_scope=environment:11', AccessGrants)
  try {
    const dialog = document.body.querySelector('.el-dialog')!
    expect(dialog.querySelector('#grant-limits-release')?.textContent).toContain('限定范围')
    buttonIn(dialog, '添加或更换角色')!.click()
    await flushPromises()
    card(dialog, 'namespace_viewer')!.click()
    await flushPromises()
    await pickOption(selectOf(dialog, '限定命名空间'), 'jobs')
    await pickOption(selectOf(dialog, '限定应用'), '订单')
    await settle()
    expect(dialog.textContent).toContain('按应用限定后不授予：运维部署单元')
    expect(dialog.textContent).toContain('项目与应用限定只用于部署员')
    expect(dialog.textContent).toContain('环境只读不按应用限定')
    expect(dialog.querySelector('.grant-summary')?.textContent).toContain('限定：1 个命名空间 · 0 个项目、1 个应用')
    expect(api.post).toHaveBeenLastCalledWith('/api/bindings', { subject_ids: [5], note: '', preview: true, grants: [
      { role: 'deployer', scope_type: 'environment', scope_ids: [11], limits: { namespace_ids: [22], app_ids: [41] } },
      { role: 'namespace_viewer', scope_type: 'environment', scope_ids: [11], limits: { namespace_ids: [22] } },
    ] }, undefined, expect.anything())
  } finally { view.unmount() }
})

it('授权列表：单条快速续期，勾选多条批量撤销', async () => {
  serveGrants()
  vi.mocked(api.post).mockResolvedValue({ updated: 2, skipped: [] })
  const { view } = await mountPage('/bindings', AccessGrants)
  try {
    expect(view.text()).toContain('限 命名空间 jobs')
    await view.findAll('button').find(b => b.text().trim() === '续期')!.trigger('click')
    await flushPromises()
    const renew = [...document.body.querySelectorAll<HTMLElement>('.el-dropdown-menu__item')].find(item => item.textContent?.startsWith('延长 30 天'))!
    expect(renew.textContent).toMatch(/延长 30 天（至 .+）/)
    renew.click()
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/bindings/batch', { ids: [9], action: 'renew', days: 30 })
    for (const box of view.findAll('tbody tr .el-checkbox input')) await box.setValue(true)
    await flushPromises()
    const bar = view.get('[role="toolbar"][aria-label="批量操作"]')
    expect(bar.text()).toContain('已选择 2 条授权')
    await bar.findAll('button').find(b => b.text().trim() === '撤销')!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/bindings/batch', { ids: [9, 10], action: 'revoke' })
    expect(document.body.textContent).toContain('已撤销 2 条')
  } finally { view.unmount() }
})

// The edit form previews each change on the server; the mock answers with the changes the server would list.
function serveEdit(answer: (body: Record<string, unknown>) => object) {
  vi.mocked(api.put).mockImplementation(async (_path, body) => answer(body as Record<string, unknown>) as never)
}
async function openEdit(view: Awaited<ReturnType<typeof mountPage>>['view'], index = 0) {
  await view.findAll('button').filter(b => b.text().trim() === '修改')[index]!.trigger('click')
  await flushPromises()
  await settle()
  return [...document.body.querySelectorAll('.el-dialog')].find(item => item.textContent?.includes('修改授权'))!
}

it('修改授权：可改角色、范围与限定，保存前列出变化，保存后高亮该授权', async () => {
  serveGrants()
  const moved = [{ field: 'role', from: '项目只读', to: '部署员' }, { field: 'scope', from: '项目 · 结算项目', to: '环境 · SIT15' }, { field: 'limits', from: '', to: '应用 订单' }]
  serveEdit(body => (body.role === 'deployer' ? { id: 9, changes: moved, preview: body.preview } : { id: 9, changes: [], preview: body.preview }))
  const { view } = await mountPage('/bindings', AccessGrants)
  try {
    const dialog = await openEdit(view)
    expect(dialog.querySelector('.grant-edit-account')?.textContent).toContain('甲')
    expect(dialog.querySelector('.grant-edit-changes')?.textContent).toContain('尚未修改')
    expect(dialogButton('保存修改')!.disabled).toBe(true)
    const expires = grants.items[0]!.expires_at
    expect(api.put).toHaveBeenLastCalledWith('/api/bindings/9', { role: 'project_viewer', scope_type: 'project', scope_id: 3, limits: null, expires_at: expires, note: '临时', preview: true },
      expect.anything())
    await pickOption(selectOf(dialog, '角色'), '部署员')
    // A namespace role moves the scope to environments and asks for a target again.
    expect(dialog.querySelector('.grant-edit-changes')?.textContent).toContain('请选择授权对象')
    await pickOption(selectOf(dialog, '授权环境'), 'SIT15')
    await pickOption(selectOf(dialog, '限定应用'), '订单')
    await settle()
    expect(api.put).toHaveBeenLastCalledWith('/api/bindings/9', { role: 'deployer', scope_type: 'environment', scope_id: 11, limits: { app_ids: [41] }, expires_at: expires,
      note: '临时', preview: true }, expect.anything())
    const changes = [...dialog.querySelectorAll('.grant-edit-changes li')].map(item => item.textContent)
    expect(changes).toEqual(['角色项目只读改为部署员', '授权范围项目 · 结算项目改为环境 · SIT15', '限定范围不限定改为应用 订单'])
    vi.mocked(api.get).mockClear()
    dialogButton('保存修改')!.click()
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/api/bindings/9', { role: 'deployer', scope_type: 'environment', scope_id: 11, limits: { app_ids: [41] }, expires_at: expires, note: '临时' })
    expect(api.get).toHaveBeenCalledWith('/api/bindings', expect.anything(), expect.anything())
    expect(document.body.textContent).toContain('授权已更新')
    expect(view.findAll('.list-row.is-fresh').length).toBe(1)
  } finally { view.unmount() }
})

it('修改授权：与已撤销的同一授权重合时说明将恢复那条授权', async () => {
  serveGrants()
  serveEdit(body => (body.scope_id === 12
    ? { id: 31, replaced_id: 10, changes: [{ field: 'scope', from: '环境 · SIT15', to: '环境 · PROD' }], preview: body.preview }
    : { id: 10, changes: [], preview: body.preview }))
  const { view } = await mountPage('/bindings', AccessGrants)
  try {
    const dialog = await openEdit(view, 1)
    // The grant's namespace limit is kept while the environment stays.
    expect(dialog.querySelector('[aria-label="限定命名空间"]')).toBeTruthy()
    expect(vi.mocked(api.put).mock.lastCall![1]).toMatchObject({ role: 'deployer', scope_type: 'environment', scope_id: 11, limits: { namespace_ids: [22] }, expires_at: null })
    await pickOption(selectOf(dialog, '授权环境'), 'PROD')
    await settle()
    // Another environment drops the namespace limit of the old one.
    expect(vi.mocked(api.put).mock.lastCall![1]).toMatchObject({ scope_id: 12, limits: null, preview: true })
    expect(dialog.querySelector('.grant-edit-changes')?.textContent).toContain('该账号曾有相同的授权（#31')
    expect(dialog.textContent).toContain('所选为生产环境')
    dialogButton('保存修改')!.click()
    await flushPromises()
    expect(document.body.textContent).toContain('已恢复该账号此前相同的授权，原授权已撤销')
  } finally { view.unmount() }
})

it('修改授权：有效期与说明照旧可改，没有修改时不能保存', async () => {
  serveGrants()
  serveEdit(body => ({ id: 9, preview: body.preview, changes: body.note === '临时' && body.expires_at === grants.items[0]!.expires_at
    ? [] : [{ field: 'expires_at', from: grants.items[0]!.expires_at, to: body.expires_at }] }))
  const { view } = await mountPage('/bindings', AccessGrants)
  try {
    const dialog = await openEdit(view)
    expect(dialogButton('保存修改')!.disabled).toBe(true)
    ;([...dialog.querySelectorAll<HTMLElement>('.el-radio-button')].find(b => b.textContent?.trim() === '30 天')!.querySelector('input') as HTMLInputElement).click()
    await settle()
    expect(dialog.querySelector('.grant-edit-changes li')?.textContent).toContain('有效期')
    dialogButton('保存修改')!.click()
    await flushPromises()
    const [path, body] = vi.mocked(api.put).mock.lastCall!
    expect(path).toBe('/api/bindings/9')
    expect(body).toMatchObject({ role: 'project_viewer', scope_type: 'project', scope_id: 3, note: '临时' })
    expect(body).not.toHaveProperty('preview')
    const days = (new Date((body as { expires_at: string }).expires_at).getTime() - Date.now()) / 86400000
    expect(days).toBeGreaterThan(29.9)
    expect(days).toBeLessThan(30.1)
  } finally { view.unmount() }
})

it('修改授权：角色已不能再授予时只改有效期与说明，改选其他角色后才能调整范围', async () => {
  const retired = { ...grants.items[0]!, id: 15, role: 'config_admin', role_name: '配置管理员（已停用）', scope_type: 'global', scope_id: 0, scope_name: '', expires_at: null, note: '' }
  vi.mocked(api.get).mockImplementation(async (path) => {
    if (path === '/api/bindings/candidates') return structuredClone(candidates) as never
    if (path === '/api/bindings') return { ...structuredClone(grants), items: [retired] } as never
    if (path === '/api/roles') return structuredClone(catalog) as never
    throw new Error('unexpected ' + path)
  })
  serveEdit(body => ({ id: 15, preview: body.preview, changes: body.note ? [{ field: 'note', from: '', to: body.note }] : [] }))
  const { view } = await mountPage('/bindings', AccessGrants)
  try {
    const dialog = await openEdit(view)
    expect(dialog.textContent).toContain('此角色已不能再授予，只能修改有效期与说明')
    expect(dialog.querySelector('[aria-label="授权范围类型"], [aria-label="授权项目"]')).toBeNull()
    expect(vi.mocked(api.put).mock.lastCall![1]).toEqual({ expires_at: null, note: '', preview: true })
    typeInto('.el-dialog [aria-label="授权说明"]', '保留查看')
    await settle()
    expect(vi.mocked(api.put).mock.lastCall![1]).toEqual({ expires_at: null, note: '保留查看', preview: true })
    // Another role brings the scope back.
    await pickOption(selectOf(dialog, '角色'), '项目只读')
    expect(dialog.querySelector('[aria-label="授权项目"]')).toBeTruthy()
    expect(dialogButton('保存修改')!.disabled).toBe(true)
  } finally { view.unmount() }
})

const auditRows = {
  items: [{ id: 3, created_at: '2026-11-27T02:00:00Z', username: 'admin', ip: '10.0.0.8', action: 'settings.update', action_label: '更新系统设置',
    module: 'settings', module_name: '系统设置', object_type: 'settings', object_label: '系统设置', object_id: '4', result: 'success',
    detail: { changed_fields: ['general.site_name'], changes: [{ field: 'general.site_name', from: '构建平台', to: '交付平台' }], setting_section: 'general' } }],
  total: 1,
}

it('审计按时间快捷范围和隐藏登录记录筛选，导出沿用当前条件，详情抽屉展示变更前后', async () => {
  vi.mocked(api.get).mockImplementation(async (path) => (path === '/api/audit/export' ? { filename: 'a.xlsx', content_base64: 'AA==' } : structuredClone(auditRows)) as never)
  const { view, router } = await mountPage('/audit', PlatformAudit)
  try {
    await view.findAll('.status-filter button').find(b => b.text() === '近 7 天')!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.range).toBe('7d')
    await view.get('.audit-filter-row .el-checkbox').trigger('click')
    await flushPromises()
    const params = vi.mocked(api.get).mock.calls.at(-1)![1] as Record<string, string>
    expect(params.exclude_object_type).toBe('login')
    expect(new Date(params.from!).getTime()).toBeLessThan(Date.now() - 5 * 86400000)
    await view.findAll('button').find(b => b.text().trim() === '导出')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/audit/export', expect.objectContaining({ exclude_object_type: 'login', from: params.from }))
    expect(downloadFile).toHaveBeenCalledWith({ filename: 'a.xlsx', content_base64: 'AA==' }, expect.stringContaining('spreadsheetml'))
    await view.findAll('button').find(b => b.text().trim() === '详情')!.trigger('click')
    await flushPromises()
    const changes = document.body.querySelector('.audit-changes')!.textContent!
    expect(changes).toContain('平台名称')
    expect(changes).toContain('构建平台')
    expect(changes).toContain('交付平台')
  } finally { view.unmount() }
})

it('回收站默认按删除批次展示，整批恢复会带上批次中的全部对象', async () => {
  const head = { type: 'project', id: 2, name: '结算项目', scope_type: 'global', scope_id: 0, batch_id: 4, deleted_at: '2026-11-27T02:00:00Z',
    deleted_by: 'admin', can_restore: true, batch_size: 3, batch_types: [{ type: 'app', count: 2 }] }
  const members = [head, { ...head, type: 'app', id: 5, name: 'orders', batch_size: undefined, batch_types: undefined },
    { ...head, type: 'app', id: 6, name: 'billing', batch_size: undefined, batch_types: undefined }]
  vi.mocked(api.get).mockImplementation(async (_path, params = {}) => (params.batch_id ? { items: members, total: 3 } : { items: [head], total: 1 }) as never)
  vi.mocked(api.post).mockResolvedValue({ items: members, blockers: [], online_checks: [], can_apply: true, token: 't' })
  const { view } = await mountPage('/recycle', RecycleBin)
  try {
    expect(api.get).toHaveBeenCalledWith('/api/recycle', expect.objectContaining({ view: 'batches' }), expect.anything())
    expect(view.text()).toContain('连同 2 个应用')
    await view.findAll('button').find(b => b.text().trim() === '恢复整批')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/recycle', { batch_id: 4, limit: 100, offset: 0 })
    expect(api.post).toHaveBeenCalledWith('/api/recycle/restore/preview', {
      batch_id: 4, items: [{ type: 'project', id: 2 }, { type: 'app', id: 5 }, { type: 'app', id: 6 }],
    })
    expect(dialogButton('恢复 3 个对象')).toBeTruthy()
  } finally { view.unmount() }
})
