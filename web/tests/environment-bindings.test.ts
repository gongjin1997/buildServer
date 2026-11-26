// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import { api } from '../src/api/http'
import type { Row, Session } from '../src/api/types'
import { useSession } from '../src/stores/session'
import EnvironmentBindings from '../src/components/EnvironmentBindings.vue'
import EnvironmentCatalog from '../src/components/EnvironmentCatalog.vue'
import EnvironmentRequest from '../src/components/EnvironmentRequest.vue'
import EnvironmentNamespaces from '../src/components/EnvironmentNamespaces.vue'
import EnvironmentApplicationTemplate from '../src/components/EnvironmentApplicationTemplate.vue'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), post: vi.fn(), put: vi.fn() } }))
const editor = defineComponent({
  props: ['modelValue', 'title'],
  emits: ['save'],
  template: '<section v-if="modelValue" role="dialog" :aria-label="title"><slot /><button @click="$emit(\'save\')">保存</button></section>',
})
const base = '/api/environments/5'
const project = { id: 12, name: '订单项目' }
const apps = [
  { id: 13, project_id: 12, name: '订单' },
  { id: 14, project_id: 12, name: '审计' },
]
const namespace = { id: 15, name: 'qa' }
const catalog = {
  projects: [project], apps, namespaces: [namespace], resources: [],
  project_namespaces: [{ project_id: project.id, namespace_id: namespace.id }],
  units: [{ id: 16, name: '审计单元', mode: 'managed', project_id: project.id, app_id: 14, namespace_id: namespace.id }],
}
afterEach(() => { vi.clearAllMocks(); localStorage.clear() })

async function setup(component: ReturnType<typeof defineComponent>, query: Row, extraPermissions: string[] = []) {
  const pinia = createPinia()
  const permissions = ['app.view', 'environment.config', 'project.manage', 'service.create', ...extraPermissions]
  useSession(pinia).apply({ global_permissions: permissions, permissions } as Session)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments/:id', component }, { path: '/services/:method(new|import)', component: {template:'<div/>'} }, { path: '/environments/:id/namespaces/:namespaceId', component: { template: '<div />' } }] })
  await router.push({ path: '/environments/5', query })
  const wrapper = mount(RouterView, {
    global: { plugins: [pinia, router, ElementPlus], stubs: { EditorDialog: editor } },
  })
  await flushPromises()
  return { wrapper, router }
}

it('在首条应用绑定前可定位该应用并进入当前环境的创建流程', async () => {
  vi.mocked(api.get).mockResolvedValue(catalog)
  const component = defineComponent({ render: () => h(EnvironmentBindings, { environmentId: 5 }) })
  const { wrapper, router } = await setup(component, { tab: 'bindings' })
  try {
    expect(wrapper.get('button[aria-current="page"]').text()).toContain('审计单元')
    await wrapper.get('input[aria-label="搜索项目、应用或部署单元"]').setValue('订单')
    await flushPromises()
    await wrapper.findAll('button').find((element) => element.text() === '订单')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('此应用尚未绑定到当前环境')
    expect(wrapper.get('.binding-details').text()).not.toContain('审计单元')
    expect(api.get).toHaveBeenCalledWith(base + '/app-bindings', {}, expect.any(AbortSignal))
    const create = wrapper.findAll('a').find((element) => element.text() === '托管')!
    await create.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/services/new')
    expect(router.currentRoute.value.query).toMatchObject({ environment_id: '5', from: 'bindings', project_id: '12', app_id: '13' })
  } finally {
    wrapper.unmount()
  }
})

it('首选已有单元并恢复最近一次选择，包括尚未绑定的应用', async () => {
  vi.mocked(api.get).mockResolvedValue(catalog)
  const component = defineComponent({ render: () => h(EnvironmentBindings, { environmentId: 5 }) })
  const { wrapper, router } = await setup(component, { tab: 'bindings' })
  try {
    expect(wrapper.get('button[aria-current="page"]').text()).toBe('审计单元')
    await wrapper.findAll('button').find((item) => item.text() === '订单')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('.binding-details h2').text()).toBe('订单')
    await router.replace({ query: { tab: 'bindings' } })
    await flushPromises()
    expect(wrapper.get('.binding-details h2').text()).toBe('订单')
  } finally {
    wrapper.unmount()
  }
})

function mockBindingChecks() {
  const resources = [
    { id: 31, name: '数据库', type: 'endpoint', version: 3 },
    { id: 32, name: '缓存', type: 'endpoint', version: 5 },
    { id: 33, name: '入口', type: 'endpoint', version: 1 },
    { id: 34, name: '归档', type: 'endpoint', version: 4 },
  ]
  const bindings = [
    { resource_id: 31, name: '数据库', version: 2, alias: 'DB', check_status: 'success', check_message: '数据库固定版本已连通', has_check_permission: true },
    { resource_id: 32, name: '缓存', version: 5, alias: 'CACHE', check_status: 'untested', has_check_permission: true },
    { resource_id: 33, name: '入口', version: 1, alias: 'GATEWAY', architecture: true, check_status: 'failed', check_message: '入口固定版本不存在', has_check_permission: false },
    { resource_id: 34, name: '归档', version: 4, alias: 'ARCHIVE', architecture: true, check_status: 'untested', has_check_permission: true },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/app-bindings')
    ? { ...catalog, resources } : { ...catalog.units[0], bindings, permissions: { 'service.config': true }, own_attributes: { appId: 'saved-app' } }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentBindings, { environmentId: 5 }) })
  return setup(component, { tab: 'bindings', unit_id: '16' })
}

it('检测只提交固定资源版本并更新该行，保留其它未提交的属性与绑定编辑', async () => {
  vi.mocked(api.post).mockResolvedValue({ status: 'failed', message: '数据库未配置地址', checked_at: '2026-11-20T06:00:00Z' })
  const { wrapper } = await mockBindingChecks()
  try {
    const attrs = wrapper.get<HTMLInputElement>('input[placeholder="请输入应用标识"]')
    await wrapper.get('button[aria-label="编辑绑定 缓存"]').trigger('click')
    const alias = wrapper.get<HTMLInputElement>('input[aria-label="资源用途或别名"]')
    await attrs.setValue('unsaved-app')
    await alias.setValue('UNSAVED_CACHE')
    expect(wrapper.get('[aria-label="缓存 v5检测状态"]').text()).toContain('待保存')
    expect(wrapper.find('button[aria-label="检测资源 缓存（v5）"]').exists()).toBe(false)
    expect(wrapper.get('[aria-label="入口 v1检测状态"]').text()).toContain('入口固定版本不存在')
    expect(wrapper.find('button[aria-label="检测资源 入口（v1）"]').exists()).toBe(false)
    await wrapper.get('button[aria-label="检测资源 数据库（v2）"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledExactlyOnceWith(base + '/units/16/bindings/31/check', { version: 2 })
    expect(wrapper.get('[aria-label="数据库 v2检测状态"]').text()).toContain('数据库未配置地址')
    expect(wrapper.get('[aria-label="数据库 v2检测状态"] time').attributes('datetime')).toBe('2026-11-20T06:00:00Z')
    expect(attrs.element.value).toBe('unsaved-app')
    expect(alias.element.value).toBe('UNSAVED_CACHE')
    expect(wrapper.get('[aria-label="入口 v1检测状态"]').text()).toContain('入口固定版本不存在')
    vi.mocked(api.post).mockResolvedValueOnce({ status: 'success', message: '归档固定版本已连通' })
    await wrapper.get('button[aria-label="检测资源 归档（v4）"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith(base + '/units/16/bindings/34/check', { version: 4 })
    expect(wrapper.get('[aria-label="归档 v4检测状态"]').text()).toContain('归档固定版本已连通')
    expect(api.put).not.toHaveBeenCalled()
  } finally {
    wrapper.unmount()
  }
})

it('更改固定版本后，不向新版本展示异步到达的旧检测结果', async () => {
  let finish!: (result: Row) => void
  vi.mocked(api.post).mockReturnValue(new Promise((resolve) => { finish = resolve }))
  const { wrapper } = await mockBindingChecks()
  try {
    await wrapper.get('button[aria-label="检测资源 数据库（v2）"]').trigger('click')
    await wrapper.findAll('button').find((item) => item.text() === '更新版本')!.trigger('click')
    finish({ status: 'failed', message: '旧版本已失效' })
    await flushPromises()
    expect(wrapper.get('[aria-label="数据库 v3检测状态"]').text()).toContain('待保存')
    expect(wrapper.find('button[aria-label="检测资源 数据库（v3）"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('旧版本已失效')
  } finally {
    wrapper.unmount()
  }
})

it('固定申请参数目录分类，搜索后可填入待维护的定义', async () => {
  const field = { id: 18, key: 'REGION', category: 'request', groups: ['资源申请'], level: 'global',
    app_id: 0, enabled: false, has_value: false, secret: false, bindings: [], version: 6 }
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/options')
    ? { apps: [], targets: [], types: {} } : { items: [field], total: 1 }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentCatalog, { environmentId: 5, fixedCategory: 'request' }) })
  const { wrapper } = await setup(component, { tab: 'resources', panel: 'request', catalog_q: 'REG' })
  try {
    expect(wrapper.text()).toContain('REGION')
    expect(api.get).toHaveBeenCalledWith(base + '/catalog', expect.objectContaining({ category: 'request', q: 'REG' }), expect.any(AbortSignal))
    const originalRow = wrapper.get('tbody tr').element
    await wrapper.findAll('button').find((element) => element.text() === '编辑参数')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('tbody tr')
    expect(wrapper.get('tbody tr').element).toBe(originalRow)
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    expect(editor.get('textarea[aria-label="申请参数值"]').element.closest('tr')).toBe(originalRow)
    expect(editor.findAll('td').at(-1)?.text()).toBe('取消保存')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    await editor.get('textarea[aria-label="申请参数值"]').setValue('待取消')
    await editor.findAll('button').find((button) => button.text() === '取消')!.trigger('click')
    expect(api.put).not.toHaveBeenCalled()
    await editor.findAll('button').find((button) => button.text() === '编辑参数')!.trigger('click')
    await flushPromises()
    await editor.get('textarea[aria-label="申请参数值"]').setValue('新区域')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(base + '/catalog/18', { enabled: true, app_id: 0, base_version: 6, value: '新区域' })
  } finally {
    wrapper.unmount()
  }
})

it('在当前行修改自定义申请参数时保留固定资源版本', async () => {
  const field = {
    id: 18, key: 'CUSTOM_ENDPOINT', category: 'request', groups: ['自定义'], level: 'global',
    app_id: 0, enabled: true, has_value: true, secret: false, version: 6,
    bindings: [{ type: 'endpoint', id: 41, name: '数据库', field: 'url', version: 2 }],
  }
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/options')
    ? { apps: [], targets: [{ type: 'endpoint', id: 41, name: '数据库', version: 3 }], types: { endpoint: { attributes: { url: {} } } } }
    : { items: [field], total: 1 }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentCatalog, { environmentId: 5, fixedCategory: 'request' }) })
  const { wrapper } = await setup(component, {})
  try {
    await wrapper.findAll('tbody button').find((button) => button.text() === '编辑参数')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('tbody tr')
    expect(editor.get('button[title*="已固定"]').attributes('title')).toContain('已固定 2，可用 3')
    expect(editor.get('[aria-label="敏感参数"]').attributes('disabled')).toBeDefined()
    await editor.get('input[aria-label="申请参数名称"]').setValue('CUSTOM_ENDPOINT_UPDATED')
    await editor.get('textarea[aria-label="申请参数说明"]').setValue('变更说明')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(base + '/catalog/18', {
      app_id: 0, base_version: 6, enabled: true, key: 'CUSTOM_ENDPOINT_UPDATED', description: '变更说明',
    })
  } finally {
    wrapper.unmount()
  }
})

it('在搜索同行新增申请参数，验证参数名并保留已有敏感参数', async () => {
  const request = {
    version: 8, items: [{ key: 'swr', target_organization: 'team' }], selections: { swr: 12 },
    entries: [{ key: 'SAVED_SECRET', secret: true, has_value: true }, { key: 'EXISTING', value: 'previous', description: '已有' }],
  }
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/resource-request')
    ? request : { items: [], total: 0 }) as typeof api.get)
  vi.mocked(api.put).mockResolvedValue(request)
  const component = defineComponent({ render: () => h(EnvironmentRequest, { environmentId: 5 }) })
  const { wrapper } = await setup(component, { tab: 'resources', panel: 'request' })
  try {
    const toolbar = wrapper.get('.table-toolbar')
    expect(toolbar.get('form').attributes('aria-label')).toBe('配置目录查询条件')
    for (const action of ['新增自定义申请参数', '选择资源', '导入', '导出'])
      expect(toolbar.findAll('button').some(button => button.text() === action)).toBe(true)
    await toolbar.findAll('button').find(button => button.text() === '新增自定义申请参数')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('section[aria-label="新增自定义申请参数"]')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    const key = editor.get('input[aria-label="申请参数名称"]')
    await key.setValue('EXISTING')
    await editor.get('form').trigger('submit')
    expect(editor.get('[role="alert"]').text()).toContain('参数名已存在')
    expect(api.put).not.toHaveBeenCalled()

    await key.setValue('NEW_ENDPOINT')
    await editor.get('input[aria-label="申请参数值"]').setValue('endpoint')
    await editor.get('form').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith(base + '/resource-request', {
      base_version: 8, selections: { swr: 12 }, target_organization: 'team', refresh_versions: {},
      entries: [
        { key: 'SAVED_SECRET', secret: true, keep: true, description: undefined },
        { key: 'EXISTING', secret: false, description: '已有', value: 'previous' },
        { key: 'NEW_ENDPOINT', secret: false, description: '', value: 'endpoint' },
      ],
    })
    expect(wrapper.find('section[aria-label="新增自定义申请参数"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('直接编辑命名空间名称，并在当前行显示保存失败', async () => {
  const rows = [
    { id: 15, name: 'qa', cluster_name: '测试集群' },
    { id: 16, name: 'qa-adjacent', cluster_name: '测试集群' },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) => path === '/api/workspace/context'
    ? catalog : { items: rows, total: 2 }) as typeof api.get)
  vi.mocked(api.put).mockRejectedValueOnce(new Error('命名空间名称已存在')).mockResolvedValueOnce({})
  const component = defineComponent({ render: () => h(EnvironmentNamespaces, { environment: { id: 5, tier: 'test' } }) })
  const { wrapper } = await setup(component, {}, ['namespace.view', 'cluster.manage'])
  try {
    const row = wrapper.get('tbody tr')
    await row.get('button[aria-label="编辑登记 qa"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    const name = row.get('input[aria-label="登记命名空间名称"]')
    await name.setValue(' qa-updated ')
    await name.trigger('keydown.enter')
    await flushPromises()
    expect(row.get('[role="alert"]').text()).toContain('命名空间名称已存在')
    expect(wrapper.findAll('tbody input')).toHaveLength(1)
    await row.findAll('button').find(button => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/api/namespaces/15?environment_id=5', {
      name: 'qa-updated', tier: 'test', environment_id: 5,
    })
    await vi.waitFor(() => {
      expect(wrapper.find('tbody input[aria-label="登记命名空间名称"]').exists()).toBe(false)
    })
  } finally {
    wrapper.unmount()
  }
})

it('保存当前环境下应用模板的版本和各类显式声明', async () => {
  const path = base + '/app-bindings/13/template'
  vi.mocked(api.get).mockImplementation((async (endpoint: string) =>
    endpoint === path ? {
      version: 7, workload_kind: 'Deployment', required_params: ['API_HOST'],
      secret_refs: ['API_TOKEN'], required_resources: ['endpoint/API'],
      certificate_refs: [],
    } : endpoint.endsWith('/config-artifacts') ? {items:[{id:51,version:'B51'}],total:1} : { types: {} }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentApplicationTemplate,
    { environmentId: 5, appId: 13, appName: '订单' }) })
  const { wrapper } = await setup(component, { tab: 'bindings', app_id: '13' })
  try {
    await wrapper.get('button').trigger('click')
    await flushPromises()
    const dialog = wrapper.get('[role="dialog"]')
    const kind = dialog.findAllComponents({ name: 'ElSelect' })
      .find((control: VueWrapper) => (control.props() as Row).ariaLabel === '默认工作负载')!
    await kind.vm.$emit('update:modelValue', 'DaemonSet')
    await dialog.findAllComponents({name:'ElSelect'}).find((control:VueWrapper)=>(control.props() as Row).ariaLabel==='新服务的配置制品')!.vm.$emit('update:modelValue',51)
    await dialog.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith(path, {}, expect.any(AbortSignal))
    expect(api.put).toHaveBeenCalledWith(path, {
      base_version: 7, config_artifact_version_id:51, workload_kind: 'DaemonSet', required_params: ['API_HOST'],
      secret_refs: ['API_TOKEN'], required_resources: ['endpoint/API'], certificate_refs: [],
    })
  } finally {
    wrapper.unmount()
  }
})
