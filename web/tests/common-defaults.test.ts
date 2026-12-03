// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import { useSession } from '../src/stores/session'
import PlatformTemplates from '../src/views/PlatformTemplates.vue'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), put: vi.fn(), post: vi.fn() } }))

afterEach(() => {
  vi.clearAllMocks()
})

it('公共默认值在配置模板里维护一次，列出自设值的环境，编辑后按版本保存', async () => {
  const items = [
    { key_name: 'APIGW_HOST', category: 'runtime', value_type: 'string', label: 'APIG 网关地址（apigw.host）', default_value: null, preset_value: null,
      output_file: 'application-global.properties', target_path: 'APIGW_HOST', version: 1, field_id: null, inherited: false,
      overrides: [{ environment_id: 1, environment_name: '开发环境', value: 'apig.dev' }, { environment_id: 2, environment_name: '测试环境', value: 'apig.test' }] },
    { key_name: 'JWT_SIGNKEY', category: 'runtime', value_type: 'string', label: 'JWT_SIGNKEY', default_value: null, preset_value: null,
      output_file: 'application-secret.properties', target_path: 'JWT_SIGNKEY', version: 1, field_id: null, inherited: false, sensitive: true },
  ]
  vi.mocked(api.get).mockResolvedValue({ items, total: items.length })
  vi.mocked(api.put).mockResolvedValue({ key: 'APIGW_HOST' })
  const pinia = createPinia()
  useSession(pinia).apply({ global_permissions: ['config.manage'], permissions: ['config.manage'] } as unknown as Session)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/templates', component: PlatformTemplates }] })
  await router.push({ path: '/templates', query: { tab: 'common-defaults' } })
  const wrapper = mount(RouterView, { global: { plugins: [pinia, router, ElementPlus], stubs: { WorkloadTemplateLibrary: true, ArtifactSourceEditor: true } } })
  await flushPromises()
  expect(api.get).toHaveBeenCalledWith('/api/common-render-keys', {}, expect.anything())
  const rowFor = (key: string) => wrapper.findAll('tbody tr').find((row) => row.text().includes(key))!
  expect(rowFor('APIGW_HOST').text()).toContain('开发环境：apig.dev；测试环境：apig.test')
  // No per-environment shortcut here, and a sensitive key never takes a shared default.
  expect(rowFor('APIGW_HOST').text()).not.toContain('环境覆盖')
  expect(rowFor('JWT_SIGNKEY').findAll('button')).toHaveLength(0)
  await rowFor('APIGW_HOST').findAll('button').find((button) => button.text() === '编辑默认')!.trigger('click')
  await rowFor('APIGW_HOST').get('input[aria-label="公共默认值"]').setValue('apig.example')
  await rowFor('APIGW_HOST').findAll('button').find((button) => button.text() === '保存')!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith('/api/common-render-keys/APIGW_HOST', { base_version: 1, value: 'apig.example' })
  wrapper.unmount()
})
