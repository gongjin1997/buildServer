// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import ElementPlus from 'element-plus'
import BasicLayout from '../src/layouts/BasicLayout.vue'
import Workbench from '../src/views/Workbench.vue'
import { api } from '../src/api/http'
import { useSession } from '../src/stores/session'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), post: vi.fn() } }))

let wrapper: ReturnType<typeof mount> | undefined

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(api.get).mockResolvedValue({
    counts: { projects: 2, apps: 3, services: 4, pending_approvals: 1, active_builds: 0, failed_builds: 0, active_releases: 0, failed_releases: 0 },
    jobs: [],
    deployments: [],
    approvals: [],
  })
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.resetAllMocks()
  localStorage.clear()
})

async function mountLayout(initialPath: string) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const session = useSession()
  session.loaded = true
  session.siteName = 'SWR'
  const perms = [
    'project.view', 'app.view', 'namespace.view', 'build.run', 'job.view',
    'deploy.view', 'environment.config', 'service.create', 'settings.manage',
    'user.manage', 'role.manage', 'audit.view',
  ]
  session.user = {
    id: 1,
    username: 'admin',
    display_name: '管理员',
    platform_admin: true,
    deploy_enabled: true,
    must_change_password: false,
    permissions: perms,
    global_permissions: perms,
    projects: [],
    namespaces: [],
  } as unknown as typeof session.user

  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      {
        path: '/',
        component: BasicLayout,
        children: [
          { path: 'workbench', component: Workbench, meta: { title: '工作台' } },
          { path: 'build', component: { template: '<div class="build-page">build</div>' }, meta: { title: '构建镜像' } },
          { path: 'jobs', component: { template: '<div class="stack">jobs</div>' }, meta: { title: '构建记录' } },
          { path: 'users', component: { template: '<div class="stack">users</div>' }, meta: { title: '账号' } },
          { path: 'audit', component: { template: '<div class="stack">audit</div>' }, meta: { title: '操作审计' } },
        ],
      },
    ],
  })
  await router.push(initialPath)
  await router.isReady()

  wrapper = mount(RouterView, {
    global: {
      plugins: [pinia, router, ElementPlus],
      stubs: {
        WorkspaceSearch: true,
        InboxBell: true,
        RecycleDialog: true,
      },
    },
  })
  await flushPromises()
  return { wrapper, router }
}

it('工作台不再渲染快捷入口栏，主区首块直接为统计卡片', async () => {
  const { wrapper: layout } = await mountLayout('/workbench')
  expect(layout.find('#main > div:first-child > nav').exists()).toBe(false)
  expect(layout.find('.quick-actions').exists()).toBe(false)
  expect(layout.find('[aria-label="快捷入口"]').exists()).toBe(false)
  const firstChild = layout.find('#main > div:first-child > div > div:first-child')
  expect(firstChild.exists()).toBe(true)
  expect(firstChild.classes()).toContain('metrics')
  // The sidebar shows no release; only the collapse control sits in its footer.
  expect(layout.get('.sider-foot').text()).toBe('')
})

it('镜像构建不渲染顶栏 family-links 导航，用户管理与系统管理以一级页签切换各自的页面', async () => {
  const { wrapper: layout, router } = await mountLayout('/build')
  expect(layout.find('#main > div:first-child > nav').exists()).toBe(false)
  expect(layout.find('aside a.item.active').text()).toContain('镜像构建')

  await router.push('/jobs')
  await flushPromises()
  expect(layout.find('#main > div:first-child > nav').exists()).toBe(false)
  expect(layout.find('aside a.item.active').text()).toContain('镜像构建')

  await router.push('/users')
  await flushPromises()
  const navs = layout.findAll('#main > div:first-child > nav.family-links')
  expect(navs).toHaveLength(1)
  expect(navs[0]!.attributes('aria-label')).toBe('用户管理')
  expect(navs[0]!.findAll('a').map(link => link.text())).toEqual(['账号', '角色', '授权'])
  expect(layout.find('aside a.item.active').text()).toContain('用户管理')

  await router.push('/audit')
  await flushPromises()
  const system = layout.findAll('#main > div:first-child > nav.family-links')
  expect(system).toHaveLength(1)
  expect(system[0]!.attributes('aria-label')).toBe('系统管理')
  expect(system[0]!.findAll('a').map(link => link.text())).toEqual(['参数设置', '操作审计', '回收站'])
  expect(layout.find('aside a.item.active').text()).toContain('系统管理')
})
