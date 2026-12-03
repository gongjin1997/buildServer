// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref } from 'vue'
import ElementPlus from 'element-plus'
import Detail from '../src/views/Detail.vue'
import { useSession } from '../src/stores/session'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { webcrypto } from 'node:crypto'
const { route, push } = vi.hoisted(() => ({route: {path:'/releases/7', params:{id:'7'}, query:{} as Record<string,string>}, push: vi.fn()}))
vi.mock('vue-router', () => ({useRoute: () => route, useRouter: () => ({push, replace: vi.fn()})}))
vi.mock('../src/api/http', () => ({api: {get: vi.fn(), post: vi.fn(), put: vi.fn()}, optionsFor: vi.fn().mockResolvedValue([])}))
vi.mock('../src/composables/workflow', () => ({
  useDraft: () => ({clean: vi.fn()}), confirmAction: vi.fn().mockResolvedValue(true),
  usePolling: () => ({start: vi.fn(), stop: vi.fn(), error: ref('')}),
}))
let wrapper: ReturnType<typeof mount>
beforeEach(() => { vi.clearAllMocks(); route.path='/releases/7'; route.query={}; setActivePinia(createPinia()) })
afterEach(() => { wrapper?.unmount(); vi.unstubAllGlobals() })
async function setup(record: Record<string, unknown>) {
  vi.mocked(api.get).mockResolvedValue(record)
  vi.mocked(api.post).mockResolvedValue({})
  useSession().apply({permissions:['job.cancel.own'], global_permissions:[], projects:[], namespaces:[], deploy_enabled:true} as unknown as Session)
  wrapper = mount(Detail, {global: {plugins:[ElementPlus], stubs: {DataTable:true, EffectiveConfig:true}}})
  await flushPromises()
}
async function click(text: string) { const button = wrapper.findAll('button').find(b => b.text()===text); expect(button).toBeDefined(); await button!.trigger('click'); await flushPromises() }
it('批准发布提交审批意见与幂等键，使用 deployments API', async () => {
  await setup({id:7,status:'pending_approval',can_approve:true})
  await wrapper.get('input').setValue('已核对配置')
  await click('批准')
  expect(api.get).toHaveBeenCalledWith('/api/deployments/7', {}, expect.any(AbortSignal))
  expect(api.post).toHaveBeenCalledWith('/api/deployments/7/approve', {comment:'已核对配置'}, {'Idempotency-Key':expect.any(String)})
})
it('审批分离由服务端 can_approve 控制入口', async () => {
  await setup({id:7,status:'pending_approval',can_approve:false})
  expect(wrapper.findAll('button').some(b => ['批准','拒绝'].includes(b.text()))).toBe(false)
})
it('取消运行中的构建保留真实业务处理函数', async () => {
  route.path='/jobs/7'
  await setup({id:7,status:'running'})
  await click('取消构建')
  expect(api.post).toHaveBeenCalledWith('/api/jobs/7/cancel', {}, {'Idempotency-Key':expect.any(String)})
})
it('ERP 任务详情显示固定连接和实际归档 JAR 的摘要', async () => {
  route.path = '/jobs/7'
  const artifactDigest = 'sha256:' + '7'.repeat(64)
  const rootDigest = 'sha256:' + '3'.repeat(64)
  await setup({
    id: 7, status: 'success', build_profile: 'erp', mode: 'full', platform: 'linux/arm64',
    environment_name: '联调环境', environment_version: 4, registry_name: '推送仓', registry_version: 3,
    base_registry_name: '基础镜像源', base_registry_version: 5, root_base_image: 'base.example/team/java:8',
    root_base_digest: rootDigest, base_image: 'base.example/team/java@' + rootDigest,
    files: [{ name: 'orders.jar', size: 128, digest: artifactDigest }],
  })
  expect(wrapper.text()).toContain('基础镜像源')
  expect(wrapper.text()).toContain('推送仓')
  expect(wrapper.text()).not.toContain('· v3')
  expect(wrapper.text()).toContain('orders.jar · 128 字节')
  expect(wrapper.text()).toContain(artifactDigest)
})
it('局域网 HTTP 没有 randomUUID 时仍能打开详情并提交幂等操作', async () => {
  vi.stubGlobal('crypto', { getRandomValues: webcrypto.getRandomValues.bind(webcrypto) })
  route.path='/jobs/7'
  await setup({id:7,status:'running'})
  expect(wrapper.text()).toContain('构建任务 #7')
  await click('取消构建')
  expect(api.post).toHaveBeenCalledWith('/api/jobs/7/cancel', {}, {
    'Idempotency-Key': expect.stringMatching(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/),
  })
})
it('命名空间档案保存语义对象和基础版本', async () => {
  route.path='/namespaces/7'
  const profile = {defaults:{replicas:2}, naming:{}, scheduling:{}}
  vi.mocked(api.get).mockImplementation(async (path) => {
    if (path.endsWith('/profile')) return {profile, ingress:{elb:5}, version:4}
    if (path==='/api/resources') return {items:[]}
    return {id:7,policy:{require_approval:true}}
  })
  useSession().apply({permissions:[],global_permissions:['environment.config'],namespaces:[],projects:[]} as unknown as Session)
  wrapper = mount(Detail, {global:{plugins:[ElementPlus],stubs:{DataTable:true}}})
  await flushPromises(); await click('保存档案')
  expect(api.put).toHaveBeenCalledWith('/api/namespaces/7/profile', {profile,ingress:{elb:5},base_version:4})
})

it('工作时间外提交的发布标明免审批，命名空间发布策略显示仅工作时间审批', async () => {
  await setup({id:7,status:'success',approval_waived:true})
  expect(wrapper.get('.approval-waived').text()).toBe('免审批时段提交')
  expect(wrapper.text()).toContain('在命名空间的工作时间外提交，按发布审批设置无需审批')
  wrapper.unmount()
  route.path='/namespaces/7'
  route.query={tab:'policy'}
  vi.mocked(api.get).mockImplementation(async (path) => {
    if (path.endsWith('/profile')) return {profile:{defaults:{},naming:{},scheduling:{}}, ingress:{}, version:1}
    if (path==='/api/resources') return {items:[]}
    return {id:7,tier:'test',environment_id:3,policy:{require_approval:true,approval_hours:{days:[1,2,3,4,5],start:'08:30',end:'17:30'}}}
  })
  useSession().apply({permissions:[],global_permissions:['environment.config','cluster.manage'],namespaces:[],projects:[]} as unknown as Session)
  wrapper = mount(Detail, {global:{plugins:[ElementPlus],stubs:{DataTable:true,RouterLink:true}}})
  await flushPromises()
  expect(wrapper.get('.policy-hours').text()).toContain('仅工作时间审批：周一至周五 08:30–17:30 提交需 1 人审批；其他时间（含周末）提交直接发布')
})

it('取消请求响应丢失时重新读取发布，已取消的记录不再显示撤销按钮', async () => {
  await setup({id:7,status:'queued',can_cancel:true})
  vi.mocked(api.get).mockResolvedValue({id:7,status:'cancelled',can_cancel:false})
  vi.mocked(api.post).mockRejectedValueOnce(Object.assign(new Error('请求超时'), {status:0}))
  await click('撤销发布申请')
  expect(wrapper.text()).toContain('已取消')
  expect(wrapper.text()).not.toContain('撤销发布申请')
  expect(wrapper.text()).not.toContain('请求超时')
})
it('待核对发布可在填写核对结论后标记为失败（REL-02）', async () => {
  await setup({id:7,status:'unknown',can_resume:true,can_resolve:true,error:'发布租约过期，请核对集群实际状态'})
  expect(wrapper.findAll('button').some(b => b.text()==='核对并继续下发')).toBe(true)
  await click('标记为失败（已人工核对）')
  expect(api.post).not.toHaveBeenCalled()
  expect(wrapper.text()).toContain('请填写核对结论')
  await wrapper.get('input[aria-label="核对结论"]').setValue('集群中仍为旧版本')
  await click('标记为失败（已人工核对）')
  expect(api.post).toHaveBeenCalledWith('/api/deployments/7/resolve', {comment:'集群中仍为旧版本'}, {'Idempotency-Key':expect.any(String)})
})
it('没有核对权限时不显示标记失败入口', async () => {
  await setup({id:7,status:'unknown',can_resume:false,can_resolve:false})
  expect(wrapper.findAll('button').some(b => b.text()==='标记为失败（已人工核对）')).toBe(false)
})
