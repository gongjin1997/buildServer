// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { api, request } from '../src/api/http'
import ArtifactSourceEditor from '../src/components/ArtifactSourceEditor.vue'

vi.mock('../src/api/http', () => ({ api: { put: vi.fn(), post: vi.fn() }, request: vi.fn() }))
vi.mock('../src/composables/workflow', () => ({ useDraft: () => ({ clean: vi.fn(), allowed: async () => true }) }))
afterEach(() => vi.resetAllMocks())

const state = {
  version: 1, template_version: 2, origin: '应用草稿', can_reveal: false,
  files: { config_global: { bytes: 4, count: 1, protected: false, text: 'x=1\n' }, config_secret: { bytes: 6, count: 1, protected: true } },
}
function button(view: ReturnType<typeof mount>, text: string) {
  const found = view.findAll('button').find((item) => item.text() === text)
  if (!found) throw Error('missing button ' + text)
  return found
}

it('只提交已修改文件，发布使用已保存的草稿且无需填写版本，失败后可直接重试', async () => {
  vi.mocked(request).mockResolvedValue(state)
  vi.mocked(api.put).mockResolvedValue({ ...state, version: 2 })
  vi.mocked(api.post).mockRejectedValueOnce(Error('草稿或来源模板已更新')).mockResolvedValue({ id: 7, version: 'r2', current: true })
  const view = mount(ArtifactSourceEditor, { props: { appId: 4 }, global: { plugins: [ElementPlus] } })
  try {
    await flushPromises()
    expect(view.find('input[aria-label="制品版本"]').exists()).toBe(false)
    await view.get('textarea').setValue('x=2\n')
    await button(view, '发布').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/apps/4/config-artifact-draft', { base_version: 1, template_version: 2, files: { config_global: btoa('x=2\n') } })
    expect(view.text()).toContain('草稿或来源模板已更新')
    await button(view, '发布').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/apps/4/config-artifact-draft/publish', { base_version: 2, template_version: 2 })
    expect(view.emitted('registered')).toHaveLength(1)
    expect(api.put).toHaveBeenCalledTimes(1)
  } finally { view.unmount() }
})

it('部署单元载入应用配置后保存为服务专属配置', async () => {
  const unit = { ...state, version: 5, template_version: 0, origin: '平台模板' }
  vi.mocked(request).mockResolvedValueOnce(unit).mockResolvedValueOnce({ ...unit, origin: '应用配置制品' })
  vi.mocked(api.put).mockResolvedValue({ ...unit, version: 6, template_version: 31, origin: '服务专属配置' })
  const view = mount(ArtifactSourceEditor, { props: { serviceId: 9 }, global: { plugins: [ElementPlus] } })
  try {
    await flushPromises()
    expect(vi.mocked(request).mock.calls[0]?.[0]).toBe('/api/services/9/config-artifact-draft')
    expect(button(view, '保存服务配置').attributes('disabled')).toBeDefined()
    await button(view, '载入应用配置').trigger('click')
    await flushPromises()
    expect(vi.mocked(request).mock.calls[1]?.[0]).toBe('/api/services/9/config-artifact-draft?source=app')
    await button(view, '保存服务配置').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/services/9/config-artifact-draft?source=app', { base_version: 5, template_version: 0, files: {} })
    expect(view.emitted('saved')).toHaveLength(1)
    expect(view.text()).toContain('服务专属配置')
  } finally { view.unmount() }
})
