import type { Field } from './forms'
import type { LocationQuery, LocationQueryRaw } from 'vue-router'

import { environmentTiers } from '@/api/generated'
export const tiers = environmentTiers.map(t=>({...t}))
export const defaultERPBaseImage = 'swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp_sdk/java:8-huawei-r30-arm64'
export function platformName(value: string) {
  return ({ kubernetes: 'Kubernetes', hcs: '华为云 Stack' } as Record<string,string>)[value] || value || '—'
}
export const configDeliveryProfiles = [
  { label: 'SWR 原生 Spring Secret（默认）', shortLabel: 'Spring Secret', value: 'swr-spring-secret' },
  { label: '中核 CCE 共享配置包（application-iac）', shortLabel: 'CCE 共享配置', value: 'cce-cnnc-shared' },
  { label: 'XAC V2 J2C 加密制品（支持 SM4 / AES）', shortLabel: 'XAC J2C 加密', value: 'xac-v2-j2c' },
]
export function configDeliveryProfileLabel(value?: string) {
  return configDeliveryProfiles.find((item) => item.value === value)?.label || (value ? value : 'SWR 原生 Spring Secret（默认）')
}
export function configDeliveryProfileShortLabel(value?: string) {
  return configDeliveryProfiles.find((item) => item.value === value)?.shortLabel || (value ? value : 'Spring Secret')
}
export function lifecycleModeLabel(value?: string) {
  return ({
    managed: '平台全托管',
    'xac-managed': 'XAC 全托管',
    image_only: '仅镜像纳管',
    takeover: '存量接管',
  } as Record<string, string>)[value || ''] || value || '—'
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
    help: '控制 K8s 配置渲染形态：原生 Spring Secret、中核共享配置包或 XAC V2 J2C 加密制品。',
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
  { key: 'slice', label: '环境切片（slice）', help: '例如 cnnc-pro、uat15 等多切片标识' },
  { key: 'docker_env', label: '容器运行环境（docker_env）', help: '例如 CCE、CAE' },
]
export const descriptionField: Field = { key: 'description', label: '说明', wide: true }

const legacyPanels: Record<string, [string, string?]> = {
  '/configs': ['system', 'sets'],
  '/resources': ['resources', 'catalog'],
  '/parameters': ['system', 'global'],
  '/namespaces': ['resources', 'namespaces'],
  '/certificates': ['system', 'certificates'],
}
const legacyEnvironmentTabs: Record<string, [string, string?]> = {
  request: ['resources', 'request'],
  application: ['resources', 'namespaces'],
  releases: ['application-resources', 'releases'],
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
    let destination = legacyEnvironmentTabs[String(query.tab)]
    if (query.tab === 'resources' && query.panel === 'bindings') destination = ['bindings']
    if (query.tab === 'system' && query.panel === 'releases') destination = ['application-resources', 'releases']
    if (query.tab === 'config') {
      const panel = typeof query.panel === 'string' && ['directory', 'sets', 'sources'].includes(query.panel)
        ? query.panel : 'global'
      destination = ['system', panel]
    }
    if (destination) {
      const { tab, panel, ...filters } = query
      const structureFilter = query.tab === 'config' && panel === 'parameters' ? { system_global_category: 'structure' } : {}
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
