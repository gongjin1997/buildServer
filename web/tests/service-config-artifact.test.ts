// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { api } from '../src/api/http'
import ServiceConfigArtifact from '../src/components/ServiceConfigArtifact.vue'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), put: vi.fn() } }))
vi.mock('../src/composables/workflow', () => ({ confirmAction: async () => true, useDraft: () => ({ clean: vi.fn(), allowed: async () => true }) }))
afterEach(() => vi.resetAllMocks())

const manifest = (refs: string[] = []) => ({ files: {}, global_count: 3, secret_count: 1, global_version: 'r', secret_version: '', ordinary_refs: refs, sensitive_refs: [] })
const published = { id: 30, app_id: 4, version: 'r3', digest: 'a', manifest: manifest(['DB_HOST']), created_at: '2026-12-02T08:00:00Z', created_by: 1 }
const own = { id: 41, app_id: 4, service_id: 9, version: 's9.r2', digest: 'b', manifest: manifest(['DB_HOST']), created_at: '2026-12-02T09:00:00Z', created_by: 1 }
const older = { ...own, id: 40, version: 's9.r1', created_at: '2026-12-01T09:00:00Z' }
const stubs = {
  EditorDialog: { props: ['modelValue', 'title', 'confirmText', 'canSave'], emits: ['save', 'update:modelValue'],
    template: '<section v-if="modelValue" role="dialog" :aria-label="title"><slot/><button v-if="canSave !== false" @click="$emit(\'save\')">{{ confirmText || \'保存\' }}</button></section>' },
  ArtifactSourceEditor: { template: '<div class="editor-stub" />' },
}
function button(view: ReturnType<typeof mount>, text: string) {
  return view.findAll('button').find((item) => item.text() === text)
}

it('刚保存的服务专属配置不提示应用有更新', async () => {
  vi.mocked(api.get).mockResolvedValue({ app_id: 4, base_version: 3, config_artifact_version_id: 41, mode: 'own', runtime_sources: {}, can_edit: true, artifact: own, app_artifact: published, history: [own] })
  const view = mount(ServiceConfigArtifact, { props: { serviceId: 9 }, global: { plugins: [ElementPlus], stubs } })
  try {
    await flushPromises()
    expect(view.text()).toContain('服务专属')
    expect(view.text()).not.toContain('应用已发布更新的配置制品')
  } finally { view.unmount() }
})

it('跟随应用的部署单元显示应用当前发布，可为单元微调但无需恢复跟随', async () => {
  vi.mocked(api.get).mockResolvedValue({ app_id: 4, base_version: 3, config_artifact_version_id: 30, mode: 'follow', runtime_sources: {}, can_edit: true, artifact: published, app_artifact: published, history: [] })
  const view = mount(ServiceConfigArtifact, { props: { serviceId: 9 }, global: { plugins: [ElementPlus], stubs } })
  try {
    await flushPromises()
    expect(view.text()).toContain('跟随应用')
    expect(button(view, '为此单元微调')).toBeDefined()
    expect(button(view, '恢复跟随应用')).toBeUndefined()
    await button(view, '为此单元微调')!.trigger('click')
    expect(view.find('section[aria-label="为此部署单元微调配置"] .editor-stub').exists()).toBe(true)
  } finally { view.unmount() }
})

it('服务专属配置可恢复跟随应用、恢复历史内容并维护运行期来源', async () => {
  const newer = { ...published, id: 50, version: 'r4', created_at: '2026-12-02T10:00:00Z' }
  const state = { app_id: 4, base_version: 5, config_artifact_version_id: 41, mode: 'own', runtime_sources: { DB_HOST: 'app' }, can_edit: true, artifact: own, app_artifact: newer, history: [own, older] }
  vi.mocked(api.get).mockResolvedValue(state)
  vi.mocked(api.put).mockResolvedValue({ ...state, base_version: 6 })
  const view = mount(ServiceConfigArtifact, { props: { serviceId: 9 }, global: { plugins: [ElementPlus], stubs } })
  try {
    await flushPromises()
    expect(view.text()).toContain('服务专属')
    expect(view.text()).toContain('应用已发布更新的配置制品')
    await button(view, '恢复跟随应用')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/api/services/9/config-artifact', { base_version: 5, mode: 'follow' })
    await button(view, '恢复此内容')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/api/services/9/config-artifact', { base_version: 6, config_artifact_version_id: 40 })
    await button(view, '运行期来源')!.trigger('click')
    await flushPromises()
    expect(view.text()).toContain('DB_HOST')
    await view.get('section[aria-label="运行期来源"]').findAll('button').find((item) => item.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/api/services/9/config-artifact', { base_version: 6, runtime_sources: { DB_HOST: 'app' } })
  } finally { view.unmount() }
})
