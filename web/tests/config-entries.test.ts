// @vitest-environment happy-dom
import { expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ConfigEntries from '../src/components/ConfigEntries.vue'

it('敏感文件内容默认不渲染到页面，点击编辑后才出现输入框', async () => {
  const wrapper = mount(ConfigEntries, {
    props: { modelValue: [{ key: 'id_rsa', value: 'secret-file-fixture', _mode: 'value' }], kind: 'secret_files' },
    global: { plugins: [ElementPlus] },
  })
  expect(wrapper.html()).not.toContain('secret-file-fixture')
  expect(wrapper.text()).toContain('已填写 19 字节')
  await wrapper.findAll('button').find((b) => b.text() === '编辑内容')!.trigger('click')
  expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('secret-file-fixture')
})
