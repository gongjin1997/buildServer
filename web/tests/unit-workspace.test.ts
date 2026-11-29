// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import { api } from '../src/api/http'
import UnitIdentity from '../src/components/UnitIdentity.vue'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), post: vi.fn(), put: vi.fn() } }))
afterEach(() => { vi.clearAllMocks() })

const unit = {
  id: 16, name: 'cnnc-sip-btp-sit1501-app', mode: 'managed', lifecycle_mode: 'managed', version: 4,
  origin_du: 'sip-btp', real_du_name: 'hprod-sip-btp', own_origin_du: '', own_real_du_name: '',
  config_delivery_profile: '', env_config_delivery_profile: 'cce-cnnc-shared',
  attributes: { appId: 'c000-055', serviceCode: 'BTP' }, own_attributes: { serviceCode: 'BTP' },
}
async function render(writable = true) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<div />' } }] })
  await router.push('/')
  const wrapper = mount(UnitIdentity, { props: { environmentId: 5, unit, writable }, global: { plugins: [createPinia(), router, ElementPlus] } })
  await flushPromises()
  return wrapper
}

it('shows what a unit inherits and saves only the fields that changed', async () => {
  vi.mocked(api.put).mockResolvedValue({ ...unit, version: 5, own_real_du_name: 'cnnc-btp-sit1501' })
  const wrapper = await render()
  try {
    expect(wrapper.text()).toContain('沿用环境 · 中核 CCE 共享配置包')
    expect(wrapper.text()).toContain('按映射推导')
    // appId comes from the application's deployment architecture; serviceCode is the unit's own value.
    const appId = wrapper.findAll('.identity-grid > div').find((cell) => cell.text().startsWith('应用标识'))!
    expect(appId.text()).toContain('沿用应用部署架构')
    const code = wrapper.findAll('.identity-grid > div').find((cell) => cell.text().startsWith('服务编码'))!
    expect(code.text()).not.toContain('沿用')
    await wrapper.findAll('button').find((b) => b.text() === '编辑标识')!.trigger('click')
    expect(wrapper.get<HTMLInputElement>('input[aria-label="应用标识"]').attributes('placeholder')).toBe('c000-055')
    await wrapper.get('input[aria-label="实际部署单元名"]').setValue('cnnc-btp-sit1501')
    await wrapper.get('input[aria-label="运维账号"]').setValue(' ops01 ')
    await wrapper.findAll('button').find((b) => b.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/environments/5/units/16', {
      base_version: 4, real_du_name: 'cnnc-btp-sit1501', attributes: { serviceCode: 'BTP', opAccount: 'ops01' },
    })
    expect(wrapper.emitted('saved')?.[0]?.[0]).toMatchObject({ own_real_du_name: 'cnnc-btp-sit1501' })
  } finally {
    wrapper.unmount()
  }
})

it('is read-only without permission', async () => {
  const wrapper = await render(false)
  try {
    expect(wrapper.findAll('button').map((b) => b.text())).not.toContain('编辑标识')
  } finally {
    wrapper.unmount()
  }
})
