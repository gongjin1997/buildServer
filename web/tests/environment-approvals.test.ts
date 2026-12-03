// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import EnvironmentApprovalPolicies from '../src/components/EnvironmentApprovalPolicies.vue'
import EnvironmentDetail from '../src/views/EnvironmentDetail.vue'
import { api, fetchAll } from '../src/api/http'
import type { Session } from '../src/api/types'
import { useSession } from '../src/stores/session'

vi.mock('../src/api/http', async (load) => ({
  ...await load<typeof import('../src/api/http')>(),
  api: { get: vi.fn(), post: vi.fn(), put: vi.fn() },
  fetchAll: vi.fn(),
}))
enableAutoUnmount(afterEach)
afterEach(() => { ElMessage.closeAll(); vi.resetAllMocks(); document.body.replaceChildren() })

const dev = { id: 1, name: 'cnnc-chc-sit1501', tier: 'dev', cluster_id: 1, cluster_name: '开发集群', environment_id: 7,
  policy: { hpa_enabled: true, max_replicas: 20, ingress: { enabled: true }, service_types: ['ClusterIP', 'NodePort'] } }
const prod = { id: 5, name: 'cnnc-chc-pro', tier: 'prod', cluster_id: 3, cluster_name: '生产集群', environment_id: 7,
  policy: { require_approval: false, min_approvals: 2, rollout_timeout: 900 } }

function session(global: string[], namespaces: { id: number; perms: string[] }[] = []) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSession().apply({ deploy_enabled: true, permissions: [...new Set([...global, 'namespace.view', 'deploy.view'])], global_permissions: global,
    namespaces, projects: [] } as unknown as Session)
  return pinia
}
async function render(global: string[], namespaces: { id: number; perms: string[] }[] = []) {
  const pinia = session(global, namespaces)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' } }] })
  await router.push('/environments/7')
  const view = mount(EnvironmentApprovalPolicies, { props: { environmentId: 7 }, attachTo: document.body, global: { plugins: [ElementPlus, pinia, router] } })
  await flushPromises()
  return view
}
function control(view: VueWrapper, name: 'ElSwitch' | 'ElInputNumber', label: string) {
  return view.findAllComponents({ name }).find(component => component.props('ariaLabel') === label)!
}
function rows(view: VueWrapper) {
  return view.findAll('.el-table__body tr').map(row => row.findAll('td').map(cell => cell.text()))
}

it('列出环境的命名空间发布审批，生产命名空间始终审批，修改后只更新审批字段并保留其他策略', async () => {
  vi.mocked(fetchAll).mockResolvedValue([dev, prod])
  vi.mocked(api.put).mockResolvedValue({})
  const view = await render(['cluster.manage', 'namespace.view'])
  expect(fetchAll).toHaveBeenCalledWith('/api/namespaces', { environment_id: 7 }, expect.any(AbortSignal))
  expect(view.get('h3').text()).toBe('发布审批')
  expect(view.get('.production-note').text()).toContain('生产命名空间 cnnc-chc-pro 的发布始终需要审批（至少 1 人），不能关闭')
  const table = rows(view)
  expect(table.map(cells => cells[0])).toEqual(['cnnc-chc-pro生产生产集群', 'cnnc-chc-sit1501开发集群'])
  expect(table[0]![5]).toContain('发布前需 2 人审批')
  expect(table[1]![5]).toContain('发布前需 1 人审批')
  const production = control(view, 'ElSwitch', 'cnnc-chc-pro 需要审批')
  expect(production.props('modelValue')).toBe(true)
  expect(production.props('disabled')).toBe(true)
  expect(table[0]![1]).toContain('生产始终审批')
  expect(control(view, 'ElSwitch', 'cnnc-chc-sit1501 需要审批').props('disabled')).toBe(false)
  expect(view.find('.approval-changes').exists()).toBe(false)

  control(view, 'ElSwitch', 'cnnc-chc-sit1501 需要审批').vm.$emit('update:modelValue', false)
  control(view, 'ElInputNumber', 'cnnc-chc-sit1501 就绪超时（秒）').vm.$emit('update:modelValue', 1200)
  await flushPromises()
  expect(rows(view)[1]![5]).toContain('无需审批，提交后直接发布')
  expect(control(view, 'ElInputNumber', 'cnnc-chc-sit1501 最少审批人数').props('disabled')).toBe(true)
  expect(view.get('.approval-changes').text()).toContain('已修改 1 个命名空间')
  control(view, 'ElInputNumber', 'cnnc-chc-pro 最少审批人数').vm.$emit('update:modelValue', 3)
  control(view, 'ElSwitch', 'cnnc-chc-pro 需要平台管理员确认').vm.$emit('update:modelValue', true)
  await flushPromises()
  expect(rows(view)[0]![5]).toContain('发布前需 3 人审批，只计平台管理员')
  vi.mocked(fetchAll).mockResolvedValue([
    { ...dev, policy: { ...dev.policy, require_approval: false, min_approvals: 1, require_admin_approval: false, rollout_timeout: 1200 } },
    { ...prod, policy: { ...prod.policy, min_approvals: 3, require_admin_approval: true } },
  ])
  await view.findAll('.approval-changes button').find(button => button.text() === '保存')!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledTimes(2)
  expect(api.put).toHaveBeenCalledWith('/api/namespaces/1?environment_id=7', {
    name: 'cnnc-chc-sit1501', tier: 'dev', cluster_id: 1, environment_id: 7,
    policy: { hpa_enabled: true, max_replicas: 20, ingress: { enabled: true }, service_types: ['ClusterIP', 'NodePort'],
      require_approval: false, min_approvals: 1, require_admin_approval: false, rollout_timeout: 1200 },
  })
  expect(api.put).toHaveBeenCalledWith('/api/namespaces/5?environment_id=7', expect.objectContaining({
    policy: { require_approval: false, min_approvals: 3, require_admin_approval: true, rollout_timeout: 900 },
  }))
  expect(fetchAll).toHaveBeenCalledTimes(2)
  expect(view.find('.approval-changes').exists()).toBe(false)
  expect(document.body.textContent).toContain('已保存 2 个命名空间的发布审批')
})

it('保存失败的命名空间保留输入并显示原因', async () => {
  vi.mocked(fetchAll).mockResolvedValue([dev])
  vi.mocked(api.put).mockRejectedValue(new Error('命名空间归属已变化，请重新加载'))
  const view = await render(['cluster.manage', 'namespace.view'])
  control(view, 'ElSwitch', 'cnnc-chc-sit1501 需要平台管理员确认').vm.$emit('update:modelValue', true)
  await flushPromises()
  await view.findAll('.approval-changes button').find(button => button.text() === '保存')!.trigger('click')
  await flushPromises()
  expect(view.get('.el-alert--error').text()).toContain('cnnc-chc-sit1501：命名空间归属已变化，请重新加载')
  expect(control(view, 'ElSwitch', 'cnnc-chc-sit1501 需要平台管理员确认').props('modelValue')).toBe(true)
  expect(view.get('.approval-changes').text()).toContain('已修改 1 个命名空间')
  await view.findAll('.approval-changes button').find(button => button.text() === '放弃')!.trigger('click')
  expect(control(view, 'ElSwitch', 'cnnc-chc-sit1501 需要平台管理员确认').props('modelValue')).toBe(false)
  expect(view.find('.approval-changes').exists()).toBe(false)
})

it('没有集群管理权限时只读展示', async () => {
  vi.mocked(fetchAll).mockResolvedValue([dev, prod])
  const view = await render(['namespace.view'], [{ id: 1, perms: ['namespace.view'] }, { id: 5, perms: ['namespace.view'] }])
  expect(view.text()).toContain('只读：调整发布审批需要集群管理权限')
  for (const component of view.findAllComponents({ name: 'ElSwitch' })) expect(component.props('disabled')).toBe(true)
  for (const component of view.findAllComponents({ name: 'ElInputNumber' })) expect(component.props('disabled')).toBe(true)
  expect(rows(view)[1]![5]).toContain('发布前需 1 人审批')
  expect(view.findAll('.policy-link').map(link => link.attributes('href'))).toEqual(['/environments/7/namespaces/5?tab=policy', '/environments/7/namespaces/1?tab=policy'])
})

it('环境「发布」步骤同时列出配置生效与发布审批', async () => {
  const pinia = session(['platform.admin', 'environment.config', 'cluster.manage', 'namespace.view'])
  vi.mocked(api.get).mockImplementation(async path => path === '/api/environments/7'
    ? { id: 7, name: '开发环境SIT15', code: 'sit15', tier: 'dev', platform: 'cce', config_policy: 'levels-v1', namespaces: [{ id: 1, name: dev.name }] }
    : { items: [], total: 0 })
  vi.mocked(fetchAll).mockResolvedValue([dev])
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments/:id', component: EnvironmentDetail }] })
  await router.push({ path: '/environments/7', query: { tab: 'release', panel: 'approvals' } })
  const view = mount(EnvironmentDetail, { attachTo: document.body, global: { plugins: [ElementPlus, pinia, router], stubs: {
    EnvironmentInfoEditor: true, EnvironmentReleases: true, DataTable: true } } })
  await flushPromises()
  await vi.waitFor(() => expect(view.find('#approval-policies-title').exists()).toBe(true))
  const strip = view.get('nav[aria-label="发布内容"]')
  expect(strip.findAll('a').map(link => link.text())).toEqual(['配置生效', '发布审批'])
  expect(strip.get('[aria-current="page"]').text()).toBe('发布审批')
  expect(view.text()).toContain('cnnc-chc-sit1501')
})
