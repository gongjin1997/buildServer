import { effectScope, nextTick, ref } from 'vue'
import { expect, it } from 'vitest'
import type { Catalog, Namespace } from '../src/domain/serviceOnboarding'
import { useOnboardingBindings } from '../src/composables/useOnboardingBindings'

it('托管接入只绑定单元选择的实例，切换命名空间后清除旧选择', async () => {
  const env = ref(1)
  const space = ref<Namespace>({ id: 1, name: 'first' })
  const catalog = ref<Catalog>({
    projects: [], apps: [], namespaces: [], project_namespaces: [],
    resources: [{ id: 7, name: 'one', type: 'redis', scope_type: 'namespace', scope_id: 1, version: 3 }],
    defaults: [{ namespace_id: 1, bindings: [{ resource_id: 7, alias: 'redis', version: 3 }] }],
  })
  const scope = effectScope()
  try {
    const state = scope.run(() => useOnboardingBindings(catalog, space, env, () => space.value.id))!
    state.editBindings()
    expect(state.bindingOverrides.value).toEqual([])
    state.addBinding()
    state.chooseResource(state.bindings.value[0], 7)
    state.bindings.value[0].alias = 'cache'
    expect(state.bindingOverrides.value).toEqual([{ resource_id: 7, alias: 'cache', follow: true }])
    space.value = { id: 2, name: 'second' }
    await nextTick()
    expect(state.editingBindings.value).toBe(false)
    expect(state.candidates.value).toEqual([])
    expect(state.bindingOverrides.value).toBeUndefined()
  } finally { scope.stop() }
})
