import { computed, ref, watch, type ComputedRef } from 'vue'
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import type { CatalogUnit, EnvironmentUnitCatalog } from '@/api/models'
import type { useListLocation } from '@/composables/useListLocation'
import type { UnitOption } from '@/composables/useEnvironmentUnits'
import {
  configFilterKeys, configLinkedFilters, configStateChoices, linkedFilterValue, type ConfigFilterKey, type SystemConfigView,
} from '@/domain/systemConfig'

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

// Filters of the configuration list, kept in the URL (system_<view>_*) so a link or a reload shows the same rows.
// The filter row holds the keyword and the status, and on the environment page's 部署单元 / 敏感配置 panels the unit;
// they apply as they change. A link from another page may add narrower conditions (配置键, 分类, …), which the list
// shows as tags.
export function useSystemConfigFilters(ctx: FilterContext) {
  const route = useRoute()
  const router = useRouter()
  const keyword = ref('')
  const state = ref('')
  const unitDraft = ref<number>()
  const appDraft = ref<number>()
  const prefix = () => 'system_' + ctx.view() + '_'
  const valueFiltered = () => ctx.view() !== 'sensitive'
  /** The unit picker writes unit_id: on the environment page's unit-scoped panels, not on a unit's own page. */
  const picksUnit = () => !ctx.fixedUnit() && (ctx.view() === 'unit' || ctx.view() === 'sensitive')
  const eligibleUnits = computed(() => !appDraft.value ? ctx.unitOptions.value
    : ctx.unitOptions.value.filter((unit) => unit.appId === appDraft.value))
  const states = computed(() => configStateChoices.filter((choice) =>
    (!choice.unit || !!ctx.unitId.value) && (!choice.global || ctx.view() === 'global')))

  /** Puts the fields back to what the URL applies. A keyword that only differs by spaces keeps them: the user is typing. */
  function sync() {
    if (keyword.value.trim() !== ctx.list.value('q')) keyword.value = ctx.list.value('q')
    state.value = ctx.list.value('state')
    unitDraft.value = ctx.unitId.value
    appDraft.value = ctx.choice.value?.app_id || Number(route.query.app_id) || undefined
  }
  watch([ctx.view, ctx.unitId, () => ctx.list.value('q'), () => ctx.list.value('state')], sync, { immediate: true })
  watch(ctx.choice, (row) => {
    if (unitDraft.value === ctx.unitId.value && row?.app_id) appDraft.value = row.app_id
  })

  function changeApp() {
    if (!eligibleUnits.value.some((unit) => unit.value === unitDraft.value)) unitDraft.value = undefined
  }
  /** Writes the fields to the URL. `reset` clears the keyword, the status and the linked conditions; the unit stays. */
  async function apply(reset = false) {
    const q = reset ? '' : keyword.value.trim()
    const nextState = reset ? '' : state.value
    const unit = picksUnit() ? unitDraft.value : ctx.unitId.value
    const linked = configLinkedFilters.some(({ key }) => ctx.list.value(key))
    if (q === ctx.list.value('q') && nextState === ctx.list.value('state') && unit === ctx.unitId.value && !(reset && linked)) return
    const next: LocationQueryRaw = { ...route.query, [prefix() + 'q']: q || undefined, [prefix() + 'state']: nextState || undefined }
    if (reset) for (const { key } of configLinkedFilters) next[prefix() + key] = undefined
    if (picksUnit()) {
      next.unit_id = unit ? String(unit) : undefined
      const selected = ctx.units.value.find((row) => row.id === unit)
      next.app_id = selected?.app_id || appDraft.value || undefined
      next.project_id = selected?.project_id || ctx.catalog()?.apps.find((row) => row.id === appDraft.value)?.project_id || next.project_id
    }
    next[prefix() + 'page'] = undefined
    const failure = await router.replace({ query: next })
    // The user chose to keep unsaved edits: the fields show what still applies.
    if (failure && !isNavigationFailure(failure, NavigationFailureType.duplicated)) sync()
  }
  /** Removes one linked condition. */
  const drop = (key: ConfigFilterKey) => ctx.list.filter({ [key]: undefined })
  /** Query parameters of the configuration list, taken from the URL. */
  const params = computed(() => ({
    view: ctx.view(), unit_id: ctx.unitId.value,
    ...Object.fromEntries(configFilterKeys
      .filter((key) => valueFiltered() || key !== 'value')
      .map((key) => [key, ctx.list.value(key) || undefined])),
  }))
  const linked = computed(() => configLinkedFilters
    .filter(({ key }) => (valueFiltered() || key !== 'value') && ctx.list.value(key))
    .map(({ key, label }) => ({ key, label, value: linkedFilterValue(key, ctx.list.value(key)) })))
  return { keyword, state, unitDraft, appDraft, eligibleUnits, states, linked, changeApp, apply, drop, params }
}
