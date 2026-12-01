// @vitest-environment happy-dom
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import { api } from '../src/api/http'
import ReleaseTargetPicker from '../src/components/ReleaseTargetPicker.vue'

vi.spyOn(api, 'get')
const dialog = defineComponent({
  props: ['confirmDisabled', 'error'], emits: ['save'], template: '<section><p>{{error}}</p><slot/><button :disabled="confirmDisabled" @click="$emit(\'save\')">下一步</button></section>',
})
const select = defineComponent({
  props: ['modelValue', 'disabled'], emits: ['update:modelValue'],
  template: '<select :disabled="disabled" :value="modelValue" @change="$emit(\'update:modelValue\', Number($event.target.value))"><option/><slot/></select>',
})
const option = defineComponent({ props: ['label', 'value'], template: '<option :value="value">{{ label }}</option>' })
const global = { stubs: { EditorDialog: dialog, ElForm: {template:'<form><slot/></form>'}, ElFormItem: {template:'<div><slot/></div>'}, ElSelect: select, ElOption: option, ElButton: true }, directives: {loading:()=>{}} }
const grants = { 'service.deploy': true }
const unit = { id: 12, project_id: 1, app_id: 2, environment_id: 4, name: 'orders-web', namespace_name: 'orders', environment_name: '测试', permissions: grants }
beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(api.get).mockReset().mockImplementation(async path => {
    if (path === '/api/workspace/context') return { projects: [{id:1,name:'订单'}], apps:[{id:2,project_id:1,name:'orders'}], services:[unit], namespaces:[], environments:[],project_namespaces:[] }
    if (path === '/api/jobs/9') return { project_id: 1, app_id: 2 }
    return { items: [unit, {...unit,id:13,name:'draft',lifecycle_mode:'draft'}, {...unit,id:14,name:'restricted',permissions:{}}] }
  })
})
it('从构建固定项目与应用，服务只列出有发布权限且已核验的目标', async () => {
  const view = mount(ReleaseTargetPicker, { props:{scope:{environment_id:4},jobId:9}, global })
  try {
    await flushPromises()
    const [project, app, service] = view.findAll('select')
    expect([project?.attributes('aria-label'),app?.attributes('aria-label'),service?.attributes('aria-label')]).toEqual(['发布项目','发布应用','发布服务'])
    expect(project?.element.disabled).toBe(true)
    expect(app?.element.disabled).toBe(true)
    expect(service?.text()).toBe('orders-web / 测试 / orders')
    expect(api.get).toHaveBeenCalledWith('/api/services',expect.objectContaining({app_id:2,project_id:1,environment_id:4}),expect.any(AbortSignal))
    await view.get('button').trigger('click')
    expect(view.emitted('select')).toEqual([[12]])
  } finally {view.unmount()}
})
