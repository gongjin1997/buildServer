import { expect, it } from 'vitest'
import { environmentRedirect } from '../src/domain/environment'
import { canOpenPage, entries, environmentTools, platformRedirect, requiresPlatformAdmin, routedEntries, visibleMenu } from '../src/domain/navigation'
import { environmentOwnsScope, type WorkspaceContext } from '../src/composables/useWorkspace'

it('环境仅有一个主导航入口，公共工具保留各自的路由权限', () => {
  expect(entries.filter((e) => e.title === '环境管理').map((e) => e.path)).toEqual(['/environments'])
  for (const tool of environmentTools) {
    expect(entries).not.toContain(tool)
    expect(routedEntries).toContain(tool)
    expect(tool.permission.length).toBeGreaterThan(0)
  }
})
it('旧配置链接带入环境和筛选条件，无环境时先进入环境列表', () => {
  expect(environmentRedirect('/configs', { environment_id: '9', level: 'service' })).toEqual({
    path: '/environments/9',
    query: { tab: 'tools', panel: 'sets', level: 'service' },
  })
  expect(environmentRedirect('/configs/3', { environment_id: '9' })).toEqual({
    path: '/environments/9/config-sets/3', query: {},
  })
  expect(environmentRedirect('/parameters', { scope_type: 'environment', scope_id: '12' })).toEqual({
    path: '/environments/12',
    query: { tab: 'config', panel: 'global', system_global_category: 'structure' },
  })
  expect(environmentRedirect('/resources', { type: 'endpoint' })).toEqual({
    path: '/environments',
    query: { type: 'endpoint', tab: 'infra', panel: 'resources' },
  })
  expect(environmentRedirect('/parameters', { scope_type: 'platform' })).toEqual({
    path: '/environments',
    query: { tab: 'config', panel: 'global', system_global_category: 'structure' },
  })
  expect(environmentRedirect('/resources', { scope_type: 'platform' })).toBeUndefined()
  expect(environmentRedirect('/configs', { scope_type: 'project', scope_id: '4' })).toBeUndefined()
  expect(environmentRedirect('/environments/1', { tab: 'application' })).toEqual({
    path: '/environments/1',
    query: { tab: 'infra', panel: 'namespaces' },
  })
  expect(environmentRedirect('/environments/1', { tab: 'config', panel: 'global' })).toBeUndefined()
  // 公共默认值 are platform-wide: old environment links open 配置模板.
  for (const [tab, panel] of [['tools', 'common'], ['config', 'common']]) {
    expect(environmentRedirect('/environments/1', { tab, panel })).toEqual({ path: '/templates', query: { tab: 'common-defaults' } })
  }
  expect(environmentRedirect('/environments/1', { tab: 'system', panel: 'releases', unit_id: '5' })).toEqual({
    path: '/environments/1', query: { tab: 'release', panel: 'releases', unit_id: '5' },
  })
})
it('旧纳管和新增入口固定已选环境，下线的环境预置与集群入口改到对应页面', () => {
  for (const [path, mode] of [['/services/new', 'create'], ['/services/import', 'import']]) {
    expect(environmentRedirect(path!, { environment_id: '9', project_id: '4' })).toBeUndefined()
    expect(environmentRedirect('/environments/9', { tab: 'bindings', mode, project_id: '4', namespace_id: '1' })).toEqual({
      path, query: { from: 'bindings', environment_id: '9', project_id: '4', namespace_id: '1' },
    })
    expect(environmentRedirect(path!, { project_id: '4' })).toBeUndefined()
  }
  expect(environmentRedirect('/environments/9', { tab: 'resources', panel: 'bindings', app_id: '4' })).toEqual({
    path: '/environments/9', query: { tab: 'units', panel: 'units', app_id: '4' },
  })
  expect(platformRedirect('/presets', { q: 'Kubernetes' })).toEqual({
    path: '/templates', query: { tab: 'workload-templates', q: 'Kubernetes' },
  })
  expect(platformRedirect('/settings', { tab: 'presets' })).toEqual({
    path: '/templates', query: { tab: 'workload-templates' },
  })
  expect(platformRedirect('/clusters', { create: '1' })).toEqual({
    path: '/connections', query: { tab: 'clusters', create: '1' },
  })
  expect(platformRedirect('/settings', { tab: 'clusters', return_environment: '9', project_id: '4' })).toEqual({
    path: '/connections', query: { tab: 'clusters', return_environment: '9', project_id: '4' },
  })
  expect(platformRedirect('/settings', { tab: 'workload-templates' })).toEqual({
    path: '/templates', query: { tab: 'workload-templates' },
  })
})
it('仅本环境及其命名空间、服务可作为环境内的写入目标', () => {
  const context: WorkspaceContext = {
    environments: [],
    projects: [],
    apps: [],
    project_namespaces: [],
    namespaces: [
      { id: 4, name: "ns-4", cluster_id: 1, environment_id: 1 },
      { id: 5, name: "ns-5", cluster_id: 1, environment_id: 2 },
    ],
    services: [
      { id: 8, name: "service-8", project_id: 1, app_id: null, namespace_id: 4, environment_id: 2 },
      { id: 9, name: "service-9", project_id: 1, app_id: null, namespace_id: 4, environment_id: 1 },
    ],
  }
  for (const [scope_type, scope_id, expected] of [
    ['environment', 1, true],
    ['environment', 2, false],
    ['namespace', 4, true],
    ['namespace', 5, false],
    ['service', 9, true],
    ['service', 8, false],
    ['platform', 0, false],
    ['project', 1, false],
  ] as const)
    expect(environmentOwnsScope(context, 1, { scope_type, scope_id })).toBe(expected)
})

it('合并菜单保留可访问的首个入口与每个子页的权限', () => {
  const items=visibleMenu(p=>['/workbench','/jobs','/bindings'].includes(p.path)).flatMap(g=>g.children)
  expect(items.map(f=>[f.title,f.pages.map(p=>p.path)])).toEqual([
    ['工作台',['/workbench']],['镜像构建',['/jobs']],['用户管理',['/bindings']],
  ])
  const menu=visibleMenu(()=>true)
  expect(menu.map(g=>g.title)).toEqual(['工作空间','构建与发布','应用与环境','平台管理'])
  expect(menu.flatMap(g=>g.children)).toHaveLength(11)
  // 用户管理 keeps 账号 / 角色 / 授权 as tabs; 系统管理 groups 参数设置 / 操作审计 / 回收站 as tabs.
  const platform = menu.find(group => group.title === '平台管理')?.children
  expect(platform?.map(item => item.title)).toEqual(['基础设施', '配置模板', '用户管理', '系统管理'])
  expect(platform?.find(item => item.title === '系统管理')?.sections?.map(({ title, pages }) => [
    title, pages.map(page => page.path),
  ])).toEqual([
    ['参数设置', ['/settings']],
    ['操作审计', ['/audit']],
    ['回收站', ['/recycle']],
  ])
  expect(platform?.find(item => item.title === '用户管理')?.sections?.map(({ title, pages }) => [
    title, pages.map(page => page.path),
  ])).toEqual([
    ['账号', ['/users']],
    ['角色', ['/roles']],
    ['授权', ['/bindings']],
  ])
})

it('五类管理入口按平台管理员身份显示，部署单元与发布记录保留业务授权', () => {
  const menu = (admin: boolean) => visibleMenu(page => canOpenPage(page, {
    can: () => true, global: () => true, user: { deploy_enabled: true, platform_admin: admin },
  })).flatMap(group => group.children.flatMap(family => family.pages.map(page => page.path)))
  const management = ['/environments', '/templates', '/settings', '/connections', '/users', '/roles', '/bindings', '/audit', '/recycle']
  expect(menu(true)).toEqual(expect.arrayContaining(management))
  expect(menu(false).filter(path => management.includes(path))).toEqual([])
  expect(menu(false)).toEqual(expect.arrayContaining(['/products', '/services', '/releases', '/build']))
  for (const [path, query] of [
    ['/apps/2/edit', {}], ['/apps', { edit: '2' }], ['/apps/2', { tab: 'config-artifacts' }],
    ['/projects/1', { edit_orgs: '1' }], ['/services/3', { tab: 'runtime', sub: 'live' }],
    ['/environments/7/services/3', {}], ['/configs/2', {}], ['/EnvIronMents/7', {}], ['/SERVICES/3/TAKEOVER/', {}],
  ] as const) expect(requiresPlatformAdmin(path, query)).toBe(true)
  expect(requiresPlatformAdmin('/services/3', { tab: 'release' })).toBe(false)
  expect(requiresPlatformAdmin('/account')).toBe(false)
})

it('原镜像仓库和预制资源书签保留原项与环境上下文', () => {
  for (const [tab, panel] of [['infra', 'registry'], ['resources', 'slots']]) {
    expect(environmentRedirect('/environments/7', { tab, panel, focus_slot: 'cluster', project_id: '3' })).toEqual({
      path: '/environments/7', query: { tab: 'infra', panel: 'resources', focus_slot: 'cluster', project_id: '3' },
    })
  }
})
