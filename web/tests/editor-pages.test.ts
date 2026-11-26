// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { RouterView, createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import { provideEditorPages } from '../src/composables/useEditorPages'
import EditorDialog from '../src/components/EditorDialog.vue'

const canLeave = vi.fn<() => Promise<boolean>>()
const List = defineComponent({
  components: { EditorDialog },
  setup() {
    const editing = ref(false), value = ref(''), listFilter = ref('')
    return { editing, value, listFilter, canLeave }
  },
  template: `<div><input aria-label="列表筛选" v-model="listFilter" />
    <button @click="editing = true">编辑记录</button>
    <EditorDialog presentation="page" v-model="editing" title="编辑记录" :before-close="canLeave" @save="editing = false">
      <input aria-label="编辑值" v-model="value" />
    </EditorDialog></div>`,
})
const Layout = defineComponent({
  components: { RouterView },
  setup() {
    const main = ref<HTMLElement | null>(null)
    const { target, active } = provideEditorPages(main)
    return { main, target, active }
  },
  template: '<main ref="main"><section v-show="!active"><RouterView /></section><section v-show="active" ref="target"></section></main>',
})
afterEach(() => { vi.resetAllMocks(); document.body.innerHTML = '' })

async function setup(path = '/environments/1?tab=resources&q=orders') {
  const history = createMemoryHistory()
  const router = createRouter({ history, routes: [{ path: '/environments/:id', component: List }, { path: '/products', component: { template: '<h1>产品树</h1>' } }] })
  await router.push(path)
  const wrapper = mount(Layout, { attachTo: document.body, global: { plugins: [router, ElementPlus] } })
  await flushPromises()
  return { wrapper, router }
}

it('在正文中编辑，浏览器后退保留被取消的草稿，确认返回保留原筛选', async () => {
  canLeave.mockResolvedValueOnce(false).mockResolvedValueOnce(true)
  const { wrapper, router } = await setup()
  try {
    await wrapper.get('input[aria-label="列表筛选"]').setValue('订单')
    const trigger = wrapper.get('button')
    trigger.element.focus()
    await trigger.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(wrapper.get('main h1').text()).toBe('编辑记录')
    expect(trigger.isVisible()).toBe(false)
    expect(router.currentRoute.value.hash).toBe('#edit')
    await wrapper.get('input[aria-label="编辑值"]').setValue('修改中')
    router.back()
    await flushPromises()
    expect(router.currentRoute.value.hash).toBe('#edit')
    expect(wrapper.get<HTMLInputElement>('input[aria-label="编辑值"]').element.value).toBe('修改中')
    router.back()
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/environments/1?tab=resources&q=orders')
    expect(wrapper.find('main h1').exists()).toBe(false)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="列表筛选"]').element.value).toBe('订单')
    expect(trigger.isVisible()).toBe(true)
    expect(document.activeElement).toBe(trigger.element)
  } finally { wrapper.unmount() }
})

it('保存后回到同一列表，刷新无草稿的编辑地址也恢复列表', async () => {
  const { wrapper, router } = await setup('/environments/1?q=orders#edit')
  try {
    expect(router.currentRoute.value.fullPath).toBe('/environments/1?q=orders')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    await wrapper.findAll('button').find((button) => button.text() === '保存')!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/environments/1?q=orders')
    expect(wrapper.find('input[aria-label="编辑值"]').exists()).toBe(false)
    expect(canLeave).not.toHaveBeenCalled()
  } finally { wrapper.unmount() }
})
