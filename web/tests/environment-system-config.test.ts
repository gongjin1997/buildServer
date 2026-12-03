// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createPinia } from 'pinia'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import type { LegacyFields } from '../src/api/legacy'
import { useSession } from '../src/stores/session'
import EnvironmentSystemConfig from '../src/components/EnvironmentSystemConfig.vue'
import EnvironmentCertificateReferences from '../src/components/EnvironmentCertificateReferences.vue'

vi.mock('../src/api/http', () => ({
  api: { get: vi.fn(), put: vi.fn(), post: vi.fn() },
}))
vi.mock('../src/composables/workflow', async (load) => ({
  ...await load<typeof import('../src/composables/workflow')>(),
  confirmAction: vi.fn().mockResolvedValue(true),
}))
const editor = defineComponent({
  props: ['modelValue', 'title', 'error'],
  emits: ['save'],
  template: `<section v-if="modelValue" role="dialog" :aria-label="title">
    <p v-if="error" role="alert">{{ error }}</p><slot /><slot name="footer-leading" /><button @click="$emit('save')">保存</button>
  </section>`,
})
const projects = [{ id: 4, name: '项目' }]
const apps = [{ id: 12, project_id: 4, name: '应用' }]
const units = [{ id: 5, name: '部署单元', project_id: 4, app_id: 12, namespace_id: 6, mode: 'managed' }]
const namespaces = [{ id: 6, name: '命名空间' }]
const environmentConfigPath = '/api/environments/7/system-config'
async function render(component: ReturnType<typeof defineComponent>, query: LegacyFields = {}, permissions = ['environment.config', 'service.config']) {
  const pinia = createPinia()
  useSession(pinia).apply({ global_permissions: permissions, permissions } as Session)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/environments/7', component }] })
  await router.push({ path: '/environments/7', query })
  const wrapper = mount(RouterView, {
    global: { plugins: [pinia, router, ElementPlus], stubs: { EditorDialog: editor } },
  })
  await flushPromises()
  return wrapper
}

afterEach(() => {
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

it('edits a sparse unit override without copying the inherited value and restores the override', async () => {
  const rows = [
    { id: 1, key: 'EDITABLE', kind: 'env', source: 'default', has_value: true, value: 'inherited', enabled: true, base_version: '5:3' },
    { id: 2, key: 'LOCKED', kind: 'env', locked: true, has_value: true, value: 'locked-value', enabled: true, base_version: 2 },
    { id: 3, key: 'OVERRIDDEN', kind: 'env', overridden: true, value: 'unit-value', has_value: true, enabled: true, base_version: 8 },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: rows, total: rows.length }
  ) as typeof api.get)
  vi.mocked(api.put).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'unit' }) })
  const wrapper = await render(component, { unit_id: 5 })
  try {
    const rowFor = (key: string) => wrapper.findAll('tbody tr').find((row) => row.text().includes(key))!
    expect(rowFor('LOCKED').text()).toContain('环境已锁定')
    expect(rowFor('LOCKED').find('button').exists()).toBe(false)

    const originalRow = rowFor('EDITABLE').element
    await rowFor('EDITABLE').get('button').trigger('click')
    await flushPromises()
    let editor = rowFor('EDITABLE')
    expect(rowFor('EDITABLE').element).toBe(originalRow)
    expect(wrapper.findAll('tbody tr')).toHaveLength(3)
    expect(editor.get('textarea[aria-label="配置值"]').element.closest('tr')).toBe(originalRow)
    expect(editor.findAll('td').at(-1)?.text()).toBe('取消保存')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(rowFor('LOCKED').text()).toContain('环境已锁定')
    expect(editor.get<HTMLTextAreaElement>('textarea[aria-label="配置值"]').element.value).toBe('inherited')
    await editor.get('[aria-label="启用"]').trigger('click')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/1', {
      unit_id: 5, base_version: '5:3', enabled: false,
    })

    await rowFor('OVERRIDDEN').get('button').trigger('click')
    await flushPromises()
    editor = rowFor('OVERRIDDEN')
    await editor.findAll('button').find((button) => button.text() === '恢复继承')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/3', {
      unit_id: 5, base_version: 8, inherit: true,
    })
  } finally {
    wrapper.unmount()
  }
})

it('shows source links for read-only outputs and leaves inherited snapshots read-only', async () => {
  const rows = [
    { id: 'source-binding-1', key: 'RESOURCE_URL', read_only_source: true, source: '绑定资源',
      source_url: '/environments/7?tab=bindings&unit_id=5' },
    { id: 'source-snapshot-1', key: 'PREVIOUS_VALUE', read_only_source: true, source: '环境快照' },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: rows, total: rows.length }
  ) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'unit' }) })
  const wrapper = await render(component, { unit_id: 5 })
  try {
    expect(wrapper.get('tbody a').text()).toBe('查看来源')
    expect(wrapper.get('tbody a').attributes('href')).toBe('/environments/7?tab=bindings&unit_id=5')
    expect(wrapper.text()).toContain('来源只读')
    expect(wrapper.find('tbody button').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('行内保存失败保留草稿，拒绝离开确认后继续编辑', async () => {
  const row = { id: 20, key: 'RETRY', kind: 'env', value: 'old', has_value: true, enabled: true, base_version: 8 }
  vi.mocked(api.get).mockResolvedValue({ items: [row], total: 1 })
  vi.mocked(api.put).mockRejectedValueOnce(new Error('配置版本已变化，请刷新'))
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValueOnce('cancel')
    .mockResolvedValueOnce('confirm' as Awaited<ReturnType<typeof ElMessageBox.confirm>>)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  try {
    const filters = wrapper.get('form[aria-label="配置查询条件"]')
    await filters.get('button[aria-expanded=false]').trigger('click')
    await wrapper.findAll('tbody button').find((button) => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('tbody tr')
    await editor.get('[aria-label="启用"]').trigger('click')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('配置版本已变化')
    expect(editor.get('[aria-label="启用"]').attributes('aria-checked')).toBe('false')
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/20', { unit_id: undefined, base_version: 8, enabled: false })

    await filters.get('input#config-key').setValue('OTHER')
    await filters.trigger('submit')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(wrapper.find('tbody tr textarea[aria-label="配置值"]').exists()).toBe(true)
    expect(api.get).toHaveBeenCalledTimes(1)

    await filters.trigger('submit')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(wrapper.find('tbody tr textarea[aria-label="配置值"]').exists()).toBe(false)
    expect(api.get).toHaveBeenLastCalledWith(environmentConfigPath, expect.objectContaining({ key: 'OTHER' }), expect.any(AbortSignal))
  } finally {
    wrapper.unmount()
  }
})

it('普通参数立即显示编辑控件，并将明确保存的空串与待填写区分', async () => {
  const row = { id: 30, key: 'PENDING', kind: 'env', has_value: false, enabled: false, base_version: 3 }
  vi.mocked(api.get).mockResolvedValue({ items: [row], total: 1 })
  vi.mocked(api.put).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  try {
    const openEdit = async () => {
      await wrapper.findAll('tbody button').find((button) => button.text() === '编辑')!.trigger('click')
      await flushPromises()
      return wrapper.get('tbody tr')
    }
    let editor = await openEdit()
    expect(editor.get('textarea[aria-label="配置值"]').attributes('placeholder')).toBe('待填写')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).not.toHaveBeenCalled()

    editor = await openEdit()
    await editor.findAll('button').find((button) => button.text() === '设为空字符串')!.trigger('click')
    expect(editor.get('textarea[aria-label="配置值"]').attributes('placeholder')).toBe('空字符串')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/30', { unit_id: undefined, base_version: 3, value: '' })
  } finally {
    wrapper.unmount()
  }
})

it('displays secret availability and sends a unit reference without a value', async () => {
  const rows = [
    { id: 2, key: 'TOKEN', kind: 'secret_env', secret: true, has_value: true, value: 'server-must-mask', version: 3 },
    { id: 4, key: 'REQUIRED', kind: 'secret_file', secret: true, required: true, referenced: true, version: 2 },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: rows, total: rows.length }
  ) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'sensitive' }) })
  const wrapper = await render(component, { unit_id: 5 })
  try {
    expect(wrapper.text()).toContain('已配置')
    expect(wrapper.text()).not.toContain('server-must-mask')
    const required = wrapper.findAll('tbody tr').find((row) => row.text().includes('REQUIRED'))!
    expect(required.text()).toContain('预置要求引用')
    expect(required.find('button').exists()).toBe(false)
    await wrapper.findAll('button').find((button) => button.text() === '设置引用')!.trigger('click')
    await flushPromises()
    const editor = wrapper.findAll('tbody tr').find((row) => row.text().includes('TOKEN'))!
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(editor.find('input[type="password"]').exists()).toBe(false)
    await editor.get('[aria-label="引用环境敏感配置"]').trigger('click')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/2', {
      unit_id: 5, base_version: 3, referenced: true,
    })
  } finally {
    wrapper.unmount()
  }
})

it('allows a scoped secret manager to replace a unit value and restore the environment reference', async () => {
  const rows = [{ id: 8, key: 'TOKEN', kind: 'secret_env', secret: true, has_value: true, required: true,
    overridden: true, referenced: true, source: '部署单元', base_version: '6:7' }]
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: rows, total: rows.length }
  ) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'sensitive' }) })
  const wrapper = await render(component, { unit_id: 5 }, ['service.config', 'secret.manage'])
  try {
    const edit = async () => {
      await wrapper.findAll('button').find((button) => button.text() === '设置敏感值')!.trigger('click')
      await flushPromises()
    }
    await edit()
    let editor = wrapper.findAll('tbody tr').find((row) => row.text().includes('TOKEN'))!
    const input = editor.get<HTMLInputElement>('input[aria-label="单元敏感值"]')
    expect(input.attributes('type')).toBe('password')
    expect(input.element.value).toBe('')
    expect(editor.get('[aria-label="引用环境敏感配置"]').attributes('disabled')).toBeDefined()
    await input.setValue('replacement-value')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/8', {
      unit_id: 5, base_version: '6:7', referenced: true, value: 'replacement-value',
    })
    await edit()
    editor = wrapper.findAll('tbody tr').find((row) => row.text().includes('TOKEN'))!
    await editor.findAll('button').find((button) => button.text() === '恢复环境引用')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/8', {
      unit_id: 5, base_version: '6:7', inherit: true, referenced: true,
    })
  } finally {
    wrapper.unmount()
  }
})

it('names the certificate when changing only its mount path, without any version', async () => {
  const unitPath = '/api/environments/7/units/5'
  const certificatePath = '/api/environments/7/certificates'
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path === unitPath) return { id: 5, version: 6, certificates: [{ certificate_id: 10, name: '环境证书', version: 2, mount_path: '/etc/old.pem' }, { certificate_id: 12, name: 'ca.pem', version: 1, mount_path: '/opt/security/rootkeys/ca.pem', is_common: true }] }
    if (path === certificatePath) return { items: [{ id: 10, name: '环境证书', version: 3 }], total: 1 }
    return { id: 10, versions: [{ number: 3 }, { number: 2 }] }
  }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentCertificateReferences, { environmentId: 7, unitId: 5, writable: true }) })
  const wrapper = await render(component)
  try {
    // A mount carries the certificate's current file, as XAC's 证书配置 does: no version is shown or chosen.
    expect(wrapper.text()).not.toMatch(/v2|版本/)
    expect(wrapper.text()).toContain('环境公共')
    await wrapper.findAll('tbody button').find((button) => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    const row = wrapper.get('tbody tr')
    await row.get('input[aria-label="证书挂载路径"]').setValue('/etc/new.pem')
    await row.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(unitPath + '/certificates', {
      base_version: 6, certificates: [{ certificate_id: 10, mount_path: '/etc/new.pem' }],
    })
  } finally {
    wrapper.unmount()
  }
})

it('offers certificate mount Excel import to unit maintainers without exposing the original certificate', async () => {
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path.endsWith('/app-bindings')) return { projects, apps, units, namespaces }
    if (path.endsWith('/units/5')) return { id: 5, version: 1, certificates: [] }
    return { items: [{ id: 4, name: '环境证书', version: 2 }], total: 1 }
  }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'certificates' }) })
  const wrapper = await render(component, { unit_id: 5 }, ['service.config', 'certificate.view'])
  try {
    const tools = wrapper.get('[role="group"][aria-label="证书挂载导入导出"]')
    expect(tools.findAll('button').map(item => item.text().trim())).toEqual(['更多操作'])
    await tools.get('button').trigger('click')
    await flushPromises()
    const menu = [...document.body.querySelectorAll('.el-dropdown-menu__item')].map(item => item.textContent?.trim())
    expect(menu).toEqual(expect.arrayContaining(['导入', '导出']))
    expect(wrapper.find('[aria-label="下载原文件"]').exists()).toBe(false)
    expect(wrapper.find('[aria-label="删除证书"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('详细筛选在提交时生效，清空筛选清除普通配置的详细条件', async () => {
  vi.mocked(api.get).mockResolvedValue({ items: [], total: 0 })
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component, { system_global_page: '3' })
  try {
    const form = wrapper.get('form[aria-label="配置查询条件"]')
    expect(form.find('input#config-key').exists()).toBe(false)
    await form.get('button[aria-expanded=false]').trigger('click')
    const callsBeforeTyping = vi.mocked(api.get).mock.calls.length
    await form.get('input#config-key').setValue('TIMEOUT')
    await form.get('input#config-value').setValue('180')
    expect(api.get).toHaveBeenCalledTimes(callsBeforeTyping)
    await form.trigger('submit')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(environmentConfigPath,
      expect.objectContaining({ key: 'TIMEOUT', value: '180', offset: 0 }), expect.any(AbortSignal))
    await form.findAll('button').find((button) => button.text() === '清空筛选')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(environmentConfigPath,
      expect.objectContaining({ key: undefined, value: undefined, offset: 0 }), expect.any(AbortSignal))
    expect(form.get<HTMLInputElement>('input#config-key').element.value).toBe('')
  } finally {
    wrapper.unmount()
  }
})

it('证书列表按当前名称、类型和部署单元请求，重置时保留当前部署单元', async () => {
  const path = '/api/environments/7/certificates'
  vi.mocked(api.get).mockImplementation((async (url: string) => {
    if (url.endsWith('/app-bindings')) return { projects, apps, units, namespaces }
    if (url.endsWith('/units/5')) return { id: 5, version: 1, certificates: [] }
    return { items: [], total: 0 }
  }) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'certificates' }) })
  const wrapper = await render(component, { unit_id: 5, certificates_kind: 'x509', certificates_page: '2' }, ['certificate.view'])
  try {
    const form = wrapper.get('form[aria-label="证书查询条件"]')
    const certificateCalls = () => vi.mocked(api.get).mock.calls.filter(([url]) => url === path)
    expect(certificateCalls()[0]?.[1]).toEqual(expect.objectContaining({ unit_id: 5, kind: 'x509', offset: 20 }))
    expect(certificateCalls().at(-1)?.[1]).toEqual(expect.objectContaining({offset: 0}))
    await form.get('input#certificate-name').setValue(' CA ')
    await form.trigger('submit')
    await flushPromises()
    expect(certificateCalls().at(-1)?.[1]).toEqual(expect.objectContaining({ unit_id: 5, kind: 'x509', q: 'CA', offset: 0 }))
    await form.findAll('button').find((button) => button.text() === '重置')!.trigger('click')
    await flushPromises()
    expect(certificateCalls().at(-1)?.[1]).toEqual(expect.objectContaining({ unit_id: 5, kind: undefined, q: undefined }))
  } finally {
    wrapper.unmount()
  }
})

it('先暂存普通配置修改，再提交带版本的批次', async () => {
  vi.mocked(api.get).mockResolvedValue({
    items: [{ id: 24, key: 'LIMIT', category: 'runtime', kind: 'env', value: '1', has_value: true, enabled: true, base_version: 4 }],
    total: 1,
  })
  vi.mocked(api.put).mockResolvedValue({ saved: 1 })
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  const button = (name: string) => wrapper.findAll('button').find((item) => item.text() === name)!
  try {
    await wrapper.get('#config-state').trigger('click')
    await wrapper.findAllComponents({ name: 'ElOption' }).find(option => option.props('value') === 'locked')!.trigger('click')
    await wrapper.get('form[aria-label="配置查询条件"]').trigger('submit')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith(environmentConfigPath, expect.objectContaining({ state: 'locked' }), expect.any(AbortSignal))
    await button('批量修改').trigger('click')
    await flushPromises()
    const bar = wrapper.get('[role="region"][aria-label="批量修改"]')
    expect(bar.text()).toContain('尚无修改')
    await wrapper.get('[aria-label="LIMIT 启用"]').trigger('click')
    await wrapper.get('textarea[aria-label="LIMIT 配置值"]').setValue('2')
    await flushPromises()
    expect(api.put).not.toHaveBeenCalled()
    // Both changes belong to one row: the bar counts rows, the cells carry the changed mark.
    expect(bar.text()).toContain('已修改 1 项')
    expect(wrapper.findAll('.list-edit.is-changed')).toHaveLength(2)
    expect(wrapper.get('tbody tr').findAll('button').map(item => item.text())).toContain('还原')
    await bar.findAll('button').find(item => item.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/batch', {
      items: [{ id: 24, unit_id: undefined, base_version: 4, enabled: false, value: '2' }],
    })
    expect(wrapper.find('[role="region"][aria-label="批量修改"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('embedded on a unit page, the unit is fixed: no unit pickers, and filters keep the unit out of the query', async () => {
  const rows = [{ id: 1, key: 'SERVER_PORT', kind: 'env', source: 'default', has_value: true, value: '9080', enabled: true, base_version: '5:3' }]
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: rows, total: rows.length }
  ) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'unit', fixedUnit: 5 }) })
  const wrapper = await render(component, { tab: 'config', sub: 'values' })
  try {
    expect(wrapper.text()).toContain('SERVER_PORT')
    expect(api.get).toHaveBeenCalledWith(environmentConfigPath, expect.objectContaining({ view: 'unit', unit_id: 5 }), expect.any(AbortSignal))
    expect(wrapper.find('#config-unit').exists()).toBe(false)
    expect(wrapper.find('#config-app').exists()).toBe(false)
    await wrapper.get('#config-q').setValue('PORT')
    await wrapper.get('form[aria-label="配置查询条件"]').trigger('submit')
    await flushPromises()
    const router = (wrapper.vm as unknown as { $router: ReturnType<typeof createRouter> }).$router
    expect(router.currentRoute.value.query).toMatchObject({ tab: 'config', sub: 'values', system_unit_q: 'PORT' })
    expect(router.currentRoute.value.query.unit_id).toBeUndefined()
  } finally {
    wrapper.unmount()
  }
})

it('敏感配置明文 60 秒后自动隐藏，切到后台立即隐藏', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  const rows = [{ id: 9, key: 'DB_PASSWORD', kind: 'secret_env', secret: true, has_value: true, enabled: true, base_version: 1 }]
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: rows, total: rows.length }
  ) as typeof api.get)
  vi.mocked(api.post).mockResolvedValue({ value: 'plain-fixture' })
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component, {}, ['environment.config', 'secret.view'])
  const reveal = () => wrapper.findAll('button').find((b) => b.text() === '查看明文')!
  await reveal().trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('plain-fixture')
  await vi.advanceTimersByTimeAsync(60_000)
  await flushPromises()
  expect(wrapper.text()).not.toContain('plain-fixture')
  await reveal().trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('plain-fixture')
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' })
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  expect(wrapper.text()).not.toContain('plain-fixture')
  delete (document as unknown as Record<string, unknown>).visibilityState
  wrapper.unmount()
  vi.useRealTimers()
})

it('行内编辑：开关写明启用与锁定，Ctrl+回车保存，Esc 取消', async () => {
  const row = { id: 31, key: 'TIMEOUT', kind: 'env', has_value: true, value: '30', enabled: true, base_version: 4 }
  vi.mocked(api.get).mockResolvedValue({ items: [row], total: 1 })
  vi.mocked(api.put).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  try {
    const openEdit = async () => {
      await wrapper.findAll('tbody button').find((button) => button.text() === '编辑')!.trigger('click')
      await flushPromises()
      return wrapper.get('tbody tr')
    }
    let editor = await openEdit()
    expect(editor.get('[aria-label="启用"]').element.closest('.el-switch')?.textContent).toContain('启用')
    expect(editor.get('[aria-label="锁定环境值"]').element.closest('.el-switch')?.textContent).toContain('未锁')
    await editor.get('textarea[aria-label="配置值"]').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(wrapper.findAll('tbody button').some((button) => button.text() === '保存')).toBe(false)

    editor = await openEdit()
    await editor.get('textarea[aria-label="配置值"]').setValue('60')
    await editor.get('textarea[aria-label="配置值"]').trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(api.put).not.toHaveBeenCalled()
    await editor.get('textarea[aria-label="配置值"]').trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/31', expect.objectContaining({ base_version: 4, value: '60' }))
  } finally {
    wrapper.unmount()
  }
})

it('没有值的敏感键打开编辑时直接显示新值输入框', async () => {
  const row = { id: 32, key: 'JWT_SIGNKEY', kind: 'secret_env', secret: true, has_value: false, enabled: true, base_version: 1, has_common: true, inherits_common: true }
  vi.mocked(api.get).mockResolvedValue({ items: [row], total: 1 })
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'sensitive' }) })
  const wrapper = await render(component, {}, ['environment.config', 'secret.manage', 'secret.view'])
  try {
    await wrapper.findAll('tbody button').find((button) => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('tbody tr')
    expect(editor.find('input[type="password"]').exists()).toBe(true)
    expect(editor.find('[aria-label="值操作"]').exists()).toBe(false)
    expect(editor.find('[aria-label="分组"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})
