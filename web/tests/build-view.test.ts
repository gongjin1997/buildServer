// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { mount, flushPromises, RouterLinkStub } from '@vue/test-utils'
import { reactive } from 'vue'
import ElementPlus from 'element-plus'
import Build from '../src/views/Build.vue'
import { api, request, upload } from '../src/api/http'
import type { LegacyFields } from '../src/api/legacy'

const { replace, scoped } = vi.hoisted(() => ({ replace: vi.fn(), scoped: vi.fn() }))
const query = reactive<Record<string, string>>({})
vi.mock('vue-router', () => ({
  useRouter: () => ({ replace }),
  useRoute: () => ({ query }),
  onBeforeRouteUpdate: vi.fn(),
}))
vi.mock('../src/stores/session', () => ({ useSession: () => ({ platformAdmin: true, can: () => true, scoped, user: { id: 7 } }) }))
vi.mock('../src/composables/workflow', () => ({ useDraft: () => ({ clean: vi.fn(), allowed: vi.fn() }) }))
vi.mock('../src/api/http', () => ({ api: { get: vi.fn() }, request: vi.fn(), upload: vi.fn() }))

let view: ReturnType<typeof mount>
const project = { id: 1, name: '结算项目' }
const otherProject = { id: 6, name: '履约项目' }
const app = { id: 2, name: '结算应用', project_id: 1, default_mode: 'incremental', base_image: 'base:1', target_dir: '/app' }
const otherApp = { id: 8, name: '履约应用', project_id: 6, default_mode: 'full', base_image: 'base:2', target_dir: '/work' }
const plan = { mode: 'incremental', requested_mode: 'incremental', image: 'registry/app:1.0.1', base_image: 'registry/app:1.0.0', new_tag: '1.0.1', latest: '1.0.0' }
const page = (items: LegacyFields[], total = items.length) => ({ items, total })
async function catalog(path: string, params?: LegacyFields) {
  if (path === '/api/projects') return page([project, otherProject])
  if (path === '/api/apps') return page(params?.project_id === 1 ? [app] : [otherApp])
  if (path === '/api/apps/8') return otherApp
  return page([{ tag: '1.0.0' }])
}

beforeEach(() => {
  scoped.mockReturnValue(true)
  vi.mocked(api.get).mockImplementation(catalog)
  vi.mocked(request).mockImplementation(async(path:string) => {
    if (path.endsWith('/build-targets')) return {items:[{id:4,name:'开发仓库',organization:'team',version:2}]}
    return path.includes('/build-versions?') ? {...plan, tags:['1.0.0']} : plan
  })
})
afterEach(() => {
  view?.unmount()
  vi.resetAllMocks()
  localStorage.clear()
  for (const key of Object.keys(query)) delete query[key]
})
async function start() {
  view = mount(Build, { global: { plugins: [ElementPlus], stubs: { PageHeader: true, BuildJobPanel: true, RouterLink: RouterLinkStub } } })
  await flushPromises()
}
function button(text: string) { return view.findAll('button').find(element => element.text() === text)! }
function selector(name: string) { return view.findAllComponents({ name: 'ElSelect' }).find(component => component.props('ariaLabel') === name)! }
function choose(name: string, id: number) { selector(name).vm.$emit('change', id) }
function selected(name: string) { return selector(name).props('modelValue') }
function history() { return view.findAllComponents(RouterLinkStub).find(link => link.text() === '构建记录')?.props('to') }
function selectFiles(...files: { name: string; contents: string }[]) {
  const records = files.map(({ name, contents }, index) => {
    const raw = Object.assign(new File([contents], name), { uid: index + 1 })
    return { raw, name, uid: raw.uid, size: raw.size }
  })
  view.findComponent({ name: 'ElUpload' }).props('onChange')(records.at(-1), records)
}

it('按构建权限分页读取项目和应用，并用一次请求读取镜像目录', async () => {
  const another = { ...app, id: 7, name: '凭证应用' }
  query.project_id = '1'
  query.app_id = '7'
  scoped.mockImplementation((_scope, id, perm) => id === 1 && perm === 'build.run')
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/projects') return page(params?.offset ? [project] : [otherProject], 2)
    if (path === '/api/apps') return page(params?.offset ? [another] : [app], 2)
    return page(params?.offset ? [{ tag: '2.0.0' }] : [{ tag: '1.0.0' }], 2)
  })
  await start()
  expect(selected('项目')).toBe(1)
  expect(selected('应用')).toBe(7)
  expect(history()).toEqual({ path: '/jobs', query: { project_id: 1, app_id: 7 } })
  expect(api.get).toHaveBeenCalledWith('/api/projects', { limit: 100, offset: 1 }, expect.any(AbortSignal))
  expect(api.get).toHaveBeenCalledWith('/api/apps', { project_id: 1, limit: 100, offset: 1 }, expect.any(AbortSignal))
  expect(request).toHaveBeenCalledWith('/api/apps/7/build-versions?registry_id=4&registry_version=2&organization=team', expect.objectContaining({signal: expect.any(AbortSignal)}))
  expect(vi.mocked(request).mock.calls.filter(([path])=>path.endsWith('/preview'))).toHaveLength(0)
  expect(selector('项目').findAllComponents({ name: 'ElOption' }).map(option => option.props('value'))).toEqual([1])
})

it('首次进入构建时选择首个有可构建应用的授权项目', async () => {
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/apps' && params?.project_id === project.id) return page([])
    return catalog(path, params)
  })
  await start()
  expect(selected('项目')).toBe(otherProject.id)
  expect(selected('应用')).toBe(otherApp.id)
})

it('版本读取失败时显示错误信息，不展示冗余版本与连接提示', async () => {
  query.project_id = '1'
  query.app_id = '2'
  query.environment_id = '3'
  const environment = { id: 3, name: '测试环境', tier: 'test', erp_base_image: 'registry.example/sdk/base:8' }
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/apps') return page([{ ...app, build_profile: 'erp' }])
    if (path.endsWith('/build-targets')) return { environment, items: [{ id: 4, name: '开发仓库', organization: 'team', version: 5, default: true,
      endpoint: 'https://registry.example', current_version: 5, current_endpoint: 'https://registry.example' }] }
    return catalog(path, params)
  })
  vi.mocked(request).mockImplementation(async path => {
    if (path.endsWith('/build-targets')) return { environments: [environment] }
    throw new Error('标签第 1 页 · 仓库 API在TCP 连接时超时')
  })
  await start()
  expect(view.text()).toContain('TCP 连接时超时')
  expect(view.text()).not.toContain('实际仓库连接')
  expect(view.text()).not.toContain('本环境固定使用')
  // With nothing chosen yet the page asks the server to locate the organization holding the image; when that read
  // fails the default stays selected.
  expect(vi.mocked(request).mock.calls.some(([path]) => path.includes('locate=1') && path.includes('environment_id=3'))).toBe(true)
  expect(view.get('[aria-label="推送仓库与组织"]').element.closest('.el-select')?.textContent).toBe('开发仓库 / team')
})

it('ERP 单环境首次加载 build-targets 复用随附目标，不发起二次往返', async () => {
  query.project_id = '1'
  query.app_id = '2'
  const environment = { id: 3, name: '测试环境', tier: 'test', erp_base_image: 'registry.example/sdk/base:8' }
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/apps') return page([{ ...app, build_profile: 'erp' }])
    return catalog(path, params)
  })
  vi.mocked(request).mockImplementation(async path => {
    if (path.endsWith('/build-targets')) {
      return {
        environments: [environment],
        environment,
        items: [{ id: 4, name: '开发仓库', organization: 'team', version: 4, default: true, endpoint: 'https://registry.example' }],
      }
    }
    return { ...plan, tags: ['1.0.0'] }
  })
  await start()
  expect(vi.mocked(api.get).mock.calls.filter(([path]) => path.endsWith('/build-targets'))).toHaveLength(0)
  expect(vi.mocked(request).mock.calls.filter(([path]) => path.endsWith('/build-targets'))).toHaveLength(1)
  expect(vi.mocked(request).mock.calls.some(([path]) => path.includes('/build-versions?') && path.includes('environment_id=3'))).toBe(true)
})

it('默认组织没有应用镜像时自动选用有镜像的组织并说明，可改回默认组织', async () => {
  query.project_id = '1'
  query.app_id = '2'
  query.environment_id = '3'
  const environment = { id: 3, name: '测试环境', tier: 'test', erp_base_image: 'registry.example/sdk/base:8' }
  const items = [
    { id: 4, name: '开发仓库', organization: 'team', version: 5, default: true, endpoint: 'https://registry.example' },
    { id: 4, name: '开发仓库', organization: 'beta', version: 5, endpoint: 'https://registry.example' },
  ]
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/apps') return page([{ ...app, build_profile: 'erp' }])
    if (path.endsWith('/build-targets')) return { environment, items }
    return catalog(path, params)
  })
  vi.mocked(request).mockImplementation(async path => {
    if (path.endsWith('/build-targets')) return { environments: [environment] }
    if (path.includes('locate=1')) return { ...plan, tags: ['1.2.0'], latest: '1.2.0', new_tag: '1.2.1', registry_id: 4, registry_version: 5,
      organization: 'beta', organization_source: 'located', default_organization: 'team',
      searched_organizations: [{ organization: 'team', status: 'empty' }, { organization: 'beta', status: 'found', latest: '1.2.0' }] }
    return { ...plan, tags: [], latest: '', new_tag: '1.0.0' }
  })
  await start()
  const select = view.get('[aria-label="推送仓库与组织"]').element.closest('.el-select')!
  expect(select.textContent).toContain('开发仓库 / beta')
  const hint = view.get('.locate-hint')
  expect(hint.text()).toContain('默认组织 team 中没有此应用镜像，已自动选择 beta（上一版本 1.2.0）')
  expect(view.text()).toContain('1.2.0')
  await hint.get('button').trigger('click')
  await flushPromises()
  expect(view.find('.locate-hint').exists()).toBe(false)
  expect(view.get('[aria-label="推送仓库与组织"]').element.closest('.el-select')?.textContent).toBe('开发仓库 / team')
  expect(vi.mocked(request).mock.calls.some(([path]) => path.includes('organization=team') && path.includes('registry_version=5'))).toBe(true)
})

it('推送仓库与组织只列出仓库和组织，未设置默认方式的应用按全量构建，全量排在累加之前', async () => {
  query.project_id = '1'
  query.app_id = '2'
  query.environment_id = '3'
  const environment = { id: 3, name: '测试环境', tier: 'test', erp_base_image: 'registry.example/sdk/base:8' }
  const items = [
    { id: 4, name: '开发仓库', organization: 'team', version: 5, default: true, endpoint: 'https://registry.example' },
    { id: 4, name: '开发仓库', organization: 'beta', version: 5, endpoint: 'https://registry.example' },
  ]
  const { default_mode: _, ...unset } = app
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/apps') return page([{ ...unset, build_profile: 'erp' }])
    if (path.endsWith('/build-targets')) return { environment, items }
    return catalog(path, params)
  })
  vi.mocked(request).mockImplementation(async path => {
    if (path.endsWith('/build-targets')) return { environments: [environment] }
    if (path.includes('locate=1')) return { ...plan, tags: ['1.2.0'], latest: '1.2.0', new_tag: '1.2.1', registry_id: 4, registry_version: 5,
      organization: 'beta', organization_source: 'located', default_organization: 'team',
      searched_organizations: [{ organization: 'team', status: 'empty' }, { organization: 'beta', status: 'found', latest: '1.2.0' }] }
    return { ...plan, mode: 'full', requested_mode: 'full', tags: [], latest: '', new_tag: '1.0.0' }
  })
  await start()
  expect(selector('推送仓库与组织').findAllComponents({ name: 'ElOption' }).map(option => option.props('label'))).toEqual(['开发仓库 / team', '开发仓库 / beta'])
  expect(view.get('[aria-label="推送仓库与组织"]').element.closest('.el-select')?.textContent).toBe('开发仓库 / beta')
  expect(view.text()).not.toMatch(/（默认）|有此镜像/)
  expect(view.get('.locate-hint').text()).toContain('已自动选择 beta')
  expect(view.findAll('.build-modes .el-radio-button').map(option => option.text())).toEqual(['全量构建', '累加构建'])
  expect(view.get<HTMLInputElement>('input[type="radio"][value="full"]').element.checked).toBe(true)
  expect(view.find('[aria-label="指定基线"]').exists()).toBe(false)
  selectFiles({ name: 'orders.jar', contents: 'app' })
  await button('预览计划').trigger('click')
  await flushPromises()
  expect(vi.mocked(request).mock.lastCall?.[1]?.data).toMatchObject({ mode: 'full', organization: 'beta' })
})

it('基础镜像连接正常时精简展示，缺失时阻止预览并保留环境配置入口', async () => {
  query.project_id = '1'
  query.app_id = '2'
  query.environment_id = '3'
  const environment = { id: 3, name: '测试环境', tier: 'test', erp_base_image: 'registry.example/sdk/java:8' }
  let sourceMissing = false
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/apps') return page([{ ...app, build_profile: 'erp' }])
    if (path.endsWith('/build-targets')) return { environment, items: [{ id: 4, name: '构建仓库', organization: 'team', version: 7, default: true,
      endpoint: 'https://registry.example', ...(sourceMissing ? { root_error: '基础镜像没有可用的拉取连接' } : {
        root_connection: { id: 4, name: '构建仓库', version: 7, endpoint: 'https://registry.example', selection: 'build_target' },
      }) }] }
    return catalog(path, params)
  })
  vi.mocked(request).mockImplementation(async path => path.endsWith('/build-targets') ? { environments: [environment] } : { ...plan, tags: ['1.0.0'] })
  await start()
  expect(view.text()).not.toContain('基础镜像读取')
  expect(view.text()).not.toContain('与本次构建目标使用同一连接版本')
  expect(button('预览计划').attributes('disabled')).toBeUndefined()
  sourceMissing = true
  await view.get('button[aria-label="刷新应用版本"]').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('基础镜像没有可用的拉取连接')
  expect(button('预览计划').attributes('disabled')).toBeDefined()
  const configure = view.findAllComponents(RouterLinkStub).find(link => link.text() === '调整环境基础镜像连接')
  expect(configure?.props('to')).toEqual({ path: '/environments/3', query: { edit_env: '1' } })
})

it('切换项目会清除旧版本输入并保护本次制品，拒绝迟到的应用响应', async () => {
  let finish!: (value: ReturnType<typeof page>) => void
  vi.mocked(api.get).mockImplementation((path, params) => {
    if (path === '/api/apps' && params?.project_id === 6) return new Promise(resolve => { finish = resolve })
    return catalog(path, params)
  })
  query.project_id = '1'
  query.app_id = '2'
  query.environment_id = '3'
  await start()
  expect(history()).toEqual({ path: '/jobs', query: { project_id: 1, app_id: 2, environment_id: 3 } })
  await view.get('input[aria-label="目标版本"]').setValue('2.4.1')
  await view.get('textarea[aria-label="构建说明"]').setValue('保留说明')
  selectFiles({ name: 'app.jar', contents: 'artifact' })
  choose('项目', 6)
  await flushPromises()
  expect(selected('项目')).toBe(6)
  expect(selected('应用')).toBeUndefined()
  expect(button('上传并构建').attributes('disabled')).toBeDefined()
  const old = vi.mocked(api.get).mock.calls.find(([path, params]) => path === '/api/apps' && params?.project_id === 6)
  choose('项目', 1)
  await flushPromises()
  expect(old?.[2]?.aborted).toBe(true)
  finish(page([otherApp]))
  await flushPromises()
  expect(selected('项目')).toBe(1)
  expect(selected('应用')).toBe(2)
  expect(view.get<HTMLInputElement>('input[aria-label="目标版本"]').element.value).toBe('')
  expect(view.get<HTMLTextAreaElement>('textarea[aria-label="构建说明"]').element.value).toBe('保留说明')
  expect(view.text()).toContain('app.jar')
  expect(history()).toEqual({ path: '/jobs', query: { project_id: 1, app_id: 2 } })
})

it('空项目仍可选择，构建操作等待有可用应用', async () => {
  query.project_id = '6'
  vi.mocked(api.get).mockImplementation((path, params) =>
    path === '/api/apps' && params?.project_id === 6 ? Promise.resolve(page([])) : catalog(path, params))
  await start()
  expect(selected('项目')).toBe(6)
  expect(selector('应用').props('disabled')).toBe(true)
  expect(view.text()).toContain('当前项目没有可构建的应用')
  expect(button('预览计划').attributes('disabled')).toBeDefined()
  expect(history()).toEqual({ path: '/jobs', query: { project_id: 6 } })
  expect(request).not.toHaveBeenCalled()
})

it('应用旧链接优先于最近项目，冲突深链等待用户重新选择应用', async () => {
  query.app = '8'
  localStorage.setItem('swr-v4:7:last-build-project', '1')
  await start()
  expect(selected('项目')).toBe(6)
  expect(selected('应用')).toBe(8)
  expect(history()).toEqual({ path: '/jobs', query: { project_id: 6, app_id: 8 } })
  query.project_id = '1'
  await flushPromises()
  expect(selected('项目')).toBe(1)
  expect(selected('应用')).toBeUndefined()
  expect(view.text()).toContain('链接中的应用不在当前项目中')
  expect(history()).toEqual({ path: '/jobs', query: { project_id: 1 } })
})

it('重新打开时恢复项目，并优先记住所选项目中的应用', async () => {
  const remembered = { ...otherApp, id: 9, name: '历史选择' }
  localStorage.setItem('swr-v4:7:last-build-project', '6')
  localStorage.setItem('swr-v4:7:last-build-app:6', '9')
  localStorage.setItem('swr-v4:7:last-build-app', '2')
  vi.mocked(api.get).mockImplementation((path, params) =>
    path === '/api/apps' && params?.project_id === 6 ? Promise.resolve(page([otherApp, remembered])) : catalog(path, params))
  await start()
  expect(selected('项目')).toBe(6)
  expect(selected('应用')).toBe(9)
})

it('上传前重新预览，成功后保留构建页并显示实际返回的任务', async () => {
  vi.mocked(upload).mockResolvedValue({ id: 31 })
  await start()
  selectFiles({ name: 'app.jar', contents: 'artifact' })
  await button('上传并构建').trigger('click')
  await flushPromises()
  expect(request).toHaveBeenLastCalledWith('/api/apps/2/preview', expect.objectContaining({ method: 'POST', data: { registry_id:4,registry_version:2,organization:'team',mode: 'incremental', tag: '', base_tag: '' } }))
  expect((vi.mocked(upload).mock.calls[0]![0].get('files') as File).name).toBe('app.jar')
  expect(replace).toHaveBeenCalledWith({ query: { job: '31' } })
  expect(view.text()).toContain('新建构建')
})

it('即使版本列表不可用仍可请求计划，无文件不能上传', async () => {
  vi.mocked(request).mockImplementation(async path => {
    if (path.includes('/build-versions?')) throw Object.assign(new Error('仓库暂时不可用'), {requestId:'qa-read-001'})
    return path.endsWith('/build-targets') ? {items:[{id:4,name:'开发仓库',organization:'team',version:2}]} : plan
  })
  await start()
  expect(view.text()).toContain('仓库暂时不可用（请求编号 qa-read-001）')
  await button('上传并构建').trigger('click')
  await flushPromises()
  expect(upload).not.toHaveBeenCalled()
  expect(view.text()).toContain('上传构建文件')
  await button('预览计划').trigger('click')
  await flushPromises()
  expect(request).toHaveBeenLastCalledWith('/api/apps/2/preview', expect.objectContaining({ data: { registry_id:4,registry_version:2,organization:'team',mode: 'incremental', tag: '', base_tag: '' } }))
})

it('已有版本号不能预览', async () => {
  await start()
  await view.get('input[aria-label="目标版本"]').setValue('1.0.0')
  await button('预览计划').trigger('click')
  await flushPromises()
  expect(vi.mocked(request).mock.calls.filter(([path])=>path.endsWith('/preview'))).toHaveLength(0)
  expect(view.text()).toContain('此版本已存在')
})

it('全量构建的基础镜像来自应用，同名文件使用最后选择的内容', async () => {
  await start()
  selector('指定基线').vm.$emit('update:modelValue', '1.0.0')
  await view.get('input[type="radio"][value="full"]').setValue(true)
  const base = view.get<HTMLInputElement>('input[aria-label="基础镜像"]')
  expect(base.element.readOnly).toBe(true)
  expect(base.element.value).toBe('base:1')
  selectFiles({ name: 'app.jar', contents: 'old' }, { name: 'app.jar', contents: 'new' })
  vi.mocked(upload).mockResolvedValue({ id: 32 })
  await button('上传并构建').trigger('click')
  await flushPromises()
  expect(request).toHaveBeenLastCalledWith('/api/apps/2/preview', expect.objectContaining({ data: {registry_id:4,registry_version:2,organization:'team', mode: 'full', tag: '' } }))
  const data = vi.mocked(upload).mock.calls[0]![0]
  expect(data.has('base_tag')).toBe(false)
  expect(data.has('base_image')).toBe(false)
  expect(data.getAll('files')).toHaveLength(1)
  expect(await (data.get('files') as File).text()).toBe('new')
})

it('取消尚未完成的上传准备时保留草稿，阻止迟到的预览启动上传', async () => {
  await start()
  let finish!: (value: LegacyFields) => void
  vi.mocked(request).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
  selectFiles({ name: 'app.jar', contents: 'artifact' })
  await view.get('input[aria-label="目标版本"]').setValue('2.0.0')
  await button('上传并构建').trigger('click')
  const signal = vi.mocked(request).mock.lastCall?.[1]?.signal
  await button('取消上传').trigger('click')
  expect(signal?.aborted).toBe(true)
  finish(plan)
  await flushPromises()
  expect(upload).not.toHaveBeenCalled()
  expect(view.get<HTMLInputElement>('input[aria-label="目标版本"]').element.value).toBe('2.0.0')
  expect(view.text()).toContain('app.jar')
})

it('ERP 构建按环境更新目标和基线，向队列提交已预览的 JAR 和令牌', async () => {
  const erpApp = { ...app, build_profile: 'erp', platform: 'linux/arm64', repository: 'orders' }
  const testEnv = { id: 12, tier: 'test', name: '联调环境', erp_base_image: 'base.example/team/jre:8' }
  const stageEnv = { id: 15, tier: 'dev', name: '开发环境', erp_base_image: 'base.example/team/jre:9' }
  vi.mocked(api.get).mockImplementation(async (path, params) => {
    if (path === '/api/apps') return page([erpApp])
    if (path.endsWith('/build-targets')) {
      const selected = params?.environment_id === 12 ? testEnv : stageEnv
      return { environment: selected, items: [
        { id: selected.id, name: selected.name + '仓库', organization: 'team', version: 2, default: true },
        { id: 99, name: '共用仓库', organization: 'shared', version: 3 },
      ] }
    }
    return catalog(path, params)
  })
  vi.mocked(request).mockImplementation(async (path, opts) => {
    if (path.endsWith('/build-targets')) return { environments: [testEnv, stageEnv] }
    if (path.includes('/build-versions?')) return {...plan, tags:['1.0.0'], base_candidates:path.includes('environment_id=12')?[{tag:'1.0.0'}]:[]}
    const { environment_id, artifact } = opts?.data as LegacyFields
    return {
      ...plan,
      mode: 'full',
      build_profile: 'erp',
      notes: ['此环境没有可用的成功基线，采用全量构建'],
      base_candidates: environment_id === 12 ? [{ tag: '1.0.0' }] : [],
      ...(artifact && { preview_token: 'pinned-erp-plan', dockerfile: 'FROM base.example/team/jre@sha256:abc\nCOPY orders.jar cnnc-erp-app.jar' }),
    }
  })
  vi.mocked(upload)
    .mockRejectedValueOnce(Object.assign(new Error('构建输入或仓库版本已变化，请重新预览'), { code: 'BUILD_PLAN_CHANGED' }))
    .mockResolvedValueOnce({ id: 40 })
  await start()
  expect(button('预览计划').attributes('disabled')).toBeDefined()
  selector('构建环境').vm.$emit('update:modelValue', 12)
  await flushPromises()
  expect(selected('推送仓库与组织')).toBe('12/team')
  expect(selector('指定基线').findAllComponents({ name: 'ElOption' }).map(option => option.props('value'))).toEqual(['1.0.0'])
  selector('构建环境').vm.$emit('update:modelValue', 15)
  await flushPromises()
  expect(selected('推送仓库与组织')).toBe('15/team')
  expect(selector('指定基线').findAllComponents({ name: 'ElOption' })).toHaveLength(0)
  await view.get('input[aria-label="目标版本"]').setValue('1.0.0')
  await button('预览计划').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('此版本已存在')
  expect(vi.mocked(request).mock.calls.filter(([path]) => path.endsWith('/preview'))).toHaveLength(0)
  await view.get('input[aria-label="目标版本"]').setValue('')
  expect(view.get<HTMLInputElement>('input[aria-label="基础镜像"]').element.value).toBe(stageEnv.erp_base_image)
  selector('推送仓库与组织').vm.$emit('update:modelValue', '99/shared')
  await flushPromises()
  expect(selected('推送仓库与组织')).toBe('99/shared')
  selectFiles({ name: 'artifact.zip', contents: 'not a jar' })
  await flushPromises()
  expect(view.text()).toContain('ERP 构建需要直接上传一个 JAR 文件')
  selectFiles({ name: 'orders.jar', contents: 'app' })
  await button('预览计划').trigger('click')
  await flushPromises()
  expect(vi.mocked(request).mock.lastCall?.[1]?.data).toMatchObject({
    environment_id: 15, registry_id: 99, registry_version: 3, organization: 'shared', artifact: { name: 'orders.jar', size: 3 },
  })
  const confirm = [...document.body.querySelectorAll('button')].find(el => el.textContent?.trim() === '确认上传并构建')
  expect(confirm).toBeDefined()
  const count = vi.mocked(request).mock.calls.length
  confirm?.click()
  await flushPromises()
  expect(vi.mocked(request).mock.calls).toHaveLength(count)
  expect(view.text()).toContain('构建输入或仓库版本已变化，请重新预览')
  await button('预览计划').trigger('click')
  await flushPromises()
  expect(vi.mocked(request).mock.calls).toHaveLength(count + 1)
  const back = [...document.body.querySelectorAll('button')].find(el => el.textContent?.trim() === '返回配置')
  back?.click()
  await flushPromises()
  await view.get('button[aria-label="移除 orders.jar"]').trigger('click')
  selectFiles({ name: 'orders.jar', contents: 'new' })
  await button('上传并构建').trigger('click')
  await flushPromises()
  expect(vi.mocked(request).mock.calls).toHaveLength(count + 2)
  const data = vi.mocked(upload).mock.lastCall?.[0]
  expect(data?.get('environment_id')).toBe('15')
  expect(data?.get('registry_id')).toBe('99')
  expect(data?.get('preview_token')).toBe('pinned-erp-plan')
  expect(data?.get('request_key')).toBeTruthy()
  expect((data?.get('files') as File).name).toBe('orders.jar')
  expect(await (data?.get('files') as File).text()).toBe('new')
  expect(replace).toHaveBeenCalledWith({ query: { environment_id: '15', job: '40' } })
})

it('构建选择按账号记忆，其他账号的记录不会被沿用', async () => {
  localStorage.setItem('swr-v4:8:last-build-project', '6')
  await start()
  expect(selected('项目')).not.toBe(6)
})

it('上传遇到连接中断后，重试同一份制品沿用第一次的幂等键', async () => {
  vi.mocked(upload).mockRejectedValueOnce(new Error('连接中断')).mockResolvedValueOnce({ id: 31 })
  await start()
  selectFiles({ name: 'app.jar', contents: 'artifact' })
  await button('上传并构建').trigger('click')
  await flushPromises()
  expect(view.text()).toContain('连接中断')
  const first = vi.mocked(upload).mock.calls[0][0].get('request_key')
  expect(first).toEqual(expect.any(String))
  await button('上传并构建').trigger('click')
  await flushPromises()
  expect(vi.mocked(upload).mock.calls[1][0].get('request_key')).toBe(first)
  expect(replace).toHaveBeenCalledWith({ query: { job: '31' } })
})
