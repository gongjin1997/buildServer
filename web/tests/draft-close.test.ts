// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, ref, type Ref } from 'vue'
const {confirm}=vi.hoisted(()=>({confirm:vi.fn()}))
import { useDraft } from '../src/composables/workflow'
vi.mock('vue-router',()=>({onBeforeRouteLeave:vi.fn(),onBeforeRouteUpdate:vi.fn()}))
vi.mock('element-plus',()=>({ElMessageBox:{confirm}}))
afterEach(()=>vi.resetAllMocks())
it('放弃草稿后清除脏状态，不在切页时重复弹确认',async()=>{
 let draft!:ReturnType<typeof useDraft>, value!:Ref<{name:string}>
 const wrapper=mount(defineComponent({setup(){value=ref({name:''});draft=useDraft(value);return()=>null}}))
 value.value={name:'未保存'};expect(draft.dirty.value).toBe(true)
 confirm.mockResolvedValue({action:'confirm',value:''})
 expect(await draft.allowed()).toBe(true);expect(draft.dirty.value).toBe(false)
 expect(await draft.allowed()).toBe(true);expect(confirm).toHaveBeenCalledTimes(1)
 wrapper.unmount()
})
it('取消放弃保留草稿，下一次关闭仍需确认',async()=>{
 let draft!:ReturnType<typeof useDraft>, value!:Ref<{name:string}>
 const wrapper=mount(defineComponent({setup(){value=ref({name:''});draft=useDraft(value);return()=>null}}))
 value.value={name:'继续编辑'};confirm.mockRejectedValue('cancel')
 expect(await draft.allowed()).toBe(false);expect(draft.dirty.value).toBe(true);expect(value.value.name).toBe('继续编辑')
 wrapper.unmount()
})
