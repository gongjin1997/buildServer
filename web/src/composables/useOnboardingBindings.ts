import { computed, ref, shallowRef, watch, type Ref } from 'vue'
import type { Binding, BindingDraft, Catalog, Namespace } from '@/domain/serviceOnboarding'

export function useOnboardingBindings(catalog: Readonly<Ref<Catalog | undefined>>, selectedNamespace: Readonly<Ref<Namespace | undefined>>,
  environmentId: Readonly<Ref<number | undefined>>, namespaceId: () => number | undefined) {
  const bindings = ref<BindingDraft[]>([])
  const editingBindings = shallowRef(false)
  let bindingKey = 0
  const resources = computed(() => catalog.value?.resources || [])
  const candidates = computed(() => resources.value.filter(resource =>
    resource.scope_type !== 'namespace' || resource.scope_id === selectedNamespace.value?.id,
  ))
  const defaults = computed(() =>
    catalog.value?.defaults.find(item => item.namespace_id === selectedNamespace.value?.id)?.bindings || [],
  )
  function bindingValues(input: { resource_id?: number; alias?: string; version?: number }) {
    return { resource_id: input.resource_id, alias: input.alias?.trim() || undefined, version: input.version }
  }
  const bindingOverrides = computed(() => {
    if (!editingBindings.value) return
    const draft = bindings.value.map(bindingValues)
    const inherited = defaults.value.map(bindingValues)
    return JSON.stringify(draft) !== JSON.stringify(inherited) ? draft : undefined
  })
  function copyDefaults() {
    bindings.value = defaults.value.map(binding => ({
      key: ++bindingKey,
      resource_id: binding.resource_id,
      alias: binding.alias || '',
      version: binding.version,
    }))
  }
  function restoreDefaults() {
    copyDefaults()
    editingBindings.value = false
  }
  watch([environmentId, namespaceId], restoreDefaults)
  function editBindings() {
    copyDefaults()
    editingBindings.value = true
  }
  function addBinding() {
    bindings.value.push({ key: ++bindingKey, alias: '' })
  }
  function chooseResource(binding: BindingDraft, id: number) {
    binding.resource_id = id
    binding.version = candidates.value.find(item => item.id === id)?.version
  }
  function bindingLabel(binding: Binding) {
    const resource = resources.value.find(item => item.id === binding.resource_id)
    return binding.name || resource?.name || '资源 #' + binding.resource_id
  }
  return { candidates, defaults, bindings, editingBindings, bindingOverrides, restoreDefaults, editBindings, addBinding, chooseResource, bindingLabel }
}
