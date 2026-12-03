// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import EnvironmentOverview from '../src/components/EnvironmentOverview.vue'
import type { EnvironmentPanelLink } from '../src/components/EnvironmentReadiness.vue'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { useSession } from '../src/stores/session'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), post: vi.fn() } }))
afterEach(() => vi.resetAllMocks())

const empty = {
  readiness: [], namespaces: [], deployments: [], config_releases: [],
  units: { total: 0 }, config: { enabled: 0 }, resources: { total: 0 }, certificates: { total: 0 },
}
const link: EnvironmentPanelLink = (tab, panel, filters) => ({
  path: '/environments/7', query: { tab, panel, ...filters },
})
async function render(panelLink: EnvironmentPanelLink = link, deploy = true, global: string[] = []) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSession().apply({ deploy_enabled: deploy, permissions: [...(deploy ? ['deploy.view'] : []), ...global], global_permissions: global } as unknown as Session)
  const router = createRouter({ history: createMemoryHistory(), routes: [
    {path:'/:pathMatch(.*)*', component:{ template:'<div />' }},
  ] })
  await router.push('/environments/7')
  const wrapper = mount(EnvironmentOverview, { props: { environmentId: 7, panelLink }, global: { plugins: [router, pinia, ElementPlus] } })
  await flushPromises()
  return wrapper
}

it('将已关联但检测失败的必需资源置顶，区分关联和通过检测，可选项独立展开', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty, readiness: [
    { key: 'namespace', type: 'namespace', label: '命名空间', required: true, status: 'configured', check_status: 'untested', target: 'sit' },
    { key: 'cluster', type: 'cluster', label: '目标集群', required: true, status: 'configured', check_status: 'failed', target: 'cluster-sit' },
    { key: 'swr', type: 'swr', label: '拉取仓库', required: false, status: 'optional' },
  ] })
  const view = await render()
  expect(view.text()).toContain('1 项必需资源待处理')
  expect(view.text()).toContain('2 / 2')
  const checks = view.get('[aria-labelledby="readiness-title"]')
  expect(checks.find('li').text()).toContain('目标集群')
  expect(checks.find('li').text()).toContain('检测失败')
  expect(checks.get('details').attributes('open')).toBeUndefined()
  expect(checks.get('details').text()).toContain('拉取仓库')
  expect(checks.get('a').attributes('href')).toContain('panel=resources')
  view.unmount()
})

it('只有成功检测才显示通过，全部已关联但未测时保留检查入口', async () => {
  const cluster = { key: 'cluster', type: 'cluster', label: '目标集群', required: true, status: 'configured' }
  vi.mocked(api.get).mockResolvedValueOnce({ ...empty, readiness: [{ ...cluster, check_status: 'untested' }] })
    .mockResolvedValueOnce({ ...empty, readiness: [{ ...cluster, check_status: 'success' }] })
  const view = await render()
  expect(view.text()).toContain('必需资源均已关联')
  expect(view.text()).toContain('1 项尚未验证通过')
  expect(view.get('a[aria-label="目标集群，查看检测"]').attributes('href')).toContain('panel=resources')
  await view.setProps({ environmentId: 8 })
  await flushPromises()
  expect(view.text()).toContain('必需资源均已通过检测')
  expect(view.find('a[aria-label="目标集群，查看检测"]').exists()).toBe(false)
  view.unmount()
})

it('将两类交付按时间排序，链接保持环境范围并携带待核验筛选或批次编号', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty, units: { total: 2, draft: 2 },
    config_releases: [{ id: 3, status: 'success', created_at: '2026-11-29T12:00:00Z' }],
    deployments: [{ id: 1, service_name: '订单服务', kind:'deploy', status:'failed', created_at:'2026-11-30T13:00:00Z' }],
  })
  const view = await render()
  const records = view.get('[aria-labelledby="activity-title"]')
  expect(records.findAll('li').map(row => row.get('a').text())).toEqual(['订单服务', '批次 #3'])
  expect(records.findAll('li')[0]!.get('a').attributes('href')).toBe('/releases/1')
  expect(records.findAll('li')[1]!.get('a').attributes('href')).toContain('open_batch=3')
  expect(records.findAll('nav a').find(a => a.text() === '发布记录')?.attributes('href')).toContain('environment_id=7&tab=history')
  expect(view.get('a[aria-label="部署单元，核验部署单元"]').attributes('href')).toContain('units_lifecycle=draft')
  view.unmount()
})

it('按四步展示交付进度：高亮第一个未完成的步骤，给出处理入口，不再展示部署架构完成度', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty,
    readiness: [{ key: 'cluster', type: 'cluster', label: '目标集群', required: true, status: 'configured', check_status: 'success', target: 'cce' }],
    namespaces: [{ id: 1, name: 'sit', cluster_name: 'cce', projects: 2 }],
    units: { total: 3, managed: 3, deployed: 1 }, config: { enabled: 40, sensitive_pending: 2 }, resources: { total: 6 }, certificates: { total: 3 },
    architecture: { units: 3, info_complete: 1, resources_complete: 0, failed_resources: 0, missing: { redis: 1, kafka: 3, elb: 0 } },
    config_releases: [{ id: 9, status: 'success', created_at: '2026-12-01T10:00:00Z' }],
  })
  const view = await render()
  const steps = view.findAll('.overview-step')
  expect(steps.map(step => step.get('h2').text())).toEqual(['基础设施资源申请', '部署单元资源绑定', '配置系统配置', '发布配置生效'])
  expect(steps[0]!.text()).toContain('已完成')
  expect(steps[0]!.attributes('aria-current')).toBeUndefined()
  expect(steps[1]!.attributes('aria-current')).toBe('step')
  expect(steps[1]!.text()).toContain('待完善')
  expect(steps[1]!.text()).toContain('1 / 3 已填写')
  expect(steps[1]!.get('a').attributes('href')).toContain('panel=units')
  expect(steps[2]!.text()).toContain('2 项待补')
  expect(steps[2]!.get('a').attributes('href')).toContain('panel=sensitive')
  expect(steps[3]!.text()).toContain('批次 #9')
  expect(steps[3]!.text()).toContain('1 / 3')
  expect(view.find('[aria-labelledby="architecture-title"]').exists()).toBe(false)
  expect(view.find('[role="meter"]').exists()).toBe(false)
  view.unmount()
})

it('展示环境的多条命名空间关联，单个默认检测结果不覆盖其他命名空间', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty, readiness: [
    { key: 'namespace', type: 'namespace', label: '环境命名空间', required: true, status: 'configured', namespace_count: 2,
      checked_namespace_count: 1, default_target: 'orders', default_check_status: 'success', check_status: 'untested' },
    { key: 'image_secret', type: 'image_secret', label: '镜像拉取 Secret', required: true, status: 'missing',
      prepared_namespace_count: 1, reason: '1 / 2 个命名空间已有有效准备回执' },
  ] })
  const view = await render()
  const checks = view.get('[aria-labelledby="readiness-title"]')
  expect(checks.text()).toContain('1 项必需资源待处理')
  expect(checks.text()).toContain('已关联 2 个 · 1 / 2 已检测')
  expect(checks.text()).not.toContain('检测通过')
  expect(checks.text()).toContain('1 / 2 个命名空间已有有效准备回执')
  expect(checks.get('a[aria-label="环境命名空间，查看命名空间"]').attributes('href')).toContain('panel=namespaces')
  view.unmount()
})

it('空数据和只读权限下正常展示状态，不给出检测成功或不可访问入口', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty, namespaces: null, deployments: null, config_releases: null })
  const view = await render(() => undefined, false)
  expect(view.text()).toContain('当前没有必需资源要求')
  expect(view.text()).toContain('暂无交付记录')
  expect(view.text()).not.toMatch(/均已检测|均已通过检测|均已就绪/)
  expect(view.findAll('a')).toHaveLength(0)
  view.unmount()
})

it('切换环境时清空旧结果，接口失败能重试', async () => {
  vi.mocked(api.get).mockResolvedValueOnce({ ...empty, namespaces: [{ id: 1, name: 'old-ns', projects: 1 }] })
    .mockRejectedValueOnce(new Error('暂时无法读取')).mockResolvedValueOnce(empty)
  const view = await render()
  expect(view.text()).toContain('old-ns')
  await view.setProps({ environmentId: 8 })
  await flushPromises()
  expect(view.text()).not.toContain('old-ns')
  expect(view.text()).toContain('暂时无法读取')
  await view.get('button').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('暂无交付记录')
  expect(api.get).toHaveBeenLastCalledWith('/api/environments/8/overview', {}, expect.any(AbortSignal))
  view.unmount()
})

const cluster = { key: 'cluster', type: 'cluster', label: '目标 CCE 集群', required: true, status: 'configured', target: 'cce-sit' }
const namespaceItem = { key: 'namespace', type: 'namespace', label: '环境命名空间', required: true, status: 'configured', namespace_count: 2 }
const twoNamespaces = [
  { id: 1, name: 'apps', cluster_name: 'cce-sit', projects: 1, check_status: 'untested', approvals: 1 },
  { id: 2, name: 'workers', cluster_name: 'cce-sit', projects: 0, check_status: 'untested', approvals: 0 },
]
function infraCard(view: Awaited<ReturnType<typeof render>>) {
  return view.findAll('.overview-step').find(step => step.get('h2').text().startsWith('基础设施'))!
}
function facts(card: ReturnType<typeof infraCard>) {
  return card.findAll('.step-facts > div').map(row => [row.get('dt'), ...row.findAll('dd')].map(cell => cell.text()).join(' · '))
}

it('基础设施卡片逐项显示检测结果，检测按钮一次检测全部命名空间后刷新', async () => {
  let finish!: (value: unknown) => void
  vi.mocked(api.post).mockImplementation(() => new Promise(resolve => { finish = resolve }))
  vi.mocked(api.get).mockResolvedValueOnce({ ...empty, namespaces: twoNamespaces, readiness: [
    { ...cluster, check_status: 'untested' },
    { ...namespaceItem, check_status: 'untested', checked_namespace_count: 0 },
  ] }).mockResolvedValueOnce({ ...empty, readiness: [
    { ...cluster, check_status: 'success', check_source: 'environment', checked_at: '2026-12-03T02:00:00Z' },
    { ...namespaceItem, check_status: 'failed', checked_namespace_count: 1, failed_namespace_count: 1, check_message: 'workers：集群返回 HTTP 404（NotFound：对象不存在）' },
  ], namespaces: [{ ...twoNamespaces[0], check_status: 'success' }, { ...twoNamespaces[1], check_status: 'failed', check_message: '集群返回 HTTP 404' }] })
  const view = await render(link, true, ['environment.config'])
  let card = infraCard(view)
  expect(facts(card)).toEqual(['目标 CCE 集群 · 未检测', '环境命名空间 · 0 / 2 已检测', '资源台账 · 0 项'])
  const check = card.get('button[aria-label="检测基础设施"]')
  expect(check.text()).toBe('检测')
  expect(check.attributes('disabled')).toBeUndefined()
  await check.trigger('click')
  expect(api.post).toHaveBeenCalledWith('/api/environments/7/checks/run')
  expect(infraCard(view).get('button[aria-label="检测基础设施"]').text()).toBe('检测中')
  finish({ items: [], success: 2, failed: 1, skipped: 0 })
  await flushPromises()
  expect(api.get).toHaveBeenCalledTimes(2)
  card = infraCard(view)
  expect(facts(card)).toEqual(['目标 CCE 集群 · 检测通过', '环境命名空间 · 检测失败（1 / 2） · workers：集群返回 HTTP 404（NotFound：对象不存在）', '资源台账 · 0 项'])
  expect(card.get('.step-state').text()).toBe('检测失败')
  expect(card.get('.fact-detail').attributes('title')).toBe('workers：集群返回 HTTP 404（NotFound：对象不存在）')
  expect(card.findAll('dd')[0]!.attributes('data-tone')).toBe('success')
  expect(card.findAll('dd')[1]!.attributes('data-tone')).toBe('danger')
  expect(card.get('button[aria-label="检测基础设施"]').text()).toBe('检测')
  const namespaces = view.get('[aria-labelledby="namespaces-title"]').findAll('li').map(row => row.get('.ns-check').text())
  expect(namespaces).toEqual(['检测通过', '检测失败'])
  expect(document.body.textContent).toContain('检测完成：2 项通过，1 项失败')
  view.unmount()
})

it('全部命名空间通过才算检测通过，集群连接测试可代替环境检测，失败显示原因', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty, namespaces: twoNamespaces, readiness: [
    { ...cluster, check_status: 'success', check_source: 'connection' },
    { ...namespaceItem, check_status: 'success', checked_namespace_count: 2 },
    { key: 'redis', type: 'redis', label: 'Redis', required: true, status: 'configured', check_status: 'failed', check_message: '端点 6379 无法连通' },
  ] })
  const view = await render(link, true, ['environment.config'])
  expect(facts(infraCard(view))).toEqual(['目标 CCE 集群 · 检测通过 · 集群连接测试通过', '环境命名空间 · 2 / 2 检测通过', 'Redis · 检测失败 · 端点 6379 无法连通', '资源台账 · 0 项'])
  const readiness = view.get('[aria-labelledby="readiness-title"]')
  expect(readiness.text()).toContain('2 / 2 检测通过')
  expect(readiness.text()).toContain('cce-sit · 集群连接测试通过')
  view.unmount()
})

it('没有环境配置权限或没有可检测对象时检测按钮不可用', async () => {
  vi.mocked(api.get).mockResolvedValueOnce({ ...empty, namespaces: twoNamespaces, readiness: [{ ...cluster, check_status: 'untested' }] })
    .mockResolvedValueOnce({ ...empty, readiness: [{ ...cluster, status: 'missing', reason: '集群「开发集群」的连接尚未配置' }, { ...namespaceItem, namespace_count: 0, status: 'missing' }] })
  const reader = await render()
  const denied = infraCard(reader).get('button[aria-label="检测基础设施"]')
  expect(denied.attributes('disabled')).toBeDefined()
  expect(denied.attributes('title')).toBe('需要环境配置权限')
  await denied.trigger('click')
  expect(api.post).not.toHaveBeenCalled()
  reader.unmount()
  const admin = await render(link, true, ['environment.config'])
  const card = infraCard(admin)
  expect(card.get('button[aria-label="检测基础设施"]').attributes('disabled')).toBeDefined()
  expect(card.get('button[aria-label="检测基础设施"]').attributes('title')).toBe('尚未关联集群、命名空间或必需资源')
  expect(facts(card)).toEqual(['目标 CCE 集群 · 待配置 · 集群「开发集群」的连接尚未配置', '环境命名空间 · 尚未关联', '资源台账 · 0 项'])
  admin.unmount()
})

it('发布步骤给出发布审批入口和需要审批的命名空间数', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty, namespaces: twoNamespaces, units: { total: 1 } })
  const view = await render()
  const release = view.findAll('.overview-step').find(step => step.get('h2').text().startsWith('发布'))!
  const approvals = release.findAll('.step-facts > div').find(row => row.get('dt').text() === '发布审批')!
  expect(approvals.get('dd').text()).toBe('1 / 2 个命名空间需审批')
  expect(approvals.get('a').attributes('href')).toContain('panel=approvals')
  view.unmount()
  // Namespaces that ask for approval only within their 工作时间 are counted apart.
  vi.mocked(api.get).mockResolvedValue({ ...empty, units: { total: 1 }, namespaces: twoNamespaces.map(ns => ({ ...ns, approvals: 1,
    ...(ns.id === 1 ? { approval_hours: { days: [1, 2, 3, 4, 5], start: '08:30', end: '17:30', tz: 'Asia/Shanghai' } } : {}) })) })
  const hours = await render()
  const step = hours.findAll('.overview-step').find(item => item.get('h2').text().startsWith('发布'))!
  expect(step.findAll('.step-facts > div').find(row => row.get('dt').text() === '发布审批')!.get('dd').text())
    .toBe('2 / 2 个命名空间需审批（1 个仅工作时间）')
  hours.unmount()
})
