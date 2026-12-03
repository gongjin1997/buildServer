// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import AppEditor from '../src/views/AppEditor.vue'
import AppBuildMigration from '../src/components/AppBuildMigration.vue'
import { api, optionsFor } from '../src/api/http'

const { push, replace } = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn() }))
vi.mock('vue-router', () => ({
  useRouter: () => ({ push, replace }),
  useRoute: () => ({ params: {}, query: { project_id: '1' } }),
  onBeforeRouteLeave: vi.fn(),
}))
vi.mock('../src/stores/session', () => ({ useSession: () => ({ scoped: () => true }) }))
vi.mock('../src/composables/workflow', () => ({ useDraft: () => ({ clean: vi.fn() }) }))
vi.mock('../src/api/http', () => ({
  api: { get: vi.fn(), put: vi.fn(), post: vi.fn() },
  optionsFor: vi.fn(),
}))

beforeEach(() => {
  vi.mocked(optionsFor).mockResolvedValue([{ label: '结算项目', value: 1 }])
})
afterEach(() => {
  vi.resetAllMocks()
  document.body.replaceChildren()
})

it('按三个步骤创建 ERP 应用，并在确认前显示项目、仓库和构建架构', async () => {
  vi.mocked(api.post).mockResolvedValue({ id: 7, build_profile: 'erp' })
  const view = mount(AppEditor, { global: { plugins: [ElementPlus], stubs: { PageHeader: true } } })
  try {
    await flushPromises()
    const button = (title: string) => view.findAll('button').find(el => el.text() === title)!
    expect(view.get('h2').text()).toBe('应用归属')
    expect(view.find('input[placeholder="请输入镜像仓库名称"]').exists()).toBe(false)
    await button('下一步').trigger('click')
    expect(view.text()).toContain('请填写名称')
    await view.get('input[placeholder="请输入名称"]').setValue('结算应用')
    await button('下一步').trigger('click')
    expect(view.get('h2').text()).toBe('构建与版本')
    expect(view.text()).toContain('请填写有效的镜像仓库名称')
    await button('上一步').trigger('click')
    await view.get('input[placeholder="请输入名称"]').setValue('Demo-Orders')
    await button('下一步').trigger('click')
    expect((view.get('input[placeholder="请输入镜像仓库名称"]').element as HTMLInputElement).value).toBe('demo-orders')
    await view.get('input[placeholder="请输入镜像仓库名称"]').setValue('orders')
    await button('上一步').trigger('click')
    await view.get('input[placeholder="请输入名称"]').setValue('结算应用')
    await button('下一步').trigger('click')
    expect((view.get('input[placeholder="请输入镜像仓库名称"]').element as HTMLInputElement).value).toBe('orders')
    await button('下一步').trigger('click')
    expect(view.get('h2').text()).toBe('确认创建')
    expect(view.text()).toContain('全量构建')
    expect(view.text()).not.toContain('累加构建')
    expect(view.text()).toContain('结算项目')
    expect(view.text()).toContain('orders')
    expect(view.text()).toContain('ARM64')
    expect(view.text()).toContain('/app/cnnc-erp-app.jar')
    expect(view.get('pre').text().split('\n')).toEqual([
      'FROM <构建基线@sha256:…>',
      'MAINTAINER FAN',
      'WORKDIR /app',
      'COPY --chown=nonroot:nonroot ["<上传的 JAR 文件名>","cnnc-erp-app.jar"]',
      'EXPOSE 8080',
      'CMD ["-jar","/app/cnnc-erp-app.jar"]',
    ])
    expect(api.post).not.toHaveBeenCalled()
    await button('确认创建').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/apps', expect.objectContaining({
      name: '结算应用', project_id: 1, repository: 'orders', platform: 'linux/arm64', default_mode: 'full',
    }), { 'Idempotency-Key': expect.any(String) })
    expect(vi.mocked(api.post).mock.lastCall?.[1]).not.toHaveProperty('base_image')
    expect(replace).toHaveBeenCalledWith('/apps/7')
  } finally {
    view.unmount()
  }
})

it('迁移时先显示所选应用的旧镜像与新制品路径，再提交该应用的校验值', async () => {
  vi.mocked(api.post).mockResolvedValueOnce({
    checksum: 'migration-checksum',
    before: { base_image: 'registry.example/team/old:1', target_dir: '/work', extract_zip: true },
    after: { base_image_source: '构建环境', platform: 'linux/arm64', target_path: '/app/cnnc-erp-app.jar' },
  }).mockResolvedValueOnce({ id: 8, build_profile: 'erp' })
  const view = mount(AppBuildMigration, { props: { app: { id: 8, name: '旧应用' } }, global: { plugins: [ElementPlus] } })
  try {
    await view.get('button').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledExactlyOnceWith('/api/apps/8/build-migration/preview')
    expect(document.body.textContent).toContain('registry.example/team/old:1')
    expect(document.body.textContent).toContain('/app/cnnc-erp-app.jar')
    const confirm = [...document.body.querySelectorAll('button')].find(el => el.textContent?.trim() === '确认迁移')
    expect(confirm).toBeDefined()
    confirm?.click()
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/apps/8/build-migration', { checksum: 'migration-checksum' })
    expect(view.emitted('migrated')).toHaveLength(1)
  } finally {
    view.unmount()
  }
})
