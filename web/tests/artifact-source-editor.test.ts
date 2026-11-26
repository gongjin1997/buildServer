// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { api, request } from '../src/api/http'
import ArtifactSourceEditor from '../src/components/ArtifactSourceEditor.vue'

vi.mock('../src/api/http', () => ({ api: { put: vi.fn(), post: vi.fn() }, request: vi.fn() }))
vi.mock('../src/composables/workflow', () => ({ useDraft: () => ({ clean: vi.fn(), allowed: async () => true }) }))
afterEach(() => vi.resetAllMocks())

it('只提交已修改文件，登记使用已保存草稿的版本，失败保留版本号以便重试', async () => {
  const state = {
    version: 1, template_version: 2, origin: '应用草稿', can_reveal: false,
    files: { config_global: { bytes: 4, count: 1, protected: false, text: 'x=1\n' }, config_secret: { bytes: 6, count: 1, protected: true } },
  }
  vi.mocked(request).mockResolvedValue(state)
  vi.mocked(api.put).mockResolvedValue({ ...state, version: 2 })
  vi.mocked(api.post).mockRejectedValueOnce(Error('同名版本已存在')).mockResolvedValue({ id: 7, version: 'v2' })
  const view = mount(ArtifactSourceEditor, { props: { appId: 4 }, global: { plugins: [ElementPlus] } })
  try {
    await flushPromises()
    await view.get('textarea').setValue('x=2\n')
    await view.get('input[aria-label="制品版本"]').setValue('v1')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/apps/4/config-artifact-draft', { base_version: 1, template_version: 2, files: { config_global: btoa('x=2\n') } })
    expect(view.text()).toContain('同名版本已存在')
    await view.get('input[aria-label="制品版本"]').setValue('v2')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/apps/4/config-artifact-draft/publish', { base_version: 2, template_version: 2, version: 'v2' })
    expect(view.emitted('registered')).toHaveLength(1)
    expect(api.put).toHaveBeenCalledTimes(1)
  } finally { view.unmount() }
})
