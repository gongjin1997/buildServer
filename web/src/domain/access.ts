// Role and permission helpers shared by the role, grant and account pages. They mirror internal/access.
export type GrantScope = 'global' | 'project' | 'namespace'
export const scopeLabels: Record<GrantScope, string> = { global: '全平台', project: '项目', namespace: '命名空间' }
export const scopeOrder: GrantScope[] = ['global', 'project', 'namespace']

export interface PermissionDef {
  code: string
  label: string
  group: string
  scopes: string[]
  implies: string[]
  grantable: boolean
  admin_only?: boolean
}
export interface PermissionGroup { code: string; label: string }
export interface RoleRecord {
  id?: number
  code: string
  name: string
  scope_type: GrantScope
  permissions: string[]
  effective_permissions: string[]
  permission_count: number
  description: string
  builtin: boolean
  enabled: boolean
  grant_count?: number
  account_count?: number
}
export interface RoleCatalog {
  items: RoleRecord[]
  total: number
  permission_catalog: Record<string, PermissionDef>
  permission_groups: PermissionGroup[]
}

/** Permissions granted by `codes` in `scope`, including implied ones (access.Expand). */
export function expandPermissions(codes: Iterable<string>, scope: string, catalog: Record<string, PermissionDef>) {
  const out = new Set<string>()
  const queue = [...codes]
  while (queue.length) {
    const code = queue.shift()!
    if (code === '*') {
      queue.push(...Object.keys(catalog))
      continue
    }
    const permission = catalog[code]
    if (!permission || out.has(code) || !permission.scopes.includes(scope)) continue
    out.add(code)
    queue.push(...permission.implies)
  }
  if (out.size) {
    if (scope === 'project') out.add('project.view')
    if (scope === 'namespace') out.add('namespace.view')
  }
  for (const code of out) if (catalog[code]?.admin_only) out.delete(code)
  return out
}

/** For each permission implied by the explicit selection, the first selected permission that brings it in. */
export function impliedSources(selected: Iterable<string>, scope: string, catalog: Record<string, PermissionDef>) {
  const sources = new Map<string, string>()
  for (const code of selected) {
    for (const implied of expandPermissions([code], scope, catalog)) {
      if (implied !== code && !sources.has(implied)) sources.set(implied, code)
    }
  }
  return sources
}

/** Permissions applicable to a scope, grouped in catalog order. */
export function permissionGroups(scope: string, catalog: Record<string, PermissionDef>, groups: PermissionGroup[], include?: (p: PermissionDef) => boolean) {
  const known = groups.length ? groups : [...new Set(Object.values(catalog).map(p => p.group))].map(code => ({ code, label: code }))
  return known
    .map(group => ({
      ...group,
      permissions: Object.values(catalog).filter(p => p.group === group.code && p.scopes.includes(scope) && (!include || include(p))),
    }))
    .filter(group => group.permissions.length > 0)
}
