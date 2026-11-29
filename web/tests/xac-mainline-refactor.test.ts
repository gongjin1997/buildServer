// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import { api, request } from '../src/api/http'
import { useSession } from '../src/stores/session'
import type { Session } from '../src/api/types'
import ServiceLiveDrift from '../src/components/ServiceLiveDrift.vue'
import EnvironmentConfigGovernance from '../src/components/EnvironmentConfigGovernance.vue'
import Detail from '../src/views/Detail.vue'
import ServiceDetail from '../src/views/ServiceDetail.vue'
import { configDeliveryProfileLabel, configDeliveryProfiles, environmentExtendedFields } from '../src/domain/environment'

vi.mock('../src/api/http', () => ({
  api: { get: vi.fn(), post: vi.fn(), put: vi.fn(), del: vi.fn() },
  request: vi.fn(),
  optionsFor: vi.fn().mockResolvedValue([]),
  ApiError: class ApiError extends Error {
    status = 500
    code = ''
  },
}))
vi.mock('../src/composables/workflow', async (original) => {
  const actual = await original<typeof import('../src/composables/workflow')>()
  return {
    ...actual,
    confirmAction: vi.fn().mockResolvedValue(true),
  }
})

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
})
afterEach(() => {
  document.body.replaceChildren()
})

it('配置交付模式只提供已实现的两种渲染形态，并提供扩展环境字段', () => {
  expect(configDeliveryProfiles.map((p) => p.value)).toEqual(['swr-spring-secret', 'cce-cnnc-shared'])
  expect(configDeliveryProfileLabel('swr-spring-secret')).toContain('Spring Secret')
  expect(configDeliveryProfileLabel('cce-cnnc-shared')).toContain('中核 CCE 共享配置包')
  expect(environmentExtendedFields.map((f) => f.key)).toEqual([
    'config_delivery_profile',
    'arch',
    'slice',
    'docker_env',
  ])
})

it('ServiceLiveDrift 展示漂移对象明细与一致状态', async () => {
  vi.mocked(request).mockResolvedValueOnce({
    service_id: 11,
    in_sync: false,
    drifted_count: 1,
    diffs: [
      {
        object: 'Deployment/orders-app',
        field: 'spec.replicas',
        desired: 3,
        live: 1,
        severity: 'warning',
      },
    ],
  })
  const view = mount(ServiceLiveDrift, {
    props: { serviceId: 11 },
    global: { plugins: [ElementPlus] },
  })
  try {
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/api/services/11/live-drift', expect.objectContaining({ timeoutMs: 40000 }))
    expect(view.text()).toContain('检测到 1 项漂移')
    expect(view.text()).toContain('Deployment/orders-app')
    // Machine tokens are shown in plain language.
    expect(view.text()).toContain('副本数')
    expect(view.find('[title="spec.replicas"]').exists()).toBe(true)
  } finally {
    view.unmount()
  }
})

it('EnvironmentConfigGovernance 支持废弃键登记、删除与配置键反查', async () => {
  const pinia = createPinia()
  useSession(pinia).apply({
    global_permissions: ['environment.config'],
    permissions: ['environment.config'],
    projects: [],
    namespaces: [],
  } as unknown as Session)
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path.endsWith('/config-deprecations')) {
      return { items: [{ id: 5, key_name: 'LEGACY_KEY', ddl_time: '2026-12-31T00:00:00Z', prompt: '请改用 NEW_KEY', status: 'active' }] }
    }
    if (path.endsWith('/config-references')) {
      return {
        key: 'DATASOURCE_URL',
        total: 1,
        items: [{ source_type: 'environment_catalog', ref_kind: 'definition', key_name: 'DATASOURCE_URL', level: 'default' }],
      }
    }
    return { items: [] }
  }) as typeof api.get)
  vi.mocked(api.post).mockResolvedValue({ id: 6, key_name: 'OLD_ENDPOINT' })
  vi.mocked(api.del).mockResolvedValue(undefined)
  const view = mount(EnvironmentConfigGovernance, {
    props: { environmentId: 9 },
    global: { plugins: [ElementPlus, pinia] },
  })
  try {
    await flushPromises()
    expect(view.text()).toContain('LEGACY_KEY')
    expect(view.text()).toContain('请改用 NEW_KEY')
    await view.get('input[aria-label="反查配置键"]').setValue('DATASOURCE_URL')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/environments/9/config-references', { key: 'DATASOURCE_URL' })
    expect(view.text()).toContain('共检索到 1 处引用')
    await view.get('input[aria-label="废弃配置键"]').setValue('OLD_ENDPOINT')
    await view.findAll('button').find((b) => b.text() === '登记废弃')!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/environments/9/config-deprecations', expect.objectContaining({
      key_name: 'OLD_ENDPOINT',
      status: 'active',
    }))
    await view.findAll('button').find((b) => b.text() === '移除')!.trigger('click')
    await flushPromises()
    expect(api.del).toHaveBeenCalledWith('/api/environments/9/config-deprecations/5')
  } finally {
    view.unmount()
  }
})

it('Detail 页支持 verifying 状态发布单的人工中止滚动验证（abort-rollout）', async () => {
  const pinia = createPinia()
  useSession(pinia).apply({
    global_permissions: ['platform.admin'],
    permissions: ['service.operate'],
    projects: [],
    namespaces: [],
    deploy_enabled: true,
  } as unknown as Session)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/releases/:id', component: Detail }],
  })
  await router.push('/releases/42')
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path.endsWith('/log')) return { offset: 0, text: '' }
    return { id: 42, status: 'verifying', can_abort_rollout: true, service_id: 7 }
  }) as typeof api.get)
  vi.mocked(api.post).mockResolvedValue({ id: 42, status: 'failed' })
  const view = mount(Detail, {
    global: { plugins: [ElementPlus, pinia, router], stubs: { DataTable: true, ContextTrail: true, ExecutionOutput: true } },
  })
  try {
    await flushPromises()
    const abortBtn = view.findAll('button').find((b) => b.text() === '中止滚动验证')
    expect(abortBtn).toBeDefined()
    await abortBtn!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith(
      '/api/deployments/42/abort-rollout',
      { reason: '操作员人工中止滚动验证' },
      { 'Idempotency-Key': expect.any(String) },
    )
  } finally {
    view.unmount()
  }
})

function mountUnit(record: Record<string, unknown>, unitRecord: Record<string, unknown>, path: string, permissions = ['namespace.view', 'service.config', 'service.deploy', 'resource.view', 'service.create']) {
  const pinia = createPinia()
  useSession(pinia).apply({
    global_permissions: ['platform.admin', ...permissions], permissions, projects: [], namespaces: [], deploy_enabled: true,
  } as unknown as Session)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/services/:id', name: 'services-detail', component: ServiceDetail }, { path: '/environments/:environmentId/services/:id', name: 'environment-service', component: ServiceDetail }],
  })
  vi.mocked(api.get).mockImplementation((async (url: string) => {
    if (url === '/api/services/' + record.id) return record
    if (url.endsWith('/units/' + record.id)) return unitRecord
    if (url === '/api/environments/' + record.environment_id) return { id: record.environment_id, name: '生产' }
    if (url.endsWith('/binding-resources')) return { items: [] }
    return { items: [], total: 0 }
  }) as typeof api.get)
  return router.push(path).then(() => ({
    router,
    view: mount(ServiceDetail, {
      global: {
        plugins: [ElementPlus, pinia, router],
        stubs: {
          PageHeader: true, ContextTrail: true, DataTable: true,
          WorkloadManifest: { template: '<div data-test="workload-manifest-stub" />' },
          EnvironmentSystemConfig: { props: ['view', 'fixedUnit'], template: '<div data-test="unit-config" :data-view="view" :data-unit="fixedUnit" />' },
          UnitBindingsEditor: { template: '<div data-test="unit-bindings" />' },
          EnvironmentCertificateReferences: true,
          ServiceLiveConfig: true, ServiceLiveDrift: true, ServiceRuntime: true, ServiceConfigArtifact: true,
          EffectiveConfig: true, ServiceRevisions: true, DeploymentDialog: true, RollbackDialog: true,
        },
      },
    }),
  }))
}
const managedUnit = {
  id: 8, name: 'erp-orders', mode: 'managed', lifecycle_mode: 'managed', environment_id: 2, environment_bound: true,
  namespace_id: 3, project_id: 1, app_id: 5, cluster_name: 'cnnc-pro', namespace_name: 'cnnc-erp',
  origin_du: 'metaerp-orders', real_du_name: 'cnnc-orders-pro', config_delivery_profile: 'cce-cnnc-shared',
  revision: 2, current_revision_id: 2, deployed_revision_id: 2, deployed_revision: 2,
  spec: { workload: { kind: 'Deployment' }, replicas: 2 },
  permissions: { 'service.config': true, 'service.deploy': true },
}

it('部署单元页按 概览 / 配置 / 资源与证书 / 工作负载 / 发布 / 运行与线上 组织，并在单元页内编辑环境单元', async () => {
  const unitRecord = { id: 8, mode: 'managed', name: 'erp-orders', ready: false, missing: ['数据库'], version: 4,
    origin_du: 'metaerp-orders', real_du_name: 'cnnc-orders-pro', own_origin_du: '', own_real_du_name: 'cnnc-orders-pro',
    config_delivery_profile: 'cce-cnnc-shared', env_config_delivery_profile: '', lifecycle_mode: 'managed',
    attributes: { appId: 'c000-055' }, own_attributes: {}, bindings: [] }
  const { view, router } = await mountUnit(managedUnit, unitRecord, '/environments/2/services/8?tab=overview')
  try {
    await flushPromises()
    expect(view.findAll('.el-tabs__item').map((el) => el.text().trim())).toEqual(['概览', '配置', '资源与证书', '工作负载', '发布', '运行与线上'])
    expect(view.text()).toContain('metaerp-orders')
    expect(view.text()).toContain('cnnc-orders-pro')
    expect(view.text()).toContain('中核 CCE 共享配置包')
    expect(view.text()).toContain('沿用应用部署架构')
    expect(view.text()).toContain('补齐所需资源与配置后才可发布')
    expect(view.findAll('button').find((b) => b.text() === '发布镜像')!.attributes('disabled')).toBeDefined()
    await view.findAll('button').find((b) => b.text() === '前往资源与证书')!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query).toMatchObject({ tab: 'resources', sub: 'bindings' })
    expect(view.find('[data-test="unit-bindings"]').exists()).toBe(true)
    await router.push('/environments/2/services/8?tab=config')
    await flushPromises()
    expect(view.get('[data-test="unit-config"]').attributes()).toMatchObject({ 'data-view': 'unit', 'data-unit': '8' })
    expect(view.text()).toContain('查看')
    // Old bookmarks land on the matching tab and view.
    await router.push('/environments/2/services/8?tab=manifest')
    await flushPromises()
    expect(router.currentRoute.value.query).toMatchObject({ tab: 'workload', sub: 'manifest' })
    expect(view.find('[data-test="workload-manifest-stub"]').exists()).toBe(true)
    await router.push('/environments/2/services/8?tab=live-drift')
    await flushPromises()
    expect(router.currentRoute.value.query).toMatchObject({ tab: 'runtime', sub: 'drift' })
  } finally {
    view.unmount()
  }
})

it('来自快照的待核验单元只能查看与在线核验，不能发布或接管', async () => {
  const draft = { ...managedUnit, id: 9, name: 'cnnc-sip-btp-sit1501-app', mode: 'image_only', lifecycle_mode: 'draft',
    spec: { mode: 'image_only', target: { kind: 'Deployment', name: 'cnnc-sip-btp-sit1501-app', container: 'app', image: 'swr.example.com/metaerp_sdk/sip-btp:1.0.3' } },
    deployed_revision_id: null, deployed_revision: null, revision: 1, current_revision_id: 11, permissions: { 'service.deploy': true, 'service.config': true } }
  vi.mocked(api.post).mockResolvedValue({ id: 9, lifecycle_mode: 'image_only' })
  const { view } = await mountUnit(draft, { id: 9, mode: 'image_only', lifecycle_mode: 'draft', version: 3, attributes: {}, own_attributes: {}, bindings: [] }, '/environments/2/services/9')
  try {
    await flushPromises()
    expect(view.findAll('.el-tabs__item').map((el) => el.text().trim())).toEqual(['概览', '工作负载', '发布', '运行与线上'])
    expect(view.text()).toContain('待核验')
    expect(view.text()).toContain('此部署单元来自离线快照，尚未在线核验')
    expect(view.text()).toContain('sip-btp:1.0.3')
    const buttons = view.findAll('button').map((b) => b.text())
    expect(buttons).not.toContain('发布镜像')
    expect(buttons).not.toContain('整套配置接管')
    expect(buttons).not.toContain('编辑标识')
    await view.findAll('button').find((b) => b.text() === '在线核验')!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/environments/2/units/9/verify', { base_version: 3 })
  } finally {
    view.unmount()
  }
})
