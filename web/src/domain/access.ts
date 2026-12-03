// Role and permission helpers shared by the role, grant and account pages. They mirror internal/access.
/** Where a grant applies. Namespace roles can be granted on an environment, covering all of its namespaces. */
export type GrantScope = 'global' | 'project' | 'environment' | 'namespace'
/** The scope a role is defined for. */
export type RoleScope = 'global' | 'project' | 'namespace'
export const scopeLabels: Record<GrantScope, string> = { global: '全平台', project: '项目', environment: '环境', namespace: '命名空间' }
export const scopeOrder: RoleScope[] = ['global', 'project', 'namespace']
/** How a role of each scope is granted. */
export const roleScopeLabels: Record<RoleScope, string> = { global: '全平台', project: '按项目', namespace: '按环境或命名空间' }

/** Business lines used to group roles: who builds, who releases, and production grants made separately. */
export type RoleLine = 'global' | 'build' | 'release' | 'production'
export const roleLines: { key: RoleLine; title: string; hint: string }[] = [
  { key: 'global', title: '全局', hint: '全平台生效' },
  { key: 'build', title: '构建', hint: '按项目授权' },
  { key: 'release', title: '发布', hint: '按环境授权' },
  { key: 'production', title: '生产', hint: '单独授权，只在生产环境生效' },
]
export function roleLine(role: { scope_type: string; production_only?: boolean; permissions?: string[] }): RoleLine {
  if (role.production_only || role.permissions?.some(code => code.startsWith('production.'))) return 'production'
  if (role.scope_type === 'project') return 'build'
  if (role.scope_type === 'namespace') return 'release'
  return 'global'
}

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
  scope_type: RoleScope
  permissions: string[]
  effective_permissions: string[]
  permission_count: number
  description: string
  builtin: boolean
  enabled: boolean
  grant_count?: number
  account_count?: number
  production_only?: boolean
  retired?: boolean
  capabilities?: string[]
  /** Permissions an older custom role names that only the platform administrator holds. */
  ignored_permissions?: string[]
}

/** A role offered by the grant form, with the scope types it can be granted on. */
export interface GrantRoleOption {
  code: string
  name: string
  description: string
  scope_type: RoleScope
  scopes: GrantScope[]
  builtin: boolean
  production_only: boolean
  permissions: string[]
  capabilities: string[]
  /** The role releases, rolls back, operates or approves: such a grant can be limited to some applications. */
  app_scoped?: boolean
  /** What an application-limited grant of this role leaves out. */
  limited_dropped?: string[]
}
export interface GrantTarget {
  id: number
  name: string
  tier?: string
  production?: boolean
  namespace_count?: number
  cluster_name?: string
  environment_name?: string
  environment_id?: number
}
export interface GrantApp { id: number; name: string; display_name?: string; project_id: number; project_name: string }
export interface GrantCandidates {
  accounts: { id: number; username: string; display_name?: string }[]
  roles: GrantRoleOption[]
  targets: Record<'project' | 'environment' | 'namespace', GrantTarget[]>
  apps?: GrantApp[]
}
/** Limits of an environment or namespace grant: some namespaces, and for releasing and approving some applications or projects. */
export interface GrantLimits { namespace_ids?: number[]; project_ids?: number[]; app_ids?: number[] }
/** Whether a role can still be granted. The administrator identity is maintained on the account. */
export const grantableRole = (role: RoleRecord) => role.enabled && !role.retired && role.code !== 'platform_admin'

/**
 * How the grant form asks where a role applies: nowhere (the whole platform), on projects, on environments or
 * namespaces, or only on production environments or namespaces. Roles of one kind share their targets.
 */
export type GrantKind = 'global' | 'project' | 'release' | 'production'
export const grantKinds: { key: GrantKind; title: string }[] = [
  { key: 'global', title: '全局角色' },
  { key: 'project', title: '按项目授权' },
  { key: 'release', title: '按环境或命名空间授权' },
  { key: 'production', title: '生产授权' },
]
export function grantKind(role: { scope_type: string; production_only?: boolean }): GrantKind {
  if (role.scope_type === 'global') return 'global'
  if (role.scope_type === 'project') return 'project'
  return role.production_only ? 'production' : 'release'
}
/** Field names of a grant edit (BindingChange.field). */
export const grantChangeLabels: Record<string, string> = { role: '角色', scope: '授权范围', limits: '限定范围', expires_at: '有效期', note: '说明' }

/** "环境 · SIT15（2 个命名空间）", "命名空间 · cce-a / apps（SIT15）", "项目 · 结算" or "全平台". */
export function grantScopeText(grant: { scope_type: string; scope_name?: string; scope_id?: number; cluster_name?: string; environment_name?: string; namespace_count?: number }) {
  if (grant.scope_type === 'global') return scopeLabels.global
  const name = grant.scope_name || '#' + grant.scope_id
  if (grant.scope_type === 'environment') return `环境 · ${name}（${grant.namespace_count ?? 0} 个命名空间）`
  if (grant.scope_type === 'namespace') {
    const path = grant.cluster_name ? `${grant.cluster_name} / ${name}` : name
    return `命名空间 · ${path}${grant.environment_name ? `（${grant.environment_name}）` : ''}`
  }
  return `${scopeLabels[grant.scope_type as GrantScope] ?? grant.scope_type} · ${name}`
}

/** The expiry a renewal by `days` gives: counted from the current expiry, or from now once expired. */
export function renewedExpiry(current: string | null | undefined, days: number, now = Date.now()) {
  const base = Math.max(now, current ? new Date(current).getTime() : now)
  return new Date(base + days * 86400000)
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
