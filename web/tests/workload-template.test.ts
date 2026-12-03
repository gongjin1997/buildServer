// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import { parse } from 'yaml'
import { api } from '../src/api/http'
import type { Session } from '../src/api/types'
import type { LegacyFields } from '../src/api/legacy'
import { commonFields, readObjectFields, updateObjectField } from '../src/domain/workload-template'
import { useSession } from '../src/stores/session'
import WorkloadManifest from '../src/components/WorkloadManifest.vue'
import WorkloadTemplateLibrary from '../src/components/WorkloadTemplateLibrary.vue'
import WorkloadTemplatePicker from '../src/components/WorkloadTemplatePicker.vue'
import ImageOnlyPreview from '../src/components/ImageOnlyPreview.vue'
import DeploymentDialog from '../src/components/DeploymentDialog.vue'

vi.mock('../src/api/http', () => ({ api: { get: vi.fn(), post: vi.fn(), put: vi.fn() } }))
afterEach(() => vi.clearAllMocks())

it('编辑常用字段保留 YAML 中的注释、其他容器及未编辑字段', () => {
  const original = [
    '# 生产可用区约束',
    'spec:',
    '  replicas: 3',
    '  template:',
    '    spec:',
    '      nodeSelector:',
    '        rack: r02',
    '      containers:',
    '        - name: app',
    '          resources:',
    '            requests:',
    '              memory: 512Mi',
    '        - name: monitor',
    '          image: example.invalid/monitor:1',
  ].join('\n')
  const replica = commonFields.workload.find((field) => field.label === '副本数')!
  const cpu = commonFields.workload.find((field) => field.label === 'CPU 请求')!
  const edited = updateObjectField(updateObjectField(original, replica, '0'), cpu, '200m')
  expect(edited).toContain('# 生产可用区约束')
  expect(parse(edited).spec).toMatchObject({
    replicas: 0, template: { spec: { nodeSelector: { rack: 'r02' }, containers: [
      { name: 'app', resources: { requests: { cpu: '200m', memory: '512Mi' } } },
      { name: 'monitor', image: 'example.invalid/monitor:1' },
    ] } },
  })
  expect(readObjectFields(edited, [replica, cpu])).toEqual(['0', '200m'])
  expect(readObjectFields(updateObjectField(edited, replica, '${params.count}'), [replica])).toEqual(['${params.count}'])
  expect(() => updateObjectField('spec: [', replica, '1')).toThrow('YAML 有语法错误')
})

async function manifest(mode: 'managed' | 'image_only') {
  const page = { template: '<div />' }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: page }, { path: '/services/:id', component: page }] })
  await router.push('/')
  const pinia = createPinia()
  useSession(pinia).apply({ permissions: [], global_permissions: [] } as unknown as Session)
  vi.mocked(api.get).mockResolvedValue(mode === 'managed' ? {
    mode, ready: true, placeholder: true, name: '接口',
    resources: [
      { kind: 'ConfigMap', name: 'fixture', namespace: 'test', change: 'unchanged', yaml: 'kind: ConfigMap\n', sources: [] },
      { kind: 'Deployment', name: 'fixture', namespace: 'test', change: 'changed', yaml: 'kind: Deployment\n', sources: [
        { path: 'spec.replicas', key: 'image.deploy.replicas', source: '部署单元', version: 2 },
      ] },
    ], permissions: { 'service.config': true },
  } : { mode, target: { kind: 'Deployment', name: 'fixture', container: 'app' } })
  const wrapper = mount(WorkloadManifest, {
    props: { environmentId: 5, unit: { id: 9 } as LegacyFields }, global: { plugins: [pinia, router, ElementPlus] },
  })
  await flushPromises()
  return wrapper
}

it('对象预览按环境和单元读取，可切换对象及查看字段来源', async () => {
  const wrapper = await manifest('managed')
  try {
    expect(api.get).toHaveBeenCalledWith('/api/environments/5/units/9/manifest', {}, expect.any(AbortSignal))
    expect(wrapper.get('pre').text()).toBe('kind: ConfigMap')
    await wrapper.findAll('nav button').find((button) => button.text().includes('Deployment'))!.trigger('click')
    expect(wrapper.get('pre').text()).toBe('kind: Deployment')
    expect(wrapper.get('details').text()).toContain('image.deploy.replicas')
    expect(api.post).not.toHaveBeenCalled()
  } finally {
    wrapper.unmount()
  }
})

it('镜像纳管显示目标容器和未发布状态，沿用线上结构', async () => {
  const wrapper = await manifest('image_only')
  try {
    expect(wrapper.text()).toContain('容器 app')
    expect(wrapper.text()).toContain('未发布')
    expect(wrapper.text()).not.toContain('集群预检')
    expect(wrapper.text()).not.toContain('切换模板版本')
    expect(wrapper.find('pre').exists()).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

async function imageOnly(scope: string[], runtimeUid: string) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<div />' } }, { path: '/services/:id', component: { template: '<div />' } }] })
  await router.push('/')
  const pinia = createPinia()
  useSession(pinia).apply({ deploy_enabled: true, namespaces: [{ id: 4, name: 'test', perms: scope }], permissions: scope, global_permissions: [] } as unknown as Session)
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path.endsWith('/builds')) return { items: [{ id: 18, image: 'repo.example/team/app:3', new_tag: '3', digest: 'sha256:target' }], total: 1 }
    return { deployment: { metadata: { uid: runtimeUid }, spec: { template: { spec: { containers: [
      { name: 'sidecar', image: 'repo.example/team/sidecar:latest' }, { name: 'app', image: 'repo.example/team/app:3' },
    ] } } } } }
  }) as typeof api.get)
  const wrapper = mount(ImageOnlyPreview, {
    props: { unit: { id: 9, namespace_id: 4 }, manifest: { previous_image: 'repo.example/team/app:1', target: { kind: 'Deployment', name: 'fixture', container: 'app', uid: 'registered-uid' }, permissions: { 'service.deploy': true } } },
    global: { plugins: [pinia, router, ElementPlus], stubs: { DeploymentDialog: true } },
  })
  await flushPromises()
  const build = wrapper.findAllComponents({ name: 'ElSelect' }).find((select) => (select.props() as LegacyFields).ariaLabel === '目标构建')!
  await build.vm.$emit('update:modelValue', 18)
  await flushPromises()
  return wrapper
}

it('镜像纳管区分上次发布、线上选定容器和目标构建，沿用现有发布对话框', async () => {
  const wrapper = await imageOnly(['namespace.view', 'service.deploy'], 'registered-uid')
  try {
    expect(api.get).toHaveBeenCalledWith('/api/services/9/builds', { limit: 100 }, expect.any(AbortSignal))
    expect(api.get).not.toHaveBeenCalledWith('/api/services/9/runtime', expect.anything(), expect.anything())
    expect(wrapper.text()).toContain('镜像地址有变更')
    expect(wrapper.text()).toContain('对照 上次成功发布')
    expect(wrapper.text()).toContain('repo.example/team/app:1')
    await wrapper.findAll('button').find((button) => button.text() === '读取线上镜像')!.trigger('click')
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/services/9/runtime', {}, expect.any(AbortSignal))
    expect(wrapper.text()).toContain('镜像地址一致')
    expect(wrapper.text()).toContain('对照 线上工作负载')
    expect(wrapper.text()).not.toContain('sidecar:latest')
    expect(wrapper.text()).toContain('sha256:target')
    await wrapper.findAll('button').find((button) => button.text() === '发起镜像发布')!.trigger('click')
    expect(wrapper.getComponent(DeploymentDialog).props()).toMatchObject({ serviceId: 9, jobId: 18 })
    expect(api.post).not.toHaveBeenCalled()
  } finally { wrapper.unmount() }
})

it('UID 不一致时线上镜像不可采信，缺少命名空间读取权限时不提供线上读取', async () => {
  const replaced = await imageOnly(['namespace.view', 'service.deploy'], 'replaced-uid')
  try {
    await replaced.findAll('button').find((button) => button.text() === '读取线上镜像')!.trigger('click')
    await flushPromises()
    expect(replaced.text()).toContain('线上工作负载 UID 与登记目标不一致')
    expect(replaced.text()).not.toContain('镜像地址一致')
    expect(replaced.findAll('button').find((button) => button.text() === '发起镜像发布')?.attributes('disabled')).toBeDefined()
  } finally { replaced.unmount() }
  vi.mocked(api.get).mockClear()
  const noView = await imageOnly(['service.deploy'], 'registered-uid')
  try {
    expect(noView.text()).not.toContain('读取线上镜像')
    expect(api.get).not.toHaveBeenCalledWith('/api/services/9/runtime', expect.anything(), expect.anything())
  } finally { noView.unmount() }
})

it('模板预览区分字符串空值和恢复来源值，并保留显式零和 false', async () => {
  const component = defineComponent({ render: () => h(WorkloadManifest, { environmentId: 5, unit: { id: 9 } }) })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component }] })
  await router.push('/')
  const pinia = createPinia()
  const definition = { parameters: [{ name: 'banner', type: 'string', source: 'BANNER' }, { name: 'replicas', type: 'integer' }, { name: 'enabled', type: 'boolean' }] }
  const picker = defineComponent({ emits: ['update:modelValue', 'change'], setup(_, { emit }) {
    return () => h('button', { onClick: () => { emit('update:modelValue', 12); emit('change', { definition }) } }, '使用测试版本')
  } })
  vi.mocked(api.get).mockResolvedValue({ mode: 'managed', ready: true, version: 4, permissions: { 'service.config': true }, parameters: { banner: 'welcome', replicas: 0, enabled: false } })
  vi.mocked(api.post).mockResolvedValue({ ready: true, preview_token: 'selected-preview', resources: [] })
  const wrapper = mount(RouterView, { global: { plugins: [pinia, router, ElementPlus], stubs: { WorkloadTemplatePicker: picker } } })
  const button = (label: string) => wrapper.findAll('button').find((match) => match.text() === label)!
  const payload = '/api/environments/5/units/9/workload-template/preview'
  try {
    await flushPromises()
    await button('模板与参数').trigger('click')
    await flushPromises()
    await button('使用测试版本').trigger('click')
    await wrapper.get('input[aria-label="banner"]').setValue('')
    await button('预览变更').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith(payload, { template_version_id: 12, base_version: 4, parameters: { banner: '', replicas: 0, enabled: false } })
    await wrapper.get('button[aria-label="banner 恢复来源值"]').trigger('click')
    await button('预览变更').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith(payload, { template_version_id: 12, base_version: 4, parameters: { replicas: 0, enabled: false } })
    await wrapper.get('button[aria-label="banner 设为空字符串"]').trigger('click')
    await button('预览变更').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith(payload, { template_version_id: 12, base_version: 4, parameters: { banner: '', replicas: 0, enabled: false } })
  } finally { wrapper.unmount() }
})

it('可选对象默认跟随单元，显式启停和布尔条件互斥且保留对象 YAML', async () => {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<div />' } }] })
  await router.push('/')
  const pinia = createPinia()
  useSession(pinia).apply({ permissions: ['config.manage'], global_permissions: ['config.manage'] } as unknown as Session)
  const template = {
    id: 3, name: '应用模板', draft_version: 4, version_id: 12, version: 1, versions: [{id:12,number:1}],
    definition: {
      parameters: [{ name: 'gateway', type: 'boolean' }],
      objects: [
        { key: 'work', base: 'workload', yaml: '{}' },
        { key: 'gateway', base: 'ingress', yaml: 'metadata:\n  annotations:\n    custom: keep\n' },
      ],
    },
  }
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path === '/api/workload-templates') return { items: [template], total: 1 }
    if (path === '/api/workload-templates/3/versions/12') return {id:12,template_id:3,definition:template.definition,structure:{work:'kind: Deployment',gateway:'kind: Ingress'}}
    if (path === '/api/workload-templates/3') return template
    return { environments: [], services: [] }
  }) as typeof api.get)
  vi.mocked(api.put).mockResolvedValue({ draft_version: 5 })
  const wrapper = mount(WorkloadTemplateLibrary, {
    global: { plugins: [pinia, router, ElementPlus], stubs: { EditorDialog: {
      props: ['modelValue', 'confirmText', 'canSave'],
      emits: ['save'],
      template: '<section v-if="modelValue" role="dialog"><slot/><button v-if="canSave" @click="$emit(\'save\')">{{confirmText}}</button></section>',
    } } },
  })
  const save = async () => {
    await wrapper.findAll('button').find((button) => button.text() === '保存草稿')!.trigger('click')
    await flushPromises()
  }
  try {
    await flushPromises()
    await wrapper.findAll('button').find((button) => button.text() === '查看模板')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('section[aria-label="对象 YAML"] pre').text()).toContain('kind: Deployment')
    const history = wrapper.findAllComponents({ name: 'ElSelect' }).find(select => (select.props() as LegacyFields).ariaLabel === '发布历史')!
    await history.vm.$emit('update:modelValue', 0)
    await flushPromises()
    await wrapper.get('nav[aria-label="模板对象"]').findAll('button').find((button) => button.text() === 'gateway')!.trigger('click')
    const condition = wrapper.findAllComponents({ name: 'ElSelect' })
      .find((select) => (select.props() as LegacyFields).ariaLabel === '生成条件')!
    expect(condition.props('modelValue')).toBe('follow')
    expect(condition.text()).toContain('跟随部署配置')

    await condition.vm.$emit('update:modelValue', 'always')
    await save()
    const yaml = template.definition.objects[1].yaml
    expect(api.put).toHaveBeenLastCalledWith('/api/workload-templates/3/draft', expect.objectContaining({
      definition: expect.objectContaining({ objects: [template.definition.objects[0], { key: 'gateway', base: 'ingress', enabled: true, yaml }] }),
    }))
    await condition.vm.$emit('update:modelValue', 'off')
    await save()
    expect(api.put).toHaveBeenLastCalledWith('/api/workload-templates/3/draft', expect.objectContaining({
      definition: expect.objectContaining({ objects: [template.definition.objects[0], { key: 'gateway', base: 'ingress', enabled: false, yaml }] }),
    }))
    await condition.vm.$emit('update:modelValue', 'parameter/gateway')
    await save()
    expect(api.put).toHaveBeenLastCalledWith('/api/workload-templates/3/draft', expect.objectContaining({
      definition: expect.objectContaining({ objects: [template.definition.objects[0], { key: 'gateway', base: 'ingress', when: 'gateway', yaml }] }),
    }))
    await condition.vm.$emit('update:modelValue', 'follow')
    await save()
    expect(api.put).toHaveBeenLastCalledWith('/api/workload-templates/3/draft', expect.objectContaining({
      definition: expect.objectContaining({ objects: template.definition.objects }),
    }))
  } finally {
    wrapper.unmount()
  }
})

it('模板选择只选模板：已发布的模板按其当前发布引用，草稿模板不可选', async () => {
  const items = [
    { id: 2, name: '标准工作负载', builtin: true, builtin_key: 'standard', version: 1, version_id: 4, draft_version: 1 },
    { id: 7, name: '定制模板', builtin: false, version: 3, version_id: 15, draft_version: 6 },
    { id: 8, name: '未发布', builtin: false, version: 0, draft_version: 1 },
  ]
  vi.mocked(api.get).mockImplementation((async (path: string) => {
    if (path === '/api/workload-templates') return { items, total: items.length }
    if (path === '/api/workload-templates/7/versions/15') return { id: 15, template_id: 7, number: 3, name: '定制模板', definition: { parameters: [], objects: [] }, structure: {} }
    throw Error('unexpected ' + path)
  }) as typeof api.get)
  const wrapper = mount(WorkloadTemplatePicker, { props: { environmentId: 5, modelValue: 4 }, global: { plugins: [ElementPlus] } })
  try {
    await flushPromises()
    const select = wrapper.findComponent({ name: 'ElSelect' })
    expect(select.props('modelValue')).toBe(2)
    expect(wrapper.findAllComponents({ name: 'ElOption' }).map((option) => option.props('label'))).toEqual(['标准工作负载 · 内置', '定制模板 · 平台'])
    await select.vm.$emit('update:modelValue', 7)
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toEqual([[15]])
    expect((wrapper.emitted('change')?.[0]?.[0] as { number: number }).number).toBe(3)
  } finally { wrapper.unmount() }
})
