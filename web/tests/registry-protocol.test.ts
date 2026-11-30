// @vitest-environment happy-dom
import { expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import InfrastructureConnectionForm from '../src/components/InfrastructureConnectionForm.vue'
import type { LegacyFields } from '../src/api/legacy'

it('地址中的协议与 HTTP 开关一致，关闭开关后确实使用 HTTPS', async () => {
  const view = mount(InfrastructureConnectionForm, {
    props: {
      registry: true, disabled: false,
      modelValue: { server: 'http://registry.example', insecure: false },
      'onUpdate:modelValue': (value: LegacyFields) => view.setProps({ modelValue: value }),
    },
    global: { plugins: [ElementPlus] },
  })
  try {
    await flushPromises()
    const input = (label: string) => {
      const id = view.findAll('label').find(item => item.text() === label)!.attributes('for')
      return view.findAll('input').find(item => item.attributes('id') === id)!
    }
    expect(view.text()).toContain('实际仓库连接：http://registry.example')
    expect((input('使用 HTTP 连接').element as HTMLInputElement).checked).toBe(true)
    await input('使用 HTTP 连接').setValue(false)
    await flushPromises()
    expect(view.text()).toContain('实际仓库连接：https://registry.example')
    expect(view.emitted('update:modelValue')?.at(-1)?.[0]).toMatchObject({ server: 'registry.example', insecure: false })
    await input('跳过 TLS 证书校验').setValue(true)
    await flushPromises()
    expect(view.text()).toContain('实际仓库连接：https://registry.example')
    expect((input('使用 HTTP 连接').element as HTMLInputElement).checked).toBe(false)
    await input('仓库主机').setValue('http://another.example')
    await flushPromises()
    expect(view.text()).toContain('实际仓库连接：http://another.example')
    expect((input('使用 HTTP 连接').element as HTMLInputElement).checked).toBe(true)
  } finally { view.unmount() }
})

it('先选择 HTTP 再填写主机时保留协议选择', async () => {
  const view = mount(InfrastructureConnectionForm, {
    props: { registry: true, disabled: false, modelValue: { insecure: true },
      'onUpdate:modelValue': (value: LegacyFields) => view.setProps({ modelValue: value }) },
    global: { plugins: [ElementPlus] },
  })
  try {
    await view.get('input[placeholder="registry.example.com"]').setValue('registry.example')
    await flushPromises()
    expect(view.text()).toContain('实际仓库连接：http://registry.example')
  } finally { view.unmount() }
})
