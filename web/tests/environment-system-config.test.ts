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
    // An older server may still flag a row as locked; configuration has no lock any more, so the unit can override it.
    { id: 2, key: 'SHARED', kind: 'env', locked: true, has_value: true, value: 'shared-value', enabled: true, base_version: 2 },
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
    expect(rowFor('SHARED').text()).not.toContain('锁定')
    expect(rowFor('SHARED').findAll('button').some((button) => button.text() === '编辑')).toBe(true)

    const originalRow = rowFor('EDITABLE').element
    await rowFor('EDITABLE').get('button').trigger('click')
    await flushPromises()
    let editor = rowFor('EDITABLE')
    expect(rowFor('EDITABLE').element).toBe(originalRow)
    expect(wrapper.findAll('tbody tr')).toHaveLength(3)
    expect(editor.get('textarea[aria-label="配置值"]').element.closest('tr')).toBe(originalRow)
    expect(editor.findAll('td').at(-1)?.text()).toBe('复制为新配置项取消保存')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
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
    await wrapper.findAll('tbody button').find((button) => button.text() === '编辑')!.trigger('click')
    await flushPromises()
    const editor = wrapper.get('tbody tr')
    await editor.get('[aria-label="启用"]').trigger('click')
    await editor.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('配置版本已变化')
    expect(editor.get('[aria-label="启用"]').attributes('aria-checked')).toBe('false')
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/20', { unit_id: undefined, base_version: 8, enabled: false })

    await filters.get('input#config-q').setValue('OTHER')
    await filters.trigger('submit')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(wrapper.find('tbody tr textarea[aria-label="配置值"]').exists()).toBe(true)
    expect(api.get).toHaveBeenCalledTimes(1)
    // The row stays, so the keyword shows what still applies.
    expect(filters.get<HTMLInputElement>('input#config-q').element.value).toBe('')

    await filters.get('input#config-q').setValue('OTHER')
    await filters.trigger('submit')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(wrapper.find('tbody tr textarea[aria-label="配置值"]').exists()).toBe(false)
    expect(api.get).toHaveBeenLastCalledWith(environmentConfigPath, expect.objectContaining({ q: 'OTHER' }), expect.any(AbortSignal))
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
    // A mount carries the certificate's current file: no version is shown or chosen.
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
    expect(tools.findAll('button').map(item => item.text().trim())).toEqual(['导入', '导出'])
    expect(wrapper.findAll('button').map(item => item.text().trim())).not.toContain('更多操作')
    const actions = wrapper.get('tbody tr').findAll('button').map(item => item.text().trim())
    expect(actions).toEqual(['环境证书', '上传记录'])
    expect(actions).not.toContain('下载原文件')
  } finally {
    wrapper.unmount()
  }
})

it('关键词与状态即时生效；链接带入的条件显示为标签，可逐个移除，清空筛选一并清除', async () => {
  vi.mocked(api.get).mockResolvedValue({ items: [], total: 0 })
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component, { system_global_key: 'TIMEOUT', system_global_category: 'structure', system_global_page: '3' })
  try {
    const form = wrapper.get('form[aria-label="配置查询条件"]')
    // Only keyword and status, as on 基础设施配置项: no 分类, no 更多条件, no 查询 / 重置.
    expect(form.findAll('input').map(input => input.attributes('id'))).toEqual(['config-q', 'config-state'])
    expect(form.find('button[aria-expanded]').exists()).toBe(false)
    expect(form.findAll('button').map(button => button.text())).not.toContain('查询')
    expect(api.get).toHaveBeenCalledWith(environmentConfigPath,
      expect.objectContaining({ key: 'TIMEOUT', category: 'structure', offset: 40 }), expect.any(AbortSignal))
    const tags = () => wrapper.find('[role="group"][aria-label="链接带入的筛选条件"]')
    expect(tags().text()).toContain('配置键：TIMEOUT')
    expect(tags().text()).toContain('配置分类：部署结构')

    await tags().get('button[aria-label="移除筛选条件 配置分类：部署结构"]').trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(environmentConfigPath,
      expect.objectContaining({ key: 'TIMEOUT', category: undefined, offset: 0 }), expect.any(AbortSignal))

    await form.get('input#config-q').setValue('PORT')
    await new Promise(resolve => setTimeout(resolve, 350))
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(environmentConfigPath,
      expect.objectContaining({ q: 'PORT', key: 'TIMEOUT' }), expect.any(AbortSignal))

    await form.findAll('button').find((button) => button.text() === '清空筛选')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenLastCalledWith(environmentConfigPath,
      expect.objectContaining({ q: undefined, key: undefined, offset: 0 }), expect.any(AbortSignal))
    expect(form.get<HTMLInputElement>('input#config-q').element.value).toBe('')
    expect(tags().exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('证书列表按当前关键词、类型和部署单元即时请求，清空筛选时保留当前部署单元', async () => {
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
    expect(form.findAll('button').map(button => button.text())).not.toContain('查询')
    await form.get('input#certificate-name').setValue(' CA ')
    await new Promise(resolve => setTimeout(resolve, 350))
    await flushPromises()
    expect(certificateCalls().at(-1)?.[1]).toEqual(expect.objectContaining({ unit_id: 5, kind: 'x509', q: 'CA', offset: 0 }))
    await form.findAll('button').find((button) => button.text() === '清空筛选')!.trigger('click')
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
    await wrapper.findAllComponents({ name: 'ElOption' }).find(option => option.props('value') === 'enabled')!.trigger('click')
    await wrapper.get('form[aria-label="配置查询条件"]').trigger('submit')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith(environmentConfigPath, expect.objectContaining({ state: 'enabled' }), expect.any(AbortSignal))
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

it('行内编辑：开关写明启用、没有锁定，Ctrl+回车保存，Esc 取消', async () => {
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
    expect(editor.find('[aria-label="锁定环境值"]').exists()).toBe(false)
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

it('新增配置项：工具栏平铺，列表上方逐行填写，逐项保存，失败的项连同原因留在面板', async () => {
  const rows = [{ id: 40, key: 'EXISTING', kind: 'env', value: 'a', has_value: true, enabled: true, base_version: 2 }]
  vi.mocked(api.get).mockResolvedValue({ items: rows, total: 1 })
  vi.mocked(api.post).mockResolvedValueOnce({}).mockRejectedValueOnce(new Error('该配置键已存在，请修改现有配置'))
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  const button = (name: string) => wrapper.findAll('button').find((item) => item.text().trim() === name)!
  try {
    expect(wrapper.get('.table-actions').findAll('button').map(item => item.text().trim()))
      .toEqual(['新增配置项', '跨环境复制', '导入', '导出', '批量修改'])
    await button('新增配置项').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    const panel = wrapper.get('section[aria-label="新增配置项"]')
    const lines = () => panel.findAll('.config-add-item')
    expect(lines()).toHaveLength(1)
    // Every line: 配置键, 用途 (two kinds here), 值, 描述, 分组; the lock and the switch stay in the row editor.
    expect(lines()[0]!.findAll('[aria-label]').map(item => item.attributes('aria-label')))
      .toEqual(expect.arrayContaining(['配置键', '用途', '配置值', '描述', '分组']))
    expect(panel.find('[aria-label="锁定环境值"]').exists()).toBe(false)
    expect(button('保存').attributes('disabled')).toBeDefined()

    await lines()[0]!.get('input[aria-label="配置键"]').setValue(' NEW_ONE ')
    await lines()[0]!.get('textarea[aria-label="配置值"]').setValue('v1')
    await lines()[0]!.get('input[aria-label="描述"]').setValue('说明')
    await lines()[0]!.get('input[aria-label="分组"]').setValue('网关, 公共')
    await button('再添加一项').trigger('click')
    await lines()[1]!.get('input[aria-label="配置键"]').setValue('EXISTING')
    await lines()[1]!.get('textarea[aria-label="配置值"]').setValue('v2')
    await button('再添加一项').trigger('click')
    expect(lines()).toHaveLength(3)
    // Rows wait while the panel is open.
    expect(wrapper.findAll('tbody button').find(item => item.text() === '编辑')!.attributes('disabled')).toBeDefined()

    const listCalls = vi.mocked(api.get).mock.calls.length
    await panel.get('form').trigger('submit')
    await flushPromises()
    // One request per item, in order; the untouched third line is skipped.
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(api.post).toHaveBeenNthCalledWith(1, environmentConfigPath, {
      unit_id: undefined, key: 'NEW_ONE', kind: 'env', description: '说明', value: 'v1', enabled: true, groups: ['网关', '公共'],
    })
    expect(api.post).toHaveBeenNthCalledWith(2, environmentConfigPath, {
      unit_id: undefined, key: 'EXISTING', kind: 'env', description: '', value: 'v2', enabled: true,
    })
    // The saved item reloaded the list; the failed one stays with the reason.
    expect(vi.mocked(api.get).mock.calls.length).toBeGreaterThan(listCalls)
    expect(lines()).toHaveLength(1)
    expect(lines()[0]!.get<HTMLInputElement>('input[aria-label="配置键"]').element.value).toBe('EXISTING')
    expect(lines()[0]!.get('[role="alert"]').text()).toContain('该配置键已存在')
    expect(panel.text()).toContain('已保存 1 项')

    vi.mocked(api.post).mockResolvedValueOnce({})
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledTimes(3)
    expect(wrapper.find('section[aria-label="新增配置项"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('新增面板先检查每一行：缺键、键格式、重复键与文件项的挂载路径', async () => {
  vi.mocked(api.get).mockResolvedValue({ items: [], total: 0 })
  vi.mocked(api.post).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  const button = (name: string) => wrapper.findAll('button').find((item) => item.text().trim() === name)!
  try {
    await button('新增配置项').trigger('click')
    await flushPromises()
    const panel = wrapper.get('section[aria-label="新增配置项"]')
    const lines = () => panel.findAll('.config-add-item')
    await lines()[0]!.get('input[aria-label="配置键"]').setValue('9_BAD')
    await button('再添加一项').trigger('click')
    await lines()[1]!.get('input[aria-label="配置键"]').setValue('APP_CONF')
    await button('再添加一项').trigger('click')
    await lines()[2]!.get('input[aria-label="配置键"]').setValue('APP_CONF')
    // A file item gets its file name and mount path on a second line.
    expect(lines()[1]!.find('input[aria-label="文件名"]').exists()).toBe(false)
    await lines()[1]!.get('input[aria-label="用途"]').trigger('click')
    await flushPromises()
    const fileOptions = wrapper.findAllComponents({ name: 'ElOption' }).filter(option => option.props('value') === 'file')
    await fileOptions[1]!.trigger('click')
    await flushPromises()
    expect(lines()[1]!.find('input[aria-label="文件名"]').exists()).toBe(true)
    await lines()[1]!.get('input[aria-label="挂载路径"]').setValue('etc/app')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).not.toHaveBeenCalled()
    expect(lines().map(line => line.find('[role="alert"]').text())).toEqual([
      expect.stringContaining('配置键需以字母或下划线开头'), '请填写文件名和绝对挂载路径', '与上面的配置键重复',
    ])

    await lines()[0]!.get('input[aria-label="配置键"]').setValue('GOOD_KEY')
    await lines()[1]!.get('input[aria-label="文件名"]').setValue('app.conf')
    await lines()[1]!.get('input[aria-label="挂载路径"]').setValue('/etc/app')
    await lines()[2]!.get('input[aria-label="配置键"]').setValue('')
    await panel.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(api.post).toHaveBeenLastCalledWith(environmentConfigPath, {
      unit_id: undefined, key: 'APP_CONF', kind: 'file', description: '', value: '', enabled: true,
      filename: 'app.conf', mount_path: '/etc/app',
    })
    expect(wrapper.find('section[aria-label="新增配置项"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('行操作直接给出编辑与删除；恢复公共默认与复制为新配置项在编辑状态里，打开新增先离开编辑行', async () => {
  const rows = [
    { id: 41, key: 'ADS_GRAY', kind: 'env', value: 'pro', has_value: true, enabled: true, base_version: 3, description: '灰度发布标识',
      groups: ['灰度'], has_common: true, inherits_common: false, can_recycle: true },
    { id: 42, key: 'PLAIN', kind: 'env', value: 'x', has_value: true, enabled: true, base_version: 1 },
  ]
  vi.mocked(api.get).mockResolvedValue({ items: rows, total: rows.length })
  vi.mocked(api.put).mockResolvedValue({})
  vi.mocked(api.post).mockResolvedValue({})
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValueOnce('cancel')
    .mockResolvedValue('confirm' as Awaited<ReturnType<typeof ElMessageBox.confirm>>)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  const rowFor = (key: string) => wrapper.findAll('tbody tr').find((row) => row.text().includes(key))!
  const actionsOf = (key: string) => rowFor(key).findAll('td').at(-1)!.findAll('button').map(item => item.text().trim())
  const button = (name: string) => wrapper.findAll('button').find((item) => item.text().trim() === name)!
  try {
    expect(actionsOf('ADS_GRAY')).toEqual(['编辑', '删除'])
    expect(actionsOf('PLAIN')).toEqual(['编辑'])
    expect(wrapper.findAll('tbody button').map(item => item.text())).not.toContain('更多')

    await rowFor('ADS_GRAY').findAll('button').find(item => item.text() === '编辑')!.trigger('click')
    await flushPromises()
    expect(actionsOf('ADS_GRAY')).toEqual(['恢复公共默认', '复制为新配置项', '取消', '保存'])
    await rowFor('ADS_GRAY').get('textarea[aria-label="配置值"]').setValue('changed')
    // 新增 leaves the changed row first; keeping it keeps the panel closed.
    await button('新增配置项').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(wrapper.find('section[aria-label="新增配置项"]').exists()).toBe(false)
    expect(rowFor('ADS_GRAY').find('textarea[aria-label="配置值"]').exists()).toBe(true)
    await button('新增配置项').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(rowFor('ADS_GRAY').find('textarea[aria-label="配置值"]').exists()).toBe(false)
    expect(wrapper.find('section[aria-label="新增配置项"]').exists()).toBe(true)
    await button('取消').trigger('click')
    await flushPromises()
    expect(wrapper.find('section[aria-label="新增配置项"]').exists()).toBe(false)

    await rowFor('ADS_GRAY').findAll('button').find(item => item.text() === '编辑')!.trigger('click')
    await flushPromises()
    await button('恢复公共默认').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith(environmentConfigPath + '/41', { base_version: 3, inherit_common: true })
    expect(rowFor('ADS_GRAY').find('textarea[aria-label="配置值"]').exists()).toBe(false)

    // A copy opens the panel on the row's settings under a new key.
    await rowFor('ADS_GRAY').findAll('button').find(item => item.text() === '编辑')!.trigger('click')
    await flushPromises()
    await button('复制为新配置项').trigger('click')
    await flushPromises()
    const line = wrapper.get('section[aria-label="新增配置项"] .config-add-item')
    expect(line.get<HTMLInputElement>('input[aria-label="配置键"]').element.value).toBe('ADS_GRAY_COPY')
    expect(button('保存').attributes('disabled')).toBeUndefined()
    await wrapper.get('section[aria-label="新增配置项"] form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith(environmentConfigPath, {
      unit_id: undefined, key: 'ADS_GRAY_COPY', kind: 'env', description: '灰度发布标识', value: 'pro', enabled: true, groups: ['灰度'],
    })
  } finally {
    wrapper.unmount()
  }
})

it('部署单元的敏感配置新增：密码输入、无分组，引用随值写入', async () => {
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: [], total: 0 }
  ) as typeof api.get)
  vi.mocked(api.post).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'sensitive' }) })
  const wrapper = await render(component, { unit_id: 5 }, ['service.config', 'secret.manage'])
  const button = (name: string) => wrapper.findAll('button').find((item) => item.text().trim() === name)!
  try {
    expect(wrapper.find('#config-unit').exists()).toBe(true)
    await button('新增配置项').trigger('click')
    await flushPromises()
    const line = wrapper.get('section[aria-label="新增配置项"] .config-add-item')
    expect(line.get('input[aria-label="敏感值"]').attributes('type')).toBe('password')
    expect(line.find('[aria-label="分组"]').exists()).toBe(false)
    await line.get('input[aria-label="配置键"]').setValue('UNIT_TOKEN')
    await wrapper.get('section[aria-label="新增配置项"] form').trigger('submit')
    await flushPromises()
    expect(api.post).not.toHaveBeenCalled()
    expect(line.get('[role="alert"]').text()).toBe('请填写敏感值')
    await line.get('input[aria-label="敏感值"]').setValue('s3cret')
    await wrapper.get('section[aria-label="新增配置项"] form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith(environmentConfigPath, {
      unit_id: 5, key: 'UNIT_TOKEN', kind: 'secret_env', description: '', value: 's3cret', enabled: true, referenced: true,
    })
  } finally {
    wrapper.unmount()
  }
})

it('证书配置：上传证书、导入、导出、批量修改平铺；行内编辑描述与分组，重新上传在编辑状态里', async () => {
  const certificates = [
    { id: 4, name: 'tls.pem', kind: 'x509', metadata_version: 2, description: '入口证书', config_group: '入口', filename: 'tls.pem', size: 10 },
    { common_key: 'ca.pem', name: 'ca.pem', kind: 'file', is_common: true, pending_upload: true, metadata_version: 0 },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces } : { items: certificates, total: certificates.length }
  ) as typeof api.get)
  vi.mocked(api.put).mockResolvedValue({})
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'certificates' }) })
  const wrapper = await render(component, {}, ['environment.config', 'certificate.view', 'certificate.manage', 'secret.view'])
  const rowFor = (name: string) => wrapper.findAll('tbody tr').find((row) => row.text().includes(name))!
  const actionsOf = (name: string) => rowFor(name).findAll('td').at(-1)!.findAll('button').map(item => item.text().trim())
  const button = (name: string) => wrapper.findAll('button').find((item) => item.text().trim() === name)!
  try {
    expect(wrapper.get('.table-actions').findAll('button').map(item => item.text().trim())).toEqual(['上传证书', '导入', '导出', '批量修改'])
    expect(actionsOf('tls.pem')).toEqual(['编辑', '删除'])
    expect(actionsOf('ca.pem')).toEqual(['上传文件'])
    expect(wrapper.findAll('button').map(item => item.text().trim())).not.toContain('更多')

    await rowFor('tls.pem').findAll('button').find(item => item.text() === '编辑')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(actionsOf('tls.pem')).toEqual(['重新上传', '下载原文件', '取消', '保存'])
    await rowFor('tls.pem').get('input[aria-label="证书描述"]').setValue('新的说明')
    await rowFor('tls.pem').get('input[aria-label="证书分组"]').setValue('网关')
    await button('保存').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/api/environments/7/certificates/batch', {
      items: [{ id: 4, metadata_version: 2 }], group: '网关', description: '新的说明',
    })

    await rowFor('tls.pem').findAll('button').find(item => item.text() === '编辑')!.trigger('click')
    await flushPromises()
    await button('重新上传').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="dialog"]').attributes('aria-label')).toBe('重新上传证书')
    expect(rowFor('tls.pem').find('input[aria-label="证书描述"]').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

it('一个键一处：全局配置写明取值顺序，带出项目值，未填写的预置键与单元的集群快照默认收起并可显示', async () => {
  const rows = [
    { id: 1, key: 'APIGW_HOST', kind: 'env', has_value: true, value: 'apig.example', enabled: true, base_version: 1 },
    { id: 2, key: 'NAMESPACE_FILE', kind: 'env', has_value: false, enabled: false, base_version: 1,
      project_values: [{ project_id: 4, project_name: '项目A', enabled: true, has_value: true, value: 'a-value' }] },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string, params?: Record<string, unknown>) =>
    path.endsWith('/app-bindings') ? { projects, apps, units, namespaces }
      : params?.view === 'unit' ? { items: [], total: 0, snapshot_count: params?.snapshot ? 0 : 5 }
        : { items: rows, total: rows.length, unset_count: params?.unset ? 0 : 3 }
  ) as typeof api.get)
  const component = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'global' }) })
  const wrapper = await render(component)
  const notes = () => wrapper.get('[aria-label="取值说明"]')
  expect(notes().text()).toContain('取值顺序：部署单元值 › 项目值 › 环境值 › 公共默认值')
  expect(notes().text()).toContain('另有 3 个预置键无人填写，未列出')
  const rowFor = (key: string) => wrapper.findAll('tbody tr').find((row) => row.text().includes(key))!
  expect(rowFor('NAMESPACE_FILE').text()).toContain('项目值 · 项目A：a-value')
  expect(rowFor('NAMESPACE_FILE').text()).toContain('按项目取值')
  expect(rowFor('APIGW_HOST').text()).not.toContain('项目值')
  await notes().findAll('button').find((button) => button.text() === '显示')!.trigger('click')
  await flushPromises()
  expect(vi.mocked(api.get).mock.calls.some(([path, params]) => path === environmentConfigPath && (params as Record<string, unknown>)?.unset === '1')).toBe(true)
  expect(notes().text()).toContain('已显示无人填写的预置键')
  wrapper.unmount()

  const unitView = defineComponent({ render: () => h(EnvironmentSystemConfig, { environmentId: 7, view: 'unit' }) })
  const unit = await render(unitView, { unit_id: 5 })
  const unitNotes = () => unit.get('[aria-label="取值说明"]')
  expect(unitNotes().text()).toContain('集群快照 5 项为只读参考，未列出')
  await unitNotes().findAll('button').find((button) => button.text() === '显示')!.trigger('click')
  await flushPromises()
  expect(vi.mocked(api.get).mock.calls.some(([path, params]) => path === environmentConfigPath && (params as Record<string, unknown>)?.snapshot === '1')).toBe(true)
  expect(unitNotes().text()).toContain('已显示集群快照（只读参考）')
  unit.unmount()
})
