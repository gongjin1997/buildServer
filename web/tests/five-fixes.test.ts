// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { api, request } from '../src/api/http'
import ServiceLiveConfig from '../src/components/ServiceLiveConfig.vue'
import ClusterSnapshotDialog from '../src/components/ClusterSnapshotDialog.vue'
import EnvironmentConfigCopyDialog from '../src/components/EnvironmentConfigCopyDialog.vue'

vi.mock('../src/api/http', () => {
  const api = { get: vi.fn(), put: vi.fn(), post: vi.fn() }
  return { api, request: vi.fn(), fetchAll: async (path: string, params = {}, signal?: AbortSignal) => (await api.get(path, params, signal)).items || [] }
})

const editorStub = defineComponent({
  props: ['modelValue', 'title', 'confirmText', 'confirmDisabled', 'canSave'],
  emits: ['save', 'update:modelValue'],
  template: `<section v-if="modelValue" role="dialog" :aria-label="title">
    <slot />
    <button v-if="canSave !== false" :disabled="confirmDisabled" data-test="confirm" @click="$emit('save')">{{ confirmText || '保存' }}</button>
  </section>`,
})

afterEach(() => {
  vi.resetAllMocks()
  document.body.replaceChildren()
})

it('ServiceLiveConfig 自动拉取并展示纳管服务的镜像组织、ConfigMap、Secret 键名与 ELB 注解', async () => {
  vi.mocked(request).mockResolvedValue({
    service_id: 9,
    service_name: 'cnnc-sip-perm-pro-app',
    mode: 'image_only',
    namespace: 'cnnc-sip',
    cluster_name: '生产集群',
    target_container: 'cnnc-sip-perm-pro-app',
    workload: { kind: 'Deployment', name: 'cnnc-sip-perm-pro-app', replicas: 2, readyReplicas: 2, imagePullSecrets: ['default-secret'] },
    containers: [{
      name: 'cnnc-sip-perm-pro-app',
      image: 'swr.ndc302-region-1.huaweicloud.cnnc.cn/cnnc-erp-pro/cnnc-sip-perm-pro:1.0.0',
      registry_host: 'swr.ndc302-region-1.huaweicloud.cnnc.cn',
      organization: 'cnnc-erp-pro',
      repository: 'cnnc-sip-perm-pro',
      tag: '1.0.0',
      ports: [{ name: 'https', containerPort: 8443 }],
      resources: { requests: { cpu: '1', memory: '2Gi' }, limits: { cpu: '2', memory: '4Gi' } },
      env: [{ name: 'ADS_GRAY', value: 'false' }],
      envFrom: [{ kind: 'ConfigMap', name: 'sip-perm-configmap' }],
      volumeMounts: [{ name: 'rootkeys', mountPath: '/opt/security/rootkeys' }],
    }],
    config_maps: [{ name: 'sip-perm-production-deploy-config', key_count: 1, keys: ['application-global.properties'], data: { 'application-global.properties': 'server.port=8443' } }],
    secrets: [{ name: 'certificate-secret', type: 'Opaque', key_count: 2, keys: ['te.pfx', 'gauss-ca.pem'] }],
    services: [{ name: 'sip-perm-svc', type: 'NodePort', clusterIP: '10.96.0.10', ports: [{ port: 8443, targetPort: 8443 }] }],
    ingresses: [{ name: 'sip-perm-ing', ingressClassName: 'cce', elb: { 'kubernetes.io/elb.id': 'elb-prod-123' }, rules: [{ host: 'sip.cnnc.cn', http: { paths: [{ path: '/perm', backend: { service: { name: 'sip-perm-svc', port: { number: 8443 } } } }] } }] }],
    hpas: [],
    warnings: [],
  })

  const view = mount(ServiceLiveConfig, {
    props: { serviceId: 9 },
    global: { plugins: [ElementPlus] },
  })
  try {
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/api/services/9/live-config', expect.objectContaining({ timeoutMs: 40000 }))
    expect(view.text()).toContain('cnnc-erp-pro')
    expect(view.text()).toContain('sip-perm-production-deploy-config')
    expect(view.text()).toContain('certificate-secret')
    expect(view.text()).toContain('te.pfx')
    expect(view.text()).toContain('elb-prod-123')
  } finally {
    view.unmount()
  }
})

it('ClusterSnapshotDialog 自动采集命名空间现状并展示镜像组织、ELB 洞察与纳管对账状态', async () => {
  vi.mocked(request).mockResolvedValue({
    format: 'swr-cce-snapshot-v1',
    sanitized: true,
    summary: { namespaces: 1, workloads: 2, managed: 0, image_only: 1, unmanaged: 1, configmaps: 2, secrets: 2 },
    insights: {
      discovered_registries: [{ registry_host: 'swr.example.cn', organization: 'metaerp_sdk', namespaces: ['uat'], repositories: ['sip-ops'] }],
      discovered_elbs: [{ elb_id: 'elb-uat-88', elb_class: 'performance', elb_port: '443', tls_certificate_ids: ['cert-1'] }],
      discovered_config_files: [{ filename: 'application-global.properties', count: 1 }],
      discovered_secrets: [{ secret: 'uat/certificate-secret', keys: ['te.pfx'] }],
      image_pull_secrets: ['default-secret'],
      discovered_endpoints: { database: ['jdbc:postgresql://10.0.0.1:8000/erp'], endpoint: ['10.0.0.2:6379'] },
    },
    namespaces: [{
      name: 'uat',
      workloads: [
        { kind: 'Deployment', name: 'sip-ops', management_status: 'image_only', service_id: 8, service_name: 'sip-ops', containers: [{ image: 'swr.example.cn/metaerp_sdk/sip-ops:1.0' }] },
        { kind: 'Deployment', name: 'unmanaged-job', management_status: 'unmanaged', containers: [{ image: 'swr.example.cn/metaerp_sdk/job:1.0' }] },
      ],
      configmaps: [{ name: 'sip-ops-cm', key_count: 1, keys: ['application.properties'] }],
      secrets: [{ name: 'certificate-secret', key_count: 1, keys: ['te.pfx'] }],
    }],
    warnings: [],
  })

  const view = mount(ClusterSnapshotDialog, {
    props: { modelValue: false, namespaceId: 5, namespaceName: 'uat' },
    global: { plugins: [ElementPlus], stubs: { EditorDialog: editorStub, RouterLink: { template: '<a><slot /></a>' } } },
  })
  try {
    await view.setProps({ modelValue: true })
    await flushPromises()
    expect(request).toHaveBeenCalledWith('/api/namespaces/5/snapshot?include_configmap_data=true', expect.objectContaining({ timeoutMs: 60000 }))
    expect(view.text()).toContain('metaerp_sdk')
    expect(view.text()).toContain('elb-uat-88')
    expect(view.text()).toContain('jdbc:postgresql://10.0.0.1:8000/erp')
  } finally {
    view.unmount()
  }
})

it('EnvironmentConfigCopyDialog 支持跨环境预览并复制选中的配置项', async () => {
  vi.mocked(api.get).mockResolvedValue({
    items: [
      { id: 1, name: 'SIT15', code: 'sit15', tier: 'dev' },
      { id: 2, name: 'UAT15', code: 'uat15', tier: 'test' },
    ],
  })
  vi.mocked(api.post)
    .mockResolvedValueOnce({
      counts: { create: 1, update: 0, skip: 0, unchanged: 0 },
      items: [{ key: 'APP_COMMON_URL', action: 'create', before: '', after: 'https://sit.example.com', reason: '目标环境缺少此项' }],
    })
    .mockResolvedValueOnce({ applied: 1, keys: ['APP_COMMON_URL'] })

  const view = mount(EnvironmentConfigCopyDialog, {
    props: { modelValue: false, environmentId: 2, view: 'global' },
    global: { plugins: [ElementPlus], stubs: { EditorDialog: editorStub } },
  })
  try {
    await view.setProps({ modelValue: true })
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/api/environments', {}, undefined)
    // 选中来源环境 1 并点击预览
    const select = view.findComponent({ name: 'ElSelect' })
    await select.vm.$emit('update:modelValue', 1)
    await flushPromises()
    await view.get('[data-test="confirm"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/api/environments/2/config-copy/preview', {
      source_environment_id: 1, view: 'global', mode: 'missing_only',
    })
    expect(view.text()).toContain('APP_COMMON_URL')
    await view.get('[data-test="confirm"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/api/environments/2/config-copy', {
      source_environment_id: 1, view: 'global', mode: 'missing_only', keys: ['APP_COMMON_URL'],
    })
    expect(view.emitted('copied')).toHaveLength(1)
  } finally {
    view.unmount()
  }
})
