import { expect, it } from 'vitest'
import { environmentRedirect } from '../src/domain/environment'
import { canOpenPage, entries, environmentTools, platformRedirect, routedEntries, visibleMenu } from '../src/domain/navigation'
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
  expect(environmentRedirect('/environments/1', { tab: 'system', panel: 'releases', unit_id: '5' })).toEqual({
    path: '/environments/1', query: { tab: 'release', panel: 'releases', unit_id: '5' },
  })
})
it('旧纳管和新增入口固定已选环境，旧预置与集群移到系统设置', () => {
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
    path: '/templates', query: { tab: 'presets', q: 'Kubernetes' },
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
    ['工作台',['/workbench']],['镜像构建',['/jobs']],['系统设置',['/bindings']],
  ])
  const menu=visibleMenu(()=>true)
  expect(menu.map(g=>g.title)).toEqual(['工作空间','构建','应用与环境','平台管理'])
  expect(menu.flatMap(g=>g.children)).toHaveLength(9)
  expect(menu.flatMap(g=>g.children).map(family=>family.title)).not.toContain('发布中心')
  const deployment = menu.flatMap(g=>g.children).find(family=>family.title === '部署单元')
  expect(deployment?.sections?.map(section=>[section.title, section.pages[0]?.path])).toEqual([
    ['单元列表','/services'], ['发布记录','/releases'],
  ])
  expect(visibleMenu(page=>page.path === '/releases').flatMap(g=>g.children).map(f=>[f.title,f.pages[0]?.path])).toEqual([['部署单元','/releases']])
  const platform = menu.find(group => group.title === '平台管理')?.children
  expect(platform?.map(item => item.title)).toEqual(['基础设施', '配置模板', '系统设置'])
  expect(platform?.find(item => item.title === '系统设置')?.sections?.map(({ title, pages }) => [
    title, pages.map(page => page.path),
  ])).toEqual([
    ['参数设置', ['/settings']],
    ['访问控制', ['/users', '/roles', '/bindings']],
    ['操作审计', ['/audit']],
    ['回收站', ['/recycle']],
  ])
})

it('系统设置按授权范围暴露有权访问的分区和默认入口', () => {
  const allowed = (global: string[], scoped: string[] = []) => visibleMenu((page) => canOpenPage(page, {
    global: (code) => global.includes(code),
    can: (...codes) => codes.some((code) => global.includes(code) || scoped.includes(code)),
    user: { deploy_enabled: true },
  })).flatMap((group) => group.children).find((family) => family.title === '系统设置')
  const scoped = allowed([], ['project.member.manage', 'user.manage', 'settings.manage', 'audit.view'])
  expect(scoped?.sections?.map((section) => section.title)).toEqual(['访问控制'])
  expect(scoped?.pages.map((page) => page.path)).toEqual(['/bindings'])
  expect(allowed(['settings.manage'])?.pages.map((page) => page.path)).toEqual(['/settings', '/recycle'])
  expect(allowed(['audit.view'])?.pages.map((page) => page.path)).toEqual(['/audit'])
  expect(allowed(['role.manage'])?.pages.map((page) => page.path)).toEqual(['/roles', '/bindings', '/recycle'])
  expect(allowed(['user.manage'])?.pages.map((page) => page.path)).toEqual(['/users', '/roles', '/bindings', '/recycle'])
  expect(allowed([], ['service.delete'])?.pages.map((page) => page.path)).toEqual(['/recycle'])
  expect(allowed([])).toBeUndefined()
})

it('原镜像仓库和预制资源书签保留原项与环境上下文', () => {
  for (const [tab, panel] of [['infra', 'registry'], ['resources', 'slots']]) {
    expect(environmentRedirect('/environments/7', { tab, panel, focus_slot: 'cluster', project_id: '3' })).toEqual({
      path: '/environments/7', query: { tab: 'infra', panel: 'resources', focus_slot: 'cluster', project_id: '3' },
    })
  }
})
