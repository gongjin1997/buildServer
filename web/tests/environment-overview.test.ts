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

vi.mock('../src/api/http', () => ({ api: { get: vi.fn() } }))
afterEach(() => vi.resetAllMocks())

const empty = {
  readiness: [], namespaces: [], deployments: [], config_releases: [],
  units: { total: 0 }, config: { enabled: 0 }, resources: { total: 0 }, certificates: { total: 0 },
}
const link: EnvironmentPanelLink = (tab, panel, filters) => ({
  path: '/environments/7', query: { tab, panel, ...filters },
})
async function render(panelLink: EnvironmentPanelLink = link, deploy = true) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useSession().apply({ deploy_enabled: deploy, permissions: deploy ? ['deploy.view'] : [], global_permissions: [] } as unknown as Session)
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

it('按 XAC 四步展示交付进度：高亮第一个未完成的步骤，给出处理入口，并按 XAC 类型统计部署架构完成度', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty,
    readiness: [{ key: 'cluster', type: 'cluster', label: '目标集群', required: true, status: 'configured', check_status: 'success', target: 'cce' }],
    namespaces: [{ id: 1, name: 'sit', cluster_name: 'cce', projects: 2 }],
    units: { total: 3, managed: 3, deployed: 1 }, config: { enabled: 40, sensitive_pending: 2 }, resources: { total: 6 }, certificates: { total: 3 },
    architecture: { units: 3, info_complete: 1, resources_complete: 0, failed_resources: 0, missing: { redis: 1, kafka: 3, elb: 0 } },
    config_releases: [{ id: 9, status: 'success', created_at: '2026-12-01T10:00:00Z' }],
  })
  const view = await render()
  const steps = view.findAll('.overview-step')
  expect(steps.map(step => step.get('h2').text())).toEqual(['基础设施XAC 资源申请', '部署单元XAC 资源绑定', '配置XAC 系统配置', '发布XAC 配置生效'])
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
  const architecture = view.get('[aria-labelledby="architecture-title"]')
  expect(architecture.findAll('[role="meter"]').map(meter => meter.attributes('aria-label'))).toEqual([
    '部署单元信息 已填写 1 / 3 个部署单元', 'redis_cluster 已关联 2 / 3 个部署单元', 'kafka 已关联 0 / 3 个部署单元', 'ingress_elb 已关联 3 / 3 个部署单元'])
  expect(architecture.get('a').attributes('href')).toContain('panel=units')
  view.unmount()
})

it('展示环境的多条命名空间关联，单个默认检测结果不覆盖其他命名空间', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...empty, readiness: [
    { key: 'namespace', type: 'namespace', label: '环境命名空间', required: true, status: 'configured', namespace_count: 2,
      default_target: 'orders', default_check_status: 'success', check_status: 'untested' },
    { key: 'image_secret', type: 'image_secret', label: '镜像拉取 Secret', required: true, status: 'missing',
      prepared_namespace_count: 1, reason: '1 / 2 个命名空间已有有效准备回执' },
  ] })
  const view = await render()
  const checks = view.get('[aria-labelledby="readiness-title"]')
  expect(checks.text()).toContain('1 项必需资源待处理')
  expect(checks.text()).toContain('已关联 2 个')
  expect(checks.text()).toContain('默认目标 orders（检测通过）')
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
