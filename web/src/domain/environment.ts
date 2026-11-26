import type { Field } from './forms'
import type { LocationQuery, LocationQueryRaw } from 'vue-router'

import { environmentTiers } from '@/api/generated'
export const tiers = environmentTiers.map(t=>({...t}))
export const defaultERPBaseImage = 'swr.ndc302-region-1.huaweicloud.cnnc.cn/metaerp_sdk/java:8-huawei-r30-arm64'
export function platformName(value: string) {
  return ({ kubernetes: 'Kubernetes', hcs: '华为云 Stack' } as Record<string,string>)[value] || value || '—'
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
