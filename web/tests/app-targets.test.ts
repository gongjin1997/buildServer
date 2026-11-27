// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { api, optionsFor } from '../src/api/http'
import { appLabel } from '../src/domain/format'
import AppDisplayNameImport from '../src/components/AppDisplayNameImport.vue'
import DeploymentDialog from '../src/components/DeploymentDialog.vue'
import AppEditor from '../src/views/AppEditor.vue'

const navigation = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn() }))
vi.mock('vue-router', () => ({
  useRouter: () => navigation,
  useRoute: () => ({ params: {}, query: { project_id: '1' } }),
  onBeforeRouteLeave: vi.fn(),
  onBeforeRouteUpdate: vi.fn(),
}))
vi.mock('../src/stores/session', () => ({ useSession: () => ({ scoped: () => true, global: () => true, can: () => true }) }))
vi.mock('../src/composables/workflow', async (original) => {
  const actual = await original<typeof import('../src/composables/workflow')>()
  return { ...actual, useDraft: () => ({ clean: vi.fn(), allowed: async () => true }) }
})
vi.mock('../src/api/http', async (original) => {
  const actual = await original<typeof import('../src/api/http')>()
  return { ...actual, api: { get: vi.fn(), put: vi.fn(), post: vi.fn() }, optionsFor: vi.fn() }
})

const dialog = defineComponent({
  props: ['modelValue', 'canSave', 'confirmText', 'confirmDisabled', 'error'],
  emits: ['save'],
  template: `<section v-if="modelValue" role="dialog"><slot/><p v-if="error">{{ error }}</p>
    <button data-test="confirm" :disabled="canSave === false || confirmDisabled" @click="$emit('save')">{{ confirmText }}</button></section>`,
})

beforeEach(() => {
  vi.mocked(optionsFor).mockResolvedValue([{ label: '中核-核智枢集成平台', value: 1 }])
})
afterEach(() => {
  vi.resetAllMocks()
  document.body.replaceChildren()
})

it('应用标签统一显示为「名称（中文名称）」', () => {
  expect(appLabel({ name: 'sip-ioa', display_name: '集团ioa系统集成服务' })).toBe('sip-ioa（集团ioa系统集成服务）')
  expect(appLabel({ name: 'sip-pub', display_name: '  ' })).toBe('sip-pub')
  expect(appLabel(undefined)).toBe('')
})

it('批量设置中文名称：先预览匹配结果，再确认更新', async () => {
  vi.mocked(api.post)
    .mockResolvedValueOnce({
      items: [
        { line: 3, key: 'sip-ioa', app_name: 'sip-ioa', project_name: '核智枢', current: '', display_name: '集团ioa系统集成服务', action: 'update' },
        { line: 10, key: 'hr', display_name: '人资高码服务', action: 'unmatched', message: '未找到同名应用' },
      ],
      counts: { update: 1, unmatched: 1 },
      applied: 0,
    })
    .mockResolvedValueOnce({ items: [], counts: { update: 1 }, applied: 1 })
  const view = mount(AppDisplayNameImport, {
    props: { modelValue: true, projectId: 2 },
    global: { plugins: [ElementPlus], stubs: { EditorDialog: dialog } },
  })
  try {
    const text = 'sip-ioa 集团ioa系统集成服务\nhr 人资高码服务'
    await view.get('textarea').setValue(text)
    await view.get('[data-test="confirm"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(1, '/api/apps/display-names', { text, apply: false, project_id: 2 })
    expect(view.text()).toContain('集团ioa系统集成服务')
    expect(view.text()).toContain('未匹配')
    expect(view.get('[data-test="confirm"]').text()).toBe('确认更新 1 个应用')
    await view.get('[data-test="confirm"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(2, '/api/apps/display-names', { text, apply: true, project_id: 2 })
    expect(view.emitted('applied')?.[0]).toEqual([1])
  } finally {
    view.unmount()
  }
})

it('发布弹窗：目标组织缺镜像时推荐构建原位置，并以该位置提交', async () => {
  const candidates = [
    { location: 'app_tier', label: '应用分环境镜像位置', organization: 'metaerp_sdk', repository: 'cnnc-coding-sip-ioa', grant_ok: true, policy_ok: true, digest_present: false },
    { location: 'build', label: '构建原位置', organization: 'metaerp-beta15', repository: 'cnnc-coding-sip-ioa', grant_ok: true, policy_ok: true, digest_present: true },
  ]
  const object = { kind: 'Deployment', name: 'cnnc-sip-ioa-uat01-app', namespace: 'cnnc-sip-uat15', change: 'changed', yaml: 'kind: Deployment', sources: [] }
  vi.mocked(api.get).mockImplementation((async (path: string, params?: Record<string, unknown>) => {
    if (path.endsWith('/builds')) {
      return { items: [
        { id: 12, image: 'swr.example.com/metaerp_sdk/cnnc-coding-sip-ioa:1.1.0', digest: 'sha256:aa', new_tag: '1.1.0', scope: 'current', environment_name: 'UAT15', organization: 'metaerp_sdk' },
        { id: 11, image: 'swr.example.com/metaerp-beta15/cnnc-coding-sip-ioa:1.0.8', digest: 'sha256:bb', new_tag: '1.0.8', scope: 'other', environment_name: 'SIT15', organization: 'metaerp-beta15' },
      ], total: 2 }
    }
    if (path.endsWith('/release-target')) {
      if (params?.location === 'build') {
        return { ready: true, preview_token: 'plan-build', target_location: 'build', candidates, registry_name: '测试镜像仓库', registry_id: 2,
          target_image: 'swr.example.com/metaerp-beta15/cnnc-coding-sip-ioa@sha256:bb', resources: [object], dependencies: [] }
      }
      return { ready: false, message: '目标仓库中没有镜像', message_code: 'IMAGE_NOT_IN_TARGET', target_location: 'app_tier', recommended_location: 'build',
        candidates, registry_id: 2, target_image: 'swr.example.com/metaerp_sdk/cnnc-coding-sip-ioa@sha256:bb', resources: [], dependencies: [] }
    }
    return { name: 'cnnc-sip-ioa-uat01-app', id: 5, project_id: 2, app_id: 2, environment_id: 2, permissions: { 'service.deploy': true } }
  }) as typeof api.get)
  vi.mocked(api.post).mockResolvedValue({ id: 31 })
  const view = mount(DeploymentDialog, {
    props: { serviceId: 5, jobId: 11 },
    global: { plugins: [ElementPlus], stubs: { EditorDialog: dialog, ContextTrail: true } },
  })
  const button = (label: string) => view.findAll('button').find((el) => el.text().includes(label))
  try {
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/services/5/release-target', { job_id: 11, validate: undefined, location: undefined }, expect.any(AbortSignal), undefined)
    expect(view.text()).toContain('目标仓库中没有镜像')
    expect(view.text()).toContain('无此镜像')
    await button('使用推荐位置')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith('/api/services/5/release-target', { job_id: 11, validate: undefined, location: 'build' }, expect.any(AbortSignal), undefined)
    expect(view.text()).toContain('构建原位置')
    await view.get('[data-test="confirm"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/services/5/deployments',
      { job_id: 11, preview_token: 'plan-build', remark: '', location: 'build' }, { 'Idempotency-Key': expect.any(String) })
    expect(navigation.push).toHaveBeenCalledWith('/releases/31')
  } finally {
    view.unmount()
  }
})

it('新增应用：填写中文名称与生产环境仓库路径并随创建提交', async () => {
  vi.mocked(api.get).mockResolvedValue({ registry_orgs: [] })
  vi.mocked(api.post).mockResolvedValue({ id: 9, build_profile: 'erp' })
  const view = mount(AppEditor, { global: { plugins: [ElementPlus], stubs: { PageHeader: true } } })
  const button = (title: string) => view.findAll('button').find((el) => el.text() === title)!
  try {
    await flushPromises()
    await view.get('input[placeholder="请输入名称"]').setValue('sip-pub')
    await view.get('input[placeholder="请输入中文名称"]').setValue('erp公共应用集成服务')
    await button('下一步').trigger('click')
    expect(view.text()).toContain('分环境镜像位置')
    await view.get('input[aria-label="生产镜像组织"]').setValue('cnnc-erp-pro')
    await view.get('input[aria-label="生产仓库路径"]').setValue('cnnc-sip-pub-pro')
    await button('下一步').trigger('click')
    expect(view.text()).toContain('生产: cnnc-erp-pro/cnnc-sip-pub-pro')
    await button('确认创建').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/apps', expect.objectContaining({
      name: 'sip-pub', display_name: 'erp公共应用集成服务', repository: 'sip-pub',
      tier_organizations: { prod: 'cnnc-erp-pro' }, tier_repositories: { prod: 'cnnc-sip-pub-pro' },
    }), { 'Idempotency-Key': expect.any(String) })
  } finally {
    view.unmount()
  }
})
