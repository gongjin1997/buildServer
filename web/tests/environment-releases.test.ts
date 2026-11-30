// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent, nextTick } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import EnvironmentReleases from '../src/components/EnvironmentReleases.vue'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import type { LegacyFields } from '../src/api/legacy'
import { useSession } from '../src/stores/session'

vi.mock('vue-router', () => ({useRouter: () => ({push: vi.fn()})}))
vi.mock('../src/api/http', () => ({api: {get: vi.fn(), post: vi.fn()}}))
vi.mock('../src/composables/workflow', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../src/composables/workflow')>()
  return { ...actual, confirmAction: vi.fn().mockResolvedValue(true) }
})
const dialog = defineComponent({
  props: ['modelValue','confirmText'],
  emits: ['save'],
  template: '<section v-if="modelValue" aria-label="确认选择"><slot/><button @click="$emit(\'save\')">{{confirmText}}</button></section>',
})
afterEach(() => vi.clearAllMocks())

it('keeps explicit selections and their preview versions across more than 100 services', async () => {
  setActivePinia(createPinia())
  useSession().apply({permissions:['environment.config'],global_permissions:['environment.config']} as Session)
  const all=Array.from({length:101},(_,i)=>({id:i+1,name:'service-'+(i+1),namespace_name:'test',can_deploy:true,preview_token:'version-'+(i+1)}))
  vi.mocked(api.get).mockImplementation((async (path:string,params:LegacyFields={})=>{
    if(path.endsWith('/preview')){
      const offset=Number(params.offset||0)
      return {items:all.slice(offset,offset+Number(params.limit||20)),total:all.length}
    }
    if(path==='/api/config-releases/72')return {id:72,environment_id:7,status:'running',items:[]}
    return {items:[],total:0}
  }) as typeof api.get)
  vi.mocked(api.post).mockResolvedValue({id:72})
  const wrapper=mount(EnvironmentReleases,{props:{environmentId:7},global:{plugins:[ElementPlus],stubs:{EditorDialog:dialog}}})
  try {
    await flushPromises()
    await wrapper.findAll('button').find(b=>b.text()==='预览配置影响')!.trigger('click')
    await flushPromises()
    const dialog=wrapper.get('[aria-label="确认选择"]')
    await dialog.find('tbody label.el-checkbox input').setValue(true)
    await dialog.findAll('.el-pager li').find(p=>p.text()==='6')!.trigger('click')
    await flushPromises()
    expect(dialog.text()).toContain('service-101')
    await dialog.find('tbody label.el-checkbox input').setValue(true)
    await nextTick()
    await dialog.findAll('button').find(b=>b.text()==='发布选中的 2 个服务')!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/environments/7/config-releases',
      {service_ids:[1,101],preview_tokens:{1:'version-1',101:'version-101'}},
      {'Idempotency-Key':expect.any(String)})
  } finally { wrapper.unmount() }
})

