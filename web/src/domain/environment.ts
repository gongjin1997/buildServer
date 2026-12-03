import type { Field } from './forms'
import type { LocationQuery, LocationQueryRaw } from 'vue-router'

import { environmentTiers } from '@/api/generated'
export const tiers = environmentTiers.map(t=>({...t}))
export const defaultERPBaseImage = 'swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp_sdk/java:8-huawei-r30-arm64'
export function platformName(value: string) {
  return ({ cce: 'CCE', kubernetes: 'CCE', hcs: 'CCE' } as Record<string,string>)[value] || value || '—'
}
export const configDeliveryLabel = 'CCE 共享配置包'
export function lifecycleModeLabel(value?: string) {
  return ({
    managed: '平台托管',
    image_only: '仅镜像纳管',
    draft: '待在线核验',
  } as Record<string, string>)[value || ''] || value || '—'
}
export const unitLifecycles: Record<string, { label: string; type: 'primary' | 'info' | 'warning' | 'success' }> = {
  managed: { label: '托管', type: 'primary' },
  image_only: { label: '纳管', type: 'info' },
  draft: { label: '待核验', type: 'warning' },
}
export function unitLifecycle(value?: string) {
  return unitLifecycles[value || ''] || { label: value || '—', type: 'info' as const }
}
export const environmentFields: Field[] = [
  { key: 'name', label: '环境名称', required: true },
  { key: 'tier', label: '环境级别', type: 'select', options: tiers },
  { key: 'region', label: '区域' },
]
export function editableEnvironmentFields(allowProduction: boolean) {
  return allowProduction ? environmentFields : environmentFields.map(field =>
    field.key === 'tier' ? { ...field, options: field.options?.filter(option => option.value !== 'prod') } : field)
}
export const environmentExtendedFields: Field[] = [
  {
    key: 'arch',
    label: 'CPU 架构',
    type: 'select',
    options: [
      { label: 'ARM64', value: 'arm64' },
      { label: 'AMD64', value: 'amd64' },
    ],
  },
  { key: 'slice', label: '环境切片（slice_id）', help: '切片编号，现网为 000；新建时留空即为 000。' },
  { key: 'docker_env', label: '运行环境标识（docker_env）', help: '例如 cnnc_sit1501、cnnc_ua02；留空时使用环境级别。' },
]
export const descriptionField: Field = { key: 'description', label: '说明', wide: true }

const legacyPanels: Record<string, [string, string?]> = {
  '/configs': ['tools', 'sets'],
  '/resources': ['infra', 'resources'],
  '/parameters': ['config', 'global'],
  '/namespaces': ['infra', 'namespaces'],
  '/certificates': ['config', 'certificates'],
}
// The environment page follows the delivery main line (overview → infra → units → config → release).
// Links written for the earlier step layout are rewritten here, before the page loads.
const legacyEnvironmentLocations: Record<string, [string, string?]> = {
  'resources/request': ['infra', 'request'], 'resources/catalog': ['infra', 'resources'], 'infra/baseline': ['infra', 'resources'], 'resources/slots': ['infra', 'resources'], 'infra/registry': ['infra', 'resources'],
  'resources/namespaces': ['infra', 'namespaces'], 'resources/bindings': ['units', 'units'], resources: ['infra'],
  'bindings/applications': ['units', 'units'], bindings: ['units', 'units'],
  'system/global': ['config', 'global'], 'system/control': ['config', 'global'], 'system/unit': ['config', 'unit'],
  'system/sensitive': ['config', 'sensitive'], 'system/certificates': ['config', 'certificates'], 'system/directory': ['config', 'directory'],
  'system/governance': ['tools', 'governance'], 'system/sets': ['tools', 'sets'], 'system/sources': ['tools', 'sources'],
  'system/cce-baseline': ['tools', 'cce-baseline'], 'system/releases': ['release', 'releases'], system: ['config'],
  'application-resources/preparations': ['infra', 'preparations'], 'application-resources/manifests': ['units', 'units'], 'units/manifests': ['units', 'units'],
  'application-resources/templates': ['units', 'templates'], 'application-resources/releases': ['release', 'releases'],
  'application-resources': ['units'],
  'config/inputs': ['tools','inputs'], 'config/governance': ['tools','governance'],
  'infra/certificates': ['config','certificates'],
  // 架构字段 (application-level architecture keys) gave way to the reference platform's per-unit 部署架构 on the 资源绑定 page.
  'units/architecture': ['units', 'units'],
  // Even older single-page tabs.
  request: ['infra', 'request'], application: ['infra', 'namespaces'], releases: ['release', 'releases'],
  'config/sets': ['tools', 'sets'], 'config/sources': ['tools', 'sources'], 'config/parameters': ['config', 'global'],
}
const environmentNumber = (value: unknown): value is string => typeof value === 'string' && /^[1-9]\d*$/.test(value)

export function environmentRedirect(path: string, query: LocationQuery) {
  const configSet = /^\/configs\/(new|[1-9]\d*)$/.exec(path)?.[1]
  if (configSet && environmentNumber(query.environment_id)) {
    const { environment_id, ...filters } = query
    return { path: '/environments/' + environment_id + '/config-sets/' + configSet, query: filters }
  }
  if (/^\/environments(?:\/\d+)?$/.test(path)) {
    const environmentId = path.split('/')[2]
    if (environmentId && query.tab === 'bindings' && (query.mode === 'create' || query.mode === 'import')) {
      const { tab, panel, mode, unit_id, ...context } = query
      return { path: mode === 'create' ? '/services/new' : '/services/import',
        query: { ...context, environment_id: environmentId, from: 'bindings' } }
    }
    // Object previews moved onto each unit's page.
    if (environmentId && ['units/manifests', 'application-resources/manifests'].includes(`${query.tab}/${query.panel}`) && environmentNumber(query.unit_id)) {
      return { path: '/environments/' + environmentId + '/services/' + query.unit_id, query: { tab: 'workload', sub: 'manifest' } }
    }
    // 公共默认值 are platform-wide (2026-12-03): the environment page no longer lists them, old links open 配置模板.
    if (['tools/common', 'config/common'].includes(`${query.tab}/${query.panel}`)) return { path: '/templates', query: { tab: 'common-defaults' } }
    if (['config/control','system/control'].includes(`${query.tab}/${query.panel}`)) {
      // Configuration has no lock any more (2026-12-03): the old 控制配置 links open the global list.
      const next: LocationQueryRaw = { ...query, tab: 'config', panel: 'global' }
      for (const key of Object.keys(query).filter(k => k.startsWith('system_control_'))) {
        next[key.replace('system_control_', 'system_global_')] = query[key]
        delete next[key]
      }
      return { path, query: next }
    }
    if (['config/directory', 'system/directory'].includes(`${query.tab}/${query.panel}`)) {
      const { tab, panel, catalog_category, catalog_q, ...rest } = query
      if (catalog_category === 'architecture') return { path, query: { ...rest, tab: 'units', panel: 'units' } }
      if (catalog_category === 'request') return { path, query: { ...rest, tab: 'infra', panel: 'request', catalog_q } }
      return { path, query: { ...rest, tab: 'config', panel: 'global', scope_view: 'all', system_global_q: catalog_q } }
    }
    const destination = legacyEnvironmentLocations[`${query.tab}/${query.panel}`] || legacyEnvironmentLocations[String(query.tab)]
    if (destination) {
      const { tab, panel, ...filters } = query
      const structureFilter = tab === 'config' && panel === 'parameters' ? { system_global_category: 'structure' } : {}
      return { path, query: { ...filters, ...structureFilter, tab: destination[0], ...(destination[1] && { panel: destination[1] }) } }
    }
  }
  const destination = legacyPanels[path]
  if (!destination) return
  const environment = query.environment_id || (query.scope_type === 'environment' && query.scope_id)
  if (environmentNumber(environment)) {
    const next: LocationQueryRaw = { ...query, tab: destination[0], panel: destination[1] }
    delete next.environment_id
    if (path === '/parameters') {
      delete next.scope_type
      delete next.scope_id
      next.system_global_category = 'structure'
    }
    return { path: '/environments/' + environment, query: next }
  }
  if (path === '/certificates') return
  const object =
    (query.scope_type === 'platform' && path !== '/parameters') ||
    (['project', 'namespace', 'service'].includes(String(query.scope_type)) && Number(query.scope_id) > 0)
  const relation = ['project_id', 'app_id', 'service_id', 'namespace_id'].some((key) => Number(query[key]) > 0)
  if (!object && !relation) {
    const next: LocationQueryRaw = { ...query, tab: destination[0], panel: destination[1] }
    delete next.environment_id
    delete next.scope_type
    delete next.scope_id
    if (path === '/parameters') next.system_global_category = 'structure'
    return { path: '/environments', query: next }
  }
}

/** The ERP base image fields of an environment draft (create or edit). */
export interface ERPBaseDraft {
  id?: number
  tier?: string
  erp_base_image?: string
  erp_base_registry_id?: number | null
  erp_base_registry_version?: number | null
}
