// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ServiceOnboarding from '../src/views/ServiceOnboarding.vue'
import { api } from '../src/api/http'

const { push, account } = vi.hoisted(() => ({ push: vi.fn(), account: { platformAdmin: true } }))
const query: Record<string, string> = {}
const params = { method: 'new' }
vi.mock('vue-router', () => ({
  useRoute: () => ({ query, params, name: 'service-onboarding' }),
  useRouter: () => ({ push }),
  onBeforeRouteLeave: vi.fn(),
  onBeforeRouteUpdate: vi.fn(),
}))
vi.mock('../src/stores/session', () => ({
  useSession: () => ({ ...account, global: () => true, scoped: () => true }),
}))
vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), post: vi.fn() } }))

const catalog = {
  projects: [{ id: 11, name: '订单项目' }],
  apps: [{ id: 21, name: '订单', project_id: 11 }],
  namespaces: [
    { id: 31, name: 'orders-qa', permissions: { 'service.create': true } },
    { id: 32, name: 'orders-staging', permissions: { 'service.create': false } },
  ],
  project_namespaces: [{ project_id: 11, namespace_id: 31 }, { project_id: 11, namespace_id: 32 }],
  resources: [{ id: 41, name: '订单数据库', type: 'gauss_db', version: 4, scope_type: 'environment', scope_id: 8 }],
  defaults: [{ namespace_id: 31, bindings: [{ resource_id: 41, alias: 'gauss_db', version: 4 }] }],
  units: [],
}
const base = '/api/environments/8/app-bindings'
let view: ReturnType<typeof mount>

beforeEach(() => {
  account.platformAdmin = true
  Object.assign(query, { from: 'bindings', environment_id: '8', project_id: '11', app_id: '21', namespace_id: '31' })
  mockCatalog(catalog)
})
afterEach(() => {
  view?.unmount()
  vi.resetAllMocks()
  for (const key of Object.keys(query)) delete query[key]
})
function mockCatalog(current: typeof catalog) {
  vi.mocked(api.get).mockImplementation(async (path: string) => {
    if (path === '/api/workspace/context') return { ...current, environments: [{id:8,name:'测试环境'}], namespaces: current.namespaces.map(n => ({...n, environment_id:8})) }
    if (path.endsWith('/workload-template')) return {template:{ id:3, template_id:1, number:2, name:'测试模板' }}
    if (path.endsWith('/template')) return { required_params:['订单区域'], secret_refs:[], certificate_refs:[] }
    if (path.includes('/versions/')) return {name:'测试模板', number:2, definition:{ parameters:[], objects:[{key:'workload',base:'workload'}] }}
    return current
  })
}
async function next() {
  await button('下一步').trigger('click')
  await flushPromises()
}
async function start(mode: 'create' | 'import' = 'create') {
  params.method = mode === 'import' ? 'import' : 'new'
  view = mount(ServiceOnboarding, {
    global: { plugins: [ElementPlus], stubs: { PageHeader: true, RouterLink: RouterLinkStub } },
  })
  await flushPromises()
}
function button(text: string) {
  return view.findAll('button').find(element => element.text() === text)!
}
function selector(label: string) {
  return view.findAllComponents({ name: 'ElSelect' }).find(component => component.props('ariaLabel') === label)!
}

it('普通登记账号沿用配置，仅请求归属、登记预览和确认', async () => {
  account.platformAdmin = false
  vi.mocked(api.post).mockResolvedValueOnce({ name: 'orders', workload_kind: 'Deployment', ready: true, preview_token: 'inherited' }).mockResolvedValueOnce({ service_id: 77, ready: true })
  await start()
  expect(view.findAll('nav li')).toHaveLength(2)
  expect(view.text()).not.toContain('部署模板')
  expect(vi.mocked(api.get).mock.calls.map(([url]) => url)).toEqual(['/api/workspace/context'])
  await next()
  expect(view.get('h2').text()).toBe('确认登记')
  expect(view.text()).not.toContain('待发布清单')
  expect(JSON.parse(JSON.stringify(vi.mocked(api.post).mock.calls[0]![1]))).toEqual({ project_id: 11, app_id: 21, namespace_id: 31 })
  await button('创建托管服务').trigger('click')
  await flushPromises()
  expect(push).toHaveBeenCalledWith('/services/77')
})

it('生成已有预置的托管清单，并可幂等重试登记待补服务', async () => {
  vi.mocked(api.post)
    .mockResolvedValueOnce({
      name: 'orders-api',
      workload_kind: 'Deployment',
      bindings: catalog.defaults[0]!.bindings,
      ready: false,
      missing: ['Kafka 应用'],
      objects: [{ kind: 'Deployment', metadata: { name: 'orders-api' } }],
      preview_token: 'preview-token',
    })
    .mockRejectedValueOnce(new Error('请求超时'))
    .mockResolvedValueOnce({ id: 66, ready: false })
  await start()

  expect(api.get).toHaveBeenCalledWith(base, {}, expect.any(AbortSignal))
  expect(selector('目标命名空间').props('modelValue')).toBe(31)
  expect(selector('目标命名空间').findAllComponents({ name: 'ElOption' }).map(option => option.props('value'))).toEqual([31])
  expect(view.get('nav[aria-label="服务接入步骤"] [aria-current]').text()).toContain('方式与归属')
  expect(view.text()).toContain('测试模板')
  expect(selector('目标环境').props('modelValue')).toBe(8)
  await next()
  expect(view.get('h2').text()).toBe('工作负载')
  await next()
  expect(view.text()).toContain('订单区域')
  expect(view.text()).toContain('当前单元尚未选择资源')
  await button('预览清单').trigger('click')
  await flushPromises()

  const input = { project_id: 11, app_id: 21, namespace_id: 31 }
  const [, request] = vi.mocked(api.post).mock.calls[0]!
  expect(api.post).toHaveBeenNthCalledWith(1, base + '/preview', request)
  expect(JSON.parse(JSON.stringify(request))).toEqual(input)
  expect(view.text()).toContain('Kafka 应用')
  expect(view.text()).toContain('Deployment / orders-api')
  await button('登记待补服务').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('请求超时')
  await button('登记待补服务').trigger('click')
  await flushPromises()

  const payload = { ...input, preview_token: 'preview-token' }
  const [, saved, headers] = vi.mocked(api.post).mock.calls[1]!
  expect(JSON.parse(JSON.stringify(saved))).toEqual(payload)
  expect(headers).toEqual({ 'Idempotency-Key': expect.any(String) })
  expect(vi.mocked(api.post).mock.calls[2]).toEqual(vi.mocked(api.post).mock.calls[1])
  expect(push).toHaveBeenCalledWith({
    path: '/environments/8',
    query: { tab: 'units', panel: 'units', project_id: 11, app_id: 21, unit_id: 66 },
  })
})

it('项目暂无可创建目标时，可前往环境内的命名空间分配', async () => {
  mockCatalog({ ...catalog, project_namespaces: [] })
  await start()
  expect(button('下一步').attributes('disabled')).toBeDefined()
  const link = view.findAllComponents(RouterLinkStub)
    .find(component => component.text() === '查看命名空间分配')
  expect(link?.props('to')).toMatchObject({
    path: '/environments/8',
    query: { tab: 'infra', panel: 'namespaces', project_id: 11, app_id: 21 },
  })
  expect(api.post).not.toHaveBeenCalled()
})

it('选择同名的不同工作负载类型时，纳管只提交选定容器', async () => {
  const workloads = ['Deployment', 'DaemonSet'].map(kind => ({
    kind,
    name: 'orders-api',
    containers: [{ name: kind.toLowerCase() + '-app', image: 'orders-api:1.0' }],
  }))
  vi.mocked(api.post)
    .mockResolvedValueOnce({ items: workloads, source_hash: 'source' })
    .mockResolvedValueOnce({ items: [{ service_id: 81 }] })
  await start('import')
  await next()
  await button('分析工作负载').trigger('click')
  await flushPromises()
  selector('工作负载').vm.$emit('update:modelValue', 'DaemonSet/orders-api')
  await flushPromises()
  expect(view.get<HTMLInputElement>('input[name="target-container"]').element.checked).toBe(true)
  await button('预览纳管').trigger('click')
  expect(view.text()).toContain('daemonset-app')
  expect(api.post).toHaveBeenCalledTimes(1)
  await button('确认纳管').trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenNthCalledWith(2, '/api/namespaces/31/imports/apply', {
    source: 'cluster',
    source_hash: 'source',
    selections: [{
      kind: 'DaemonSet',
      name: 'orders-api',
      service_name: 'orders-api',
      container: 'daemonset-app',
      app_id: 21,
    }],
  })
  expect(push).toHaveBeenCalledWith({
    path: '/environments/8',
    query: { tab: 'units', panel: 'units', project_id: 11, app_id: 21, unit_id: 81 },
  })
})

it('只选择目标范围资源，保留固定版本并可清空单元选择', async () => {
  mockCatalog({
    ...catalog,
    resources: [
      ...catalog.resources,
      { id: 42, name: '单元数据库', type: 'gauss_db', version: 7, scope_type: 'namespace', scope_id: 31 },
      { id: 43, name: '其他命名空间的数据库', type: 'gauss_db', version: 3, scope_type: 'namespace', scope_id: 32 },
    ],
  })
  vi.mocked(api.post).mockResolvedValue({
    name: 'orders-api', workload_kind: 'Deployment', bindings: [],
    ready: true, missing: [], objects: [], preview_token: 'preview-token',
  })
  await start()
  await next(); await next()
  await button('选择所需资源').trigger('click')
  await button('新增资源绑定').trigger('click')
  expect(selector('资源 1').findAllComponents({ name: 'ElOption' }).map(option => option.props('value'))).toEqual([41, 42])
  selector('资源 1').vm.$emit('update:modelValue', 42)
  await button('预览清单').trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenNthCalledWith(1, base + '/preview', expect.objectContaining({
    bindings: [{ resource_id: 42, alias: undefined, follow: true }],
  }))
  await button('上一步').trigger('click')
  expect(selector('资源 1').props('modelValue')).toBe(42)
  await button('清空选择').trigger('click')
  await button('预览清单').trigger('click')
  await flushPromises()
  const [, input] = vi.mocked(api.post).mock.calls[1]!
  expect(JSON.parse(JSON.stringify(input))).toEqual({ project_id: 11, app_id: 21, namespace_id: 31 })
})

it('从服务管理直接显示接入方式、项目、应用、环境和命名空间，唯一可用项自动带入', async () => {
  for (const key of Object.keys(query)) delete query[key]
  await start()
  for (const [label, id] of [['项目', 11], ['应用', 21], ['目标环境', 8], ['目标命名空间', 31]] as const)
    expect(selector(label).props('modelValue')).toBe(id)
  expect(view.get('input[aria-label="服务名称"]').element).toBeInstanceOf(HTMLInputElement)
  expect(view.findAll('input[name="access-method"]')).toHaveLength(2)
  expect(button('下一步').attributes('disabled')).toBeUndefined()
  expect(push).not.toHaveBeenCalled()
})
it('无可纳管工作负载时停留在来源步骤，可修改来源重试', async () => {
  vi.mocked(api.post).mockResolvedValue({items: [], source_hash:'empty'})
  await start('import'); await next()
  await button('分析工作负载').trigger('click'); await flushPromises()
  expect(view.get('h2').text()).toBe('发现工作负载')
  expect(view.text()).toContain('没有找到 Deployment 或 DaemonSet')
  expect(button('确认纳管')).toBeUndefined()
})

it('纳管分析自动展示识别的镜像仓库、组织并支持一键切换匹配应用', async () => {
  mockCatalog({
    ...catalog,
    apps: [
      { id: 21, name: '订单', project_id: 11 },
      { id: 22, name: 'cnnc-erp-order', project_id: 11 },
    ],
  })
  vi.mocked(api.post).mockResolvedValueOnce({
    items: [{
      kind: 'Deployment',
      name: 'cnnc-erp-order',
      containers: [{
        name: 'app',
        image: 'swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp-beta15/cnnc-erp-order:1.0.2',
        registry_host: 'swr.ndc302-region-1.huaweicloud.cnnc.cn',
        registry_id: 1,
        registry_name: '华为云SWR',
        organization: 'metaerp-beta15',
        repository: 'cnnc-erp-order',
        matched_app_id: 22,
        matched_app_name: 'cnnc-erp-order',
      }],
    }],
    source_hash: 'h-erp',
  })
  await start('import'); await next()
  await button('分析工作负载').trigger('click'); await flushPromises()
  expect(view.text()).toContain('华为云SWR')
  expect(view.text()).toContain('metaerp-beta15')
  expect(view.text()).toContain('cnnc-erp-order')
  await button('切换至「cnnc-erp-order」').trigger('click')
  await flushPromises()
  await button('预览纳管').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('镜像组织')
  expect(view.text()).toContain('metaerp-beta15')
  expect(view.text()).toContain('cnnc-erp-order')
})
