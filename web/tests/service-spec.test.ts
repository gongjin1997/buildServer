// @vitest-environment happy-dom
import { expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ServiceSpec from '../src/components/ServiceSpec.vue'
it('修改容器保留零副本、关闭的网络开关和现有扩展字段', async () => {
  const w = mount(ServiceSpec, {
    props: {
      modelValue: {
        mode: 'managed',
        replicas: 0,
        service: { enabled: false },
        ingress: { annotations: { owner: 'team' } },
      },
    },
    global: { plugins: [ElementPlus] },
  })
  const group = w.findAll('.el-form-item').find((f) => f.text().includes('容器名称'))!
  await group.get('input').setValue('api')
  expect(w.emitted('update:modelValue')!.at(-1)![0]).toMatchObject({
    container: { name: 'api' },
    replicas: 0,
    service: { enabled: false },
    ingress: { annotations: { owner: 'team' } },
  })
  w.unmount()
})
it('纳管规格展示登记的对象和容器，模式通过接管发布切换', () => {
  const w = mount(ServiceSpec, {
    props: {
      modelValue: { mode: 'image_only', target: { kind: 'DaemonSet', name: 'existing', container: 'api' } },
    },
    global: { plugins: [ElementPlus] },
  })
  expect(w.text()).toContain('DaemonSet / existing')
  expect(w.text()).toContain('api')
  expect(w.findAll('input')).toHaveLength(0)
  w.unmount()
})
