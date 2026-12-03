// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { DOMWrapper, enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus, { ElMessage } from 'element-plus'
import { api, ApiError } from '../src/api/http'
import type { Session } from '../src/api/types'
import { useSession } from '../src/stores/session'
import CCEBaselinePanel from '../src/components/CCEBaselinePanel.vue'
import EnvironmentDetail from '../src/views/EnvironmentDetail.vue'

vi.mock('../src/api/http', async (load) => ({
  ...await load<typeof import('../src/api/http')>(),
  api: { get: vi.fn(), post: vi.fn() },
}))
vi.mock('../src/components/EnvironmentSystemConfig.vue', () => ({ default: { template: '<section />' } }))
vi.mock('../src/components/EnvironmentInfoEditor.vue', () => ({ default: { template: '<section />' } }))
enableAutoUnmount(afterEach)
afterEach(() => { ElMessage.closeAll(); vi.restoreAllMocks(); localStorage.clear(); document.body.replaceChildren() })
const endpoint = '/api/environments/7/cce-baseline'
const snapshot = {
  format: 'swr-cce-snapshot-v1', collected_at: '2026-11-27T00:00:00Z',
  cluster: { name: 'test-cluster', tiers: ['test'] },
  namespaces: [{ name: 'test-ns', workloads: [{
    name: 'orders', kind: 'Deployment', uid: 'workload-uid', replicas: 1,
    containers: [{ name: 'orders', image: 'registry.example/org/orders:1',
      env: [{ name: 'TOKEN', value: 'snapshot-secret-sentinel' }] }],
  }] }],
}
function plan(size = 1) {
  return {
    cluster_name: 'test-cluster', tier: 'test', collected_at: snapshot.collected_at,
    source_digest: 'snapshot-sha256', namespaces: ['test-ns'], warnings: ['有工作负载尚未接入'],
    counts: { applications: size, units: size, fields: size },
    resources: [{ key: 'db', name: '数据库', type: 'endpoint', attributes: { password: 'resource-secret-sentinel' } }],
    applications: Array.from({ length: size }, (_, i) => ({
      key: `app-${i}`, project_key: 'orders-project', name: `app-${i}`, display_name: `订单${i}`,
      organization: 'org', repository: `repo-${i}`,
    })),
    units: Array.from({ length: size }, (_, i) => ({
      key: `unit-${i}`, name: `workload-${i}`, namespace: 'test-ns', app_key: `app-${i}`,
      kind: 'Deployment', uid: `uid-${i}`, image: `registry.example/org/repo-${i}:1`, container: 'main',
      secret_refs: ['db-password'], certificate_refs: ['tls'], observed: { password: 'observed-secret-sentinel' },
    })),
    fields: Array.from({ length: size }, (_, i) => ({
      key: `CONFIG_${i}`, category: 'runtime', kind: i % 2 === 0 ? 'secret_env' : 'env',
      scope: i % 2 === 0 ? 'unit' : 'environment', app_key: `app-${i}`, unit: `unit-${i}`,
      namespace: 'test-ns', source: `configmap:settings-${i}`, value: i % 2 === 0 ? 'field-secret-sentinel' : 'ordinary-value-sentinel',
      secret: i % 2 === 0, pending: i % 2 === 0, reason: i % 2 === 0 ? '敏感字段需手工配置' : '',
    })),
  }
}
const counts = { create: 8, update: 1, keep: 2, pending: 1, project_create: 1 }
function previewResult(overrides: Partial<ReturnType<typeof initialPreview>> = {}) { return { ...initialPreview(), ...overrides } }
function initialPreview() {
  return {
    plan: plan(), counts, preview_token: 'approved-token', already_applied: false,
    actions: Array.from({ length: 35 }, (_, i) => ({
      type: 'application', key: `action-${i}`, name: `动作${i}`, action: i % 2 ? 'keep' : 'create', reason: '来源于快照',
    })),
  }
}
function baseline(size = 1) {
  return { id: 17, source_digest: 'input-identity-sha256', created_at: '2026-11-27T01:00:00Z', plan: plan(size), result: { counts } }
}
beforeEach(() => {
  vi.resetAllMocks()
  vi.mocked(api.get).mockResolvedValue({ baseline: null })
  vi.mocked(api.post).mockResolvedValue(previewResult())
})
const render = () => mount(CCEBaselinePanel, { attachTo: document.body, props: { environmentId: 7 }, global: { plugins: [ElementPlus] } })
type View = { findAll(selector: string): DOMWrapper<Element>[] }
const button = (view: View, name: string) => view.findAll('button').find(item => item.text().trim() === name)!
async function choose(view: Pick<ReturnType<typeof render>, 'get'>, file = new File([JSON.stringify(snapshot)], 'cce-snapshot.json')) {
  const input = view.get<HTMLInputElement>('input[type=file]')
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
  await flushPromises()
  return file
}
async function preview(view: View) {
  await button(view, '预览导入').trigger('click')
  await flushPromises()
}
function deferred<T>() {
  let resolve!: (value: T) => void, reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

it('上传原始快照与名称映射，预览前30动作后携带同一输入和token确认，再刷新GET并通知父组件', async () => {
  const view = render()
  await flushPromises()
  expect(view.text()).toContain('当前环境尚未导入')
  expect(button(view, '预览导入').attributes('disabled')).toBeDefined()
  expect(button(view, '确认导入')).toBeUndefined()
  expect(api.get).toHaveBeenCalledWith(endpoint, {}, expect.any(AbortSignal))
  await choose(view)
  await view.get('#cce-display-names').setValue('orders 订单应用\n')
  await view.get('#cce-repository-aliases').setValue('org/orders=orders\n')
  await view.get('#cce-project-names').setValue('{"orders-project":"订单项目"}')
  await preview(view)
  const input = { snapshot, display_names: 'orders 订单应用\n', repository_aliases: { 'org/orders': 'orders' }, project_names: { 'orders-project': '订单项目' } }
  expect(api.post).toHaveBeenCalledExactlyOnceWith(endpoint + '/preview', input, undefined, expect.any(AbortSignal))
  expect(view.get('[aria-label="预览汇总"]').text()).toContain('新增8更新1保留2待处理1快照工作负载1')
  expect(view.get('table[aria-label="预览动作"]').findAll('tbody tr')).toHaveLength(30)
  expect(view.text()).toContain('有工作负载尚未接入')
  expect(view.text()).not.toContain('动作30')
  expect(view.text()).not.toContain('snapshot-secret-sentinel')
  expect(view.text()).not.toContain('field-secret-sentinel')
  vi.mocked(api.get).mockResolvedValue({ baseline: baseline() })
  vi.mocked(api.post).mockResolvedValue({ id: 17, counts, already_applied: false })
  await button(view, '确认导入').trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenLastCalledWith(endpoint + '/apply', { ...input, preview_token: 'approved-token' }, undefined, expect.any(AbortSignal))
  expect(api.get).toHaveBeenCalledTimes(2)
  expect(view.emitted('applied')).toEqual([[]])
  expect(view.text()).toContain('输入身份摘要input-identity-sha256')
  expect(view.text()).toContain('快照摘要snapshot-sha256')
  expect(button(view, '确认导入')).toBeUndefined()
})

it('现场包自动填充名称、别名和项目映射，只发送内嵌快照与映射而非文件路径或envelope', async () => {
  const view = render()
  const envelope = {
    format: 'swr-cce-baseline-input-v1', snapshot, display_names: 'orders 订单',
    repository_aliases: { 'org/orders': 'order-service' }, project_names: { org: '订单项目' },
    snapshot_path: '/offline/private/cce-snapshot.json', display_names_path: '/offline/private/app-name.txt',
  }
  await choose(view, new File([JSON.stringify(envelope)], '现场包.json'))
  expect(view.get<HTMLTextAreaElement>('#cce-display-names').element.value).toBe(envelope.display_names)
  expect(JSON.parse(view.get<HTMLTextAreaElement>('#cce-repository-aliases').element.value)).toEqual(envelope.repository_aliases)
  expect(JSON.parse(view.get<HTMLTextAreaElement>('#cce-project-names').element.value)).toEqual(envelope.project_names)
  await preview(view)
  const sent = vi.mocked(api.post).mock.calls[0][1]
  expect(sent).toEqual({ snapshot, display_names: envelope.display_names, repository_aliases: envelope.repository_aliases, project_names: envelope.project_names })
  expect(JSON.stringify(sent)).not.toContain('/offline/private')
  expect(JSON.stringify(sent)).not.toContain('swr-cce-baseline-input-v1')
  await button(view, '确认导入').trigger('click')
  await flushPromises()
  expect(vi.mocked(api.post).mock.calls[1][1]).toEqual({ ...sent as object, preview_token: 'approved-token' })
})

it.each(['cce-display-names', 'cce-repository-aliases', 'cce-project-names'])('修改 %s 立即失效预览，下一次确认只能使用新token', async id => {
  const view = render()
  await choose(view)
  await preview(view)
  await view.get('#' + id).setValue(id === 'cce-project-names' ? '{"project":"新项目"}' : 'repo=new-name')
  expect(button(view, '确认导入')).toBeUndefined()
  vi.mocked(api.post).mockResolvedValue(previewResult({ preview_token: 'fresh-token' }))
  await preview(view)
  await button(view, '确认导入').trigger('click')
  await flushPromises()
  expect(vi.mocked(api.post).mock.calls[2][1]).toMatchObject({ preview_token: 'fresh-token' })
})

it('替换文件立即失效预览，新文件读取完成前不允许预览或确认', async () => {
  const view = render()
  await choose(view)
  await preview(view)
  const reading = deferred<string>()
  const file = new File(['placeholder'], 'next.json')
  Object.defineProperty(file, 'text', { value: () => reading.promise })
  await choose(view, file)
  expect(button(view, '确认导入')).toBeUndefined()
  expect(button(view, '预览导入').attributes('disabled')).toBeDefined()
  reading.resolve(JSON.stringify({ ...snapshot, collected_at: '2026-11-26T00:00:00Z' }))
  await flushPromises()
  await preview(view)
  expect(vi.mocked(api.post).mock.lastCall?.[1]).toMatchObject({ snapshot: { collected_at: '2026-11-26T00:00:00Z' } })
})

it.each(['CCE_BASELINE_PLAN_CHANGED', 'CCE_BASELINE_PREVIEW_REQUIRED', 'CCE_BASELINE_PLAN_REQUIRED'])('%s 冲突丢弃旧预览并要求重预览', async code => {
  const view = render()
  await choose(view)
  await preview(view)
  vi.mocked(api.post).mockRejectedValueOnce(new ApiError(409, '预览已失效', code))
  await button(view, '确认导入').trigger('click')
  await flushPromises()
  expect(view.get('p[role=alert]').text()).toContain('请重新预览后确认')
  expect(button(view, '确认导入')).toBeUndefined()
  expect(view.emitted('applied')).toBeUndefined()
  await preview(view)
  expect(vi.mocked(api.post).mock.lastCall?.[0]).toBe(endpoint + '/preview')
  expect(vi.mocked(api.post).mock.lastCall?.[1]).not.toHaveProperty('preview_token')
})

it('已导入预览不提供确认按钮，既有记录入口读取GET并显示记录编号', async () => {
  const view = render()
  await choose(view)
  vi.mocked(api.post).mockResolvedValue(previewResult({ already_applied: true, preview_token: '', actions: [] }))
  vi.mocked(api.get).mockResolvedValue({ baseline: baseline() })
  await preview(view)
  expect(view.text()).toContain('该输入已导入')
  expect(button(view, '确认导入')).toBeUndefined()
  await button(view, '查看既有基线').trigger('click')
  await flushPromises()
  expect(view.get('section[aria-label="已导入基线"]').text()).toContain('#17')
  expect(api.get).toHaveBeenCalledTimes(3)
  expect(api.post).toHaveBeenCalledTimes(1)
})

it('GET已有基线展示来源与离线状态，所有长清单分页，字段支持状态/作用域过滤且不渲染配置值', async () => {
  vi.mocked(api.get).mockResolvedValue({ baseline: baseline(23) })
  const view = render()
  await flushPromises()
  // Timestamps are shown in Beijing time rather than as raw ISO strings.
  expect(view.text()).not.toContain(snapshot.collected_at)
  expect(view.text()).toContain('2026/11/27 08:00')
  expect(view.text()).toContain('input-identity-sha256')
  expect(view.text()).toContain('snapshot-sha256')
  expect(view.text()).toContain('离线快照 · 待核验')
  expect(view.text()).toContain('configmap:settings-0')
  expect(view.text()).toContain('待配置')
  for (const forbidden of ['field-secret-sentinel', 'ordinary-value-sentinel', 'resource-secret-sentinel', 'observed-secret-sentinel']) {
    expect(view.html()).not.toContain(forbidden)
  }
  for (const name of ['应用清单', '快照工作负载', '字段清单']) {
    const section = view.get(`section[aria-label="${name}"]`)
    expect(section.findAll('tbody tr')).toHaveLength(20)
    await section.get('button.btn-next').trigger('click')
    expect(section.findAll('tbody tr')).toHaveLength(3)
  }
  await view.get('#cce-baseline-query').setValue('app-22')
  expect(view.get('table[aria-label="应用清单"]').findAll('tbody tr')).toHaveLength(1)
  expect(view.get('table[aria-label="字段清单"]').findAll('tbody tr')).toHaveLength(1)
  await view.get('#cce-baseline-query').setValue('')
  await view.get('select[aria-label="字段状态"]').setValue('pending')
  expect(view.get('table[aria-label="字段清单"]').findAll('tbody tr')).toHaveLength(12)
  await view.get('select[aria-label="字段作用域"]').setValue('environment')
  expect(view.text()).toContain('没有匹配的字段')
  await view.get('select[aria-label="字段状态"]').setValue('recorded')
  expect(view.get('table[aria-label="字段清单"]').findAll('tbody tr')).toHaveLength(11)
})

it.each([
  ['broken.json', '{"secret":"do-not-echo-this"', 'JSON 格式错误'],
  ['array.json', '[]', '必须是 JSON 对象'],
  ['null.json', 'null', '必须是 JSON 对象'],
  ['empty.json', '', '非空 JSON'],
  ['wrong.txt', '{}', '非空 JSON'],
  ['envelope.json', '{"format":"swr-cce-baseline-input-v1","snapshot":"/private/path"}', 'snapshot 必须是 JSON 对象'],
  ['envelope.json', JSON.stringify({ format: 'swr-cce-baseline-input-v1', snapshot, display_names: {} }), 'display_names 必须是文本'],
  ['envelope.json', JSON.stringify({ format: 'swr-cce-baseline-input-v1', snapshot, project_names: { project: 123 } }), '名称和值都应为字符串'],
])('拒绝无效文件 %s (%s) 并显示可恢复错误', async (name, content, message) => {
  const view = render()
  await choose(view, new File([content], name))
  expect(view.get('p[role=alert]').text()).toContain(message)
  expect(view.text()).not.toContain('do-not-echo-this')
  expect(button(view, '预览导入').attributes('disabled')).toBeDefined()
  expect(api.post).not.toHaveBeenCalled()
  await choose(view)
  expect(button(view, '预览导入').attributes('disabled')).toBeUndefined()
})

it('4MiB限制先于读取执行，多个文件也不可上传', async () => {
  const view = render()
  const file = new File(['{}'], 'large.json')
  Object.defineProperty(file, 'size', { value: 4 * 1024 * 1024 + 1 })
  const read = vi.spyOn(file, 'text')
  await choose(view, file)
  expect(read).not.toHaveBeenCalled()
  expect(view.get('p[role=alert]').text()).toContain('4 MiB')
  const input = view.get<HTMLInputElement>('input[type=file]')
  Object.defineProperty(input.element, 'files', { value: [new File(['{}'], 'a.json'), new File(['{}'], 'b.json')], configurable: true })
  await input.trigger('change')
  expect(view.get('p[role=alert]').text()).toContain('1 个')
  expect(api.post).not.toHaveBeenCalled()
})

it.each(['cce-repository-aliases', 'cce-project-names'])('映射 %s 校验失败不会发送请求，修复后可预览', async id => {
  const view = render()
  await choose(view)
  await view.get('#' + id).setValue('{"key":123}')
  await preview(view)
  expect(view.get('p[role=alert]').text()).toContain('名称和值都应为字符串')
  expect(api.post).not.toHaveBeenCalled()
  await view.get('#' + id).setValue('{"key":"value"}')
  await preview(view)
  expect(api.post).toHaveBeenCalledTimes(1)
})

it('修改输入时忽略迟到的预览，即使请求忽略取消信号也不能恢复旧token', async () => {
  const old = deferred<ReturnType<typeof initialPreview>>()
  vi.mocked(api.post).mockReturnValueOnce(old.promise)
  const view = render()
  await choose(view)
  await preview(view)
  const signal = vi.mocked(api.post).mock.calls[0][3]
  await view.get('#cce-display-names').setValue('orders 新名称')
  expect(signal?.aborted).toBe(true)
  await preview(view)
  old.resolve(previewResult({ preview_token: 'stale-token' }))
  await flushPromises()
  await button(view, '确认导入').trigger('click')
  await flushPromises()
  expect(vi.mocked(api.post).mock.lastCall?.[1]).toMatchObject({ display_names: 'orders 新名称', preview_token: 'approved-token' })
})

it('切换环境清空文件/映射/预览，忽略旧环境GET和预览成功或失败响应', async () => {
  const oldGet = deferred<{ baseline: ReturnType<typeof baseline> }>()
  const oldPreview = deferred<ReturnType<typeof initialPreview>>()
  vi.mocked(api.get).mockReturnValueOnce(oldGet.promise)
  vi.mocked(api.post).mockReturnValueOnce(oldPreview.promise)
  const view = render()
  await choose(view)
  await view.get('#cce-display-names').setValue('旧环境名称')
  await preview(view)
  await view.setProps({ environmentId: 8 })
  await flushPromises()
  oldGet.resolve({ baseline: baseline() })
  oldPreview.reject(new ApiError(500, '旧环境错误'))
  await flushPromises()
  expect(view.text()).not.toContain('旧环境错误')
  expect(view.text()).not.toContain('input-identity-sha256')
  expect(view.get<HTMLTextAreaElement>('#cce-display-names').element.value).toBe('')
  expect(button(view, '确认导入')).toBeUndefined()
  expect(button(view, '预览导入').attributes('disabled')).toBeDefined()
  expect(api.get).toHaveBeenLastCalledWith('/api/environments/8/cce-baseline', {}, expect.any(AbortSignal))
})

it('切换环境后旧文件读取和旧apply结果不能覆盖新状态或触发applied', async () => {
  const oldRead = deferred<string>()
  const file = new File(['pending'], 'old.json')
  Object.defineProperty(file, 'text', { value: () => oldRead.promise })
  const view = render()
  await choose(view, file)
  await view.setProps({ environmentId: 8 })
  await choose(view)
  oldRead.resolve(JSON.stringify({ ...snapshot, collected_at: 'old-time' }))
  await flushPromises()
  await preview(view)
  expect(vi.mocked(api.post).mock.lastCall?.[1]).toMatchObject({ snapshot })
  const apply = deferred<{ id: number; counts: typeof counts; already_applied: boolean }>()
  vi.mocked(api.post).mockReturnValueOnce(apply.promise)
  await button(view, '确认导入').trigger('click')
  const signal = vi.mocked(api.post).mock.lastCall?.[3]
  await view.setProps({ environmentId: 9 })
  apply.resolve({ id: 17, counts, already_applied: false })
  await flushPromises()
  expect(signal?.aborted).toBe(true)
  expect(view.emitted('applied')).toBeUndefined()
  expect(api.get).toHaveBeenLastCalledWith('/api/environments/9/cce-baseline', {}, expect.any(AbortSignal))
})

it('GET失败可重试，预览失败可重试，确认时锁定输入并阻止重复提交', async () => {
  vi.mocked(api.get).mockRejectedValueOnce(new Error('读取失败'))
  const view = render()
  await flushPromises()
  expect(view.get('p[role=alert]').text()).toContain('读取失败')
  await button(view, '刷新基线').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('当前环境尚未导入')
  await choose(view)
  vi.mocked(api.post).mockRejectedValueOnce(new Error('快照与环境级别不一致'))
  await preview(view)
  expect(view.get('p[role=alert]').text()).toContain('快照与环境级别不一致')
  await preview(view)
  const pending = deferred<{ id: number; counts: typeof counts; already_applied: boolean }>()
  vi.mocked(api.post).mockReturnValueOnce(pending.promise)
  await button(view, '确认导入').trigger('click')
  await button(view, '确认导入').trigger('click')
  expect(api.post).toHaveBeenCalledTimes(3)
  expect(view.get('input[type=file]').attributes('disabled')).toBeDefined()
  expect(view.get('#cce-display-names').attributes('disabled')).toBeDefined()
  pending.resolve({ id: 17, counts, already_applied: true })
  await flushPromises()
  expect(view.emitted('applied')).toEqual([[]])
})

async function renderEnvironment(globalPermissions: string[], permissions = globalPermissions, selectedPanel = 'cce-baseline') {
  const pinia = createPinia()
  const session = useSession(pinia)
  session.apply({ global_permissions: globalPermissions, permissions, projects: [], namespaces: [] } as unknown as Session)
  vi.mocked(api.get).mockImplementation((async (path: string) => path.endsWith('/cce-baseline')
    ? { baseline: null } : { id: 7, name: '测试环境', code: 'test', platform: 'cce', tier: 'test' }) as typeof api.get)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments/:id', component: EnvironmentDetail }] })
  await router.push({ path: '/environments/7', query: { tab: selectedPanel === 'cce-baseline' ? 'tools' : 'config', panel: selectedPanel } })
  const view = mount(EnvironmentDetail, {
    attachTo: document.body,
    global: { plugins: [ElementPlus, pinia, router], stubs: {
      EnvironmentSystemConfig: true, EnvironmentUnits: true, EnvironmentRequest: true,
      EnvironmentInfoEditor: true, EnvironmentCatalog: true, EditorDialog: true, DataTable: true,
      EnvironmentNamespaces: true, Resources: true, EnvironmentSlotEditor: true, EnvironmentPreparations: true,
    } },
  })
  await flushPromises()
  return { view, router, session }
}

it('集群快照是基础设施步骤条上的工具链接，没有隐藏菜单；点击进入并在 applied 后刷新环境', async () => {
  const { view, router } = await renderEnvironment(['platform.admin', 'environment.config'], undefined, 'global')
  expect(router.currentRoute.value.query).toMatchObject({ tab: 'config', panel: 'global' })
  expect(view.find('input[type=file]').exists()).toBe(false)
  expect(view.get('[aria-label="环境交付主线"]').text()).not.toContain('CCE 基线')
  expect(view.find('button[aria-label="更多环境操作"]').exists()).toBe(false)
  // 配置 keeps its tools on the strip; 旧配置集 only shows while old sets apply, 公共默认值 moved to 配置模板.
  expect(view.get('nav[aria-label="配置工具"]').findAll('a').map(link => link.text())).toEqual(['渲染模板', '废弃与引用', '目录更新与迁移'])
  await router.push({ path: '/environments/7', query: { tab: 'infra', panel: 'namespaces' } })
  await flushPromises()
  const tools = view.get('nav[aria-label="基础设施工具"]')
  expect(tools.findAll('a').map(link => link.text())).toEqual(['集群快照'])
  await tools.get('a').trigger('click')
  await flushPromises()
  expect(router.currentRoute.value.query).toMatchObject({ tab: 'tools', panel: 'cce-baseline' })
  // The tool opens under its step: 基础设施 stays selected and the tool link is the current page.
  expect(view.get('[role=tab][aria-selected=true]').text()).toContain('基础设施')
  expect(view.get('nav[aria-label="基础设施工具"] a[aria-current=page]').text()).toBe('集群快照')
  await vi.waitFor(() => expect(view.find('input[type=file]').exists()).toBe(true))
  const panel = view.getComponent(CCEBaselinePanel)
  await choose(panel)
  await preview(panel)
  vi.mocked(api.post).mockResolvedValue({ id: 17, counts, already_applied: false })
  await button(panel, '确认导入').trigger('click')
  await flushPromises()
  expect(vi.mocked(api.get).mock.calls.filter(([path]) => path === '/api/environments/7')).toHaveLength(2)
})

it.each([{ globalPermissions: [] }, { globalPermissions: ['environment.config'] }])('没有platform.admin全局权限时隐藏入口，手工URL也不加载基线 ($globalPermissions)', async ({ globalPermissions }) => {
  const { view } = await renderEnvironment(globalPermissions, ['environment.config', 'platform.admin'])
  expect(view.findAll('.panel-tools a').some(link => link.text() === '集群快照')).toBe(false)
  expect(view.find('input[type=file]').exists()).toBe(false)
  expect(api.get).not.toHaveBeenCalledWith(endpoint, expect.anything(), expect.anything())
})

it('仅持有platform.admin也可进入铺底工具，权限撤销后卸载面板', async () => {
  const { view, router, session } = await renderEnvironment(['platform.admin'])
  expect(router.currentRoute.value.query).toMatchObject({ tab: 'tools', panel: 'cce-baseline' })
  await vi.waitFor(() => expect(view.find('input[type=file]').exists()).toBe(true))
  expect(view.get('.panel-tools a[aria-current=page]').text()).toBe('集群快照')
  session.apply({ global_permissions: [], permissions: [], projects: [], namespaces: [] } as unknown as Session)
  await flushPromises()
  expect(view.find('input[type=file]').exists()).toBe(false)
})
