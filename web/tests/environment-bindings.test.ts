// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createPinia } from 'pinia'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { api, ApiError } from '../src/api/http'
import type { Session } from '../src/api/types'
import type { LegacyFields } from '../src/api/legacy'
import { useSession } from '../src/stores/session'
import EnvironmentUnits from '../src/components/EnvironmentUnits.vue'
import UnitBindingsEditor from '../src/components/UnitBindingsEditor.vue'
import EnvironmentCatalog from '../src/components/EnvironmentCatalog.vue'
import EnvironmentSlotEditor from '../src/components/EnvironmentSlotEditor.vue'
import EnvironmentRequest from '../src/components/EnvironmentRequest.vue'
import EnvironmentNamespaces from '../src/components/EnvironmentNamespaces.vue'
import EnvironmentApplicationTemplate from '../src/components/EnvironmentApplicationTemplate.vue'

vi.mock('../src/api/http', async (original) => {
  const api = { get: vi.fn(), post: vi.fn(), put: vi.fn() }
  return {
    ...(await original<typeof import('../src/api/http')>()),
    api,
    fetchAll: async (path: string, params = {}, signal?: AbortSignal) => (await api.get(path, params, signal))?.items || [],
  }
})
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
  units: [{ id: 16, name: '审计单元', mode: 'managed', lifecycle_mode: 'managed', project_id: project.id, app_id: 14, namespace_id: namespace.id, namespace_name: 'qa', ready: false, missing: ['数据库'] }],
}
afterEach(() => { vi.clearAllMocks(); localStorage.clear() })

async function setup(component: ReturnType<typeof defineComponent>, query: LegacyFields, extraPermissions: string[] = []) {
  const pinia = createPinia()
  const permissions = ['app.view', 'environment.config', 'project.manage', 'service.create', ...extraPermissions]
  useSession(pinia).apply({ global_permissions: permissions, permissions } as Session)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments/:id', component }, { path: '/environments/:environmentId/services/:id', component: { template: '<div />' } }, { path: '/services/:method(new|import)', component: {template:'<div/>'} }, { path: '/environments/:id/namespaces/:namespaceId', component: { template: '<div />' } }] })
  await router.push({ path: '/environments/5', query })
  const wrapper = mount(RouterView, {
    global: { plugins: [pinia, router, ElementPlus], stubs: { EditorDialog: editor } },
  })
  await flushPromises()
  return { wrapper, router }
}
function mockUnits(snapshot: LegacyFields = { items: [], create: 0, creatable: 0, plan_hash: 'h0' }, units: LegacyFields[] = catalog.units) {
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/catalog') ? { items: [], total: 0 } : path.endsWith('/snapshot-units') ? snapshot : /\/units\/\d+$/.test(path) ? {...units.find(u=>u.id===Number(path.split('/').at(-1))), bindings:[]} : { ...catalog, units }) as typeof api.get)
}

it('按项目、应用、部署单元排列，打开部署单元的部署架构，并为未部署的应用进入当前环境的创建流程', async () => {
  mockUnits()
  const component = defineComponent({ render: () => h(EnvironmentUnits, { environmentId: 5 }) })
  const { wrapper, router } = await setup(component, { tab: 'units', panel: 'units' })
  try {
    expect(api.get).toHaveBeenCalledWith(base + '/app-bindings', {}, expect.any(AbortSignal))
    const tree = wrapper.get('[role="tree"]')
    expect(tree.text()).toContain('审计')
    expect(tree.text()).toContain(project.name)
    // Like the reference platform's 部署配置 tree, deployment units are leaves under their application.
    expect(tree.findAll('.unit-leaf').map(leaf => leaf.text())).toEqual(['审计单元'])
    const pane = wrapper.get('.unit-pane')
    expect(pane.text()).toContain('审计单元')
    expect(pane.text()).toContain('待补 1 项')
    expect(pane.text()).toContain('部署单元信息')
    expect(pane.text()).toContain('运行时容器类型')
    // Kafka left the deployment configuration (2026-12-04).
    expect(pane.findAll('.deploy-arch-type > span').map(cell => cell.text())).toEqual(['redis_cluster', 'ingress_elb', 'gauss_cluster', 'etcd',
      'elb_certificate', 'cce_cluster', 'namespace', 'image_secret', 'gauss_user', 'gauss_schema', 'gauss_db'])
    expect(pane.text()).toContain('总条数：11')
    // Like the reference platform, 覆盖导入 / 导出 sit above the tree.
    expect(wrapper.get('.unit-tree').findAll('button').map(button => button.text())).toEqual(expect.arrayContaining(['覆盖导入', '导出']))
    expect(pane.text()).not.toContain('应用关联资源')
    await wrapper.findAll('.unit-instance-actions button').find(button => button.text() === '单元详情')!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/environments/5/services/16')
    await router.push({ path:'/environments/5', query:{tab:'units',panel:'units'} })
    await flushPromises()
    await wrapper.get('.el-checkbox input').setValue(true)
    await flushPromises()
    await wrapper.findAll('.el-tree-node__content').find(n => n.findAll('span[title]').some(label => label.attributes('title') === '订单'))!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.app_id).toBe('13')
    expect(wrapper.get('.unit-pane h2').text()).toBe('订单')
    // 新增部署单元 (＋ by the tree, as on the reference platform) is a menu: 新增托管单元 starts the managed-unit flow in this environment.
    await wrapper.get('.unit-tree-head [aria-label="新增部署单元"]').trigger('click')
    await flushPromises()
    ;[...document.body.querySelectorAll<HTMLElement>('.el-dropdown-menu__item')].find(item => item.textContent?.trim() === '新增托管单元')!.click()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/services/new')
    expect(router.currentRoute.value.query).toMatchObject({ environment_id: '5', from: 'bindings', project_id: '12', app_id: '13' })
  } finally {
    wrapper.unmount()
  }
})

it('应用还没有部署单元时，提示新增部署单元，不再显示应用级资源绑定', async () => {
  mockUnits(undefined, [])
  const component = defineComponent({ render: () => h(EnvironmentUnits, { environmentId: 5 }) })
  const { wrapper,router } = await setup(component, {tab:'units',panel:'units'})
  try {
    expect(wrapper.get('[role="tree"]').text()).toContain(project.name)
    const item = wrapper.findAll('.el-tree-node__content').find(n => n.findAll('span[title]').some(label => label.attributes('title') === '订单'))
    await item!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query).toMatchObject({project_id:'12',app_id:'13'})
    expect(wrapper.get('.unit-pane h2').text()).toBe('订单')
    expect(wrapper.get('.unit-pane').text()).toContain('该应用暂无部署实例')
    expect(wrapper.find('[aria-label="应用资源绑定"]').exists()).toBe(false)
    expect(wrapper.find('.unit-tree-head [aria-label="新增部署单元"]').exists()).toBe(true)
  } finally {wrapper.unmount()}
})

it('部署架构按资源类型逐项关联：保存单元信息保留其他属性，编辑一类资源保留其他绑定', async () => {
  const unit = { id: 16, name: '审计单元', mode: 'managed', lifecycle_mode: 'managed', project_id: 12, app_id: 14, namespace_id: 15, namespace_name: 'qa', cluster_name: 'cce-a', ready: true, missing: [] }
  const resources = [
    { id: 31, name: 'redis-a', type: 'redis', scope_type: 'environment', scope_id: 5, version: 2 },
    { id: 32, name: 'etcd-a', type: 'etcd', scope_type: 'environment', scope_id: 5, version: 1 },
  ]
  const detail = { ...unit, base_version: 7, permissions: { 'service.config': true }, own_attributes: { appId: 'A1', serviceCode: 'S1' }, attributes: { appId: 'A1', serviceCode: 'S1' },
    image_pull_secret: 'default-secret', bindings: [{ resource_id: 32, type: 'etcd', name: 'etcd-a', version: 1 }] }
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/snapshot-units') ? { items: [], create: 0, creatable: 0, plan_hash: 'h' }
    : /\/units\/16$/.test(path) ? structuredClone(detail) : path === '/api/resource-types' ? { types: {} } : { ...catalog, resources, units: [unit] }) as typeof api.get)
  vi.mocked(api.put).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentUnits, { environmentId: 5 }) })
  const { wrapper } = await setup(component, { tab: 'units', panel: 'units', unit_id: '16' }, ['service.config'])
  try {
    const rowOf = (key: string) => wrapper.findAll('.deploy-arch-table tbody tr').find(tr => tr.find('.deploy-arch-type > span').text() === key)!
    expect(rowOf('etcd').text()).toContain('etcd-a')
    // A binding names the resource: no version is shown anywhere.
    expect(rowOf('etcd').text()).not.toMatch(/v1|版本/)
    expect(rowOf('etcd').text()).toContain('未检测')
    expect(rowOf('redis_cluster').text()).toContain('待关联')
    expect(rowOf('cce_cluster').text()).toContain('cce-a')
    expect(rowOf('namespace').text()).toContain('qa')
    expect(rowOf('namespace').find('[aria-label^="编辑关联"]').exists()).toBe(false)
    // The 镜像鉴权密钥 comes with the namespace.
    expect(rowOf('image_secret').text()).toContain('default-secret')
    expect(rowOf('image_secret').text()).toContain('随命名空间')
    expect(rowOf('image_secret').find('[aria-label^="编辑关联"]').exists()).toBe(false)
    const opAccount = wrapper.findAll('.deploy-arch-fields label').find(label => label.text().startsWith('OP账号'))!.get('input')
    await opAccount.setValue('op_audit')
    await wrapper.get('.deploy-arch-fields').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith(base + '/units/16', { base_version: 7, attributes: { appId: 'A1', serviceCode: 'S1', opAccount: 'op_audit', containerType: 'cce' } })
    // 编辑 opens 修改资源绑定, as on the reference platform.
    await rowOf('redis_cluster').get('[aria-label="编辑关联 redis_cluster"]').trigger('click')
    await flushPromises()
    const dialog = [...document.body.querySelectorAll<HTMLElement>('.el-dialog')].find(d => d.textContent?.includes('修改资源绑定'))!
    dialog.querySelector<HTMLElement>('.el-select__wrapper')!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    ;[...document.body.querySelectorAll<HTMLElement>('.el-select-dropdown__item')].find(item => item.textContent?.includes('redis-a'))!.click()
    await flushPromises()
    ;[...dialog.querySelectorAll<HTMLButtonElement>('button')].find(button => button.textContent?.trim() === '确定')!.click()
    await flushPromises()
    // Bindings name the resource, as the reference platform binds a DU to the resource itself.
    expect(api.put).toHaveBeenLastCalledWith(base + '/units/16', { base_version: 7, bindings: [
      { resource_id: 32, alias: undefined }, { resource_id: 31, alias: undefined },
    ] })
  } finally { wrapper.unmount() }
})

it('数据库资源按名称填写：候选只列已绑定数据库下的 Schema，换绑数据库时移除不匹配的 Schema，新名称随保存登记；状态来自资源检测与待补详情，可逐行检测、维护并复制到同应用单元', async () => {
  const unit = { id: 16, name: '审计单元', mode: 'managed', lifecycle_mode: 'managed', project_id: 12, app_id: 14, namespace_id: 15, namespace_name: 'qa', cluster_name: 'cce-a', ready: true, missing: [], permissions: { 'service.config': true } }
  const sibling = { ...unit, id: 17, name: '审计单元-b' }
  const foreign = { ...unit, id: 18, name: '订单单元', app_id: 13 }
  const resources = [
    { id: 51, name: 'erp_db_a', type: 'gauss_db', scope_type: 'environment', scope_id: 5, version: 1, check_status: 'success' },
    { id: 54, name: 'erp_db_b', type: 'gauss_db', scope_type: 'environment', scope_id: 5, version: 1 },
    { id: 52, name: 'audit', type: 'gauss_schema', scope_type: 'environment', scope_id: 5, version: 1, parent_id: 51 },
    { id: 55, name: 'audit_b', type: 'gauss_schema', scope_type: 'environment', scope_id: 5, version: 1, parent_id: 54 },
    { id: 53, name: 'audit_sit', type: 'gauss_user', scope_type: 'environment', scope_id: 5, version: 3 },
    { id: 61, name: 'redis-cluster-sit15', type: 'redis', scope_type: 'environment', scope_id: 5, version: 1, source: 'deploy_arch', missing: ['主机', '端口'] },
  ]
  const detail = { ...unit, base_version: 7, own_attributes: {}, attributes: {}, bindings: [
    { resource_id: 51, type: 'gauss_db', name: 'erp_db_a', version: 1, check_status: 'untested', has_check_permission: true },
    { resource_id: 52, type: 'gauss_schema', name: 'audit', version: 1, check_status: 'failed', check_message: 'schema 不存在', has_check_permission: true },
    { resource_id: 53, type: 'gauss_user', name: 'audit_sit', version: 3, check_status: 'untested', has_check_permission: true },
    { resource_id: 61, type: 'redis', name: 'redis-cluster-sit15', version: 1, check_status: 'untested', has_check_permission: true },
  ] }
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/snapshot-units') ? { items: [], create: 0, creatable: 0, plan_hash: 'h' }
    : /\/units\/16$/.test(path) ? structuredClone(detail) : path === '/api/resource-types' ? { types: { gauss_user: { label: 'GaussDB 用户', attributes: { user: { label: '用户名', required: true }, password: { label: '密码', secret: true } } } } }
      : path === '/api/resources/53' ? { id: 53, name: 'audit_sit', type: 'gauss_user', version: 3, attributes: { user: 'audit_sit' } }
        : { ...catalog, resources, units: [unit, sibling, foreign] }) as typeof api.get)
  vi.mocked(api.put).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentUnits, { environmentId: 5 }) })
  const { wrapper } = await setup(component, { tab: 'units', panel: 'units', unit_id: '16' }, ['service.config', 'resource.manage'])
  try {
    const rowOf = (key: string) => wrapper.findAll('.deploy-arch-table tbody tr').find(tr => tr.find('.deploy-arch-type > span').text() === key)!
    const dialog = (title: string) => [...document.body.querySelectorAll<HTMLElement>('.el-dialog')].find(d => d.textContent?.includes(title))!
    const button = (root: HTMLElement, text: string) => [...root.querySelectorAll<HTMLButtonElement>('button')].find(b => b.textContent?.trim() === text)!
    // A following binding shows the ledger's check of the resource; a failed check brings its 异常日志.
    expect(rowOf('gauss_db').text()).toContain('检测通过')
    expect(rowOf('gauss_schema').text()).toContain('检测失败')
    expect(rowOf('gauss_schema').text()).toContain('schema 不存在')
    // A resource named before its details were known is 待创建, with what it still needs.
    expect(rowOf('redis_cluster').text()).toContain('待创建')
    expect(rowOf('redis_cluster').text()).toContain('redis-cluster-sit15 待补充：主机、端口')
    // Only schemas under the bound database are offered.
    await rowOf('gauss_schema').get('[aria-label="编辑关联 gauss_schema"]').trigger('click')
    await flushPromises()
    dialog('修改资源绑定').querySelector<HTMLElement>('.el-select__wrapper')!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    const offered = [...document.body.querySelectorAll<HTMLElement>('.el-select-dropdown__item')].map(item => item.textContent?.trim())
    expect(offered).toContain('audit')
    expect(offered).not.toContain('audit_b')
    expect(dialog('修改资源绑定').textContent).toContain('Schema 属于本单元的数据库')
    // A new name: typed and confirmed, it goes to the server as a name, which registers it.
    const input = dialog('修改资源绑定').querySelector<HTMLInputElement>('.el-select__input')!
    input.value = 'audit_rpt'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', bubbles: true }))
    await flushPromises()
    button(dialog('修改资源绑定'), '确定').click()
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith(base + '/units/16', { base_version: 7, bindings: [
      { resource_id: 51, alias: undefined }, { resource_id: 53, alias: undefined }, { resource_id: 61, alias: undefined },
      { resource_id: 52, alias: undefined }, { type: 'gauss_schema', name: 'audit_rpt' },
    ] })
    // Rebinding the database drops the schema that belongs to the old one; the user (on the database, not a schema) stays.
    await rowOf('gauss_db').get('[aria-label="编辑关联 gauss_db"]').trigger('click')
    await flushPromises()
    dialog('修改资源绑定').querySelector<HTMLElement>('.el-select__wrapper')!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    ;[...document.body.querySelectorAll<HTMLElement>('.el-select-dropdown__item')].find(item => item.textContent?.trim() === 'erp_db_a')!.click()
    await flushPromises()
    ;[...document.body.querySelectorAll<HTMLElement>('.el-select-dropdown__item')].find(item => item.textContent?.trim() === 'erp_db_b')!.click()
    await flushPromises()
    button(dialog('修改资源绑定'), '确定').click()
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith(base + '/units/16', { base_version: 7, bindings: [
      { resource_id: 53, alias: undefined }, { resource_id: 61, alias: undefined }, { resource_id: 54, alias: undefined },
    ] })
    // Per-row 检测 checks the bound resource as it is now.
    vi.mocked(api.post).mockResolvedValueOnce({ status: 'success' })
    await rowOf('gauss_user').get('[aria-label="检测 gauss_user"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith(base + '/units/16/bindings/53/check', {})
    // 维护 fills in the bound resource's details on the spot: the user's password here.
    await rowOf('gauss_user').get('[aria-label="维护 gauss_user"]').trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/resources/53')
    const maintain = dialog('维护资源')
    const password = [...maintain.querySelectorAll<HTMLInputElement>('input')].find(i => i.getAttribute('aria-label') === '密码')!
    password.value = 'pw-123'
    password.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    button(maintain, '保存').click()
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/api/resources/53', { name: 'audit_sit', description: '', base_version: 3, attributes: { user: 'audit_sit', password: 'pw-123' } })
    // Copy to the other units of the same application only.
    await wrapper.findAll('.deploy-arch-info-actions button').find(b => b.text().includes('复制到同应用单元'))!.trigger('click')
    await flushPromises()
    const copy = dialog('复制部署架构到同应用单元')
    expect(copy.textContent).toContain('审计单元-b')
    expect(copy.textContent).not.toContain('订单单元')
    vi.mocked(api.post).mockResolvedValueOnce({ updated: 1, skipped: [] })
    ;[...copy.querySelectorAll<HTMLButtonElement>('button')].find(b => b.textContent?.includes('复制到 1 个单元'))!.click()
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith(base + '/units/16/architecture/copy', { targets: [17], info: true, resources: true })
  } finally { wrapper.unmount() }
})

it('把快照中的工作负载登记为待核验单元，并对待核验单元在线核验（线上重建时先确认）', async () => {
  const snapshot = { create: 1, creatable: 1, plan_hash: 'plan-1', items: [
    { name: 'cnnc-orders-sit1501-app', namespace: 'qa', app_name: '订单', action: 'create', reason: '登记为待核验部署单元' },
    { name: 'cnnc-orders-db', namespace: 'qa', app_name: '订单', action: 'pending', reason: '工作负载类型需逐单元确认' },
  ] }
  const draft = { id: 21, name: 'cnnc-audit-sit1501-app', mode: 'image_only', lifecycle_mode: 'draft', project_id: 12, app_id: 14, namespace_id: 15, namespace_name: 'qa', observed_image: 'swr.example.com/org/audit:1.0.0' }
  mockUnits(snapshot, [draft])
  vi.mocked(api.post).mockResolvedValueOnce({ created: 1, service_ids: [22] })
  const component = defineComponent({ render: () => h(EnvironmentUnits, { environmentId: 5 }) })
  const { wrapper } = await setup(component, { tab: 'units', panel: 'units' })
  try {
    expect(wrapper.findAll('button').map(button => button.text())).toContain('登记快照工作负载（1）')
    expect(wrapper.get('.unit-pane').text()).toContain('待核验')
    expect(wrapper.get('.unit-pane').text()).toContain('audit:1.0.0')
    await wrapper.findAll('button').find((element) => element.text().startsWith('登记快照工作负载'))!.trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('工作负载类型需逐单元确认')
    ;[...document.body.querySelectorAll<HTMLButtonElement>('.el-dialog button')].find((b) => b.textContent?.includes('登记 1 个部署单元'))!.click()
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith(base + '/snapshot-units', { plan_hash: 'plan-1' })
    vi.mocked(api.post).mockReset()
    vi.mocked(api.post)
      .mockRejectedValueOnce(new ApiError(409, '线上工作负载已重建或正在删除', 'UNIT_WORKLOAD_REPLACED'))
      .mockResolvedValueOnce({ id: 21, lifecycle_mode: 'image_only' })
    const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm' as never)
    await wrapper.get('.unit-pane').findAll('button').find((element) => element.text() === '在线核验')!.trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledOnce()
    expect(api.post).toHaveBeenNthCalledWith(1, base + '/units/21/verify', {})
    expect(api.post).toHaveBeenNthCalledWith(2, base + '/units/21/verify', { accept_replaced: true })
    confirm.mockRestore()
  } finally {
    wrapper.unmount()
  }
})

function mountBindings() {
  const resources = [
    { id: 31, name: '数据库', type: 'endpoint', version: 3 },
    { id: 32, name: '缓存', type: 'endpoint', version: 5 },
    { id: 33, name: '入口', type: 'endpoint', version: 1 },
    { id: 34, name: '归档', type: 'endpoint', version: 4 },
    { id: 35, name: '日志', type: 'endpoint', version: 1 },
  ]
  const bindings = [
    { resource_id: 31, name: '数据库', version: 3, alias: 'DB', check_status: 'success', check_message: '数据库已连通', has_check_permission: true },
    { resource_id: 32, name: '缓存', version: 5, alias: 'CACHE', check_status: 'untested', has_check_permission: true },
    { resource_id: 33, name: '入口', version: 1, alias: 'GATEWAY', architecture: true, check_status: 'failed', check_message: '入口不可达', has_check_permission: false },
    { resource_id: 34, name: '归档', version: 4, alias: 'ARCHIVE', architecture: true, check_status: 'untested', has_check_permission: true },
  ]
  const unit = { ...catalog.units[0], version: 7, bindings, permissions: { 'service.config': true } }
  const component = defineComponent({ render: () => h(UnitBindingsEditor, { environmentId: 5, unit, resources }) })
  return setup(component, { tab: 'resources' })
}

it('检测只提交绑定的资源并更新该行，保留其它未提交的绑定编辑；不显示版本', async () => {
  vi.mocked(api.post).mockResolvedValue({ status: 'failed', message: '数据库未配置地址', checked_at: '2026-11-20T06:00:00Z' })
  const { wrapper } = await mountBindings()
  try {
    expect(wrapper.text()).not.toMatch(/v\d|版本/)
    await wrapper.get('button[aria-label="编辑绑定 缓存"]').trigger('click')
    const alias = wrapper.get<HTMLInputElement>('input[aria-label="资源用途或别名"]')
    await alias.setValue('UNSAVED_CACHE')
    expect(wrapper.get('[aria-label="缓存检测状态"]').text()).toContain('待保存')
    expect(wrapper.find('button[aria-label="检测资源 缓存"]').exists()).toBe(false)
    expect(wrapper.get('[aria-label="入口检测状态"]').text()).toContain('入口不可达')
    expect(wrapper.find('button[aria-label="检测资源 入口"]').exists()).toBe(false)
    await wrapper.get('button[aria-label="检测资源 数据库"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledExactlyOnceWith(base + '/units/16/bindings/31/check', {})
    expect(wrapper.get('[aria-label="数据库检测状态"]').text()).toContain('数据库未配置地址')
    expect(wrapper.get('[aria-label="数据库检测状态"] time').attributes('datetime')).toBe('2026-11-20T06:00:00Z')
    expect(alias.element.value).toBe('UNSAVED_CACHE')
    vi.mocked(api.post).mockResolvedValueOnce({ status: 'success', message: '归档已连通' })
    await wrapper.get('button[aria-label="检测资源 归档"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith(base + '/units/16/bindings/34/check', {})
    expect(wrapper.get('[aria-label="归档检测状态"]').text()).toContain('归档已连通')
    expect(api.put).not.toHaveBeenCalled()
    vi.mocked(api.put).mockResolvedValueOnce({ version: 8, bindings: [] })
    await wrapper.findAll('button').find((element) => element.text() === '保存绑定')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(base + '/units/16', { base_version: 7, bindings: [
      { resource_id: 31, alias: 'DB' }, { resource_id: 32, alias: 'UNSAVED_CACHE' },
    ] })
  } finally {
    wrapper.unmount()
  }
})

it('全部检测逐个检测可检测的已保存绑定，跳过无检测权限的绑定', async () => {
  vi.mocked(api.post).mockResolvedValue({ status: 'success', message: '已连通', checked_at: '2026-12-02T06:00:00Z' })
  const { wrapper } = await mountBindings()
  try {
    await wrapper.findAll('button').find((element) => element.text() === '全部检测')!.trigger('click')
    await flushPromises()
    expect(vi.mocked(api.post).mock.calls.map(([path]) => path)).toEqual([
      base + '/units/16/bindings/31/check', base + '/units/16/bindings/32/check', base + '/units/16/bindings/34/check',
    ])
    expect(wrapper.get('[aria-label="缓存检测状态"]').text()).toContain('已连通')
  } finally {
    wrapper.unmount()
  }
})

it('换成其他资源后，不向新选择展示异步到达的旧检测结果', async () => {
  let finish!: (result: LegacyFields) => void
  vi.mocked(api.post).mockReturnValue(new Promise((resolve) => { finish = resolve }))
  const { wrapper } = await mountBindings()
  try {
    await wrapper.get('button[aria-label="检测资源 数据库"]').trigger('click')
    await wrapper.get('button[aria-label="编辑绑定 数据库"]').trigger('click')
    await flushPromises()
    wrapper.get('input[aria-label="绑定资源"]').element.closest('.el-select__wrapper')!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    ;[...document.body.querySelectorAll<HTMLElement>('.el-select-dropdown__item')].find(item => item.textContent?.includes('日志'))!.click()
    await flushPromises()
    finish({ status: 'failed', message: '旧资源检测失败' })
    await flushPromises()
    expect(wrapper.get('[aria-label="日志检测状态"]').text()).toContain('待保存')
    expect(wrapper.find('button[aria-label="检测资源 日志"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('旧资源检测失败')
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
    await wrapper.findAll('button').find((element) => element.text() === '编辑')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('tbody tr')
    expect(wrapper.get('tbody tr').element).toBe(originalRow)
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    expect(editor.get('textarea[aria-label="申请参数值"]').element.closest('tr')).toBe(originalRow)
    expect(editor.findAll('td').at(-1)?.text()).toBe('取消保存')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    await editor.get('textarea[aria-label="申请参数值"]').setValue('待取消')
    const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm' as never)
    await editor.findAll('button').find((button) => button.text() === '取消')!.trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledOnce()
    confirm.mockRestore()
    expect(api.put).not.toHaveBeenCalled()
    await editor.findAll('button').find((button) => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    await editor.get('textarea[aria-label="申请参数值"]').setValue('新区域')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(base + '/catalog/18', { enabled: true, app_id: 0, base_version: 6, value: '新区域' })
  } finally {
    wrapper.unmount()
  }
})

it('在当前行修改自定义申请参数时保留绑定的资源，不出现版本', async () => {
  const field = {
    id: 18, key: 'CUSTOM_ENDPOINT', category: 'request', groups: ['自定义'], level: 'global',
    app_id: 0, enabled: true, has_value: true, secret: false, version: 6,
    bindings: [{ type: 'endpoint', id: 41, name: '数据库', field: 'url' }],
  }
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/options')
    ? { apps: [], targets: [{ type: 'endpoint', id: 41, name: '数据库' }], types: { endpoint: { attributes: { url: {} } } } }
    : { items: [field], total: 1 }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentCatalog, { environmentId: 5, fixedCategory: 'request' }) })
  const { wrapper } = await setup(component, {})
  try {
    await wrapper.findAll('tbody button').find((button) => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('tbody tr')
    expect(editor.text()).toContain('数据库 · endpoint')
    expect(editor.text()).not.toMatch(/版本|已固定/)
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
    for (const action of ['新增自定义申请参数', '导入', '导出'])
      expect(toolbar.findAll('button').some(button => button.text() === action)).toBe(true)
    expect(toolbar.findAll('button').some(button => button.text() === '选择资源')).toBe(false)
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
      base_version: 8, selections: { swr: 12 }, target_organization: 'team',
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
    await name.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    // The save error opens under the row being edited; the draft stays.
    expect(row.element.nextElementSibling?.querySelector('[role="alert"]')?.textContent).toContain('命名空间名称已存在')
    expect(wrapper.findAll('tbody input')).toHaveLength(1)
    expect(row.get<HTMLInputElement>('input[aria-label="登记命名空间名称"]').element.value).toBe(' qa-updated ')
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

it('保存当前环境下应用模板的各类显式声明，新服务的配置制品跟随应用而不在模板中选择', async () => {
  const path = base + '/app-bindings/13/template'
  vi.mocked(api.get).mockImplementation((async (endpoint: string) =>
    endpoint === path ? {
      version: 7, workload_kind: 'Deployment', required_params: ['API_HOST'],
      secret_refs: ['API_TOKEN'], required_resources: ['endpoint/API'],
      certificate_refs: [],
    } : { types: {} }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentApplicationTemplate,
    { environmentId: 5, appId: 13, appName: '订单' }) })
  const { wrapper } = await setup(component, { tab: 'bindings', app_id: '13' })
  try {
    await wrapper.get('button').trigger('click')
    await flushPromises()
    const dialog = wrapper.get('[role="dialog"]')
    const kind = dialog.findAllComponents({ name: 'ElSelect' })
      .find((control: VueWrapper) => (control.props() as LegacyFields).ariaLabel === '默认工作负载')!
    await kind.vm.$emit('update:modelValue', 'DaemonSet')
    expect(dialog.text()).not.toContain('新服务的配置制品')
    await dialog.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith(path, {}, expect.any(AbortSignal))
    expect(api.get).not.toHaveBeenCalledWith('/api/apps/13/config-artifacts', expect.anything(), expect.anything())
    expect(api.put).toHaveBeenCalledWith(path, {
      base_version: 7, workload_kind: 'DaemonSet', required_params: ['API_HOST'],
      secret_refs: ['API_TOKEN'], required_resources: ['endpoint/API'], certificate_refs: [],
    })
  } finally {
    wrapper.unmount()
  }
})

it('资源项弹窗按环境关联显示状态，引导缺少实例的条目登记，保留普通查看权限', async () => {
  const slots = [
    { id: 1, key: 'namespace', type: 'namespace', required: true, candidates: [],
      readiness: { label: '环境命名空间', required: true, namespace_count: 2, status: 'configured', reason: '已关联 2 个' } },
    { id: 2, key: 'image_secret', type: 'image_secret', required: true, candidates: [],
      readiness: { label: '镜像拉取 Secret', required: true, status: 'missing', reason: '1 / 2 个命名空间已有有效准备回执' } },
    { id: 3, key: 'redis/cache', type: 'redis', label: 'Redis · cache', required: false, candidates: [], source: '环境自定义',
      readiness: { label: 'Redis · cache', required: false, status: 'optional' } },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/resource-slots')
    ? { items: slots, total: slots.length } : path === '/api/resource-types' ? { types: {}, config_keys: {} }
      : { items: slots.map(({ key, type }) => ({ key, type, status: 'optional', options: [] })), selections: {}, version: 1, entries: [] }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSlotEditor, { environmentId: 5 }) })
  const { wrapper, router } = await setup(component, { tab: 'infra', panel: 'resources', slot: 'redis/cache' })
  const dialog = () => document.body.querySelector<HTMLElement>('.el-dialog')!
  const buttons = () => [...dialog().querySelectorAll('button')].map(b => b.textContent?.trim())
  try {
    const session = useSession()
    const user = session.user!
    session.apply({ ...user, permissions: ['namespace.view', 'resource.manage', 'environment.config'], global_permissions: ['environment.config', 'resource.manage'] })
    await flushPromises()
    expect(dialog().textContent).toContain('Redis · cache')
    expect(dialog().textContent).toContain('按需')
    const register = [...dialog().querySelectorAll('a')].find(a => a.textContent === '登记实例')!
    expect(new URL(register.getAttribute('href') || '', 'http://localhost').searchParams.get('for_slot')).toBe('redis/cache')
    expect(buttons()).toContain('移除资源项')
    await router.push({ path: '/environments/5', query: { tab: 'infra', panel: 'resources', slot: 'image_secret' } })
    await flushPromises()
    expect(dialog().textContent).toContain('待准备')
    expect(dialog().textContent).toContain('1 / 2')
    expect(buttons()).not.toContain('移除资源项')
    expect([...dialog().querySelectorAll('a')].map(a => a.textContent)).toContain('准备拉取凭据')
    session.apply({ ...user, permissions: ['namespace.view'], global_permissions: [] })
    await router.push({ path: '/environments/5', query: { tab: 'infra', panel: 'resources', slot: 'redis/cache' } })
    await flushPromises()
    expect(dialog().textContent).toContain('Redis · cache')
    expect(buttons()).not.toContain('移除资源项')
    expect(buttons()).not.toContain('保存关联')
    expect([...dialog().querySelectorAll('a')].map(a => a.textContent)).not.toContain('登记实例')
  } finally { wrapper.unmount() }
})

it('应用关联资源在表格上方汇总已关联与待关联的数量', async () => {
  const rows = [
    { id: 41, key: 'application::gauss_db', category: 'architecture', level: 'application', resource: 'gauss_db', groups: [], bindings: [{ id: 3, name: 'erp-db', version: 2, type: 'gauss_db' }], enabled: true, has_value: false, version: 1 },
    { id: 42, key: 'application::redis', category: 'architecture', level: 'application', resource: 'redis', groups: [], bindings: [], enabled: false, has_value: false, version: 1 },
    { id: 43, key: 'application::kafka_app', category: 'architecture', level: 'application', resource: 'kafka_app', groups: [], bindings: [], enabled: false, has_value: false, version: 1 },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/options')
    ? { apps: [], targets: [], types: {} } : { items: rows, total: rows.length }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentCatalog, { environmentId: 5, fixedCategory: 'architecture', fixedApp: 14, fixedProject: 12 }) })
  const { wrapper } = await setup(component, {})
  try {
    const summary = wrapper.get('.binding-summary').text().replace(/\s+/g, ' ')
    expect(summary).toContain('1 项已关联')
    expect(summary).toContain('2 项待关联')
    expect(summary).toContain('共 3 项')
  } finally {
    wrapper.unmount()
  }
})
