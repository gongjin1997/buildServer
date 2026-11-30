import type { Field } from './forms'
import type { LocationQuery, LocationQueryRaw } from 'vue-router'

import { environmentTiers } from '@/api/generated'
export const tiers = environmentTiers.map(t=>({...t}))
export const defaultERPBaseImage = 'swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp_sdk/java:8-huawei-r30-arm64'
export function platformName(value: string) {
  return ({ kubernetes: 'Kubernetes', hcs: '华为云 Stack' } as Record<string,string>)[value] || value || '—'
}
// XAC's J2C envelope is not implemented, so there is no J2C option (DESIGN §10.8).
export const configDeliveryProfiles = [
  { label: 'SWR 原生 Spring Secret（默认）', shortLabel: 'Spring Secret', value: 'swr-spring-secret' },
  { label: '中核 CCE 共享配置包（不挂载 log4j2，ADS_GRAY=pro）', shortLabel: 'CCE 共享配置', value: 'cce-cnnc-shared' },
]
export function configDeliveryProfileLabel(value?: string) {
  return configDeliveryProfiles.find((item) => item.value === value)?.label || (value ? value : 'SWR 原生 Spring Secret（默认）')
}
export function configDeliveryProfileShortLabel(value?: string) {
  return configDeliveryProfiles.find((item) => item.value === value)?.shortLabel || (value ? value : 'Spring Secret')
}
export function lifecycleModeLabel(value?: string) {
  return ({
    managed: '平台托管',
    image_only: '仅镜像纳管',
    inventory: '仅登记（CAE）',
    draft: '待在线核验（来自快照）',
  } as Record<string, string>)[value || ''] || value || '—'
}
// A unit's lifecycle: draft (snapshot, not verified) → image-only (image releases) → managed (all objects);
// CAE units are inventory only.
export const unitLifecycles: Record<string, { label: string; type: 'primary' | 'info' | 'warning' | 'success' }> = {
  managed: { label: '托管', type: 'primary' },
  image_only: { label: '纳管', type: 'info' },
  inventory: { label: 'CAE 台账', type: 'info' },
  draft: { label: '待核验', type: 'warning' },
}
export function unitLifecycle(value?: string) {
  return unitLifecycles[value || ''] || { label: value || '—', type: 'info' as const }
}
export const environmentFields: Field[] = [
  { key: 'name', label: '环境名称', required: true },
  { key: 'tier', label: '环境级别', type: 'select', options: tiers },
  {
    key: 'platform',
    label: '运行平台',
    type: 'select',
    options: [
      { label: 'Kubernetes', value: 'kubernetes' },
      { label: '华为云 Stack', value: 'hcs' },
    ],
  },
  { key: 'region', label: '区域' },
]
export const environmentExtendedFields: Field[] = [
  {
    key: 'config_delivery_profile',
    label: '配置交付模式',
    type: 'select',
    options: configDeliveryProfiles,
    help: '控制配置制品渲染成 Kubernetes 对象的形态；服务可单独覆盖。',
  },
  {
    key: 'arch',
    label: 'CPU 架构',
    type: 'select',
    options: [
      { label: 'ARM64', value: 'arm64' },
      { label: 'AMD64', value: 'amd64' },
    ],
  },
  { key: 'slice', label: '环境切片（slice_id）', help: 'XAC 切片编号，现网为 000；新建时留空即为 000。' },
  { key: 'docker_env', label: '运行环境标识（docker_env）', help: '例如 cnnc_sit1501、cnnc_ua02；留空时使用环境级别。' },
]
export const descriptionField: Field = { key: 'description', label: '说明', wide: true }

const legacyPanels: Record<string, [string, string?]> = {
  '/configs': ['tools', 'sets'],
  '/resources': ['infra', 'resources'],
  '/parameters': ['config', 'global'],
  '/namespaces': ['infra', 'namespaces'],
  '/certificates': ['infra', 'certificates'],
}
// The environment page follows the delivery main line (overview → infra → units → config → release).
// Links written for the earlier step layout are rewritten here, before the page loads.
const legacyEnvironmentLocations: Record<string, [string, string?]> = {
  'resources/request': ['infra', 'request'], 'resources/catalog': ['infra', 'resources'], 'resources/slots': ['infra', 'registry'],
  'resources/namespaces': ['infra', 'namespaces'], 'resources/bindings': ['units', 'units'], resources: ['infra'],
  'bindings/applications': ['units', 'units'], bindings: ['units', 'units'],
  'system/global': ['config', 'global'], 'system/control': ['config', 'control'], 'system/unit': ['config', 'unit'],
  'system/sensitive': ['config', 'sensitive'], 'system/certificates': ['infra', 'certificates'], 'system/directory': ['config', 'directory'],
  'system/governance': ['config', 'governance'], 'system/sets': ['tools', 'sets'], 'system/sources': ['tools', 'sources'],
  'system/cce-baseline': ['tools', 'cce-baseline'], 'system/releases': ['release', 'releases'], system: ['config'],
  'application-resources/preparations': ['infra', 'preparations'], 'application-resources/manifests': ['units', 'units'], 'units/manifests': ['units', 'units'],
  'application-resources/templates': ['units', 'templates'], 'application-resources/releases': ['release', 'releases'],
  'application-resources': ['units'],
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
