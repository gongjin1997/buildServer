// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { computed, defineComponent, h } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import ElementPlus from 'element-plus'
import { api, ApiError } from '../src/api/http'
import type { Session } from '../src/api/types'
import { downloadFile } from '../src/domain/download'
import { environmentIdentityKey } from '../src/composables/environmentIdentity'
import { useSession } from '../src/stores/session'
import EnvironmentConfigTransfer from '../src/components/EnvironmentConfigTransfer.vue'
import Certificates from '../src/views/Certificates.vue'

vi.mock('../src/api/http', async (load) => ({
  ...await load<typeof import('../src/api/http')>(),
  api: { get: vi.fn(), post: vi.fn(), postForm: vi.fn() },
}))
vi.mock('../src/domain/download', () => ({ downloadFile: vi.fn() }))

const endpoint = '/api/environments/7/config-transfer'
const workbook = { filename: '环境配置.xlsx', content_base64: 'eA==' }
const counts = { create: 0, update: 1, unchanged: 0, skip: 0, error: 0 }
const preview = {
  rows: [{ row: 2, key: 'API_TOKEN', action: 'update', secret: true, before: 'source-secret', after: 'replace-secret' }],
  counts, token: 'preview-token', can_apply: true,
}
const editor = defineComponent({
  props: ['modelValue', 'title', 'error', 'confirmText', 'confirmDisabled', 'description'],
  emits: ['save'],
  template: `<section v-if="modelValue" role="dialog" :aria-label="title">
    <p v-if="error" role="alert">{{ error }}</p><p>{{ description }}</p><slot />
    <button :disabled="confirmDisabled" @click="$emit('save')">{{ confirmText }}</button>
  </section>`,
})
const render = (props: Partial<InstanceType<typeof EnvironmentConfigTransfer>['$props']> = {}) =>
  mount(EnvironmentConfigTransfer, {
    props: { environmentId: 7, view: 'request', target: '申请参数', writable: true, ...props },
    global: {
      plugins: [ElementPlus], stubs: { EditorDialog: editor },
      provide: { [environmentIdentityKey as symbol]: computed(() => ({ name: '订单测试环境', code: 'orders-test' })) },
    },
  })
function button(view: { findAll(selector: string): DOMWrapper<Element>[] }, text: string) {
  return view.findAll('button').find((item) => item.text().trim() === text)!
}
async function chooseAction(view: ReturnType<typeof render>, text: string) {
  await button(view, text).trigger('click')
}
async function choose(view: ReturnType<typeof render>, name = '设置.xlsx') {
  const selected = new File(['valid-size'], name)
  const input = view.get<HTMLInputElement>('input[type=file]')
  Object.defineProperty(input.element, 'files', { value: [selected], configurable: true })
  await input.trigger('change')
  return selected
}
afterEach(() => vi.resetAllMocks())

it('导出使用当前资源申请过滤条件，独立模板保留导入目标', async () => {
  vi.mocked(api.get).mockResolvedValue(workbook)
  const view = render({ category: 'request', query: 'REGION', state: 'pending' })
  try {
    await chooseAction(view, '导出')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith(endpoint + '/export', {
      view: 'request', unit_id: undefined, category: 'request', q: 'REGION', state: 'pending',
    }, expect.any(AbortSignal))
    await chooseAction(view, '导入')
    await chooseAction(view, '下载模板')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(endpoint + '/template', {
      view: 'request', unit_id: undefined,
    }, expect.any(AbortSignal))
    expect(downloadFile).toHaveBeenCalledTimes(2)
  } finally {
    view.unmount()
  }
})

it('标识目标单元，屏蔽前后敏感值，提交原工作簿和预检令牌', async () => {
  vi.mocked(api.postForm).mockResolvedValueOnce(preview).mockResolvedValueOnce({ applied: 1 })
  const view = render({ view: 'sensitive', unitId: 8, target: '敏感配置 · orders' })
  try {
    await chooseAction(view, '导入')
    expect(view.get('[role=dialog]').text()).toContain('敏感配置 · orders')
    expect(view.get('[role=dialog]').text()).toContain('订单测试环境 · orders-test')
    await choose(view)
    await button(view, '预览导入').trigger('click')
    await flushPromises()
    expect(view.text()).toContain('已屏蔽')
    expect(view.text()).not.toContain('source-secret')
    expect(view.text()).not.toContain('replace-secret')
    const [path, form, filters] = vi.mocked(api.postForm).mock.calls[0]!
    expect(path).toBe(endpoint + '/preview')
    expect((form.get('file') as File).name).toBe('设置.xlsx')
    expect(form.has('token')).toBe(false)
    expect(filters).toMatchObject({ view: 'sensitive', unit_id: 8 })
    await button(view, '确认导入').trigger('click')
    await flushPromises()
    const [applyPath, submit] = vi.mocked(api.postForm).mock.calls[1]!
    expect(applyPath).toBe(endpoint + '/apply')
    expect((submit.get('file') as File).name).toBe('设置.xlsx')
    expect(submit.get('token')).toBe('preview-token')
    expect(view.emitted('applied')).toHaveLength(1)
  } finally {
    view.unmount()
  }
})

it('阻止无效文件和错误行，切换部署单元时清除旧文件和预检', async () => {
  vi.mocked(api.postForm).mockResolvedValue({
    ...preview, counts: { ...counts, error: 1 }, rows: [{ row: 3, key: 'REPLICAS', action: 'error', message: '值不合法' }],
  })
  const view = render({ view: 'unit', unitId: 8, target: '部署单元配置 · orders' })
  try {
    await chooseAction(view, '导入')
    await choose(view, '配置.csv')
    expect(view.get('[role=alert]').text()).toContain('请选择非空的 .xlsx')
    expect(button(view, '预览导入').attributes('disabled')).toBeDefined()
    await choose(view)
    await button(view, '预览导入').trigger('click')
    await flushPromises()
    expect(view.text()).toContain('值不合法')
    expect(button(view, '确认导入').attributes('disabled')).toBeDefined()
    await view.setProps({ unitId: 9, target: '部署单元配置 · inventory' })
    expect(view.find('[role=dialog]').exists()).toBe(false)
    await chooseAction(view, '导入')
    expect(view.get('[role=dialog]').text()).toContain('部署单元配置 · inventory')
    expect(button(view, '预览导入').attributes('disabled')).toBeDefined()
    expect(api.postForm).toHaveBeenCalledTimes(1)
  } finally {
    view.unmount()
  }
})

it('确认遇到冲突时保留工作簿并要求重新预检', async () => {
  vi.mocked(api.postForm).mockResolvedValueOnce(preview).mockRejectedValueOnce(new ApiError(409, '预检过期'))
    .mockResolvedValueOnce({ ...preview, token: 'fresh-ticket' })
  const view = render()
  try {
    await chooseAction(view, '导入')
    await choose(view)
    await button(view, '预览导入').trigger('click')
    await flushPromises()
    await button(view, '确认导入').trigger('click')
    await flushPromises()
    expect(view.get('[role=alert]').text()).toContain('重新预览')
    await button(view, '预览导入').trigger('click')
    await flushPromises()
    expect(vi.mocked(api.postForm).mock.calls[2]?.[0]).toBe(endpoint + '/preview')
    expect(vi.mocked(api.postForm).mock.calls[2]?.[1].get('token')).toBeNull()
  } finally {
    view.unmount()
  }
})

it('仅普通列表向 Excel 导出传入值筛选，敏感列表仅按类型筛选', async () => {
  vi.mocked(api.get).mockResolvedValue(workbook)
  const view = render({ view: 'global', configValue: 'enabled', kind: 'secret_env' })
  try {
    await chooseAction(view, '导出')
    await flushPromises()
    let filters = vi.mocked(api.get).mock.lastCall?.[1]
    expect(filters).toMatchObject({ value: 'enabled' })
    expect(filters).not.toHaveProperty('kind')
    await view.setProps({ view: 'sensitive' })
    await chooseAction(view, '导出')
    await flushPromises()
    filters = vi.mocked(api.get).mock.lastCall?.[1]
    expect(filters).toMatchObject({ kind: 'secret_env' })
    expect(filters).not.toHaveProperty('value')
  } finally {
    view.unmount()
  }
})

it('仅向持有两项全局权限的用户显示证书原文件下载', async () => {
  const pinia = createPinia()
  const session = useSession(pinia)
  const permissions = ['secret.view', 'certificate.view']
  session.apply({ global_permissions: ['certificate.view'], permissions } as Session)
  vi.mocked(api.get).mockResolvedValue({ items: [{ id: 23, name: '访问证书', version: 2 }], total: 1 })
  vi.mocked(api.post).mockResolvedValue({ filename: '访问.pem', content_base64: 'Y2VydA==' })
  const component = defineComponent({ render: () => h(Certificates, { endpoint: '/api/environments/7/certificates' }) })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component }] })
  await router.push('/')
  const view = mount(RouterView, { global: { plugins: [ElementPlus, pinia, router], stubs: { EditorDialog: editor } } })
  try {
    await flushPromises()
    expect(button(view, '下载原文件')).toBeUndefined()
    session.apply({ global_permissions: permissions, permissions } as Session)
    await flushPromises()
    await button(view, '下载原文件').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/environments/7/certificates/23/content')
    expect(downloadFile).toHaveBeenCalledWith({ filename: '访问.pem', content_base64: 'Y2VydA==' })
    expect(view.text()).not.toContain('Y2VydA==')
  } finally {
    view.unmount()
  }
})
