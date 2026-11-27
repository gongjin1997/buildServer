// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import ElementPlus, { ElMessage } from 'element-plus'
import { createPinia } from 'pinia'
import { api } from '../src/api/http'
import type { Row, Session } from '../src/api/types'
import { useSession } from '../src/stores/session'
import EntityList from '../src/views/EntityList.vue'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), put: vi.fn() }, optionsFor: vi.fn() }))

const apps = [
  { id: 7, project_id: 1, project_name: '结算项目', name: '结算应用', repository: 'orders' },
  { id: 8, project_id: 1, project_name: '结算项目', name: '审计应用', repository: 'audit' },
]
const version = 'build-version-7'

async function mountList(entity: 'apps' | 'roles' | 'presets', query = '') {
  const titles = { apps: '应用', roles: '角色', presets: '环境预置' }
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/' + entity, name: entity, component: EntityList, meta: { title: titles[entity] } },
    { path: '/apps/:id', component: { template: '<div />' } },
    { path: '/presets/:id', component: { template: '<div />' } },
    { path: '/bindings', component: { template: '<div />' } },
  ] })
  const pinia = createPinia()
  const permissions = ['app.manage', 'app.view', 'role.manage', 'config.manage']
  useSession(pinia).apply({ permissions, global_permissions: permissions } as Session)
  await router.push('/' + entity + query)
  const view = mount(RouterView, {
    global: { plugins: [ElementPlus, router, pinia], stubs: { PageHeader: true, WorkspaceFilters: true } },
  })
  await flushPromises()
  return { view, router }
}

function serveApps(items: Row[] = apps) {
  vi.mocked(api.get).mockImplementation(async (path, params = {}) => {
    if (path === '/api/apps/7') return { ...apps[0], build_profile: 'erp', build_config_version: version } as never
    if (path === '/api/apps') return { items: items.slice(params.offset, params.offset + params.limit), total: items.length } as never
    throw new Error('意外的读取请求')
  })
}

afterEach(() => {
  ElMessage.closeAll()
  vi.resetAllMocks()
  document.body.replaceChildren()
})

it('应用在当前记录展开编辑，保存失败保留草稿，重试提交原构建配置版本', async () => {
  serveApps()
  vi.mocked(api.put).mockRejectedValueOnce(new Error('保存失败，请重试')).mockResolvedValueOnce({ id: 7 })
  const { view, router } = await mountList('apps')
  try {
    await view.findAll('button').find(button => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    const editor = view.get('section[aria-label="编辑记录"]')
    expect(editor.text()).toContain('编辑应用 · 结算应用')
    expect(editor.find('input[placeholder="请输入基础镜像"]').exists()).toBe(false)
    expect(view.find('[role="dialog"]').exists()).toBe(false)
    expect(router.currentRoute.value.path).toBe('/apps')
    await editor.get('input[placeholder="请输入名称"]').setValue('新结算应用')
    const save = editor.findAll('button').find(button => button.text() === '保存')!
    await save.trigger('click')
    await flushPromises()
    expect(editor.text()).toContain('保存失败，请重试')
    expect(editor.get<HTMLInputElement>('input[placeholder="请输入名称"]').element.value).toBe('新结算应用')
    await save.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledTimes(2)
    expect(api.put).toHaveBeenLastCalledWith('/api/apps/7', expect.objectContaining({ name: '新结算应用', build_config_version: version }))
    expect(view.find('section[aria-label="编辑记录"]').exists()).toBe(false)
  } finally { view.unmount() }
})

it('从链接定位跨页记录，取消后重新编辑显示已保存内容', async () => {
  serveApps([...Array.from({ length: 20 }, (_, i) => ({ ...apps[1], id: i + 100 })), apps[0]!])
  const { view, router } = await mountList('apps', '?edit=7')
  try {
    expect(router.currentRoute.value.query).toEqual({ page: '2' })
    const editor = view.get('section[aria-label="编辑记录"]')
    expect(editor.text()).toContain('编辑应用 · 结算应用')
    await editor.get('input[placeholder="请输入名称"]').setValue('待取消的修改')
    await editor.findAll('button').find(button => button.text() === '取消')!.trigger('click')
    expect(view.find('section[aria-label="编辑记录"]').exists()).toBe(false)
    expect(api.put).not.toHaveBeenCalled()
    await view.findAll('button').find(button => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    expect(view.get<HTMLInputElement>('section[aria-label="编辑记录"] input[placeholder="请输入名称"]').element.value).toBe('结算应用')
  } finally { view.unmount() }
})

it('按角色编码保存自定义角色，内置角色没有编辑入口', async () => {
  const items = [
    { id: 7, code: 'finance-viewer', name: '财务观察员', scope_type: 'project', permissions: ['app.view'], enabled: true },
    { code: 'platform-admin', name: '平台管理员', scope_type: 'global', builtin: true, enabled: true },
  ]
  vi.mocked(api.get).mockResolvedValue({ items, total: items.length, permission_catalog: {
    'app.view': { code: 'app.view', label: '查看应用', scopes: ['project'], grantable: true },
  } })
  const { view } = await mountList('roles')
  try {
    const editors = view.findAll('button').filter(button => button.text() === '编辑')
    expect(editors).toHaveLength(1)
    await editors[0]!.trigger('click')
    await flushPromises()
    const editor = view.get('section[aria-label="编辑记录"]')
    await editor.get('input[placeholder="请输入名称"]').setValue('财务应用观察员')
    await editor.findAll('button').find(button => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/roles/finance-viewer', expect.objectContaining({
      name: '财务应用观察员', permissions: ['app.view'], scope_type: 'project',
    }))
  } finally { view.unmount() }
})

it('修改预置基本信息时保留完整配置和版本', async () => {
  const preset = {
    id: 4, name: '测试预置', version: 3, description: '原说明',
    profile_template: { server_port: 8080 },
    default_config_sets: [{ kind: 'secret_env', entries: [{ key: 'TOKEN', placeholder: true }] }],
    required_resources: [{ type: 'redis', required: true }],
  }
  vi.mocked(api.get).mockImplementation(async path => (path.endsWith('/4') ? preset : { items: [preset], total: 1 }) as never)
  const { view } = await mountList('presets')
  try {
    await view.findAll('button').find(button => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    const editor = view.get('section[aria-label="编辑记录"]')
    await editor.get('input[placeholder="请输入说明"]').setValue('自定义说明')
    await editor.findAll('button').find(button => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/presets/4', expect.objectContaining({
      description: '自定义说明', base_version: 3, profile_template: preset.profile_template,
      default_config_sets: preset.default_config_sets, required_resources: preset.required_resources,
    }))
  } finally { view.unmount() }
})
