import { computed, ref, watch, type ComputedRef } from 'vue'
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import type { CatalogUnit, EnvironmentUnitCatalog } from '@/api/models'
import type { useListLocation } from '@/composables/useListLocation'
import type { UnitOption } from '@/composables/useEnvironmentUnits'
import { configFilterKeys, configTextFilters, type ConfigFilterKey, type SystemConfigView } from '@/domain/systemConfig'

interface FilterContext {
  view: () => SystemConfigView
  fixedUnit: () => number | undefined
  list: ReturnType<typeof useListLocation>
  unitId: ComputedRef<number | undefined>
  choice: ComputedRef<CatalogUnit | undefined>
  units: ComputedRef<CatalogUnit[]>
  unitOptions: ComputedRef<UnitOption[]>
  catalog: () => EnvironmentUnitCatalog | undefined
}

// Search form state of the configuration page: drafts mirror the URL and are written back on submit.
export function useSystemConfigFilters(ctx: FilterContext) {
  const route = useRoute()
  const router = useRouter()
  const filters = ref<Partial<Record<ConfigFilterKey, string>>>({})
  const unitDraft = ref<number>()
  const appDraft = ref<number>()
  const prefix = () => 'system_' + ctx.view() + '_'
  const valueFiltered = () => ctx.view() !== 'sensitive'
  const visibleTextFilters = computed(() => valueFiltered() ? configTextFilters : configTextFilters.filter(({ key }) => key !== 'value'))
  const eligibleUnits = computed(() => !appDraft.value ? ctx.unitOptions.value
    : ctx.unitOptions.value.filter((unit) => unit.appId === appDraft.value))

  watch([ctx.view, ctx.unitId, ...configFilterKeys.map((key) => () => ctx.list.value(key))], () => {
    filters.value = Object.fromEntries(configFilterKeys.map((key) => [key, ctx.list.value(key) || undefined]))
    unitDraft.value = ctx.unitId.value
    appDraft.value = ctx.choice.value?.app_id || Number(route.query.app_id) || undefined
  }, { immediate: true })
  watch(ctx.choice, (row) => {
    if (unitDraft.value === ctx.unitId.value && row?.app_id) appDraft.value = row.app_id
  })

  function changeApp() {
    if (!eligibleUnits.value.some((unit) => unit.value === unitDraft.value)) unitDraft.value = undefined
  }
  async function apply(reset = false) {
    const next: LocationQueryRaw = { ...route.query }
    for (const key of configFilterKeys) {
      const enabled = valueFiltered() || key !== 'value'
      next[prefix() + key] = enabled && !reset ? filters.value[key]?.trim() || undefined : undefined
    }
    const view = ctx.view()
    if (view !== 'global' && view !== 'control' && !ctx.fixedUnit()) {
      if (reset) {
        if (view === 'sensitive') next.unit_id = undefined
      } else {
        next.unit_id = unitDraft.value || undefined
        const selected = ctx.units.value.find((row) => row.id === unitDraft.value)
        next.app_id = selected?.app_id || appDraft.value || undefined
        next.project_id = selected?.project_id || ctx.catalog()?.apps.find((row) => row.id === appDraft.value)?.project_id || next.project_id
      }
    }
    next[prefix() + 'page'] = undefined
    const failure = await router.replace({ query: next })
    if (reset && (!failure || isNavigationFailure(failure, NavigationFailureType.duplicated))) {
      filters.value = {}
      unitDraft.value = view === 'sensitive' ? undefined : ctx.unitId.value
      appDraft.value = ctx.choice.value?.app_id || Number(route.query.app_id) || undefined
    }
  }
  /** Query parameters of the configuration list, taken from the URL. */
  const params = computed(() => ({
    view: ctx.view(), unit_id: ctx.unitId.value,
    ...Object.fromEntries(configFilterKeys
      .filter((key) => valueFiltered() || key !== 'value')
      .map((key) => [key, ctx.list.value(key) || undefined])),
  }))
  const detailedKeys = computed<ConfigFilterKey[]>(() => {
    const view = ctx.view()
    return [
      ...visibleTextFilters.value.map((field) => field.key),
      ...(view === 'global' || view === 'control' ? ['kind' as const] : view === 'unit' ? ['kind' as const, 'category' as const] : ['category' as const]),
      ...(view === 'unit' || view === 'sensitive' ? ['state' as const] : []),
    ]
  })
  const activeAdvanced = computed(() => detailedKeys.value.filter((key) => ctx.list.value(key)).length)
  const filledAdvanced = computed(() => detailedKeys.value.filter((key) => filters.value[key]?.trim()).length)
  return { filters, unitDraft, appDraft, eligibleUnits, visibleTextFilters, changeApp, apply, params, activeAdvanced, filledAdvanced }
}
