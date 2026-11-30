// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import ElementPlus from 'element-plus'
import { api, ApiError } from '../src/api/http'
import type { LegacyFields } from '../src/api/legacy'
import DeploymentDialog from '../src/components/DeploymentDialog.vue'
import ReleasePlanPreview from '../src/components/ReleasePlanPreview.vue'
import RollbackDialog from '../src/components/RollbackDialog.vue'

const navigation = vi.hoisted(() => ({ push: vi.fn() }))
vi.mock('vue-router', () => ({ useRouter: () => navigation, onBeforeRouteLeave: vi.fn(), onBeforeRouteUpdate: vi.fn() }))
vi.mock('../src/api/http', async (original) => {
  const actual = await original<typeof import('../src/api/http')>()
  return { ...actual, api: { get: vi.fn(), post: vi.fn() } }
})
afterEach(() => vi.resetAllMocks())

const dialog = defineComponent({
  props: ['modelValue', 'canSave', 'confirmText', 'error'],
  emits: ['save'],
  template: '<section v-if="modelValue" role="dialog"><slot/><p v-if="error">{{ error }}</p><button :disabled="!canSave" @click="$emit(\'save\')">{{ confirmText }}</button></section>',
})
const object: LegacyFields = { kind: 'Deployment', name: 'fixture', namespace: 'test', change: 'changed', yaml: 'kind: Deployment\nmetadata: {name: fixture}', sources: [] }
const fixture = { ready: true, preview_token: 'plan-v1', target_image: 'registry.invalid/team/fixture@sha256:immutable', resources: [object], dependencies: [] }

it('shows the fixed release YAML and submits its token, then refreshes a stale confirmation', async () => {
  let previewCount = 0
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path.endsWith('/builds')) return { items: [{ id: 12, image: 'fixture:v1', digest: 'digest' }], total: 1 }
    if (path.endsWith('/release-target')) {
      previewCount++
      return { ...fixture, preview_token: `plan-v${previewCount}` }
    }
    return { name: '服务', id: 4, permissions: { 'service.deploy': true } }
  }) as typeof api.get)
  vi.mocked(api.post).mockRejectedValueOnce(new ApiError(409, '发布计划已经变化', 'RELEASE_PLAN_CHANGED')).mockResolvedValueOnce({ id: 23 })
  const wrapper = mount(DeploymentDialog, {
    props: { serviceId: 4, jobId: 12 },
    global: { plugins: [ElementPlus], stubs: { EditorDialog: dialog, ContextTrail: true } },
  })
  const submit = () => wrapper.findAll('button').find((button) => button.text() === '提交发布')!
  try {
    expect((submit().element as HTMLButtonElement).disabled).toBe(true)
    await flushPromises()
    expect(wrapper.get('pre').text()).toContain('kind: Deployment')
    expect((submit().element as HTMLButtonElement).disabled).toBe(false)
    await submit().trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(1, '/api/services/4/deployments',
      { job_id: 12, preview_token: 'plan-v1', remark: '' }, { 'Idempotency-Key': expect.any(String) })
    expect(wrapper.text()).toContain('发布计划已经变化')
    await submit().trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(2, '/api/services/4/deployments',
      { job_id: 12, preview_token: 'plan-v2', remark: '' }, { 'Idempotency-Key': expect.any(String) })
    expect(navigation.push).toHaveBeenCalledWith('/releases/23')
  } finally {
    wrapper.unmount()
  }
})

it('reads the selected historical YAML and submits the rollback preview token', async () => {
  vi.mocked(api.get).mockResolvedValue({ ...fixture, source_deployment_id: 9, baseline_id: 12 })
  vi.mocked(api.post).mockResolvedValue({ id: 37 })
  const wrapper = mount(RollbackDialog, {
    props: { serviceId: 4, deploymentId: 9 }, global: { plugins: [ElementPlus], stubs: { EditorDialog: dialog } },
  })
  try {
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/services/4/rollback-preview', { target_deployment_id: 9 }, expect.any(AbortSignal))
    expect(wrapper.get('pre').text()).toContain('kind: Deployment')
    await wrapper.findAll('button').find((button) => button.text() === '提交回滚')!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/services/4/rollback', { target_deployment_id: 9, preview_token: 'plan-v1' },
      { 'Idempotency-Key': expect.any(String) })
    expect(navigation.push).toHaveBeenCalledWith('/releases/37')
  } finally {
    wrapper.unmount()
  }
})

it('区分现场一致和同镜像配置更新，并标出只读核对回执', async () => {
  const wrapper = mount(ReleasePlanPreview, {props:{plan:{resources:[],dependencies:[],release_effect:'no_change',
    steps:[{object_key:'demo/Deployment/a',action:'observe',state:'unchanged',updated_at:'2026-01-01T00:00:00Z'}]}}, global:{plugins:[ElementPlus]}})
  try {
    expect(wrapper.text()).toContain('无需重新下发')
    expect(wrapper.text()).toContain('现场核对 · 已核对，无变更')
    await wrapper.setProps({plan:{resources:[],dependencies:[],release_effect:'update',image_changed:false}})
    expect(wrapper.text()).toContain('部署配置仍有变更')
  } finally { wrapper.unmount() }
})
