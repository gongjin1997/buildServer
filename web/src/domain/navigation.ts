import type iconSet from './icons.json'
export type MenuIconName = keyof typeof iconSet.icons

export interface NavItem {
  path: string
  title: string
  permission: string[]
  icon: MenuIconName
  deployment?: boolean
  globalOnly?: boolean
  globalPermissions?: string[]
}
// These routes remain permission-checked even when opened from a contextual action.
export const environmentTools: NavItem[] = [
  { path: '/resources', title: '资源管理', permission: ['resource.view'], icon: 'database' },
  {
    path: '/configs',
    title: '应用配置',
    permission: ['config.manage', 'environment.config', 'namespace.view', 'service.config'],
    icon: 'files',
  },
  {
    path: '/parameters',
    title: '结构参数',
    permission: ['config.manage', 'environment.config', 'namespace.view', 'project.view'],
    icon: 'sliders-horizontal',
  },
  { path: '/presets', title: '环境预置', permission: ['config.manage', 'environment.config'], icon: 'files' },
  { path: '/certificates', title: '证书', permission: ['certificate.view'], icon: 'file-key' },
  // /clusters 只保留给旧链接重定向（→ /connections?tab=clusters）与面包屑映射，集群维护在基础设施连接页。
  { path: '/clusters', title: '集群', permission: ['cluster.manage'], icon: 'network' },
  { path: '/namespaces', title: '命名空间', permission: ['namespace.view'], icon: 'folder' },
]
export const environmentEntry: NavItem = {
  path: '/environments',
  title: '环境管理',
  icon: 'layers',
  permission: ['environment.config', 'config.manage', 'project.view', 'project.manage', 'app.view',
    'namespace.view', 'resource.view', 'resource.manage', 'service.create', 'service.config', 'certificate.view', 'certificate.manage'],
}
const workbench: NavItem = { path: '/workbench', title: '工作台', permission: [], icon: 'boxes' }
const inbox: NavItem = {
  path: '/inbox',
  title: '待办中心',
  permission: ['deploy.view'],
  icon: 'inbox',
  deployment: true,
}
const projects: NavItem = { path: '/projects', title: '项目', permission: ['project.view'], icon: 'folder' }
const apps: NavItem = { path: '/apps', title: '应用', permission: ['app.view'], icon: 'boxes' }
const products: NavItem = { path: '/products', title: '应用管理', permission: ['project.view', 'app.view'], icon: 'folder-tree' }
const services: NavItem = {
  path: '/services',
  title: '部署单元',
  permission: ['namespace.view', 'app.view'],
  icon: 'server',
}
const build: NavItem = { path: '/build', title: '构建镜像', permission: ['build.run'], icon: 'package' }
const jobs: NavItem = { path: '/jobs', title: '构建记录', permission: ['job.view'], icon: 'history' }
const releases: NavItem = {
  path: '/releases',
  title: '发布中心',
  permission: ['deploy.view', 'service.deploy'],
  icon: 'rocket',
  deployment: true,
}
const users: NavItem = { path: '/users', title: '账号', permission: ['user.manage'], icon: 'user', globalOnly: true }
const roles: NavItem = {
  path: '/roles',
  title: '角色',
  permission: ['role.manage', 'user.manage'],
  icon: 'users',
  globalOnly: true,
}
const bindings: NavItem = {
  path: '/bindings',
  title: '授权',
  permission: ['user.manage', 'role.manage', 'project.member.manage', 'namespace.member.manage'],
  icon: 'key-round',
}
const audit: NavItem = { path: '/audit', title: '操作审计', permission: ['audit.view'], icon: 'scroll-text', globalOnly: true }
const recycle: NavItem = {
  path: '/recycle', title: '回收站', icon: 'history',
  permission: ['app.manage', 'service.delete', 'resource.manage', 'config.manage', 'environment.config', 'service.config'],
  globalPermissions: ['project.manage', 'cluster.manage', 'settings.manage', 'certificate.manage', 'user.manage', 'role.manage'],
}
const settings: NavItem = {
  path: '/settings',
  title: '参数设置',
  permission: ['settings.manage'],
  icon: 'settings',
  globalOnly: true,
}
const connections: NavItem = {
  path: '/connections', title: '基础设施', permission: ['cluster.manage', 'settings.manage'], icon: 'network', globalOnly: true,
}
const templates: NavItem = {
  path: '/templates', title: '配置模板', permission: ['config.manage', 'environment.config'], icon: 'files',
}

interface MenuSection {
  title: string
  pages: NavItem[]
}
interface MenuFamily extends MenuSection {
  icon: MenuIconName
  sections?: MenuSection[]
}
function item(page: NavItem): MenuFamily {
  return { title: page.title, icon: page.icon, pages: [page] }
}
const settingsSections: MenuSection[] = [
  { title: settings.title, pages: [settings] },
  { title: '访问控制', pages: [users, roles, bindings] },
  { title: audit.title, pages: [audit] },
  { title: recycle.title, pages: [recycle] },
]
export const groups: { title: string; children: MenuFamily[] }[] = [
  { title: '工作空间', children: [item(workbench), item(inbox)] },
  {
    title: '构建与发布',
    children: [{ title: '镜像构建', icon: 'package', pages: [build, jobs] }, item(releases)],
  },
  { title: '应用与环境', children: [item(products), item(environmentEntry), item(services)] },
  {
    title: '平台管理',
    children: [
      item(connections),
      item(templates),
      { title: '系统设置', icon: 'settings', pages: settingsSections.flatMap((section) => section.pages), sections: settingsSections },
    ],
  },
]
export const entries = groups.flatMap((group) => group.children.flatMap((family) => family.pages))
export const routedEntries = [...entries, projects,apps,...environmentTools]
const managementPages = new Set([
  environmentEntry, ...environmentTools, connections, templates, ...settingsSections.flatMap(section => section.pages),
].map(page => page.path))
const serviceConfigurationTabs = new Set([
  'config', 'workload', 'resources', 'spec', 'manifest', 'bindings', 'config-artifact', 'effective',
  'revisions', 'live-config', 'live-drift',
])

export function requiresPlatformAdmin(path: string, query: Record<string, unknown> = {}) {
  const normalized = path.toLowerCase().replace(/\/+$/, '')
  const base = '/' + normalized.split('/')[1]
  const tab = String(query.tab ?? '')
  if (managementPages.has(base)) return true
  if (base === '/apps') return /\/(new|edit)$/.test(normalized) || !!query.edit || ['config-artifacts', 'resources'].includes(tab)
  if (base === '/projects') return !!query.edit_orgs || tab === 'resources'
  if (base === '/services') {
    return normalized.endsWith('/takeover') || serviceConfigurationTabs.has(tab) ||
      (tab === 'release' && query.sub === 'revisions') || (tab === 'runtime' && ['live', 'drift'].includes(String(query.sub)))
  }
  return false
}
export function canOpenPage(page: NavItem, session: {
  can: (...permissions: string[]) => boolean
  global: (permission: string) => boolean
  user: { deploy_enabled: boolean; platform_admin?: boolean } | null
}) {
  return (!requiresPlatformAdmin(page.path) || session.user?.platform_admin === true) && (!page.deployment || !!session.user?.deploy_enabled) && (!page.permission.length ||
    !!page.globalPermissions?.some(session.global) ||
    (page.globalOnly ? page.permission.some(session.global) : session.can(...page.permission)))
}
export function visibleMenu(allowed: (page: NavItem) => boolean) {
  return groups
    .map((group) => ({
      title: group.title,
      children: group.children
        .map((family) => {
          const pages = family.pages.filter(allowed)
          const sections = family.sections
            ?.map((section) => ({ ...section, pages: section.pages.filter((page) => pages.includes(page)) }))
            .filter((section) => section.pages.length > 0)
          return { ...family, pages, sections }
        })
        .filter((family) => family.pages.length > 0),
    }))
    .filter((group) => group.children.length > 0)
}
export function safeNext(value: unknown, fallback = '/environments'): string {
  if (
    typeof value !== 'string' ||
    !value.startsWith('/') ||
    value.startsWith('//') ||
    /[\\\u0000-\u001f]/.test(value) ||
    value.startsWith('/login')
  )
    return fallback
  return value
}
export const legacy: Record<string, string> = {
  '/dashboard': '/workbench',
  '/deploy': '/releases',
  '/resources/projects': '/projects',
  '/resources/services': '/services',
  '/resources/clusters': '/clusters',
  '/resources/namespaces': '/namespaces',
  '/resources/bindings': '/bindings',
  '/platform/kubernetes': '/clusters',
  '/platform/registries': '/registries',
  '/platform/access/users': '/users',
  '/platform/access/roles': '/roles',
  '/platform/access/bindings': '/bindings',
  '/platform/audit': '/audit',
  '/platform/recycle': '/recycle',
  '/platform/settings': '/settings',
  '/platform/connections': '/connections',
  '/platform/templates': '/templates',
  '/admin/users': '/users',
  '/admin/roles': '/roles',
  '/admin/audit': '/audit',
  '/config': '/configs',
}

export function platformRedirect(path: string, query: import('vue-router').LocationQuery) {
  const { tab, ...context } = query
  if (path === '/settings' && (tab === 'clusters' || tab === 'registry') || path === '/clusters' || path === '/registries') {
    return { path: '/connections', query: { ...context, tab: path === '/clusters' || tab === 'clusters' ? 'clusters' : 'registry' } }
  }
  if (path === '/settings' && (tab === 'presets' || tab === 'workload-templates') || path === '/presets' || path === '/workload-templates') {
    return { path: '/templates', query: { ...context, tab: path === '/workload-templates' || tab === 'workload-templates' ? 'workload-templates' : 'presets' } }
  }
}
