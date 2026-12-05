// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { computed, defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { useSession } from '../src/stores/session'
import Resources from '../src/views/Resources.vue'
import { environmentIdentityKey } from '../src/composables/environmentIdentity'
import { ledgerStateTag, offeredTypes } from '../src/domain/environmentInfrastructure'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), put: vi.fn(), post: vi.fn() }, fetchAll: vi.fn().mockResolvedValue([]) }))
vi.mock('../src/composables/workflow', async (load) => ({
  ...await load<typeof import('../src/composables/workflow')>(),
  confirmAction: vi.fn().mockResolvedValue(true),
}))

const types = {
  redis: { label: 'DCS (Redis)', attributes: { host: { label: '主机', required: true }, port: { label: '端口', required: true } } },
  etcd: { label: 'etcd 集群', attributes: { endpoints: { label: '服务端点', required: true } } },
  kafka: { label: 'Kafka', retired: true, attributes: {} },
}
const rows = [
  { id: 11, name: 'redis-cluster-uat15', type: 'redis', scope_type: 'environment', scope_id: 7, scope_name: '测试环境', state: 'linked', check: 'success',
    source: 'manual', source_label: '手工录入', created_at: '2026-12-02T11:25:06Z', created_by_name: '管理员', updated_at: '2026-12-03T02:00:00Z', updated_by_name: '运维',
    slot_names: ['redis-cluster-uat15'], requirement_keys: ['redis'], attributes: { host: '10.0.0.1', port: 6379 }, missing: [], bound_services: [], bound_apps: [] },
  { id: 12, name: 'etcd-uat15', type: 'etcd', scope_type: 'environment', scope_id: 7, scope_name: '测试环境', state: 'pending', check: 'untested',
    source: 'deploy_arch', source_label: '部署架构', created_at: '2026-12-04T01:00:00Z', created_by_name: '管理员', updated_at: '2026-12-04T01:00:00Z', updated_by_name: '管理员',
    missing: ['服务端点'], attributes: {}, bound_services: [], bound_apps: [] },
  { id: 'slot-gauss_cluster', slot_key: 'gauss_cluster', name: 'gauss-cluster-uat15', type: 'gauss_cluster', type_label: 'Gauss 集群', state: 'pending', check: 'untested',
    required: false, source: '平台预置', source_label: '平台预置', readiness: { key: 'gauss_cluster', type: 'gauss_cluster', label: 'Gauss 集群', required: false, status: 'missing' } },
]

afterEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
})

async function render(query: Record<string, string> = {}) {
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path === '/api/resource-types') return { types, config_keys: {} }
    if (path === '/api/environments/7/resources') return { items: rows, total: rows.length }
    if (path.startsWith('/api/resources/')) return { total: 0, items: [] }
    if (path === '/api/workspace/context') return { environments: [], projects: [], apps: [], namespaces: [], project_namespaces: [], services: [] }
    return { items: [], total: 0 }
  }) as typeof api.get)
  const pinia = createPinia()
  const permissions = ['resource.view', 'resource.manage', 'environment.config']
  useSession(pinia).apply({ global_permissions: permissions, permissions } as unknown as Session)
  const page = defineComponent({ render: () => h(Resources, { environmentId: 7 }) })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments/7', component: page }] })
  await router.push({ path: '/environments/7', query: { tab: 'infra', panel: 'resources', ...query } })
  const wrapper = mount(RouterView, {
    attachTo: document.body,
    global: {
      plugins: [pinia, router, ElementPlus],
      provide: { [environmentIdentityKey as symbol]: computed(() => ({ name: '测试环境', code: 'uat15' })) },
      stubs: { EnvironmentConfigTransfer: { template: '<span class="transfer-stub">导入 导出</span>' } },
    },
  })
  await flushPromises()
  return { wrapper, router }
}

it('资源台账按参考平台的资源管理排列：操作紧随序号，状态、检测结果、添加方式与创建人分列', async () => {
  const { wrapper } = await render()
  const headers = wrapper.findAll('thead th').map(th => th.text()).filter(Boolean)
  expect(headers).toEqual(['序号', '操作', '资源名称', '资源类型', '状态', '检测结果', '添加方式', '创建时间', '创建人', '最后更新时间', '最后更新人'])
  const rowOf = (name: string) => wrapper.findAll('tbody tr').find(row => row.text().includes(name))!
  expect(rowOf('redis-cluster-uat15').text()).toContain('已关联')
  expect(rowOf('redis-cluster-uat15').text()).toContain('检测通过')
  expect(rowOf('redis-cluster-uat15').text()).toContain('KEY：redis-cluster-uat15')
  expect(rowOf('redis-cluster-uat15').text()).toContain('运维')
  // A resource named before its details are known, and an item without an instance, are 待创建.
  expect(rowOf('etcd-uat15').text()).toContain('待创建')
  expect(rowOf('etcd-uat15').text()).toContain('部署架构')
  expect(rowOf('gauss-cluster-uat15').text()).toContain('待创建')
  expect(rowOf('gauss-cluster-uat15').text()).toContain('按需')
  // Instances have 编辑 / 查看 / 删除 / 检测 as icons; an item only links to its editor, and cannot be selected.
  expect(rowOf('etcd-uat15').findAll('button[aria-label]').map(b => b.attributes('aria-label'))).toEqual([
    '编辑资源 etcd-uat15', '查看资源 etcd-uat15', '删除资源 etcd-uat15', '连通检测 etcd-uat15'])
  expect(rowOf('gauss-cluster-uat15').find('input[type=checkbox]').attributes('disabled')).toBeDefined()
  // The toolbar of the reference platform: 新增, 批量删除, 一键检测, then 导入/导出 and 添加资源项.
  expect(wrapper.find('.table-actions').text()).toMatch(/^新增\s*批量删除\s*一键检测.*导入 导出.*添加资源项/)
  wrapper.unmount()
})

it('筛选写入地址并随请求发送；一键检测、批量删除与查看', async () => {
  const { wrapper, router } = await render({ ledger_state: 'pending', ledger_source: '部署架构' })
  expect(vi.mocked(api.get).mock.calls.some(([path, params]) => path === '/api/environments/7/resources'
    && (params as Record<string, unknown>)?.state === 'pending' && (params as Record<string, unknown>)?.source === '部署架构')).toBe(true)
  await wrapper.findAll('.ledger-filters button').find(b => b.text() === '重置')!.trigger('click')
  await flushPromises()
  expect(router.currentRoute.value.query.ledger_state).toBeUndefined()

  vi.mocked(api.post).mockResolvedValueOnce({ items: [{ name: 'redis-cluster-uat15', status: 'success', message: '' }], counts: { success: 1 } })
  await wrapper.findAll('.table-actions button').find(b => b.text() === '一键检测')!.trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/api/environments/7/resources/check', {})

  const rowOf = (name: string) => wrapper.findAll('tbody tr').find(row => row.text().includes(name))!
  await rowOf('etcd-uat15').find('input[type=checkbox]').setValue(true)
  await flushPromises()
  vi.mocked(api.post).mockReset()
  vi.mocked(api.post).mockImplementation((async (path: string) => path === '/api/recycle/preview'
    ? { can_apply: true, token: 'preview-token', blockers: [], candidates: [] } : { batch_id: 1, items: [] }) as typeof api.post)
  await wrapper.findAll('.table-actions button').find(b => b.text() === '批量删除')!.trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/api/recycle/preview', { target: { type: 'resource', id: 12 }, selected: [] })
  expect(api.post).toHaveBeenCalledWith('/api/recycle/apply', { target: { type: 'resource', id: 12 }, selected: [], preview_token: 'preview-token' }, expect.anything())

  await rowOf('etcd-uat15').find('button[aria-label="查看资源 etcd-uat15"]').trigger('click')
  await flushPromises()
  const dialog = document.body.querySelector('.resource-detail-dialog')!
  expect(dialog.textContent).toContain('待补充：服务端点')
  expect(dialog.textContent).toContain('部署架构')
  wrapper.unmount()
})

it('不再使用的资源类型不出现在新增与筛选的选项中，已有资源保留类型', () => {
  expect(offeredTypes(types).map(([key]) => key)).toEqual(['redis', 'etcd'])
  expect(offeredTypes(types, 'kafka').map(([key]) => key)).toEqual(['redis', 'etcd', 'kafka'])
  expect(ledgerStateTag({ slot_key: 'kafka', state: 'pending', required: true }).tone).toBe('warning')
  expect(ledgerStateTag({ slot_key: 'kafka', state: 'pending', required: false }).tone).toBe('info')
})
