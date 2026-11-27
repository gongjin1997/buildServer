// @vitest-environment happy-dom
import { expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import ServiceSpec from '../src/components/ServiceSpec.vue'
import ServiceSpecSummary from '../src/components/ServiceSpecSummary.vue'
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
it('服务规格摘要正确区分默认开启的 Service 与显式关闭，并支持展开详情', () => {
  const enabled = mount(ServiceSpecSummary, {
    props: { record: { name: 'orders', spec: { service: { ports: [{ port: 80, target_port: 8080 }] }, workload: { pre_stop_seconds: 15, termination_grace_period_seconds: 45 } } }, expanded: true },
    global: { plugins: [ElementPlus] },
  })
  expect(enabled.text()).toContain('ClusterIP')
  expect(enabled.text()).toContain('80 → 8080')
  expect(enabled.text()).toContain('15 秒')
  expect(enabled.text()).toContain('45 秒')
  enabled.unmount()

  const disabled = mount(ServiceSpecSummary, {
    props: { record: { name: 'worker', spec: { service: { enabled: false } } } },
    global: { plugins: [ElementPlus] },
  })
  expect(disabled.text()).toContain('关闭')
  expect(disabled.text()).toContain('未启用')
  disabled.unmount()
})
