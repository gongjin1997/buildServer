// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElSelect } from 'element-plus'
import { api, ApiError } from '../src/api/http'
import EnvironmentConfigCopyDialog from '../src/components/EnvironmentConfigCopyDialog.vue'

vi.mock('../src/api/http', async (original) => {
  const actual = await original<typeof import('../src/api/http')>()
  return { ...actual, api: { get: vi.fn(), post: vi.fn() } }
})

const dialog = defineComponent({
  props: ['modelValue', 'confirmText', 'confirmDisabled', 'error'],
  emits: ['save'],
  template: `<section v-if="modelValue" role="dialog"><slot/><p role="alert" v-if="error">{{ error }}</p>
    <button data-test="confirm" :disabled="confirmDisabled" @click="$emit('save')">{{ confirmText }}</button></section>`,
})
afterEach(() => {
  vi.resetAllMocks()
  document.body.replaceChildren()
})

it('复制只提交已预览的令牌，过期后重新预览再确认', async () => {
  const preview = (token: string, value: string) => ({
    preview_token: token, counts: { create: 1, update: 0, skip: 0, unchanged: 0 },
    items: [{ key: 'APP_URL', category: 'runtime', action: 'create', before: '', after: value, secret: false }],
  })
  vi.mocked(api.get).mockResolvedValue({ items: [{ id: 1, name: '开发环境', code: 'dev', tier: 'dev' }] })
  vi.mocked(api.post)
    .mockResolvedValueOnce(preview('reviewed-plan', 'first'))
    .mockRejectedValueOnce(new ApiError(409, '配置或复制条件已变化，请重新预览', 'CONFIG_COPY_PLAN_CHANGED'))
    .mockResolvedValueOnce(preview('fresh-plan', 'updated'))
    .mockResolvedValueOnce({ applied: 1 })
  const view = mount(EnvironmentConfigCopyDialog, {
    props: { modelValue: false, environmentId: 2, view: 'global' },
    global: { plugins: [ElementPlus], stubs: { EditorDialog: dialog } },
  })
  try {
    await view.setProps({ modelValue: true })
    await flushPromises()
    view.findComponent(ElSelect).vm.$emit('update:modelValue', 1)
    await flushPromises()
    const confirm = () => view.get('[data-test="confirm"]')
    await confirm().trigger('click')
    await flushPromises()
    expect(view.text()).toContain('first')
    expect(confirm().text()).toBe('确认复制（1 项）')
    await confirm().trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(2, '/api/environments/2/config-copy', {
      source_environment_id: 1, view: 'global', mode: 'missing_only', keys: ['APP_URL'], preview_token: 'reviewed-plan',
    })
    expect(view.text()).toContain('请重新预览')
    expect(confirm().text()).toBe('预览差异')
    expect(view.emitted('copied')).toBeUndefined()
    await confirm().trigger('click')
    await flushPromises()
    expect(view.text()).toContain('updated')
    await confirm().trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/environments/2/config-copy', expect.objectContaining({ preview_token: 'fresh-plan' }))
    expect(view.emitted('copied')).toHaveLength(1)
    expect(view.emitted('update:modelValue')?.[0]).toEqual([false])
  } finally {
    view.unmount()
  }
})
